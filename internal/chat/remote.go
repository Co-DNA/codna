package chat

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/model"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// Sessions an AI tool starts (docs/adr/0070, phase 4). Claude Code, or any
// tool connected over MCP, starts CoDNA sessions as its person and waits on
// them, as a conversation does its sub-sessions. They are sub-sessions of a
// conversation of the person's own, one per tool ("Sessions from Claude
// Code"), so the person sees them in their chat and in Activity, answers
// what they wait on there, and stops them there.

// MaxWait is the longest one wait over MCP holds its request: a client and
// the proxies between keep a request open about a minute, so a longer wait
// is several.
const MaxWait = 50 * time.Second

// holderMax is how many sub-sessions a tool's conversation keeps: when it
// has this many, the oldest that ended and was seen is closed to make room.
const holderMax = MaxSubSessions

// Holder is the person's conversation that holds the sessions the tool
// called client started, opened when there is none.
func (s *Service) Holder(ctx context.Context, actor domain.Actor, client, label string) (sqlcgen.ChatConversation, error) {
	if err := person(actor); err != nil {
		return sqlcgen.ChatConversation{}, err
	}
	origin := "mcp:" + client
	row, err := s.store.OpenChatConversationFrom(ctx, sqlcgen.OpenChatConversationFromParams{OwnerID: actor.ID, Origin: origin})
	if err == nil {
		return row, nil
	}
	if !store.IsNotFound(err) {
		return row, fmt.Errorf("read the conversation: %w", err)
	}
	if err := s.makeRoom(ctx, actor.ID); err != nil {
		return sqlcgen.ChatConversation{}, err
	}
	if strings.TrimSpace(label) == "" {
		label = "an AI tool"
	}
	row, err = s.store.CreateChatConversationFrom(ctx, sqlcgen.CreateChatConversationFromParams{
		ID: uuid.Must(uuid.NewV7()), OwnerID: actor.ID, Title: domain.CutText("Sessions from "+label, 80), Origin: origin,
	})
	if err != nil {
		return row, fmt.Errorf("open a conversation: %w", err)
	}
	return row, nil
}

// roomIn closes a holder's oldest sub-session that ended and was seen, or
// failing that ended, when it has holderMax open, so another fits.
func (s *Service) roomIn(ctx context.Context, holder sqlcgen.ChatConversation) error {
	if holder.Origin == "" {
		return nil
	}
	subs, err := s.store.SubSessions(ctx, &holder.ID)
	if err != nil {
		return fmt.Errorf("read the sessions: %w", err)
	}
	var open []sqlcgen.ChatConversation
	for _, c := range subs {
		if c.ClosedAt == nil {
			open = append(open, c)
		}
	}
	if len(open) < holderMax {
		return nil
	}
	for _, seenOnly := range []bool{true, false} {
		for _, c := range open {
			state, _ := s.stateOf(c)
			if !over(state) || (seenOnly && unseen(c, state)) {
				continue
			}
			return s.store.CloseChatSub(ctx, c.ID)
		}
	}
	return nil
}

// RemoteStart starts a session for the tool client, as its person.
func (s *Service) RemoteStart(ctx context.Context, actor domain.Actor, client, label string, in Start) (Sub, error) {
	holder, err := s.Holder(ctx, actor, client, label)
	if err != nil {
		return Sub{}, err
	}
	return s.StartSub(ctx, actor, holder.ID, in)
}

// RemoteSessions are the sessions the tool client started that are still
// open, in the order they started.
func (s *Service) RemoteSessions(ctx context.Context, actor domain.Actor, client string) ([]sqlcgen.ChatConversation, error) {
	if err := person(actor); err != nil {
		return nil, err
	}
	holder, err := s.store.OpenChatConversationFrom(ctx, sqlcgen.OpenChatConversationFromParams{OwnerID: actor.ID, Origin: "mcp:" + client})
	if store.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the conversation: %w", err)
	}
	subs, err := s.store.SubSessions(ctx, &holder.ID)
	if err != nil {
		return nil, fmt.Errorf("read the sessions: %w", err)
	}
	var out []sqlcgen.ChatConversation
	for _, c := range subs {
		if c.ClosedAt == nil && c.OwnerID == actor.ID {
			out = append(out, c)
		}
	}
	return out, nil
}

// RemoteNamed is the tool's open session called name.
func (s *Service) RemoteNamed(ctx context.Context, actor domain.Actor, client, name string) (sqlcgen.ChatConversation, error) {
	all, err := s.RemoteSessions(ctx, actor, client)
	if err != nil {
		return sqlcgen.ChatConversation{}, err
	}
	var names []string
	for _, c := range all {
		if c.Name == name {
			return c, nil
		}
		names = append(names, c.Name)
	}
	if len(names) == 0 {
		return sqlcgen.ChatConversation{}, domain.Invalid("you have started no session that is still open")
	}
	return sqlcgen.ChatConversation{}, domain.Invalid("there is no session called %q; there are %s", name, joinAnd(names))
}

// Sub is a session as a list shows it.
func (s *Service) SubOf(c sqlcgen.ChatConversation) Sub { return s.sub(c) }

// ReportOf is a session's report as text: what it found and did, once it
// ended, or where it stands.
func (s *Service) ReportOf(c sqlcgen.ChatConversation) string { return s.reportText(c) }

// RemoteWait waits until the sessions named, or all the tool's open ones,
// have ended (any: until one has), or until wait is over; then says where
// each stands. A session waiting on its person counts as not ended.
func (s *Service) RemoteWait(ctx context.Context, actor domain.Actor, client string, names []string, any bool, wait time.Duration) (ended, still []sqlcgen.ChatConversation, err error) {
	if wait <= 0 || wait > MaxWait {
		wait = MaxWait
	}
	deadline := time.Now().Add(wait)
	for {
		all, err := s.RemoteSessions(ctx, actor, client)
		if err != nil {
			return nil, nil, err
		}
		ended, still = nil, nil
		for _, c := range all {
			if len(names) > 0 && !slices.Contains(names, c.Name) {
				continue
			}
			if state, _ := s.stateOf(c); over(state) {
				ended = append(ended, c)
			} else {
				still = append(still, c)
			}
		}
		if len(ended)+len(still) == 0 {
			if len(names) > 0 {
				return nil, nil, domain.Invalid("there is no open session called %s", joinAnd(names))
			}
			return nil, nil, domain.Invalid("you have started no session that is still open")
		}
		if len(still) == 0 || (any && len(ended) > 0) || !time.Now().Before(deadline) {
			return ended, still, nil
		}
		select {
		case <-ctx.Done():
			return ended, still, nil
		case <-time.After(time.Second):
		}
	}
}

// RemoteSend writes to one of the tool's sessions: it works on it at once.
func (s *Service) RemoteSend(ctx context.Context, actor domain.Actor, client, name, text string) (sqlcgen.ChatConversation, error) {
	c, err := s.RemoteNamed(ctx, actor, client, name)
	if err != nil {
		return c, err
	}
	if strings.TrimSpace(text) == "" {
		return c, domain.Invalid("say what to send")
	}
	_, err = s.StartSendTo(context.WithoutCancel(ctx), actor, Into{Conversation: c.ID}, text, "", nil)
	return c, err
}

// RemoteStop stops the tool's session called name, or all that work when
// name is empty, and says which it stopped.
func (s *Service) RemoteStop(ctx context.Context, actor domain.Actor, client, name string) ([]string, error) {
	all, err := s.RemoteSessions(ctx, actor, client)
	if err != nil {
		return nil, err
	}
	var stopped []string
	found := name == ""
	for _, c := range all {
		if name != "" && c.Name != name {
			continue
		}
		found = true
		if state, _ := s.stateOf(c); state == StateWorking {
			if err := s.Stop(context.WithoutCancel(ctx), actor, c.ID); err == nil {
				stopped = append(stopped, c.Name)
			}
		}
	}
	if !found {
		return nil, domain.Invalid("there is no open session called %q", name)
	}
	return stopped, nil
}

// Fork copies one of the person's conversations into a new open one, to try
// another way from where it stood (/fork, docs/adr/0070 phase 4). The copy
// ends with the last whole turn: an answer still running, or waiting on the
// person, stays with the original.
func (s *Service) Fork(ctx context.Context, actor domain.Actor, id uuid.UUID) (Conversation, error) {
	if err := person(actor); err != nil {
		return Conversation{}, err
	}
	src, err := s.owned(ctx, actor, id)
	if err != nil {
		return Conversation{}, err
	}
	msgs, err := s.messages(ctx, src.ID)
	if err != nil {
		return Conversation{}, err
	}
	msgs = wholeTurns(msgs)
	if len(msgs) == 0 {
		return Conversation{}, domain.Invalid("there is nothing in this conversation to fork yet")
	}
	if err := s.makeRoom(ctx, actor.ID); err != nil {
		return Conversation{}, err
	}
	title := src.Title
	if title == "" {
		title = "Conversation"
	}
	var row sqlcgen.ChatConversation
	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		var err error
		row, err = q.CreateChatConversationFrom(ctx, sqlcgen.CreateChatConversationFromParams{
			ID: uuid.Must(uuid.NewV7()), OwnerID: actor.ID, Title: domain.CutText(title+" (fork)", 80), Origin: "fork:" + src.ID.String(),
		})
		if err != nil {
			return err
		}
		rows, err := q.ChatMessages(ctx, src.ID)
		if err != nil {
			return err
		}
		for i, r := range rows[:len(msgs)] {
			if err := q.CopyChatMessage(ctx, sqlcgen.CopyChatMessageParams{
				ID: uuid.Must(uuid.NewV7()), ConversationID: row.ID, Seq: int32(i + 1), Role: r.Role, Content: r.Content, Model: r.Model, Context: r.Context,
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return Conversation{}, fmt.Errorf("fork the conversation: %w", err)
	}
	return s.view(ctx, actor, row)
}

// wholeTurns is msgs up to the last turn that ended: a turn still under
// way, with a tool call that has no result yet, is left out.
func wholeTurns(msgs []stored) []stored {
	if n := len(msgs); n > 0 && msgs[n-1].Role == "assistant" {
		whole := true
		for _, b := range msgs[n-1].Blocks {
			if b.Type == model.BlockToolUse {
				whole = false
			}
		}
		if whole {
			return msgs
		}
	}
	for i := len(msgs) - 1; i >= 0; i-- {
		if startsTurn(msgs[i]) {
			return msgs[:i]
		}
	}
	return nil
}
