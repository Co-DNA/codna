package dashboard_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/dashboard"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/markdown"
)

// Whoever edits a dashboard's page can change its links, and the drawing is
// somebody else's code. So a data page is one the drawing's publisher named
// when publishing it (docs/adr/0042, "Reviewed on 2026-11-11"): a link an
// editor adds, or points elsewhere, names nothing for that drawing.
func TestADrawingDrawsOnlyTheDataPagesItsPublisherNamed(t *testing.T) {
	dashboards, _ := setup(t)
	paula := person(t, "paula") // publishes the dashboard; can read everything
	bea := person(t, "bea")     // edits the dashboard's page; cannot read the secret page
	vic := person(t, "vic")     // looks; can read everything

	publish := func(address, title string) document.Document {
		t.Helper()
		got, err := dashboards.Publish(ctx(), paula, dashboard.PublishInput{
			Document: address, Title: title, Description: title + ".", Data: data("rows", `[{"t":"`+title+`"}]`),
		})
		if err != nil {
			t.Fatal(err)
		}
		share(t, paula, got.Document.ID.String(), "vic@codna.test", domain.PermissionWrite)
		return got.Document
	}
	issues, secret := publish("output:pm/issues", "Issues"), publish("output:hr/secret", "Secret")
	share(t, paula, issues.ID.String(), "bea@codna.test", domain.PermissionRead)

	board, err := dashboards.Publish(ctx(), paula, dashboard.PublishInput{
		Document: "wiki:boards/board", Title: "Board", Description: "The board.", HTML: drawing,
		Sources: []dashboard.SourceInput{{Name: "issues", Document: "output:pm/issues"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	ref := board.Document.ID.String()
	share(t, paula, ref, "bea@codna.test", domain.PermissionWrite)
	share(t, paula, ref, "vic@codna.test", domain.PermissionRead)
	path := "wiki/boards/board.files/dashboard.html"

	given := func(when string, wantIssues string, wantExtra bool) {
		t.Helper()
		body, _ := serve(t, dashboards, vic, path)
		if strings.Contains(body, `"issues/rows":[{"t":"`+wantIssues+`"}]`) != (wantIssues != "") {
			t.Errorf("%s: issues given as %q is %v", when, wantIssues, !(wantIssues != ""))
		}
		if strings.Contains(body, `"t":"Secret"`) && wantIssues != "Secret" && !wantExtra {
			t.Errorf("%s: the secret page was handed to the drawing", when)
		}
		if strings.Contains(body, `"extra/rows"`) != wantExtra {
			t.Errorf("%s: extra given is %v, want %v", when, !wantExtra, wantExtra)
		}
	}
	given("as published", "Issues", false)

	// Bea points the name at the page she cannot read, and adds another.
	retargeted := strings.Replace(board.Document.Content, "[issues](../../output/pm/issues.md)",
		"[issues](../../output/hr/secret.md)\n[extra](../../output/hr/secret.md)", 1)
	if retargeted == board.Document.Content {
		t.Fatalf("the page is not as expected:\n%s", board.Document.Content)
	}
	if _, err := docs.Update(ctx(), bea, ref, document.UpdateInput{Content: &retargeted}); err != nil {
		t.Fatal(err)
	}
	given("with the name pointed elsewhere by an editor", "", false)
	// Nor are Vic's ticks sent there.
	if _, err := dashboards.ChangeState(ctx(), vic, ref, []dashboard.Change{set("done.1", "true")},
		dashboard.By{Drawing: "dashboard.html", On: "issues"}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("a tick through a name an editor pointed elsewhere: %v", err)
	}
	if s := stateOf(t, dashboards, paula, secret.ID.String()); len(s) != 0 {
		t.Errorf("the secret page keeps %v", s)
	}

	// Paula publishing new HTML over the page does not name Bea's links for
	// her: she is told which the drawing was not published to draw.
	again, err := dashboards.Publish(ctx(), paula, dashboard.PublishInput{Document: ref, HTML: drawing + "<!-- v2 -->"})
	if err != nil {
		t.Fatal(err)
	}
	if len(again.Unnamed) != 2 {
		t.Errorf("paula is told of %v, want issues and extra", again.Unnamed)
	}
	path = "wiki/boards/board.files/" + again.Drawing.Name
	given("after the publisher published again without naming them", "", false)

	// Naming one herself is what gives it to her drawing.
	if _, err := dashboards.Publish(ctx(), paula, dashboard.PublishInput{
		Document: ref, Sources: []dashboard.SourceInput{{Name: "issues", Document: "output:pm/issues"}},
	}); err != nil {
		t.Fatal(err)
	}
	given("once the publisher named it again", "Issues", false)

	// Bea cannot name a data page for Paula's drawing: nobody names one for
	// someone else's code, and she is told so, not left with a link that
	// draws nothing.
	if _, err := dashboards.Publish(ctx(), bea, dashboard.PublishInput{
		Document: ref, Sources: []dashboard.SourceInput{{Name: "more", Document: "output:pm/issues"}},
	}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("sources given for someone else's drawing: %v, want refused", err)
	}
	if body, _ := serve(t, dashboards, vic, path); strings.Contains(body, `"more/rows"`) {
		t.Error("a name given by someone else was honoured for the publisher's drawing")
	}

	// A data page that moves is still the one named.
	if _, err := docs.Move(ctx(), paula, issues.ID.String(), domain.Address{Space: domain.SpaceOutput, Path: "pm/archive", Slug: "issues"}); err != nil {
		t.Fatal(err)
	}
	given("after the data page moved", "Issues", false)
}

// A drawing is run on a page only while whoever published it can read the
// page. Left by someone who lost the page, it is not run for anyone, and
// whoever can edit the page publishes it as their own to run it again.
func TestADrawingWhosePublisherLostThePageIsNotRunUntilSomeoneTakesIt(t *testing.T) {
	dashboards, _ := setup(t)
	dana := person(t, "dana")
	sam := person(t, "sam")
	erin := person(t, "erin")
	issues, err := dashboards.Publish(ctx(), dana, dashboard.PublishInput{
		Document: "output:pm/issues", Title: "Issues", Description: "Tasks.", Data: data("tasks", `[{"id":1}]`),
	})
	if err != nil {
		t.Fatal(err)
	}
	made, err := dashboards.Publish(ctx(), dana, dashboard.PublishInput{
		Document: "wiki:pm/board", Title: "Board", Description: "The board.", HTML: "<p>dana's first</p>", Data: data("own", `[42]`),
	})
	if err != nil {
		t.Fatal(err)
	}
	ref := made.Document.ID.String()
	share(t, dana, ref, "sam@codna.test", domain.PermissionWrite)
	share(t, dana, ref, "erin@codna.test", domain.PermissionRead)
	share(t, dana, issues.Document.ID.String(), "sam@codna.test", domain.PermissionRead)
	// Sam publishes the drawing the page shows, naming the data page.
	sams, err := dashboards.Publish(ctx(), sam, dashboard.PublishInput{
		Document: ref, HTML: "<p id=sam>sam's</p>", Sources: []dashboard.SourceInput{{Name: "issues", Document: "output:pm/issues"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := dashboards.ChangeState(ctx(), dana, ref, []dashboard.Change{set("note", `"for the team"`)}, dashboard.By{}); err != nil {
		t.Fatal(err)
	}
	path := "wiki/pm/board.files/" + sams.Drawing.Name
	body, running := serve(t, dashboards, dana, path)
	if !strings.Contains(body, "sam's") || !strings.Contains(body, `"own":[42]`) || !strings.Contains(body, `"issues/tasks"`) {
		t.Fatalf("while sam can read the page:\n%.300s", body)
	}
	if held, err := dashboards.Held(ctx(), dana, ref); err != nil || len(held) != 0 {
		t.Errorf("held = %v (%v), want none", held, err)
	}

	// Sam loses the page.
	if err := shares.Revoke(ctx(), dana, ref, "sam@codna.test"); err != nil {
		t.Fatal(err)
	}
	for _, who := range []domain.Actor{dana, erin} {
		body, held := serve(t, dashboards, who, path)
		if strings.Contains(body, "sam's") || strings.Contains(body, "[42]") || strings.Contains(body, "for the team") ||
			strings.Contains(body, `"issues/tasks"`) || !strings.Contains(body, "This dashboard is not drawn") || held == running {
			t.Errorf("served to %s after sam lost the page:\n%.400s", who.Name, body)
		}
	}
	held, err := dashboards.Held(ctx(), erin, ref)
	if err != nil || held[sams.Drawing.Name] == "" {
		t.Errorf("held = %v (%v)", held, err)
	}

	// Erin, who only reads the page, cannot take the drawing; Dana can.
	if _, err := dashboards.Adopt(ctx(), erin, ref, ""); err == nil {
		t.Error("a reader published the drawing as their own")
	}
	taken, err := dashboards.Adopt(ctx(), dana, ref, "")
	if err != nil {
		t.Fatal(err)
	}
	if taken.Drawing.Name == sams.Drawing.Name || taken.Drawing.CreatedBy == nil || *taken.Drawing.CreatedBy != dana.ID ||
		len(markdown.Drawings(taken.Document.Content)) != 1 || !strings.Contains(taken.Document.Content, taken.Drawing.Name) {
		t.Fatalf("taken: %s by %v\n%s", taken.Drawing.Name, taken.Drawing.CreatedBy, taken.Document.Content)
	}
	// It runs again, as hers, on the data pages the page names: she took
	// them with it.
	body, _ = serve(t, dashboards, erin, "wiki/pm/board.files/"+taken.Drawing.Name)
	if !strings.Contains(body, "sam's") || !strings.Contains(body, `"own":[42]`) || !strings.Contains(body, "for the team") {
		t.Errorf("served to erin once dana took it:\n%.300s", body)
	}
	if body, _ := serve(t, dashboards, dana, "wiki/pm/board.files/"+taken.Drawing.Name); !strings.Contains(body, `"issues/tasks":[{"id":1}]`) {
		t.Errorf("dana's copy does not draw the data page she took with it")
	}
	if held, err := dashboards.Held(ctx(), dana, ref); err != nil || len(held) != 0 {
		t.Errorf("held after taking it = %v (%v)", held, err)
	}
	// Taking what is already hers changes nothing.
	if again, err := dashboards.Adopt(ctx(), dana, ref, ""); err != nil || again.Drawing.Name != taken.Drawing.Name || again.Document.Version != taken.Document.Version {
		t.Errorf("taking it again: %s v%d (%v)", again.Drawing.Name, again.Document.Version, err)
	}
}
