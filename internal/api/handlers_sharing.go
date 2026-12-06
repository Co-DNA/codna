package api

import (
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/sharing"
)

// handleSharePreview walks the link graph and proposes what else the recipient
// is likely to need. It grants nothing: sharing is always propose-then-confirm.
func (s *Server) handleSharePreview(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Recipient  string `json:"recipient"`
		Permission string `json:"permission"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}

	preview, err := s.sharing.Preview(r.Context(), ActorFrom(r.Context()),
		r.PathValue("id"), req.Recipient, domain.Permission(req.Permission))
	if err != nil {
		s.fail(w, r, err)
		return
	}

	suggestions := make([]suggestionView, 0, len(preview.Suggestions))
	for _, sg := range preview.Suggestions {
		suggestions = append(suggestions, suggestionView{
			Document: targetView{ID: sg.DocumentID, Address: sg.Address.String(), Title: sg.Title},
			Depth:    sg.Depth,
			// Via is returned so the caller can explain each suggestion
			// rather than present an unexplained list.
			Via: sg.Via,
		})
	}

	out := map[string]any{
		"document":           targetView{ID: preview.Document.ID, Address: preview.Document.Address.String(), Title: preview.Document.Title},
		"recipient":          viewPrincipal(preview.Recipient),
		"permission":         string(preview.Permission),
		"already_has_access": preview.AlreadyHasAccess,
		// What the recipient may already do, by any grant that reaches them:
		// "read", "write", or "" for nothing.
		"current_permission": string(preview.CurrentPermission),
		"suggestions":        suggestions,
	}
	if preview.Through != nil {
		// The group that gives it, when it is not a grant of their own.
		out["through"] = viewPrincipal(*preview.Through)
	}
	// Connections whose data the page holds that the recipient may not see:
	// shared, it stays hidden from them until each is (docs/adr/0038).
	out["unseen"] = viewDataSources(preview.Unseen)
	writeJSON(w, http.StatusOK, out)
}

type dataSourceView struct {
	Ref     string `json:"ref"`
	Owner   string `json:"owner,omitempty"`
	Removed bool   `json:"removed,omitempty"`
}

func viewDataSources(list []sharing.DataSource) []dataSourceView {
	out := make([]dataSourceView, 0, len(list))
	for _, d := range list {
		out = append(out, dataSourceView{Ref: d.Ref, Owner: d.Owner, Removed: d.Removed})
	}
	return out
}

func (s *Server) handleShare(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Documents  []string `json:"documents"`
		Declined   []string `json:"declined"`
		Recipient  string   `json:"recipient"`
		Permission string   `json:"permission"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}

	result, err := s.sharing.Share(r.Context(), ActorFrom(r.Context()), sharing.ShareRequest{
		DocumentRefs: req.Documents, DeclinedRefs: req.Declined,
		Recipient: req.Recipient, Permission: domain.Permission(req.Permission),
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, viewShareResult(result))
}

func (s *Server) handleShareByTag(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Tags       []string `json:"tags"`
		Recipient  string   `json:"recipient"`
		Permission string   `json:"permission"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}

	result, err := s.sharing.ShareByTag(r.Context(), ActorFrom(r.Context()),
		req.Tags, req.Recipient, domain.Permission(req.Permission))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, viewShareResult(result))
}

func viewShareResult(res sharing.ShareResult) map[string]any {
	granted := make([]targetView, 0, len(res.Granted))
	for _, t := range res.Granted {
		granted = append(granted, targetView{ID: t.ID, Address: t.Address.String(), Title: t.Title})
	}
	// Skipped documents are reported with reasons rather than dropped: a share
	// that half-succeeded without saying so is worse than one that failed.
	skipped := make([]map[string]string, 0, len(res.Skipped))
	for _, sk := range res.Skipped {
		skipped = append(skipped, map[string]string{"ref": sk.Ref, "reason": sk.Reason})
	}
	return map[string]any{
		"batch_id": res.BatchID, "recipient": viewPrincipal(res.Recipient),
		"granted": granted, "skipped": skipped, "declined": res.Declined,
	}
}

func (s *Server) handleListAccess(w http.ResponseWriter, r *http.Request) {
	grants, err := s.sharing.ListAccess(r.Context(), ActorFrom(r.Context()), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]grantView, 0, len(grants))
	for _, g := range grants {
		out = append(out, grantView{
			Principal: viewPrincipal(g.Principal), Permission: string(g.Permission),
			Reason: g.Reason, GrantedBy: g.GrantedBy, BatchID: g.BatchID,
			CreatedAt: g.CreatedAt, CanRevoke: g.CanRevoke,
		})
	}
	// Whose data it holds: everyone above sees it only if they may see each
	// one's data too (docs/adr/0038).
	sources, err := s.sharing.DataSources(r.Context(), ActorFrom(r.Context()), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"access": out, "holds_data_from": viewDataSources(sources)})
}

// handleSharedWith answers "what have I given this person?": the caller's
// own documents a person or group can open, and through which grants.
func (s *Server) handleSharedWith(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("principal") == "" {
		s.fail(w, r, domain.Invalid("principal is required"))
		return
	}
	result, err := s.sharing.SharedWith(r.Context(), ActorFrom(r.Context()),
		q.Get("principal"), q.Get("path"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	docs := result.Documents
	type via struct {
		Grantee    string    `json:"grantee"`
		Permission string    `json:"permission"`
		Reason     string    `json:"reason"`
		GrantedAt  time.Time `json:"granted_at"`
		Folder     string    `json:"folder,omitempty"`
	}
	type shared struct {
		ID         uuid.UUID `json:"id"`
		Address    string    `json:"address"`
		Title      string    `json:"title"`
		Permission string    `json:"permission"`
		Via        []via     `json:"via"`
	}
	out := make([]shared, 0, len(docs))
	for _, d := range docs {
		v := shared{
			ID: d.Document.ID, Address: d.Document.Address.String(), Title: d.Document.Title,
			Permission: string(d.Permission), Via: make([]via, 0, len(d.Via)),
		}
		for _, g := range d.Via {
			v.Via = append(v.Via, via{g.Grantee, string(g.Permission), g.Reason, g.GrantedAt, g.Folder})
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"principal": viewPrincipal(result.Principal), "documents": out,
		"folders": viewFolderShares(result.Folders), "truncated": result.Truncated,
	})
}

type folderShareView struct {
	ID         uuid.UUID     `json:"id"`
	Folder     string        `json:"folder"`
	Principal  principalView `json:"principal"`
	Permission string        `json:"permission"`
	CreatedAt  time.Time     `json:"created_at"`
}

func viewFolderShares(shares []sharing.FolderShare) []folderShareView {
	out := make([]folderShareView, 0, len(shares))
	for _, f := range shares {
		out = append(out, folderShareView{
			ID: f.ID, Folder: f.Folder.String(), Principal: viewPrincipal(f.Principal),
			Permission: string(f.Permission), CreatedAt: f.CreatedAt,
		})
	}
	return out
}

// handleShareFolder makes a standing folder share and applies it to what is
// already there.
func (s *Server) handleShareFolder(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Folder     string `json:"folder"`
		Recipient  string `json:"recipient"`
		Permission string `json:"permission"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	res, err := s.sharing.ShareFolder(r.Context(), ActorFrom(r.Context()), req.Folder, req.Recipient,
		domain.Permission(req.Permission))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	granted := make([]string, 0, len(res.Granted))
	for _, g := range res.Granted {
		granted = append(granted, g.Address.String())
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"folder_share": viewFolderShares([]sharing.FolderShare{res.Share})[0],
		"granted":      granted, "skipped": res.Skipped,
	})
}

func (s *Server) handleListFolderShares(w http.ResponseWriter, r *http.Request) {
	shares, err := s.sharing.ListFolderShares(r.Context(), ActorFrom(r.Context()))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"folder_shares": viewFolderShares(shares)})
}

func (s *Server) handleUnshareFolder(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	revoked, err := s.sharing.UnshareFolder(r.Context(), ActorFrom(r.Context()),
		q.Get("folder"), q.Get("principal"), boolParam(r, "revoke_existing"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"revoked": revoked})
}

func (s *Server) handleRevokeAccess(w http.ResponseWriter, r *http.Request) {
	principal := r.URL.Query().Get("principal")
	if principal == "" {
		s.fail(w, r, domain.Invalid("principal is required"))
		return
	}
	if err := s.sharing.Revoke(r.Context(), ActorFrom(r.Context()),
		r.PathValue("id"), principal); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleRecentAccess answers "what was I given access to recently?" -- read
// from the append-only event log, filtered to access that still exists.
func (s *Server) handleRecentAccess(w http.ResponseWriter, r *http.Request) {
	since := time.Now().Add(-14 * 24 * time.Hour)
	if raw := r.URL.Query().Get("since"); raw != "" {
		parsed, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			s.fail(w, r, domain.Invalid("since must be an RFC3339 timestamp"))
			return
		}
		since = parsed
	}

	grants, err := s.sharing.RecentGrants(r.Context(), ActorFrom(r.Context()),
		since, intParam(r, "limit", 50))
	if err != nil {
		s.fail(w, r, err)
		return
	}

	out := make([]map[string]any, 0, len(grants))
	for _, g := range grants {
		out = append(out, map[string]any{
			"document":   targetView{ID: g.Document.ID, Address: g.Document.Address.String(), Title: g.Document.Title},
			"permission": string(g.Permission),
			"reason":     g.Reason,
			"granted_by": g.GrantedBy,
			"granted_at": g.GrantedAt,
			"batch_id":   g.BatchID,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"granted": out, "since": since})
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	actor := ActorFrom(r.Context())

	query := search_Query(q, r)
	result, err := s.search.Search(r.Context(), actor, query)
	if err != nil {
		s.fail(w, r, err)
		return
	}

	hits := make([]searchHitView, 0, len(result.Hits))
	for _, h := range result.Hits {
		hits = append(hits, viewSearchHit(h))
	}
	s.withHitChecks(r.Context(), hits)
	facets := map[string]any{
		"spaces": facetViews(result.Facets.Spaces),
		"tags":   facetViews(result.Facets.Tags),
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"hits": hits, "found": result.Found, "page": result.Page,
		"took_ms": result.TookMs, "facets": facets,
	})
}

func splitCSV(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
