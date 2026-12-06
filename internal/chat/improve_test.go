package chat_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/chat"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/model"
	"github.com/Co-DNA/codna/internal/people"
	"github.com/Co-DNA/codna/internal/secrets"
	"github.com/Co-DNA/codna/internal/sharing"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
	"github.com/Co-DNA/codna/internal/suggest"
	"github.com/Co-DNA/codna/internal/testdb"
)

// Improve (docs/adr/0053): a change to an agent's instructions, or to a page
// an automation's asks are given, is tried on past work and suggested, never
// made.

const opus = "anthropic/claude-opus-5-5"

// answers is a provider that answers by what it was sent, not in order:
// examples run side by side.
type answers struct {
	mu   sync.Mutex
	sent []string
	// answer is the text to answer a call with, given the model and the
	// whole request as text.
	answer func(model, body string) string
}

func (a *answers) serve(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body struct {
			Model  string `json:"model"`
			Stream bool   `json:"stream"`
		}
		_ = json.Unmarshal(raw, &body)
		a.mu.Lock()
		a.sent = append(a.sent, string(raw))
		a.mu.Unlock()
		text := a.answer(body.Model, string(raw))
		if !body.Stream {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "msg_1", "type": "message", "role": "assistant", "model": body.Model,
				"content": []any{map[string]any{"type": "text", "text": text}}, "stop_reason": "end_turn",
				"usage": map[string]any{"input_tokens": 2000, "output_tokens": 300}})
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, e := range says(text) {
			_, _ = io.WriteString(w, "data: "+e+"\n\n")
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func (a *answers) count(model string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	n := 0
	for _, s := range a.sent {
		if strings.Contains(s, `"model":"`+model+`"`) {
			n++
		}
	}
	return n
}

type improveHarness struct {
	chat   *chat.Service
	models *model.Service
	docs   *document.Service
	sugg   *suggest.Service
	levan  domain.Actor
	ben    domain.Actor
	prov   *answers
}

// improveSetup is an instance whose chat may use Sonnet and Opus, Opus the
// dearer and so the reviewing model, with Levan responsible for Admin
// helper, whose instructions he wrote, and $5 to spend on the chat.
func improveSetup(t *testing.T, answer func(model, body string) string) *improveHarness {
	t.Helper()
	if st == nil {
		t.Skip("postgres unavailable")
	}
	if err := testdb.Reset(ctx(), st); err != nil {
		t.Fatalf("reset: %v", err)
	}
	box, err := secrets.New(strings.Repeat("ab", 32))
	if err != nil {
		t.Fatal(err)
	}
	p := &answers{answer: answer}
	srv := p.serve(t)
	models := model.New(st, box, model.WithBaseURLs(map[string]string{model.Anthropic: srv.URL}))
	if err := models.SetKey(ctx(), mgmt, model.Anthropic, "sk-ant-test"); err != nil {
		t.Fatal(err)
	}
	allowed, def, budget := []string{sonnet, opus}, sonnet, int64(1000)
	if _, err := models.Set(ctx(), mgmt, model.Change{Allowed: &allowed, Default: &def, BudgetCents: &budget}); err != nil {
		t.Fatal(err)
	}
	docs := document.New(st)
	sugg := suggest.New(st, docs)
	c := chat.New(st, models, newTools(), chat.WithOrgName("Acme"), chat.WithDocuments(docs), chat.WithSharing(sharing.New(st)),
		chat.WithSuggestions(sugg))
	if err := c.SetDefaultBudget(ctx(), mgmt, 500); err != nil {
		t.Fatal(err)
	}
	h := &improveHarness{chat: c, models: models, docs: docs, sugg: sugg, prov: p, levan: person(t, "levan"), ben: person(t, "ben")}
	if _, err := people.New(st, people.WithAgentIssuer("https://id.codna.test")).CreateAgent(ctx(), mgmt, people.AgentInput{Slug: "admin-helper",
		Name: "Admin helper", Subject: "admin-helper-sub", Responsible: []string{"levan@codna.test"}}); err != nil {
		t.Fatal(err)
	}
	return h
}

// instructions gives Admin helper a page of instructions Levan wrote.
func (h *improveHarness) instructions(t *testing.T) document.Document {
	t.Helper()
	guide, err := h.docs.Create(ctx(), h.levan, document.CreateInput{Space: domain.SpaceWiki, Path: "agents", Title: "Admin helper",
		Content: "Knows the admin panel: partners, offers and fields. Ask it how to do things there.\n\nAnswer briefly.\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.chat.SetAgentAsking(ctx(), h.levan, "admin-helper", ptr(guide.Address.String()), ptr(sonnet)); err != nil {
		t.Fatal(err)
	}
	return guide
}

// done waits for an improvement to finish.
func (h *improveHarness) done(t *testing.T, id uuid.UUID) chat.Improvement {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		imp, err := h.chat.GetImprovement(ctx(), h.levan, id)
		if err != nil {
			t.Fatalf("read the improvement: %v", err)
		}
		if imp.Status != "running" {
			return imp
		}
		if time.Now().After(deadline) {
			t.Fatalf("the improvement is still running: %+v", imp)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

const (
	proposeTwo = `{"changes":[
		{"kind":"how","why":"Questions 1 and 2 never say where the answer came from.","edits":[{"op":"replace","old":"Answer briefly.","new":"Answer briefly, and name the page first."}]},
		{"kind":"subject","why":"The person says it trusts the 2025 page.","edits":[{"op":"append","text":"Trust the 2026 partner page, not the 2025 one."}]}
	],"none":""}`
)

// agentAnswers answers as Admin helper by its instructions, and as the
// reviewing model with propose, then with compare.
func agentAnswers(propose, compare string) func(string, string) string {
	return func(m, body string) string {
		if m == "claude-opus-5-5" {
			if strings.Contains(body, "The changes tried") {
				return compare
			}
			return propose
		}
		if strings.Contains(body, "name the page first") {
			return "From Adding a partner: Partners, then New."
		}
		return "Partners, then New."
	}
}

func TestAnAgentsInstructionsAreTriedAndTheChangeSuggested(t *testing.T) {
	compare := "```json\n" + `{"verdicts":[
		{"example":1,"change":1,"verdict":"better","why":"It names the page first."},
		{"example":2,"change":1,"verdict":"better","why":"It names the page first."},
		{"example":1,"change":2,"verdict":"same","why":"No difference."},
		{"example":2,"change":2,"verdict":"same","why":"No difference."}
	],"choice":"1","summary":"Change 1 has it name the page it used first. Both answers did."}` + "\n```"
	h := improveSetup(t, agentAnswers(proposeTwo, compare))

	// Only its responsible people may improve it, and only once it has
	// instructions and a model.
	if _, err := h.chat.ImproveAgentSetup(ctx(), h.levan, "admin-helper"); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("before it had instructions: %v", err)
	}
	guide := h.instructions(t)
	if _, err := h.chat.ImproveAgentSetup(ctx(), h.ben, "admin-helper"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("someone not responsible: %v", err)
	}
	set, err := h.chat.ImproveAgentSetup(ctx(), h.levan, "admin-helper")
	if err != nil {
		t.Fatal(err)
	}
	if set.Kind != "agent" || set.Page == nil || set.Page.Address != guide.Address.String() || set.Model != sonnet || set.ReviewModel != opus ||
		set.Max != chat.ImproveQuestions || set.EachMicros <= 0 || set.ReviewMicros <= 0 || set.LeftMicros != 5_000_000 || set.Refusal != "" ||
		set.KeptAt != "wiki:agents/admin-helper-examples" {
		t.Fatalf("setup: %+v", set)
	}

	// What it is tried on is checked first.
	if _, err := h.chat.ImproveAgent(ctx(), h.levan, "admin-helper", chat.ImproveInput{}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("no questions: %v", err)
	}
	six := make([]chat.ImproveExample, 6)
	for i := range six {
		six[i].Question = fmt.Sprintf("Question %d?", i)
	}
	if _, err := h.chat.ImproveAgent(ctx(), h.levan, "admin-helper", chat.ImproveInput{Examples: six}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("six questions: %v", err)
	}

	imp, err := h.chat.ImproveAgent(ctx(), h.levan, "admin-helper", chat.ImproveInput{Note: "It never says which page it used.", Keep: true,
		Examples: []chat.ImproveExample{{Question: "How do I add a partner?", Good: "Partners, then New."}, {Question: "What is an offer?"}}})
	if err != nil {
		t.Fatal(err)
	}
	if imp.Status != "running" {
		t.Errorf("started: %+v", imp)
	}
	if _, err := h.chat.GetImprovement(ctx(), h.ben, imp.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("someone else read it: %v", err)
	}
	imp = h.done(t, imp.ID)
	if imp.Status != "done" || imp.Result == nil || imp.Result.Choice != "1" || len(imp.Result.Changes) != 2 || imp.Suggestion == nil || imp.Review == nil {
		t.Fatalf("finished: %+v %+v", imp, imp.Result)
	}
	if c := imp.Result.Changes[0]; c.Kind != "how" || c.Better != 2 || c.Worse != 0 {
		t.Errorf("change 1: %+v", c)
	}
	if c := imp.Result.Changes[1]; c.Kind != "subject" || c.Same != 2 {
		t.Errorf("change 2: %+v", c)
	}
	// Two examples, three ways, on Sonnet; Opus proposed and compared.
	if n := h.prov.count("claude-sonnet-5-5"); n != 6 {
		t.Errorf("the agent ran %d times", n)
	}
	if n := h.prov.count("claude-opus-5-5"); n != 2 {
		t.Errorf("the reviewing model was asked %d times", n)
	}
	if imp.CostMicros <= 0 {
		t.Errorf("it cost %d", imp.CostMicros)
	}

	// The page is as it was; the change waits as a suggestion.
	if now, _ := h.docs.Get(ctx(), h.levan, guide.ID.String()); now.Content != guide.Content || now.Version != guide.Version {
		t.Errorf("the instructions changed: %q", now.Content)
	}
	waiting, err := h.sugg.EditsFor(ctx(), h.levan, guide.ID.String(), 10)
	if err != nil || len(waiting) != 1 || waiting[0].ID != *imp.Suggestion || waiting[0].Via != chat.ViaImprove || !strings.Contains(waiting[0].Diff, "name the page first") ||
		strings.Contains(waiting[0].Diff, "2026 partner page") || !strings.Contains(waiting[0].Reason, imp.Review.Address) {
		t.Fatalf("suggested: %+v, %v", waiting, err)
	}

	// The review page is Levan's, in output, side by side.
	review, err := h.docs.Get(ctx(), h.levan, imp.Review.Address)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"A suggestion is a guess with evidence", "It never says which page it used.", "## Question 1: How do I add a partner?",
		"A good answer says: Partners, then New.", "**As it is**", "> Partners, then New.", "**With change 1**: better. It names the page first.",
		"> From Adding a partner: Partners, then New.", "Change 1 is suggested", "```diff"} {
		if !strings.Contains(review.Content, want) {
			t.Errorf("the review page lacks %q:\n%s", want, review.Content)
		}
	}
	if review.Address.Space != domain.SpaceOutput || review.CreatedBy != h.levan.ID {
		t.Errorf("the review page is %s, owned by %s", review.Address, review.CreatedBy)
	}
	if _, err := h.docs.Get(ctx(), h.ben, review.ID.String()); err == nil {
		t.Error("ben can read the review page")
	}

	// The questions are kept beneath the instructions, and offered next time.
	kept, err := h.docs.Get(ctx(), h.levan, "wiki:agents/admin-helper-examples")
	if err != nil || !strings.Contains(kept.Content, "- How do I add a partner?\n  A good answer says: Partners, then New.\n- What is an offer?") {
		t.Fatalf("kept: %q, %v", kept.Content, err)
	}
	set, err = h.chat.ImproveAgentSetup(ctx(), h.levan, "admin-helper")
	if err != nil || set.Kept == nil || len(set.Examples) < 2 || !set.Examples[0].Kept || set.Examples[0].Good != "Partners, then New." ||
		len(set.Recent) != 1 || set.Recent[0].ID != imp.ID {
		t.Errorf("the next setup: %+v, %v", set, err)
	}

	// Levan is told it finished, and it was paid from his chat budget. The
	// notice is written just after the improvement is marked done, so on a
	// slow machine it can still be on its way here.
	var told []sqlcgen.Notification
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		told, _ = st.ListNotifications(ctx(), sqlcgen.ListNotificationsParams{RecipientID: h.levan.ID, RowLimit: 10})
		if (len(told) > 0 && told[0].Type == chat.NotifyImproved) || time.Now().After(deadline) {
			break
		}
	}
	if len(told) == 0 || told[0].Type != chat.NotifyImproved {
		t.Errorf("levan was told %+v", told)
	}
	if spent, _ := st.ChatSpentBy(ctx(), sqlcgen.ChatSpentByParams{PersonID: h.levan.ID, Since: time.Now().AddDate(0, -1, 0)}); spent != imp.CostMicros {
		t.Errorf("levan's chat spent %d, the improvement cost %d", spent, imp.CostMicros)
	}
}

// A change the comparisons found worse more often than better is never
// suggested, whatever the reviewing model chose.
func TestAChangeThatDidWorseIsNotSuggested(t *testing.T) {
	compare := `{"verdicts":[
		{"example":1,"change":1,"verdict":"worse","why":"Longer."},
		{"example":1,"change":2,"verdict":"same","why":"No difference."}
	],"choice":"1","summary":"Change 1 makes it longer."}`
	h := improveSetup(t, agentAnswers(proposeTwo, compare))
	guide := h.instructions(t)
	imp, err := h.chat.ImproveAgent(ctx(), h.levan, "admin-helper", chat.ImproveInput{Examples: []chat.ImproveExample{{Question: "How do I add a partner?"}}})
	if err != nil {
		t.Fatal(err)
	}
	imp = h.done(t, imp.ID)
	if imp.Status != "done" || imp.Result.Choice != "none" || imp.Suggestion != nil || imp.Review == nil {
		t.Fatalf("finished: %+v %+v", imp, imp.Result)
	}
	if waiting, _ := h.sugg.EditsFor(ctx(), h.levan, guide.ID.String(), 10); len(waiting) != 0 {
		t.Errorf("suggested: %+v", waiting)
	}
	review, _ := h.docs.Get(ctx(), h.levan, imp.Review.Address)
	if !strings.Contains(review.Content, "Nothing is suggested, and the page is as it was.") {
		t.Errorf("the review page:\n%s", review.Content)
	}
	if _, err := st.ChatSpentBy(ctx(), sqlcgen.ChatSpentByParams{PersonID: h.levan.ID, Since: time.Now().AddDate(0, -1, 0)}); err != nil {
		t.Error(err)
	}
}

// Changes that do not apply are sent back once; a reviewing model that
// proposes none leaves nothing suggested and says why.
func TestNoChangeIsSuggestedWhenNoneIsProposed(t *testing.T) {
	calls := 0
	var mu sync.Mutex
	h := improveSetup(t, func(m, body string) string {
		if m != "claude-opus-5-5" {
			return "Partners, then New."
		}
		mu.Lock()
		defer mu.Unlock()
		calls++
		if calls == 1 {
			return `{"changes":[{"kind":"how","why":"x","edits":[{"op":"replace","old":"text that is not there","new":"y"}]}]}`
		}
		return `{"changes":[],"none":"Every answer was right and brief."}`
	})
	h.instructions(t)
	imp, err := h.chat.ImproveAgent(ctx(), h.levan, "admin-helper", chat.ImproveInput{Examples: []chat.ImproveExample{{Question: "How do I add a partner?"}}})
	if err != nil {
		t.Fatal(err)
	}
	imp = h.done(t, imp.ID)
	if imp.Status != "done" || imp.Result.Choice != "none" || imp.Suggestion != nil || imp.Result.Summary != "Every answer was right and brief." {
		t.Fatalf("finished: %+v %+v", imp, imp.Result)
	}
	if calls != 2 {
		t.Errorf("the reviewing model was asked %d times", calls)
	}
	// One run of the example as it is, and nothing to try.
	if n := h.prov.count("claude-sonnet-5-5"); n != 1 {
		t.Errorf("the agent ran %d times", n)
	}
}

// An automation's template is tried on asks it made before, with what they
// were sent, and the page given in place of the template is the change.
func TestAnAutomationsTemplateIsTriedOnItsPastAsks(t *testing.T) {
	compare := `{"verdicts":[
		{"example":1,"change":1,"verdict":"better","why":"Yesterday's change comes first."},
		{"example":2,"change":1,"verdict":"better","why":"Yesterday's change comes first."}
	],"choice":"1","summary":"Change 1 puts yesterday's change first."}`
	propose := `{"changes":[{"kind":"how","why":"The person wants the change first.","edits":[{"op":"replace","old":"Start with the total spend.","new":"Start with yesterday's change."}]}]}`
	h := improveSetup(t, func(m, body string) string {
		if m == "claude-opus-5-5" {
			if strings.Contains(body, "The changes tried") {
				return compare
			}
			return propose
		}
		if strings.Contains(body, "Start with yesterday's change.") {
			return "# Campaigns\n\nUp 4% on yesterday. Total spend $1,200."
		}
		return "# Campaigns\n\nTotal spend $1,200. Up 4% on yesterday."
	})
	template, err := h.docs.Create(ctx(), h.levan, document.CreateInput{Space: domain.SpaceWiki, Path: "reports", Title: "Campaign report template",
		Content: "# Campaigns\n\nStart with the total spend.\n"})
	if err != nil {
		t.Fatal(err)
	}
	// Its owner's asks need the instance's automations to ask models.
	if set, err := h.chat.ImproveAutomationSetup(ctx(), h.levan, uuid.NewString(), ""); err == nil {
		t.Errorf("an automation that is not there: %+v", set)
	}
	autoID := uuid.Must(uuid.NewV7())
	if _, err := st.Pool().Exec(ctx(), `INSERT INTO automations (id, name, kind, schedule, script, script_hash, owner_id, model)
		VALUES ($1, 'campaign-report', 'schedule', '0 9 * * *', 'actions.ask(…)', '\x00', $2, $3)`, autoID, h.levan.ID, sonnet); err != nil {
		t.Fatal(err)
	}
	for i, day := range []string{"24 November", "25 November"} {
		id := uuid.Must(uuid.NewV7())
		if _, err := st.CreateModelAsk(ctx(), sqlcgen.CreateModelAskParams{ID: id, AutomationID: &autoID, AutomationName: "campaign-report",
			OwnerID: h.levan.ID, Model: sonnet, Prompt: fmt.Sprintf("Write the report for %s. Spend: 1200.", day),
			Documents: []uuid.UUID{template.ID}, IntoAddress: fmt.Sprintf("output:reports/%d", i), Title: "Campaigns, " + day}); err != nil {
			t.Fatal(err)
		}
		if err := st.FinishModelAsk(ctx(), sqlcgen.FinishModelAskParams{ID: id, Status: model.StatusDone, Attempts: 1, TokensIn: 2000,
			TokensOut: 300, CostMicros: 7000}); err != nil {
			t.Fatal(err)
		}
	}

	if set, err := h.chat.ImproveAutomationSetup(ctx(), h.levan, autoID.String(), ""); err != nil || !strings.Contains(set.Refusal, "switched off") {
		t.Errorf("with automations' models off: %+v, %v", set, err)
	}
	if err := st.SetSetting(ctx(), sqlcgen.SetSettingParams{Key: "automations.model", Value: "on"}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.chat.ImproveAutomationSetup(ctx(), h.ben, autoID.String(), ""); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("someone not its owner: %v", err)
	}
	set, err := h.chat.ImproveAutomationSetup(ctx(), h.levan, autoID.String(), "")
	if err != nil {
		t.Fatal(err)
	}
	if set.Kind != "automation" || set.Page == nil || set.Page.DocumentID != template.ID.String() || len(set.Pages) != 1 ||
		len(set.Examples) != 2 || set.Max != chat.ImproveAsks || set.EachMicros != 21000 || set.Model != sonnet || set.Refusal != "" {
		t.Fatalf("setup: %+v", set)
	}
	if _, err := h.chat.ImproveAutomation(ctx(), h.levan, autoID.String(), chat.ImproveInput{Examples: []chat.ImproveExample{{Ask: uuid.NewString()}}}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("an ask it did not make: %v", err)
	}
	imp, err := h.chat.ImproveAutomation(ctx(), h.levan, autoID.String(), chat.ImproveInput{Note: "Lead with yesterday's change.",
		Examples: []chat.ImproveExample{{Ask: set.Examples[0].Ask}, {Ask: set.Examples[1].Ask}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.chat.ImproveAutomation(ctx(), h.levan, autoID.String(), chat.ImproveInput{Examples: []chat.ImproveExample{{Ask: set.Examples[0].Ask}}}); err == nil {
		// It may have finished already; then a second is fine.
		if again, _ := h.chat.GetImprovement(ctx(), h.levan, imp.ID); again.Status == "running" {
			t.Error("a second improvement started while the first ran")
		}
	}
	imp = h.done(t, imp.ID)
	if imp.Status != "done" || imp.Result.Choice != "1" || imp.Suggestion == nil {
		t.Fatalf("finished: %+v %+v", imp, imp.Result)
	}
	waiting, err := h.sugg.EditsFor(ctx(), h.levan, template.ID.String(), 10)
	if err != nil || len(waiting) == 0 || !strings.Contains(waiting[0].Diff, "Start with yesterday's change.") {
		t.Fatalf("suggested: %+v, %v", waiting, err)
	}
	review, _ := h.docs.Get(ctx(), h.levan, imp.Review.Address)
	for _, want := range []string{"## Run 1: Campaigns, 25 November", "> **Campaigns**", "> Total spend $1,200. Up 4% on yesterday.", "> Up 4% on yesterday. Total spend $1,200."} {
		if !strings.Contains(review.Content, want) {
			t.Errorf("the review page lacks %q:\n%s", want, review.Content)
		}
	}
	if strings.Contains(review.Content, "> # Campaigns") {
		t.Errorf("a heading was quoted as a heading:\n%s", review.Content)
	}

	// The same change again cannot be suggested while it waits, and the
	// review page says so.
	again, err := h.chat.ImproveAutomation(ctx(), h.levan, autoID.String(), chat.ImproveInput{Examples: []chat.ImproveExample{{Ask: set.Examples[0].Ask}}})
	if err != nil {
		t.Fatal(err)
	}
	again = h.done(t, again.ID)
	if again.Status != "done" || again.Suggestion != nil || !strings.Contains(again.Result.SuggestError, "already waits") {
		t.Fatalf("again: %+v %+v", again, again.Result)
	}
	second, _ := h.docs.Get(ctx(), h.levan, again.Review.Address)
	if strings.Contains(second.Content, "Change 1 is suggested") || !strings.Contains(second.Content, "It could not be suggested: ") {
		t.Errorf("the second review page:\n%s", second.Content)
	}
	// The asks made again are not recorded as the automation's asks.
	var asks int
	if err := st.Pool().QueryRow(ctx(), `SELECT count(*) FROM model_asks WHERE automation_id = $1`, autoID).Scan(&asks); err != nil || asks != 2 {
		t.Errorf("the automation has %d asks, %v", asks, err)
	}

	// Transferred, it starts afresh: what it asked as the person who left
	// was built from what they could read, so its new owner is not offered
	// those asks, and what they sent is gone.
	if _, err := st.SetUserActive(ctx(), sqlcgen.SetUserActiveParams{ID: h.levan.ID, IsActive: false}); err != nil {
		t.Fatal(err)
	}
	if _, err := people.New(st).Transfer(ctx(), mgmt, h.levan.ID, h.ben.Email, people.TransferOptions{Documents: true, Automations: true}); err != nil {
		t.Fatalf("transfer: %v", err)
	}
	var kept int
	if err := st.Pool().QueryRow(ctx(), `SELECT count(*) FROM model_asks WHERE automation_id = $1 AND (prompt <> '' OR documents <> '{}')`, autoID).Scan(&kept); err != nil || kept != 0 {
		t.Errorf("after the transfer %d asks still hold what they sent, %v", kept, err)
	}
	// Even an ask whose prompt were still kept is the last owner's.
	if _, err := st.Pool().Exec(ctx(), `UPDATE model_asks SET prompt = 'what Levan could read' WHERE automation_id = $1`, autoID); err != nil {
		t.Fatal(err)
	}
	if moved, err := h.chat.ImproveAutomationSetup(ctx(), h.ben, autoID.String(), ""); err != nil || len(moved.Examples) != 0 {
		t.Errorf("its new owner is offered the last owner's asks: %+v, %v", moved, err)
	}
}

// The review page quotes answers made again from what an automation's asks
// were sent, the data its runs got through a connection included: it is
// marked with that connection as the asks' own answer pages were, so it
// cannot be shared past the people the connection's owner allowed
// (docs/adr/0038).
func TestTheReviewPageHoldsWhatItsAsksHeld(t *testing.T) {
	h := improveSetup(t, func(m, body string) string {
		if m == "claude-opus-5-5" {
			return `{"changes":[],"none":"The answers are fine."}`
		}
		return "# Margins\n\nMargin 31% on the warehouse figures."
	})
	template, err := h.docs.Create(ctx(), h.levan, document.CreateInput{Space: domain.SpaceWiki, Path: "reports", Title: "Margin report template",
		Content: "# Margins\n\nStart with the margin.\n"})
	if err != nil {
		t.Fatal(err)
	}
	autoID, connID := uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())
	if _, err := st.Pool().Exec(ctx(), `INSERT INTO automations (id, name, kind, schedule, script, script_hash, owner_id, model)
		VALUES ($1, 'margin-report', 'schedule', '0 9 * * *', 'actions.ask(…)', '\x00', $2, $3)`, autoID, h.levan.ID, sonnet); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Pool().Exec(ctx(), `INSERT INTO connections (id, name, kind, url_sealed, host, owner_id)
		VALUES ($1, 'warehouse', 'webhook', '\x00', 'warehouse.example.com', $2)`, connID, h.levan.ID); err != nil {
		t.Fatal(err)
	}
	id := uuid.Must(uuid.NewV7())
	if _, err := st.CreateModelAsk(ctx(), sqlcgen.CreateModelAskParams{ID: id, AutomationID: &autoID, AutomationName: "margin-report",
		OwnerID: h.levan.ID, Model: sonnet, Prompt: "Write the report. Warehouse margin: 31%.", Documents: []uuid.UUID{template.ID},
		IntoAddress: "output:reports/margins", Title: "Margins", Sources: []uuid.UUID{connID}}); err != nil {
		t.Fatal(err)
	}
	if err := st.FinishModelAsk(ctx(), sqlcgen.FinishModelAskParams{ID: id, Status: model.StatusDone, Attempts: 1, TokensIn: 2000,
		TokensOut: 300, CostMicros: 7000}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting(ctx(), sqlcgen.SetSettingParams{Key: "automations.model", Value: "on"}); err != nil {
		t.Fatal(err)
	}
	imp, err := h.chat.ImproveAutomation(ctx(), h.levan, autoID.String(), chat.ImproveInput{Examples: []chat.ImproveExample{{Ask: id.String()}}})
	if err != nil {
		t.Fatal(err)
	}
	imp = h.done(t, imp.ID)
	if imp.Status != "done" || imp.Review == nil {
		t.Fatalf("finished: %+v %+v", imp, imp.Result)
	}
	review, err := h.docs.Get(ctx(), h.levan, imp.Review.Address)
	if err != nil || !strings.Contains(review.Content, "Margin 31%") {
		t.Fatalf("the review page: %+v, %v", review, err)
	}
	var marked int
	if err := st.Pool().QueryRow(ctx(), `SELECT count(*) FROM document_sources WHERE document_id = $1 AND connection_id = $2`,
		review.ID, connID).Scan(&marked); err != nil || marked != 1 {
		t.Fatalf("the review page is marked with the connection %d times, %v", marked, err)
	}
	// Shared with Ben, whom the connection's owner never let see its data,
	// it stays closed to him.
	if res, err := sharing.New(st).Share(ctx(), h.levan, sharing.ShareRequest{
		DocumentRefs: []string{review.ID.String()}, Recipient: h.ben.Email, Permission: domain.PermissionRead,
	}); err != nil || len(res.Granted) != 1 {
		t.Fatalf("share the review page: %+v, %v", res, err)
	}
	if got, err := h.docs.Get(ctx(), h.ben, review.ID.String()); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Ben reads the review page: %q, %v", got.Title, err)
	}
}

// Management chooses the reviewing model among the chat's; the dearest is
// the default.
func TestManagementChoosesTheReviewingModel(t *testing.T) {
	h := improveSetup(t, func(string, string) string { return "" })
	set, err := h.chat.Budgets(ctx(), mgmt)
	if err != nil || set.Review.Model != "" || set.Review.Using != opus {
		t.Fatalf("by default: %+v, %v", set.Review, err)
	}
	if _, err := h.chat.SetReviewModel(ctx(), h.levan, sonnet); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("a person set it: %v", err)
	}
	if _, err := h.chat.SetReviewModel(ctx(), mgmt, "openai/gpt-9"); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("a model the chat cannot use: %v", err)
	}
	if got, err := h.chat.SetReviewModel(ctx(), mgmt, sonnet); err != nil || got.Model != sonnet || got.Using != sonnet {
		t.Errorf("set: %+v, %v", got, err)
	}
	if got, err := h.chat.SetReviewModel(ctx(), mgmt, ""); err != nil || got.Model != "" || got.Using != opus {
		t.Errorf("back to the default: %+v, %v", got, err)
	}
}
