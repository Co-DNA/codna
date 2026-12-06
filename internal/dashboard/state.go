package dashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/attachment"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/markdown"
	"github.com/Co-DNA/codna/internal/outbox"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// What a dashboard keeps of what people change in it (docs/adr/0042): a
// JSON value under each key, beside the page and not in it. A change is no
// version of the page. Whoever can edit the page changes its state; whoever
// can read it sees it.
//
// A drawing asks for a change through the page around it, as the person
// looking. A drawing is somebody's code, so what it asks for is done only if
// its publisher could do it themselves: the one rule of 0042.

const (
	// MaxStateBytes is all a page keeps: its keys and their values, as text.
	MaxStateBytes = 256 << 10
	// MaxStateValueBytes is one value.
	MaxStateValueBytes = 16 << 10
	// MaxStateKeyChars is one key.
	MaxStateKeyChars = 128
	// MaxStateKeys is how many keys a page keeps, and MaxStateChanges how
	// many one request changes.
	MaxStateKeys    = 2000
	MaxStateChanges = 100
	// stateChangesAMinute is how often one person changes one page's state.
	// A drawing asks in their name, and one that asked without end would
	// otherwise write without end.
	stateChangesAMinute = 60
)

// EventStateChanged is raised whenever what a page keeps changes, once for
// each request however many keys it changes (docs/adr/0055). Its subject is
// the page whose state changed; its payload says which keys, as they now are,
// and which drawing asked, when one did. An automation hears it.
const EventStateChanged = "state.changed"

// Kept is one key of a page's state.
type Kept struct {
	Key   string
	Value json.RawMessage
	// ChangedBy is who had the dashboard open when the key was last changed,
	// or who changed it themselves; nil once they are gone.
	ChangedBy     *uuid.UUID
	ChangedByName string
	ChangedAt     time.Time
}

// State is what a page keeps, as someone who can read the page sees it.
type State struct {
	Document document.Document
	Keys     []Kept
	// Bytes is how much of MaxStateBytes is used.
	Bytes int64
	// Editable says the actor may change it themselves.
	Editable bool
}

// Change is one change to a page's state.
type Change struct {
	Key string
	// Value is what the key becomes; null, or nothing, takes it out.
	Value json.RawMessage
	// Add, set, adds a number to the key in place of setting Value.
	Add *float64
}

// By says on whose word a change is made.
type By struct {
	// Drawing is the name of the drawing that asked (dashboard.html), when
	// one did, through the page around it. Empty when the person, or an AI
	// tool working for them, asked themselves.
	Drawing string
	// On is the data page whose state the drawing asked to change, by the
	// name its own page gives it (docs/adr/0042). Empty for its own page's.
	On string
}

// StateOf is what the page ref keeps, if the actor can read the page.
func (s *Service) StateOf(ctx context.Context, actor domain.Actor, ref string) (State, error) {
	doc, err := s.docs.Get(ctx, actor, ref)
	if err != nil {
		return State{}, err
	}
	return s.stateOf(ctx, doc)
}

func (s *Service) stateOf(ctx context.Context, doc document.Document) (State, error) {
	rows, err := s.store.DocumentState(ctx, doc.ID)
	if err != nil {
		return State{}, fmt.Errorf("load the state of %s: %w", doc.Address, err)
	}
	out := State{Document: doc, Keys: make([]Kept, 0, len(rows)), Editable: doc.Access.CanWrite}
	for _, r := range rows {
		k := Kept{Key: r.Key, Value: r.Value, ChangedBy: r.ChangedBy, ChangedAt: r.ChangedAt}
		if r.ChangedByName != nil {
			k.ChangedByName = *r.ChangedByName
		}
		out.Bytes += int64(len(r.Key) + len(r.Value))
		out.Keys = append(out.Keys, k)
	}
	return out, nil
}

// ChangeState makes changes to what the page ref keeps, all of them or none,
// as the actor, and answers with the keys as they then are (a key taken out
// has no value). The actor must be able to edit the page; asked by a
// drawing, so must whoever published that drawing.
func (s *Service) ChangeState(ctx context.Context, actor domain.Actor, ref string, changes []Change, by By) ([]Kept, error) {
	if len(changes) == 0 {
		return nil, domain.Invalid("say what to keep: a key and its value")
	}
	if len(changes) > MaxStateChanges {
		return nil, domain.Invalid("at most %d changes at once, and this gives %d", MaxStateChanges, len(changes))
	}
	for i := range changes {
		if err := checkChange(&changes[i]); err != nil {
			return nil, err
		}
	}
	doc, err := s.mayChangeState(ctx, actor, ref, by)
	if err != nil {
		return nil, err
	}
	if !s.stateRate.allow(actor.ID, doc.ID, time.Now()) {
		return nil, domain.Invalid("too many changes to what %s keeps: at most %d a minute", doc.Address, stateChangesAMinute)
	}

	who := &actor.ID
	now := time.Now().UTC()
	out := make([]Kept, 0, len(changes))
	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		out = out[:0]
		var changed []stateChange
		if err := q.LockDocumentState(ctx, doc.ID); err != nil {
			return fmt.Errorf("lock the state of %s: %w", doc.Address, err)
		}
		for _, c := range changes {
			kept := Kept{Key: c.Key, ChangedBy: who, ChangedByName: actor.Name, ChangedAt: now}
			switch {
			case c.Add != nil:
				value, err := q.AddDocumentState(ctx, sqlcgen.AddDocumentStateParams{
					DocumentID: doc.ID, Key: c.Key, By: *c.Add, ChangedBy: who,
				})
				if err != nil {
					return fmt.Errorf("add to %q in the state of %s: %w", c.Key, doc.Address, err)
				}
				kept.Value = value
			case c.Value == nil:
				key := c.Key
				gone, err := q.ForgetDocumentState(ctx, sqlcgen.ForgetDocumentStateParams{DocumentID: doc.ID, Key: &key})
				if err != nil {
					return fmt.Errorf("take %q out of the state of %s: %w", c.Key, doc.Address, err)
				}
				if gone == 0 {
					// Not there: answered, but no change to tell of.
					out = append(out, kept)
					continue
				}
			default:
				if err := q.RememberDocumentState(ctx, sqlcgen.RememberDocumentStateParams{
					DocumentID: doc.ID, Key: c.Key, Value: c.Value, ChangedBy: who,
				}); err != nil {
					return fmt.Errorf("keep %q in the state of %s: %w", c.Key, doc.Address, err)
				}
				kept.Value = c.Value
			}
			out = append(out, kept)
			changed = append(changed, stateChange{Key: c.Key, Value: kept.Value})
		}
		size, err := q.DocumentStateSize(ctx, doc.ID)
		if err != nil {
			return fmt.Errorf("measure the state of %s: %w", doc.Address, err)
		}
		if size.Keys > MaxStateKeys {
			return domain.Invalid("%s would keep %d keys, and a page keeps at most %d: take some out first",
				doc.Address, size.Keys, MaxStateKeys)
		}
		if size.Bytes > MaxStateBytes {
			return domain.Invalid("%s would keep %d KB, and a page keeps at most %d KB: take something out first",
				doc.Address, (size.Bytes+1023)/1024, MaxStateBytes>>10)
		}
		return stateChanged(ctx, q, doc, actor, changed, by.Drawing)
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// stateChange is one key a request changed, as the event tells of it: its
// value now, or null once taken out.
type stateChange struct {
	Key   string          `json:"key"`
	Value json.RawMessage `json:"value"`
}

// stateChanged raises EventStateChanged for the keys a request changed, in
// its transaction (q): nothing, when it changed none. A change made while an
// automation runs carries how deep its cascade is, as every write does.
func stateChanged(ctx context.Context, q *sqlcgen.Queries, doc document.Document, actor domain.Actor, changed []stateChange, drawing string) error {
	if len(changed) == 0 {
		return nil
	}
	for i := range changed {
		if changed[i].Value == nil {
			changed[i].Value = json.RawMessage("null")
		}
	}
	state := map[string]any{"changes": changed}
	if drawing != "" {
		state["drawing"] = drawing
	}
	payload, err := json.Marshal(outbox.StampChainDepth(ctx, map[string]any{"state": state}))
	if err != nil {
		return err
	}
	var by *uuid.UUID
	if actor.ID != uuid.Nil {
		by = &actor.ID
	}
	if _, err := q.AppendEvent(ctx, sqlcgen.AppendEventParams{
		ID: domain.NewID(), EventType: EventStateChanged, SubjectType: "document", SubjectID: &doc.ID,
		DocumentID: &doc.ID, ActorID: by, Payload: payload,
	}); err != nil {
		return fmt.Errorf("tell of the change to what %s keeps: %w", doc.Address, err)
	}
	return nil
}

// ClearState takes one key out of what the page ref keeps, or, with no key,
// all of them: a person's own act, for whoever can edit the page. It answers
// with how many keys went.
func (s *Service) ClearState(ctx context.Context, actor domain.Actor, ref string, key *string) (int64, error) {
	doc, err := s.mayChangeState(ctx, actor, ref, By{})
	if err != nil {
		return 0, err
	}
	var gone int64
	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		if err := q.LockDocumentState(ctx, doc.ID); err != nil {
			return fmt.Errorf("lock the state of %s: %w", doc.Address, err)
		}
		// Which keys go, for the event that tells of it.
		held, err := q.DocumentState(ctx, doc.ID)
		if err != nil {
			return fmt.Errorf("load the state of %s: %w", doc.Address, err)
		}
		var changed []stateChange
		for _, k := range held {
			if key == nil || k.Key == *key {
				changed = append(changed, stateChange{Key: k.Key})
			}
		}
		gone, err = q.ForgetDocumentState(ctx, sqlcgen.ForgetDocumentStateParams{DocumentID: doc.ID, Key: key})
		if err != nil {
			return fmt.Errorf("clear the state of %s: %w", doc.Address, err)
		}
		return stateChanged(ctx, q, doc, actor, changed, "")
	})
	return gone, err
}

// mayChangeState is the page ref, if the actor may change what it keeps:
// they can edit it, and, when a drawing asks, so can its publisher.
func (s *Service) mayChangeState(ctx context.Context, actor domain.Actor, ref string, by By) (document.Document, error) {
	doc, err := s.docs.Get(ctx, actor, ref)
	if err != nil {
		return document.Document{}, err
	}
	if by.On != "" {
		// A data page's state, through a drawing of this page: reading this
		// page is enough, and the data page says who edits it.
		if by.Drawing == "" {
			return document.Document{}, domain.Invalid("a data page's state is changed through a drawing: say which")
		}
		file, err := s.shown(ctx, actor, doc, by.Drawing)
		if err != nil {
			return document.Document{}, err
		}
		return s.sourceToChange(ctx, actor, doc, file, by.On)
	}
	if !doc.Access.CanWrite {
		return document.Document{}, fmt.Errorf(
			"cannot change what %s keeps (only someone who can edit the page changes it): %w", doc.Address, domain.ErrForbidden)
	}
	if by.Drawing == "" {
		return doc, nil
	}
	file, err := s.shown(ctx, actor, doc, by.Drawing)
	if err != nil {
		return document.Document{}, err
	}
	if why := s.publisherMayEdit(ctx, actor, doc, file); why != "" {
		return document.Document{}, fmt.Errorf("cannot change what %s keeps (%s): %w", doc.Address, why, domain.ErrForbidden)
	}
	return doc, nil
}

// shown is the drawing named name, if the page shows it now. A drawing the
// page showed before, or one of another page, asks for nothing.
//
// The file must be the page's own. A page can link to another page's
// drawing, which is never framed; found by its name alone, that file would
// lend this page's drawing the rights of whoever published the other one.
func (s *Service) shown(ctx context.Context, actor domain.Actor, doc document.Document, name string) (attachment.Attachment, error) {
	for _, d := range markdown.Drawings(doc.Content) {
		found, err := s.files.FindIn(ctx, actor, doc.ID.String(), d.Href)
		if err == nil && found.DocumentID == doc.ID && found.IsDrawing() && found.Name == name && shows(doc, found) {
			return found, nil
		}
	}
	return attachment.Attachment{}, domain.Invalid("%s does not show a drawing named %q now", doc.Address, name)
}

// publisherMayEdit says why a drawing may not change its page for the actor,
// or "" when it may: whoever published it must be able to edit the page now.
// A drawing does only what both the person looking and its publisher may do
// (docs/adr/0042), so it gives its publisher nothing they did not have.
func (s *Service) publisherMayEdit(ctx context.Context, actor domain.Actor, doc document.Document, file attachment.Attachment) string {
	publisher, why := s.publisher(ctx, actor, file)
	if publisher == nil {
		return why
	}
	if publisher.ID == actor.ID {
		return ""
	}
	theirs, err := s.docs.Get(ctx, *publisher, doc.ID.String())
	if err != nil || !theirs.Access.CanWrite {
		return "whoever published its drawing can no longer edit this page: " + publishAgain
	}
	return ""
}

const publishAgain = "anyone who can edit the page can publish the drawing again as their own"

// publisher is whoever published a drawing, as the policy sees them now, or
// nil with why not: they are gone, or no longer active. When that is the
// actor themselves, it is the actor as given.
func (s *Service) publisher(ctx context.Context, actor domain.Actor, file attachment.Attachment) (*domain.Actor, string) {
	if file.CreatedBy == nil {
		return nil, "whoever published its drawing is no longer here: " + publishAgain
	}
	if *file.CreatedBy == actor.ID {
		return &actor, ""
	}
	publisher, err := s.actorOf(ctx, *file.CreatedBy)
	if err != nil {
		return nil, "whoever published its drawing could not be looked up"
	}
	if publisher == nil {
		return nil, "whoever published its drawing is no longer active here: " + publishAgain
	}
	return publisher, ""
}

// actorOf is a person or an agent as the policy sees them now: their groups
// and the agents they answer for, as at sign-in. Nil for someone who is not
// active, or is neither.
func (s *Service) actorOf(ctx context.Context, id uuid.UUID) (*domain.Actor, error) {
	user, err := s.store.GetUser(ctx, id)
	if store.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load user: %w", err)
	}
	if !user.IsActive {
		return nil, nil
	}
	a := domain.Actor{ID: user.ID, Email: user.Email, Name: user.Name}
	switch domain.Kind(user.Kind) {
	case domain.KindPerson:
		a.Kind = domain.KindPerson
		if a.GroupIDs, err = s.store.GroupIDsForUser(ctx, user.ID); err != nil {
			return nil, fmt.Errorf("load groups: %w", err)
		}
		if a.StewardOf, err = s.store.AgentIDsResponsibleFor(ctx, user.ID); err != nil {
			return nil, fmt.Errorf("load the agents they answer for: %w", err)
		}
	case domain.KindAgent:
		// An agent is in no group (docs/adr/0021).
		a.Kind = domain.KindAgent
	default:
		return nil, nil
	}
	return &a, nil
}

// checkChange refuses a change that could not be kept, and tidies the rest:
// a value is stored as compact JSON, and null means take the key out.
func checkChange(c *Change) error {
	if err := checkStateKey(c.Key); err != nil {
		return err
	}
	if c.Add != nil {
		if math.IsNaN(*c.Add) || math.IsInf(*c.Add, 0) {
			return domain.Invalid("what is added to %q must be a number", c.Key)
		}
		c.Value = nil
		return nil
	}
	value := bytes.TrimSpace(c.Value)
	if len(value) == 0 || string(value) == "null" {
		c.Value = nil
		return nil
	}
	tooBig := func(n int) error {
		return domain.Invalid("the value of %q is %d KB, and a value is at most %d KB", c.Key, (n+1023)/1024, MaxStateValueBytes>>10)
	}
	// Escapes can make text several times its size as sent, never more.
	if len(value) > 8*MaxStateValueBytes {
		return tooBig(len(value))
	}
	// Read and written again, so what is kept is what Postgres will take:
	// half of a surrogate pair, which JSON allows and Postgres refuses,
	// becomes the replacement character, as a browser would show it.
	dec := json.NewDecoder(bytes.NewReader(value))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return domain.Invalid("the value of %q is not JSON", c.Key)
	}
	if _, err := dec.Token(); err != io.EOF {
		return domain.Invalid("the value of %q is not one JSON value", c.Key)
	}
	grows, why := stateValueCost(v)
	if why != "" {
		return domain.Invalid("the value of %q %s", c.Key, why)
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return domain.Invalid("the value of %q is not JSON", c.Key)
	}
	kept := bytes.TrimRight(out.Bytes(), "\n")
	// Measured as Postgres will keep it: it writes a number out in full, so
	// 1e300 is three hundred digits there.
	if len(kept)+grows > MaxStateValueBytes {
		return tooBig(len(kept) + grows)
	}
	c.Value = kept
	return nil
}

// stateValueCost walks a value read from JSON. It says why the value cannot
// be kept, or "" and how many bytes longer Postgres will write its numbers
// than they were sent.
func stateValueCost(v any) (grows int, why string) {
	switch t := v.(type) {
	case string:
		// Postgres keeps no NUL in text.
		if strings.ContainsRune(t, 0) {
			return 0, "holds a NUL character, which cannot be kept"
		}
	case json.Number:
		f, err := strconv.ParseFloat(string(t), 64)
		if err != nil || math.IsInf(f, 0) || math.IsNaN(f) {
			return 0, "holds a number too large to keep"
		}
		if n := writtenOut(string(t)) - len(t); n > 0 {
			grows += n
		}
	case []any:
		for _, item := range t {
			g, w := stateValueCost(item)
			if w != "" {
				return 0, w
			}
			grows += g
		}
	case map[string]any:
		for k, item := range t {
			if strings.ContainsRune(k, 0) {
				return 0, "holds a NUL character, which cannot be kept"
			}
			g, w := stateValueCost(item)
			if w != "" {
				return 0, w
			}
			grows += g
		}
	}
	return grows, ""
}

// writtenOut is about how long Postgres writes a number: without an
// exponent, every digit and every zero.
func writtenOut(number string) int {
	mantissa, exp, has := strings.Cut(strings.ToLower(number), "e")
	if !has {
		return len(number)
	}
	e, err := strconv.Atoi(exp)
	if err != nil {
		return len(number)
	}
	if e < 0 {
		e = -e
	}
	return len(mantissa) + e + 2
}

func checkStateKey(key string) error {
	switch {
	case strings.TrimSpace(key) == "":
		return domain.Invalid("a key cannot be empty")
	case utf8.RuneCountInString(key) > MaxStateKeyChars:
		return domain.Invalid("a key is at most %d characters", MaxStateKeyChars)
	case !utf8.ValidString(key):
		return domain.Invalid("a key must be text")
	case key == "__proto__":
		// A drawing keeps its state in a plain object, where this name is
		// not a key like the others.
		return domain.Invalid("a key cannot be __proto__")
	}
	for _, r := range key {
		if unicode.IsControl(r) {
			return domain.Invalid("a key cannot hold a control character")
		}
	}
	return nil
}

// stateRate counts one person's changes to one page's state, a minute at a
// time. In memory: an instance is one process, and a count lost at a
// restart costs nothing.
type stateRate struct {
	mu   sync.Mutex
	seen map[rateKey]*rateCount
}

type rateKey struct{ user, doc uuid.UUID }

type rateCount struct {
	since time.Time
	n     int
}

func (r *stateRate) allow(user, doc uuid.UUID, now time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.seen == nil {
		r.seen = map[rateKey]*rateCount{}
	}
	// Minutes long over are dropped once there are many, so the map is no
	// bigger than who has been changing things lately.
	if len(r.seen) > 4096 {
		for k, c := range r.seen {
			if now.Sub(c.since) >= time.Minute {
				delete(r.seen, k)
			}
		}
	}
	k := rateKey{user, doc}
	c := r.seen[k]
	if c == nil || now.Sub(c.since) >= time.Minute {
		r.seen[k] = &rateCount{since: now, n: 1}
		return true
	}
	if c.n >= stateChangesAMinute {
		return false
	}
	c.n++
	return true
}
