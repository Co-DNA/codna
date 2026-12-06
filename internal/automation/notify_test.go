package automation_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/automation"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// notified is what automations have told this person, as their inbox reads it.
func notified(t *testing.T, who domain.Actor) []map[string]any {
	t.Helper()
	ns, err := st.ListNotifications(ctx(), sqlcgen.ListNotificationsParams{RecipientID: who.ID, RowLimit: 50})
	if err != nil {
		t.Fatal(err)
	}
	var out []map[string]any
	for _, n := range ns {
		if n.Type != "automation.message" {
			continue
		}
		var p map[string]any
		if err := json.Unmarshal(n.Payload, &p); err != nil {
			t.Fatal(err)
		}
		out = append(out, p)
	}
	return out
}

// A notification about a document reaches only those who can read it, and
// says which page it is about, so the inbox links to it. To nobody who can,
// it is refused, and the run's other actions go ahead.
func TestANotificationAboutADocumentReachesOnlyThoseWhoCanReadIt(t *testing.T) {
	reset(t)
	dana, sam, erin := newActor(t, "dana"), newActor(t, "sam"), newActor(t, "erin")
	group(t, "ops", dana, sam, erin)
	private := newDoc(t, dana, "Salary review")
	share(t, dana, private, sam.Email, domain.PermissionRead)
	a := register(t, dana, automation.Input{Script: `export default function ({ doc, actions }) {
		actions.notify('group:ops', doc.title + ' changed')
		actions.notify('` + erin.Email + `', 'For you')
		actions.addTag('reviewed')
	}`})

	run := fire(t, a, &private, dana)
	if run.Status != automation.StatusOK {
		t.Fatalf("status = %s (%s), actions %+v", run.Status, run.Error, run.Actions)
	}
	if !run.Actions[0].Applied {
		t.Errorf("to ops about a page two of them can read: %+v", run.Actions[0])
	}
	for _, who := range []domain.Actor{dana, sam} {
		got := notified(t, who)
		if len(got) != 1 || got[0]["subject_address"] != private.Address.String() || got[0]["subject_title"] != "Salary review" {
			t.Errorf("%s was notified %v, want once, about %s", who.Email, got, private.Address)
		}
	}
	if got := notified(t, erin); len(got) != 0 {
		t.Errorf("erin, who cannot read it, was notified %v", got)
	}
	want := "nobody " + erin.Email + " names can read " + private.Address.String()
	if act := run.Actions[1]; act.Applied || act.Reason != want {
		t.Errorf("to erin alone: %+v, want refused with %q", act, want)
	}
	if !run.Actions[2].Applied {
		t.Errorf("the tag after a refused notification: %+v", run.Actions[2])
	}
}

// notify('me') reaches the owner with or without a document. One the script
// names is what the notification is about; one its owner cannot see is
// refused.
func TestANotificationIsAboutTheDocumentItNames(t *testing.T) {
	reset(t)
	dana, sam := newActor(t, "dana"), newActor(t, "sam")
	plan := newDoc(t, dana, "Release plan")
	notes := newDoc(t, sam, "Sams notes")
	a := register(t, dana, automation.Input{Kind: automation.KindSchedule, Schedule: "0 9 * * 1",
		Script: `export default function ({ actions }) {
			actions.notify('me', 'Weekly reminder')
			actions.notify('me', 'Read this', { document: '` + plan.Address.String() + `' })
			actions.notify('me', 'And this', { document: '` + notes.Address.String() + `' })
		}`})

	run, err := runner.Run(ctx(), a, scheduled())
	if err != nil {
		t.Fatal(err)
	}
	if !run.Actions[0].Applied || !run.Actions[1].Applied {
		t.Errorf("to the owner: %+v", run.Actions)
	}
	if act := run.Actions[2]; act.Applied || !strings.Contains(act.Reason, "visible to the automation's owner") {
		t.Errorf("about a page dana cannot see: %+v", act)
	}
	about := map[string]any{}
	for _, n := range notified(t, dana) {
		about[n["message"].(string)] = n["subject_address"]
	}
	if len(about) != 2 || about["Weekly reminder"] != "" || about["Read this"] != plan.Address.String() {
		t.Errorf("dana was notified %v, want the reminder about nothing and the other about %s", about, plan.Address)
	}
}

// A notification to those the run shares with first is not refused: the
// share is made before it is sent. A dry run says so too.
func TestANotificationAfterAShareInTheSameRunIsNotRefused(t *testing.T) {
	reset(t)
	dana, erin := newActor(t, "dana"), newActor(t, "erin")
	group(t, "ops", erin)
	doc := newDoc(t, dana, "Runbook")
	a := register(t, dana, automation.Input{Script: `export default function ({ actions }) {
		actions.notify('group:ops', 'Before the share')
		actions.share('group:ops', 'read')
		actions.notify('group:ops', 'After the share')
	}`})

	res, err := runner.RunNow(ctx(), a, automation.ManualRun{Document: doc.ID.String(), DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	acts := res.Outcomes[0].Actions
	if acts[0].WouldApply || !strings.Contains(acts[0].Reason, "can read") || !acts[1].WouldApply || !acts[2].WouldApply {
		t.Errorf("dry run = %+v", acts)
	}

	run := fire(t, a, &doc, dana)
	if run.Status != automation.StatusOK || run.Actions[0].Applied || !run.Actions[1].Applied || !run.Actions[2].Applied {
		t.Fatalf("run = %s (%s), actions %+v", run.Status, run.Error, run.Actions)
	}
	if got := notified(t, erin); len(got) != 1 || got[0]["message"] != "After the share" {
		t.Errorf("erin was notified %v, want only after the share", got)
	}

	// Everyone has no member rows, and a share with it lets each person read.
	other := newDoc(t, dana, "Handbook")
	b := register(t, dana, automation.Input{Script: `export default function ({ actions }) {
		actions.share('everyone', 'read')
		actions.notify('` + erin.Email + `', 'Read the handbook')
	}`})
	res, err = runner.RunNow(ctx(), b, automation.ManualRun{Document: other.ID.String(), DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if acts := res.Outcomes[0].Actions; !acts[0].WouldApply || !acts[1].WouldApply {
		t.Errorf("after a share with everyone, dry run = %+v", acts)
	}
}
