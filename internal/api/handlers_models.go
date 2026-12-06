package api

import (
	"net/http"
	"sort"
	"time"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/model"
)

// The models automations ask (docs/adr/0026): which may be chosen and what
// is left of the month's budget, for anyone; the keys, the list and the
// budget, and everyone's use, for management.

func (s *Server) modelsOn(w http.ResponseWriter, r *http.Request) bool {
	if s.models == nil {
		s.fail(w, r, domain.Invalid("models are not enabled on this server"))
		return false
	}
	return true
}

// modelsView is what anyone may know of how the instance asks models: never
// a key, and the budget only as what is left of it.
type modelsView struct {
	On        bool                   `json:"on"`
	Allowed   []string               `json:"allowed"`
	Default   string                 `json:"default"`
	Prices    map[string]model.Price `json:"prices"`
	Month     string                 `json:"month"`
	LeftCents int64                  `json:"budget_left_cents"`
}

func viewModels(st model.Settings) modelsView {
	left := st.BudgetCents - (st.SpentMicros+9999)/10000
	return modelsView{
		On: st.On, Allowed: st.Allowed, Default: st.Default, Prices: st.Prices,
		Month: st.Month.Format("2006-01"), LeftCents: max(left, 0),
	}
}

// manageModelsView is management's: which providers have a key and since
// when, and the budget and what was spent of it.
type manageModelsView struct {
	modelsView
	Keys        []keyView `json:"keys"`
	BudgetCents int64     `json:"budget_cents"`
	SpentMicros int64     `json:"spent_micros"`
}

type keyView struct {
	Provider string    `json:"provider"`
	SetAt    time.Time `json:"set_at"`
}

func viewManageModels(st model.Settings) manageModelsView {
	v := manageModelsView{modelsView: viewModels(st), Keys: []keyView{}, BudgetCents: st.BudgetCents, SpentMicros: st.SpentMicros}
	for p, at := range st.Keys {
		v.Keys = append(v.Keys, keyView{Provider: p, SetAt: at})
	}
	sort.Slice(v.Keys, func(i, j int) bool { return v.Keys[i].Provider < v.Keys[j].Provider })
	return v
}

// handleModels answers which models an automation may name, and what is left
// of the month's budget.
func (s *Server) handleModels(w http.ResponseWriter, r *http.Request) {
	if !s.modelsOn(w, r) {
		return
	}
	st, err := s.models.Settings(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"models": viewModels(st)})
}

func (s *Server) handleManageModels(w http.ResponseWriter, r *http.Request) {
	if !s.modelsOn(w, r) {
		return
	}
	st, err := s.models.Settings(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"models": viewManageModels(st)})
}

// handleSetModels changes the allowed models, the default, the budget and the
// prices; what is absent stays.
func (s *Server) handleSetModels(w http.ResponseWriter, r *http.Request) {
	if !s.modelsOn(w, r) {
		return
	}
	var req struct {
		Allowed     *[]string              `json:"allowed"`
		Default     *string                `json:"default"`
		BudgetCents *int64                 `json:"budget_cents"`
		Prices      map[string]model.Price `json:"prices"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	st, err := s.models.Set(r.Context(), ActorFrom(r.Context()), model.Change{
		Allowed: req.Allowed, Default: req.Default, BudgetCents: req.BudgetCents, Prices: req.Prices,
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"models": viewManageModels(st)})
}

// handleSetModelKey keeps a provider's key, sealed; it is never shown again.
func (s *Server) handleSetModelKey(w http.ResponseWriter, r *http.Request) {
	if !s.modelsOn(w, r) {
		return
	}
	var req struct {
		Key string `json:"key"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.models.SetKey(r.Context(), ActorFrom(r.Context()), r.PathValue("provider"), req.Key); err != nil {
		s.fail(w, r, err)
		return
	}
	s.handleManageModels(w, r)
}

func (s *Server) handleRemoveModelKey(w http.ResponseWriter, r *http.Request) {
	if !s.modelsOn(w, r) {
		return
	}
	if err := s.models.RemoveKey(r.Context(), ActorFrom(r.Context()), r.PathValue("provider")); err != nil {
		s.fail(w, r, err)
		return
	}
	s.handleManageModels(w, r)
}

// handleModelUsage answers this month's asks, by person, automation and
// model: counts, tokens and cost, never what was asked.
func (s *Server) handleModelUsage(w http.ResponseWriter, r *http.Request) {
	if !s.modelsOn(w, r) {
		return
	}
	uses, since, err := s.models.Usage(r.Context(), ActorFrom(r.Context()))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"since": since, "uses": uses})
}

// handleOwnModelUsage answers this month's asks by the caller's own
// automations, by automation and model: what their agents cost.
func (s *Server) handleOwnModelUsage(w http.ResponseWriter, r *http.Request) {
	if !s.modelsOn(w, r) {
		return
	}
	uses, since, err := s.models.OwnUsage(r.Context(), ActorFrom(r.Context()))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"since": since, "uses": uses})
}
