package automation

import (
	"context"
	"encoding/json"

	"github.com/Co-DNA/codna/internal/outbox"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// eventSessionEnded is chat.EventSessionEnded (docs/adr/0070, phase 4),
// named here as the chat package imports this one's neighbours.
const eventSessionEnded = "session.ended"

// sessionEnded runs its owner's automations that listen for a chat session
// ending, with its report as event.session. A session is its person's own:
// nobody else's automation hears of it. One scoped to a space, folder, tags
// or a page never does, since a session has none.
func (c *Consumer) sessionEnded(ctx context.Context, ev outbox.Event) error {
	if ev.ActorID == nil {
		return nil
	}
	var payload struct {
		Session json.RawMessage `json:"session"`
	}
	if err := json.Unmarshal(ev.Payload, &payload); err != nil || len(payload.Session) == 0 {
		return nil
	}
	rows, err := c.store.MatchingAutomations(ctx, sqlcgen.MatchingAutomationsParams{EventType: ev.Type, DocTags: []string{}})
	if err != nil || len(rows) == 0 {
		return err
	}
	for _, row := range rows {
		a := view(row)
		if a.OwnerID != *ev.ActorID || a.Scope.Space != "" || a.Scope.PathPrefix != "" || len(a.Scope.Tags) > 0 || a.Scope.Document != "" {
			continue
		}
		trigger := Trigger{EventID: &ev.ID, Type: ev.Type, At: ev.CreatedAt, Depth: outbox.DepthOf(ev), Session: payload.Session}
		if _, err := c.runner.Run(ctx, a, trigger); err != nil {
			c.log.Error("automation run failed", "automation", a.ID, "name", a.Name, "event", ev.ID, "error", err)
		}
	}
	return nil
}
