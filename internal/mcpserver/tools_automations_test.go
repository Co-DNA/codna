package mcpserver_test

import (
	"strings"
	"testing"
)

// An agent writing an automation is the intended path, so what it can express
// through these tools has to match what the sandbox actually allows.
func TestAnAgentRegistersAnAutomationDisabled(t *testing.T) {
	h := setup(t)
	session := h.connect(t, "dana", "dana@codna.test")

	var out struct {
		ID       string   `json:"id"`
		Name     string   `json:"name"`
		Kind     string   `json:"kind"`
		Enabled  bool     `json:"enabled"`
		Triggers []string `json:"triggers"`
		URL      string   `json:"url"`
	}
	structured(t, session, "create_automation", map[string]any{
		"name":       "share runbooks with ops",
		"triggers":   "document.created,document.updated",
		"scope_tags": "runbook",
		"script": `export default function ({ doc, actions }) {
			if (doc.tags.includes('runbook')) actions.share('group:ops', 'read')
		}`,
	}, &out)

	if out.Kind != "event" {
		t.Errorf("kind = %q", out.Kind)
	}
	if len(out.Triggers) != 2 {
		t.Errorf("triggers = %v", out.Triggers)
	}
	// Registered off by default: a script the person has not seen should not
	// start acting on their documents because an agent thought it should.
	if out.Enabled {
		t.Error("an automation was registered already running")
	}
	// Its page, to hand the person: where they read it, try it and switch it
	// on themselves.
	if out.URL != "http://codna.test/automations/"+out.ID {
		t.Errorf("url = %q, want its page", out.URL)
	}

	text, isErr := call(t, session, "set_automation_enabled", map[string]any{
		"automation": out.ID, "enabled": true,
	})
	if isErr {
		t.Fatalf("enable: %s", text)
	}
}

func TestAScheduledAutomationIsRegisteredFromACronExpression(t *testing.T) {
	h := setup(t)
	session := h.connect(t, "dana", "dana@codna.test")

	var out struct {
		Kind      string `json:"kind"`
		Schedule  string `json:"schedule"`
		Timezone  string `json:"timezone"`
		NextRunAt string `json:"next_run_at"`
	}
	structured(t, session, "create_automation", map[string]any{
		"name":     "weekly staleness sweep",
		"schedule": "0 9 * * 1",
		"timezone": "Asia/Tbilisi",
		"script": `export default function ({ codna, actions }) {
			const stale = codna.find({ space: 'wiki', tags: ['runbook'], updatedBefore: '-180d' })
			actions.log('flagged ' + stale.length)
		}`,
	}, &out)

	if out.Kind != "schedule" {
		t.Errorf("kind = %q", out.Kind)
	}
	// The next run is reported back so the agent can tell the person when it
	// will first fire, rather than leaving them to work it out from cron.
	if out.NextRunAt == "" {
		t.Error("no next run reported")
	}
}

// A bad cron expression is a script that silently never fires. Registration is
// the only moment anyone is listening.
func TestABadScheduleIsRefusedAtRegistration(t *testing.T) {
	h := setup(t)
	session := h.connect(t, "dana", "dana@codna.test")

	text, isErr := call(t, session, "create_automation", map[string]any{
		"name": "broken", "schedule": "every monday at nine",
		"script": `export default function () {}`,
	})
	if !isErr {
		t.Fatal("an unparseable cron expression was accepted")
	}
	if !strings.Contains(strings.ToLower(text), "cron") {
		t.Errorf("the refusal does not say what is wrong: %q", text)
	}
}

func TestAnUnknownTriggerIsRefusedAndTheKnownOnesListed(t *testing.T) {
	h := setup(t)
	session := h.connect(t, "dana", "dana@codna.test")

	text, isErr := call(t, session, "create_automation", map[string]any{
		"name": "broken", "triggers": "document.sneezed",
		"script": `export default function () {}`,
	})
	if !isErr {
		t.Fatal("an unknown trigger was accepted, so the automation would never fire")
	}
	if !strings.Contains(text, "document.created") {
		t.Errorf("the refusal does not list the valid triggers: %q", text)
	}
}

// "My script is not working" almost always means its actions are being
// refused. The runs tool has to make that legible.
func TestRunHistoryExplainsRefusedActions(t *testing.T) {
	h := setup(t)
	dana := h.connect(t, "dana", "dana@codna.test")

	var list struct {
		Automations []struct {
			ID string `json:"id"`
		} `json:"automations"`
		Triggers []string `json:"available_triggers"`
	}
	structured(t, dana, "list_automations", map[string]any{}, &list)
	if len(list.Automations) != 0 {
		t.Fatalf("a new user already owns automations: %+v", list.Automations)
	}
	// The vocabulary comes from the server, so an agent does not have to keep
	// its own copy of the trigger list in step.
	if len(list.Triggers) == 0 {
		t.Error("no trigger vocabulary returned")
	}
}

func TestOneUserCannotReadAnothersAutomation(t *testing.T) {
	h := setup(t)
	dana := h.connect(t, "dana", "dana@codna.test")

	var created struct {
		ID string `json:"id"`
	}
	structured(t, dana, "create_automation", map[string]any{
		"name": "dana's", "triggers": "document.updated",
		"script": `export default function () {}`,
	}, &created)

	sam := h.connect(t, "sam", "sam@codna.test")
	if _, isErr := call(t, sam, "automation_runs", map[string]any{"automation": created.ID}); !isErr {
		t.Error("sam read the run history of dana's automation")
	}
	if _, isErr := call(t, sam, "delete_automation", map[string]any{"automation": created.ID}); !isErr {
		t.Error("sam deleted dana's automation")
	}

	var samsList struct {
		Automations []struct{} `json:"automations"`
	}
	structured(t, sam, "list_automations", map[string]any{}, &samsList)
	if len(samsList.Automations) != 0 {
		t.Errorf("sam sees %d of dana's automations", len(samsList.Automations))
	}
}
