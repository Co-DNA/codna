package automation

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/gap"
	"github.com/Co-DNA/codna/internal/outbox"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// What AI tools could not find (docs/adr/0058): a gap.reported event runs
// the automations whose scope takes its folder and whose owner can read a
// page there, each given event.gap as its owner sees it, with no person.

func (c *Consumer) gapReported(ctx context.Context, ev outbox.Event) error {
	if ev.SubjectID == nil {
		return nil
	}
	var payload struct {
		Gap struct {
			Folder   string `json:"folder"`
			Reopened bool   `json:"reopened"`
		} `json:"gap"`
	}
	if err := json.Unmarshal(ev.Payload, &payload); err != nil {
		return nil
	}
	folder, err := gap.ParseFolder(payload.Gap.Folder)
	if err != nil {
		return nil
	}
	// The folder stands in for a subject page: an automation scoped to a
	// space or a folder hears of the gaps there; one scoped to tags or a
	// page never does, since a gap has neither.
	rows, err := c.store.MatchingAutomations(ctx, sqlcgen.MatchingAutomationsParams{
		EventType: ev.Type, DocTags: []string{}, Space: ptr(string(folder.Space)), DocPath: &folder.Path,
	})
	if err != nil || len(rows) == 0 {
		return err
	}
	gaps := gap.New(c.store, c.docs)
	for _, row := range rows {
		a := view(row)
		owner, err := c.auth.ActorByID(ctx, a.OwnerID)
		if err != nil {
			c.log.Error("automation owner not found", "automation", a.ID, "error", err)
			continue
		}
		g, ok := gaps.SeesGap(ctx, owner, *ev.SubjectID)
		if !ok {
			// Not a folder its owner reads, or gone: nothing to hear.
			continue
		}
		raw, err := json.Marshal(gapForScript(g, payload.Gap.Reopened))
		if err != nil {
			return err
		}
		trigger := Trigger{EventID: &ev.ID, Type: ev.Type, At: ev.CreatedAt, Depth: outbox.DepthOf(ev), Gap: raw}
		if _, err := c.runner.Run(ctx, a, trigger); err != nil {
			c.log.Error("automation run failed", "automation", a.ID, "name", a.Name, "event", ev.ID, "error", err)
		}
	}
	return nil
}

// gapForScript is a gap as a script reads it, in event.gap and from
// codna.gaps: what is missing, where, how often and by which tools, and how
// it was closed. Never who reported it.
func gapForScript(g gap.Gap, reopened bool) map[string]any {
	out := map[string]any{
		"id": g.ID.String(), "topic": g.Topic, "folder": g.FolderString(), "status": g.Status,
		"reports": g.Reports, "people": g.People, "tools": g.Tools,
		"firstAt": g.FirstAt.UTC().Format(timeLayout), "lastAt": g.LastAt.UTC().Format(timeLayout),
	}
	if reopened {
		out["reopened"] = true
	}
	if g.Answer != nil {
		out["answer"] = g.Answer.Address.String()
	}
	if g.Reason != "" {
		out["reason"] = g.Reason
	}
	return out
}

const timeLayout = "2006-01-02T15:04:05Z07:00"

// gapsQuery is what a script passes to codna.gaps.
type gapsQuery struct {
	PathPrefix string `json:"pathPrefix"`
	Status     string `json:"status"`
	Limit      int    `json:"limit"`
}

// Gaps answers codna.gaps: the gaps the owner may see, in a wiki folder and
// beneath it when one is given, of one status or any (docs/adr/0058).
func (h *host) Gaps(raw json.RawMessage) (json.RawMessage, error) {
	var q gapsQuery
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &q); err != nil {
			return nil, domain.Invalid("gaps: %v", err)
		}
	}
	folder := ""
	if q.PathPrefix != "" {
		folder = "wiki:" + q.PathPrefix
	}
	list, err := gap.New(h.store, h.docs).List(h.ctx, h.owner, gap.ListFilter{
		Folder: folder, Status: q.Status, Limit: int32(clamp(q.Limit, h.limit)),
	})
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(list))
	for _, g := range list {
		out = append(out, gapForScript(g, false))
	}
	return json.Marshal(out)
}

func ptr[T any](v T) *T { return &v }

var _ = uuid.Nil
