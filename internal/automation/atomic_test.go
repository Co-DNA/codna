package automation_test

import (
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/automation"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/sharing"
)

// A run's actions happen together or not at all. A script whose last action
// failed must not leave the first ones behind for someone to find later.
func TestAFailingActionUndoesTheRestOfItsRun(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	sam := newActor(t, "sam")
	doc := newDoc(t, dana, "Pricing")

	// The link's target does not exist, which only proposing it finds out.
	a := register(t, dana, automation.Input{
		Script: `export default function ({ actions }) {
			actions.share('sam@codna.test', 'read')
			actions.addTag('shared')
			actions.suggestLink('wiki:nowhere/no-such-page', 'cites it')
		}`,
	})
	run, err := runner.Run(ctx(), a, automation.Trigger{Type: "document.updated", Document: &doc, Actor: &dana})
	if err != nil {
		t.Fatalf("run: %v", err)
	}

	if run.Status != automation.StatusFailed {
		t.Errorf("status = %s, want failed", run.Status)
	}
	if !strings.Contains(run.Error, "nothing this run proposed was applied") {
		t.Errorf("error = %q", run.Error)
	}
	for _, act := range run.Actions {
		if act.Applied {
			t.Errorf("%s is recorded as applied", act.Type)
		}
	}
	if _, err := docs.Get(ctx(), sam, doc.ID.String()); err == nil {
		t.Error("the share stayed although a later action failed")
	}
	if got, _ := docs.Get(ctx(), dana, doc.ID.String()); len(got.Tags) != 0 {
		t.Errorf("the tag stayed although a later action failed: %v", got.Tags)
	}
}

// Each action sees what the ones before it did: two tags both stay, and a
// notification to someone just shared with reaches them.
func TestActionsInOneRunBuildOnEachOther(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	sam := newActor(t, "sam")
	doc := newDoc(t, dana, "Release Plan")

	a := register(t, dana, automation.Input{
		Script: `export default function ({ actions }) {
			actions.addTag('release')
			actions.addTag('q4')
			actions.share('sam@codna.test', 'read')
			actions.notify('sam@codna.test', 'the release plan is yours to read')
		}`,
	})
	run, err := runner.Run(ctx(), a, automation.Trigger{Type: "document.updated", Document: &doc, Actor: &dana})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if run.Status != automation.StatusOK {
		t.Fatalf("status = %s (%s), actions %+v", run.Status, run.Error, run.Actions)
	}

	got, err := docs.Get(ctx(), dana, doc.ID.String())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got.Tags, ",") != "release,q4" {
		t.Errorf("tags = %v, want both", got.Tags)
	}
	// Not the share's own notification: the automation's, about the page.
	if got := notified(t, sam); len(got) != 1 || got[0]["subject_address"] != doc.Address.String() {
		t.Errorf("sam was notified %v: the notification did not see the share made just before it", got)
	}
}

// Naming someone who is not there is the script's mistake, not a failure:
// that action is refused, and the rest of the run goes ahead.
func TestAnActionForSomeoneWhoIsNotThereIsRefusedNotFailed(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	sam := newActor(t, "sam")
	doc := newDoc(t, dana, "Roadmap")

	a := register(t, dana, automation.Input{
		Script: `export default function ({ actions }) {
			actions.share('nobody@nowhere.test', 'read')
			actions.share('sam@codna.test', 'read')
		}`,
	})
	run, err := runner.Run(ctx(), a, automation.Trigger{Type: "document.updated", Document: &doc, Actor: &dana})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if run.Status != automation.StatusOK {
		t.Fatalf("status = %s (%s)", run.Status, run.Error)
	}
	if run.Actions[0].Applied || run.Actions[0].Reason == "" {
		t.Errorf("the share with nobody = %+v, want refused with a reason", run.Actions[0])
	}
	if _, err := docs.Get(ctx(), sam, doc.ID.String()); err != nil {
		t.Errorf("the share with sam did not go ahead: %v", err)
	}
}

// Sharing with someone who already has access is not a failure: what the
// script wanted is so. Otherwise a script that shares on every update would
// fail every time after the first, and be switched off for it.
func TestSharingWithSomeoneWhoHasAccessIsNotAFailure(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	newActor(t, "sam")
	doc := newDoc(t, dana, "Handbook")
	if _, err := shares.Share(ctx(), dana, sharing.ShareRequest{
		DocumentRefs: []string{doc.ID.String()}, Recipient: "sam@codna.test",
		Permission: domain.PermissionRead,
	}); err != nil {
		t.Fatal(err)
	}

	a := register(t, dana, automation.Input{
		Script: `export default function ({ actions }) {
			actions.share('sam@codna.test', 'read')
			actions.addTag('handbook')
		}`,
	})
	run, err := runner.Run(ctx(), a, automation.Trigger{Type: "document.updated", Document: &doc, Actor: &dana})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if run.Status != automation.StatusOK {
		t.Errorf("status = %s (%s)", run.Status, run.Error)
	}
	if got, _ := docs.Get(ctx(), dana, doc.ID.String()); strings.Join(got.Tags, ",") != "handbook" {
		t.Errorf("tags = %v: the run was undone", got.Tags)
	}
}
