package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/dashboard"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/markdown"
)

// Pages that are dashboards (docs/adr/0036).

func (s *Server) handlePublishDashboard(w http.ResponseWriter, r *http.Request) {
	if s.dashboards == nil {
		s.fail(w, r, domain.Invalid("dashboards are not configured on this server"))
		return
	}
	var req struct {
		Document    string          `json:"document"`
		Title       string          `json:"title"`
		Description string          `json:"description"`
		HTML        string          `json:"html"`
		Data        json.RawMessage `json:"data"`
		// Sources are the data pages to draw from, by the name the drawing
		// reads each by: an address or id, or null to take one out.
		Sources         map[string]*string `json:"sources"`
		ChangeSummary   string             `json:"change_summary"`
		ExpectedVersion *int32             `json:"expected_version"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	in := dashboard.PublishInput{
		Document: req.Document, Title: req.Title, Description: req.Description, HTML: req.HTML,
		ChangeSummary: req.ChangeSummary, ExpectedVersion: req.ExpectedVersion,
	}
	if data := bytes.TrimSpace(req.Data); len(data) > 0 && string(data) != "null" {
		changes, err := markdown.DatasetChanges(data)
		if err != nil {
			s.fail(w, r, domain.Invalid("%s", err))
			return
		}
		in.Data = changes
	}
	in.Sources = sourceInputs(req.Sources)
	got, err := s.dashboards.Publish(r.Context(), ActorFrom(r.Context()), in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	status := http.StatusOK
	if got.Created {
		status = http.StatusCreated
	}
	out := map[string]any{
		"document": s.fullDocument(r.Context(), got.Document),
		"drawing":  nil,
		"created":  got.Created,
	}
	// A data page shows no drawing (docs/adr/0042).
	if got.Drawing.Name != "" {
		out["drawing"] = viewFile(got.Drawing)
	}
	if len(got.Unnamed) > 0 {
		out["unnamed"] = got.Unnamed
	}
	writeJSON(w, status, out)
}

// sourceInputs are the data pages a request names, in the order of their
// names, so the page they are written into reads the same each time.
func sourceInputs(named map[string]*string) []dashboard.SourceInput {
	out := make([]dashboard.SourceInput, 0, len(named))
	for name, document := range named {
		src := dashboard.SourceInput{Name: name}
		if document != nil {
			src.Document = *document
		}
		out = append(out, src)
	}
	slices.SortFunc(out, func(a, b dashboard.SourceInput) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// handleServeDrawing serves a dashboard's drawing, with its page's data put
// in, at its file's path: /api/dashboards/output/dashboards/campaigns.files/
// dashboard.html. The HTML is someone else's code; the headers are what keep
// it in a sandbox of its own (dashboard.CSP).
func (s *Server) handleServeDrawing(w http.ResponseWriter, r *http.Request) {
	if s.dashboards == nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	// Only into a frame. Opened as a page of its own, a drawing would be
	// whatever its author made it look like -- a sign-in form, say -- at an
	// address on this instance, with nothing of CoDNA around it. A browser
	// says what it is fetching for. One signed in must say a frame; a
	// browser too old to say anything is refused too. A client with a token
	// is not a browser showing it to anyone.
	switch dest := r.Header.Get("Sec-Fetch-Dest"); {
	case dest == "iframe" || dest == "frame":
	case dest == "" && ActorFrom(r.Context()).Via != domain.AuthSession:
	default:
		s.fail(w, r, domain.Invalid("a dashboard is shown in its page: open the page"))
		return
	}
	served, err := s.dashboards.Serve(r.Context(), ActorFrom(r.Context()), r.PathValue("path"), r.URL.Query().Get("theme"),
		strings.TrimRight(s.instance.PublicURL, "/"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", dashboard.CSP)
	// A library's request does not tell its CDN which page asked.
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	// Asked about again each time, as a file is: a share taken away holds
	// from the next view, and new numbers show at once.
	h.Set("Cache-Control", "private, no-cache")
	h.Set("ETag", served.ETag)
	if r.Header.Get("If-None-Match") == served.ETag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	_, _ = w.Write(served.Body)
}

type refresherView struct {
	Automation  string    `json:"automation"`
	RefreshedAt time.Time `json:"refreshed_at"`
	Yours       bool      `json:"yours"`
	// Only for the automation's owner.
	ID          *uuid.UUID   `json:"id,omitempty"`
	URL         string       `json:"url,omitempty"`
	Kind        string       `json:"kind,omitempty"`
	Enabled     *bool        `json:"enabled,omitempty"`
	LastFailure *failureView `json:"last_failure,omitempty"`
}

type failureView struct {
	At    time.Time `json:"at"`
	Error string    `json:"error"`
}

// handleRefresher says what keeps a page's numbers current: the automation
// that last wrote it, and when. Its owner is also told which automation, and
// how its last run went.
func (s *Server) handleRefresher(w http.ResponseWriter, r *http.Request) {
	if s.dashboards == nil {
		writeJSON(w, http.StatusOK, map[string]any{"refresher": nil})
		return
	}
	got, err := s.dashboards.RefresherOf(r.Context(), ActorFrom(r.Context()), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if got == nil {
		writeJSON(w, http.StatusOK, map[string]any{"refresher": nil})
		return
	}
	view := refresherView{Automation: got.Automation, RefreshedAt: got.RefreshedAt, Yours: got.Yours}
	if got.Yours {
		id, enabled := got.ID, got.Enabled
		view.ID, view.URL, view.Kind, view.Enabled = &id, "/automations/"+id.String(), got.Kind, &enabled
		if f := got.LastFailure; f != nil {
			view.LastFailure = &failureView{At: f.At, Error: f.Error}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"refresher": view})
}

// What a dashboard keeps of what people change in it (docs/adr/0042).

type keptView struct {
	Key string `json:"key"`
	// Value is left out for a key that was taken out.
	Value json.RawMessage `json:"value,omitempty"`
	By    string          `json:"by"`
	At    time.Time       `json:"at"`
}

// handleDocumentState is what a page keeps, for whoever can read the page:
// each key's value, and who had the dashboard open when it was last changed.
func (s *Server) handleDocumentState(w http.ResponseWriter, r *http.Request) {
	if s.dashboards == nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	got, err := s.dashboards.StateOf(r.Context(), ActorFrom(r.Context()), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	state := map[string]json.RawMessage{}
	changed := map[string]dashboard.ChangedView{}
	for _, k := range got.Keys {
		state[k.Key] = k.Value
		changed[k.Key] = dashboard.ChangedView{By: k.ChangedByName, At: k.ChangedAt}
	}
	out := map[string]any{
		"state": state, "changed": changed,
		"bytes": got.Bytes, "max_bytes": dashboard.MaxStateBytes, "editable": got.Editable,
	}
	// Which of the page's drawings are not run, and why: whoever published
	// one can no longer read the page. The page says so, and offers whoever
	// can edit it to publish the drawing as their own.
	// Not known, the state is not given: the page passes it on to its
	// drawings, and must not pass it to one that is held.
	held, err := s.dashboards.Held(r.Context(), ActorFrom(r.Context()), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out["held"] = held
	// For a drawing this person published: the links under the page's Data
	// heading it was not published to draw, with where each leads, so they
	// can name one from the page (docs/adr/0042).
	// Not known, nothing is offered: the state is still theirs to read.
	unnamed, err := s.dashboards.Unnamed(r.Context(), ActorFrom(r.Context()), r.PathValue("id"))
	if err != nil {
		s.log.Warn("could not say what a page's drawings were not published to draw", "document", r.PathValue("id"),
			"error", err, "request_id", RequestIDFrom(r.Context()))
		unnamed = nil
	}
	shown := map[string][]unnamedView{}
	for drawing, list := range unnamed {
		for _, u := range list {
			v := unnamedView{Name: u.Name, WasNamed: u.WasNamed, Was: u.Was}
			if u.ID != uuid.Nil {
				id := u.ID
				v.ID, v.Title, v.Address = &id, u.Title, u.Address
			}
			shown[drawing] = append(shown[drawing], v)
		}
	}
	out["unnamed"] = shown
	// With ?drawing=, what the page's data pages keep too, as that drawing
	// is given them: for the page to pass on when one of them changes.
	if drawing := r.URL.Query().Get("drawing"); drawing != "" {
		given, err := s.dashboards.SourceStates(r.Context(), ActorFrom(r.Context()), r.PathValue("id"), drawing)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		sources := map[string]any{}
		for _, src := range given {
			if src.Problem != "" {
				continue
			}
			state := map[string]json.RawMessage{}
			changed := map[string]dashboard.ChangedView{}
			for _, k := range src.State {
				state[k.Key] = k.Value
				changed[k.Key] = dashboard.ChangedView{By: k.ChangedByName, At: k.ChangedAt}
			}
			sources[src.Name] = map[string]any{"state": state, "changed": changed, "editable": src.Editable, "version": src.Version}
		}
		out["sources"] = sources
	}
	writeJSON(w, http.StatusOK, out)
}

// handleChangeDocumentState changes what a page keeps: keys set, added to or
// taken out, all of them or none. `drawing` names the drawing that asked,
// when the page around one passes its request on; then whoever published
// that drawing must be able to edit the page too.
func (s *Server) handleChangeDocumentState(w http.ResponseWriter, r *http.Request) {
	if s.dashboards == nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	var req struct {
		Changes []struct {
			Key   string          `json:"key"`
			Value json.RawMessage `json:"value"`
			Add   *float64        `json:"add"`
		} `json:"changes"`
		Drawing string `json:"drawing"`
		// On is the data page to change the state of, by the name this page
		// gives it; only through a drawing.
		On string `json:"on"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	changes := make([]dashboard.Change, 0, len(req.Changes))
	for _, c := range req.Changes {
		changes = append(changes, dashboard.Change{Key: c.Key, Value: c.Value, Add: c.Add})
	}
	kept, err := s.dashboards.ChangeState(r.Context(), ActorFrom(r.Context()), r.PathValue("id"), changes,
		dashboard.By{Drawing: req.Drawing, On: req.On})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]keptView, 0, len(kept))
	for _, k := range kept {
		out = append(out, keptView{Key: k.Key, Value: k.Value, By: k.ChangedByName, At: k.ChangedAt})
	}
	writeJSON(w, http.StatusOK, map[string]any{"kept": out})
}

// unnamedView is a link a drawing was not published to draw, as its
// publisher is shown it. One they cannot read has only its name.
type unnamedView struct {
	Name    string     `json:"name"`
	ID      *uuid.UUID `json:"id,omitempty"`
	Title   string     `json:"title,omitempty"`
	Address string     `json:"address,omitempty"`
	// WasNamed says they had named this name for another page; Was is that
	// page's address, when they can still read it.
	WasNamed bool   `json:"was_named,omitempty"`
	Was      string `json:"was,omitempty"`
}

// handleNameDrawingSource names one data page for a drawing the caller
// published: the link called `name`, leading to the page `document` as the
// page showed it to them.
func (s *Server) handleNameDrawingSource(w http.ResponseWriter, r *http.Request) {
	if s.dashboards == nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	var req struct {
		Drawing  string    `json:"drawing"`
		Name     string    `json:"name"`
		Document uuid.UUID `json:"document"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.dashboards.NameSource(r.Context(), ActorFrom(r.Context()), r.PathValue("id"), req.Drawing, req.Name, req.Document); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"named": req.Name})
}

// handleAdoptDrawing publishes the drawing a page shows again as the
// caller's own, with the same HTML: for whoever can edit the page, when the
// drawing's publisher has left or lost the page (docs/adr/0042).
func (s *Server) handleAdoptDrawing(w http.ResponseWriter, r *http.Request) {
	if s.dashboards == nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	// Which drawing, by its file's name; none means the first the page shows.
	var req struct {
		Drawing string `json:"drawing"`
	}
	if r.ContentLength != 0 {
		if err := decodeJSON(w, r, &req); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	got, err := s.dashboards.Adopt(r.Context(), ActorFrom(r.Context()), r.PathValue("id"), req.Drawing)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := map[string]any{
		"document": s.fullDocument(r.Context(), got.Document),
		"drawing":  viewFile(got.Drawing),
	}
	if len(got.Unnamed) > 0 {
		out["unnamed"] = got.Unnamed
	}
	if len(got.Carried) > 0 {
		out["carried"] = got.Carried
	}
	writeJSON(w, http.StatusOK, out)
}

// handleClearDocumentState takes one key out of what a page keeps (?key=),
// or all of them: for whoever can edit the page, by their own hand.
func (s *Server) handleClearDocumentState(w http.ResponseWriter, r *http.Request) {
	if s.dashboards == nil {
		s.fail(w, r, domain.ErrNotFound)
		return
	}
	var key *string
	if r.URL.Query().Has("key") {
		k := r.URL.Query().Get("key")
		key = &k
	}
	gone, err := s.dashboards.ClearState(r.Context(), ActorFrom(r.Context()), r.PathValue("id"), key)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"cleared": gone})
}
