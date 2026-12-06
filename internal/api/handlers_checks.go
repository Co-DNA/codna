package api

import (
	"context"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/check"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/reads"
)

// A wiki page's check (docs/adr/0056): where it stands, on single-document
// responses and list rows, and the marks behind it.

// checkView is where a page stands. Checked is the check standing, also
// under an outdated mark; Outdated is the outdated mark. UntilZone is the
// zone the check's day is said in, as on markView.
type checkView struct {
	State     string     `json:"state"`
	Checked   *markView  `json:"checked,omitempty"`
	Outdated  *markView  `json:"outdated,omitempty"`
	Changed   bool       `json:"changed_since,omitempty"`
	Until     *time.Time `json:"until,omitempty"`
	UntilZone string     `json:"until_zone,omitempty"`
}

// markView is one mark: who made it, through what, on which version.
// UntilZone is the IANA zone of whoever made a check, which the day it runs
// to is said in, so it reads as the day they gave; absent for UTC.
type markView struct {
	ID        uuid.UUID       `json:"id"`
	Kind      string          `json:"kind"`
	By        checkPersonView `json:"by"`
	Version   int32           `json:"version"`
	Until     *time.Time      `json:"until,omitempty"`
	UntilZone string          `json:"until_zone,omitempty"`
	Reason    string          `json:"reason,omitempty"`
	At        time.Time       `json:"at"`
}

// checkPersonView names who made a mark, and the AI tool or automation it
// came through, as a comment's author is named.
type checkPersonView struct {
	ID         *uuid.UUID `json:"id,omitempty"`
	Name       string     `json:"name"`
	Email      string     `json:"email,omitempty"`
	Agent      string     `json:"agent,omitempty"`
	Automation string     `json:"automation,omitempty"`
	Tool       string     `json:"tool,omitempty"`
}

func viewMark(m check.Mark) markView {
	return markView{
		ID: m.ID, Kind: m.Kind, Version: m.Version, Until: m.Until, UntilZone: m.UntilZone, Reason: m.Reason, At: m.At,
		By: checkPersonView{
			ID: m.By.ID, Name: m.By.String(), Email: m.By.Email, Agent: m.By.Agent,
			Automation: m.By.Automation, Tool: reads.ToolOf(m.Via),
		},
	}
}

func viewCheck(c check.Check, version int32) *checkView {
	v := &checkView{State: string(c.State), Changed: c.ChangedSince(version)}
	if c.Base != nil {
		m := viewMark(*c.Base)
		v.Checked = &m
		v.Until, v.UntilZone = c.Base.Until, c.Base.UntilZone
	}
	if c.Flag != nil {
		m := viewMark(*c.Flag)
		v.Outdated = &m
	}
	return v
}

// withChecks puts each wiki page's check on its view, in one query. A
// check that cannot be read is left off: the page is still the page.
func (s *Server) withChecks(ctx context.Context, views []documentView) []documentView {
	if s.checks == nil {
		return views
	}
	var ids []uuid.UUID
	for _, v := range views {
		if v.Space == string(domain.SpaceWiki) {
			ids = append(ids, v.ID)
		}
	}
	if len(ids) == 0 {
		return views
	}
	all, err := s.checks.OfMany(ctx, ids)
	if err != nil {
		s.log.Warn("could not read checks", "error", err)
		return views
	}
	for i := range views {
		if c, ok := all[views[i].ID]; ok {
			views[i].Check = viewCheck(c, views[i].Version)
		}
	}
	return views
}

// withHitChecks puts each wiki hit's check on it, as a word, in one query.
func (s *Server) withHitChecks(ctx context.Context, hits []searchHitView) {
	if s.checks == nil {
		return
	}
	var ids []uuid.UUID
	for _, h := range hits {
		if h.Space == string(domain.SpaceWiki) {
			if id, err := uuid.Parse(h.ID); err == nil {
				ids = append(ids, id)
			}
		}
	}
	if len(ids) == 0 {
		return
	}
	all, err := s.checks.OfMany(ctx, ids)
	if err != nil {
		s.log.Warn("could not read checks", "error", err)
		return
	}
	for i := range hits {
		if id, err := uuid.Parse(hits[i].ID); err == nil {
			if c, ok := all[id]; ok && c.State != check.Unchecked {
				hits[i].Check = string(c.State)
			}
		}
	}
}

func (s *Server) checksOn(w http.ResponseWriter, r *http.Request) bool {
	if s.checks == nil {
		s.fail(w, r, domain.Invalid("checks are not available on this server"))
		return false
	}
	return true
}

// handleDocumentCheck answers where a page stands, its marks newest first,
// and what the caller may do: check it, mark it outdated, take a mark off.
func (s *Server) handleDocumentCheck(w http.ResponseWriter, r *http.Request) {
	if !s.checksOn(w, r) {
		return
	}
	actor := ActorFrom(r.Context())
	c, marks, doc, err := s.checks.History(r.Context(), actor, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]markView, 0, len(marks))
	for _, m := range marks {
		out = append(out, viewMark(m))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"check": viewCheck(c, doc.Version), "marks": out, "version": doc.Version,
		"can": checkPowers(actor, doc.Address.Space, doc.Access.CanWrite, c),
	})
}

// checkPowers is what the caller may do to a page's check, as the check
// service would allow it: for the buttons, never instead of asking it.
func checkPowers(actor domain.Actor, space domain.Space, canWrite bool, c check.Check) map[string]bool {
	if space != domain.SpaceWiki || actor.ViewedBy != uuid.Nil || actor.IsManagement() {
		return map[string]bool{"check": false, "outdate": false, "clear": false}
	}
	person := !actor.IsAgent()
	clear := false
	switch c.State {
	case check.Outdated:
		mine := c.Flag != nil && c.Flag.By.ID != nil && *c.Flag.By.ID == actor.ID && c.Flag.By.Automation == ""
		clear = mine || (canWrite && person)
	case check.Checked, check.Expired:
		clear = canWrite && person
	}
	return map[string]bool{"check": canWrite && person, "outdate": true, "clear": clear}
}

// handleMarkCheck makes a mark: checked until a date, in the checker's
// time zone, outdated with a reason, or unchecked to take the latest mark
// off.
func (s *Server) handleMarkCheck(w http.ResponseWriter, r *http.Request) {
	if !s.checksOn(w, r) {
		return
	}
	var req struct {
		State    string `json:"state"`
		Until    string `json:"until"`
		TimeZone string `json:"time_zone"`
		Reason   string `json:"reason"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	actor := ActorFrom(r.Context())
	c, doc, err := s.checks.Mark(r.Context(), actor, r.PathValue("id"), check.Input{
		State: check.State(req.State), Until: req.Until, TimeZone: req.TimeZone, Reason: req.Reason,
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"check": viewCheck(c, doc.Version),
		"can":   checkPowers(actor, doc.Address.Space, doc.Access.CanWrite, c),
	})
}
