// Package model is the one place CoDNA calls a model, on a key of the
// instance's own, within a monthly budget, and every call is recorded with
// what it cost at list price. It is called in two ways:
//
//   - when a person's script asks (docs/adr/0026), on an instance that
//     switched the model on, with the model its automation names. An ask is
//     an action a run proposes; after the run commits, the outbox carries it
//     out here, and the answer becomes a page in output that never acts.
//   - when a person writes in their chat (docs/adr/0050): Converse makes one
//     call of a conversation, with the tools the chat may call, and streams
//     the answer back. The chat (internal/chat) runs the loop.
//
// CoDNA never calls a model by itself (docs/adr/0010).
package model

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Co-DNA/codna/internal/audit"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/secrets"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// The providers an instance may hold a key for.
const (
	Anthropic = "anthropic"
	Gemini    = "gemini"
	OpenAI    = "openai"
)

// DefaultModel is an instance's model until management chooses another:
// cheap, and the better of them at Georgian (Tornike, 2026-10-28).
const DefaultModel = Gemini + "/gemini-3.8-flash"

// Limits on one ask.
const (
	// MaxAsksPerRun bounds what one run may ask.
	MaxAsksPerRun = 3
	// MaxDocuments is how many pages an ask may give the model.
	MaxDocuments = 20
	// MaxAskBytes bounds the prompt and its pages together.
	MaxAskBytes = 512 << 10
	// MaxOutputTokens bounds an answer.
	MaxOutputTokens = 16000
	// AskTimeout is how long a model has to answer.
	AskTimeout = 3 * time.Minute
)

// Price is a model's list price, in dollars per million tokens.
type Price struct {
	In  float64 `json:"in"`
	Out float64 `json:"out"`
	// Cached is what a token read from the provider's cache costs, where
	// CoDNA knows it (CachedRate says what counts without it).
	Cached float64 `json:"cached,omitempty"`
}

// CachedRate is what a token read from a provider's cache counts at, in
// dollars per million: the price's own figure where it has one. Anthropic
// charges a tenth of the input price on every model. OpenAI's and Gemini's
// discounts differ by model, so without a figure such a token counts at the
// full input price: the budget may run out before the provider's bill says
// it should, never after.
func (p Price) CachedRate(provider string) float64 {
	switch {
	case p.Cached > 0:
		return p.Cached
	case provider == Anthropic:
		return p.In / 10
	}
	return p.In
}

// listPrices are the prices CoDNA knows. Management corrects or adds to them
// (model.prices); a model with no price cannot be asked, since its cost could
// not be counted against the budget. Gemini 3.8 Flash's are the introductory
// rates Google lists for it until the end of 2026.
var listPrices = map[string]Price{
	Anthropic + "/claude-fable-5-1":  {In: 10, Out: 50},
	Anthropic + "/claude-opus-5-5":   {In: 4, Out: 20},
	Anthropic + "/claude-sonnet-5-5": {In: 2, Out: 10},
	Anthropic + "/claude-haiku-5-5":  {In: 0.10, Out: 0.50},
	Gemini + "/gemini-3.8-flash":     {In: 0.75, Out: 3.75, Cached: 0.075},
}

// laterPrice is a list price a provider has announced, from when it holds.
type laterPrice struct {
	From time.Time
	Price
}

// laterPrices are the list prices announced for later, by model, in order.
// Google lists Gemini 3.8 Flash at twice its introductory rates "starting
// January 1, 2027" and names no time zone: it is counted from midnight UTC,
// which is a few hours early for Google's Pacific time, never late.
var laterPrices = map[string][]laterPrice{
	Gemini + "/gemini-3.8-flash": {
		{From: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), Price: Price{In: 1.50, Out: 7.50, Cached: 0.15}},
	},
}

// listPrice is a model's list price at a moment: the last one announced for
// it that has begun.
func listPrice(m string, at time.Time) (Price, bool) {
	p, ok := listPrices[m]
	for _, later := range laterPrices[m] {
		if !at.Before(later.From) {
			p, ok = later.Price, true
		}
	}
	return p, ok
}

// The settings management keeps, as model.* in settings.
const (
	settingAllowed = "model.allowed"
	settingDefault = "model.default"
	settingBudget  = "model.budget_cents"
	settingPrices  = "model.prices"
	// settingSwitch is the capability connection.CapModel switches.
	settingSwitch = "automations.model"
)

// Settings is how an instance asks models.
type Settings struct {
	// On is the model capability, switched by management.
	On bool `json:"on"`
	// Keys are the providers with a key, and when it was set. Never a key.
	Keys map[string]time.Time `json:"keys"`
	// Allowed are the models automations may name; the default is always
	// among them.
	Allowed []string `json:"allowed"`
	Default string   `json:"default"`
	// BudgetCents is the month's budget, in cents; 0 is none, and refuses
	// every ask.
	BudgetCents int64 `json:"budget_cents"`
	// Prices are what each allowed model costs, known or set.
	Prices map[string]Price `json:"prices"`
	// SpentMicros is what this month's asks cost so far, in millionths of a
	// dollar, and Month the month it is.
	SpentMicros int64     `json:"spent_micros"`
	Month       time.Time `json:"month"`
	// OwnKeys lets people bring keys of their own (docs/adr/0072).
	OwnKeys bool `json:"own_keys"`
}

// Service keeps the keys and settings, and asks.
type Service struct {
	store *store.Store
	box   *secrets.Box
	http  *http.Client
	// bases are the providers' API addresses, overridden in tests.
	bases map[string]string
	now   func() time.Time
}

// Option configures a Service.
type Option func(*Service)

// WithBaseURLs points providers elsewhere: tests, and CODNA_MODEL_URLS in
// development.
func WithBaseURLs(bases map[string]string) Option {
	return func(s *Service) {
		for k, v := range bases {
			s.bases[k] = v
		}
	}
}

// WithClock replaces the clock: tests only.
func WithClock(now func() time.Time) Option { return func(s *Service) { s.now = now } }

// New takes the box keys are sealed with; nil is an instance without
// CODNA_SECRETS_KEY, which cannot hold one.
func New(st *store.Store, box *secrets.Box, opts ...Option) *Service {
	s := &Service{
		store: st, box: box, http: &http.Client{Timeout: AskTimeout},
		bases: map[string]string{
			Anthropic: "https://api.anthropic.com",
			Gemini:    "https://generativelanguage.googleapis.com",
			OpenAI:    "https://api.openai.com",
		},
		now: func() time.Time { return time.Now().UTC() },
	}
	for _, o := range opts {
		o(s)
	}
	return s
}

var modelRe = regexp.MustCompile(`^(anthropic|gemini|openai)/[a-z0-9][a-z0-9._-]{0,80}$`)

// Valid says whether ref names a model, as provider/model.
func Valid(ref string) bool { return modelRe.MatchString(ref) }

func provider(ref string) string { p, _, _ := strings.Cut(ref, "/"); return p }

// Settings answers how the instance asks models. Anyone may ask: a person's
// AI choosing an automation's model needs to know which it may.
func (s *Service) Settings(ctx context.Context) (Settings, error) {
	rows, err := s.store.SettingsWithPrefix(ctx, "model.")
	if err != nil {
		return Settings{}, fmt.Errorf("read model settings: %w", err)
	}
	out := Settings{Default: DefaultModel, Keys: map[string]time.Time{}, Prices: map[string]Price{}}
	corrected := map[string]Price{}
	for _, r := range rows {
		switch r.Key {
		case settingAllowed:
			for _, m := range strings.Split(r.Value, ",") {
				if m = strings.TrimSpace(m); m != "" {
					out.Allowed = append(out.Allowed, m)
				}
			}
		case settingDefault:
			if v := strings.TrimSpace(r.Value); v != "" {
				out.Default = v
			}
		case settingBudget:
			out.BudgetCents, _ = strconv.ParseInt(r.Value, 10, 64)
		case settingPrices:
			_ = json.Unmarshal([]byte(r.Value), &corrected)
		}
	}
	if !slices.Contains(out.Allowed, out.Default) {
		out.Allowed = append([]string{out.Default}, out.Allowed...)
	}
	for _, m := range out.Allowed {
		if p, ok := corrected[m]; ok {
			out.Prices[m] = p
		} else if p, ok := listPrice(m, s.now()); ok {
			out.Prices[m] = p
		}
	}
	switches, err := s.store.SettingsWithPrefix(ctx, settingSwitch)
	if err != nil {
		return Settings{}, fmt.Errorf("read model settings: %w", err)
	}
	for _, r := range switches {
		out.On = r.Key == settingSwitch && r.Value == "on"
	}
	keys, err := s.store.ModelKeyProviders(ctx)
	if err != nil {
		return Settings{}, fmt.Errorf("read model keys: %w", err)
	}
	for _, k := range keys {
		out.Keys[k.Provider] = k.UpdatedAt
	}
	if out.OwnKeys, err = s.ownKeysOn(ctx); err != nil {
		return Settings{}, err
	}
	out.Month = monthStart(s.now())
	if out.SpentMicros, err = s.store.ModelSpentSince(ctx, out.Month); err != nil {
		return Settings{}, fmt.Errorf("read what the month's asks cost: %w", err)
	}
	return out, nil
}

// Ready says whether the model can be switched on: at least one key.
func (s *Service) Ready(ctx context.Context) bool {
	keys, err := s.store.ModelKeyProviders(ctx)
	return err == nil && len(keys) > 0
}

// Change is what management changes; nil leaves it.
type Change struct {
	Allowed     *[]string
	Default     *string
	BudgetCents *int64
	// Prices corrects or adds list prices, by model; a zero price removes a
	// correction.
	Prices map[string]Price
	// OwnKeys lets people bring keys of their own, or stops them.
	OwnKeys *bool
}

// Set changes the settings. Management only, and audited.
func (s *Service) Set(ctx context.Context, actor domain.Actor, ch Change) (Settings, error) {
	if !actor.IsManagement() {
		return Settings{}, domain.Denied("set how models are asked", domain.Decision{Reason: domain.ReasonManagementOnly})
	}
	writes := map[string]string{}
	details := map[string]any{}
	if ch.Allowed != nil {
		var list []string
		for _, m := range *ch.Allowed {
			m = strings.ToLower(strings.TrimSpace(m))
			if m == "" {
				continue
			}
			if !Valid(m) {
				return Settings{}, domain.Invalid("%q is not a model: write it provider/model, such as %s", m, DefaultModel)
			}
			if !slices.Contains(list, m) {
				list = append(list, m)
			}
		}
		writes[settingAllowed] = strings.Join(list, ",")
		details["allowed"] = list
	}
	if ch.Default != nil {
		d := strings.ToLower(strings.TrimSpace(*ch.Default))
		if !Valid(d) {
			return Settings{}, domain.Invalid("%q is not a model: write it provider/model, such as %s", d, DefaultModel)
		}
		writes[settingDefault] = d
		details["default"] = d
	}
	if ch.BudgetCents != nil {
		if *ch.BudgetCents < 0 {
			return Settings{}, domain.Invalid("a budget is a sum of money, not less than nothing")
		}
		writes[settingBudget] = strconv.FormatInt(*ch.BudgetCents, 10)
		details["budget_cents"] = *ch.BudgetCents
	}
	if ch.Prices != nil {
		corrected := map[string]Price{}
		rows, _ := s.store.SettingsWithPrefix(ctx, settingPrices)
		for _, r := range rows {
			_ = json.Unmarshal([]byte(r.Value), &corrected)
		}
		for m, p := range ch.Prices {
			m = strings.ToLower(strings.TrimSpace(m))
			if !Valid(m) {
				return Settings{}, domain.Invalid("%q is not a model: write it provider/model", m)
			}
			if p.In < 0 || p.Out < 0 || p.Cached < 0 {
				return Settings{}, domain.Invalid("a price is dollars per million tokens, not less than nothing")
			}
			if p.In == 0 && p.Out == 0 {
				delete(corrected, m)
				continue
			}
			corrected[m] = p
		}
		raw, _ := json.Marshal(corrected)
		writes[settingPrices] = string(raw)
		details["prices"] = corrected
	}
	if ch.OwnKeys != nil {
		v := "off"
		if *ch.OwnKeys {
			v = "on"
		}
		writes[settingOwnKeys] = v
		details["own_keys"] = *ch.OwnKeys
	}
	if len(writes) == 0 {
		return Settings{}, domain.Invalid("nothing to change: the allowed models, the default, the budget, a price or own keys")
	}
	err := s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		for k, v := range writes {
			if err := q.SetSetting(ctx, sqlcgen.SetSettingParams{Key: k, Value: v}); err != nil {
				return err
			}
		}
		return audit.Record(ctx, q, actor, audit.Entry{Action: "model.settings", Details: details})
	})
	if err != nil {
		return Settings{}, fmt.Errorf("set model settings: %w", err)
	}
	return s.Settings(ctx)
}

// SetKey keeps a provider's key, sealed; nobody reads it back. Management
// only, and audited without the key.
func (s *Service) SetKey(ctx context.Context, actor domain.Actor, prov, key string) error {
	if !actor.IsManagement() {
		return domain.Denied("set a model provider's key", domain.Decision{Reason: domain.ReasonManagementOnly})
	}
	prov = strings.ToLower(strings.TrimSpace(prov))
	if prov != Anthropic && prov != Gemini && prov != OpenAI {
		return domain.Invalid("%q is not a provider: anthropic, gemini or openai", prov)
	}
	key = strings.TrimSpace(key)
	if key == "" || strings.ContainsAny(key, " \t\r\n") || len(key) > 512 {
		return domain.Invalid("a key is the one line the provider gave, with no spaces")
	}
	sealed, err := s.box.Seal([]byte(key))
	if err != nil {
		return domain.Invalid("%s: set it to keep a provider's key", err.Error())
	}
	return s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		if err := q.SetModelKey(ctx, sqlcgen.SetModelKeyParams{Provider: prov, KeySealed: sealed}); err != nil {
			return err
		}
		return audit.Record(ctx, q, actor, audit.Entry{Action: "model.key", Details: map[string]any{"provider": prov, "set": true}})
	})
}

// RemoveKey forgets a provider's key: its models are refused from then on.
func (s *Service) RemoveKey(ctx context.Context, actor domain.Actor, prov string) error {
	if !actor.IsManagement() {
		return domain.Denied("remove a model provider's key", domain.Decision{Reason: domain.ReasonManagementOnly})
	}
	return s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		n, err := q.DeleteModelKey(ctx, strings.ToLower(strings.TrimSpace(prov)))
		if err != nil {
			return err
		}
		if n == 0 {
			return domain.Invalid("there is no key for %s", prov)
		}
		return audit.Record(ctx, q, actor, audit.Entry{Action: "model.key", Details: map[string]any{"provider": prov, "set": false}})
	})
}

// Check says whether an automation naming ref (empty for the default) may
// ask, and which model it would: the model switched on, allowed, its
// provider's key there, its price known, and the month's budget not spent.
// A non-empty reason is a refusal.
func (s *Service) Check(ctx context.Context, ref string) (string, Price, string) {
	st, err := s.Settings(ctx)
	if err != nil {
		return "", Price{}, "could not read how this instance asks models"
	}
	m := strings.TrimSpace(ref)
	if m == "" {
		m = st.Default
	}
	switch {
	case !st.On:
		return m, Price{}, "this instance has asking a model switched off"
	case !slices.Contains(st.Allowed, m):
		return m, Price{}, fmt.Sprintf("%s is not among the models this instance allows: %s", m, strings.Join(st.Allowed, ", "))
	}
	if _, ok := st.Keys[provider(m)]; !ok {
		return m, Price{}, fmt.Sprintf("this instance has no %s key, which %s needs", provider(m), m)
	}
	price, ok := st.Prices[m]
	if !ok {
		return m, Price{}, fmt.Sprintf("CoDNA knows no price for %s, so it cannot count it against the budget; management sets one", m)
	}
	if reason := budgetLeft(st); reason != "" {
		return m, price, reason
	}
	return m, price, ""
}

// AllowedModel says whether an automation may be set to name ref.
func (s *Service) AllowedModel(ctx context.Context, ref string) error {
	if !Valid(ref) {
		return domain.Invalid("%q is not a model: write it provider/model, such as %s", ref, DefaultModel)
	}
	st, err := s.Settings(ctx)
	if err != nil {
		return err
	}
	if !slices.Contains(st.Allowed, ref) {
		return domain.Invalid("%s is not among the models this instance allows: %s", ref, strings.Join(st.Allowed, ", "))
	}
	return nil
}

func budgetLeft(st Settings) string {
	month := st.Month.Format("January 2006")
	switch {
	case st.BudgetCents <= 0:
		return "this instance has no model budget set; management sets one"
	case st.SpentMicros >= st.BudgetCents*10000:
		return fmt.Sprintf("this instance's model budget for %s is spent", month)
	}
	return ""
}

// Cost is what tokens cost at a price, in millionths of a dollar, none of
// them read from or written to a provider's cache.
func Cost(p Price, in, out int64) int64 {
	return p.cost("", tokens{in: in, out: out})
}

// tokens are what one call read and wrote, as its provider counted them.
type tokens struct {
	// in is every token read, those from and into the provider's cache
	// among them.
	in int64
	// cached were read from the provider's cache.
	cached int64
	// written were written to it, which Anthropic, and OpenAI on its newer
	// models, charge a quarter more than the input price for.
	written int64
	out     int64
}

// cost is what a call's tokens cost at a price, in millionths of a dollar.
func (p Price) cost(provider string, t tokens) int64 {
	plain := max(t.in-t.cached-t.written, 0)
	c := micros(plain, p.In) + micros(t.cached, p.CachedRate(provider)) + micros(t.written, p.In*1.25) + micros(t.out, p.Out)
	return int64(math.Round(c))
}

func monthStart(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
}

// Use is one line of what models were asked: whose automation, which model,
// how often and what it cost.
type Use struct {
	OwnerID        string `json:"owner_id"`
	OwnerEmail     string `json:"owner_email"`
	OwnerName      string `json:"owner_name"`
	AutomationID   string `json:"automation_id,omitempty"`
	AutomationName string `json:"automation_name"`
	Model          string `json:"model"`
	Asks           int    `json:"asks"`
	Failed         int    `json:"failed"`
	TokensIn       int64  `json:"tokens_in"`
	TokensOut      int64  `json:"tokens_out"`
	CostMicros     int64  `json:"cost_micros"`
}

// Usage answers this month's use, by person, automation and model:
// management's view. Never what was asked or answered.
func (s *Service) Usage(ctx context.Context, actor domain.Actor) ([]Use, time.Time, error) {
	if !actor.IsManagement() {
		return nil, time.Time{}, domain.Denied("read how models were used", domain.Decision{Reason: domain.ReasonManagementOnly})
	}
	since := monthStart(s.now())
	rows, err := s.store.ModelUsageSince(ctx, since)
	if err != nil {
		return nil, since, fmt.Errorf("read model usage: %w", err)
	}
	out := make([]Use, 0, len(rows))
	for _, r := range rows {
		u := Use{
			OwnerID: r.OwnerID.String(), OwnerEmail: r.OwnerEmail, OwnerName: r.OwnerName,
			AutomationName: r.AutomationName, Model: r.Model, Asks: int(r.Asks), Failed: int(r.Failed),
			TokensIn: r.TokensIn, TokensOut: r.TokensOut, CostMicros: r.CostMicros,
		}
		if r.AutomationID != nil {
			u.AutomationID = r.AutomationID.String()
		}
		out = append(out, u)
	}
	return out, since, nil
}

// OwnUsage answers this month's use by the actor's own automations, by
// automation and model: what a person sees of their agents. Management, which
// owns no automation, has none.
func (s *Service) OwnUsage(ctx context.Context, actor domain.Actor) ([]Use, time.Time, error) {
	since := monthStart(s.now())
	if actor.IsManagement() {
		return []Use{}, since, nil
	}
	rows, err := s.store.ModelUsageForOwnerSince(ctx, sqlcgen.ModelUsageForOwnerSinceParams{OwnerID: actor.ID, Since: since})
	if err != nil {
		return nil, since, fmt.Errorf("read model usage: %w", err)
	}
	out := make([]Use, 0, len(rows))
	for _, r := range rows {
		u := Use{
			OwnerID: actor.ID.String(), AutomationName: r.AutomationName, Model: r.Model,
			Asks: int(r.Asks), Failed: int(r.Failed), TokensIn: r.TokensIn, TokensOut: r.TokensOut, CostMicros: r.CostMicros,
		}
		if r.AutomationID != nil {
			u.AutomationID = r.AutomationID.String()
		}
		out = append(out, u)
	}
	return out, since, nil
}
