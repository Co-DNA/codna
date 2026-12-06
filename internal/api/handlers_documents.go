package api

import (
	"context"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/Co-DNA/codna/internal/agentview"
	"github.com/Co-DNA/codna/internal/check"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/markdown"
	"github.com/Co-DNA/codna/internal/reads"
	"github.com/Co-DNA/codna/internal/suggest"
	"github.com/google/uuid"
)

func (s *Server) handleListDocuments(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	filter := document.ListFilter{
		PathPrefix: q.Get("path"),
		// exact: the documents directly in the folder, not those beneath it --
		// a folder's own page, which lists its subfolders separately.
		PathExact: boolParam(r, "exact"),
		Limit:     intParam(r, "limit", 50),
		Offset:    intParam(r, "offset", 0),
	}
	if raw := q.Get("space"); raw != "" {
		space := domain.Space(raw)
		if !space.Valid() {
			s.fail(w, r, domain.Invalid("unknown space %q", raw))
			return
		}
		filter.Space = &space
	}
	if raw := q.Get("status"); raw != "" {
		status := domain.DocumentStatus(raw)
		if !status.Valid() {
			s.fail(w, r, domain.Invalid("unknown status %q", raw))
			return
		}
		filter.Status = &status
	}
	if raw := q.Get("tags"); raw != "" {
		filter.Tags = strings.Split(raw, ",")
	}
	filter.Sort = q.Get("sort")
	// Where a wiki page's check stands (docs/adr/0056).
	filter.Check = q.Get("check")
	// The restore listing: tombstones the caller could bring back.
	filter.OnlyDeleted = boolParam(r, "deleted")

	docs, more, err := s.documents.ListPage(r.Context(), ActorFrom(r.Context()), filter)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"documents": s.withChecks(r.Context(), viewDocuments(docs)), "more": more})
}

// handleDocumentTree answers one level of a space: the subfolders of a folder
// and the documents directly in it. The sidebar walks a knowledge base with
// this, one folder at a time.
func (s *Server) handleDocumentTree(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	space := domain.Space(q.Get("space"))
	if !space.Valid() {
		s.fail(w, r, domain.Invalid("space is required: raw, wiki, or output"))
		return
	}
	tree, err := s.documents.Tree(r.Context(), ActorFrom(r.Context()), space, q.Get("path"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, viewTree(tree))
}

// handleFolders answers every folder in a space at once, with the tree's
// counts, so choosing where a document goes is picking a folder that exists
// rather than typing one and making a new folder of a typo.
func (s *Server) handleFolders(w http.ResponseWriter, r *http.Request) {
	space := domain.Space(r.URL.Query().Get("space"))
	if !space.Valid() {
		s.fail(w, r, domain.Invalid("space is required: raw, wiki, or output"))
		return
	}
	folders, err := s.documents.Folders(r.Context(), ActorFrom(r.Context()), space)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, viewFolders(space, folders))
}

func (s *Server) handleCreateDocument(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Space       string         `json:"space"`
		Path        string         `json:"path"`
		Slug        string         `json:"slug"`
		Title       string         `json:"title"`
		Content     string         `json:"content"`
		Tags        []string       `json:"tags"`
		Status      string         `json:"status"`
		Frontmatter map[string]any `json:"frontmatter"`
		// FrontmatterInContent says the --- block at the top of content is
		// the whole of the page's frontmatter (docs/adr/0049).
		FrontmatterInContent bool `json:"frontmatter_in_content"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}

	doc, err := s.documents.Create(r.Context(), ActorFrom(r.Context()), document.CreateInput{
		Space: domain.Space(req.Space), Path: req.Path, Slug: req.Slug,
		Title: req.Title, Content: req.Content, Tags: req.Tags,
		Status: domain.DocumentStatus(req.Status), FrontmatterExtra: req.Frontmatter,
		HeaderIsFrontmatter: req.FrontmatterInContent,
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"document": s.fullDocument(r.Context(), doc)})
}

func (s *Server) handleGetDocument(w http.ResponseWriter, r *http.Request) {
	doc, err := s.documents.Get(r.Context(), ActorFrom(r.Context()), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"document": s.fullDocument(r.Context(), doc)})
}

func (s *Server) handleGetByAddress(w http.ResponseWriter, r *http.Request) {
	address := r.URL.Query().Get("address")
	if address == "" {
		s.fail(w, r, domain.Invalid("address is required"))
		return
	}
	doc, err := s.documents.Get(r.Context(), ActorFrom(r.Context()), address)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"document": s.fullDocument(r.Context(), doc)})
}

func (s *Server) handleUpdateDocument(w http.ResponseWriter, r *http.Request) {
	// Pointers throughout: a nil field is "leave unchanged", which is what
	// makes editing only the tags safe while somebody else edits the body.
	var req struct {
		Title           *string         `json:"title"`
		Content         *string         `json:"content"`
		Tags            *[]string       `json:"tags"`
		Status          *string         `json:"status"`
		Frontmatter     *map[string]any `json:"frontmatter"`
		ChangeSummary   string          `json:"change_summary"`
		ExpectedVersion *int32          `json:"expected_version"`
		// FrontmatterInContent says the --- block at the top of content is
		// the whole of the page's frontmatter: the editor sends the text with
		// the block put back at its top (docs/adr/0049).
		FrontmatterInContent bool `json:"frontmatter_in_content"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}

	in := document.UpdateInput{
		Title: req.Title, Content: req.Content, Tags: req.Tags,
		FrontmatterExtra: req.Frontmatter, ChangeSummary: req.ChangeSummary,
		ExpectedVersion: req.ExpectedVersion, HeaderIsFrontmatter: req.FrontmatterInContent,
	}
	if req.Status != nil {
		status := domain.DocumentStatus(*req.Status)
		in.Status = &status
	}

	doc, err := s.documents.Update(r.Context(), ActorFrom(r.Context()), r.PathValue("id"), in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"document": s.fullDocument(r.Context(), doc)})
}

// handleEditDocument changes a page without the rest of it being sent back:
// a list of text-anchored edits (markdown.Edit), and a title or tags, as one
// revision -- or with dry_run, the diff it would make.
func (s *Server) handleEditDocument(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Edits           []markdown.Edit `json:"edits"`
		Title           *string         `json:"title"`
		Tags            *[]string       `json:"tags"`
		ChangeSummary   string          `json:"change_summary"`
		ExpectedVersion *int32          `json:"expected_version"`
		DryRun          bool            `json:"dry_run"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	res, err := s.documents.Edit(r.Context(), ActorFrom(r.Context()), r.PathValue("id"), document.EditInput{
		Edits: req.Edits, Title: req.Title, Tags: req.Tags,
		ChangeSummary: req.ChangeSummary, ExpectedVersion: req.ExpectedVersion, DryRun: req.DryRun,
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	notes := res.Notes
	if notes == nil {
		notes = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"document": s.fullDocument(r.Context(), res.Document),
		"saved":    res.Saved, "dry_run": req.DryRun, "notes": notes,
		"diff": document.UnifiedDiff(res.Before, res.After),
	})
}

// handleRevertDocument makes an earlier version current again, as a new
// revision.
func (s *Server) handleRevertDocument(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Version       int32  `json:"version"`
		ChangeSummary string `json:"change_summary"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	doc, err := s.documents.Revert(r.Context(), ActorFrom(r.Context()), r.PathValue("id"), req.Version, req.ChangeSummary)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"document": s.fullDocument(r.Context(), doc)})
}

func (s *Server) handleDeleteDocument(w http.ResponseWriter, r *http.Request) {
	if err := s.documents.Delete(r.Context(), ActorFrom(r.Context()), r.PathValue("id")); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRestoreDocument(w http.ResponseWriter, r *http.Request) {
	doc, err := s.documents.Restore(r.Context(), ActorFrom(r.Context()), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"document": s.fullDocument(r.Context(), doc)})
}

func (s *Server) handleMoveDocument(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Address string `json:"address"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	target, err := domain.ParseAddress(req.Address)
	if err != nil {
		s.fail(w, r, domain.Invalid("%v", err))
		return
	}

	doc, err := s.documents.Move(r.Context(), ActorFrom(r.Context()), r.PathValue("id"), target)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"document": s.fullDocument(r.Context(), doc)})
}

func (s *Server) handleHistory(w http.ResponseWriter, r *http.Request) {
	revisions, err := s.documents.History(r.Context(), ActorFrom(r.Context()),
		r.PathValue("id"), intParam(r, "limit", 50), intParam(r, "offset", 0))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	views := s.withAuthors(r.Context(), revisions)
	// Versions made by accepting a suggested change name it: they are shown
	// as an AI's, with the call that suggested them.
	if s.suggest != nil {
		accepted, err := s.suggest.Accepted(r.Context(), ActorFrom(r.Context()), r.PathValue("id"))
		if err != nil {
			s.fail(w, r, err)
			return
		}
		for i := range views {
			if sg, ok := accepted[views[i].Version]; ok {
				views[i].Suggestion = viewAccepted(sg)
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"revisions": views})
}

func (s *Server) handleRevision(w http.ResponseWriter, r *http.Request) {
	parsed, err := strconv.ParseInt(r.PathValue("version"), 10, 32)
	if err != nil || parsed <= 0 {
		s.fail(w, r, domain.Invalid("version must be a positive number"))
		return
	}
	version := int32(parsed)

	rev, err := s.documents.Revision(r.Context(), ActorFrom(r.Context()), r.PathValue("id"), version)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	view := s.withAuthors(r.Context(), []document.RevisionSummary{rev.RevisionSummary})[0]
	view.Content = &rev.Content
	view.FrontmatterText = markdown.HeaderBlock(rev.FrontmatterExtra)
	writeJSON(w, http.StatusOK, map[string]any{"revision": view})
}

func (s *Server) handleDiff(w http.ResponseWriter, r *http.Request) {
	from := intParam(r, "from", 0)
	to := intParam(r, "to", 0)
	if from <= 0 || to <= 0 {
		s.fail(w, r, domain.Invalid("from and to are required version numbers"))
		return
	}

	diff, err := s.documents.Diff(r.Context(), ActorFrom(r.Context()), r.PathValue("id"), from, to)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"from": diff.From, "to": diff.To, "unified": diff.Unified,
	})
}

// handleAsAgent is a page as an AI tool reading it for this person receives
// it from get_document: the same header and text, byte for byte
// (internal/agentview). Viewing as an agent, it is what that agent receives.
// A person looking is not an agent reading, so no read is counted
// (Usage.AgentRead is get_document's alone).
func (s *Server) handleAsAgent(w http.ResponseWriter, r *http.Request) {
	actor := ActorFrom(r.Context())
	doc, err := s.documents.Get(r.Context(), actor, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	page := agentview.For(r.Context(), actor, doc, s.people, s.files)
	// Its check: line, as get_document's header has it (docs/adr/0056).
	if s.checks != nil && doc.Address.Space == domain.SpaceWiki {
		if c, err := s.checks.Of(r.Context(), doc); err == nil {
			page.Check = check.Line(c, doc.Version)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"text": agentview.Text(page, doc.Content)})
}

// handleAIWritten is what AI tools wrote into a page by suggesting changes
// someone accepted (adr/0024): each accepted suggestion, newest first, with
// the lines it put in. The page marks the blocks whose text still matches
// them; a later edit by a person ends the match. Whoever can read the page
// sees it, as they see its history, whose summaries already name the
// suggester and the reason.
func (s *Server) handleAIWritten(w http.ResponseWriter, r *http.Request) {
	out := []aiWrittenView{}
	if s.suggest == nil {
		writeJSON(w, http.StatusOK, map[string]any{"accepted": out})
		return
	}
	accepted, err := s.suggest.Accepted(r.Context(), ActorFrom(r.Context()), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	ids := make([]uuid.UUID, 0, len(accepted))
	for _, sg := range accepted {
		if sg.DecidedBy != nil {
			ids = append(ids, *sg.DecidedBy)
		}
	}
	names := s.lookup(r.Context(), ids)
	for version, sg := range accepted {
		// A script's suggestion is not an AI's writing (docs/adr/0035).
		if domain.AutomationOf(sg.Via) != "" {
			continue
		}
		v := aiWrittenView{
			Version: version, SuggestedBy: viewEditSuggestion(sg).SuggestedBy, Reason: sg.Reason,
			AcceptedAt: sg.DecidedAt, Lines: []addedLineView{},
		}
		if sg.DecidedBy != nil {
			if p, ok := names[*sg.DecidedBy]; ok {
				pv := viewPerson(p)
				v.AcceptedBy = &pv
			}
		}
		for _, l := range suggest.AddedLines(sg.Diff) {
			v.Lines = append(v.Lines, addedLineView{Text: l.Text, Replaced: l.Replaced})
		}
		out = append(out, v)
	}
	direct, err := s.aiEdits(r.Context(), ActorFrom(r.Context()), r.PathValue("id"), accepted)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out = append(out, direct...)
	sort.Slice(out, func(i, j int) bool { return out[i].Version > out[j].Version })
	writeJSON(w, http.StatusOK, map[string]any{"accepted": out})
}

// aiEditsLooked is how far back in a page's history the margin looks for
// versions an AI tool wrote directly, and aiEditsShown how many it takes.
const (
	aiEditsLooked = 200
	aiEditsShown  = 30
)

// aiEdits is what people's AI tools wrote into a page as them over MCP
// (docs/adr/0033), each version with the lines it put in, as accepted
// suggestions are: the margin marks them the same way. A version an
// accepted suggestion made is that suggestion's, not counted twice.
//
// Two kinds of version a tool saved hold nothing it wrote. A version saved
// in raw is source material as it came (an email, a transcript): the tool
// that filed it wrote none of it, wherever the page has been moved since.
// And a revert puts back what an earlier version said, often what a person
// wrote: only a line that version did not have is the tool's.
func (s *Server) aiEdits(ctx context.Context, actor domain.Actor, ref string, accepted map[int32]suggest.EditSuggestion) ([]aiWrittenView, error) {
	hist, err := s.documents.History(ctx, actor, ref, aiEditsLooked, 0)
	if err != nil {
		return nil, err
	}
	var made []document.RevisionSummary
	for _, rv := range hist {
		if _, ok := accepted[rv.Version]; ok || reads.ToolOf(rv.Via) == "" {
			continue
		}
		if rv.Address.Space == domain.SpaceRaw {
			continue
		}
		if rv.ChangeKind != "content" && rv.ChangeKind != "create" {
			continue
		}
		made = append(made, rv)
		if len(made) == aiEditsShown {
			break
		}
	}
	if len(made) == 0 {
		return nil, nil
	}
	ids := []uuid.UUID{}
	for _, rv := range made {
		if rv.AuthorID != nil {
			ids = append(ids, *rv.AuthorID)
		}
	}
	names := s.lookup(ctx, ids)
	out := make([]aiWrittenView, 0, len(made))
	for _, rv := range made {
		var lines []suggest.AddedLine
		if rv.Version == 1 || rv.ChangeKind == "create" {
			first, err := s.documents.Revision(ctx, actor, ref, rv.Version)
			if err != nil {
				return nil, err
			}
			lines = suggest.WrittenLines(first.Content)
		} else {
			d, err := s.documents.Diff(ctx, actor, ref, rv.Version-1, rv.Version)
			if err != nil {
				return nil, err
			}
			lines = suggest.AddedLines(d.Unified)
		}
		if n, ok := document.RestoredFrom(rv); ok {
			back, err := s.documents.Revision(ctx, actor, ref, n)
			if err != nil {
				return nil, err
			}
			if lines = notIn(lines, back.Content); len(lines) == 0 {
				continue
			}
		}
		by := suggesterView{ID: rv.AuthorID, Tool: reads.ToolOf(rv.Via)}
		if rv.AuthorID != nil {
			if p, ok := names[*rv.AuthorID]; ok {
				by.Name = p.Name
			}
		}
		at := rv.CreatedAt
		v := aiWrittenView{Version: rv.Version, SuggestedBy: by, Reason: rv.ChangeSummary, Direct: true, At: &at, Lines: []addedLineView{}}
		for _, l := range lines {
			v.Lines = append(v.Lines, addedLineView{Text: l.Text, Replaced: l.Replaced})
		}
		out = append(out, v)
	}
	return out, nil
}

// notIn is the lines that are not a line of content, as the margin matches
// them: by their text, trimmed.
func notIn(lines []suggest.AddedLine, content string) []suggest.AddedLine {
	had := map[string]bool{}
	for _, l := range strings.Split(content, "\n") {
		had[strings.TrimSpace(l)] = true
	}
	var out []suggest.AddedLine
	for _, l := range lines {
		if !had[strings.TrimSpace(l.Text)] {
			out = append(out, l)
		}
	}
	return out
}

func (s *Server) handleBacklinks(w http.ResponseWriter, r *http.Request) {
	links, err := s.documents.Backlinks(r.Context(), ActorFrom(r.Context()), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]map[string]any, 0, len(links))
	for _, l := range links {
		out = append(out, map[string]any{
			"document": targetView{ID: l.Document.ID, Address: l.Document.Address.String(), Title: l.Document.Title},
			"state":    string(l.State),
			"text":     l.LinkText,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"backlinks": out})
}

// handleGraph answers the links between pages as a graph (docs/adr/0046):
// every page the caller can read and the links among them, or with `around`
// the pages within `depth` links of one.
func (s *Server) handleGraph(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := document.GraphFilter{Around: q.Get("around")}
	if v := q.Get("space"); v != "" {
		space := domain.Space(v)
		f.Space = &space
	}
	if v := q.Get("depth"); v != "" {
		depth, err := strconv.Atoi(v)
		if err != nil || depth < 1 {
			s.fail(w, r, domain.Invalid("depth is 1 to %d links", document.MaxGraphDepth))
			return
		}
		f.Depth = depth
	}
	g, err := s.documents.Graph(r.Context(), ActorFrom(r.Context()), f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	type nodeView struct {
		targetView
		Depth int   `json:"depth"`
		Reads int64 `json:"reads"`
	}
	type edgeView struct {
		Source uuid.UUID `json:"source"`
		Target uuid.UUID `json:"target"`
		State  string    `json:"state"`
	}
	nodes := make([]nodeView, 0, len(g.Nodes))
	for _, n := range g.Nodes {
		nodes = append(nodes, nodeView{
			targetView: targetView{ID: n.Document.ID, Address: n.Document.Address.String(), Title: n.Document.Title},
			Depth:      n.Depth,
			Reads:      n.Reads,
		})
	}
	edges := make([]edgeView, 0, len(g.Edges))
	for _, e := range g.Edges {
		edges = append(edges, edgeView{Source: e.Source, Target: e.Target, State: string(e.State)})
	}
	// total says how many pages there were to draw, so a graph cut at the
	// cap says it is part of them rather than passing for the whole.
	writeJSON(w, http.StatusOK, map[string]any{"nodes": nodes, "edges": edges, "total": g.Total})
}
