package api

import (
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/comment"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/reads"
)

// Comments beside a page (docs/adr/0048). A thread is about a quoted passage
// of a page, or the whole page; anyone who can read the page reads and writes
// them. Offsets are in the page's text at `version`, in UTF-16 units, which
// is what a browser counts in.

type commentPersonView struct {
	ID    *uuid.UUID `json:"id,omitempty"`
	Name  string     `json:"name"`
	Agent string     `json:"agent,omitempty"`
	// Tool is the AI tool that wrote it, when one did (adr/0033).
	Tool string `json:"tool,omitempty"`
}

type commentView struct {
	ID        uuid.UUID         `json:"id"`
	Author    commentPersonView `json:"author"`
	Body      string            `json:"body"`
	CreatedAt time.Time         `json:"created_at"`
	EditedAt  *time.Time        `json:"edited_at,omitempty"`
	Deleted   bool              `json:"deleted,omitempty"`
	// Mine says the viewer wrote it, and so may change or delete it.
	Mine bool `json:"mine,omitempty"`
}

type threadView struct {
	ID uuid.UUID `json:"id"`
	// Quote is the passage; null for the whole page.
	Quote *string `json:"quote"`
	// Prefix and Suffix are a little of the text either side of the quote
	// when it was made: how an editor whose text moved on finds it again.
	Prefix     string            `json:"prefix"`
	Suffix     string            `json:"suffix"`
	Start      int               `json:"start"`
	End        int               `json:"end"`
	Detached   bool              `json:"detached"`
	Version    int32             `json:"version"`
	Status     string            `json:"status"`
	OpenedBy   commentPersonView `json:"opened_by"`
	ResolvedBy string            `json:"resolved_by,omitempty"`
	ResolvedAt *time.Time        `json:"resolved_at,omitempty"`
	CreatedAt  time.Time         `json:"created_at"`
	UpdatedAt  time.Time         `json:"updated_at"`
	CanResolve bool              `json:"can_resolve"`
	CanDelete  bool              `json:"can_delete"`
	Comments   []commentView     `json:"comments"`
}

func viewThread(actor domain.Actor, doc document.Document, t comment.Thread) threadView {
	v := threadView{
		ID: t.ID, Prefix: t.Prefix, Suffix: t.Suffix, Start: t.Start, End: t.End, Detached: t.Detached, Version: t.Version, Status: t.Status,
		OpenedBy:   commentPersonView{ID: t.OpenedBy.ID, Name: t.OpenedBy.String(), Agent: t.OpenedBy.Agent},
		ResolvedBy: t.ResolvedBy, ResolvedAt: t.ResolvedAt, CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt,
		Comments: make([]commentView, 0, len(t.Comments)),
	}
	if t.Quote != "" {
		q := t.Quote
		v.Quote = &q
	}
	readOnly := actor.ViewedBy != uuid.Nil
	opener := t.OpenedBy.ID != nil && *t.OpenedBy.ID == actor.ID
	v.CanResolve = !readOnly && (doc.Access.CanWrite || opener)
	v.CanDelete = !readOnly && doc.Access.CanWrite
	for _, c := range t.Comments {
		v.Comments = append(v.Comments, commentView{
			ID: c.ID, Body: c.Body, CreatedAt: c.CreatedAt, EditedAt: c.EditedAt, Deleted: c.Deleted,
			Author: commentPersonView{ID: c.Author.ID, Name: c.Author.String(), Agent: c.Author.Agent, Tool: reads.ToolOf(c.Via)},
			Mine:   !readOnly && !c.Deleted && c.Author.ID != nil && *c.Author.ID == actor.ID,
		})
	}
	return v
}

func (s *Server) commentsOn(w http.ResponseWriter, r *http.Request) bool {
	if s.comments == nil {
		s.fail(w, r, domain.Invalid("comments are not available on this server"))
		return false
	}
	return true
}

func (s *Server) handleDocumentComments(w http.ResponseWriter, r *http.Request) {
	if !s.commentsOn(w, r) {
		return
	}
	actor := ActorFrom(r.Context())
	threads, doc, err := s.comments.Threads(r.Context(), actor, r.PathValue("id"), boolParam(r, "resolved"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]threadView, 0, len(threads))
	for _, t := range threads {
		out = append(out, viewThread(actor, doc, t))
	}
	resolved, err := s.comments.Resolved(r.Context(), doc)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"threads": out, "version": doc.Version, "resolved_count": resolved,
		"can_comment": doc.Address.Space != domain.SpaceRaw && actor.ViewedBy == uuid.Nil,
	})
}

func (s *Server) handleOpenThread(w http.ResponseWriter, r *http.Request) {
	if !s.commentsOn(w, r) {
		return
	}
	var req struct {
		Quote   string `json:"quote"`
		Start   *int   `json:"start"`
		Version int32  `json:"version"`
		Prefix  string `json:"prefix"`
		Suffix  string `json:"suffix"`
		Body    string `json:"body"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	actor := ActorFrom(r.Context())
	t, err := s.comments.Open(r.Context(), actor, r.PathValue("id"), comment.OpenInput{
		Quote: req.Quote, At: req.Start, Version: req.Version, Prefix: req.Prefix, Suffix: req.Suffix, Body: req.Body,
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.writeThread(w, r, http.StatusCreated, t.ID)
}

func (s *Server) handleReplyToThread(w http.ResponseWriter, r *http.Request) {
	id, ok := s.threadID(w, r)
	if !ok {
		return
	}
	var req struct {
		Body string `json:"body"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	if _, _, err := s.comments.Reply(r.Context(), ActorFrom(r.Context()), id, req.Body); err != nil {
		s.fail(w, r, err)
		return
	}
	s.writeThread(w, r, http.StatusCreated, id)
}

func (s *Server) handleResolveThread(w http.ResponseWriter, r *http.Request) {
	id, ok := s.threadID(w, r)
	if !ok {
		return
	}
	if _, err := s.comments.Resolve(r.Context(), ActorFrom(r.Context()), id); err != nil {
		s.fail(w, r, err)
		return
	}
	s.writeThread(w, r, http.StatusOK, id)
}

func (s *Server) handleReopenThread(w http.ResponseWriter, r *http.Request) {
	id, ok := s.threadID(w, r)
	if !ok {
		return
	}
	if _, err := s.comments.Reopen(r.Context(), ActorFrom(r.Context()), id); err != nil {
		s.fail(w, r, err)
		return
	}
	s.writeThread(w, r, http.StatusOK, id)
}

func (s *Server) handleDeleteThread(w http.ResponseWriter, r *http.Request) {
	id, ok := s.threadID(w, r)
	if !ok {
		return
	}
	if err := s.comments.DeleteThread(r.Context(), ActorFrom(r.Context()), id); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleEditComment(w http.ResponseWriter, r *http.Request) {
	id, ok := s.commentID(w, r)
	if !ok {
		return
	}
	var req struct {
		Body string `json:"body"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	t, err := s.comments.Edit(r.Context(), ActorFrom(r.Context()), id, req.Body)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.writeThread(w, r, http.StatusOK, t.ID)
}

// handleDeleteComment answers with the thread as it is left, or with
// {"thread": null} when the comment took its thread with it.
func (s *Server) handleDeleteComment(w http.ResponseWriter, r *http.Request) {
	id, ok := s.commentID(w, r)
	if !ok {
		return
	}
	t, err := s.comments.Delete(r.Context(), ActorFrom(r.Context()), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if t == nil {
		writeJSON(w, http.StatusOK, map[string]any{"thread": nil})
		return
	}
	s.writeThread(w, r, http.StatusOK, t.ID)
}

// handleMyComments is what waits for this person in comments: those that
// mention them, and replies to threads they opened.
func (s *Server) handleMyComments(w http.ResponseWriter, r *http.Request) {
	if !s.commentsOn(w, r) {
		return
	}
	actor := ActorFrom(r.Context())
	list, err := s.comments.Mine(r.Context(), actor, !boolParam(r, "all"), intParam(r, "limit", 50))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	type item struct {
		Kind      string     `json:"kind"`
		Document  refView    `json:"document"`
		Thread    threadView `json:"thread"`
		CommentID uuid.UUID  `json:"comment_id"`
		At        time.Time  `json:"at"`
	}
	out := make([]item, 0, len(list))
	for _, m := range list {
		out = append(out, item{
			Kind: m.Kind, CommentID: m.CommentID, At: m.At,
			Document: refView{ID: m.Document.ID, Address: m.Document.Address.String(), Title: m.Document.Title},
			Thread:   viewThread(actor, m.Document, m.Thread),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"comments": out})
}

func (s *Server) writeThread(w http.ResponseWriter, r *http.Request, status int, id uuid.UUID) {
	actor := ActorFrom(r.Context())
	t, doc, err := s.comments.Thread(r.Context(), actor, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, status, map[string]any{"thread": viewThread(actor, doc, t)})
}

func (s *Server) threadID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	if !s.commentsOn(w, r) {
		return uuid.Nil, false
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.fail(w, r, domain.DeniedRead("thread"))
		return uuid.Nil, false
	}
	return id, true
}

func (s *Server) commentID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	if !s.commentsOn(w, r) {
		return uuid.Nil, false
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.fail(w, r, domain.DeniedRead("comment"))
		return uuid.Nil, false
	}
	return id, true
}
