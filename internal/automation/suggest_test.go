package automation_test

import (
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/automation"
	"github.com/Co-DNA/codna/internal/suggest"
)

/* ------------------------------------------ suggested changes (adr/0035) -- */

// A script suggests a change to a page; it waits for the page's editors,
// named with the automation, and accepting it says so in the page's history.
func TestAScriptSuggestsAChangeAndAPersonAcceptsIt(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	doc := newDoc(t, dana, "Welcome series")
	a := register(t, dana, automation.Input{Name: "campaign-numbers", Script: `export default function ({ actions }) {
		actions.suggestEdit('wiki:welcome-series', [{ op: 'append', text: '\nNovember: 4,120 orders.\n' }], 'November added from the daily reports')
	}`})

	run := fire(t, a, &doc, dana)
	if run.Status != automation.StatusOK || len(run.Actions) != 1 || !run.Actions[0].Applied {
		t.Fatalf("run: %+v", run)
	}
	if !strings.Contains(string(run.Actions[0].Payload), "+November: 4,120 orders.") {
		t.Errorf("its record should hold the diff: %s", run.Actions[0].Payload)
	}

	sugg := suggest.New(st, docs)
	waiting, err := sugg.PendingEdits(ctx(), dana, 10)
	if err != nil || len(waiting) != 1 {
		t.Fatalf("waiting: %v %+v", err, waiting)
	}
	sg := waiting[0]
	if sg.Via != "automation:campaign-numbers" || sg.Who() != "dana (automation campaign-numbers)" {
		t.Errorf("suggested via %q by %q", sg.Via, sg.Who())
	}
	_, after, err := sugg.AcceptEdit(ctx(), dana, sg.ID)
	if err != nil {
		t.Fatalf("accept: %v", err)
	}
	if !strings.Contains(after.Content, "November: 4,120 orders.") {
		t.Errorf("accepted page: %q", after.Content)
	}
	history, _ := docs.History(ctx(), dana, doc.ID.String(), 1, 0)
	if len(history) != 1 || !strings.Contains(history[0].ChangeSummary, "(automation campaign-numbers)") {
		t.Errorf("history: %+v", history)
	}

	// The same change again is not a second suggestion: it was accepted.
	run = fire(t, a, &doc, dana)
	if len(run.Actions) != 1 || !run.Actions[0].Unchanged {
		t.Errorf("suggested again: %+v", run.Actions)
	}
}

// A suggestion that cannot be made is refused before anything is applied,
// with the reason, and the run's other actions go ahead.
func TestAScriptsSuggestionIsRefusedWithItsReasonAndTheRestApplies(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	doc := newDoc(t, dana, "Welcome series")
	a := register(t, dana, automation.Input{Script: `export default function ({ actions, doc }) {
		actions.suggestEdit(doc, [{ op: 'replace', old: 'no such text', new: 'x' }], 'tidy')
		actions.suggestEdit(doc, [{ op: 'append', text: 'x' }], '')
		actions.suggestEdit(doc, [{ op: 'replace', old: 'Welcome', new: 'Welcome' }], 'nothing')
		actions.suggestEdit('wiki:nowhere', [{ op: 'append', text: 'x' }], 'lost')
		actions.addTag('reviewed')
	}`})

	run := fire(t, a, &doc, dana)
	if run.Status != automation.StatusOK || len(run.Actions) != 5 {
		t.Fatalf("run: %+v", run)
	}
	for i, want := range []string{"does not apply", "say why", "changes nothing", "no document"} {
		if run.Actions[i].Applied || !strings.Contains(run.Actions[i].Reason, want) {
			t.Errorf("suggestion %d: %+v, want refused with %q", i, run.Actions[i], want)
		}
	}
	if !run.Actions[4].Applied {
		t.Errorf("the tag should still apply: %+v", run.Actions[4])
	}
}

// A dry run shows the diff a suggestion would make and suggests nothing; a
// run suggests at most MaxSuggestionsPerRun changes.
func TestADryRunShowsTheSuggestedDiffAndARunSuggestsAtMostTen(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	doc := newDoc(t, dana, "Welcome series")
	a := register(t, dana, automation.Input{Script: `export default function ({ actions, doc }) {
		for (let i = 0; i < 11; i++) actions.suggestEdit(doc, [{ op: 'append', text: 'line ' + i }], 'line ' + i)
	}`})

	res, err := runner.RunNow(ctx(), a, automation.ManualRun{DryRun: true, Document: doc.ID.String()})
	if err != nil || len(res.Outcomes) != 1 {
		t.Fatalf("dry run: %v %+v", err, res)
	}
	acts := res.Outcomes[0].Actions
	if len(acts) != 11 || !acts[0].WouldApply || !strings.Contains(string(acts[0].Payload), "+line 0") {
		t.Fatalf("dry run actions: %+v", acts)
	}
	if acts[10].WouldApply || !strings.Contains(acts[10].Reason, "at most 10") {
		t.Errorf("the eleventh: %+v", acts[10])
	}
	if waiting, _ := suggest.New(st, docs).PendingEdits(ctx(), dana, 20); len(waiting) != 0 {
		t.Errorf("a dry run suggested %d", len(waiting))
	}
}
