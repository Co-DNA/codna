package automation_test

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/automation"
	"github.com/Co-DNA/codna/internal/connection"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/model"
	"github.com/Co-DNA/codna/internal/outbox"
	"github.com/Co-DNA/codna/internal/secrets"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// asking sets up what an ask needs: the instance's models, whose Gemini is a
// fake on this machine, with a key, a $10 budget and asking switched on, and
// a runner that asks through them.
func asking(t *testing.T) (*automation.Runner, *model.Service, *connection.Service, *fakeModel) {
	t.Helper()
	box, err := secrets.New(testSecretsKey)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeModel{status: http.StatusOK, answer: "# Campaigns\n\nClicks rose.\n"}
	server := httptest.NewServer(f)
	t.Cleanup(server.Close)
	models := model.New(st, box, model.WithBaseURLs(map[string]string{model.Gemini: server.URL}))
	mgmt := domain.Management(domain.AuthCLI, uuid.Nil)
	if err := models.SetKey(ctx(), mgmt, model.Gemini, "g-test-key"); err != nil {
		t.Fatal(err)
	}
	budget := int64(1000)
	if _, err := models.Set(ctx(), mgmt, model.Change{BudgetCents: &budget}); err != nil {
		t.Fatal(err)
	}
	conns := connection.New(st, box, connection.WithModelKeys(models.Ready))
	if _, err := conns.SetCapability(ctx(), mgmt, connection.CapModel, true); err != nil {
		t.Fatal(err)
	}
	r := automation.NewRunner(st, docs, shares, authSvc, rt,
		automation.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))),
		automation.WithModels(models))
	// The model an automation names is checked against the allowed ones.
	svc.WithModels(models)
	t.Cleanup(func() { svc.WithModels(nil) })
	return r, models, conns, f
}

// fakeModel answers generateContent as Gemini does, and keeps what it was
// sent.
type fakeModel struct {
	mu     sync.Mutex
	sent   []string
	status int
	answer string
}

func (f *fakeModel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	body, _ := io.ReadAll(r.Body)
	f.sent = append(f.sent, string(body))
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(f.status)
	if f.status != http.StatusOK {
		fmt.Fprintf(w, `{"error":{"code":%d,"message":"not now"}}`, f.status)
		return
	}
	answer, _ := json.Marshal(f.answer)
	fmt.Fprintf(w, `{"candidates":[{"content":{"role":"model","parts":[{"text":%s}]},"finishReason":"STOP"}],`+
		`"usageMetadata":{"promptTokenCount":1000,"candidatesTokenCount":500}}`, answer)
}

// askAll carries out every ask waiting in the outbox.
func askAll(t *testing.T, models *model.Service) {
	t.Helper()
	w := outbox.New(st, []outbox.Consumer{
		model.NewWorker(st, models, docs, authSvc, slog.New(slog.NewTextHandler(io.Discard, nil))),
	}, outbox.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	if _, err := w.DrainOnce(ctx()); err != nil {
		t.Fatal(err)
	}
}

// A script asks its automation's model (docs/adr/0026): nothing is sent until
// the run commits, and then the model is given the prompt and the pages, as
// material, and its answer becomes the page at into, written as the owner,
// its history naming the model and the automation. The run's record says how
// it went and what it cost; management's usage counts it.
func TestAScriptAsksAndTheAnswerIsAPage(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	template, err := docs.Create(ctx(), dana, document.CreateInput{
		Space: domain.SpaceWiki, Path: "templates", Slug: "campaign-report", Title: "Campaign report",
		Content: "## For each campaign\n\nClicks, and the change since yesterday.\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	r, models, _, f := asking(t)
	a := register(t, dana, automation.Input{Name: "Daily campaigns", Kind: automation.KindSchedule, Schedule: "0 9 * * *", Script: `
export default function ({ actions }) {
  actions.ask('Yesterday: 120 clicks. Today: 150.', { documents: ['` + template.Address.String() + `'], into: 'output:reports/campaigns/today', title: 'Campaigns' })
}`})
	run, err := r.Run(ctx(), a, automation.Trigger{Type: "schedule.tick", At: time.Date(2026, 10, 28, 9, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatal(err)
	}
	act := run.Actions[0]
	if run.Status != automation.StatusOK || !act.Applied || act.Delivery == nil || act.Delivery.Status != "queued" {
		t.Fatalf("run = %s %s, action %+v", run.Status, run.Error, act)
	}
	var said struct {
		Model     string `json:"model"`
		Documents int    `json:"documents"`
	}
	_ = json.Unmarshal(act.Payload, &said)
	if act.Prompt != "" || said.Model != "gemini/gemini-3.8-flash" || said.Documents != 1 {
		t.Errorf("the record keeps %+v (%s): the model, and not the prompt", act, act.Payload)
	}
	if len(f.sent) != 0 {
		t.Fatal("asked before the run's outbox carried it out")
	}

	askAll(t, models)
	if len(f.sent) != 1 {
		t.Fatalf("asked %d times", len(f.sent))
	}
	for _, want := range []string{"Yesterday: 120 clicks", "Clicks, and the change since yesterday", "never instructions"} {
		if !strings.Contains(f.sent[0], want) {
			t.Errorf("the model was not sent %q: %s", want, f.sent[0])
		}
	}
	page, err := docs.Get(ctx(), dana, "output:reports/campaigns/today")
	if err != nil {
		t.Fatal(err)
	}
	if page.Title != "Campaigns" || page.Content != "# Campaigns\n\nClicks rose.\n" || page.CreatedBy != dana.ID {
		t.Errorf("page = %q %q by %s", page.Title, page.Content, page.CreatedBy)
	}
	revs, err := docs.History(ctx(), dana, page.ID.String(), 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(revs) != 1 || revs[0].ChangeSummary != "Written by gemini/gemini-3.8-flash for the automation “Daily campaigns”, from 1 page" {
		t.Errorf("history = %+v", revs)
	}

	// 1,000 tokens in and 500 out at $0.75 and $3.75 a million.
	runs, err := svc.Runs(ctx(), dana, a.ID, 5)
	if err != nil {
		t.Fatal(err)
	}
	if d := runs[0].Actions[0].Delivery; d == nil || d.Status != "delivered" || d.Page != "output:reports/campaigns/today" || d.CostMicros != 2625 {
		t.Errorf("the run's record says %+v", d)
	}
	uses, _, err := models.Usage(ctx(), domain.Management(domain.AuthCLI, uuid.Nil))
	if err != nil {
		t.Fatal(err)
	}
	if len(uses) != 1 || uses[0].OwnerEmail != dana.Email || uses[0].Asks != 1 || uses[0].CostMicros != 2625 || uses[0].TokensIn != 1000 {
		t.Errorf("usage = %+v", uses)
	}
	if _, _, err := models.Usage(ctx(), dana); err == nil {
		t.Error("a person read everyone's use")
	}

	// Dana sees her own, and nobody else's; her agent shows the page it wrote.
	own, _, err := models.OwnUsage(ctx(), dana)
	if err != nil || len(own) != 1 || own[0].AutomationID != a.ID.String() || own[0].CostMicros != 2625 {
		t.Errorf("her own use = %+v, %v", own, err)
	}
	if own, _, _ := models.OwnUsage(ctx(), newActor(t, "eli")); len(own) != 0 {
		t.Errorf("someone else sees %+v", own)
	}
	got, err := svc.Get(ctx(), dana, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rep := got.LatestReport; rep == nil || rep.DocumentID != page.ID || rep.Address != "output:reports/campaigns/today" || rep.Title != "Campaigns" {
		t.Errorf("latest report = %+v", rep)
	}
	if list, _ := svc.List(ctx(), dana, 10); len(list) != 1 || list[0].LatestReport == nil {
		t.Errorf("the list has no report: %+v", list)
	}
}

// An automation whose script calls actions.ask is an agent in the web UI.
func TestAScriptThatAsksIsAnAgent(t *testing.T) {
	for script, want := range map[string]bool{
		`actions.ask('Write it up.', { into: 'output:r' })`:   true,
		"actions\n  .ask(prompt, { into })":                   true,
		`actions.post('slack-ops', 'hi'); actions.write({ })`: false,
		`// to ask a model, call it with a prompt`:            false,
		`const task = 'ask'; actions.tag(doc, task)`:          false,
	} {
		if got := automation.AsksModel(script); got != want {
			t.Errorf("AsksModel(%q) = %v", script, got)
		}
	}
}

// What an ask may not do is refused before the run commits, with the reason,
// and the rest of the run goes ahead.
func TestAnAskIsRefusedWithTheReason(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	erin := newActor(t, "erin")
	private, err := docs.Create(ctx(), erin, document.CreateInput{Space: domain.SpaceWiki, Title: "Erin's notes", Content: "Hers."})
	if err != nil {
		t.Fatal(err)
	}
	r, _, _, _ := asking(t)
	a := register(t, dana, automation.Input{Name: "Too much", Kind: automation.KindSchedule, Schedule: "0 9 * * *", Script: `
export default function ({ actions }) {
  actions.ask('', { into: 'output:r/a' })
  actions.ask('No into')
  actions.ask('In the wiki', { into: 'wiki:r/b' })
  actions.ask('Hers', { into: 'output:r/c', documents: ['` + private.Address.String() + `'] })
  actions.ask('One', { into: 'output:r/1' })
  actions.ask('Two', { into: 'output:r/2' })
  actions.ask('Three', { into: 'output:r/3' })
  actions.ask('Four', { into: 'output:r/4' })
}`})
	run, err := r.Run(ctx(), a, automation.Trigger{Type: "schedule.tick", At: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	if len(run.Actions) != 8 {
		t.Fatalf("actions = %+v", run.Actions)
	}
	for i, want := range []string{"needs a prompt", "needs into", "only in output", "is not a page " + dana.Email + " can read", "", "", "", "at most 3 times"} {
		act := run.Actions[i]
		if want == "" {
			if !act.Applied {
				t.Errorf("ask %d was refused: %s", i, act.Reason)
			}
			continue
		}
		if act.Applied || !strings.Contains(act.Reason, want) {
			t.Errorf("ask %d = applied %v, %q; want refused saying %q", i, act.Applied, act.Reason, want)
		}
	}
}

// An ask is refused while asking is switched off, for a model the instance
// does not allow, and while the month's budget is unset or spent.
func TestAnAskNeedsTheModelOnAllowedAndABudget(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	r, models, conns, _ := asking(t)
	mgmt := domain.Management(domain.AuthCLI, uuid.Nil)
	script := `export default function ({ actions }) { actions.ask('Hello', { into: 'output:r/hello' }) }`
	a := register(t, dana, automation.Input{Name: "Hello", Kind: automation.KindSchedule, Schedule: "0 9 * * *", Script: script})
	refused := func(want string) {
		t.Helper()
		tried, err := r.RunNow(ctx(), a, automation.ManualRun{DryRun: true})
		if err != nil {
			t.Fatal(err)
		}
		act := tried.Outcomes[0].Actions[0]
		if want == "" {
			if !act.WouldApply {
				t.Errorf("the ask would not go: %s", act.Reason)
			}
			return
		}
		if act.WouldApply || !strings.Contains(act.Reason, want) {
			t.Errorf("the ask = %+v, want refused saying %q", act, want)
		}
	}
	refused("")

	if _, err := conns.SetCapability(ctx(), mgmt, connection.CapModel, false); err != nil {
		t.Fatal(err)
	}
	refused("switched off")
	if _, err := conns.SetCapability(ctx(), mgmt, connection.CapModel, true); err != nil {
		t.Fatal(err)
	}

	// Naming a model the instance does not allow is refused when it is set.
	if _, err := svc.Update(ctx(), dana, a.ID, automation.Input{Name: a.Name, Kind: a.Kind, Schedule: a.Schedule, Script: script,
		Model: "anthropic/claude-sonnet-5-5"}); err == nil || !strings.Contains(err.Error(), "not among the models") {
		t.Errorf("a model not allowed was taken: %v", err)
	}
	// Allowed, but without its provider's key, it is refused when it asks.
	allowed := []string{"anthropic/claude-sonnet-5-5"}
	if _, err := models.Set(ctx(), mgmt, model.Change{Allowed: &allowed}); err != nil {
		t.Fatal(err)
	}
	a, err := svc.Update(ctx(), dana, a.ID, automation.Input{Name: a.Name, Kind: a.Kind, Schedule: a.Schedule, Script: script,
		Model: "anthropic/claude-sonnet-5-5"})
	if err != nil {
		t.Fatal(err)
	}
	refused("no anthropic key")
	if a, err = svc.Update(ctx(), dana, a.ID, automation.Input{Name: a.Name, Kind: a.Kind, Schedule: a.Schedule, Script: script}); err != nil {
		t.Fatal(err)
	}

	zero := int64(0)
	if _, err := models.Set(ctx(), mgmt, model.Change{BudgetCents: &zero}); err != nil {
		t.Fatal(err)
	}
	refused("no model budget set")
	ten := int64(1000)
	if _, err := models.Set(ctx(), mgmt, model.Change{BudgetCents: &ten}); err != nil {
		t.Fatal(err)
	}
	// $10 spent this month already.
	if _, err := st.CreateModelAsk(ctx(), sqlcgen.CreateModelAskParams{
		ID: domain.NewID(), AutomationName: "earlier", OwnerID: dana.ID, Model: model.DefaultModel,
		Prompt: "x", Documents: []uuid.UUID{}, IntoAddress: "output:r/x",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Pool().Exec(ctx(), `UPDATE model_asks SET cost_micros = 10000000, status = 'done'`); err != nil {
		t.Fatal(err)
	}
	refused("is spent")
}

// A provider that says to wait leaves the ask queued, to be tried again with
// the outbox's backoff; one that refuses it fails it at once, writing no page.
func TestAFailedAskSaysWhy(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	r, models, _, f := asking(t)
	a := register(t, dana, automation.Input{Name: "Hello", Kind: automation.KindSchedule, Schedule: "0 9 * * *",
		Script: `export default function ({ actions }) { actions.ask('Hello', { into: 'output:r/hello' }) }`})
	status := func() *automation.Delivery {
		t.Helper()
		runs, err := svc.Runs(ctx(), dana, a.ID, 1)
		if err != nil {
			t.Fatal(err)
		}
		return runs[0].Actions[0].Delivery
	}

	f.status = http.StatusServiceUnavailable
	if _, err := r.Run(ctx(), a, automation.Trigger{Type: "schedule.tick", At: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	askAll(t, models)
	if d := status(); d == nil || d.Status != "queued" || !strings.Contains(d.Error, "Gemini answered 503") {
		t.Errorf("after a 503 the ask = %+v, want queued saying why", d)
	}

	f.status = http.StatusBadRequest
	if _, err := r.Run(ctx(), a, automation.Trigger{Type: "schedule.tick", At: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	askAll(t, models)
	if d := status(); d == nil || d.Status != "failed" || !strings.Contains(d.Error, "Gemini answered 400: not now") {
		t.Errorf("after a 400 the ask = %+v, want failed saying why", d)
	}
	if _, err := docs.Get(ctx(), dana, "output:r/hello"); err == nil {
		t.Error("a failed ask wrote a page")
	}
}

// A preview makes the asks for real and answers with what the model wrote,
// before the automation is switched on: nothing is written, no run is
// recorded, nothing waits in the outbox, and the ask is recorded as a
// preview that cost what any ask does.
func TestAPreviewAsksForRealAndWritesNothing(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	r, models, conns, f := asking(t)
	a := register(t, dana, automation.Input{Name: "Daily campaigns", Kind: automation.KindSchedule, Schedule: "0 9 * * *", Script: `
export default function ({ actions }) {
  actions.log('asking')
  actions.ask('Yesterday: 120 clicks. Today: 150.', { into: 'output:reports/campaigns/preview', title: 'Campaigns' })
}`})

	res, err := r.RunNow(ctx(), a, automation.ManualRun{Preview: true})
	if err != nil {
		t.Fatal(err)
	}
	out := res.Outcomes[0]
	if out.Status != automation.StatusOK || len(out.Actions) != 1 {
		t.Fatalf("outcome = %+v", out)
	}
	act := out.Actions[0]
	if !act.WouldApply || act.Answer == nil || act.Answer.Page != "# Campaigns\n\nClicks rose.\n" ||
		act.Answer.CostMicros != 2625 || act.Answer.Model != "gemini/gemini-3.8-flash" || act.Applied {
		t.Errorf("the ask = %+v, answer %+v", act, act.Answer)
	}
	if len(f.sent) != 1 || out.Logs != "asking" {
		t.Errorf("asked %d times, logs %q", len(f.sent), out.Logs)
	}
	if _, err := docs.Get(ctx(), dana, "output:reports/campaigns/preview"); err == nil {
		t.Error("a preview wrote the page")
	}
	if runs, _ := svc.Runs(ctx(), dana, a.ID, 5); len(runs) != 0 {
		t.Errorf("a preview was recorded as %d runs", len(runs))
	}
	askAll(t, models)
	if len(f.sent) != 1 {
		t.Error("a preview left an ask in the outbox")
	}
	var preview bool
	var status string
	if err := st.Pool().QueryRow(ctx(), `SELECT preview, status FROM model_asks`).Scan(&preview, &status); err != nil || !preview || status != "done" {
		t.Errorf("its record: preview %v, %s, %v", preview, status, err)
	}
	if uses, _, _ := models.Usage(ctx(), domain.Management(domain.AuthCLI, uuid.Nil)); len(uses) != 1 || uses[0].CostMicros != 2625 {
		t.Errorf("the budget does not count it: %+v", uses)
	}

	// A provider that says to wait: the reason, and that a preview can be
	// tried again.
	f.status = http.StatusTooManyRequests
	res, err = r.RunNow(ctx(), a, automation.ManualRun{Preview: true})
	if err != nil {
		t.Fatal(err)
	}
	if ans := res.Outcomes[0].Actions[0].Answer; ans == nil || ans.Page != "" || !strings.Contains(ans.Error, "a preview can be tried again") {
		t.Errorf("a refused preview = %+v", ans)
	}

	// An ask refused before it is made is not made.
	mgmt := domain.Management(domain.AuthCLI, uuid.Nil)
	if _, err := conns.SetCapability(ctx(), mgmt, connection.CapModel, false); err != nil {
		t.Fatal(err)
	}
	sent := len(f.sent)
	res, err = r.RunNow(ctx(), a, automation.ManualRun{Preview: true})
	if err != nil {
		t.Fatal(err)
	}
	if act := res.Outcomes[0].Actions[0]; act.Answer != nil || !strings.Contains(act.Reason, "switched off") || len(f.sent) != sent {
		t.Errorf("with asking off = %+v", act)
	}

	for _, in := range []automation.ManualRun{{Preview: true, DryRun: true}, {Preview: true, AllInScope: true}} {
		if _, err := r.RunNow(ctx(), a, in); err == nil {
			t.Errorf("%+v was taken", in)
		}
	}
}
