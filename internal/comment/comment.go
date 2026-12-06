// Package comment is comments on a page (docs/adr/0048): threads on a quoted
// passage of a page, or on the whole page, kept beside it and never in its
// text. Anyone who can read a page reads its comments and may add one;
// whoever opened a thread and the page's editors resolve it; the page's
// editors may delete a thread. A thread whose passage is gone from the page
// is detached: it stays, with the text it was about, until it is resolved.
package comment

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// The states of a thread.
const (
	Open     = "open"
	Resolved = "resolved"
)

// EventCreated is the outbox event a new comment appends: what an automation
// on comment.created hears.
const EventCreated = "comment.created"

// Notifications a comment raises.
const (
	NotifyMention  = "comment.mention"
	NotifyReply    = "comment.reply"
	NotifyResolved = "comment.resolved"
)

// Limits. An agent can comment faster than anyone reads.
const (
	MaxBodyBytes      = 8 << 10
	MaxQuoteBytes     = 1 << 10
	MaxOpenThreads    = 200
	MaxThreadComments = 500
	MaxPerMinute      = 50
	MaxAgentPerDay    = 1000
	MaxMentions       = 20
)

type Service struct {
	store *store.Store
	docs  *document.Service
	now   func() time.Time
}

func New(st *store.Store, docs *document.Service) *Service {
	return &Service{store: st, docs: docs, now: time.Now}
}

// Person is who wrote a comment, opened a thread or resolved it.
type Person struct {
	ID    *uuid.UUID
	Name  string
	Email string
	// Agent is the agent's slug, when an agent wrote it.
	Agent string
}

// String names them as a reader reads it.
func (p Person) String() string {
	switch {
	case p.Agent != "":
		return "agent:" + p.Agent
	case p.Name != "":
		return p.Name
	case p.Email != "":
		return p.Email
	}
	return "someone no longer here"
}

// Thread is a discussion on a page.
type Thread struct {
	ID         uuid.UUID
	DocumentID uuid.UUID
	// Quote is the passage it is about; empty for the whole page.
	Quote          string
	Prefix, Suffix string
	BaseVersion    int32
	// At is where the quote is in the page's text now, as a byte offset,
	// and Detached says it is not there any more. Neither means anything
	// for a thread on the whole page.
	At       int
	Detached bool
	// Start and End are where the quote is, in the UTF-16 units a browser
	// counts in: what the web pages mark.
	Start, End int
	// Version is the page's version At is about.
	Version    int32
	Status     string
	OpenedBy   Person
	ResolvedBy string
	ResolvedAt *time.Time
	CreatedAt  time.Time
	UpdatedAt  time.Time
	Comments   []Comment
}

// WholePage says the thread is about the page, not a passage of it.
func (t Thread) WholePage() bool { return t.Quote == "" }

// Comment is one comment in a thread.
type Comment struct {
	ID       uuid.UUID
	ThreadID uuid.UUID
	Author   Person
	Body     string
	// Via is the AI tool that wrote it, as an edit records one
	// (docs/adr/0033): "mcp:Claude". Empty for the web pages.
	Via       string
	CreatedAt time.Time
	EditedAt  *time.Time
	Deleted   bool
}

// OpenInput is a new thread.
type OpenInput struct {
	// Quote is the exact text of the page it is about; empty for the whole
	// page.
	Quote string
	// At is where the quote starts in the page's text at Version, in UTF-16
	// units, when the commenter's page knows (the web pages). Without it, a
	// quote must appear once on the page, or Prefix and Suffix say which.
	At      *int
	Version int32
	Prefix  string
	Suffix  string
	Body    string
}

/* ------------------------------------------------------------ reading -- */

// Threads is a page's threads, open ones first, each with its comments and
// where its passage is now. Resolved threads only when asked for.
func (s *Service) Threads(ctx context.Context, actor domain.Actor, ref string, resolved bool) ([]Thread, document.Document, error) {
	doc, err := s.docs.Get(ctx, actor, ref)
	if err != nil {
		return nil, document.Document{}, err
	}
	rows, err := s.store.CommentThreadsForDocument(ctx, sqlcgen.CommentThreadsForDocumentParams{
		DocumentID: doc.ID, IncludeResolved: resolved,
	})
	if err != nil {
		return nil, doc, fmt.Errorf("list comments: %w", err)
	}
	threads, err := s.withComments(ctx, doc, rows)
	return threads, doc, err
}

// Resolved is how many threads on a page are resolved: what a list of the
// open ones offers to show.
func (s *Service) Resolved(ctx context.Context, doc document.Document) (int, error) {
	n, err := s.store.CountResolvedCommentThreads(ctx, doc.ID)
	if err != nil {
		return 0, fmt.Errorf("count resolved comments: %w", err)
	}
	return int(n), nil
}

// Counts is how many threads on a page are open, and how many of those are
// detached: the line get_document adds.
func (s *Service) Counts(ctx context.Context, doc document.Document) (open, detached int, err error) {
	rows, err := s.store.CommentThreadsForDocument(ctx, sqlcgen.CommentThreadsForDocumentParams{DocumentID: doc.ID})
	if err != nil {
		return 0, 0, fmt.Errorf("count comments: %w", err)
	}
	for _, r := range rows {
		t := s.anchored(ctx, doc, threadOf(r))
		open++
		if t.Detached {
			detached++
		}
	}
	return open, detached, nil
}

// Thread is one thread, with its comments, for someone who can read its page.
func (s *Service) Thread(ctx context.Context, actor domain.Actor, id uuid.UUID) (Thread, document.Document, error) {
	row, doc, err := s.thread(ctx, actor, id)
	if err != nil {
		return Thread{}, doc, err
	}
	return s.reload(ctx, doc, row.ID)
}

// Mention is a comment that named someone, or a reply to a thread they
// opened: what list_comments and pending_decisions show with no page given.
type Mention struct {
	Kind     string // "mention" or "reply"
	Document document.Document
	Thread   Thread
	// CommentID is the comment that mentioned them; for a reply, the
	// thread's latest.
	CommentID uuid.UUID
	At        time.Time
}

// Mine is the comments that mention this person, and the open threads they
// opened that someone answered, newest first, on pages they can still read.
func (s *Service) Mine(ctx context.Context, actor domain.Actor, openOnly bool, limit int32) ([]Mention, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	mentions, err := s.store.CommentsMentioning(ctx, sqlcgen.CommentsMentioningParams{
		UserID: actor.ID, OpenOnly: openOnly, RowLimit: limit,
	})
	if err != nil {
		return nil, fmt.Errorf("list mentions: %w", err)
	}
	answered, err := s.store.ThreadsAnsweredFor(ctx, sqlcgen.ThreadsAnsweredForParams{UserID: &actor.ID, RowLimit: limit})
	if err != nil {
		return nil, fmt.Errorf("list answered threads: %w", err)
	}
	docs := map[uuid.UUID]*document.Document{}
	readable := func(id uuid.UUID) (document.Document, bool) {
		if d, seen := docs[id]; seen {
			return deref(d), d != nil
		}
		d, err := s.docs.Get(ctx, actor, id.String())
		if err != nil {
			docs[id] = nil
			return document.Document{}, false
		}
		docs[id] = &d
		return d, true
	}
	var out []Mention
	seen := map[uuid.UUID]bool{}
	for _, m := range mentions {
		doc, ok := readable(m.DocumentID)
		if !ok {
			continue
		}
		t, _, err := s.reload(ctx, doc, m.ThreadID)
		if err != nil {
			continue
		}
		seen[m.ThreadID] = true
		out = append(out, Mention{Kind: "mention", Document: doc, Thread: t, CommentID: m.CommentID, At: m.CreatedAt})
	}
	for _, a := range answered {
		if seen[a.ThreadID] {
			continue
		}
		doc, ok := readable(a.DocumentID)
		if !ok {
			continue
		}
		t, _, err := s.reload(ctx, doc, a.ThreadID)
		if err != nil || len(t.Comments) == 0 {
			continue
		}
		out = append(out, Mention{Kind: "reply", Document: doc, Thread: t, CommentID: t.Comments[len(t.Comments)-1].ID, At: a.AnsweredAt})
	}
	sortMentions(out)
	if len(out) > int(limit) {
		out = out[:limit]
	}
	return out, nil
}

/* ------------------------------------------------------------ writing -- */

// Open starts a thread on a passage of a page, or on the whole page, with
// its first comment.
func (s *Service) Open(ctx context.Context, actor domain.Actor, ref string, in OpenInput) (Thread, error) {
	doc, err := s.docs.Get(ctx, actor, ref)
	if err != nil {
		return Thread{}, err
	}
	if err := mayComment(actor, doc); err != nil {
		return Thread{}, err
	}
	body, err := checkBody(in.Body)
	if err != nil {
		return Thread{}, err
	}
	var quote *string
	var at *int32
	prefix, suffix := "", ""
	if in.Quote != "" {
		if strings.TrimSpace(in.Quote) == "" {
			return Thread{}, domain.Invalid("quote some text of the page, or leave the quote out to comment on the whole page")
		}
		if len(in.Quote) > MaxQuoteBytes {
			return Thread{}, domain.Invalid("a quote takes at most %d bytes: quote less, and say more in the comment", MaxQuoteBytes)
		}
		found, err := place(doc, in)
		if err != nil {
			return Thread{}, err
		}
		q, a := in.Quote, int32(found)
		quote, at = &q, &a
		prefix, suffix = surroundings(doc.Content, found, len(in.Quote))
	}
	open, err := s.store.CountOpenCommentThreads(ctx, doc.ID)
	if err != nil {
		return Thread{}, fmt.Errorf("count threads: %w", err)
	}
	if open >= MaxOpenThreads {
		return Thread{}, domain.Conflict("%s already has %d open threads, the most there can be: resolve some first", doc.Address, open)
	}
	if err := s.withinRate(ctx, actor); err != nil {
		return Thread{}, err
	}
	mentioned, err := s.mentions(ctx, actor, doc, body)
	if err != nil {
		return Thread{}, err
	}

	id := domain.NewID()
	var c sqlcgen.Comment
	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		if _, err := q.CreateCommentThread(ctx, sqlcgen.CreateCommentThreadParams{
			ID: id, DocumentID: doc.ID, Quote: quote, Prefix: prefix, Suffix: suffix,
			BaseVersion: doc.Version, AnchorAt: at, OpenedBy: &actor.ID,
		}); err != nil {
			return err
		}
		var err error
		c, err = q.CreateComment(ctx, sqlcgen.CreateCommentParams{
			ID: domain.NewID(), ThreadID: id, AuthorID: &actor.ID, Body: body, Via: domain.ViaPtr(ctx, actor),
		})
		if err != nil {
			return err
		}
		return s.told(ctx, q, actor, doc, id, deref(quote), c, mentioned, uuid.Nil, false)
	})
	if err != nil {
		return Thread{}, fmt.Errorf("open the thread: %w", err)
	}
	t, _, err := s.reload(ctx, doc, id)
	return t, err
}

// Reply adds a comment to a thread.
func (s *Service) Reply(ctx context.Context, actor domain.Actor, threadID uuid.UUID, body string) (Thread, Comment, error) {
	row, doc, err := s.thread(ctx, actor, threadID)
	if err != nil {
		return Thread{}, Comment{}, err
	}
	if err := mayComment(actor, doc); err != nil {
		return Thread{}, Comment{}, err
	}
	body, err = checkBody(body)
	if err != nil {
		return Thread{}, Comment{}, err
	}
	n, err := s.store.CountCommentsInThread(ctx, threadID)
	if err != nil {
		return Thread{}, Comment{}, fmt.Errorf("count comments: %w", err)
	}
	if n >= MaxThreadComments {
		return Thread{}, Comment{}, domain.Conflict("this thread has %d comments, the most one can have: start another", n)
	}
	if err := s.withinRate(ctx, actor); err != nil {
		return Thread{}, Comment{}, err
	}
	mentioned, err := s.mentions(ctx, actor, doc, body)
	if err != nil {
		return Thread{}, Comment{}, err
	}
	var c sqlcgen.Comment
	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		var err error
		c, err = q.CreateComment(ctx, sqlcgen.CreateCommentParams{
			ID: domain.NewID(), ThreadID: threadID, AuthorID: &actor.ID, Body: body, Via: domain.ViaPtr(ctx, actor),
		})
		if err != nil {
			return err
		}
		if err := q.TouchCommentThread(ctx, threadID); err != nil {
			return err
		}
		opener := uuid.Nil
		if row.OpenedBy != nil {
			opener = *row.OpenedBy
		}
		return s.told(ctx, q, actor, doc, threadID, deref(row.Quote), c, mentioned, opener, true)
	})
	if err != nil {
		return Thread{}, Comment{}, fmt.Errorf("reply: %w", err)
	}
	t, _, err := s.reload(ctx, doc, threadID)
	if err != nil {
		return Thread{}, Comment{}, err
	}
	for _, cm := range t.Comments {
		if cm.ID == c.ID {
			return t, cm, nil
		}
	}
	return t, Comment{ID: c.ID, ThreadID: threadID, Body: c.Body, CreatedAt: c.CreatedAt}, nil
}

// Resolve marks a thread dealt with: its opener, or anyone who can edit the
// page, may.
func (s *Service) Resolve(ctx context.Context, actor domain.Actor, threadID uuid.UUID) (Thread, error) {
	row, doc, err := s.thread(ctx, actor, threadID)
	if err != nil {
		return Thread{}, err
	}
	if err := mayResolve(actor, doc, row); err != nil {
		return Thread{}, err
	}
	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		if _, err := q.ResolveCommentThread(ctx, sqlcgen.ResolveCommentThreadParams{ID: threadID, ResolvedBy: &actor.ID}); err != nil {
			return err
		}
		if row.OpenedBy == nil || *row.OpenedBy == actor.ID {
			return nil
		}
		return notify(ctx, q, *row.OpenedBy, NotifyResolved, threadID, actor, doc, deref(row.Quote), "")
	})
	if store.IsNotFound(err) {
		return Thread{}, domain.Conflict("this thread is already resolved")
	}
	if err != nil {
		return Thread{}, fmt.Errorf("resolve: %w", err)
	}
	t, _, err := s.reload(ctx, doc, threadID)
	return t, err
}

// Reopen opens a resolved thread again: the same people as may resolve it.
func (s *Service) Reopen(ctx context.Context, actor domain.Actor, threadID uuid.UUID) (Thread, error) {
	row, doc, err := s.thread(ctx, actor, threadID)
	if err != nil {
		return Thread{}, err
	}
	if err := mayResolve(actor, doc, row); err != nil {
		return Thread{}, err
	}
	if _, err := s.store.ReopenCommentThread(ctx, threadID); store.IsNotFound(err) {
		return Thread{}, domain.Conflict("this thread is already open")
	} else if err != nil {
		return Thread{}, fmt.Errorf("reopen: %w", err)
	}
	t, _, err := s.reload(ctx, doc, threadID)
	return t, err
}

// DeleteThread takes a thread and its comments away: the page's editors may,
// to keep it tidy.
func (s *Service) DeleteThread(ctx context.Context, actor domain.Actor, threadID uuid.UUID) error {
	_, doc, err := s.thread(ctx, actor, threadID)
	if err != nil {
		return err
	}
	if !doc.Access.CanWrite || actor.ViewedBy != uuid.Nil {
		return domain.Denied("delete this thread", domain.Decision{Reason: domain.Reason("deleting a thread is for those who can edit " + doc.Address.String())})
	}
	return s.store.DeleteCommentThread(ctx, threadID)
}

// Edit changes a comment's text: only its author may. It says it was changed.
func (s *Service) Edit(ctx context.Context, actor domain.Actor, commentID uuid.UUID, body string) (Thread, error) {
	c, doc, err := s.own(ctx, actor, commentID)
	if err != nil {
		return Thread{}, err
	}
	body, err = checkBody(body)
	if err != nil {
		return Thread{}, err
	}
	if _, err := s.mentions(ctx, actor, doc, body); err != nil {
		return Thread{}, err
	}
	if _, err := s.store.UpdateCommentBody(ctx, sqlcgen.UpdateCommentBodyParams{ID: c.ID, Body: body}); store.IsNotFound(err) {
		return Thread{}, domain.Conflict("this comment was deleted")
	} else if err != nil {
		return Thread{}, fmt.Errorf("change the comment: %w", err)
	}
	t, _, err := s.reload(ctx, doc, c.ThreadID)
	return t, err
}

// Delete takes a comment of one's own away. The first comment of a thread
// others answered stays as "deleted"; the first comment of a thread nobody
// answered takes the thread with it. The thread, or nil when it went too.
func (s *Service) Delete(ctx context.Context, actor domain.Actor, commentID uuid.UUID) (*Thread, error) {
	c, doc, err := s.own(ctx, actor, commentID)
	if err != nil {
		return nil, err
	}
	t, _, err := s.reload(ctx, doc, c.ThreadID)
	if err != nil {
		return nil, err
	}
	first := len(t.Comments) > 0 && t.Comments[0].ID == c.ID
	switch {
	case first && len(t.Comments) == 1:
		if err := s.store.DeleteCommentThread(ctx, c.ThreadID); err != nil {
			return nil, fmt.Errorf("delete the comment: %w", err)
		}
		return nil, nil
	case first:
		err = s.store.MarkCommentDeleted(ctx, c.ID)
	default:
		err = s.store.DeleteComment(ctx, c.ID)
	}
	if err != nil {
		return nil, fmt.Errorf("delete the comment: %w", err)
	}
	t, _, err = s.reload(ctx, doc, c.ThreadID)
	return &t, err
}

/* ------------------------------------------------------------ helpers -- */

// thread loads a thread and its page, as the actor: one on a page they
// cannot read does not exist, as far as they are concerned.
func (s *Service) thread(ctx context.Context, actor domain.Actor, id uuid.UUID) (sqlcgen.CommentThread, document.Document, error) {
	row, err := s.store.GetCommentThread(ctx, id)
	if store.IsNotFound(err) {
		return row, document.Document{}, domain.DeniedRead("thread")
	}
	if err != nil {
		return row, document.Document{}, fmt.Errorf("load thread: %w", err)
	}
	doc, err := s.docs.Get(ctx, actor, row.DocumentID.String())
	if err != nil {
		return row, document.Document{}, domain.DeniedRead("thread")
	}
	return row, doc, nil
}

// own loads a comment its author may change or delete.
func (s *Service) own(ctx context.Context, actor domain.Actor, id uuid.UUID) (sqlcgen.Comment, document.Document, error) {
	c, err := s.store.GetComment(ctx, id)
	if store.IsNotFound(err) {
		return c, document.Document{}, domain.DeniedRead("comment")
	}
	if err != nil {
		return c, document.Document{}, fmt.Errorf("load comment: %w", err)
	}
	_, doc, err := s.thread(ctx, actor, c.ThreadID)
	if err != nil {
		return c, doc, domain.DeniedRead("comment")
	}
	if c.AuthorID == nil || *c.AuthorID != actor.ID || actor.ViewedBy != uuid.Nil {
		return c, doc, domain.Denied("change this comment", domain.Decision{Reason: "only its author may"})
	}
	if c.DeletedAt != nil {
		return c, doc, domain.Conflict("this comment was deleted")
	}
	return c, doc, nil
}

func mayComment(actor domain.Actor, doc document.Document) error {
	switch {
	case actor.IsManagement():
		return domain.Denied("comment", domain.Decision{Reason: domain.ReasonManagement})
	case actor.ViewedBy != uuid.Nil:
		return domain.Denied("comment", domain.Decision{Reason: "seeing a page as an agent sees it is only reading"})
	case doc.Address.Space == domain.SpaceRaw:
		return domain.Invalid("%s is in raw, which is evidence: nobody writes in it or beside it", doc.Address)
	}
	return nil
}

func mayResolve(actor domain.Actor, doc document.Document, row sqlcgen.CommentThread) error {
	if actor.ViewedBy != uuid.Nil || actor.IsManagement() {
		return domain.Denied("resolve this thread", domain.Decision{Reason: "only its opener and the page's editors may"})
	}
	if doc.Access.CanWrite || (row.OpenedBy != nil && *row.OpenedBy == actor.ID) {
		return nil
	}
	return domain.Denied("resolve this thread", domain.Decision{Reason: domain.Reason("only whoever opened it and those who can edit " + doc.Address.String() + " may")})
}

func checkBody(body string) (string, error) {
	body = strings.TrimSpace(body)
	if body == "" {
		return "", domain.Invalid("a comment cannot be empty")
	}
	if len(body) > MaxBodyBytes {
		return "", domain.Invalid("a comment takes at most %d bytes", MaxBodyBytes)
	}
	if !utf8.ValidString(body) {
		return "", domain.Invalid("a comment must be text")
	}
	return body, nil
}

// place finds where a new thread's quote is on the page as it is now.
func place(doc document.Document, in OpenInput) (int, error) {
	text := doc.Content
	if in.At != nil && (in.Version == 0 || in.Version == doc.Version) {
		if b := byteAt(text, *in.At); b >= 0 && strings.HasPrefix(text[b:], in.Quote) {
			return b, nil
		}
	}
	switch n := occurrences(text, in.Quote); {
	case n == 0:
		return 0, domain.Invalid("that text is not on %s as it is now (v%d): quote it exactly as the page has it, or save first", doc.Address, doc.Version)
	case n == 1:
		return strings.Index(text, in.Quote), nil
	case in.Prefix != "" || in.Suffix != "":
		at, _ := locate(text, in.Quote, in.Prefix, in.Suffix, -1)
		return at, nil
	default:
		return 0, domain.Invalid("that text appears %d times on %s: quote more of it, so it says which", n, doc.Address)
	}
}

func (s *Service) withinRate(ctx context.Context, actor domain.Actor) error {
	n, err := s.store.CountCommentsSince(ctx, sqlcgen.CountCommentsSinceParams{AuthorID: &actor.ID, Since: s.now().Add(-time.Minute)})
	if err != nil {
		return fmt.Errorf("count comments: %w", err)
	}
	if n >= MaxPerMinute {
		return domain.Conflict("%d comments in the last minute is the most there can be: wait a moment", n)
	}
	if actor.WritesAsAgent() {
		n, err := s.store.CountCommentsSince(ctx, sqlcgen.CountCommentsSinceParams{AuthorID: &actor.ID, Since: s.now().Add(-24 * time.Hour)})
		if err != nil {
			return fmt.Errorf("count comments: %w", err)
		}
		if n >= MaxAgentPerDay {
			return domain.Conflict("%d comments in a day is the most an agent can write", n)
		}
	}
	return nil
}

// mentionRE finds @someone@example.com, @group:slug and @agent:slug.
var mentionRE = regexp.MustCompile(`(?:^|[^\w.@])@((?:group|agent):[a-z0-9][a-z0-9-]*|[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,})`)

// mentioned is someone a comment mentioned who can read the page.
type mentioned struct {
	user  sqlcgen.User
	agent bool
}

// mentions resolves who a comment mentions, refusing one who cannot read the
// page: commenting shares nothing. A group is its members who can read it.
func (s *Service) mentions(ctx context.Context, actor domain.Actor, doc document.Document, body string) ([]mentioned, error) {
	var out []mentioned
	seen := map[uuid.UUID]bool{actor.ID: true}
	refs := map[string]bool{}
	for _, m := range mentionRE.FindAllStringSubmatch(body, -1) {
		ref := strings.TrimRight(m[1], ".")
		if refs[strings.ToLower(ref)] {
			continue
		}
		refs[strings.ToLower(ref)] = true
		if len(refs) > MaxMentions {
			return nil, domain.Invalid("a comment mentions at most %d people and groups", MaxMentions)
		}
		users, group, err := s.resolve(ctx, ref)
		if err != nil {
			return nil, err
		}
		// A person or agent who is not here, is switched off, or cannot read
		// the page is refused in the same words: which of those it is is not
		// the commenter's to learn from a mention.
		if !group && (len(users) == 0 || !users[0].IsActive || !s.canRead(ctx, users[0], doc)) {
			return nil, domain.Invalid("a mention of %s would reach nobody who can read %s: share the page with them first", ref, doc.Address)
		}
		reached := 0
		for _, u := range users {
			if !u.IsActive || !s.canRead(ctx, u, doc) {
				continue
			}
			reached++
			if seen[u.ID] {
				continue
			}
			seen[u.ID] = true
			out = append(out, mentioned{user: u, agent: u.Kind == string(domain.KindAgent)})
		}
		if group && reached == 0 {
			return nil, domain.Invalid("nobody in %s can read %s, so a mention would reach nobody", ref, doc.Address)
		}
	}
	return out, nil
}

func (s *Service) resolve(ctx context.Context, ref string) ([]sqlcgen.User, bool, error) {
	lower := strings.ToLower(ref)
	switch {
	case strings.HasPrefix(lower, "group:"):
		slug := strings.TrimPrefix(lower, "group:")
		g, err := s.store.GetGroupBySlug(ctx, slug)
		if store.IsNotFound(err) {
			return nil, true, domain.Invalid("no group %q to mention", slug)
		}
		if err != nil {
			return nil, true, fmt.Errorf("find group %s: %w", slug, err)
		}
		if g.ID == domain.EveryoneGroupID {
			return nil, true, domain.Invalid("everyone cannot be mentioned: name the people, or a group")
		}
		members, err := s.store.GroupMembers(ctx, g.ID)
		if err != nil {
			return nil, true, fmt.Errorf("list group:%s: %w", slug, err)
		}
		users := make([]sqlcgen.User, 0, len(members))
		for _, m := range members {
			users = append(users, sqlcgen.User{ID: m.ID, Email: m.Email, Name: m.Name, IsActive: m.IsActive, Kind: m.Kind})
		}
		return users, true, nil
	case strings.HasPrefix(lower, "agent:"):
		a, err := s.store.GetAgentBySlug(ctx, strings.TrimPrefix(lower, "agent:"))
		if store.IsNotFound(err) {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, fmt.Errorf("find %s: %w", ref, err)
		}
		u, err := s.store.GetUser(ctx, a.UserID)
		if err != nil {
			return nil, false, fmt.Errorf("find %s: %w", ref, err)
		}
		return []sqlcgen.User{u}, false, nil
	}
	u, err := s.store.GetUserByEmail(ctx, ref)
	if store.IsNotFound(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("find %s: %w", ref, err)
	}
	return []sqlcgen.User{u}, false, nil
}

// canRead asks whether a person or agent could open the page themself.
func (s *Service) canRead(ctx context.Context, u sqlcgen.User, doc document.Document) bool {
	groups, err := s.store.GroupIDsForUser(ctx, u.ID)
	if err != nil {
		return false
	}
	kind := domain.KindPerson
	if u.Kind == string(domain.KindAgent) {
		kind = domain.KindAgent
	}
	_, err = s.docs.Get(ctx, domain.Actor{ID: u.ID, Email: u.Email, Name: u.Name, Kind: kind, GroupIDs: groups}, doc.ID.String())
	return err == nil
}

// told records what a new comment tells: the people it mentions and, for a
// reply, whoever opened the thread, in their inboxes; and the outbox event
// automations on comment.created hear. Agents are not sent notifications:
// they read their mentions with list_comments.
func (s *Service) told(ctx context.Context, q *sqlcgen.Queries, actor domain.Actor, doc document.Document,
	threadID uuid.UUID, quote string, c sqlcgen.Comment, who []mentioned, opener uuid.UUID, reply bool) error {
	notified := map[uuid.UUID]bool{actor.ID: true}
	mentionsOut := make([]map[string]any, 0, len(who))
	for _, m := range who {
		if err := q.AddCommentMention(ctx, sqlcgen.AddCommentMentionParams{CommentID: c.ID, UserID: m.user.ID}); err != nil {
			return err
		}
		entry := map[string]any{"id": m.user.ID.String(), "email": m.user.Email, "name": m.user.Name}
		if m.agent {
			entry["agent"] = true
		}
		mentionsOut = append(mentionsOut, entry)
		if m.agent || notified[m.user.ID] {
			continue
		}
		notified[m.user.ID] = true
		if err := notify(ctx, q, m.user.ID, NotifyMention, threadID, actor, doc, quote, c.Body); err != nil {
			return err
		}
	}
	if reply && opener != uuid.Nil && !notified[opener] {
		if u, err := q.GetUser(ctx, opener); err == nil && u.Kind == string(domain.KindPerson) && u.IsActive {
			if err := notify(ctx, q, opener, NotifyReply, threadID, actor, doc, quote, c.Body); err != nil {
				return err
			}
		}
	}
	payload, err := json.Marshal(map[string]any{
		"comment": map[string]any{
			"id": c.ID.String(), "thread": threadID.String(), "text": c.Body, "quote": quote,
			"reply": reply, "mentions": mentionsOut,
		},
	})
	if err != nil {
		return err
	}
	_, err = q.AppendEvent(ctx, sqlcgen.AppendEventParams{
		ID: domain.NewID(), EventType: EventCreated, SubjectType: "comment", SubjectID: &c.ID,
		DocumentID: &doc.ID, ActorID: &actor.ID, Payload: payload,
	})
	return err
}

func notify(ctx context.Context, q *sqlcgen.Queries, to uuid.UUID, kind string, threadID uuid.UUID,
	actor domain.Actor, doc document.Document, quote, body string) error {
	payload := map[string]any{
		"thread_id": threadID.String(),
		"document": map[string]any{
			"id": doc.ID.String(), "address": doc.Address.String(), "title": doc.Title,
		},
		"by_name": actor.Name,
		"quote":   excerpt(quote, 140),
	}
	if body != "" {
		payload["excerpt"] = excerpt(body, 280)
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = q.CreateNotification(ctx, sqlcgen.CreateNotificationParams{
		ID: domain.NewID(), RecipientID: to, Type: kind, SubjectType: "comment_thread", SubjectID: &threadID, Payload: raw,
	})
	return err
}

func excerpt(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// reload reads one thread of a page again, with its comments.
func (s *Service) reload(ctx context.Context, doc document.Document, id uuid.UUID) (Thread, document.Document, error) {
	rows, err := s.store.CommentThreadsByID(ctx, []uuid.UUID{id})
	if err != nil {
		return Thread{}, doc, fmt.Errorf("load thread: %w", err)
	}
	if len(rows) == 0 || rows[0].DocumentID != doc.ID {
		return Thread{}, doc, domain.DeniedRead("thread")
	}
	threads, err := s.withComments(ctx, doc, []sqlcgen.CommentThreadsForDocumentRow{sqlcgen.CommentThreadsForDocumentRow(rows[0])})
	if err != nil || len(threads) == 0 {
		return Thread{}, doc, err
	}
	return threads[0], doc, nil
}

func (s *Service) withComments(ctx context.Context, doc document.Document, rows []sqlcgen.CommentThreadsForDocumentRow) ([]Thread, error) {
	if len(rows) == 0 {
		return []Thread{}, nil
	}
	ids := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	cs, err := s.store.CommentsInThreads(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("load comments: %w", err)
	}
	byThread := map[uuid.UUID][]Comment{}
	for _, c := range cs {
		cm := Comment{
			ID: c.ID, ThreadID: c.ThreadID, Body: c.Body, CreatedAt: c.CreatedAt, EditedAt: c.EditedAt,
			Deleted: c.DeletedAt != nil,
			Author:  Person{ID: c.AuthorID, Name: c.AuthorName, Email: c.AuthorEmail, Agent: c.AuthorAgent},
		}
		if c.Via != nil {
			cm.Via = *c.Via
		}
		byThread[c.ThreadID] = append(byThread[c.ThreadID], cm)
	}
	out := make([]Thread, 0, len(rows))
	for _, r := range rows {
		t := s.anchored(ctx, doc, threadOf(r))
		if t.Quote != "" && !t.Detached {
			t.Start, t.End = t.AtUTF16(doc.Content)
		}
		t.OpenedBy = Person{ID: r.OpenedBy, Name: r.OpenerName, Email: r.OpenerEmail, Agent: r.OpenerAgent}
		t.ResolvedBy = r.ResolverName
		t.Comments = byThread[r.ID]
		if t.Comments == nil {
			t.Comments = []Comment{}
		}
		out = append(out, t)
	}
	return out, nil
}

func threadOf(r sqlcgen.CommentThreadsForDocumentRow) sqlcgen.CommentThread {
	return sqlcgen.CommentThread{
		ID: r.ID, DocumentID: r.DocumentID, Quote: r.Quote, Prefix: r.Prefix, Suffix: r.Suffix,
		BaseVersion: r.BaseVersion, AnchorVersion: r.AnchorVersion, AnchorAt: r.AnchorAt, OpenedBy: r.OpenedBy,
		Status: r.Status, ResolvedBy: r.ResolvedBy, ResolvedAt: r.ResolvedAt, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

// anchored says where a thread's quote is in the page as it is now. A
// thread last placed in an older version is looked for again, and where it
// was found is kept, so the next look starts from there.
func (s *Service) anchored(ctx context.Context, doc document.Document, r sqlcgen.CommentThread) Thread {
	t := Thread{
		ID: r.ID, DocumentID: r.DocumentID, Quote: deref(r.Quote), Prefix: r.Prefix, Suffix: r.Suffix,
		BaseVersion: r.BaseVersion, Version: doc.Version, Status: r.Status, ResolvedAt: r.ResolvedAt,
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
	if t.Quote == "" {
		return t
	}
	text := doc.Content
	if r.AnchorVersion == doc.Version {
		if r.AnchorAt != nil && int(*r.AnchorAt) <= len(text) && strings.HasPrefix(text[*r.AnchorAt:], t.Quote) {
			t.At = int(*r.AnchorAt)
			return t
		}
		if r.AnchorAt == nil {
			t.Detached = true
			return t
		}
	}
	hint := -1
	if r.AnchorAt != nil {
		hint = int(*r.AnchorAt)
	}
	at, ok := locate(text, t.Quote, r.Prefix, r.Suffix, hint)
	var stored *int32
	if ok {
		t.At = at
		a := int32(at)
		stored = &a
	} else {
		t.Detached = true
	}
	if r.AnchorVersion < doc.Version {
		// Best effort: a failure only means the next read looks again.
		_ = s.store.SetCommentThreadAnchor(ctx, sqlcgen.SetCommentThreadAnchorParams{
			ID: r.ID, AnchorVersion: doc.Version, AnchorAt: stored,
		})
	}
	return t
}

// AtUTF16 is where the quote starts and ends in the page's text, in the
// UTF-16 units a browser counts in.
func (t Thread) AtUTF16(text string) (start, end int) {
	start = utf16At(text, t.At)
	return start, start + utf16At(t.Quote, len(t.Quote))
}

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

func sortMentions(m []Mention) {
	for i := 1; i < len(m); i++ {
		for j := i; j > 0 && m[j].At.After(m[j-1].At); j-- {
			m[j], m[j-1] = m[j-1], m[j]
		}
	}
}
