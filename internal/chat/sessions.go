package chat

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// A person keeps several open conversations (docs/adr/0070, phase 2). Each
// answers on its own; MaxAnswering of them may answer at once, and MaxOpen
// stay open. A client that knows of only one conversation means the latest
// open one.

// into is the conversation a message goes to, opened when into asks for a
// new one or the person has none open.
func (s *Service) into(ctx context.Context, actor domain.Actor, into Into) (sqlcgen.ChatConversation, error) {
	if into.Conversation != uuid.Nil {
		conv, err := s.store.GetChatConversation(ctx, sqlcgen.GetChatConversationParams{ID: into.Conversation, OwnerID: actor.ID})
		if store.IsNotFound(err) {
			return conv, domain.DeniedRead("conversation")
		}
		if err != nil {
			return conv, fmt.Errorf("read the conversation: %w", err)
		}
		if conv.ClosedAt != nil {
			return conv, domain.Invalid("this conversation is closed; start a new one")
		}
		return conv, nil
	}
	if !into.New {
		conv, err := s.store.OpenChatConversation(ctx, actor.ID)
		if err == nil {
			return conv, nil
		}
		if !store.IsNotFound(err) {
			return conv, fmt.Errorf("read the conversation: %w", err)
		}
	}
	if err := s.makeRoom(ctx, actor.ID); err != nil {
		return sqlcgen.ChatConversation{}, err
	}
	conv, err := s.store.CreateChatConversation(ctx, sqlcgen.CreateChatConversationParams{ID: uuid.Must(uuid.NewV7()), OwnerID: actor.ID})
	if err != nil {
		return conv, fmt.Errorf("open a conversation: %w", err)
	}
	return conv, nil
}

// makeRoom closes a person's open conversation that moved least recently,
// when they have MaxOpen open, so a new one fits. One answering or waiting
// on them is left open; with only those, there is no room.
func (s *Service) makeRoom(ctx context.Context, owner uuid.UUID) error {
	n, err := s.store.CountOpenChatConversations(ctx, owner)
	if err != nil {
		return fmt.Errorf("count conversations: %w", err)
	}
	if n < MaxOpen {
		return nil
	}
	open, err := s.store.OpenChatConversations(ctx, owner)
	if err != nil {
		return fmt.Errorf("read conversations: %w", err)
	}
	for i := len(open) - 1; i >= 0; i-- {
		if state, _ := s.stateOf(open[i]); state == StateWorking || state == StateWaiting || state == StateWaitingSessions {
			continue
		}
		if subsBusy, err := s.subsBusy(ctx, open[i].ID); err != nil || subsBusy {
			continue
		}
		if _, err := s.store.CloseChatConversation(ctx, sqlcgen.CloseChatConversationParams{ID: open[i].ID, OwnerID: owner}); err != nil {
			return fmt.Errorf("close a conversation: %w", err)
		}
		if err := s.store.CloseSubSessions(ctx, &open[i].ID); err != nil {
			return fmt.Errorf("close a conversation: %w", err)
		}
		return nil
	}
	return domain.Conflict("you have %d conversations open, each answering or waiting on you; finish one first", MaxOpen)
}

// waitingIn is the conversation whose waiting calls the person decides on:
// id, or with uuid.Nil, their latest open one that waits on them.
func (s *Service) waitingIn(ctx context.Context, actor domain.Actor, id uuid.UUID) (sqlcgen.ChatConversation, error) {
	nothing := domain.Invalid("nothing waits for you to decide")
	if id != uuid.Nil {
		conv, err := s.store.GetChatConversation(ctx, sqlcgen.GetChatConversationParams{ID: id, OwnerID: actor.ID})
		if store.IsNotFound(err) {
			return conv, domain.DeniedRead("conversation")
		}
		if err != nil {
			return conv, fmt.Errorf("read the conversation: %w", err)
		}
		if w := readWaiting(conv.Waiting); conv.ClosedAt != nil || w == nil || !w.asksPerson() {
			return conv, nothing
		}
		return conv, nil
	}
	open, err := s.store.OpenChatConversations(ctx, actor.ID)
	if err != nil {
		return sqlcgen.ChatConversation{}, fmt.Errorf("read conversations: %w", err)
	}
	for _, conv := range open {
		if w := readWaiting(conv.Waiting); w != nil && w.asksPerson() {
			return conv, nil
		}
	}
	return sqlcgen.ChatConversation{}, nothing
}

// Close closes one of a person's open conversations; it stays to read with
// the others closed. uuid.Nil means their latest open one, as Start over did
// when there was only one.
func (s *Service) Close(ctx context.Context, actor domain.Actor, id uuid.UUID) error {
	if err := person(actor); err != nil {
		return err
	}
	var (
		row sqlcgen.ChatConversation
		err error
	)
	if id == uuid.Nil {
		row, err = s.store.OpenChatConversation(ctx, actor.ID)
		if store.IsNotFound(err) {
			return nil
		}
	} else {
		row, err = s.store.GetChatConversation(ctx, sqlcgen.GetChatConversationParams{ID: id, OwnerID: actor.ID})
		if store.IsNotFound(err) {
			return domain.DeniedRead("conversation")
		}
	}
	if err != nil {
		return fmt.Errorf("read the conversation: %w", err)
	}
	if row.ClosedAt != nil {
		return nil
	}
	if state, _ := s.stateOf(row); state == StateWorking || state == StateWaitingSessions {
		return domain.Conflict("this conversation is still answering; wait for it, or stop it first")
	}
	if busy, err := s.subsBusy(ctx, row.ID); err != nil {
		return err
	} else if busy {
		return domain.Conflict("this conversation's sub-sessions are still working; wait for them, or stop it first")
	}
	if _, err := s.store.CloseChatConversation(ctx, sqlcgen.CloseChatConversationParams{ID: row.ID, OwnerID: actor.ID}); err != nil {
		return fmt.Errorf("close the conversation: %w", err)
	}
	// Its sub-sessions close with it.
	if err := s.store.CloseSubSessions(ctx, &row.ID); err != nil {
		return fmt.Errorf("close the conversation: %w", err)
	}
	return nil
}

// OpenOne is an open conversation in the person's list: where it stands,
// without its messages.
type OpenOne struct {
	ID          uuid.UUID `json:"id"`
	Title       string    `json:"title"`
	State       string    `json:"state"`
	StateReason string    `json:"state_reason,omitempty"`
	Unseen      bool      `json:"unseen,omitempty"`
	// Asking is what it waits on the person for, when it waits: each
	// change it would make, to answer from a list of every conversation
	// (Activity, docs/adr/0070) without opening it.
	Asking    []Asked   `json:"asking,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	// Subs is its open sub-sessions, in the order they started
	// (docs/adr/0070, phase 3).
	Subs []Sub `json:"subs,omitempty"`
}

// unseen says a conversation failed or stopped, or a sub-session finished,
// since its person last looked.
func unseen(row sqlcgen.ChatConversation, state string) bool {
	return (state == StateFailed || state == StateStopped || state == StateDone) && (row.SeenAt == nil || row.SeenAt.Before(row.UpdatedAt))
}

// Asked is one change a conversation waits on its person for: decide it
// with its id, as a Do it / Don't in the conversation would.
type Asked struct {
	ID       string `json:"id"`
	Tool     string `json:"tool"`
	Sentence string `json:"sentence"`
}

// asking lists the changes a waiting conversation asks its person about.
func asking(row sqlcgen.ChatConversation, state string) []Asked {
	if state != StateWaiting {
		return nil
	}
	w := readWaiting(row.Waiting)
	if w == nil {
		return nil
	}
	var out []Asked
	for _, c := range w.Calls {
		if _, held := w.Sessions[c.ID]; held || w.Device[c.ID] {
			continue
		}
		if _, done := w.Results[c.ID]; !done {
			out = append(out, Asked{ID: c.ID, Tool: c.Name, Sentence: Describe(c.Name, c.Input)})
		}
	}
	return out
}
