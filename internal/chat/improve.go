package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/audit"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/markdown"
	"github.com/Co-DNA/codna/internal/model"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
	"github.com/Co-DNA/codna/internal/suggest"
)

// Improve (docs/adr/0053): someone who can edit an agent's instructions, or
// a page an automation's asks are given, has CoDNA try a change on past work
// before anyone else sees it. One round: run the examples with the page as
// it is; a reviewing model proposes at most two changes; run the examples
// with each; compare and choose one, or none. The result is a review page in
// the starter's output and a suggested edit on the page, which the page
// changes by only when someone accepts it. The starter's chat budget pays.

const (
	// ImproveQuestions is how many questions an agent is tried on, and
	// ImproveAsks how many of an automation's past asks.
	ImproveQuestions = 5
	ImproveAsks      = 3
	// ImproveTime is the longest one improvement may take.
	ImproveTime = 30 * time.Minute
	// NotifyImproved is the inbox notice that an improvement finished.
	NotifyImproved = "improvement.done"

	settingReviewModel = "chat.review_model"
	maxImproveNote     = 1000
	maxGood            = 1000
	reviewTokens       = 8000
	// shownAnswer is the most of one answer the reviewing model is given,
	// and the review page shows.
	shownAnswer = 6000
	// shownPrompt is the most of an automation ask's prompt the reviewing
	// model is given, so it knows what was asked.
	shownPrompt = 3000
)

// improveParallel is how many examples run at once.
var improveParallel = 3

// WithSuggestions is how Improve suggests the change it found (docs/adr/0024).
func WithSuggestions(s *suggest.Service) Option { return func(c *Service) { c.suggest = s } }

/* ------------------------------------------------ the reviewing model -- */

// ReviewSettings is management's choice of the model that proposes and
// compares changes (docs/adr/0053): Model as set, "" for the default, and
// Using the one it is, the most capable of the chat's models by default.
type ReviewSettings struct {
	Model string `json:"model"`
	Using string `json:"using"`
}

func (s *Service) reviewSettings(ctx context.Context, st model.Settings) (ReviewSettings, error) {
	out := ReviewSettings{}
	rows, err := s.store.SettingsWithPrefix(ctx, settingReviewModel)
	if err != nil {
		return out, fmt.Errorf("read the reviewing model: %w", err)
	}
	for _, r := range rows {
		if r.Key == settingReviewModel {
			out.Model = r.Value
		}
	}
	models := chatModels(st)
	if slices.Contains(models, out.Model) {
		out.Using = out.Model
	} else {
		out.Using = mostCapable(models, st.Prices)
	}
	return out, nil
}

// mostCapable is the dearest of models, by what its answers cost and then
// what it reads: the closest thing to "the most capable" a price says.
func mostCapable(models []string, prices map[string]model.Price) string {
	best := ""
	for _, m := range models {
		p, b := prices[m], prices[best]
		if best == "" || p.Out > b.Out || (p.Out == b.Out && p.In > b.In) {
			best = m
		}
	}
	return best
}

// SetReviewModel sets the model Improve proposes and compares with; ""
// goes back to the default. Management only, and audited.
func (s *Service) SetReviewModel(ctx context.Context, actor domain.Actor, ref string) (ReviewSettings, error) {
	if !actor.IsManagement() {
		return ReviewSettings{}, domain.Denied("set the reviewing model", domain.Decision{Reason: domain.ReasonManagementOnly})
	}
	ref = strings.TrimSpace(ref)
	st, err := s.models.Settings(ctx)
	if err != nil {
		return ReviewSettings{}, err
	}
	if ref != "" {
		if models := chatModels(st); !slices.Contains(models, ref) {
			return ReviewSettings{}, domain.Invalid("%s is not among the chat's models: %s", ref, strings.Join(models, ", "))
		}
	}
	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		if err := q.SetSetting(ctx, sqlcgen.SetSettingParams{Key: settingReviewModel, Value: ref}); err != nil {
			return err
		}
		return audit.Record(ctx, q, actor, audit.Entry{Action: "chat.review", Details: map[string]any{"model": ref}})
	})
	if err != nil {
		return ReviewSettings{}, fmt.Errorf("set the reviewing model: %w", err)
	}
	return s.reviewSettings(ctx, st)
}

/* ------------------------------------------------------------- views -- */

// ImproveExample is one piece of past work a change is tried on: a question
// an agent was asked, with what a good answer says when someone wrote it, or
// an ask an automation made, by its id.
type ImproveExample struct {
	Question string     `json:"question,omitempty"`
	Good     string     `json:"good,omitempty"`
	Ask      string     `json:"ask,omitempty"`
	Title    string     `json:"title,omitempty"`
	At       *time.Time `json:"at,omitempty"`
	// Kept says it is on the examples page.
	Kept bool `json:"kept,omitempty"`
}

// ImproveSetup is what Improve would do, before it starts: the page it
// would change, the examples it offers, and what it would cost.
type ImproveSetup struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
	// Page is the page a change would be suggested to; Pages, for an
	// automation, are those its asks were given that the person can edit.
	Page  *PageRef  `json:"page"`
	Pages []PageRef `json:"pages"`
	// Examples are what it offers to try the change on, and Max how many it
	// tries at most. Kept is the agent's examples page, when there is one,
	// and KeptAt where one would be kept.
	Examples []ImproveExample `json:"examples"`
	Max      int              `json:"max"`
	Kept     *PageRef         `json:"kept"`
	KeptAt   string           `json:"kept_at,omitempty"`
	// Model is the model the runs use; ReviewModel the one that proposes
	// and compares.
	Model       string `json:"model"`
	ReviewModel string `json:"review_model"`
	// EachMicros is about what each example adds, and ReviewMicros about
	// what the reviewing model costs besides; LeftMicros is what the
	// person's chat budget has left this month.
	EachMicros   int64 `json:"each_micros"`
	ReviewMicros int64 `json:"review_micros"`
	LeftMicros   int64 `json:"left_micros"`
	// Refusal says why it cannot start now.
	Refusal string        `json:"refusal,omitempty"`
	Running *Improvement  `json:"running,omitempty"`
	Recent  []Improvement `json:"recent"`
}

// ImproveInput is what to start an improvement with.
type ImproveInput struct {
	Note     string           `json:"note"`
	Examples []ImproveExample `json:"examples"`
	// Keep keeps an agent's questions on its examples page.
	Keep bool `json:"keep"`
	// Page is, for an automation, the page to change.
	Page string `json:"page"`
}

// Improvement is one improvement, for the person who started it.
type Improvement struct {
	ID         uuid.UUID      `json:"id"`
	Kind       string         `json:"kind"`
	Status     string         `json:"status"`
	Note       string         `json:"note,omitempty"`
	Page       *PageRef       `json:"page"`
	Review     *PageRef       `json:"review"`
	Suggestion *uuid.UUID     `json:"suggestion"`
	Error      string         `json:"error,omitempty"`
	CostMicros int64          `json:"cost_micros"`
	CreatedAt  time.Time      `json:"created_at"`
	FinishedAt *time.Time     `json:"finished_at,omitempty"`
	Result     *ImproveResult `json:"result,omitempty"`
}

// ImproveResult is what an improvement found.
type ImproveResult struct {
	Examples int           `json:"examples"`
	Changes  []TriedChange `json:"changes"`
	// Choice is what it suggested: "none", "1", "2" or "both".
	Choice  string `json:"choice"`
	Summary string `json:"summary"`
	// Kept is the examples page it kept the questions on; KeptError why it
	// could not.
	Kept      string `json:"kept,omitempty"`
	KeptError string `json:"kept_error,omitempty"`
	// SuggestError says why the change could not be suggested.
	SuggestError string `json:"suggest_error,omitempty"`
}

// TriedChange is one change it tried, and how the comparisons went.
type TriedChange struct {
	Kind   string          `json:"kind"`
	Why    string          `json:"why"`
	Edits  []markdown.Edit `json:"edits"`
	Better int             `json:"better"`
	Same   int             `json:"same"`
	Worse  int             `json:"worse"`
}

/* ------------------------------------------------------------ agents -- */

// ImproveAgentSetup answers what Improve would do for an agent's
// instructions, for its responsible people.
func (s *Service) ImproveAgentSetup(ctx context.Context, actor domain.Actor, ref string) (ImproveSetup, error) {
	t, err := s.agentTarget(ctx, actor, ref)
	if err != nil {
		return ImproveSetup{}, err
	}
	out := ImproveSetup{Kind: "agent", Name: t.row.Name, Max: ImproveQuestions, Pages: []PageRef{}, Examples: []ImproveExample{},
		Page: pageRef(t.page), Model: t.model, KeptAt: examplesAddress(t.page.Address).String()}
	if kept, err := s.docs.GetAt(ctx, actor, examplesAddress(t.page.Address)); err == nil {
		out.Kept = pageRef(kept)
		for _, ex := range parseExamples(kept.Content) {
			ex.Kept = true
			out.Examples = append(out.Examples, ex)
		}
	}
	asked, err := s.store.AgentQuestions(ctx, sqlcgen.AgentQuestionsParams{AgentID: t.row.UserID, Since: s.now().Add(-QuestionsKept)})
	if err != nil {
		return out, fmt.Errorf("read the agent's questions: %w", err)
	}
	for _, q := range asked {
		if len(out.Examples) >= 25 {
			break
		}
		if slices.ContainsFunc(out.Examples, func(e ImproveExample) bool { return e.Question == q.Question }) {
			continue
		}
		at := q.CreatedAt
		out.Examples = append(out.Examples, ImproveExample{Question: q.Question, At: &at})
	}
	st, err := s.models.Settings(ctx)
	if err != nil {
		return out, err
	}
	avg, err := s.store.AgentAskAverage(ctx, sqlcgen.AgentAskAverageParams{AgentID: &t.row.UserID, Since: s.now().AddDate(0, -1, 0)})
	if err != nil {
		return out, err
	}
	each := avg.CostMicros
	if avg.Asks == 0 || each <= 0 {
		each = model.Cost(st.Prices[t.model], 12000, 800)
	}
	return s.finishSetup(ctx, actor, out, st, 3*each, t.row.UserID, uuid.Nil)
}

// ImproveAgent starts an improvement of an agent's instructions. It runs on
// after the call returns; the Improvement says how to follow it.
func (s *Service) ImproveAgent(ctx context.Context, actor domain.Actor, ref string, in ImproveInput) (Improvement, error) {
	t, err := s.agentTarget(ctx, actor, ref)
	if err != nil {
		return Improvement{}, err
	}
	var examples []ImproveExample
	for _, ex := range in.Examples {
		q := strings.TrimSpace(ex.Question)
		if q == "" || slices.ContainsFunc(examples, func(e ImproveExample) bool { return e.Question == q }) {
			continue
		}
		if len([]rune(q)) > maxQuestion {
			return Improvement{}, domain.Invalid("a question is at most %d characters", maxQuestion)
		}
		good := strings.TrimSpace(ex.Good)
		if len([]rune(good)) > maxGood {
			return Improvement{}, domain.Invalid("what a good answer says is at most %d characters", maxGood)
		}
		examples = append(examples, ImproveExample{Question: q, Good: good})
	}
	if len(examples) == 0 {
		return Improvement{}, domain.Invalid("give at least one question to try the instructions on")
	}
	if len(examples) > ImproveQuestions {
		return Improvement{}, domain.Invalid("at most %d questions", ImproveQuestions)
	}
	st, err := s.models.Settings(ctx)
	if err != nil {
		return Improvement{}, err
	}
	price := st.Prices[t.model]
	j := &improveJob{kind: "agent", name: t.row.Name, slug: t.row.Slug, starter: actor, page: t.page, examples: examples, model: t.model,
		noun: "question", nouns: "questions"}
	j.run = func(ctx context.Context, useID uuid.UUID, content string, ex ImproveExample) (string, error) {
		frame := s.askFrame(t.row, t.page.Title, content)
		msgs := []model.Message{{Role: "user", Blocks: []model.Block{{Type: model.BlockText, Text: ex.Question}}}}
		run, err := s.runAgent(ctx, actor, t.row, t.model, price, frame, msgs, useID, func() string { return s.improveRefusal(ctx, actor) })
		if err != nil {
			s.finish(ctx, useID, "failed", err.Error())
			return "", err
		}
		s.finish(ctx, useID, run.status, run.reason)
		var read []uuid.UUID
		for _, p := range run.pages {
			if id, err := uuid.Parse(p.DocumentID); err == nil {
				read = append(read, id)
			}
		}
		j.hold(nil, read)
		if run.text == "" {
			if run.reason == "" {
				run.reason = "it wrote nothing"
			}
			return "", errors.New(run.reason)
		}
		return run.text, nil
	}
	if in.Keep {
		j.keep = func(ctx context.Context) (string, error) {
			return s.keepExamples(ctx, actor, t.row.Name, t.page, examples)
		}
	}
	return s.startImprovement(ctx, actor, j, in.Note, &t.row.UserID, nil)
}

type agentTarget struct {
	row   sqlcgen.GetAgentRow
	page  document.Document
	model string
}

// agentTarget is an agent its responsible person may improve: set up with
// instructions they can edit and a model the chat may use.
func (s *Service) agentTarget(ctx context.Context, actor domain.Actor, ref string) (agentTarget, error) {
	if err := person(actor); err != nil {
		return agentTarget{}, err
	}
	if s.docs == nil {
		return agentTarget{}, domain.Invalid("this server reads no pages")
	}
	row, err := s.agentFor(ctx, actor, ref, false)
	if err != nil {
		return agentTarget{}, err
	}
	set, err := s.store.GetAgentAsking(ctx, row.UserID)
	if err != nil && !store.IsNotFound(err) {
		return agentTarget{}, err
	}
	if set.InstructionsID == nil || set.Model == nil {
		return agentTarget{}, domain.Invalid("%s has no instructions and model yet: give it both, then improve them", row.Name)
	}
	page, err := s.docs.Get(ctx, actor, set.InstructionsID.String())
	if err != nil {
		return agentTarget{}, domain.Invalid("%s's instructions are a page you cannot read", row.Name)
	}
	if !page.Access.CanWrite {
		return agentTarget{}, domain.Invalid("only someone who can edit %s can improve it", page.Address)
	}
	st, err := s.models.Settings(ctx)
	if err != nil {
		return agentTarget{}, err
	}
	if !slices.Contains(chatModels(st), *set.Model) {
		return agentTarget{}, domain.Invalid("%s's model is no longer one the chat may use", row.Name)
	}
	return agentTarget{row: row, page: page, model: *set.Model}, nil
}

/* ------------------------------------------------------- automations -- */

// ImproveAutomationSetup answers what Improve would do for a page an
// automation's asks are given, for its owner: page picks one of them, by id
// or address, else the first.
func (s *Service) ImproveAutomationSetup(ctx context.Context, actor domain.Actor, id, page string) (ImproveSetup, error) {
	t, err := s.automationTarget(ctx, actor, id, page)
	if err != nil {
		return ImproveSetup{}, err
	}
	out := ImproveSetup{Kind: "automation", Name: t.auto.Name, Max: ImproveAsks, Pages: t.pages, Examples: []ImproveExample{}}
	st, err := s.models.Settings(ctx)
	if err != nil {
		return out, err
	}
	if t.page == nil {
		out.Refusal = "Its asks were given no page you can edit in the last 30 days. Put the template in a page, list it in actions.ask's documents, and let it run once."
		return s.finishSetup(ctx, actor, out, st, 0, uuid.Nil, t.auto.ID)
	}
	if !st.On {
		out.Refusal = "This instance has asking a model switched off for automations. Management switches it on."
	}
	out.Page = pageRef(*t.page)
	var total int64
	for _, a := range t.asks {
		at := a.CreatedAt
		out.Examples = append(out.Examples, ImproveExample{Ask: a.ID.String(), Title: askTitle(a), At: &at})
		total += a.CostMicros
		out.Model = a.Model
	}
	each := int64(0)
	if len(t.asks) > 0 {
		each = 3 * total / int64(len(t.asks))
	}
	return s.finishSetup(ctx, actor, out, st, each, uuid.Nil, t.auto.ID)
}

// ImproveAutomation starts an improvement of a page an automation's asks
// are given, tried on asks it made before, with the data they were sent.
func (s *Service) ImproveAutomation(ctx context.Context, actor domain.Actor, id string, in ImproveInput) (Improvement, error) {
	t, err := s.automationTarget(ctx, actor, id, in.Page)
	if err != nil {
		return Improvement{}, err
	}
	if t.page == nil {
		return Improvement{}, domain.Invalid("its asks were given no page you can edit in the last 30 days")
	}
	byID := map[string]sqlcgen.AutomationAsksToTryRow{}
	for _, a := range t.asks {
		byID[a.ID.String()] = a
	}
	var examples []ImproveExample
	asks := map[string]sqlcgen.AutomationAsksToTryRow{}
	for _, ex := range in.Examples {
		a, ok := byID[strings.TrimSpace(ex.Ask)]
		if !ok {
			return Improvement{}, domain.Invalid("%s is not one of its asks that can be made again: one from the last 30 days, given %s", ex.Ask, t.page.Address)
		}
		if _, dup := asks[ex.Ask]; dup {
			continue
		}
		asks[ex.Ask] = a
		at := a.CreatedAt
		examples = append(examples, ImproveExample{Ask: ex.Ask, Title: askTitle(a), At: &at})
	}
	if len(examples) == 0 {
		return Improvement{}, domain.Invalid("give at least one of its asks to try the page on")
	}
	if len(examples) > ImproveAsks {
		return Improvement{}, domain.Invalid("at most %d asks", ImproveAsks)
	}
	if st, err := s.models.Settings(ctx); err != nil {
		return Improvement{}, err
	} else if !st.On {
		return Improvement{}, domain.Invalid("this instance has asking a model switched off for automations")
	}
	auto := t.auto
	j := &improveJob{kind: "automation", name: auto.Name, slug: domain.Slugify(auto.Name), starter: actor, page: *t.page, examples: examples,
		noun: "run", nouns: "runs"}
	j.prompts = map[string]string{}
	for k, a := range asks {
		j.prompts[k] = a.Prompt
		j.model = a.Model
		// Each ask is made again with what it was sent: the data its run had
		// and the pages it was given, as its answer page was marked.
		j.hold(a.Sources, append(slices.Clone(a.SourcePages), a.Documents...))
	}
	j.held.Automation = &auto.ID
	pageID := t.page.ID
	j.run = func(ctx context.Context, useID uuid.UUID, content string, ex ImproveExample) (string, error) {
		a := asks[ex.Ask]
		if r := s.improveRefusal(ctx, actor); r != "" {
			s.finish(ctx, useID, "stopped", r)
			return "", errors.New(r)
		}
		got := s.models.AskAgain(ctx, s.docs, actor, model.Ask{AutomationID: auto.ID, AutomationName: auto.Name, Owner: actor.ID,
			Model: a.Model, Prompt: a.Prompt, Documents: a.Documents, Into: a.IntoAddress, Title: a.Title}, map[uuid.UUID]string{pageID: content})
		s.spent(ctx, useID, got.TokensIn, got.TokensOut, got.CostMicros)
		if got.Error != "" {
			s.finish(ctx, useID, "failed", got.Error)
			return "", errors.New(got.Error)
		}
		s.finish(ctx, useID, "done", "")
		return strings.TrimSpace(got.Page), nil
	}
	return s.startImprovement(ctx, actor, j, in.Note, nil, &auto.ID)
}

type automationTarget struct {
	auto  sqlcgen.Automation
	pages []PageRef
	page  *document.Document
	asks  []sqlcgen.AutomationAsksToTryRow
}

// automationTarget is an automation its owner may improve, the pages its
// recent asks were given that they can edit, the one chosen, and the asks
// given it that can be made again.
func (s *Service) automationTarget(ctx context.Context, actor domain.Actor, id, page string) (automationTarget, error) {
	if err := person(actor); err != nil {
		return automationTarget{}, err
	}
	if s.docs == nil {
		return automationTarget{}, domain.Invalid("this server reads no pages")
	}
	aid, err := uuid.Parse(strings.TrimSpace(id))
	if err != nil {
		return automationTarget{}, domain.DeniedRead("automation")
	}
	auto, err := s.store.GetAutomation(ctx, aid)
	if store.IsNotFound(err) || (err == nil && auto.OwnerID != actor.ID) {
		return automationTarget{}, domain.DeniedRead("automation")
	}
	if err != nil {
		return automationTarget{}, err
	}
	rows, err := s.store.AutomationAsksToTry(ctx, sqlcgen.AutomationAsksToTryParams{AutomationID: &aid, RowLimit: 50})
	if err != nil {
		return automationTarget{}, fmt.Errorf("read its asks: %w", err)
	}
	out := automationTarget{auto: auto, pages: []PageRef{}}
	docs := map[uuid.UUID]*document.Document{}
	for _, r := range rows {
		for _, d := range r.Documents {
			if _, seen := docs[d]; seen {
				continue
			}
			docs[d] = nil
			doc, err := s.docs.Get(ctx, actor, d.String())
			if err != nil || !doc.Access.CanWrite || doc.Address.Space == domain.SpaceRaw {
				continue
			}
			docs[d] = &doc
			out.pages = append(out.pages, *pageRef(doc))
		}
	}
	page = strings.TrimSpace(page)
	for _, p := range out.pages {
		id, _ := uuid.Parse(p.DocumentID)
		if page == "" || page == p.DocumentID || page == p.Address {
			out.page = docs[id]
			break
		}
	}
	if page != "" && out.page == nil {
		return out, domain.Invalid("%s is not a page its asks were given that you can edit", page)
	}
	if out.page != nil {
		for _, r := range rows {
			if slices.Contains(r.Documents, out.page.ID) && len(out.asks) < 10 {
				out.asks = append(out.asks, r)
			}
		}
	}
	return out, nil
}

func askTitle(a sqlcgen.AutomationAsksToTryRow) string {
	if a.Title != "" {
		return a.Title
	}
	return a.IntoAddress
}

/* ---------------------------------------------------------- shared -- */

// finishSetup adds what every setup says: the models, the cost, why it
// cannot start, and the person's improvements of it.
func (s *Service) finishSetup(ctx context.Context, actor domain.Actor, out ImproveSetup, st model.Settings, each int64, agentID, automationID uuid.UUID) (ImproveSetup, error) {
	rs, err := s.reviewSettings(ctx, st)
	if err != nil {
		return out, err
	}
	out.ReviewModel = rs.Using
	out.EachMicros = each
	if rs.Using != "" {
		out.ReviewMicros = 2 * model.Cost(st.Prices[rs.Using], 30000, 4000)
	}
	b, err := s.budgetOf(ctx, actor.ID)
	if err != nil {
		return out, err
	}
	out.LeftMicros = max(b.Cents*10000-b.SpentMicros, 0)
	if r := refusal(b, st); r != "" && out.Refusal == "" {
		out.Refusal = r
	}
	if rs.Using == "" && out.Refusal == "" {
		out.Refusal = "The chat has no model to review with. Management allows one."
	}
	var aid, auid *uuid.UUID
	if agentID != uuid.Nil {
		aid = &agentID
	}
	if automationID != uuid.Nil {
		auid = &automationID
	}
	_, _ = s.store.FailStaleImprovements(ctx, s.now().Add(-ImproveTime-5*time.Minute))
	rows, err := s.store.ImprovementsBy(ctx, sqlcgen.ImprovementsByParams{StartedBy: actor.ID, AgentID: aid, AutomationID: auid, RowLimit: 5})
	if err != nil {
		return out, err
	}
	out.Recent = []Improvement{}
	for _, r := range rows {
		v := s.improvementView(ctx, actor, sqlcgen.Improvement{ID: r.ID, Kind: r.Kind, AgentID: r.AgentID, AutomationID: r.AutomationID,
			PageID: r.PageID, StartedBy: r.StartedBy, Note: r.Note, Status: r.Status, Result: r.Result, ReviewID: r.ReviewID,
			SuggestionID: r.SuggestionID, Error: r.Error, CreatedAt: r.CreatedAt, FinishedAt: r.FinishedAt}, r.CostMicros)
		out.Recent = append(out.Recent, v)
		if v.Status == "running" && out.Running == nil {
			out.Running = &out.Recent[len(out.Recent)-1]
		}
	}
	if out.Running == nil {
		if r, err := s.store.RunningImprovement(ctx, sqlcgen.RunningImprovementParams{AgentID: aid, AutomationID: auid}); err == nil {
			if out.Refusal == "" {
				out.Refusal = "Someone else is improving it now. Try again when they are done."
			}
			_ = r
		}
	}
	return out, nil
}

// improveRefusal is why the starter's improvement may not spend more now.
func (s *Service) improveRefusal(ctx context.Context, actor domain.Actor) string {
	b, err := s.budgetOf(ctx, actor.ID)
	if err != nil {
		return "CoDNA could not read your chat budget"
	}
	st, err := s.models.Settings(ctx)
	if err != nil {
		return "CoDNA could not read how this instance asks models"
	}
	return refusal(b, st)
}

// GetImprovement is an improvement, for the person who started it.
func (s *Service) GetImprovement(ctx context.Context, actor domain.Actor, id uuid.UUID) (Improvement, error) {
	_, _ = s.store.FailStaleImprovements(ctx, s.now().Add(-ImproveTime-5*time.Minute))
	row, err := s.store.GetImprovement(ctx, id)
	if store.IsNotFound(err) || (err == nil && row.StartedBy != actor.ID) {
		return Improvement{}, domain.DeniedRead("improvement")
	}
	if err != nil {
		return Improvement{}, err
	}
	cost, err := s.store.ImprovementCost(ctx, &row.ID)
	if err != nil {
		return Improvement{}, err
	}
	return s.improvementView(ctx, actor, row, cost), nil
}

func (s *Service) improvementView(ctx context.Context, actor domain.Actor, row sqlcgen.Improvement, cost int64) Improvement {
	out := Improvement{ID: row.ID, Kind: row.Kind, Status: row.Status, Note: row.Note, Suggestion: row.SuggestionID,
		CostMicros: cost, CreatedAt: row.CreatedAt, FinishedAt: row.FinishedAt}
	if row.Error != nil {
		out.Error = *row.Error
	}
	if len(row.Result) > 0 {
		var r ImproveResult
		if json.Unmarshal(row.Result, &r) == nil {
			out.Result = &r
		}
	}
	if s.docs != nil {
		if row.PageID != nil {
			if d, err := s.docs.Get(ctx, actor, row.PageID.String()); err == nil {
				out.Page = pageRef(d)
			}
		}
		if row.ReviewID != nil {
			if d, err := s.docs.Get(ctx, actor, row.ReviewID.String()); err == nil {
				out.Review = pageRef(d)
			}
		}
	}
	return out
}

func pageRef(d document.Document) *PageRef {
	return &PageRef{DocumentID: d.ID.String(), Address: d.Address.String(), Title: d.Title, Version: d.Version}
}

/* ------------------------------------------------------------ the run -- */

// improveJob is one improvement as it runs.
type improveJob struct {
	id       uuid.UUID
	kind     string
	name     string
	slug     string
	starter  domain.Actor
	page     document.Document
	examples []ImproveExample
	note     string
	// noun and nouns are what an example is called: question, run.
	noun, nouns string
	// model is what the runs use; review the reviewing model and its price.
	model       string
	review      string
	reviewPrice model.Price
	// prompts are an automation's asks' prompts, by ask id.
	prompts map[string]string
	// run runs one example with the page's text as content, its cost on
	// useID, and answers with what came of it.
	run func(ctx context.Context, useID uuid.UUID, content string, ex ImproveExample) (string, error)
	// keep keeps an agent's questions on its examples page.
	keep func(ctx context.Context) (string, error)
	// review is the review page, once written, and suggestedLine its
	// sentence saying what was suggested where.
	reviewPage    *document.Document
	suggestedLine string
	// held is where the data the examples were run on came from: the
	// connections and pages an automation's asks were sent, and the pages an
	// agent read to answer. The review page quotes the answers, so it is
	// marked with them (docs/adr/0038).
	heldMu sync.Mutex
	held   domain.Marks
}

// hold adds to where the review page's data came from.
func (j *improveJob) hold(connections, pages []uuid.UUID) {
	j.heldMu.Lock()
	defer j.heldMu.Unlock()
	for _, c := range connections {
		if !slices.Contains(j.held.Connections, c) {
			j.held.Connections = append(j.held.Connections, c)
		}
	}
	for _, p := range pages {
		if !slices.Contains(j.held.Pages, p) {
			j.held.Pages = append(j.held.Pages, p)
		}
	}
}

// marked is ctx carrying where the review page's data came from, so the
// page written with it is read only by those who may see that data.
func (j *improveJob) marked(ctx context.Context) context.Context {
	j.heldMu.Lock()
	defer j.heldMu.Unlock()
	m := domain.Marks{Automation: j.held.Automation, Connections: slices.Clone(j.held.Connections), Pages: slices.Clone(j.held.Pages)}
	if m.Empty() {
		return ctx
	}
	return domain.WithMarks(ctx, m)
}

// outcome is what one run of an example came to.
type outcome struct {
	text string
	err  string
}

func (o outcome) shown() string {
	if o.err != "" {
		return "(no answer: " + o.err + ")"
	}
	return clipRunes(o.text, shownAnswer)
}

// tried is one proposed change, its text, and what each example came to
// with it.
type tried struct {
	TriedChange
	content  string
	out      []outcome
	verdicts []verdict
}

func (s *Service) startImprovement(ctx context.Context, actor domain.Actor, j *improveJob, note string, agentID, automationID *uuid.UUID) (Improvement, error) {
	note = strings.TrimSpace(note)
	if len([]rune(note)) > maxImproveNote {
		return Improvement{}, domain.Invalid("what is wrong takes at most %d characters", maxImproveNote)
	}
	j.note = note
	st, err := s.models.Settings(ctx)
	if err != nil {
		return Improvement{}, err
	}
	rs, err := s.reviewSettings(ctx, st)
	if err != nil {
		return Improvement{}, err
	}
	if rs.Using == "" {
		return Improvement{}, domain.Invalid("the chat has no model to review with: management allows one")
	}
	j.review, j.reviewPrice = rs.Using, st.Prices[rs.Using]
	if r := s.improveRefusal(ctx, actor); r != "" {
		return Improvement{}, domain.Invalid("%s", r)
	}
	_, _ = s.store.FailStaleImprovements(ctx, s.now().Add(-ImproveTime-5*time.Minute))
	if _, err := s.store.RunningImprovement(ctx, sqlcgen.RunningImprovementParams{AgentID: agentID, AutomationID: automationID}); err == nil {
		return Improvement{}, domain.Conflict("it is being improved now; wait for that to finish")
	} else if !store.IsNotFound(err) {
		return Improvement{}, err
	}
	pageID := j.page.ID
	row, err := s.store.CreateImprovement(ctx, sqlcgen.CreateImprovementParams{ID: uuid.Must(uuid.NewV7()), Kind: j.kind, AgentID: agentID,
		AutomationID: automationID, PageID: &pageID, StartedBy: actor.ID, Note: note})
	if err != nil {
		return Improvement{}, fmt.Errorf("start the improvement: %w", err)
	}
	j.id = row.ID
	go s.improve(context.WithoutCancel(ctx), j)
	return s.improvementView(ctx, actor, row, 0), nil
}

// ViaImprove is how what an improvement writes is made, as its versions
// and its suggestion record it (docs/adr/0033).
var ViaImprove = domain.ViaTool("Improve")

// improve runs an improvement to its end, and records how it ended.
func (s *Service) improve(ctx context.Context, j *improveJob) {
	ctx = domain.WithVia(ctx, ViaImprove)
	ctx, cancel := context.WithTimeout(ctx, ImproveTime)
	defer cancel()
	result := ImproveResult{Examples: len(j.examples), Choice: "none", Changes: []TriedChange{}}
	fail := func(why string) {
		s.endImprovement(ctx, j, "failed", &result, nil, nil, why)
	}
	defer func() {
		if r := recover(); r != nil {
			s.log.Error("an improvement panicked", "improvement", j.id, "panic", r)
			fail("something went wrong in CoDNA")
		}
	}()

	// 1. As it is.
	base := s.runAll(ctx, j, j.page.Content)
	if !anyAnswered(base) {
		fail("no " + j.noun + " got an answer with the page as it is: " + base[0].err)
		return
	}

	// 2. Propose.
	changes, why, err := s.propose(ctx, j, base)
	if err != nil {
		fail(err.Error())
		return
	}

	// 3. Try.
	for i := range changes {
		changes[i].out = s.runAll(ctx, j, changes[i].content)
	}

	// 4. Compare and compose.
	var edits []markdown.Edit
	if len(changes) == 0 {
		result.Summary = why
		if result.Summary == "" {
			result.Summary = "The reviewing model proposed no change: the answers gave it no reason to."
		}
	} else {
		var err error
		result.Choice, result.Summary, edits, err = s.compose(ctx, j, base, changes)
		if err != nil {
			fail(err.Error())
			return
		}
	}
	for _, c := range changes {
		result.Changes = append(result.Changes, c.TriedChange)
	}

	if j.keep != nil {
		if addr, err := j.keep(ctx); err != nil {
			result.KeptError = err.Error()
		} else {
			result.Kept = addr
		}
	}

	review, err := s.writeReview(j.marked(ctx), j, base, changes, &result, edits)
	if err != nil {
		fail("the review page could not be written: " + err.Error())
		return
	}
	var suggestion *uuid.UUID
	if len(edits) > 0 {
		sg, err := s.suggestChange(ctx, j, review, &result, edits)
		if err != nil {
			result.SuggestError = err.Error()
			// The review page said it was suggested: say what happened.
			if j.suggestedLine != "" {
				content := strings.Replace(review.Content, j.suggestedLine, "It could not be suggested: "+err.Error()+".", 1)
				if d, err := s.docs.Update(j.marked(ctx), j.starter, review.ID.String(), document.UpdateInput{Content: &content,
					ChangeSummary: "Improve could not suggest the change"}); err == nil {
					review = d
				}
			}
		} else {
			suggestion = &sg
		}
	}
	j.reviewPage = &review
	reviewID := review.ID
	s.endImprovement(ctx, j, "done", &result, &reviewID, suggestion, "")
}

func (s *Service) endImprovement(ctx context.Context, j *improveJob, status string, result *ImproveResult, review, suggestion *uuid.UUID, why string) {
	ctx = context.WithoutCancel(ctx)
	raw, _ := json.Marshal(result)
	var e *string
	if why != "" {
		e = &why
	}
	if err := s.store.FinishImprovement(ctx, sqlcgen.FinishImprovementParams{ID: j.id, Status: status, Result: raw, ReviewID: review,
		SuggestionID: suggestion, Error: e}); err != nil {
		s.log.Error("could not record how an improvement ended", "improvement", j.id, "error", err)
	}
	told := map[string]any{"improvement": j.id, "kind": j.kind, "name": j.name, "status": status,
		"page": map[string]any{"address": j.page.Address.String(), "title": j.page.Title}, "choice": result.Choice, "error": why,
		"suggested": suggestion != nil}
	if j.reviewPage != nil {
		told["review"] = map[string]any{"address": j.reviewPage.Address.String(), "title": j.reviewPage.Title}
	}
	payload, _ := json.Marshal(told)
	if _, err := s.store.CreateNotification(ctx, sqlcgen.CreateNotificationParams{ID: domain.NewID(), RecipientID: j.starter.ID,
		Type: NotifyImproved, SubjectType: "improvement", SubjectID: &j.id, Payload: payload}); err != nil {
		s.log.Error("could not tell someone their improvement ended", "improvement", j.id, "error", err)
	}
}

// runAll runs every example with the page's text as content, a few at once,
// each a use of the starter's chat budget.
func (s *Service) runAll(ctx context.Context, j *improveJob, content string) []outcome {
	out := make([]outcome, len(j.examples))
	sem := make(chan struct{}, max(improveParallel, 1))
	var wg sync.WaitGroup
	for i, ex := range j.examples {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			id := j.id
			use, err := s.store.CreateImproveChatUse(ctx, sqlcgen.CreateImproveChatUseParams{ID: uuid.Must(uuid.NewV7()), PersonID: j.starter.ID,
				Model: j.model, ImprovementID: &id})
			if err != nil {
				out[i] = outcome{err: "it could not be recorded"}
				return
			}
			text, err := j.run(ctx, use.ID, content, ex)
			if err != nil {
				out[i] = outcome{err: err.Error()}
				return
			}
			out[i] = outcome{text: text}
		}()
	}
	wg.Wait()
	return out
}

func anyAnswered(outs []outcome) bool {
	return slices.ContainsFunc(outs, func(o outcome) bool { return o.err == "" })
}

// suggestChange suggests the chosen change on the page, as the starter.
func (s *Service) suggestChange(ctx context.Context, j *improveJob, review document.Document, r *ImproveResult, edits []markdown.Edit) (uuid.UUID, error) {
	if s.suggest == nil {
		return uuid.Nil, errors.New("this server suggests no changes")
	}
	better, same, worse := 0, 0, 0
	for i, c := range r.Changes {
		if r.Choice == "both" || r.Choice == fmt.Sprint(i+1) {
			better, same, worse = better+c.Better, same+c.Same, worse+c.Worse
		}
	}
	reason := fmt.Sprintf("Improve tried this on %d past %s: better %d, same %d, worse %d. %s Review: %s",
		r.Examples, plural(r.Examples, j.noun, j.nouns), better, same, worse, r.Summary, review.Address)
	if len([]rune(reason)) > 1900 {
		reason = string([]rune(reason)[:1900]) + "…"
	}
	sg, err := s.suggest.SuggestEdit(ctx, j.starter, j.page.ID.String(), suggest.SuggestEditInput{Edits: edits, Reason: reason})
	if err != nil {
		return uuid.Nil, err
	}
	return sg.ID, nil
}

/* ----------------------------------------------------- examples page -- */

// examplesAddress is where an agent's questions are kept: beside its
// instructions page, named after it.
func examplesAddress(instructions domain.Address) domain.Address {
	return domain.Address{Space: instructions.Space, Path: instructions.Path, Slug: instructions.Slug + "-examples"}
}

const goodPrefix = "a good answer says:"

// parseExamples reads an examples page: one question to a list item, and a
// line beneath it starting "A good answer says:" for what to check for.
func parseExamples(content string) []ImproveExample {
	var out []ImproveExample
	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		indented := strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t")
		item, isItem := listItem(trimmed)
		switch {
		case isItem && !indented:
			if item != "" {
				out = append(out, ImproveExample{Question: item})
			}
		case len(out) > 0 && trimmed != "":
			text := trimmed
			if isItem {
				text = item
			}
			if strings.HasPrefix(strings.ToLower(text), goodPrefix) {
				out[len(out)-1].Good = strings.TrimSpace(text[len(goodPrefix):])
			} else if indented && out[len(out)-1].Good == "" {
				out[len(out)-1].Question += " " + text
			}
		}
	}
	return out
}

func listItem(line string) (string, bool) {
	for _, p := range []string{"- ", "* ", "+ "} {
		if strings.HasPrefix(line, p) {
			return strings.TrimSpace(line[len(p):]), true
		}
	}
	if i := strings.Index(line, ". "); i > 0 && i <= 3 && strings.Trim(line[:i], "0123456789") == "" {
		return strings.TrimSpace(line[i+2:]), true
	}
	return "", false
}

// keepExamples writes an agent's questions to its examples page, made or
// replaced, as the starter.
func (s *Service) keepExamples(ctx context.Context, actor domain.Actor, name string, instructions document.Document, examples []ImproveExample) (string, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "Improve on %s's page tries its instructions on these questions. One question to a list item; a line beneath it that starts “A good answer says:” is what the comparison checks for.\n\n", name)
	for _, ex := range examples {
		fmt.Fprintf(&b, "- %s\n", oneLine(ex.Question))
		if ex.Good != "" {
			fmt.Fprintf(&b, "  A good answer says: %s\n", oneLine(ex.Good))
		}
	}
	content := b.String()
	addr := examplesAddress(instructions.Address)
	if kept, err := s.docs.GetAt(ctx, actor, addr); err == nil {
		if kept.Content == content {
			return kept.Address.String(), nil
		}
		d, err := s.docs.Update(ctx, actor, kept.ID.String(), document.UpdateInput{Content: &content, ChangeSummary: "Questions kept by Improve"})
		if err != nil {
			return "", err
		}
		return d.Address.String(), nil
	} else if !errors.Is(err, domain.ErrNotFound) {
		return "", err
	}
	d, err := s.docs.Create(ctx, actor, document.CreateInput{Space: addr.Space, Path: addr.Path, Slug: addr.Slug,
		Title: "Questions to try on " + name, Content: content, ChangeSummary: "Questions kept by Improve"})
	if err != nil {
		return "", err
	}
	return d.Address.String(), nil
}

func clipRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "\n[Cut here.]"
	}
	return s
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
