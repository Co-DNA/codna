package recording

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/ingest"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// Naming a transcript's speakers (docs/adr/0067). The engine tells voices
// apart and calls them Speaker 1 and Speaker 2; whoever added the recording
// knows who they are. Giving a speaker a name files a version of the page in
// which every paragraph of theirs carries it. The words and the times stay
// the engine's. The voice is remembered with the name (voices.go).

// maxSpeakerName is how long a speaker's name may be, in characters: what
// the transcription contract allows a speaker (docs/transcription.md).
const maxSpeakerName = 200

// metaNamedSpeakers is the frontmatter field that says which of the engine's
// labels each name a person gave replaced.
const metaNamedSpeakers = "named_speakers"

// canName says whether the one asking may name a recording's speakers: a
// person, whose recording it is, once its transcript is here.
func canName(actor domain.Actor, r sqlcgen.Recording) bool {
	return r.UserID == actor.ID && actor.ID != uuid.Nil && !actor.IsManagement() && !actor.WritesAsAgent() &&
		r.Status == StatusDone && r.DocumentID != nil && r.IngestionID != nil
}

// Naming is what giving a speaker a name did.
type Naming struct {
	Recording Recording
	// Voiced is whether the recording has a voiceprint of that speaker: only
	// then can their voice be remembered.
	Voiced bool
	// Remembered is how many voiceprints of this recording are kept under
	// the name now, for the name to be given by voice in later recordings.
	Remembered int
}

// NameSpeaker gives one speaker of a transcript a name, for whoever added
// the recording. speaker is the label the page uses now, the engine's or a
// name given before; every paragraph of theirs carries name from then on, as
// the page's next version. Given the name of another speaker, the two become
// one. Given the name a speaker was given by voice, it confirms it.
//
// With remember, and a recording that came with voiceprints, the speaker's
// voice is kept under the name, and the name is given to that voice in the
// same person's later recordings; without, whatever was kept of that speaker
// is forgotten.
func (s *Service) NameSpeaker(ctx context.Context, actor domain.Actor, docID uuid.UUID, speaker, name string, remember bool) (Naming, error) {
	row, err := s.store.RecordingForDocument(ctx, &docID)
	if err != nil {
		return Naming{}, domain.ErrNotFound
	}
	if actor.ID == uuid.Nil || actor.IsManagement() || actor.WritesAsAgent() {
		return Naming{}, domain.Denied("name this speaker", domain.Decision{Reason: "only a person, or their AI tool in a conversation, can say who is speaking"})
	}
	if row.UserID != actor.ID {
		return Naming{}, domain.Denied("name this speaker", domain.Decision{Reason: "only whoever added the recording can name its speakers"})
	}
	if !canName(actor, row) {
		return Naming{}, domain.Invalid("this recording has no transcript yet, so there is nobody to name")
	}
	doc, err := s.store.GetDocument(ctx, docID)
	if err != nil || doc.DeletedAt != nil {
		return Naming{}, domain.ErrNotFound
	}
	meta := map[string]any{}
	_ = json.Unmarshal(doc.FrontmatterExtra, &meta)

	speaker = strings.Join(strings.Fields(speaker), " ")
	speakers := stringList(meta["speakers"])
	if !slices.Contains(speakers, speaker) {
		return Naming{}, domain.Invalid("nobody in this transcript is called %q; its speakers are %s", speaker, strings.Join(speakers, ", "))
	}
	name = strings.Join(strings.Fields(name), " ")
	switch {
	case name == "":
		return Naming{}, domain.Invalid("a speaker needs a name")
	case utf8.RuneCountInString(name) > maxSpeakerName:
		return Naming{}, domain.Invalid("a speaker's name can be %d characters at most", maxSpeakerName)
	}
	named, recognised := namedSpeakers(meta[metaNamedSpeakers]), namedSpeakers(meta[metaRecognised])
	prints := voiceprintsOf(row)
	voiced := func(labels []string) bool {
		return prints != nil && slices.ContainsFunc(labels, func(l string) bool { _, ok := prints.Prints[l]; return ok })
	}
	if _, byVoice := recognised[speaker]; name == speaker && !byVoice {
		// They are called that already. What is remembered of them may change.
		labels := labelsOf(named, recognised, speaker)
		return Naming{Recording: s.view(ctx, actor, row), Voiced: voiced(labels), Remembered: s.remember(ctx, actor, row, name, labels, remember)}, nil
	}

	before := labelsOf(named, recognised, speaker)
	after := namedAfter(named, recognised, speakers, speaker, name)
	meta["speakers"] = renamed(speakers, speaker, name)
	if len(after) > 0 {
		meta[metaNamedSpeakers] = after
	} else {
		delete(meta, metaNamedSpeakers)
	}
	// A name a person gave is theirs from here on, not the voice's.
	delete(recognised, speaker)
	delete(recognised, name)
	if len(recognised) > 0 {
		meta[metaRecognised] = recognised
	} else {
		delete(meta, metaRecognised)
	}
	// The version says when it was filed, not when the one before it was.
	delete(meta, "ingested_at")
	summary := fmt.Sprintf("%s named %s", speaker, name)
	if name == speaker {
		summary = fmt.Sprintf("%s confirmed", name)
	}
	if _, err := s.ingest.RevisePage(ctx, actor, doc.ID, doc.Version, ingest.Page{
		IngestionID: *row.IngestionID, Title: doc.Title, Content: renameSpeaker(doc.Content, speaker, name), Meta: meta,
	}, summary); err != nil {
		return Naming{}, err
	}
	labels, ok := after[name]
	if !ok {
		// Named back to the engine's own label: nobody's name, so nothing of
		// the voice is kept.
		labels, remember = before, false
	}
	return Naming{Recording: s.view(ctx, actor, row), Voiced: voiced(labels), Remembered: s.remember(ctx, actor, row, name, labels, remember)}, nil
}

// renameSpeaker gives every paragraph that opens with one speaker's label
// another: `**Speaker 1** (0:05) …` becomes `**Nino Beridze** (0:05) …`.
// Nothing else in the page changes: Render writes a paragraph to a line, so
// only a line that opens exactly as Render opens one is a speaker's.
func renameSpeaker(content, from, to string) string {
	open := "**" + escapeLabel(from) + "** ("
	lines := strings.Split(content, "\n")
	for i, line := range lines {
		rest, ok := strings.CutPrefix(line, open)
		if !ok || !opensWithClock(rest) {
			continue
		}
		lines[i] = "**" + escapeLabel(to) + "** (" + rest
	}
	return strings.Join(lines, "\n")
}

// opensWithClock says s opens with a time as Clock writes one, closed by the
// bracket Render puts after it: `0:05) `, `1:02:34) `.
func opensWithClock(s string) bool {
	end := strings.Index(s, ") ")
	if end < 3 {
		return false
	}
	colons := 0
	for _, c := range s[:end] {
		switch {
		case c == ':':
			colons++
		case c < '0' || c > '9':
			return false
		}
	}
	return colons == 1 || colons == 2
}

// renamed is the speakers with one of them called something else, each named
// once, in the order each first speaks.
func renamed(speakers []string, from, to string) []string {
	out := make([]string, 0, len(speakers))
	for _, sp := range speakers {
		if sp == from {
			sp = to
		}
		if !slices.Contains(out, sp) {
			out = append(out, sp)
		}
	}
	return out
}

// labelsOf is the engine's labels a speaker stands for: the ones a person or
// a voice gave the name to, or the speaker itself, when it is still the
// engine's label.
func labelsOf(named, recognised map[string][]string, speaker string) []string {
	if labels, ok := named[speaker]; ok {
		return labels
	}
	if labels, ok := recognised[speaker]; ok {
		return labels
	}
	return []string{speaker}
}

// namedAfter is which of the engine's labels each name a person gave stands
// for, once speaker is called name. A speaker nobody has named stands for
// itself, and is left out; so is one named back to the label it had. A name
// that was given by voice until now is the person's from here on.
func namedAfter(named, recognised map[string][]string, speakers []string, speaker, name string) map[string][]string {
	labels := []string{}
	if slices.Contains(speakers, name) {
		// Someone already carries the name: the two become one speaker.
		labels = append(labels, labelsOf(named, recognised, name)...)
	}
	for _, l := range labelsOf(named, recognised, speaker) {
		if !slices.Contains(labels, l) {
			labels = append(labels, l)
		}
	}
	out := map[string][]string{}
	for k, v := range named {
		if k != speaker && k != name {
			out[k] = v
		}
	}
	if len(labels) != 1 || labels[0] != name {
		out[name] = labels
	}
	return out
}

// stringList reads a frontmatter list of words, as JSON gives it back.
func stringList(v any) []string {
	items, _ := v.([]any)
	out := make([]string, 0, len(items))
	for _, it := range items {
		if s, ok := it.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// namedSpeakers reads the frontmatter's named speakers, as JSON gives them
// back.
func namedSpeakers(v any) map[string][]string {
	out := map[string][]string{}
	m, _ := v.(map[string]any)
	for name, labels := range m {
		if l := stringList(labels); len(l) > 0 {
			out[name] = l
		}
	}
	return out
}
