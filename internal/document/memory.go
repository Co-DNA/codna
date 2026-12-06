package document

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/store"
)

// A chat's memory of its person is a page in output (docs/adr/0052), and the
// chat is told what it says at the start of every conversation. So what
// changes it steers the chat, and only its person does: at the web app, or
// by asking the chat to remember or forget, which shows them the line first;
// and the chat's nightly pass, which they can undo. An AI tool over MCP, a
// run nobody watches, an automation and an agent are refused, whatever the
// page's grants say: none of them is the person saying yes.

type keepingMemoryKey struct{}

// KeepingMemory marks ctx as the chat keeping its person's memory page:
// remember and forget, the nightly pass and undoing it. Only the chat calls
// it.
func KeepingMemory(ctx context.Context) context.Context {
	return context.WithValue(ctx, keepingMemoryKey{}, true)
}

// memoryGuard refuses a change to a chat's memory page that is not its
// person's own. For any other page it says nothing.
func (s *Service) memoryGuard(ctx context.Context, actor domain.Actor, id uuid.UUID, action string) error {
	owner, err := s.store.ChatMemoryOwner(ctx, id)
	if store.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("check for a memory page: %w", err)
	}
	if actor.ID == owner && !actor.WritesAsAgent() {
		if keeping, _ := ctx.Value(keepingMemoryKey{}).(bool); keeping {
			return nil
		}
		// How the change is being made: what the context says, and for an
		// accepted suggestion, through what it was accepted. With nothing
		// said, the person's own sign-in.
		via := domain.ViaFrom(ctx)
		if via == domain.ViaSuggestion {
			via = domain.ViaOutside(ctx)
		}
		if via == "" {
			via = domain.ViaOf(context.Background(), actor)
		}
		if via == domain.ViaWeb {
			return nil
		}
	}
	return domain.Denied(action+": it is the chat's memory of its person, which only they change, in the web app or by asking the chat to remember or forget",
		domain.Decision{Reason: domain.ReasonMemoryPage})
}
