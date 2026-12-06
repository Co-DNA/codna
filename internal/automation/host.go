package automation

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/check"
	"github.com/Co-DNA/codna/internal/dashboard"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/store"
)

// host answers a script's read calls.
//
// Every read runs as the automation's *owner*, through the same ACL-filtered
// path as any search by that person. This is not a detail: without it, any
// member could write a scheduled script that walks the entire knowledge base
// and reports it back -- a complete bypass of the permission model, wearing the
// costume of a convenience feature.
type host struct {
	ctx   context.Context
	docs  *document.Service
	owner domain.Actor
	limit int
	// read are the pages whose content the script was handed: what it writes
	// is marked with where their data came from (docs/adr/0038).
	read []uuid.UUID
	// kept reads what a page keeps of what people changed in its dashboard
	// (docs/adr/0042), for codna.get; nil where there are no dashboards.
	kept *dashboard.Service
	// checks says where wiki pages stand, on the pages a script reads and in
	// codna.find's check (docs/adr/0056); nil leaves both out.
	checks *check.Service
	// store finds the recording a page holds, and links the media links
	// the run asked for (docs/adr/0055).
	store *store.Store
	links *mediaLinks
	// auth finds the person a link is asked for (codna.mediaLink's as).
	auth ActorResolver
}

// MediaLink answers codna.mediaLink: a stand-in for a link to the recording
// the page ref holds, made only where a call sends it, or null when the
// owner cannot read the page, or it holds no recording kept here
// (docs/adr/0055). A time out of bounds, or more links than a run may make,
// is the script's mistake, and fails the run.
func (h *host) MediaLink(ref string, options json.RawMessage) (json.RawMessage, error) {
	o, err := mediaLinkOptions(options)
	if err != nil {
		return nil, err
	}
	if ref == "" || h.store == nil || h.links == nil {
		return json.RawMessage(`null`), nil
	}
	doc, err := h.docs.Get(h.ctx, h.owner, ref)
	if err != nil {
		return json.RawMessage(`null`), nil
	}
	if o.as != nil && *o.as != h.owner.ID {
		// Whoever asked must be able to open it too.
		if h.auth == nil {
			return json.RawMessage(`null`), nil
		}
		them, err := h.auth.ActorByID(h.ctx, *o.as)
		if err != nil {
			return json.RawMessage(`null`), nil
		}
		if _, err := h.docs.Get(h.ctx, them, doc.ID.String()); err != nil {
			return json.RawMessage(`null`), nil
		}
	}
	rec, err := h.store.RecordingForDocument(h.ctx, &doc.ID)
	if err != nil || rec.IngestionID == nil {
		return json.RawMessage(`null`), nil
	}
	if ing, err := h.store.GetIngestion(h.ctx, *rec.IngestionID); err != nil || ing.StorageKey == nil {
		return json.RawMessage(`null`), nil // a meeting whose recording never arrived
	}
	mark, err := h.links.ask(doc.Address, doc.ID.String(), o.expires)
	if err != nil {
		return nil, err
	}
	return json.Marshal(mark)
}

// scriptDoc is what a script sees of a document. Deliberately not the service
// struct: grants and acl keys must never cross into a sandbox, and a field
// added to Document should not silently appear inside user scripts.
type scriptDoc struct {
	ID        string   `json:"id"`
	Address   string   `json:"address"`
	Space     string   `json:"space"`
	Path      string   `json:"path"`
	Slug      string   `json:"slug"`
	Title     string   `json:"title"`
	Tags      []string `json:"tags"`
	Status    string   `json:"status"`
	Version   int32    `json:"version"`
	Content   string   `json:"content,omitempty"`
	CreatedBy string   `json:"createdBy"`
	CreatedAt string   `json:"createdAt"`
	UpdatedAt string   `json:"updatedAt"`
	// State is what the page keeps of what people changed in its dashboard
	// (docs/adr/0042): given by codna.get, read only.
	State map[string]json.RawMessage `json:"state,omitempty"`
	// Check is where a wiki page's check stands (docs/adr/0056): given by
	// codna.get and codna.find, and on the subject.
	Check map[string]any `json:"check,omitempty"`
}

func viewScriptDoc(d document.Document, withContent bool) scriptDoc {
	out := scriptDoc{
		ID: d.ID.String(), Address: d.Address.String(), Space: string(d.Address.Space),
		Path: d.Address.Path, Slug: d.Address.Slug, Title: d.Title,
		Tags: emptyIfNil(d.Tags), Status: string(d.Status), Version: d.Version,
		CreatedBy: d.CreatedBy.String(),
		// In UTC, as event.at, due and previous are, so a script compares
		// them as text: Date is not there to parse them.
		CreatedAt: d.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt: d.UpdatedAt.UTC().Format(time.RFC3339),
	}
	if withContent {
		out.Content = d.Content
	}
	return out
}

// findQuery is the JSON a script passes to codna.find.
type findQuery struct {
	Space          string   `json:"space"`
	PathPrefix     string   `json:"pathPrefix"`
	Tags           []string `json:"tags"`
	Status         string   `json:"status"`
	Limit          int      `json:"limit"`
	UpdatedBefore  string   `json:"updatedBefore"`
	UpdatedAfter   string   `json:"updatedAfter"`
	IncludeContent bool     `json:"includeContent"`
	// Check is where a wiki page's check stands: checked, expired,
	// outdated or unchecked (docs/adr/0056).
	Check string `json:"check"`
}

func (h *host) Find(raw json.RawMessage) (json.RawMessage, error) {
	var q findQuery
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &q); err != nil {
			return nil, domain.Invalid("find: %v", err)
		}
	}

	filter := document.ListFilter{PathPrefix: q.PathPrefix, Tags: q.Tags, Check: q.Check}
	if q.Space != "" {
		space := domain.Space(q.Space)
		if !space.Valid() {
			return nil, domain.Invalid("find: unknown space %q", q.Space)
		}
		filter.Space = &space
	}
	if q.Status != "" {
		status := domain.DocumentStatus(q.Status)
		if !status.Valid() {
			return nil, domain.Invalid("find: unknown status %q", q.Status)
		}
		filter.Status = &status
	}
	filter.Limit = int32(clamp(q.Limit, h.limit))

	docs, err := h.docs.List(h.ctx, h.owner, filter)
	if err != nil {
		return nil, err
	}

	// Date filtering happens here rather than in SQL because the script's
	// vocabulary is relative ("-180d") and resolving that against the event's
	// timestamp keeps a run reproducible.
	before, beforeOK := parseWhen(q.UpdatedBefore, h.now())
	after, afterOK := parseWhen(q.UpdatedAfter, h.now())

	out := make([]scriptDoc, 0, len(docs))
	for _, d := range docs {
		if beforeOK && !d.UpdatedAt.Before(before) {
			continue
		}
		if afterOK && !d.UpdatedAt.After(after) {
			continue
		}
		out = append(out, viewScriptDoc(d, q.IncludeContent))
		if q.IncludeContent {
			h.read = append(h.read, d.ID)
		}
	}
	h.withChecks(out)
	return json.Marshal(out)
}

func (h *host) Get(ref string) (json.RawMessage, error) {
	if ref == "" {
		return json.RawMessage(`null`), nil
	}
	doc, err := h.docs.Get(h.ctx, h.owner, ref)
	if err != nil {
		// A document the owner cannot see and one that does not exist are the
		// same answer, here as everywhere. A script must not be usable to
		// probe for the existence of documents its owner cannot read.
		return json.RawMessage(`null`), nil
	}
	h.read = append(h.read, doc.ID)
	out := viewScriptDoc(doc, true)
	if one := []scriptDoc{out}; h.withChecks(one) {
		out = one[0]
	}
	if h.kept != nil {
		// A state that cannot be read is left out: the page is still the page.
		if state, err := h.kept.StateOf(h.ctx, h.owner, doc.ID.String()); err == nil && len(state.Keys) > 0 {
			out.State = make(map[string]json.RawMessage, len(state.Keys))
			for _, k := range state.Keys {
				out.State[k.Key] = k.Value
			}
		}
	}
	return json.Marshal(out)
}

// withChecks puts each wiki page's check on it (docs/adr/0056), in one
// query, and says it did. A check that cannot be read is left off: the page
// is still the page.
func (h *host) withChecks(docs []scriptDoc) bool {
	if h.checks == nil {
		return false
	}
	var ids []uuid.UUID
	for _, d := range docs {
		if d.Space == string(domain.SpaceWiki) {
			if id, err := uuid.Parse(d.ID); err == nil {
				ids = append(ids, id)
			}
		}
	}
	if len(ids) == 0 {
		return false
	}
	all, err := h.checks.OfMany(h.ctx, ids)
	if err != nil {
		return false
	}
	for i := range docs {
		if id, err := uuid.Parse(docs[i].ID); err == nil {
			if c, ok := all[id]; ok {
				docs[i].Check = check.ScriptView(c)
			}
		}
	}
	return true
}

func (h *host) Backlinks(ref string) (json.RawMessage, error) {
	if ref == "" {
		return json.RawMessage(`[]`), nil
	}
	links, err := h.docs.Backlinks(h.ctx, h.owner, ref)
	if err != nil {
		return json.RawMessage(`[]`), nil
	}
	out := make([]scriptDoc, 0, len(links))
	for _, l := range links {
		out = append(out, scriptDoc{
			ID: l.Document.ID.String(), Address: l.Document.Address.String(),
			Title: l.Document.Title, Space: string(l.Document.Address.Space),
		})
	}
	return json.Marshal(out)
}

// now is the run's notion of the present, taken from the event rather than the
// clock so a replayed run resolves "-180d" to the same instant.
func (h *host) now() time.Time { return hostNow(h.ctx) }

type nowKey struct{}

func withNow(ctx context.Context, at time.Time) context.Context {
	return context.WithValue(ctx, nowKey{}, at)
}

func hostNow(ctx context.Context) time.Time {
	if at, ok := ctx.Value(nowKey{}).(time.Time); ok {
		return at
	}
	return time.Now().UTC()
}

// parseWhen accepts an absolute RFC3339 instant or a relative offset like
// "-180d". Relative is what people mean when they write a staleness sweep, and
// absolute is what a replayed run needs.
func parseWhen(value string, from time.Time) (time.Time, bool) {
	if value == "" {
		return time.Time{}, false
	}
	if at, err := time.Parse(time.RFC3339, value); err == nil {
		return at, true
	}
	if d, ok := parseDayOffset(value); ok {
		return from.Add(d), true
	}
	if d, err := time.ParseDuration(value); err == nil {
		return from.Add(d), true
	}
	return time.Time{}, false
}

// parseDayOffset handles the "d" and "w" units Go's ParseDuration lacks, since
// a staleness rule is written in days or weeks and never in hours.
func parseDayOffset(value string) (time.Duration, bool) {
	if len(value) < 2 {
		return 0, false
	}
	unit := value[len(value)-1]
	var scale time.Duration
	switch unit {
	case 'd':
		scale = 24 * time.Hour
	case 'w':
		scale = 7 * 24 * time.Hour
	default:
		return 0, false
	}

	n, sign := 0, time.Duration(1)
	digits := value[:len(value)-1]
	if digits != "" && (digits[0] == '-' || digits[0] == '+') {
		if digits[0] == '-' {
			sign = -1
		}
		digits = digits[1:]
	}
	if digits == "" {
		return 0, false
	}
	for _, r := range digits {
		if r < '0' || r > '9' {
			return 0, false
		}
		n = n*10 + int(r-'0')
	}
	return sign * time.Duration(n) * scale, true
}

func clamp(requested, max int) int {
	if requested <= 0 || requested > max {
		return max
	}
	return requested
}
