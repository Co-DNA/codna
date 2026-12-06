package recording

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

/* ----------------------------------------------------- building MP4s -- */

func be32(v uint32) []byte { return binary.BigEndian.AppendUint32(nil, v) }
func be64(v uint64) []byte { return binary.BigEndian.AppendUint64(nil, v) }

// mp4Box is a box: its size, its type, then its parts.
func mp4Box(typ string, parts ...[]byte) []byte {
	body := bytes.Join(parts, nil)
	return append(append(be32(uint32(8+len(body))), typ...), body...)
}

// mp4Full is a full box: a box whose body opens with a version and flags.
func mp4Full(typ string, version byte, parts ...[]byte) []byte {
	return mp4Box(typ, append([]byte{version, 0, 0, 0}, bytes.Join(parts, nil)...))
}

// timeBox is an mvhd or mdhd: its times, timescale and duration, in the
// version given.
func timeBox(typ string, version byte, scale uint32, duration uint64) []byte {
	if version == 1 {
		return mp4Full(typ, 1, be64(0), be64(0), be32(scale), be64(duration), make([]byte, 8))
	}
	return mp4Full(typ, 0, be32(0), be32(0), be32(scale), be32(uint32(duration)), make([]byte, 8))
}

// One second of a test recording, as recorders interleave it: a picture
// sample, then ten sound samples of a tenth of a second each.
const (
	pictureBytes   = 3000
	soundBytes     = 200
	soundPerSecond = 10
	secondBytes    = pictureBytes + soundPerSecond*soundBytes
)

type mp4Spec struct {
	seconds int
	// indexAtEnd puts the moov after the media, as a recorder that never
	// rewrote the file does; else it comes first, as Teams and Zoom write it.
	indexAtEnd bool
	// largeMedia gives the mdat a 64-bit size.
	largeMedia bool
}

// testMP4 is an MP4 of spec.seconds of sound and picture, and where its media
// starts.
func testMP4(spec mp4Spec) ([]byte, int) {
	ftyp := mp4Box("ftyp", []byte("isom"), be32(512), []byte("isomiso2avc1mp41"))
	mdatHeader := 8
	if spec.largeMedia {
		mdatHeader = 16
	}
	index := func(dataStart int) []byte {
		n := spec.seconds
		pictureChunks, soundChunks := []byte{}, []byte{}
		pictureSizes := []byte{}
		for i := 0; i < n; i++ {
			at := dataStart + i*secondBytes
			pictureChunks = append(pictureChunks, be32(uint32(at))...)
			soundChunks = append(soundChunks, be32(uint32(at+pictureBytes))...)
			pictureSizes = append(pictureSizes, be32(pictureBytes)...)
		}
		table := func(stts, stsc, stsz, stco []byte) []byte {
			return mp4Box("minf", mp4Box("stbl", mp4Full("stsd", 0, be32(0)), stts, stsc, stsz, stco))
		}
		picture := mp4Box("trak",
			mp4Full("tkhd", 0, make([]byte, 80)),
			mp4Box("mdia",
				timeBox("mdhd", 1, 10000, uint64(n)*10000),
				mp4Full("hdlr", 0, be32(0), []byte("vide"), make([]byte, 13)),
				table(
					mp4Full("stts", 0, be32(1), be32(uint32(n)), be32(10000)),
					mp4Full("stsc", 0, be32(1), be32(1), be32(1), be32(1)),
					mp4Full("stsz", 0, be32(0), be32(uint32(n)), pictureSizes),
					mp4Full("stco", 0, be32(uint32(n)), pictureChunks),
				)))
		sound := mp4Box("trak",
			mp4Full("tkhd", 0, make([]byte, 80)),
			mp4Box("mdia",
				timeBox("mdhd", 0, 16000, uint64(n)*16000),
				mp4Full("hdlr", 0, be32(0), []byte("soun"), make([]byte, 13)),
				table(
					mp4Full("stts", 0, be32(1), be32(uint32(n*soundPerSecond)), be32(1600)),
					mp4Full("stsc", 0, be32(1), be32(1), be32(soundPerSecond), be32(1)),
					mp4Full("stsz", 0, be32(soundBytes), be32(uint32(n*soundPerSecond))),
					mp4Full("stco", 0, be32(uint32(n)), soundChunks),
				)))
		return mp4Box("moov", timeBox("mvhd", 0, 1000, uint64(n)*1000), picture, sound)
	}
	media := make([]byte, spec.seconds*secondBytes)
	for i := range media {
		media[i] = byte(i * 7)
	}
	mdat := append(be32(uint32(8+len(media))), "mdat"...)
	if spec.largeMedia {
		mdat = append(append(be32(1), "mdat"...), be64(uint64(16+len(media)))...)
	}
	if spec.indexAtEnd {
		dataStart := len(ftyp) + mdatHeader
		return bytes.Join([][]byte{ftyp, mdat, media, index(dataStart)}, nil), dataStart
	}
	moovLen := len(index(0))
	dataStart := len(ftyp) + moovLen + mdatHeader
	return bytes.Join([][]byte{ftyp, index(dataStart), mdat, media}, nil), dataStart
}

// watched is what a cutWatch makes of data, written in pieces of step bytes
// (all at once for 0).
func watched(data []byte, step int) *CutShort {
	w := &cutWatch{}
	if step <= 0 {
		step = len(data)
	}
	for off := 0; off < len(data); off += step {
		_, _ = w.Write(data[off:min(off+step, len(data))])
	}
	return w.result(int64(len(data)))
}

func soundOf(c *CutShort) string {
	if c == nil || c.Sound == nil {
		return "unknown"
	}
	return strconv.FormatFloat(*c.Sound, 'f', 1, 64)
}

/* ------------------------------------------------------------ the tests -- */

// A whole file is whole, however its bytes arrive, wherever its index is.
func TestAWholeFileIsWhole(t *testing.T) {
	for _, spec := range []mp4Spec{{seconds: 300}, {seconds: 300, indexAtEnd: true}, {seconds: 30, largeMedia: true}} {
		data, _ := testMP4(spec)
		for _, step := range []int{0, 1, 7, 4096} {
			if c := watched(data, step); c != nil {
				t.Errorf("%+v in pieces of %d: cut short %+v", spec, step, c)
			}
		}
	}
}

// A file whose index comes first and whose download stopped part-way: the
// index says how long it is and where everything is, so it can be told what
// the whole file comes to and how much of its sound is here.
func TestADownloadThatStoppedPartWay(t *testing.T) {
	data, start := testMP4(mp4Spec{seconds: 300})
	// The cut falls inside second 120's picture: its sound is gone too.
	cut := start + 120*secondBytes + 500
	for _, step := range []int{0, 1, 13, 8 << 20} {
		c := watched(data[:cut], step)
		if c == nil {
			t.Fatalf("pieces of %d: not cut short", step)
		}
		if c.WholeBytes != int64(len(data)) || c.Length != 300 || soundOf(c) != "120.0" {
			t.Errorf("pieces of %d: %+v, sound %s; want whole %d, length 300, sound 120.0", step, c, soundOf(c), len(data))
		}
	}
	// Part-way through second 50's sound: its first four tenths are here.
	cut = start + 50*secondBytes + pictureBytes + 4*soundBytes + 10
	if c := watched(data[:cut], 0); c == nil || soundOf(c) != "50.4" {
		t.Errorf("cut inside the sound: %+v, sound %s, want 50.4", c, soundOf(c))
	}
}

// Cut off right after its index, the file holds none of its sound; and
// cut before the end of its index, nothing can be told but that the box
// holding it runs past the end.
func TestCutAtTheIndex(t *testing.T) {
	data, start := testMP4(mp4Spec{seconds: 60})
	c := watched(data[:start-8], 0)
	if c == nil || c.Length != 60 || soundOf(c) != "0.0" || c.WholeBytes != int64(len(data)) {
		t.Fatalf("cut after the index: %+v, sound %s", c, soundOf(c))
	}
	if !strings.Contains(cutNote(c, int64(start-8)), "none of its sound is here") {
		t.Errorf("note: %s", cutNote(c, int64(start-8)))
	}
	c = watched(data[:start/2], 0)
	if c != nil {
		t.Errorf("cut inside a small index: %+v; want nothing said, the box being under the slack", c)
	}
	// An hour's index, some 43 kB, is big enough to be cut inside: the file
	// is cut short, but how big it is whole cannot be told from where the
	// index would have ended.
	data, _ = testMP4(mp4Spec{seconds: 3600})
	c = watched(data[:2000], 0)
	if c == nil || c.WholeBytes != 0 || c.Length != 0 || c.Sound != nil {
		t.Errorf("cut inside an hour's index: %+v", c)
	}
}

// A file whose index was to come at the end has lost it: only the size the
// media box says it has is known.
func TestCutBeforeAnIndexAtTheEnd(t *testing.T) {
	data, start := testMP4(mp4Spec{seconds: 300, indexAtEnd: true})
	mediaEnd := start + 300*secondBytes
	for _, large := range []bool{false, true} {
		data, start = testMP4(mp4Spec{seconds: 300, indexAtEnd: true, largeMedia: large})
		mediaEnd = start + 300*secondBytes
		c := watched(data[:start+100*secondBytes], 3)
		if c == nil || c.WholeBytes != int64(mediaEnd) || c.Length != 0 || c.Sound != nil {
			t.Errorf("large %v: %+v, want whole %d and nothing else", large, c, mediaEnd)
		}
	}
}

// A little missing from the end, under what any player would notice, is not
// worth telling anyone about.
func TestATinyLossIsLetBy(t *testing.T) {
	data, _ := testMP4(mp4Spec{seconds: 300, indexAtEnd: true})
	// 300 s is 1.5 MB, of which half a percent is 7.5 kB.
	if c := watched(data[:len(data)-2000], 0); c != nil {
		t.Errorf("2 kB short: %+v", c)
	}
}

// What is not an MP4 is let by.
func TestNotAnMP4(t *testing.T) {
	for name, data := range map[string][]byte{
		"wav":  wav(70000, 1),
		"webm": append([]byte{0x1a, 0x45, 0xdf, 0xa3}, bytes.Repeat([]byte{0x42}, 70000)...),
		"text": bytes.Repeat([]byte("not a recording "), 5000),
		"none": nil,
	} {
		if c := watched(data, 5); c != nil {
			t.Errorf("%s: %+v", name, c)
		}
	}
}

// A fragmented file lists its samples in fragments, not its index: what the
// whole comes to and how much sound is here are unknown, but its length is
// in the index, and a fragment running past the end says it is cut short.
func TestAFragmentedFileCutShort(t *testing.T) {
	ftyp := mp4Box("ftyp", []byte("iso5"), be32(0), []byte("iso5dash"))
	emptyTables := mp4Box("minf", mp4Box("stbl",
		mp4Full("stts", 0, be32(0)), mp4Full("stsc", 0, be32(0)), mp4Full("stsz", 0, be32(0), be32(0)), mp4Full("stco", 0, be32(0))))
	moov := mp4Box("moov",
		timeBox("mvhd", 0, 1000, 0),
		mp4Box("trak", mp4Box("mdia", timeBox("mdhd", 0, 48000, 0),
			mp4Full("hdlr", 0, be32(0), []byte("soun"), make([]byte, 13)), emptyTables)),
		mp4Box("mvex", mp4Full("mehd", 0, be32(2_478_528))))
	fragment := append(mp4Box("moof", mp4Full("mfhd", 0, be32(1))), mp4Box("mdat", make([]byte, 400_000))...)
	data := bytes.Join([][]byte{ftyp, moov, fragment, fragment, fragment}, nil)
	if c := watched(data, 0); c != nil {
		t.Fatalf("whole: %+v", c)
	}
	c := watched(data[:len(data)-200_000], 0)
	if c == nil || c.WholeBytes != 0 || c.Sound != nil || Clock(c.Length) != "41:18" {
		t.Fatalf("cut: %+v", c)
	}
	if got := cutNote(c, int64(len(data)-200_000)); !strings.Contains(got, "it says it is 41:18 long, but only part of it is here,") {
		t.Errorf("note: %s", got)
	}
}

// The line on the page, for what is known.
func TestCutNote(t *testing.T) {
	heard, none := 200.1, 0.0
	for _, tc := range []struct {
		c    CutShort
		size int64
		want string
	}{
		{CutShort{WholeBytes: 335_902_932, Length: 2478.5, Sound: &heard}, 12_205_481,
			"it says it is 41:18 long, but only its first 3:20 is here (12 MB of 336 MB), and"},
		{CutShort{WholeBytes: 2_100_000_000, Length: 9000, Sound: &none}, 700_000,
			"it says it is 2:30:00 long, but none of its sound is here (700 KB of 2.1 GB), and"},
		{CutShort{WholeBytes: 4_500_000}, 1_200_000, "part of it is missing (1.2 MB of 4.5 MB), and"},
		{CutShort{Sound: &heard}, 1, "only its first 3:20 is here, and"},
	} {
		got := cutNote(&tc.c, tc.size)
		if !strings.HasPrefix(got, "*This file is cut short: "+tc.want) || !strings.HasSuffix(got, "upload the whole file.*") {
			t.Errorf("%+v: %s", tc.c, got)
		}
	}
}

// Against files ffmpeg writes, the sound found here is the sound ffmpeg
// decodes from the file cut short, as the transcription service would.
func TestAgainstFFmpeg(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg is not installed")
	}
	ffprobe, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Skip("ffprobe is not installed")
	}
	dir := t.TempDir()
	for _, faststart := range []bool{true, false} {
		name := filepath.Join(dir, fmt.Sprintf("meeting-%v.mp4", faststart))
		args := []string{"-v", "error", "-f", "lavfi", "-i", "testsrc=size=320x240:rate=15:duration=90",
			"-f", "lavfi", "-i", "sine=frequency=440:duration=90", "-c:v", "libx264", "-preset", "ultrafast",
			"-c:a", "aac", "-b:a", "64k", "-shortest"}
		if faststart {
			args = append(args, "-movflags", "+faststart")
		}
		if out, err := exec.Command(ffmpeg, append(args, name)...).CombinedOutput(); err != nil {
			t.Skipf("ffmpeg could not make a test file (%v): %s", err, out)
		}
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if c := watched(data, 64<<10); c != nil {
			t.Fatalf("faststart %v, whole: %+v", faststart, c)
		}
		cutName := filepath.Join(dir, fmt.Sprintf("cut-%v.mp4", faststart))
		if err := os.WriteFile(cutName, data[:len(data)/3], 0o600); err != nil {
			t.Fatal(err)
		}
		c := watched(data[:len(data)/3], 64<<10)
		if c == nil {
			t.Fatalf("faststart %v, cut: not cut short", faststart)
		}
		if !faststart {
			if c.Length != 0 || c.Sound != nil || c.WholeBytes < int64(len(data))*9/10 {
				t.Errorf("index at the end, cut: %+v of %d", c, len(data))
			}
			continue
		}
		if c.WholeBytes != int64(len(data)) || c.Length < 89.5 || c.Length > 90.5 || c.Sound == nil {
			t.Fatalf("cut: %+v of %d", c, len(data))
		}
		flac := filepath.Join(dir, "sound.flac")
		if out, err := exec.Command(ffmpeg, "-v", "quiet", "-i", cutName, "-map", "0:a:0", "-vn",
			"-ac", "1", "-ar", "16000", "-c:a", "flac", "-y", flac).CombinedOutput(); err != nil {
			t.Fatalf("decode: %v %s", err, out)
		}
		out, err := exec.Command(ffprobe, "-v", "error", "-show_entries", "format=duration", "-of", "csv=p=0", flac).Output()
		if err != nil {
			t.Fatal(err)
		}
		decoded, _ := strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
		if d := *c.Sound - decoded; d < -1 || d > 1 {
			t.Errorf("sound here %.1f s, ffmpeg decodes %.1f s", *c.Sound, decoded)
		}
		t.Logf("cut at a third: %.1f s of %.1f s here, ffmpeg decodes %.1f s; %s", *c.Sound, c.Length, decoded, cutNote(c, int64(len(data)/3)))
	}
}

// Whatever arrives, the watch neither panics nor takes long.
func FuzzCutWatch(f *testing.F) {
	whole, start := testMP4(mp4Spec{seconds: 5})
	f.Add(whole, 0)
	f.Add(whole[:start+secondBytes], 3)
	f.Add(whole[:start/2], 1)
	f.Add([]byte("\x00\x00\x00\x01ftyp\xff\xff\xff\xff\xff\xff\xff\xff"), 0)
	f.Fuzz(func(t *testing.T, data []byte, step int) {
		if step < 0 {
			step = -step
		}
		_ = watched(data, step%64)
		// The index read on its own too, against any size.
		_ = readIndex(data, int64(len(data)/2))
	})
}

/* ---------------------------------------------- through the service -- */

// metaInt reads a number from a page's frontmatter.
func metaInt(t *testing.T, v any) int64 {
	t.Helper()
	f, ok := v.(float64)
	if !ok {
		t.Fatalf("frontmatter %v (%T) is not a number", v, v)
	}
	return int64(f)
}

// A recording sent in pieces whose file is cut short says so: on its page
// from the first version on, in the page's frontmatter for an agent, and to
// whoever asks after the recording, as the upload page and the chat do.
func TestACutShortRecordingSaysSo(t *testing.T) {
	h := newHarness(t, true)
	data, start := testMP4(mp4Spec{seconds: 300})
	cut := data[:start+100*secondBytes+500]
	size := int64(len(cut))
	rec := h.send(cut, 64<<10, CreateInput{Title: "Weekly", Filename: "weekly.mp4", Source: SourceUpload, Size: &size})

	if !h.step() { // put together, filed, sent
		t.Fatal("nothing to do")
	}
	got := h.get(rec.ID)
	if c := got.CutShort; c == nil || c.WholeBytes != int64(len(data)) || c.Length != 300 || soundOf(c) != "100.0" {
		t.Fatalf("recording: %+v, sound %s", c, soundOf(c))
	}
	note := "*This file is cut short: it says it is 5:00 long, but only its first 1:40 is here (" +
		megabytes(size) + " of " + megabytes(int64(len(data))) + "), and a transcript can only cover what is here."
	d := h.page(got)
	if !strings.HasPrefix(d.Content, note) || !strings.Contains(d.Content, "being transcribed") {
		t.Fatalf("first version:\n%s", d.Content)
	}
	for k, v := range map[string]any{"cut_short": true, "stated_length": "5:00", "sound_until": "1:40", "transcription": "pending"} {
		if fmt.Sprint(meta(t, d, k)) != fmt.Sprint(v) {
			t.Errorf("frontmatter %s = %v, want %v", k, meta(t, d, k), v)
		}
	}
	if n := metaInt(t, meta(t, d, "whole_byte_size")); n != int64(len(data)) {
		t.Errorf("whole_byte_size %d, want %d", n, len(data))
	}

	jobs := h.fake.Jobs()
	if len(jobs) != 1 {
		t.Fatalf("jobs %+v", jobs)
	}
	h.fake.Finish(jobs[0].ID)
	h.work()
	got = h.get(rec.ID)
	d = h.page(got)
	if got.Status != StatusDone || d.Version != 2 || !strings.HasPrefix(d.Content, note) ||
		!strings.Contains(d.Content, "\n\n**Speaker 1** (0:00) Let's start with the budget.") {
		t.Fatalf("transcript v%d (%s):\n%s", d.Version, got.Status, d.Content)
	}
	if meta(t, d, "cut_short") != true || meta(t, d, "length") != "1:15" || meta(t, d, "stated_length") != "5:00" {
		t.Errorf("transcript frontmatter %v", d.FrontmatterExtra)
	}
	if !bytes.Equal(h.original(got), cut) {
		t.Error("the original is not what was sent")
	}
}

// A whole upload, a Teams fetch or an import is looked at as it is kept; a
// whole file says nothing.
func TestAWholeUploadIsLookedAtToo(t *testing.T) {
	h := newHarness(t, false)
	data, start := testMP4(mp4Spec{seconds: 120, indexAtEnd: true})
	cut := data[:start+30*secondBytes]
	rec, err := h.svc.Upload(h.ctx, h.actor, "call.mp4", "", bytes.NewReader(cut))
	if err != nil {
		t.Fatal(err)
	}
	if c := rec.CutShort; c == nil || c.WholeBytes != int64(start+120*secondBytes) || c.Length != 0 || c.Sound != nil {
		t.Fatalf("cut upload: %+v", c)
	}
	h.work()
	d := h.page(h.get(rec.ID))
	if !strings.HasPrefix(d.Content, "*This file is cut short: part of it is missing (") ||
		!strings.Contains(d.Content, "not transcribed") || meta(t, d, "stated_length") != nil {
		t.Fatalf("cut upload's page:\n%s\n%v", d.Content, d.FrontmatterExtra)
	}

	whole, err := h.svc.Upload(h.ctx, h.actor, "whole.mp4", "", bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	h.work()
	got := h.get(whole.ID)
	d = h.page(got)
	if got.CutShort != nil || strings.Contains(d.Content, "cut short") || meta(t, d, "cut_short") != nil {
		t.Fatalf("whole upload: %+v\n%s", got.CutShort, d.Content)
	}
}
