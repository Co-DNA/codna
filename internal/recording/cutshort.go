package recording

import (
	"encoding/binary"
	"fmt"
	"math"
	"strings"
)

// A file cut short: a download that stopped part-way still opens, and a
// player shows its whole length from the index at its front, but only its
// first minutes are there. Transcribed, it gives a transcript of those
// minutes, which reads as though the meeting were short; nothing says the
// rest is missing. So CoDNA looks, and says so.
//
// It looks only at MP4 and its family (.mp4, .m4a, .mov, .3gp), which is what
// Teams, Zoom and phones make: a file of boxes, each opening with its own
// size, and an index (the moov box) that says where every piece of sound and
// picture is and how long each lasts. A box that runs past the end of the
// file, or an index that points past it, is a file cut short.

// CutShort is what is known about a file that arrived cut short.
type CutShort struct {
	// WholeBytes is what the whole file comes to, 0 when that cannot be told.
	WholeBytes int64 `json:"whole_bytes,omitempty"`
	// Length is how long the file says it is, in seconds; 0 when it does not say.
	Length float64 `json:"length,omitempty"`
	// Sound is how much of its sound is here, from the start, in seconds;
	// nil when that cannot be told.
	Sound *float64 `json:"sound,omitempty"`
}

// maxIndexBytes is the largest index kept to read: four hours of a meeting
// take a few megabytes.
const maxIndexBytes = 64 << 20

// cutWatch reads an MP4's top-level boxes as the file goes by on its way to
// storage, keeping its index, so that once the whole file has passed, it can
// be told whether it was whole. Anything that is not an MP4 it lets by.
type cutWatch struct {
	seen  int64 // bytes read so far
	start int64 // where the box being read starts
	// end is where the box being read ends: 0 while its header is still
	// being read, -1 for a box that runs to the end of the file.
	end   int64
	typ   string // the box being read
	hdr   [16]byte
	hdrN  int
	boxes int
	// index is the moov box's body, kept while it goes by; indexDone says
	// all of it arrived.
	index     []byte
	keeping   bool
	indexDone bool
	// off says this is not an MP4, or one whose boxes make no sense: it is
	// let by unread.
	off bool
}

// Write reads p. It never fails: a file that cannot be read is let by.
func (w *cutWatch) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 && !w.off {
		if w.end == 0 {
			p = w.header(p)
			continue
		}
		k := len(p)
		if w.end > 0 && int64(k) > w.end-w.seen {
			k = int(w.end - w.seen)
		}
		if w.keeping {
			w.index = append(w.index, p[:k]...)
		}
		w.seen += int64(k)
		p = p[k:]
		if w.end > 0 && w.seen == w.end {
			w.next()
		}
	}
	return n, nil
}

// header reads what it can of a box's header from p, and gives back the rest.
func (w *cutWatch) header(p []byte) []byte {
	need := 8
	if w.hdrN >= 8 && binary.BigEndian.Uint32(w.hdr[:4]) == 1 {
		need = 16
	}
	k := copy(w.hdr[w.hdrN:need], p)
	w.hdrN += k
	w.seen += int64(k)
	p = p[k:]
	if w.hdrN < need || (need == 8 && binary.BigEndian.Uint32(w.hdr[:4]) == 1) {
		return p
	}
	size, hl := int64(binary.BigEndian.Uint32(w.hdr[:4])), int64(8)
	if size == 1 {
		size, hl = int64(binary.BigEndian.Uint64(w.hdr[8:16])), 16
	}
	typ := string(w.hdr[4:8])
	if !boxName(typ) || (w.boxes == 0 && !firstBoxes[typ]) || (size != 0 && size < hl) || size < 0 {
		w.off = true
		return p
	}
	w.boxes++
	w.hdrN = 0
	w.typ = typ
	if size == 0 {
		w.end = -1
		return p
	}
	w.end = w.start + size
	if typ == "moov" && w.index == nil && size-hl <= maxIndexBytes {
		// Grown as its bytes arrive: a header may claim more than follows.
		w.keeping = true
		w.index = make([]byte, 0, min(size-hl, 1<<20))
	}
	if w.end == w.seen {
		w.next()
	}
	return p
}

// next starts on the box after the one just read.
func (w *cutWatch) next() {
	if w.keeping {
		w.keeping, w.indexDone = false, true
	}
	w.start, w.end = w.end, 0
}

// firstBoxes are the boxes an MP4 or QuickTime file may open with.
var firstBoxes = map[string]bool{"ftyp": true, "moov": true, "mdat": true, "free": true, "skip": true, "wide": true, "pnot": true}

// boxName says whether four bytes can name a box: printable ASCII.
func boxName(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] > 0x7e {
			return false
		}
	}
	return true
}

// result says whether the size bytes that went by were a file cut short,
// and what is known of it; nil for a whole file, or one that is not an MP4.
func (w *cutWatch) result(size int64) *CutShort {
	if w.off || w.boxes == 0 {
		return nil
	}
	var whole int64
	// Where the box that runs past the end would have ended says what the
	// whole file comes to when that box is the media, which is nearly all
	// of a file; any other box says only that the file is bigger.
	known := true
	if w.end > size {
		whole, known = w.end, w.typ == "mdat"
	}
	var ix movieIndex
	if w.indexDone {
		ix = readIndex(w.index, size)
	}
	if ix.end > whole {
		whole, known = ix.end, true
	}
	if missing := whole - size; missing <= 32<<10 || missing <= whole/200 {
		return nil
	}
	c := &CutShort{Length: ix.length}
	if known && !ix.fragmented {
		// A fragmented file's boxes say only where the cut one ends, not
		// where the file does.
		c.WholeBytes = whole
	}
	if ix.sound != nil {
		heard := math.Round(ix.sound.heard*10) / 10
		if ix.sound.whole {
			// Every bit of its sound is here, which is all a transcript
			// needs: what is missing is picture.
			return nil
		}
		c.Sound = &heard
	}
	return c
}

// movieIndex is what a moov box says, measured against the file's size.
type movieIndex struct {
	length     float64
	end        int64 // where its last piece of sound or picture ends
	fragmented bool
	sound      *soundTrack
}

type soundTrack struct {
	heard float64 // seconds of sound here, from the start
	whole bool    // all of it is here
}

// readIndex reads a moov box's body. What it cannot make sense of it leaves
// unknown.
func readIndex(b []byte, size int64) movieIndex {
	var ix movieIndex
	var scale uint32
	var duration, fragments uint64
	children(b, func(typ string, body []byte) {
		switch typ {
		case "mvhd":
			scale, duration = timeHeader(body)
		case "mvex":
			ix.fragmented = true
			children(body, func(typ string, body []byte) {
				if typ == "mehd" && len(body) >= 8 {
					if body[0] == 1 && len(body) >= 12 {
						fragments = binary.BigEndian.Uint64(body[4:12])
					} else {
						fragments = uint64(binary.BigEndian.Uint32(body[4:8]))
					}
				}
			})
		case "trak":
			t := readTrack(body, size)
			if t.end > ix.end {
				ix.end = t.end
			}
			if t.sound && t.ok && ix.sound == nil {
				ix.sound = &soundTrack{heard: t.heard, whole: !t.missing}
			}
		}
	})
	if ix.fragmented {
		// A fragmented file's samples are listed in the fragments, not in
		// the index, whose tables are empty: they say nothing of its sound.
		ix.sound = nil
	}
	if duration == 0 || duration == math.MaxUint32 {
		duration = fragments
	}
	if scale > 0 && duration > 0 && duration != math.MaxUint64 {
		ix.length = float64(duration) / float64(scale)
	}
	return ix
}

// children calls fn with each box in b.
func children(b []byte, fn func(typ string, body []byte)) {
	for len(b) >= 8 {
		size, hl := uint64(binary.BigEndian.Uint32(b[:4])), uint64(8)
		if size == 1 {
			if len(b) < 16 {
				return
			}
			size, hl = binary.BigEndian.Uint64(b[8:16]), 16
		} else if size == 0 {
			size = uint64(len(b))
		}
		if size < hl || size > uint64(len(b)) {
			return
		}
		fn(string(b[4:8]), b[hl:size])
		b = b[size:]
	}
}

// timeHeader reads an mvhd or mdhd box: its timescale and duration.
func timeHeader(b []byte) (uint32, uint64) {
	if len(b) < 4 {
		return 0, 0
	}
	if b[0] == 1 {
		if len(b) < 32 {
			return 0, 0
		}
		return binary.BigEndian.Uint32(b[20:24]), binary.BigEndian.Uint64(b[24:32])
	}
	if len(b) < 20 {
		return 0, 0
	}
	return binary.BigEndian.Uint32(b[12:16]), uint64(binary.BigEndian.Uint32(b[16:20]))
}

// track is what one trak box says, measured against the file's size.
type track struct {
	sound bool
	// ok says its sample tables made sense, so heard and missing can be
	// trusted.
	ok      bool
	end     int64   // where its last sample ends
	heard   float64 // seconds of it here, up to its first missing sample
	missing bool    // some of its samples lie past the end of the file
}

// maxSamples bounds the samples walked in one track: a day of sound is a few
// million.
const maxSamples = 50_000_000

func readTrack(b []byte, size int64) track {
	var t track
	var scale uint32
	var stts, stsc, stsz, stco []byte
	var co64 bool
	children(b, func(typ string, body []byte) {
		if typ != "mdia" {
			return
		}
		children(body, func(typ string, body []byte) {
			switch typ {
			case "mdhd":
				scale, _ = timeHeader(body)
			case "hdlr":
				t.sound = len(body) >= 12 && string(body[8:12]) == "soun"
			case "minf":
				children(body, func(typ string, body []byte) {
					if typ != "stbl" {
						return
					}
					children(body, func(typ string, body []byte) {
						switch typ {
						case "stts":
							stts = body
						case "stsc":
							stsc = body
						case "stsz":
							stsz = body
						case "stco":
							stco = body
						case "co64":
							stco, co64 = body, true
						}
					})
				})
			}
		})
	})

	// Every table opens with a version and flags; stsz then has a size for
	// every sample, or one for them all.
	if len(stts) < 8 || len(stsc) < 8 || len(stsz) < 12 || len(stco) < 8 {
		return t
	}
	sttsN := int(binary.BigEndian.Uint32(stts[4:8]))
	stscN := int(binary.BigEndian.Uint32(stsc[4:8]))
	sameSize := binary.BigEndian.Uint32(stsz[4:8])
	samples := int64(binary.BigEndian.Uint32(stsz[8:12]))
	chunks := int64(binary.BigEndian.Uint32(stco[4:8]))
	width := int64(4)
	if co64 {
		width = 8
	}
	if int64(len(stts)) < 8+int64(sttsN)*8 || int64(len(stsc)) < 8+int64(stscN)*12 ||
		int64(len(stco)) < 8+chunks*width || (sameSize == 0 && int64(len(stsz)) < 12+samples*4) ||
		samples > maxSamples || stscN == 0 {
		return t
	}
	sampleSize := func(i int64) int64 {
		if sameSize != 0 {
			return int64(sameSize)
		}
		return int64(binary.BigEndian.Uint32(stsz[12+i*4:]))
	}
	chunkAt := func(i int64) int64 {
		if co64 {
			return int64(binary.BigEndian.Uint64(stco[8+i*8:]))
		}
		return int64(binary.BigEndian.Uint32(stco[8+i*4:]))
	}
	// Durations, run-length coded: count samples of delta each.
	run, runLeft, delta := 0, int64(0), int64(0)
	nextDelta := func() int64 {
		for runLeft == 0 && run < sttsN {
			runLeft = int64(binary.BigEndian.Uint32(stts[8+run*8:]))
			delta = int64(binary.BigEndian.Uint32(stts[12+run*8:]))
			run++
		}
		if runLeft == 0 {
			return 0
		}
		runLeft--
		return delta
	}

	var sample, clock int64
	entry := 0
	for c := int64(0); c < chunks && sample < samples; c++ {
		// Which stsc entry covers chunk c+1 (they count from 1).
		for entry+1 < stscN && int64(binary.BigEndian.Uint32(stsc[8+(entry+1)*12:])) <= c+1 {
			entry++
		}
		perChunk := int64(binary.BigEndian.Uint32(stsc[8+entry*12+4:]))
		at := chunkAt(c)
		for j := int64(0); j < perChunk && sample < samples; j++ {
			at += sampleSize(sample)
			if at > t.end {
				t.end = at
			}
			if !t.missing && at > size {
				t.missing = true
				if scale > 0 {
					t.heard = float64(clock) / float64(scale)
				}
			}
			clock += nextDelta()
			sample++
		}
	}
	if sample < samples || scale == 0 {
		return t
	}
	if !t.missing {
		t.heard = float64(clock) / float64(scale)
	}
	t.ok = true
	return t
}

// cutNote is the line a cut-short recording's page opens with, so that
// whoever reads its transcript, a person or an agent, knows it stops where
// the file does.
func cutNote(c *CutShort, size int64) string {
	var b strings.Builder
	b.WriteString("*This file is cut short: ")
	switch {
	case c.Length > 0 && c.Sound != nil && *c.Sound < 1:
		fmt.Fprintf(&b, "it says it is %s long, but none of its sound is here", Clock(c.Length))
	case c.Length > 0 && c.Sound != nil:
		fmt.Fprintf(&b, "it says it is %s long, but only its first %s is here", Clock(c.Length), Clock(*c.Sound))
	case c.Sound != nil:
		fmt.Fprintf(&b, "only its first %s is here", Clock(*c.Sound))
	case c.Length > 0:
		fmt.Fprintf(&b, "it says it is %s long, but only part of it is here", Clock(c.Length))
	default:
		b.WriteString("part of it is missing")
	}
	if c.WholeBytes > 0 {
		fmt.Fprintf(&b, " (%s of %s)", megabytes(size), megabytes(c.WholeBytes))
	}
	b.WriteString(", and a transcript can only cover what is here. " +
		"Download it again from where it came from, and upload the whole file.*")
	return b.String()
}

// megabytes is a size as a file manager shows it: 12 MB, 336 MB, 1.2 GB.
func megabytes(n int64) string {
	switch {
	case n >= 1e9:
		return fmt.Sprintf("%.1f GB", float64(n)/1e9)
	case n >= 10e6:
		return fmt.Sprintf("%.0f MB", float64(n)/1e6)
	case n >= 1e6:
		return fmt.Sprintf("%.1f MB", float64(n)/1e6)
	default:
		return fmt.Sprintf("%.0f KB", math.Max(1, float64(n)/1e3))
	}
}
