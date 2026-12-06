package automation_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/automation"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/sharing"
)

const shareWithSam = `export default function ({ doc, actions }) {
	actions.share('sam@codna.test', 'write')
	actions.log('would share ' + doc.address)
}`

func inFolder(t *testing.T, a domain.Actor, path, title string) document.Document {
	t.Helper()
	d, err := docs.Create(ctx(), a, document.CreateInput{
		Space: domain.SpaceWiki, Path: path, Title: title, Content: "# " + title + "\n",
	})
	if err != nil {
		t.Fatalf("create %s/%s: %v", path, title, err)
	}
	return d
}

// A dry run is how a person sees what a script will do before it does it:
// it runs and checks, and changes and records nothing.
func TestADryRunChangesNothing(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	sam := newActor(t, "sam")
	doc := inFolder(t, dana, "se", "Offer")

	a := register(t, dana, automation.Input{Script: shareWithSam})
	if _, err := svc.SetEnabled(ctx(), dana, a.ID, false); err != nil {
		t.Fatal(err)
	}
	a, _ = svc.Get(ctx(), dana, a.ID)

	result, err := runner.RunNow(ctx(), a, automation.ManualRun{Document: doc.Address.String(), DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Outcomes) != 1 {
		t.Fatalf("outcomes = %+v", result.Outcomes)
	}
	o := result.Outcomes[0]
	if o.Status != automation.StatusOK || len(o.Actions) != 1 || !o.Actions[0].WouldApply || o.Actions[0].Applied {
		t.Errorf("dry run = %+v", o)
	}
	if !strings.Contains(o.Logs, "wiki:se/offer") {
		t.Errorf("the script was not told its document: logs %q", o.Logs)
	}
	if _, err := docs.Get(ctx(), sam, doc.ID.String()); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("a dry run shared the document: %v", err)
	}
	if runs, _ := svc.Runs(ctx(), dana, a.ID, 10); len(runs) != 0 {
		t.Errorf("a dry run was recorded: %+v", runs)
	}

	t.Run("and says what would be refused", func(t *testing.T) {
		notTheirs := inFolder(t, sam, "se", "Sams Page")
		share(t, sam, notTheirs, "dana@codna.test", domain.PermissionRead)
		result, err := runner.RunNow(ctx(), a, automation.ManualRun{Document: notTheirs.ID.String(), DryRun: true})
		if err != nil {
			t.Fatal(err)
		}
		if act := result.Outcomes[0].Actions[0]; act.WouldApply || act.Reason == "" {
			t.Errorf("sharing a page dana cannot share would apply: %+v", act)
		}
	})
}

// An automation acts on what happens after it is enabled. Running it over
// its scope does what it would have done to what was already there.
func TestRunningOverTheScopeReachesWhatWasAlreadyThere(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	sam := newActor(t, "sam")
	for i := range 3 {
		inFolder(t, dana, "se/proposals", fmt.Sprintf("Proposal %d", i))
	}
	outside := inFolder(t, dana, "se-old", "Old")

	a := register(t, dana, automation.Input{
		Scope: automation.Scope{PathPrefix: "se"}, Script: shareWithSam,
	})

	first, err := runner.RunNow(ctx(), a, automation.ManualRun{AllInScope: true, Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Outcomes) != 2 || !first.More || first.NextOffset != 2 {
		t.Fatalf("first page: %d runs, more %v, next %d", len(first.Outcomes), first.More, first.NextOffset)
	}
	rest, err := runner.RunNow(ctx(), a, automation.ManualRun{AllInScope: true, Limit: 2, Offset: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(rest.Outcomes) != 1 || rest.More {
		t.Fatalf("last page: %d runs, more %v", len(rest.Outcomes), rest.More)
	}
	for _, o := range append(first.Outcomes, rest.Outcomes...) {
		if o.Status != automation.StatusOK || len(o.Actions) != 1 || !o.Actions[0].Applied {
			t.Errorf("run on %s: %+v", o.Document.Address, o)
		}
		if _, err := docs.Get(ctx(), sam, o.Document.ID.String()); err != nil {
			t.Errorf("sam cannot read %s: %v", o.Document.Address, err)
		}
	}
	if _, err := docs.Get(ctx(), sam, outside.ID.String()); err == nil {
		t.Error("a page outside the scope was shared")
	}
	if runs, _ := svc.Runs(ctx(), dana, a.ID, 10); len(runs) != 3 {
		t.Errorf("%d runs recorded, want 3", len(runs))
	}
}

// What a dry run over the scope said it would change is run for real on
// exactly those pages: not on others the scope has gained since, and once on
// a page named twice.
func TestARunOnChosenDocumentsRunsOnThoseAlone(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	sam := newActor(t, "sam")
	chosen := inFolder(t, dana, "se", "Chosen")
	other := inFolder(t, dana, "se", "Other")
	a := register(t, dana, automation.Input{Scope: automation.Scope{PathPrefix: "se"}, Script: shareWithSam})

	result, err := runner.RunNow(ctx(), a, automation.ManualRun{
		Documents: []string{chosen.Address.String(), chosen.ID.String()},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Outcomes) != 1 || result.Outcomes[0].Document.ID != chosen.ID || !result.Outcomes[0].Actions[0].Applied {
		t.Fatalf("outcomes = %+v", result.Outcomes)
	}
	if _, err := docs.Get(ctx(), sam, chosen.ID.String()); err != nil {
		t.Errorf("the chosen page was not shared: %v", err)
	}
	if _, err := docs.Get(ctx(), sam, other.ID.String()); err == nil {
		t.Error("a page that was not chosen was shared")
	}
	if runs, _ := svc.Runs(ctx(), dana, a.ID, 10); len(runs) != 1 {
		t.Errorf("%d runs recorded, want 1", len(runs))
	}
}

func TestAManualRunSaysWhatItNeeds(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	doc := inFolder(t, dana, "se", "Offer")
	event := register(t, dana, automation.Input{Script: shareWithSam})
	tick := register(t, dana, automation.Input{
		Kind: automation.KindSchedule, Schedule: "0 9 * * 1",
		Script: `export default function ({ event, actions }) { actions.log(event.type) }`,
	})

	cases := []struct {
		name string
		a    automation.Automation
		in   automation.ManualRun
		want string
	}{
		{"an event automation needs something to run on", event, automation.ManualRun{}, "say what to run it on"},
		{"not a document and a scope", event, automation.ManualRun{Document: doc.ID.String(), AllInScope: true}, "only one of"},
		{"not documents and a scope", event, automation.ManualRun{Documents: []string{doc.ID.String()}, AllInScope: true}, "only one of"},
		{"documents that are there", event, automation.ManualRun{Documents: []string{doc.ID.String(), "wiki:se/gone"}}, "not there any more"},
		{"only a trigger it listens for", event, automation.ManualRun{Document: doc.ID.String(), Event: "access.granted"}, "not one of"},
		{"a schedule has no document", tick, automation.ManualRun{Document: doc.ID.String()}, "without a document"},
		{"nor documents", tick, automation.ManualRun{Documents: []string{doc.ID.String()}}, "without a document"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := runner.RunNow(ctx(), c.a, c.in)
			if !errors.Is(err, domain.ErrInvalid) || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v, want one saying %q", err, c.want)
			}
		})
	}

	t.Run("a scheduled automation runs as a tick", func(t *testing.T) {
		result, err := runner.RunNow(ctx(), tick, automation.ManualRun{})
		if err != nil {
			t.Fatal(err)
		}
		if len(result.Outcomes) != 1 || result.Outcomes[0].Logs != "schedule.tick" || result.Outcomes[0].Document != nil {
			t.Errorf("tick = %+v", result.Outcomes)
		}
	})
}

func share(t *testing.T, owner domain.Actor, doc document.Document, recipient string, permission domain.Permission) {
	t.Helper()
	if _, err := shares.Share(ctx(), owner, sharing.ShareRequest{
		DocumentRefs: []string{doc.ID.String()}, Recipient: recipient, Permission: permission,
	}); err != nil {
		t.Fatalf("share: %v", err)
	}
}

// A dry run told "would apply" for a share the person already had. What a
// real run would find already so, a dry run says is unchanged.
func TestADryRunSaysWhatIsAlreadySo(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	newActor(t, "sam")
	doc := newDoc(t, dana, "Offer", "proposal")
	share(t, dana, doc, "sam@codna.test", domain.PermissionWrite)

	a := register(t, dana, automation.Input{Script: `export default function ({ actions }) {
		actions.share('sam@codna.test', 'read')
		actions.addTag('proposal')
		actions.addTag('new-tag')
	}`})
	result, err := runner.RunNow(ctx(), a, automation.ManualRun{Document: doc.ID.String(), DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	acts := result.Outcomes[0].Actions
	if len(acts) != 3 {
		t.Fatalf("actions = %+v", acts)
	}
	if !acts[0].Unchanged || acts[0].WouldApply || acts[0].Reason != sharing.ReasonAlreadyHasAccess {
		t.Errorf("sharing with an editor for reading: %+v", acts[0])
	}
	if !acts[1].Unchanged || acts[1].WouldApply {
		t.Errorf("a tag already there: %+v", acts[1])
	}
	if acts[2].Unchanged || !acts[2].WouldApply {
		t.Errorf("a new tag: %+v", acts[2])
	}

	t.Run("and a real run records the same", func(t *testing.T) {
		result, err := runner.RunNow(ctx(), a, automation.ManualRun{Document: doc.ID.String()})
		if err != nil {
			t.Fatal(err)
		}
		acts := result.Outcomes[0].Actions
		if act := acts[0]; !act.Unchanged || act.Applied {
			t.Errorf("real run, the share: %+v", act)
		}
		if act := acts[1]; !act.Unchanged || act.Applied || act.Reason != "already tagged proposal" {
			t.Errorf("real run, a tag already there: %+v", act)
		}
		if act := acts[2]; act.Unchanged || !act.Applied {
			t.Errorf("real run, a new tag: %+v", act)
		}
	})
}

// An editor's script may share a page it can edit, and may take back only the
// shares its owner made: taking back the creator's is refused and recorded,
// and does not take the run's other actions down with it (adr/0020).
func TestAnEditorsScriptTakesBackOnlyItsOwnShares(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	sam := newActor(t, "sam")
	newActor(t, "lia")
	newActor(t, "ana")
	page := inFolder(t, sam, "se", "Sams Page")
	share(t, sam, page, "dana@codna.test", domain.PermissionWrite)
	share(t, sam, page, "lia@codna.test", domain.PermissionRead)

	a := register(t, dana, automation.Input{Script: `export default function ({ actions }) {
	actions.share('ana@codna.test', 'read')
	actions.unshare('lia@codna.test')
}`})
	result, err := runner.RunNow(ctx(), a, automation.ManualRun{Document: page.ID.String()})
	if err != nil {
		t.Fatal(err)
	}
	acts := result.Outcomes[0].Actions
	if len(acts) != 2 {
		t.Fatalf("actions = %+v", acts)
	}
	if !acts[0].Applied {
		t.Errorf("an editor's script could not share: %+v", acts[0])
	}
	if acts[1].Applied || !strings.Contains(acts[1].Reason, "cannot take it back") {
		t.Errorf("an editor's script took back the creator's share: %+v", acts[1])
	}
	if have, _ := shares.Holds(ctx(), sam, page.ID.String(), "lia@codna.test"); have != domain.PermissionRead {
		t.Errorf("lia holds %q, want still read", have)
	}
}
