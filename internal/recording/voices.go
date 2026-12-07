package recording

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
	"github.com/Co-DNA/codna/internal/transcribe"
)

// A voice someone named is remembered, and named again in their later
// recordings (docs/adr/0067).
//
// A transcription service that makes voiceprints hands one back for each
// speaker of a recording. They are kept with the recording. When someone who
// may name its speakers says who one is, that speaker's voiceprint is kept
// under the name, for the person who said so; and when a later recording of
// theirs comes back, a speaker whose voiceprint lies close enough to a named
// one, and closer to it than to anyone else's, is given the name. A voice
// named in someone else's recording is known in the namer's recordings, not
// in that someone's. The core holds no model: it compares lists of numbers,
// by the threshold the service gave with them.

// metaRecognised is the frontmatter field that says which names were given
// by voice, and which of the engine's labels each replaced. A name a person
// gave is in named_speakers instead.
const metaRecognised = "recognised_speakers"

// A voiceprint is a few hundred numbers; these bound what the service may
// send, so that a wrong answer cannot fill the database.
const (
	minPrintSize = 16
	maxPrintSize = 4096
	maxModelName = 200
	maxPrints    = 64
)

// recordingVoiceprints is what came with a recording's transcript, as the
// recording keeps it: a voiceprint by the engine's label.
type recordingVoiceprints struct {
	Model     string                 `json:"model"`
	Threshold float64                `json:"threshold"`
	Margin    float64                `json:"margin"`
	Prints    map[string]storedPrint `json:"prints"`
}

type storedPrint struct {
	// Print is float32, little-endian, of length one, in base64.
	Print   string  `json:"print"`
	Seconds float64 `json:"seconds"`
}

func voiceprintsOf(r sqlcgen.Recording) *recordingVoiceprints {
	if len(r.Voiceprints) == 0 {
		return nil
	}
	var v recordingVoiceprints
	if json.Unmarshal(r.Voiceprints, &v) != nil || v.Model == "" || len(v.Prints) == 0 {
		return nil
	}
	return &v
}

// readPrint reads a voiceprint as a service sends it and gives it back at
// length one, or nothing when it is not one: not base64, not a list of
// float32, of a size no model gives, or with a number that is not a number.
func readPrint(encoded string) ([]float32, bool) {
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(raw)%4 != 0 || len(raw) < 4*minPrintSize || len(raw) > 4*maxPrintSize {
		return nil, false
	}
	return floats(raw)
}

// floats reads float32s, little-endian, and brings them to length one.
func floats(raw []byte) ([]float32, bool) {
	if len(raw) == 0 || len(raw)%4 != 0 {
		return nil, false
	}
	v := make([]float32, len(raw)/4)
	var sum float64
	for i := range v {
		f := math.Float32frombits(binary.LittleEndian.Uint32(raw[4*i:]))
		if math.IsNaN(float64(f)) || math.IsInf(float64(f), 0) {
			return nil, false
		}
		v[i] = f
		sum += float64(f) * float64(f)
	}
	norm := math.Sqrt(sum)
	if norm == 0 || math.IsInf(norm, 0) {
		return nil, false
	}
	for i := range v {
		v[i] = float32(float64(v[i]) / norm)
	}
	return v, true
}

func printBytes(v []float32) []byte {
	raw := make([]byte, 4*len(v))
	for i, f := range v {
		binary.LittleEndian.PutUint32(raw[4*i:], math.Float32bits(f))
	}
	return raw
}

// closeness is the cosine between two voiceprints of length one: 1 for the
// same list, about 0 for two strangers. Lists of two sizes are of two
// models, and not close at all.
func closeness(a, b []float32) float64 {
	if len(a) != len(b) {
		return -1
	}
	var dot float64
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
	}
	return dot
}

// kept reads the voiceprints a service sent with a transcript into what the
// recording keeps: the ones that are voiceprints, of speakers the transcript
// has. Nothing, when the service sent none worth keeping.
func keptVoiceprints(res transcribe.Result) *recordingVoiceprints {
	in := res.Voiceprints
	model := ""
	if in != nil {
		model = strings.TrimSpace(in.Model)
	}
	if in == nil || model == "" || utf8.RuneCountInString(model) > maxModelName {
		return nil
	}
	out := &recordingVoiceprints{Model: model, Threshold: in.Threshold, Margin: in.Margin, Prints: map[string]storedPrint{}}
	for _, p := range in.Prints {
		if len(out.Prints) >= maxPrints {
			break
		}
		label := strings.Join(strings.Fields(p.Speaker), " ")
		v, ok := readPrint(p.Print)
		if !ok || label == "" || !slices.Contains(res.Speakers, label) {
			continue
		}
		seconds := p.Seconds
		if math.IsNaN(seconds) || seconds < 0 {
			seconds = 0
		}
		out.Prints[label] = storedPrint{Print: base64.StdEncoding.EncodeToString(printBytes(v)), Seconds: seconds}
	}
	if len(out.Prints) == 0 {
		return nil
	}
	return out
}

// comparable says a service's threshold and margin can be compared by: a
// threshold of nothing would give every stranger the nearest name.
func (v *recordingVoiceprints) comparable() bool {
	return v.Threshold > 0 && v.Threshold < 1 && v.Margin >= 0 && v.Margin < 1
}

type voiceMatch struct {
	label, name string
	score       float64
}

// matchVoices says which of a recording's speakers are people known by
// voice. known is every named voiceprint, by name. A speaker is someone
// known when their voiceprint is as close to one of that person's as the
// threshold asks, and closer by the margin than to any other person's; a
// name goes to one speaker of a recording only, the closest. A speaker who
// is nobody's close match stays the engine's label: a wrong name is worse
// than none.
func matchVoices(v *recordingVoiceprints, known map[string][][]float32, taken []string) []voiceMatch {
	if v == nil || !v.comparable() || len(known) == 0 {
		return nil
	}
	var candidates []voiceMatch
	for label, sp := range v.Prints {
		print, ok := readPrint(sp.Print)
		if !ok {
			continue
		}
		best, second := voiceMatch{label: label, score: -1}, -1.0
		for name, prints := range known {
			score := -1.0
			for _, k := range prints {
				score = math.Max(score, closeness(print, k))
			}
			switch {
			case score > best.score:
				second = best.score
				best.name, best.score = name, score
			case score > second:
				second = score
			}
		}
		if best.name == "" || best.score < v.Threshold || best.score-second < v.Margin {
			continue
		}
		// A name the transcript already uses for someone is not given twice.
		if slices.Contains(taken, best.name) {
			continue
		}
		candidates = append(candidates, best)
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].score != candidates[j].score {
			return candidates[i].score > candidates[j].score
		}
		return candidates[i].label < candidates[j].label
	})
	var out []voiceMatch
	given := map[string]bool{}
	for _, c := range candidates {
		if given[c.name] {
			continue
		}
		given[c.name] = true
		out = append(out, c)
	}
	return out
}

// recognise takes a transcript as the service gave it and gives back the one
// to file: the speakers known by voice to whoever added the recording carry
// their names. It also gives what the recording is to keep of the service's
// voiceprints, and which names were given by voice. A meeting's speakers
// carry their names already, and are left alone.
func (s *Service) recognise(ctx context.Context, row sqlcgen.Recording, res transcribe.Result) (transcribe.Result, *recordingVoiceprints, map[string][]string) {
	if row.Source == SourceMeeting {
		return res, nil, nil
	}
	v := keptVoiceprints(res)
	if v == nil {
		return res, nil, nil
	}
	rows, err := s.store.KnownVoiceprints(ctx, sqlcgen.KnownVoiceprintsParams{UserID: row.UserID, Model: v.Model})
	if err != nil {
		// The transcript is what matters; its speakers can be named by hand.
		s.log.Warn("could not read the known voices", "recording_id", row.ID, "error", err)
		return res, v, nil
	}
	known := map[string][][]float32{}
	for _, k := range rows {
		if p, ok := floats(k.Print); ok {
			known[k.Name] = append(known[k.Name], p)
		}
	}
	matches := matchVoices(v, known, res.Speakers)
	if len(matches) == 0 {
		return res, v, nil
	}
	name := map[string]string{}
	recognised := map[string][]string{}
	for _, m := range matches {
		name[m.label] = m.name
		recognised[m.name] = []string{m.label}
	}
	out := res
	out.Speakers = make([]string, len(res.Speakers))
	for i, sp := range res.Speakers {
		out.Speakers[i] = sp
		if n, ok := name[sp]; ok {
			out.Speakers[i] = n
		}
	}
	out.Segments = make([]transcribe.Segment, len(res.Segments))
	for i, seg := range res.Segments {
		if n, ok := name[strings.Join(strings.Fields(seg.Speaker), " ")]; ok {
			seg.Speaker = n
		}
		out.Segments[i] = seg
	}
	s.log.Info("speakers named by voice", "recording_id", row.ID, "speakers", len(res.Speakers), "named", len(matches))
	return out, v, recognised
}

// keepVoiceprints writes what a recording keeps of its speakers' voices.
func (s *Service) keepVoiceprints(ctx context.Context, row sqlcgen.Recording, v *recordingVoiceprints) {
	var encoded []byte
	if v != nil {
		encoded, _ = json.Marshal(v)
	}
	if encoded == nil && len(row.Voiceprints) == 0 {
		return
	}
	if err := s.store.SetRecordingVoiceprints(ctx, sqlcgen.SetRecordingVoiceprintsParams{ID: row.ID, Voiceprints: encoded}); err != nil {
		s.log.Warn("could not keep a recording's voiceprints", "recording_id", row.ID, "error", err)
	}
}

// remember keeps the voiceprints of a recording's labels under the name a
// person just gave them, or forgets what was kept of them: when the person
// asked for that, and when the name is one of the engine's own labels, which
// names nobody. It says how many voiceprints are kept under the name now.
func (s *Service) remember(ctx context.Context, actor domain.Actor, row sqlcgen.Recording, name string, labels []string, keep bool) int {
	v := voiceprintsOf(row)
	if v == nil {
		return 0
	}
	if slices.Contains(labels, name) {
		keep = false
	}
	kept := 0
	for _, label := range labels {
		p, ok := v.Prints[label]
		if !ok {
			continue
		}
		print, ok := readPrint(p.Print)
		if !ok {
			continue
		}
		var err error
		if keep {
			err = s.store.RememberVoiceprint(ctx, sqlcgen.RememberVoiceprintParams{
				UserID: actor.ID, Name: name, Model: v.Model, Print: printBytes(print), Seconds: p.Seconds,
				RecordingID: &row.ID, Label: label,
			})
			if err == nil {
				kept++
			}
		} else {
			_, err = s.store.ForgetVoiceprintOf(ctx, sqlcgen.ForgetVoiceprintOfParams{UserID: actor.ID, RecordingID: &row.ID, Label: label})
		}
		if err != nil {
			s.log.Warn("could not remember a voice", "recording_id", row.ID, "error", err)
		}
	}
	return kept
}

// voicedSpeakers is the speakers of a transcript, as its page names them
// now, whose voice the recording has a voiceprint of: the ones naming can
// remember.
func voicedSpeakers(row sqlcgen.Recording, meta map[string]any) []string {
	v := voiceprintsOf(row)
	if v == nil {
		return nil
	}
	named, recognised := namedSpeakers(meta[metaNamedSpeakers]), namedSpeakers(meta[metaRecognised])
	var out []string
	for _, sp := range stringList(meta["speakers"]) {
		for _, label := range labelsOf(named, recognised, sp) {
			if _, ok := v.Prints[label]; ok {
				out = append(out, sp)
				break
			}
		}
	}
	return out
}

// Voice is someone a person's CoDNA knows by voice.
type Voice struct {
	Name string `json:"name"`
	// Samples is how many recordings' speakers were given the name.
	Samples int       `json:"samples"`
	Seconds float64   `json:"seconds"`
	NamedAt time.Time `json:"named_at"`
}

func voicesAre(actor domain.Actor) error {
	if actor.ID == uuid.Nil || actor.IsManagement() || actor.WritesAsAgent() {
		return domain.Denied("see the remembered voices", domain.Decision{Reason: "the voices a person named are theirs alone"})
	}
	return nil
}

// Voices lists the people the one asking named, whose voices are remembered.
func (s *Service) Voices(ctx context.Context, actor domain.Actor) ([]Voice, error) {
	if err := voicesAre(actor); err != nil {
		return nil, err
	}
	rows, err := s.store.VoicesOf(ctx, actor.ID)
	if err != nil {
		return nil, err
	}
	out := make([]Voice, 0, len(rows))
	for _, r := range rows {
		out = append(out, Voice{Name: r.Name, Samples: int(r.Samples), Seconds: r.Seconds, NamedAt: r.NamedAt})
	}
	return out, nil
}

// ForgetVoice deletes every voiceprint the one asking keeps under a name.
// Transcripts that carry the name keep it; later recordings will not be
// given it by voice.
func (s *Service) ForgetVoice(ctx context.Context, actor domain.Actor, name string) error {
	if err := voicesAre(actor); err != nil {
		return err
	}
	n, err := s.store.ForgetVoice(ctx, sqlcgen.ForgetVoiceParams{UserID: actor.ID, Name: strings.Join(strings.Fields(name), " ")})
	if err != nil {
		return err
	}
	if n == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// Leaving forgets the voices a person kept as their account is switched off
// (docs/adr/0067): the ones they named, in their own recordings and in ones
// shared with them, and what their recordings kept of each speaker. A
// voiceprint identifies whoever spoke, most of them people other than the
// one leaving, and it was kept for that one person's use alone. A voice
// someone else named in one of their recordings is that someone's, and
// stays. Run in the transaction that deactivates them. Their transcripts
// stay as pages do, names and all.
func Leaving(ctx context.Context, q *sqlcgen.Queries, personID uuid.UUID) error {
	if _, err := q.ForgetVoicesOf(ctx, personID); err != nil {
		return fmt.Errorf("forget the voices they named: %w", err)
	}
	if _, err := q.ForgetRecordingVoiceprintsOf(ctx, personID); err != nil {
		return fmt.Errorf("forget their recordings' voiceprints: %w", err)
	}
	return nil
}
