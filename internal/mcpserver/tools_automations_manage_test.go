package mcpserver_test

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/connection"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/model"
)

// Switching an automation from read to write meant deleting it and making it
// again, under a new id and without its history.
func TestAnAutomationIsChangedInPlaceAndTriedFirst(t *testing.T) {
	h := setup(t)
	session := h.connect(t, "sub-keeper", "keeper@acme.test")
	h.connect(t, "sub-j", "j@acme.test")
	actor := actorFor(t, h, "keeper@acme.test")
	offer := create(t, h, actor, "se/proposals", "Offer")
	create(t, h, actor, "se/proposals", "Pricing")

	var created struct {
		ID string `json:"id"`
	}
	structured(t, session, "create_automation", map[string]any{
		"name": "share se with j", "triggers": "document.created,document.updated", "scope_path": "se",
		"script": `export default function ({ actions }) { actions.share('j@acme.test', 'read') }`,
	}, &created)

	var changed struct {
		ID      string `json:"id"`
		Enabled bool   `json:"enabled"`
		Script  string `json:"script"`
		Scope   struct {
			Path string `json:"path"`
		} `json:"scope"`
	}
	structured(t, session, "update_automation", map[string]any{
		"automation": created.ID,
		"script":     `export default function ({ actions }) { actions.share('j@acme.test', 'write') }`,
	}, &changed)
	if changed.ID != created.ID || !strings.Contains(changed.Script, "'write'") || changed.Scope.Path != "se" || changed.Enabled {
		t.Errorf("after the change: %+v", changed)
	}

	var read struct {
		Script string `json:"script"`
	}
	structured(t, session, "get_automation", map[string]any{"automation": created.ID}, &read)
	if read.Script != changed.Script {
		t.Errorf("get_automation script = %q", read.Script)
	}

	type runs struct {
		DryRun bool `json:"dry_run"`
		Runs   []struct {
			Document string `json:"document"`
			Actions  []struct {
				Type       string `json:"type"`
				Permission string `json:"permission"`
				Applied    bool   `json:"applied"`
				WouldApply bool   `json:"would_apply"`
			} `json:"actions"`
		} `json:"runs"`
	}
	var dry runs
	structured(t, session, "run_automation", map[string]any{
		"automation": created.ID, "all_in_scope": true, "dry_run": true,
	}, &dry)
	if len(dry.Runs) != 2 {
		t.Fatalf("a dry run over se ran on %d documents, want 2", len(dry.Runs))
	}
	for _, r := range dry.Runs {
		if len(r.Actions) != 1 || !r.Actions[0].WouldApply || r.Actions[0].Applied || r.Actions[0].Permission != "write" {
			t.Errorf("dry run on %s: %+v", r.Document, r.Actions)
		}
	}
	grants, err := h.sharing.ListAccess(context.Background(), actor, offer.ID.String())
	if err != nil || len(grants) != 0 {
		t.Fatalf("the dry run shared something: %+v, %v", grants, err)
	}

	var real runs
	structured(t, session, "run_automation", map[string]any{
		"automation": created.ID, "document": offer.Address.String(),
	}, &real)
	if len(real.Runs) != 1 || len(real.Runs[0].Actions) != 1 || !real.Runs[0].Actions[0].Applied {
		t.Fatalf("a real run: %+v", real.Runs)
	}
	grants, _ = h.sharing.ListAccess(context.Background(), actor, offer.ID.String())
	if len(grants) != 1 || grants[0].Principal.Label != "j@acme.test" || grants[0].Permission != "write" {
		t.Errorf("after the run, offer is shared with %+v", grants)
	}

	var history struct {
		Runs []struct{} `json:"runs"`
	}
	structured(t, session, "automation_runs", map[string]any{"automation": created.ID}, &history)
	if len(history.Runs) != 1 {
		t.Errorf("%d runs in the history, want the one real run", len(history.Runs))
	}
}

// Catching up on what was already there, the way an agent does it: a dry run
// over the scope, then a real run on the documents where something would
// apply, and on no others.
func TestAnAgentCatchesUpOnWhatADryRunWouldChange(t *testing.T) {
	h := setup(t)
	session := h.connect(t, "sub-keeper", "keeper@acme.test")
	h.connect(t, "sub-j", "j@acme.test")
	actor := actorFor(t, h, "keeper@acme.test")
	offer := create(t, h, actor, "se/proposals", "Offer")
	create(t, h, actor, "se/proposals", "Pricing")
	terms := create(t, h, actor, "se", "Terms")

	var created struct {
		ID string `json:"id"`
	}
	structured(t, session, "create_automation", map[string]any{
		"name": "share se with j", "triggers": "document.created", "scope_path": "se",
		"script": `export default function ({ actions }) { actions.share('j@acme.test', 'read') }`,
	}, &created)
	// Offer is shared already, so a run there would change nothing.
	if text, isErr := call(t, session, "run_automation", map[string]any{
		"automation": created.ID, "document": offer.Address.String(),
	}); isErr {
		t.Fatalf("run on offer: %s", text)
	}

	type runs struct {
		Runs []struct {
			Document string `json:"document"`
			Actions  []struct {
				Applied    bool `json:"applied"`
				WouldApply bool `json:"would_apply"`
				Unchanged  bool `json:"unchanged"`
			} `json:"actions"`
		} `json:"runs"`
	}
	var dry runs
	structured(t, session, "run_automation", map[string]any{
		"automation": created.ID, "all_in_scope": true, "dry_run": true,
	}, &dry)
	var would []string
	for _, r := range dry.Runs {
		for _, act := range r.Actions {
			if act.WouldApply {
				would = append(would, r.Document)
				break
			}
		}
	}
	if len(dry.Runs) != 3 || len(would) != 2 {
		t.Fatalf("dry run over se: %d documents, %d it would change (%v), want 3 and 2", len(dry.Runs), len(would), would)
	}

	var real runs
	structured(t, session, "run_automation", map[string]any{
		"automation": created.ID, "documents": strings.Join(would, ", "),
	}, &real)
	if len(real.Runs) != 2 {
		t.Fatalf("the real run went over %d documents, want the 2 named", len(real.Runs))
	}
	for _, r := range real.Runs {
		if len(r.Actions) != 1 || !r.Actions[0].Applied {
			t.Errorf("real run on %s: %+v", r.Document, r.Actions)
		}
	}
	grants, err := h.sharing.ListAccess(context.Background(), actor, terms.ID.String())
	if err != nil || len(grants) != 1 {
		t.Errorf("terms after the catch-up: %+v, %v", grants, err)
	}

	var history struct {
		Runs []struct{} `json:"runs"`
	}
	structured(t, session, "automation_runs", map[string]any{"automation": created.ID}, &history)
	if len(history.Runs) != 3 {
		t.Errorf("%d runs in the history, want offer's and the two caught up", len(history.Runs))
	}

	// Named with a scope as well, it is refused, saying so.
	text, isErr := call(t, session, "run_automation", map[string]any{
		"automation": created.ID, "documents": would[0], "all_in_scope": true,
	})
	if !isErr || !strings.Contains(text, "only one of") {
		t.Errorf("documents with all_in_scope: %q", text)
	}
}

// An agent writing a script learns from list_connections what it may post to:
// nothing while connections are switched off; then each connection the
// instance's managers made and left on, with how to call it, and never its URL.
func TestAnAgentLearnsWhereAScriptMayPost(t *testing.T) {
	h := setup(t)
	session := h.connect(t, "sub-keeper", "keeper@acme.test")
	mgmt := domain.Management(domain.AuthCLI, uuid.Nil)
	if _, err := h.conns.Create(context.Background(), mgmt, connection.Input{
		Name: "slack-ops", Kind: connection.KindSlack, URL: "https://hooks.slack.com/services/T/B/secret-part",
		Description: "The #ops channel", Example: `"Deploy finished"`,
	}); err != nil {
		t.Fatal(err)
	}
	off := false
	if _, err := h.conns.Create(context.Background(), mgmt, connection.Input{
		Name: "quiet", URL: "https://example.com/hook", Enabled: &off,
	}); err != nil {
		t.Fatal(err)
	}

	type listed struct {
		Capabilities struct {
			Connections bool `json:"connections"`
		} `json:"capabilities"`
		Connections []struct {
			Name string `json:"name"`
			Host string `json:"host"`
			Call string `json:"call"`
		} `json:"connections"`
	}
	var before listed
	structured(t, session, "list_connections", map[string]any{}, &before)
	if before.Capabilities.Connections || len(before.Connections) != 0 {
		t.Fatalf("switched off, the agent was told %+v", before)
	}

	if _, err := h.conns.SetCapability(context.Background(), mgmt, connection.CapConnections, true); err != nil {
		t.Fatal(err)
	}
	text, isErr := call(t, session, "list_connections", map[string]any{})
	if isErr || strings.Contains(text, "secret-part") || !strings.Contains(text, `actions.post('slack-ops', "Deploy finished")`) {
		t.Fatalf("list_connections said: %s", text)
	}
	var after listed
	structured(t, session, "list_connections", map[string]any{}, &after)
	if !after.Capabilities.Connections || len(after.Connections) != 1 || after.Connections[0].Host != "hooks.slack.com" {
		t.Errorf("switched on, the agent was told %+v", after)
	}
}

// A post tried over MCP says what it would send: an object, a string or a
// list, each as the JSON it is. An object payload once failed the tool's own
// output schema, which took it for an array of bytes.
func TestAPostIsTriedOverMCPWithWhatItWouldSend(t *testing.T) {
	h := setup(t)
	session := h.connect(t, "sub-keeper", "keeper@acme.test")
	actor := actorFor(t, h, "keeper@acme.test")
	offer := create(t, h, actor, "se", "Offer")
	mgmt := domain.Management(domain.AuthCLI, uuid.Nil)
	if _, err := h.conns.SetCapability(context.Background(), mgmt, connection.CapConnections, true); err != nil {
		t.Fatal(err)
	}
	for _, c := range []connection.Input{
		{Name: "slack-ops", Kind: connection.KindSlack, URL: "https://hooks.slack.com/services/T/B/x"},
		{Name: "hook", Kind: connection.KindWebhook, URL: "https://example.com/hook"},
	} {
		if _, err := h.conns.Create(context.Background(), mgmt, c); err != nil {
			t.Fatal(err)
		}
	}

	var created struct {
		ID string `json:"id"`
	}
	structured(t, session, "create_automation", map[string]any{
		"name": "posts", "triggers": "document.created",
		"script": `export default function ({ doc, actions }) {
			actions.post('slack-ops', 'New: ' + doc.title)
			actions.post('hook', { title: doc.title, n: 2 })
			actions.post('hook', [1, 2])
		}`,
	}, &created)

	var dry struct {
		Runs []struct {
			Actions []struct {
				Type       string `json:"type"`
				Target     string `json:"target"`
				WouldApply bool   `json:"would_apply"`
				Payload    any    `json:"payload"`
			} `json:"actions"`
		} `json:"runs"`
	}
	structured(t, session, "run_automation", map[string]any{
		"automation": created.ID, "document": offer.Address.String(), "dry_run": true,
	}, &dry)
	acts := dry.Runs[0].Actions
	if len(acts) != 3 {
		t.Fatalf("actions = %+v", acts)
	}
	if p, _ := acts[0].Payload.(map[string]any); !acts[0].WouldApply || acts[0].Target != "slack-ops" || p["text"] != "New: Offer" {
		t.Errorf("the Slack post: %+v", acts[0])
	}
	if p, _ := acts[1].Payload.(map[string]any); p["title"] != "Offer" {
		t.Errorf("the object post: %+v", acts[1])
	}
	if p, _ := acts[2].Payload.([]any); len(p) != 2 {
		t.Errorf("the list post: %+v", acts[2])
	}
}

// What a run read, tried or recorded, comes back over MCP as JSON, as its
// output schema says: on 2026-11-05 a preview's reads failed validation,
// which took them for an array of bytes.
func TestWhatARunReadComesBackOverMCP(t *testing.T) {
	h := setup(t)
	session := h.connect(t, "sub-keeper", "keeper@acme.test")
	mgmt := domain.Management(domain.AuthCLI, uuid.Nil)
	if _, err := h.conns.SetCapability(context.Background(), mgmt, connection.CapConnections, true); err != nil {
		t.Fatal(err)
	}
	// A name that never resolves: the real run's read fails, and says so.
	if _, err := h.conns.Create(context.Background(), mgmt, connection.Input{
		Name: "ads", Kind: connection.KindHTTP, URL: "https://ads.example.invalid/v1",
	}); err != nil {
		t.Fatal(err)
	}
	var created struct {
		ID string `json:"id"`
	}
	structured(t, session, "create_automation", map[string]any{
		"name": "reads", "schedule": "0 9 * * *",
		"script": `export function inputs() { return { ads: source('ads', { path: '/stats' }) } }
export default function ({ inputs, actions }) { actions.log(inputs.ads.error || 'read') }`,
	}, &created)

	var dry struct {
		Runs []struct {
			Reads []map[string]any `json:"reads"`
		} `json:"runs"`
	}
	structured(t, session, "run_automation", map[string]any{"automation": created.ID, "dry_run": true}, &dry)
	if len(dry.Runs) != 1 || len(dry.Runs[0].Reads) != 1 || dry.Runs[0].Reads[0]["input"] != "ads" {
		t.Errorf("a dry run's reads = %+v", dry)
	}

	structured(t, session, "run_automation", map[string]any{"automation": created.ID}, &dry)
	var history struct {
		Runs []struct {
			Inputs []map[string]any `json:"inputs"`
		} `json:"runs"`
	}
	structured(t, session, "automation_runs", map[string]any{"automation": created.ID}, &history)
	if len(history.Runs) != 1 || len(history.Runs[0].Inputs) != 1 || history.Runs[0].Inputs[0]["input"] != "ads" ||
		history.Runs[0].Inputs[0]["error"] == nil {
		t.Errorf("a run's inputs = %+v", history)
	}
}

// An email tried over MCP says whom it would go to, and its subject and body,
// so an agent can show the person what it would send.
func TestAnEmailIsTriedOverMCPWithWhatItWouldSend(t *testing.T) {
	h := setup(t)
	session := h.connect(t, "sub-keeper", "keeper@acme.test")
	mgmt := domain.Management(domain.AuthCLI, uuid.Nil)
	if _, err := h.conns.SetCapability(context.Background(), mgmt, connection.CapEmail, true); err != nil {
		t.Fatal(err)
	}
	var created struct {
		ID string `json:"id"`
	}
	structured(t, session, "create_automation", map[string]any{
		"name": "weekly", "schedule": "0 9 * * 1",
		"script": `export default function ({ actions }) { actions.email('me', 'Weekly', 'Three pages changed.') }`,
	}, &created)

	var dry struct {
		Runs []struct {
			Actions []struct {
				Type       string `json:"type"`
				Subject    string `json:"subject"`
				Body       string `json:"body"`
				WouldApply bool   `json:"would_apply"`
				Payload    struct {
					To []string `json:"to"`
				} `json:"payload"`
			} `json:"actions"`
		} `json:"runs"`
	}
	structured(t, session, "run_automation", map[string]any{"automation": created.ID, "dry_run": true}, &dry)
	act := dry.Runs[0].Actions[0]
	if act.Type != "email" || !act.WouldApply || act.Subject != "Weekly" || act.Body != "Three pages changed." ||
		len(act.Payload.To) != 1 || act.Payload.To[0] != "keeper@acme.test" {
		t.Errorf("the email tried = %+v", act)
	}
}

// An agent learns which models an automation may ask, and that asking is off
// and has no budget until management says otherwise; an automation keeps its
// model through a change that does not name one.
func TestAnAgentLearnsWhichModelsToAsk(t *testing.T) {
	h := setup(t)
	session := h.connect(t, "sub-keeper", "keeper@acme.test")
	text, isErr := call(t, session, "list_models", map[string]any{})
	if isErr || !strings.Contains(text, "switched off") || !strings.Contains(text, "gemini/gemini-3.8-flash (the default): no key for it yet") ||
		!strings.Contains(text, "No model budget is set") {
		t.Errorf("list_models said: %s", text)
	}

	mgmt := domain.Management(domain.AuthCLI, uuid.Nil)
	if err := h.models.SetKey(context.Background(), mgmt, model.Gemini, "g-secret-key"); err != nil {
		t.Fatal(err)
	}
	budget := int64(2500)
	allowed := []string{"anthropic/claude-haiku-5-5"}
	if _, err := h.models.Set(context.Background(), mgmt, model.Change{BudgetCents: &budget, Allowed: &allowed}); err != nil {
		t.Fatal(err)
	}
	var listed struct {
		Models []struct {
			Model   string `json:"model"`
			Default bool   `json:"default"`
		} `json:"models"`
		LeftUSD float64 `json:"budget_left_usd"`
	}
	structured(t, session, "list_models", map[string]any{}, &listed)
	if len(listed.Models) != 2 || !listed.Models[0].Default || listed.Models[1].Model != "anthropic/claude-haiku-5-5" || listed.LeftUSD != 25 {
		t.Errorf("list_models = %+v", listed)
	}

	if text, isErr := call(t, session, "create_automation", map[string]any{
		"name": "report", "schedule": "0 9 * * *", "model": "openai/gpt-5.2",
		"script": `export default function () {}`,
	}); !isErr || !strings.Contains(text, "not among the models") {
		t.Errorf("a model not allowed was taken: %s", text)
	}
	var made struct {
		ID    string `json:"id"`
		Model string `json:"model"`
	}
	structured(t, session, "create_automation", map[string]any{
		"name": "report", "schedule": "0 9 * * *", "model": "anthropic/claude-haiku-5-5",
		"script": `export default function () {}`,
	}, &made)
	structured(t, session, "update_automation", map[string]any{
		"automation": made.ID, "schedule": "0 10 * * *",
	}, &made)
	if made.Model != "anthropic/claude-haiku-5-5" {
		t.Errorf("after a change the model is %q", made.Model)
	}
}

// A preview over MCP makes the asks for real and gives the agent the page the
// model wrote, to show the person before the automation is switched on; it
// writes none.
func TestAPreviewShowsTheAgentThePageTheModelWrote(t *testing.T) {
	h := setup(t)
	session := h.connect(t, "sub-keeper", "keeper@acme.test")
	mgmt := domain.Management(domain.AuthCLI, uuid.Nil)
	if err := h.models.SetKey(context.Background(), mgmt, model.Gemini, "g-secret-key"); err != nil {
		t.Fatal(err)
	}
	budget := int64(1000)
	if _, err := h.models.Set(context.Background(), mgmt, model.Change{BudgetCents: &budget}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.conns.SetCapability(context.Background(), mgmt, connection.CapModel, true); err != nil {
		t.Fatal(err)
	}
	var made struct {
		ID string `json:"id"`
	}
	structured(t, session, "create_automation", map[string]any{
		"name": "campaigns", "schedule": "0 9 * * *",
		"script": `export default function ({ actions }) { actions.ask('Clicks: 150.', { into: 'output:reports/today' }) }`,
	}, &made)

	text, isErr := call(t, session, "run_automation", map[string]any{"automation": made.ID, "preview": true})
	if isErr || !strings.Contains(text, "Preview: would apply 1 action") || !strings.Contains(text, "ask its model to write output:reports/today") ||
		!strings.Contains(text, "The page for output:reports/today (gemini/gemini-3.8-flash, 1000 tokens in and 500 out, $0.0026)") ||
		!strings.Contains(text, "# Campaigns") {
		t.Errorf("run_automation preview said: %s", text)
	}
	var out struct {
		Preview bool `json:"preview"`
		Runs    []struct {
			Actions []struct {
				Answer struct {
					Page string `json:"page"`
				} `json:"answer"`
			} `json:"actions"`
		} `json:"runs"`
	}
	structured(t, session, "run_automation", map[string]any{"automation": made.ID, "preview": true}, &out)
	if !out.Preview || len(out.Runs) != 1 || out.Runs[0].Actions[0].Answer.Page != "# Campaigns\n\nClicks rose.\n" {
		t.Errorf("structured = %+v", out)
	}
	if text, _ := call(t, session, "get_document", map[string]any{"document": "output:reports/today"}); !strings.Contains(text, "not") {
		t.Errorf("a preview wrote the page: %s", text)
	}
}
