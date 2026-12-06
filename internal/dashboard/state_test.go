package dashboard_test

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/Co-DNA/codna/internal/dashboard"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/sharing"
)

func set(key, value string) dashboard.Change {
	return dashboard.Change{Key: key, Value: json.RawMessage(value)}
}

func add(key string, by float64) dashboard.Change { return dashboard.Change{Key: key, Add: &by} }

func stateOf(t *testing.T, s *dashboard.Service, as domain.Actor, ref string) map[string]string {
	t.Helper()
	got, err := s.StateOf(ctx(), as, ref)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, k := range got.Keys {
		out[k.Key] = string(k.Value)
	}
	return out
}

func share(t *testing.T, from domain.Actor, ref, to string, p domain.Permission) {
	t.Helper()
	if _, err := shares.Share(ctx(), from, sharing.ShareRequest{
		DocumentRefs: []string{ref}, Recipient: to, Permission: p,
	}); err != nil {
		t.Fatal(err)
	}
}

func TestAPageKeepsWhatItsEditorsChange(t *testing.T) {
	dashboards, _ := setup(t)
	dana := person(t, "dana")
	sam := person(t, "sam")
	erin := person(t, "erin")
	got, err := dashboards.Publish(ctx(), dana, dashboard.PublishInput{
		Document: "wiki:pm/tasks", Title: "Tasks", Description: "Tasks.", HTML: drawing,
	})
	if err != nil {
		t.Fatal(err)
	}
	ref := got.Document.ID.String()
	share(t, dana, ref, "sam@codna.test", domain.PermissionRead)

	kept, err := dashboards.ChangeState(ctx(), dana, ref, []dashboard.Change{
		set("done.42", ` { "by": "dana" , "ok": true } `), add("count", 2), add("count", 1.5),
	}, dashboard.By{})
	if err != nil {
		t.Fatal(err)
	}
	if len(kept) != 3 || string(kept[0].Value) != `{"by":"dana","ok":true}` || string(kept[2].Value) != "3.5" ||
		kept[0].ChangedByName != "dana" || kept[0].ChangedBy == nil || *kept[0].ChangedBy != dana.ID {
		t.Fatalf("kept = %+v", kept)
	}

	// A reader sees it, with who changed it, and changes nothing.
	seen, err := dashboards.StateOf(ctx(), sam, ref)
	if err != nil {
		t.Fatal(err)
	}
	if seen.Editable || len(seen.Keys) != 2 || seen.Keys[1].Key != "done.42" || seen.Keys[1].ChangedByName != "dana" || seen.Bytes == 0 {
		t.Fatalf("sam sees %+v", seen)
	}
	if _, err := dashboards.ChangeState(ctx(), sam, ref, []dashboard.Change{set("done.42", "false")}, dashboard.By{}); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("a reader changed the state: %v", err)
	}
	if _, err := dashboards.ClearState(ctx(), sam, ref, nil); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("a reader cleared the state: %v", err)
	}
	// Someone who cannot read the page is told there is none.
	if _, err := dashboards.StateOf(ctx(), erin, ref); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("erin: %v, want not found", err)
	}
	if _, err := dashboards.ChangeState(ctx(), erin, ref, []dashboard.Change{set("x", "1")}, dashboard.By{}); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("erin changed it: %v, want not found", err)
	}

	// A change is no version of the page.
	after, err := docs.Get(ctx(), dana, ref)
	if err != nil || after.Version != got.Document.Version {
		t.Errorf("version %d after changes, was %d (%v)", after.Version, got.Document.Version, err)
	}

	// null takes a key out; adding to what is no number counts from 0.
	if _, err := dashboards.ChangeState(ctx(), dana, ref, []dashboard.Change{
		set("count", "null"), add("done.42", 1),
	}, dashboard.By{}); err != nil {
		t.Fatal(err)
	}
	if s := stateOf(t, dashboards, dana, ref); len(s) != 1 || s["done.42"] != "1" {
		t.Errorf("state = %v", s)
	}

	// Cleared by hand: one key, then all.
	if _, err := dashboards.ChangeState(ctx(), dana, ref, []dashboard.Change{set("a", "1"), set("b", "2")}, dashboard.By{}); err != nil {
		t.Fatal(err)
	}
	key := "a"
	if n, err := dashboards.ClearState(ctx(), dana, ref, &key); err != nil || n != 1 {
		t.Errorf("cleared %d, %v", n, err)
	}
	if n, err := dashboards.ClearState(ctx(), dana, ref, nil); err != nil || n != 2 {
		t.Errorf("cleared %d, %v", n, err)
	}
	if s := stateOf(t, dashboards, dana, ref); len(s) != 0 {
		t.Errorf("state after clearing = %v", s)
	}
}

func TestAStateIsBounded(t *testing.T) {
	dashboards, _ := setup(t)
	dana := person(t, "dana")
	got, err := dashboards.Publish(ctx(), dana, dashboard.PublishInput{
		Document: "output:pm/tasks", Title: "Tasks", Description: "Tasks.", HTML: drawing,
	})
	if err != nil {
		t.Fatal(err)
	}
	ref := got.Document.ID.String()
	big := `"` + strings.Repeat("x", dashboard.MaxStateValueBytes) + `"`
	nan := dashboard.Change{Key: "n", Add: new(float64)}
	*nan.Add = 0
	*nan.Add = 1 / *nan.Add // +Inf
	for name, changes := range map[string][]dashboard.Change{
		"nothing":        nil,
		"no key":         {set("", "1")},
		"a long key":     {set(strings.Repeat("k", dashboard.MaxStateKeyChars+1), "1")},
		"a control key":  {set("a\nb", "1")},
		"not JSON":       {set("a", "{nope")},
		"a NUL":          {set("a", `"x\u0000y"`)},
		"too big":        {set("a", big)},
		"not a number":   {nan},
		"one bad of two": {set("fine", "1"), set("a", "{nope")},
	} {
		if _, err := dashboards.ChangeState(ctx(), dana, ref, changes, dashboard.By{}); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("%s: %v, want refused", name, err)
		}
	}
	if s := stateOf(t, dashboards, dana, ref); len(s) != 0 {
		t.Errorf("a refused change kept something: %v", s)
	}

	// All of it is bounded too, and a change that would pass the bound keeps
	// nothing of itself.
	almost := `"` + strings.Repeat("x", dashboard.MaxStateValueBytes-64) + `"`
	var fill []dashboard.Change
	for i := 0; i < dashboard.MaxStateBytes/dashboard.MaxStateValueBytes; i++ {
		fill = append(fill, set("fill."+string(rune('a'+i)), almost))
	}
	if _, err := dashboards.ChangeState(ctx(), dana, ref, fill, dashboard.By{}); err != nil {
		t.Fatal(err)
	}
	if _, err := dashboards.ChangeState(ctx(), dana, ref, []dashboard.Change{set("small", "1"), set("more", almost)}, dashboard.By{}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("past the bound: %v, want refused", err)
	}
	if s := stateOf(t, dashboards, dana, ref); len(s) != len(fill) {
		t.Errorf("%d keys kept, want %d", len(s), len(fill))
	}
}

func TestTwoPeopleCountingAtOnceBothCount(t *testing.T) {
	dashboards, _ := setup(t)
	dana := person(t, "dana")
	sam := person(t, "sam")
	got, err := dashboards.Publish(ctx(), dana, dashboard.PublishInput{
		Document: "wiki:pm/tasks", Title: "Tasks", Description: "Tasks.", HTML: drawing,
	})
	if err != nil {
		t.Fatal(err)
	}
	ref := got.Document.ID.String()
	share(t, dana, ref, "sam@codna.test", domain.PermissionWrite)

	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		who := dana
		if i%2 == 1 {
			who = sam
		}
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := dashboards.ChangeState(ctx(), who, ref, []dashboard.Change{
				add("votes", 1), set("mine."+who.Name+"."+string(rune('a'+i)), "true"),
			}, dashboard.By{}); err != nil {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	if s := stateOf(t, dashboards, dana, ref); s["votes"] != "20" || len(s) != 21 {
		t.Errorf("state = %v", s)
	}
}

// A drawing asks in the name of whoever has it open. It is its publisher's
// code, so it changes a page only while its publisher could (docs/adr/0042).
func TestADrawingChangesOnlyWhatItsPublisherCould(t *testing.T) {
	dashboards, _ := setup(t)
	dana := person(t, "dana")
	sam := person(t, "sam")
	got, err := dashboards.Publish(ctx(), sam, dashboard.PublishInput{
		Document: "wiki:pm/tasks", Title: "Tasks", Description: "Tasks.", HTML: drawing,
	})
	if err != nil {
		t.Fatal(err)
	}
	ref := got.Document.ID.String()
	share(t, sam, ref, "dana@codna.test", domain.PermissionWrite)
	by := dashboard.By{Drawing: "dashboard.html"}
	path := "wiki/pm/tasks.files/dashboard.html"

	editable := func(as domain.Actor) bool {
		t.Helper()
		served, err := dashboards.Serve(ctx(), as, path, "light", "")
		if err != nil {
			t.Fatal(err)
		}
		return strings.Contains(string(served.Body), `"editable":true`)
	}

	// Sam's drawing, with Dana looking: both can edit.
	if _, err := dashboards.ChangeState(ctx(), dana, ref, []dashboard.Change{set("done.1", "true")}, by); err != nil {
		t.Fatalf("dana, through sam's drawing: %v", err)
	}
	if !editable(dana) {
		t.Error("the drawing was not told dana's changes are taken")
	}
	// A drawing the page does not show asks for nothing.
	if _, err := dashboards.ChangeState(ctx(), dana, ref, []dashboard.Change{set("x", "1")}, dashboard.By{Drawing: "other.html"}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("a drawing the page does not show: %v", err)
	}
}

// The same, with the publisher someone the page was shared with and then
// taken from.
func TestADrawingStopsChangingWhenItsPublisherCannotEdit(t *testing.T) {
	dashboards, _ := setup(t)
	dana := person(t, "dana")
	sam := person(t, "sam")
	made, err := dashboards.Publish(ctx(), dana, dashboard.PublishInput{
		Document: "wiki:pm/tasks", Title: "Tasks", Description: "Tasks.", HTML: drawing,
	})
	if err != nil {
		t.Fatal(err)
	}
	ref := made.Document.ID.String()
	share(t, dana, ref, "sam@codna.test", domain.PermissionWrite)
	// Sam publishes a drawing of his own on Dana's page.
	if _, err := dashboards.Publish(ctx(), sam, dashboard.PublishInput{Document: ref, HTML: "<p>sam's</p>"}); err != nil {
		t.Fatal(err)
	}
	by := dashboard.By{Drawing: "dashboard-2.html"}
	path := "wiki/pm/tasks.files/dashboard-2.html"
	served := func() string {
		t.Helper()
		got, err := dashboards.Serve(ctx(), dana, path, "light", "")
		if err != nil {
			t.Fatal(err)
		}
		return string(got.Body)
	}

	if _, err := dashboards.ChangeState(ctx(), dana, ref, []dashboard.Change{set("done.1", "true")}, by); err != nil {
		t.Fatalf("while sam can edit: %v", err)
	}
	if body := served(); !strings.Contains(body, `"editable":true`) || !strings.Contains(body, `"done.1":true`) {
		t.Errorf("the drawing was not given the state as changeable")
	}
	before, err := dashboards.Serve(ctx(), dana, path, "light", "")
	if err != nil {
		t.Fatal(err)
	}

	// Sam is left reading only.
	if err := shares.Revoke(ctx(), dana, ref, "sam@codna.test"); err != nil {
		t.Fatal(err)
	}
	share(t, dana, ref, "sam@codna.test", domain.PermissionRead)
	if _, err := dashboards.ChangeState(ctx(), dana, ref, []dashboard.Change{set("done.2", "true")}, by); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("through a drawing whose publisher only reads: %v, want forbidden", err)
	}
	if body := served(); !strings.Contains(body, `"editable":false`) {
		t.Errorf("the drawing was told its changes are taken")
	}
	after, err := dashboards.Serve(ctx(), dana, path, "light", "")
	if err != nil {
		t.Fatal(err)
	}
	if before.ETag == after.ETag {
		t.Error("the drawing's ETag did not change with what it may do")
	}
	// Dana herself still changes it, by her own hand.
	if _, err := dashboards.ChangeState(ctx(), dana, ref, []dashboard.Change{set("done.2", "true")}, dashboard.By{}); err != nil {
		t.Errorf("dana herself: %v", err)
	}
	// And publishing the drawing as her own makes it hers to run.
	if _, err := dashboards.Publish(ctx(), dana, dashboard.PublishInput{Document: ref, HTML: "<p>dana's</p>"}); err != nil {
		t.Fatal(err)
	}
	if _, err := dashboards.ChangeState(ctx(), dana, ref, []dashboard.Change{set("done.3", "true")}, dashboard.By{Drawing: "dashboard-3.html"}); err != nil {
		t.Errorf("through her own drawing: %v", err)
	}
	// The one the page showed before asks for nothing now.
	if _, err := dashboards.ChangeState(ctx(), dana, ref, []dashboard.Change{set("done.4", "true")}, by); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("through a drawing the page no longer shows: %v", err)
	}
}

func TestADrawingsETagFollowsItsPagesState(t *testing.T) {
	dashboards, _ := setup(t)
	dana := person(t, "dana")
	got, err := dashboards.Publish(ctx(), dana, dashboard.PublishInput{
		Document: "output:pm/tasks", Title: "Tasks", Description: "Tasks.", HTML: drawing,
	})
	if err != nil {
		t.Fatal(err)
	}
	ref := got.Document.ID.String()
	path := "output/pm/tasks.files/dashboard.html"
	tag := func() string {
		t.Helper()
		served, err := dashboards.Serve(ctx(), dana, path, "light", "")
		if err != nil {
			t.Fatal(err)
		}
		return served.ETag
	}
	empty := tag()
	if _, err := dashboards.ChangeState(ctx(), dana, ref, []dashboard.Change{set("a", "1"), set("b", "2")}, dashboard.By{}); err != nil {
		t.Fatal(err)
	}
	two := tag()
	key := "a"
	if _, err := dashboards.ClearState(ctx(), dana, ref, &key); err != nil {
		t.Fatal(err)
	}
	one := tag()
	if empty == two || two == one || empty == one {
		t.Errorf("ETags %s, %s, %s: want all different", empty, two, one)
	}
}
