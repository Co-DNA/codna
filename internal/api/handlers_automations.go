package api

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/automation"
	"github.com/Co-DNA/codna/internal/domain"
)

// automationRequest is the wire shape for creating or updating an automation.
type automationRequest struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Kind        string   `json:"kind"`
	Enabled     bool     `json:"enabled"`
	Triggers    []string `json:"triggers"`
	Scope       struct {
		Space      string   `json:"space"`
		PathPrefix string   `json:"path_prefix"`
		Tags       []string `json:"tags"`
		// Document is one page (adr/0055), as an address or id.
		Document string `json:"document"`
	} `json:"scope"`
	Schedule string `json:"schedule"`
	Timezone string `json:"timezone"`
	Script   string `json:"script"`
	// Model is what its asks go to (adr/0026). Absent on an update keeps
	// the one it has; empty is the instance's default.
	Model *string `json:"model"`
	// From is the incoming connection an incoming automation listens to
	// (adr/0027); absent on an update keeps the one it has.
	From string `json:"from"`
}

func (r automationRequest) input() automation.Input {
	return automation.Input{
		Name: r.Name, Description: r.Description, Kind: automation.Kind(r.Kind),
		Enabled: r.Enabled, Triggers: r.Triggers,
		Scope: automation.Scope{
			Space: r.Scope.Space, PathPrefix: r.Scope.PathPrefix, Tags: r.Scope.Tags,
			Document: r.Scope.Document,
		},
		Schedule: r.Schedule, Timezone: r.Timezone, Script: r.Script, Model: deref(r.Model),
		From: r.From,
	}
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func (s *Server) handleListAutomations(w http.ResponseWriter, r *http.Request) {
	if s.automations == nil {
		s.fail(w, r, domain.Invalid("automations are not enabled on this server"))
		return
	}
	list, err := s.automations.List(r.Context(), ActorFrom(r.Context()), intParam(r, "limit", 100))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"automations": viewAutomations(list),
		// The trigger vocabulary comes from the server so a UI or an agent
		// does not have to keep its own copy in step with ours.
		"available_triggers": automation.TriggerEvents,
	})
}

func (s *Server) handleCreateAutomation(w http.ResponseWriter, r *http.Request) {
	if s.automations == nil {
		s.fail(w, r, domain.Invalid("automations are not enabled on this server"))
		return
	}
	var req automationRequest
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	a, err := s.automations.Create(r.Context(), ActorFrom(r.Context()), req.input())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"automation": viewAutomation(a)})
}

func (s *Server) handleGetAutomation(w http.ResponseWriter, r *http.Request) {
	id, err := s.automationID(w, r)
	if err != nil {
		return
	}
	a, err := s.automations.Get(r.Context(), ActorFrom(r.Context()), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"automation": viewAutomation(a)})
}

func (s *Server) handleUpdateAutomation(w http.ResponseWriter, r *http.Request) {
	id, err := s.automationID(w, r)
	if err != nil {
		return
	}
	var req automationRequest
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	in := req.input()
	if req.Model == nil {
		if current, err := s.automations.Get(r.Context(), ActorFrom(r.Context()), id); err == nil {
			in.Model = current.Model
		}
	}
	a, err := s.automations.Update(r.Context(), ActorFrom(r.Context()), id, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"automation": viewAutomation(a)})
}

func (s *Server) handleDeleteAutomation(w http.ResponseWriter, r *http.Request) {
	id, err := s.automationID(w, r)
	if err != nil {
		return
	}
	if err := s.automations.Delete(r.Context(), ActorFrom(r.Context()), id); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleSetAutomationEnabled(w http.ResponseWriter, r *http.Request) {
	id, err := s.automationID(w, r)
	if err != nil {
		return
	}
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	a, err := s.automations.SetEnabled(r.Context(), ActorFrom(r.Context()), id, req.Enabled)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"automation": viewAutomation(a)})
}

// handleAutomationRuns is how a user finds out their script has been failing.
func (s *Server) handleAutomationRuns(w http.ResponseWriter, r *http.Request) {
	id, err := s.automationID(w, r)
	if err != nil {
		return
	}
	runs, err := s.automations.Runs(r.Context(), ActorFrom(r.Context()), id, intParam(r, "limit", 20))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": viewRuns(runs)})
}

// handleRunAutomation runs an automation by hand: on one document, on
// everything already in its scope, or as a tick -- and as a dry run, which
// applies and records nothing.
func (s *Server) handleRunAutomation(w http.ResponseWriter, r *http.Request) {
	id, err := s.automationID(w, r)
	if err != nil {
		return
	}
	if s.runner == nil {
		s.fail(w, r, domain.Invalid("running automations by hand is not enabled on this server"))
		return
	}
	var req struct {
		Document   string   `json:"document"`
		Documents  []string `json:"documents"`
		AllInScope bool     `json:"all_in_scope"`
		DryRun     bool     `json:"dry_run"`
		// Preview reads and asks for real, and writes nothing (adr/0026).
		Preview bool   `json:"preview"`
		Event   string `json:"event"`
		// At runs a scheduled automation's tick as of a time that has passed.
		At string `json:"at"`
		// Request runs an incoming automation on this body (adr/0027).
		Request json.RawMessage `json:"request"`
		// Answer runs it as a call's next step, handed Then (adr/0030).
		Answer json.RawMessage `json:"answer"`
		Then   json.RawMessage `json:"then"`
		// Later runs it as a later step come due now (adr/0031).
		Later bool `json:"later"`
		// Question runs it on that question, by id (adr/0045).
		Question string `json:"question"`
		Limit    int    `json:"limit"`
		Offset   int    `json:"offset"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	var at time.Time
	if req.At != "" {
		if at, err = time.Parse(time.RFC3339, req.At); err != nil {
			s.fail(w, r, domain.Invalid("at is a time such as 2026-10-26T09:00:00+04:00"))
			return
		}
	}
	a, err := s.automations.Get(r.Context(), ActorFrom(r.Context()), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	result, err := s.runner.RunNow(r.Context(), a, automation.ManualRun{
		At:       at,
		Document: req.Document, Documents: req.Documents, AllInScope: req.AllInScope, DryRun: req.DryRun,
		Preview: req.Preview, Event: req.Event, Limit: req.Limit, Offset: req.Offset, Request: req.Request,
		Answer: req.Answer, Then: req.Then, Later: req.Later, Question: req.Question,
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	type outcome struct {
		Document string                     `json:"document,omitempty"`
		Title    string                     `json:"title,omitempty"`
		Status   string                     `json:"status"`
		Actions  []automation.AppliedAction `json:"actions"`
		Logs     string                     `json:"logs,omitempty"`
		Error    string                     `json:"error,omitempty"`
		// Reads is what its inputs read, or in a dry run would read.
		Reads json.RawMessage `json:"reads,omitempty"`
	}
	runs := make([]outcome, 0, len(result.Outcomes))
	for _, o := range result.Outcomes {
		v := outcome{Status: string(o.Status), Actions: o.Actions, Logs: o.Logs, Error: o.Error, Reads: o.Reads}
		if v.Actions == nil {
			v.Actions = []automation.AppliedAction{}
		}
		if o.Document != nil {
			v.Document, v.Title = o.Document.Address.String(), o.Document.Title
		}
		runs = append(runs, v)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"dry_run": req.DryRun, "preview": req.Preview, "event": result.Event, "runs": runs,
		"more": result.More, "next_offset": result.NextOffset,
	})
}

func (s *Server) automationID(w http.ResponseWriter, r *http.Request) (uuid.UUID, error) {
	if s.automations == nil {
		err := domain.Invalid("automations are not enabled on this server")
		s.fail(w, r, err)
		return uuid.Nil, err
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		// Reported as not-found rather than a parse error, for the same reason
		// a real id belonging to someone else is: whether an automation exists
		// is not the caller's business.
		err = domain.DeniedRead("automation")
		s.fail(w, r, err)
		return uuid.Nil, err
	}
	return id, nil
}

// handleClearAutomationState forgets what an automation keeps: one key, given
// as ?key=, or all of it (adr/0029).
func (s *Server) handleClearAutomationState(w http.ResponseWriter, r *http.Request) {
	id, err := s.automationID(w, r)
	if err != nil {
		return
	}
	a, err := s.automations.ClearState(r.Context(), ActorFrom(r.Context()), id, r.URL.Query().Get("key"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"automation": viewAutomation(a)})
}

// handleAutomationLaters answers what waits to run later, and what ran or was
// dropped lately (adr/0031).
func (s *Server) handleAutomationLaters(w http.ResponseWriter, r *http.Request) {
	id, err := s.automationID(w, r)
	if err != nil {
		return
	}
	list, err := s.automations.Laters(r.Context(), ActorFrom(r.Context()), id, int(intParam(r, "limit", 100)))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"later": list})
}

// handleCancelLaters cancels one waiting step, given as ?id=, or all.
func (s *Server) handleCancelLaters(w http.ResponseWriter, r *http.Request) {
	id, err := s.automationID(w, r)
	if err != nil {
		return
	}
	var one *uuid.UUID
	if raw := r.URL.Query().Get("id"); raw != "" {
		parsed, err := uuid.Parse(raw)
		if err != nil {
			s.fail(w, r, domain.Invalid("id is a waiting step's id"))
			return
		}
		one = &parsed
	}
	n, err := s.automations.CancelLaters(r.Context(), ActorFrom(r.Context()), id, one)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"cancelled": n})
}
