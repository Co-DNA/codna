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
// apart and calls them Speaker 1 and Speaker 2; the people who were there
// know who they are: whoever added the recording, and the people its
// transcript is shared with. Giving a speaker a name files a version of the
// page in which every paragraph of theirs carries it. The words and the times
// stay the engine's. The voice is remembered with the name, for the one who
// gave it (voices.go).

// maxSpeakerName is how long a speaker's name may be, in characters: what
// the transcription contract allows a speaker (docs/transcription.md).
const maxSpeakerName = 200

// metaNamedSpeakers is the frontmatter field that says which of the engine's
// labels each name a person gave replaced.
const metaNamedSpeakers = "named_speakers"

// NotifyNamed tells whoever added a recording that someone its transcript is
// shared with named speakers in it. Their page gained a version they did not
// make; its history says who was named.
const NotifyNamed = "recording.speakers_named"

// names says the one asking is someone who names speakers at all: a person,
// in person or through their own AI tool in a conversation. Not management,
// not an agent with its own account, not a run nobody watches.
func names(actor domain.Actor) bool {
	return actor.ID != uuid.Nil && !actor.IsManagement() && !actor.WritesAsAgent()
}

// hasTranscript says a recording has speakers to name: its transcript is
// here.
func hasTranscript(r sqlcgen.Recording) bool {
	return r.Status == StatusDone && r.DocumentID != nil && r.IngestionID != nil
}

// canName says whether the one asking may name a recording's speakers: a
// person who can read its transcript, once it is here. Whoever added the
// recording, and the people its page is shared with.
func (s *Service) canName(ctx context.Context, actor domain.Actor, r sqlcgen.Recording) bool {
	if !names(actor) || !hasTranscript(r) {
		return false
	}
	return r.UserID == actor.ID || s.reads(ctx, actor, *r.DocumentID)
}

// reads says the one asking can read a page now, as its grants stand.
func (s *Service) reads(ctx context.Context, actor domain.Actor, docID uuid.UUID) bool {
	readable, err := s.store.Readable(ctx, actor, []uuid.UUID{docID})
	if err != nil {
		s.log.Warn("could not tell who reads a transcript", "document_id", docID, "error", err)
		return false
	}
	return readable[docID]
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

// NameSpeaker gives one speaker of a transcript a name, for someone who can
// read it: whoever added the recording, or a person its page is shared with.
// speaker is the label the page uses now, the engine's or a name given
// before; every paragraph of theirs carries name from then on, as the page's
// next version. Given the name of another speaker, the two become one. Given
// the name a speaker was given by voice, it confirms it. When it was not the
// one who added the recording, that person is told.
//
// With remember, and a recording that came with voiceprints, the speaker's
// voice is kept under the name for the one who gave it, and the name is given
// to that voice in their own later recordings; without, whatever they kept
// of that speaker is forgotten.
func (s *Service) NameSpeaker(ctx context.Context, actor domain.Actor, docID uuid.UUID, speaker, name string, remember bool) (Naming, error) {
	row, err := s.store.RecordingForDocument(ctx, &docID)
	if err != nil {
		return Naming{}, domain.ErrNotFound
	}
	if !names(actor) {
		return Naming{}, domain.Denied("name this speaker", domain.Decision{Reason: "only a person, or their AI tool in a conversation, can say who is speaking"})
	}
	// Someone who cannot read the page is not told there is one.
	if !s.reads(ctx, actor, docID) {
		return Naming{}, domain.ErrNotFound
	}
	if !hasTranscript(row) {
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
	s.tellNamed(ctx, actor, row, doc)
	labels, ok := after[name]
	if !ok {
		// Named back to the engine's own label: nobody's name, so nothing of
		// the voice is kept.
		labels, remember = before, false
	}
	return Naming{Recording: s.view(ctx, actor, row), Voiced: voiced(labels), Remembered: s.remember(ctx, actor, row, name, labels, remember)}, nil
}

// tellNamed tells whoever added a recording that someone else named speakers
// in its transcript: once for each person, until it is read. A page that is
// theirs changed without them, and the names are words put in people's
// mouths; the notice is what lets them look, and name a speaker back.
func (s *Service) tellNamed(ctx context.Context, actor domain.Actor, row sqlcgen.Recording, doc sqlcgen.Document) {
	if row.UserID == actor.ID {
		return
	}
	unread := "unread"
	waiting, err := s.store.ListNotifications(ctx, sqlcgen.ListNotificationsParams{
		RecipientID: row.UserID, Status: &unread, RowLimit: 200,
	})
	if err != nil {
		s.log.Warn("could not tell a recording's owner its speakers were named", "recording_id", row.ID, "error", err)
		return
	}
	by := actor.ID.String()
	for _, n := range waiting {
		if n.Type != NotifyNamed || n.SubjectID == nil || *n.SubjectID != doc.ID {
			continue
		}
		var told struct {
			ByID string `json:"by_id"`
		}
		if json.Unmarshal(n.Payload, &told) == nil && told.ByID == by {
			return
		}
	}
	payload, err := json.Marshal(map[string]any{
		"by_id": by, "by_name": actor.Name, "by_email": actor.Email,
		"document": map[string]any{
			"id":      doc.ID,
			"title":   doc.Title,
			"address": domain.Address{Space: domain.Space(doc.Space), Path: doc.Path, Slug: doc.Slug}.String(),
		},
	})
	if err == nil {
		_, err = s.store.CreateNotification(ctx, sqlcgen.CreateNotificationParams{
			ID: domain.NewID(), RecipientID: row.UserID, Type: NotifyNamed,
			SubjectType: "document", SubjectID: &doc.ID, Payload: payload,
		})
	}
	if err != nil {
		s.log.Warn("could not tell a recording's owner its speakers were named", "recording_id", row.ID, "error", err)
	}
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
