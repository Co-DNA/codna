// Package live tells the pages a person has open that something they can
// see, or something waiting on them, has changed, so a page asks again rather
// than show what it loaded until the next reload.
//
// Postgres says what changed and for whom, from triggers beside the rows
// (db/migrations/00007_live_updates.sql): a share given, changed or taken
// away; a notification raised or answered; a link proposed into a page; a
// page made, moved, renamed or deleted (00042_live_document_lists.sql). One
// connection per process listens, and the hub works out whose pages to wake.
// What a page hears is only that something changed, never what: it asks the
// API again, as its person, and the API decides what they may see.
//
// A stream can also watch one document, the page it has open
// (db/migrations/00018_live_document_changes.sql): it is woken when that
// document has a new version or goes away, and the stream looks the
// document up again, as its person, to say which version is current.
//
// Nothing here is a source of truth, and nothing is queued. A signal missed
// -- the listener reconnecting, a page between streams -- costs a refresh a
// little later, when the page reconnects or comes back into view, so delivery
// is best effort by design.
package live

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/store"
)

// Channel is the Postgres channel the triggers signal on.
const Channel = "codna_live"

// What changed, as a page is told.
const (
	// Access is what someone can see: a share given, changed or taken away,
	// or a page they can see made, moved, renamed, retagged or deleted.
	Access = "access"
	// Inbox is what waits on them: a notification raised or answered, or a
	// link proposed into a page they can edit.
	Inbox = "inbox"
	// Document is the watched document: a new version saved, deleted or
	// restored, quarantined or released. Heard only by streams watching it.
	Document = "document"
	// State is what the watched document keeps of what people change in its
	// dashboard (docs/adr/0042): a key set or taken out. Heard only by
	// streams watching it.
	State = "state"
	// Sources is a data page of the watched document (docs/adr/0042): a new
	// version of one, or one gone. Heard only by streams watching a
	// dashboard that draws from it.
	Sources = "sources"
	// SourceState is what such a data page keeps: a key set or taken out.
	SourceState = "source-state"
	// Comments is the watched document's comments (docs/adr/0048): a
	// thread opened, answered, resolved or deleted. Heard only by streams
	// watching it.
	Comments = "comments"
	// Chat is the person's own chat (docs/adr/0070): an answer started,
	// ended, waiting on them, failed or stopped, or a conversation closed.
	Chat = "chat"
)

// kinds is every What, in the order a page hears them. A Subscription keeps
// what is pending as one bit per kind, by its index here.
var kinds = []string{Access, Inbox, Document, State, Sources, SourceState, Comments, Chat}

// Hub fans signals from Postgres out to the streams of the people they are
// for.
type Hub struct {
	store *store.Store
	log   *slog.Logger
	retry time.Duration

	mu   sync.Mutex
	subs map[uuid.UUID]map[*Subscription]struct{}
	// watching is the streams watching each document.
	watching map[uuid.UUID]map[*Subscription]struct{}
	// sourcing is the streams watching a dashboard that draws from each
	// document, its data page.
	sourcing map[uuid.UUID]map[*Subscription]struct{}

	listening chan struct{} // closed once LISTEN first succeeds
	heard     bool          // whether it has, under mu
	done      chan struct{} // closed when Run returns
}

type Option func(*Hub)

func WithLogger(l *slog.Logger) Option { return func(h *Hub) { h.log = l } }

func New(st *store.Store, opts ...Option) *Hub {
	h := &Hub{
		store:     st,
		log:       slog.Default(),
		retry:     2 * time.Second,
		subs:      map[uuid.UUID]map[*Subscription]struct{}{},
		watching:  map[uuid.UUID]map[*Subscription]struct{}{},
		sourcing:  map[uuid.UUID]map[*Subscription]struct{}{},
		listening: make(chan struct{}),
		done:      make(chan struct{}),
	}
	for _, o := range opts {
		o(h)
	}
	return h
}

// Run listens until the context ends, reconnecting whenever the connection
// drops. When it returns, Done is closed and every stream waiting on it ends:
// a server shutting down waits for its connections to go idle, and a stream
// never does by itself.
func (h *Hub) Run(ctx context.Context) {
	defer close(h.done)
	for ctx.Err() == nil {
		if err := h.listenOnce(ctx); err != nil && ctx.Err() == nil {
			h.log.Warn("live updates listener reconnecting", "error", err)
			select {
			case <-ctx.Done():
			case <-time.After(h.retry):
			}
		}
	}
}

// Listening is closed once the hub first listens. Until then a signal is not
// heard, which a test has to wait out.
func (h *Hub) Listening() <-chan struct{} { return h.listening }

// Done is closed when the hub has stopped.
func (h *Hub) Done() <-chan struct{} { return h.done }

// listenOnce holds a connection of its own rather than one from the pool. It
// is held for the life of the process, and the pool is sized for requests:
// on a small machine it has four connections, the outbox worker already holds
// one, and a second held here would leave half for everybody else.
func (h *Hub) listenOnce(ctx context.Context) error {
	conn, err := pgx.ConnectConfig(ctx, h.store.Pool().Config().ConnConfig)
	if err != nil {
		return err
	}
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = conn.Close(closeCtx)
	}()

	if _, err := conn.Exec(ctx, "LISTEN "+Channel); err != nil {
		return err
	}
	h.listened()

	for {
		n, err := conn.WaitForNotification(ctx)
		if err != nil {
			return err
		}
		h.dispatch(ctx, n.Payload)
	}
}

// listened marks the hub as listening. Listening again after a lost
// connection, everyone is told something changed: whatever was said while
// nobody listened is gone, and asking again for nothing is the cheaper
// mistake.
func (h *Hub) listened() {
	h.mu.Lock()
	again := h.heard
	h.heard = true
	h.mu.Unlock()
	if !again {
		close(h.listening)
		return
	}
	h.signalAll(kinds...)
}

// dispatch reads "<what> <user|group|doc>:<id>" and wakes whoever it is for.
func (h *Hub) dispatch(ctx context.Context, payload string) {
	what, principal, _ := strings.Cut(payload, " ")
	kind, rawID, _ := strings.Cut(principal, ":")
	id, err := uuid.Parse(rawID)
	if err != nil || !slices.Contains(kinds, what) {
		h.log.Warn("live updates: a signal that says nothing", "payload", payload)
		return
	}

	switch kind {
	case "doc":
		h.signalWatching(what, id)
	case "user":
		h.signal(what, id)
	case "group":
		// Everyone has no member rows: every person is in it, so every
		// stream is.
		if id == domain.EveryoneGroupID {
			h.signalAll(what)
			return
		}
		if h.Subscribers() == 0 {
			return // nobody to tell, so nobody to look up
		}
		queryCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		members, err := h.store.GroupMemberIDs(queryCtx, id)
		if err != nil {
			// Every page asking again for nothing beats a member's page
			// missing a share.
			h.log.Warn("live updates: could not list a group's members", "group", id, "error", err)
			h.signalAll(what)
			return
		}
		h.signal(what, members...)
	default:
		h.log.Warn("live updates: a signal for nobody", "payload", payload)
	}
}

// Subscription is one open stream's place in the hub: what changed for its
// person since the stream last looked.
type Subscription struct {
	hub  *Hub
	user uuid.UUID
	// watch is the document this stream watches, or uuid.Nil; under hub.mu.
	watch uuid.UUID
	// sources are the data pages of that document it hears of; under hub.mu.
	sources []uuid.UUID
	// wake has room for one: however many signals arrive before the stream
	// looks, it looks once and finds them all in pending.
	wake    chan struct{}
	pending uint16 // one bit per kind; under hub.mu
}

// Subscribe starts listening for one person. Close it when the stream ends.
func (h *Hub) Subscribe(user uuid.UUID) *Subscription {
	s := &Subscription{hub: h, user: user, wake: make(chan struct{}, 1)}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.subs[user] == nil {
		h.subs[user] = map[*Subscription]struct{}{}
	}
	h.subs[user][s] = struct{}{}
	return s
}

// Watch makes this stream hear of changes to one document, in place of any
// it watched before; uuid.Nil watches none. Whoever watches has to be able
// to read the document, which the hub cannot know: the caller checks.
func (s *Subscription) Watch(doc uuid.UUID) {
	h := s.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	h.unwatch(s)
	s.watch = doc
	if doc == uuid.Nil {
		return
	}
	if h.watching[doc] == nil {
		h.watching[doc] = map[*Subscription]struct{}{}
	}
	h.watching[doc][s] = struct{}{}
}

// WatchWith makes this stream hear of changes to the data pages of the
// document it watches, in place of any it heard of before: a new version of
// one as Sources, and a change to what one keeps as SourceState. As with
// Watch, the caller checks that its person can read them.
func (s *Subscription) WatchWith(sources []uuid.UUID) {
	h := s.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	h.unsource(s)
	if s.watch == uuid.Nil {
		return
	}
	for _, doc := range sources {
		if doc == uuid.Nil || doc == s.watch || slices.Contains(s.sources, doc) {
			continue
		}
		s.sources = append(s.sources, doc)
		if h.sourcing[doc] == nil {
			h.sourcing[doc] = map[*Subscription]struct{}{}
		}
		h.sourcing[doc][s] = struct{}{}
	}
}

// unsource takes s out of the index of the data pages it hears of, under
// h.mu.
func (h *Hub) unsource(s *Subscription) {
	for _, doc := range s.sources {
		delete(h.sourcing[doc], s)
		if len(h.sourcing[doc]) == 0 {
			delete(h.sourcing, doc)
		}
	}
	s.sources = nil
}

// Watching is the document this stream watches, or uuid.Nil.
func (s *Subscription) Watching() uuid.UUID {
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()
	return s.watch
}

// unwatch takes s out of the index of what it watches, under h.mu.
func (h *Hub) unwatch(s *Subscription) {
	h.unsource(s)
	if s.watch == uuid.Nil {
		return
	}
	delete(h.watching[s.watch], s)
	if len(h.watching[s.watch]) == 0 {
		delete(h.watching, s.watch)
	}
	s.watch = uuid.Nil
}

// Changed fires when there may be something to Take.
func (s *Subscription) Changed() <-chan struct{} { return s.wake }

// Take returns what changed since it was last called, and forgets it. A
// stream watching no document hears nothing of documents or of what they
// keep, whatever woke it.
func (s *Subscription) Take() []string {
	s.hub.mu.Lock()
	pending := s.pending
	s.pending = 0
	if s.watch == uuid.Nil {
		pending &^= bitsOf(Document, State, Sources, SourceState, Comments)
	}
	// Nor does one that draws from no data page hear of any.
	if len(s.sources) == 0 {
		pending &^= bitsOf(Sources, SourceState)
	}
	s.hub.mu.Unlock()

	var out []string
	for i, what := range kinds {
		if pending&(1<<i) != 0 {
			out = append(out, what)
		}
	}
	return out
}

// Close stops listening. Safe to call more than once.
func (s *Subscription) Close() {
	h := s.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	h.unwatch(s)
	delete(h.subs[s.user], s)
	if len(h.subs[s.user]) == 0 {
		delete(h.subs, s.user)
	}
}

// Subscribers is how many streams are open in this process.
func (h *Hub) Subscribers() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for _, subs := range h.subs {
		n += len(subs)
	}
	return n
}

func (h *Hub) signal(what string, users ...uuid.UUID) {
	bits := bitsOf(what)
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, u := range users {
		for s := range h.subs[u] {
			s.mark(bits)
		}
	}
}

func (h *Hub) signalWatching(what string, doc uuid.UUID) {
	bits := bitsOf(what)
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.watching[doc] {
		s.mark(bits)
	}
	// And the streams watching a dashboard that draws from it.
	var as string
	switch what {
	case Document:
		as = Sources
	case State:
		as = SourceState
	default:
		return
	}
	for s := range h.sourcing[doc] {
		s.mark(bitsOf(as))
	}
}

func (h *Hub) signalAll(what ...string) {
	bits := bitsOf(what...)
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, subs := range h.subs {
		for s := range subs {
			s.mark(bits)
		}
	}
}

func bitsOf(what ...string) uint16 {
	var bits uint16
	for _, w := range what {
		bits |= 1 << slices.Index(kinds, w)
	}
	return bits
}

// mark records what changed and wakes the stream, under hub.mu. A stream
// that takes between two marks can find the wake-up of the second with
// nothing left to take; it looks, finds nothing, and waits again.
func (s *Subscription) mark(bits uint16) {
	s.pending |= bits
	select {
	case s.wake <- struct{}{}:
	default:
	}
}
