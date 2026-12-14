package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/chat"
	"github.com/Co-DNA/codna/internal/domain"
)

// A person's chat (adr/0050). Sending a message, and deciding on a change
// the chat asked about, answer as server-sent events: what the model writes
// as it comes, each tool call as it starts and how it went, and how the
// answer ended. The answer runs on the server (adr/0070): closing the
// stream stops following it, not the answer, and the conversation's own
// stream follows it again from the last event a window had. Management sets budgets and sees what each person spent,
// never what anyone wrote.

// chatHeartbeat keeps a stream open through proxies while the model thinks
// or a tool runs: nginx gives up on a response quiet for 60 seconds.
const chatHeartbeat = 20 * time.Second

func (s *Server) handleChatState(w http.ResponseWriter, r *http.Request) {
	if s.chat == nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	state, err := s.chat.State(r.Context(), ActorFrom(r.Context()))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, state)
}

func (s *Server) handleChatConversation(w http.ResponseWriter, r *http.Request) {
	if s.chat == nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.fail(w, r, domain.DeniedRead("conversation"))
		return
	}
	c, err := s.chat.Closed(r.Context(), ActorFrom(r.Context()), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"conversation": c})
}

// handleChatModel keeps the model the person's chat starts with; "" goes
// back to the default (docs/adr/0072).
func (s *Server) handleChatModel(w http.ResponseWriter, r *http.Request) {
	if s.chat == nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	var req struct {
		Model string `json:"model"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.chat.ChooseModel(r.Context(), ActorFrom(r.Context()), req.Model); err != nil {
		s.fail(w, r, err)
		return
	}
	s.handleChatState(w, r)
}

func (s *Server) handleChatStartOver(w http.ResponseWriter, r *http.Request) {
	if s.chat == nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	if err := s.chat.StartOver(r.Context(), ActorFrom(r.Context())); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleChatSend(w http.ResponseWriter, r *http.Request) {
	if s.chat == nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	var req struct {
		Text  string `json:"text"`
		Model string `json:"model"`
		// Conversation is the open conversation it goes to, or with New a
		// new one; with neither, the latest open one (docs/adr/0070).
		Conversation string `json:"conversation"`
		New          bool   `json:"new"`
		// Context is what the person is looking at: a page by id, a
		// passage they selected, or a folder as space:path.
		Context *struct {
			Document  string `json:"document"`
			Selection string `json:"selection"`
			Folder    string `json:"folder"`
			// Pages the message points to: added to raw from the chat
			// (added), or picked with @.
			Pages []struct {
				Document string `json:"document"`
				Added    bool   `json:"added"`
			} `json:"pages"`
			// Local is the folder on the person's computer the desktop
			// app works in (docs/adr/0071).
			Local *chat.Local `json:"local"`
		} `json:"context"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	var where *chat.Context
	if c := req.Context; c != nil {
		where = &chat.Context{DocumentID: c.Document, Selection: c.Selection, Folder: c.Folder, Local: c.Local}
		for _, p := range c.Pages {
			where.Pages = append(where.Pages, chat.PageRef{DocumentID: p.Document, Added: p.Added})
		}
	}
	into := chat.Into{New: req.New}
	if req.Conversation != "" {
		id, err := uuid.Parse(req.Conversation)
		if err != nil {
			s.fail(w, r, domain.DeniedRead("conversation"))
			return
		}
		into.Conversation = id
	}
	actor := ActorFrom(r.Context())
	s.chatStream(w, r, func(emit func(chat.Event)) error {
		return s.chat.SendTo(r.Context(), actor, into, req.Text, req.Model, where, emit)
	})
}

func (s *Server) handleChatDecide(w http.ResponseWriter, r *http.Request) {
	if s.chat == nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	var req struct {
		Decisions []chat.Decision `json:"decisions"`
		// Conversation is the one whose changes wait; empty, the latest
		// open one that waits on the person.
		Conversation string `json:"conversation"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	if len(req.Decisions) == 0 {
		s.fail(w, r, domain.Invalid("decide on at least one change"))
		return
	}
	conv := uuid.Nil
	if req.Conversation != "" {
		id, err := uuid.Parse(req.Conversation)
		if err != nil {
			s.fail(w, r, domain.DeniedRead("conversation"))
			return
		}
		conv = id
	}
	actor := ActorFrom(r.Context())
	s.chatStream(w, r, func(emit func(chat.Event)) error {
		return s.chat.DecideIn(r.Context(), actor, conv, req.Decisions, emit)
	})
}

// handleChatLocal takes what the desktop app answers for the calls it ran in
// the person's folder, and streams what the chat does next (docs/adr/0071).
func (s *Server) handleChatLocal(w http.ResponseWriter, r *http.Request) {
	if s.chat == nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.fail(w, r, domain.DeniedRead("conversation"))
		return
	}
	var req struct {
		Results []chat.LocalResult `json:"results"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	actor := ActorFrom(r.Context())
	s.chatStream(w, r, func(emit func(chat.Event)) error {
		return s.chat.Local(r.Context(), actor, id, req.Results, emit)
	})
}

// chatStream answers with server-sent events, one per chat event, opened at
// once so the page sees it start. Each event of an answer carries its number
// as the event's id, for following it again from there. A refusal is the
// stream's last event, `failed`, with the code and message the API would
// have answered with. Closing the request stops the following; the answer
// goes on until it ends, or is stopped.
func (s *Server) chatStream(w http.ResponseWriter, r *http.Request, run func(emit func(chat.Event)) error) {
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	rc := http.NewResponseController(w)
	var mu sync.Mutex
	send := func(event string, seq int, body any) {
		raw, _ := json.Marshal(body)
		mu.Lock()
		defer mu.Unlock()
		id := ""
		if seq > 0 {
			id = fmt.Sprintf("id: %d\n", seq)
		}
		if _, err := fmt.Fprintf(w, "%sevent: %s\ndata: %s\n\n", id, event, raw); err == nil {
			_ = rc.Flush()
		}
	}
	mu.Lock()
	_, _ = io.WriteString(w, ": open\n\n")
	_ = rc.Flush()
	mu.Unlock()

	stop := make(chan struct{})
	defer close(stop)
	go func() {
		t := time.NewTicker(chatHeartbeat)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-r.Context().Done():
				return
			case <-t.C:
				mu.Lock()
				if _, err := io.WriteString(w, ":\n\n"); err == nil {
					_ = rc.Flush()
				}
				mu.Unlock()
			}
		}
	}()

	err := run(func(ev chat.Event) { send(ev.Type, ev.Seq, ev) })
	if err != nil {
		status, code, message := classify(err)
		if status >= 500 {
			s.log.Error("chat failed", "request_id", RequestIDFrom(r.Context()), "error", err)
		}
		send(chat.EventFailed, 0, map[string]any{"type": chat.EventFailed, "code": code, "reason": message})
	}
}

// handleChatStream follows the answer running in one of the person's
// conversations (adr/0070), from the event after ?after=N (or the browser's
// Last-Event-ID), until it ends. It ends at once when no answer runs there
// in this server: the conversation as kept says how the last one went.
func (s *Server) handleChatStream(w http.ResponseWriter, r *http.Request) {
	if s.chat == nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.fail(w, r, domain.DeniedRead("conversation"))
		return
	}
	after := 0
	raw := r.URL.Query().Get("after")
	if raw == "" {
		raw = r.Header.Get("Last-Event-ID")
	}
	if raw != "" {
		if after, err = strconv.Atoi(raw); err != nil || after < 0 {
			s.fail(w, r, domain.Invalid("after is the number of the last event you have"))
			return
		}
	}
	actor := ActorFrom(r.Context())
	s.chatStream(w, r, func(emit func(chat.Event)) error {
		return s.chat.Follow(r.Context(), actor, id, after, emit)
	})
}

// handleChatStop stops the answer running in one of the person's
// conversations; its stream ends with `stopped`.
func (s *Server) handleChatStop(w http.ResponseWriter, r *http.Request) {
	s.chatConversationCall(w, r, s.chat.Stop)
}

// handleChatClose closes one of the person's open conversations; it stays to
// read (docs/adr/0070).
func (s *Server) handleChatClose(w http.ResponseWriter, r *http.Request) {
	s.chatConversationCall(w, r, s.chat.Close)
}

// handleChatStartSub starts a sub-session of one of the person's open
// conversations, as /spawn does (docs/adr/0070).
func (s *Server) handleChatStartSub(w http.ResponseWriter, r *http.Request) {
	if s.chat == nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.fail(w, r, domain.DeniedRead("conversation"))
		return
	}
	var req chat.Start
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	sub, err := s.chat.StartSub(r.Context(), ActorFrom(r.Context()), id, req)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"sub": sub})
}

// handleChatFork copies one of the person's conversations into a new open
// one, from its last whole turn (/fork, adr/0070).
func (s *Server) handleChatFork(w http.ResponseWriter, r *http.Request) {
	if s.chat == nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.fail(w, r, domain.DeniedRead("conversation"))
		return
	}
	conv, err := s.chat.Fork(r.Context(), ActorFrom(r.Context()), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"conversation": conv})
}

// handleChatSeen marks one of the person's conversations as looked at: a
// failed or stopped answer is no longer new.
func (s *Server) handleChatSeen(w http.ResponseWriter, r *http.Request) {
	s.chatConversationCall(w, r, s.chat.Seen)
}

func (s *Server) chatConversationCall(w http.ResponseWriter, r *http.Request, call func(context.Context, domain.Actor, uuid.UUID) error) {
	if s.chat == nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.fail(w, r, domain.DeniedRead("conversation"))
		return
	}
	if err := call(r.Context(), ActorFrom(r.Context()), id); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

/* ----------------------------------------------------------- keeper -- */

// proposalView is a proposal the keeper holds for its person
// (docs/adr/0063).
type proposalView struct {
	ID       string          `json:"id"`
	Document chat.KeeperPage `json:"document"`
	// Source is the raw page it came from; its address is empty when that
	// page is gone.
	Source         chat.KeeperPage `json:"source"`
	Reason         string          `json:"reason"`
	Diff           string          `json:"diff"`
	BaseVersion    int32           `json:"base_version"`
	CurrentVersion int32           `json:"current_version"`
	Problem        string          `json:"problem,omitempty"`
	CanApply       bool            `json:"can_apply"`
	CreatedAt      time.Time       `json:"created_at"`
}

// keeperView is a person's keeper with what it holds for them.
func (s *Server) keeperView(r *http.Request) (map[string]any, error) {
	actor := ActorFrom(r.Context())
	k, err := s.chat.KeeperOf(r.Context(), actor)
	if err != nil {
		return nil, err
	}
	held, err := s.chat.Proposals(r.Context(), actor, 0)
	if err != nil {
		return nil, err
	}
	proposals := make([]proposalView, 0, len(held))
	for _, p := range held {
		proposals = append(proposals, proposalView{
			ID: p.ID.String(), Document: p.Document, Source: p.Source, Reason: p.Reason, Diff: p.Diff,
			BaseVersion: p.BaseVersion, CurrentVersion: p.CurrentVersion, Problem: p.Problem,
			CanApply: p.CanApply, CreatedAt: p.CreatedAt,
		})
	}
	return map[string]any{"keeper": k, "proposals": proposals}, nil
}

func (s *Server) writeKeeper(w http.ResponseWriter, r *http.Request) {
	out, err := s.keeperView(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// handleChatKeeper answers a person's keeper: whether it is on, what its last
// night left, and the proposals it holds for them.
func (s *Server) handleChatKeeper(w http.ResponseWriter, r *http.Request) {
	if s.chat == nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	s.writeKeeper(w, r)
}

// handleSetChatKeeper switches a person's own keeper on or off.
func (s *Server) handleSetChatKeeper(w http.ResponseWriter, r *http.Request) {
	if s.chat == nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	var req struct {
		On bool `json:"on"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	if _, err := s.chat.SetKeeperOn(r.Context(), ActorFrom(r.Context()), req.On); err != nil {
		s.fail(w, r, err)
		return
	}
	s.writeKeeper(w, r)
}

func (s *Server) handleChatKeeperDismiss(w http.ResponseWriter, r *http.Request) {
	if s.chat == nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	if _, err := s.chat.DismissKeeperNote(r.Context(), ActorFrom(r.Context())); err != nil {
		s.fail(w, r, err)
		return
	}
	s.writeKeeper(w, r)
}

// handleDecideProposal settles a proposal held for the person: send it on to
// the page's editors, apply it to a page they can edit, or drop it.
func (s *Server) handleDecideProposal(w http.ResponseWriter, r *http.Request) {
	if s.chat == nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	var req struct {
		Decision string `json:"decision"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	got, err := s.chat.DecideProposal(r.Context(), ActorFrom(r.Context()), id, req.Decision)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out, err := s.keeperView(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out["decision"] = got.Decision
	out["document"] = got.Document
	if got.Suggestion != nil {
		out["suggestion_id"] = got.Suggestion.String()
	}
	if got.Version > 0 {
		out["version"] = got.Version
	}
	writeJSON(w, http.StatusOK, out)
}

/* ------------------------------------------------------- management -- */

func (s *Server) handleManageChat(w http.ResponseWriter, r *http.Request) {
	if s.chat == nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	got, err := s.chat.Budgets(r.Context(), ActorFrom(r.Context()))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, got)
}

func (s *Server) handleSetManageChat(w http.ResponseWriter, r *http.Request) {
	if s.chat == nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	var req struct {
		DefaultBudgetCents *int64 `json:"default_budget_cents"`
		// The chat's memory (docs/adr/0052): on for the instance, the
		// hour of its nightly run (UTC), and its model ("" the default).
		MemoryOn    *bool   `json:"memory_on"`
		MemoryHour  *int    `json:"memory_hour"`
		MemoryModel *string `json:"memory_model"`
		// The model Improve proposes and compares with (docs/adr/0053), ""
		// for the default.
		ReviewModel *string `json:"review_model"`
		// Whether people's keepers may run (docs/adr/0063).
		KeeperOn *bool `json:"keeper_on"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	if req.DefaultBudgetCents == nil && req.MemoryOn == nil && req.MemoryHour == nil && req.MemoryModel == nil && req.ReviewModel == nil && req.KeeperOn == nil {
		s.fail(w, r, domain.Invalid("nothing to change: default_budget_cents, memory_on, memory_hour, memory_model, review_model or keeper_on"))
		return
	}
	actor := ActorFrom(r.Context())
	if req.DefaultBudgetCents != nil {
		if err := s.chat.SetDefaultBudget(r.Context(), actor, *req.DefaultBudgetCents); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	if req.MemoryOn != nil || req.MemoryHour != nil || req.MemoryModel != nil {
		if _, err := s.chat.SetMemorySettings(r.Context(), actor, req.MemoryOn, req.MemoryHour, req.MemoryModel); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	if req.ReviewModel != nil {
		if _, err := s.chat.SetReviewModel(r.Context(), actor, *req.ReviewModel); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	if req.KeeperOn != nil {
		if err := s.chat.SetKeeperAllowed(r.Context(), actor, *req.KeeperOn); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	got, err := s.chat.Budgets(r.Context(), actor)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, got)
}

// handleSetChatBudget sets one person's budget, by id or email; a null
// budget_cents goes back to the default.
func (s *Server) handleSetChatBudget(w http.ResponseWriter, r *http.Request) {
	if s.chat == nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	var req struct {
		BudgetCents *int64 `json:"budget_cents"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	got, err := s.chat.SetBudget(r.Context(), ActorFrom(r.Context()), r.PathValue("person"), req.BudgetCents)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, got)
}

// handleSetChatGroup gives a group, by id or slug, a chat model and a budget
// for each member. Both fields are sent: a null one sets none, and both null
// clear the group.
func (s *Server) handleSetChatGroup(w http.ResponseWriter, r *http.Request) {
	if s.chat == nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	var req struct {
		Model       *string `json:"model"`
		BudgetCents *int64  `json:"budget_cents"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	got, err := s.chat.SetGroup(r.Context(), ActorFrom(r.Context()), r.PathValue("group"), req.Model, req.BudgetCents)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, got)
}

// handleChatWrong marks an answer wrong, with a note, or takes the mark
// away (docs/adr/0052).
func (s *Server) handleChatWrong(w http.ResponseWriter, r *http.Request) {
	if s.chat == nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	var req struct {
		Message uuid.UUID `json:"message"`
		Wrong   bool      `json:"wrong"`
		Note    string    `json:"note"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.chat.MarkWrong(r.Context(), ActorFrom(r.Context()), req.Message, req.Wrong, req.Note); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleChatMemory turns the person's memory on or off; off with empty, it
// also empties the page.
func (s *Server) handleChatMemory(w http.ResponseWriter, r *http.Request) {
	if s.chat == nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	var req struct {
		On    bool `json:"on"`
		Empty bool `json:"empty"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	got, err := s.chat.SetMemoryOn(r.Context(), ActorFrom(r.Context()), req.On, req.Empty)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, got)
}

func (s *Server) handleChatMemoryUndo(w http.ResponseWriter, r *http.Request) {
	if s.chat == nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	got, err := s.chat.UndoNight(r.Context(), ActorFrom(r.Context()))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, got)
}

func (s *Server) handleChatMemoryDismiss(w http.ResponseWriter, r *http.Request) {
	if s.chat == nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	got, err := s.chat.DismissNote(r.Context(), ActorFrom(r.Context()))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, got)
}
