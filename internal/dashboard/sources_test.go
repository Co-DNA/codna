package dashboard_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/dashboard"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/markdown"
)

func serve(t *testing.T, s *dashboard.Service, as domain.Actor, path string) (string, string) {
	t.Helper()
	got, err := s.Serve(ctx(), as, path, "light", "https://acme.codna.test")
	if err != nil {
		t.Fatalf("serve %s: %v", path, err)
	}
	return string(got.Body), got.ETag
}

// One page holds the data and each person draws it their own way
// (docs/adr/0042): a dashboard names data pages under its Data heading, and
// its drawing is handed each one only if the person looking and whoever
// published the drawing can both read it.
func TestADashboardDrawsADataPageThatBothItsReaderAndItsPublisherCanRead(t *testing.T) {
	dashboards, _ := setup(t)
	dana := person(t, "dana")
	sam := person(t, "sam")
	erin := person(t, "erin")

	// Dana's data page: datasets, and no drawing.
	issues, err := dashboards.Publish(ctx(), dana, dashboard.PublishInput{
		Document: "output:pm/issues", Title: "Issues", Description: "The team's open tasks.",
		Data: data("tasks", `[{"id":1,"title":"Write the report"}]`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !issues.Created || issues.Drawing.Name != "" || len(markdown.Drawings(issues.Document.Content)) != 0 ||
		issues.Document.Content != "The team's open tasks.\n\n## Data\n\n```json tasks\n[\n{\"id\":1,\"title\":\"Write the report\"}\n]\n```\n" {
		t.Fatalf("the data page:\n%s", issues.Document.Content)
	}
	// Its numbers are published again without a drawing.
	if got, err := dashboards.Publish(ctx(), dana, dashboard.PublishInput{
		Document: "output:pm/issues", Data: data("tasks", `[{"id":1,"title":"Write the report"},{"id":2,"title":"Send the invoice"}]`),
	}); err != nil || got.Document.Version != 2 {
		t.Fatalf("publishing its data again: %+v (%v)", got.Document.Version, err)
	}
	// A page with neither a drawing nor data is neither.
	if _, err := dashboards.Publish(ctx(), dana, dashboard.PublishInput{Document: "output:pm/nothing", Title: "Nothing", Description: "Nothing."}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("a new page with no drawing and no data: %v", err)
	}

	// Sam cannot name a page he cannot read.
	view := dashboard.PublishInput{
		Document: "wiki:views/sams", Title: "Sam's view", Description: "My tasks.", HTML: drawing,
		Data: data("mine", `[1]`), Sources: []dashboard.SourceInput{{Name: "issues", Document: "output:pm/issues"}},
	}
	if _, err := dashboards.Publish(ctx(), sam, view); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("naming a page he cannot read: %v", err)
	}
	share(t, dana, issues.Document.ID.String(), "sam@codna.test", domain.PermissionRead)
	sams, err := dashboards.Publish(ctx(), sam, view)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sams.Document.Content, "## Data\n\n[issues](../../output/pm/issues.md)\n\n```json mine") {
		t.Fatalf("sam's page:\n%s", sams.Document.Content)
	}
	samsRef := sams.Document.ID.String()
	share(t, sam, samsRef, "dana@codna.test", domain.PermissionRead)
	share(t, sam, samsRef, "erin@codna.test", domain.PermissionRead)
	path := "wiki/views/sams.files/dashboard.html"

	// Sam, who published it, and Dana are given the data page; each is told
	// whether they may change what it keeps.
	body, first := serve(t, dashboards, sam, path)
	for _, want := range []string{
		`"issues/tasks":[{"id":1,"title":"Write the report"},{"id":2,"title":"Send the invoice"}]`,
		`"mine":[1]`, `"datasets":["mine","issues/tasks"]`, `"origin":"https://acme.codna.test"`,
		`"sources":{"issues":{"page":{"title":"Issues","address":"output:pm/issues","version":2,`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("served to sam without %s", want)
		}
	}
	if body, _ := serve(t, dashboards, dana, path); !strings.Contains(body, `"issues/tasks":`) {
		t.Error("dana, who can read both, was not given the data page")
	}
	// Erin reads the dashboard and not the data page: she is given none of
	// it, in words that do not say whether there is one.
	body, _ = serve(t, dashboards, erin, path)
	if strings.Contains(body, "issues/tasks") || strings.Contains(body, "Write the report") ||
		!strings.Contains(body, `"problems":{"issues":"it was not given to this drawing: `) {
		t.Errorf("served to erin:\n%s", body[strings.Index(body, `{"page"`):strings.Index(body, "</script>")])
	}

	// What the data page keeps: changed through the drawing only when both
	// the reader and the drawing's publisher can edit the data page.
	by := dashboard.By{Drawing: "dashboard.html", On: "issues"}
	tick := []dashboard.Change{set("done.1", "true")}
	if _, err := dashboards.ChangeState(ctx(), sam, samsRef, tick, by); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("sam, who only reads the data page: %v", err)
	}
	if _, err := dashboards.ChangeState(ctx(), dana, samsRef, tick, by); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("dana, through a drawing whose publisher only reads the data page: %v", err)
	}
	if err := shares.Revoke(ctx(), dana, issues.Document.ID.String(), "sam@codna.test"); err != nil {
		t.Fatal(err)
	}
	share(t, dana, issues.Document.ID.String(), "sam@codna.test", domain.PermissionWrite)
	// Dana reads Sam's dashboard and edits the data page: that is enough.
	if _, err := dashboards.ChangeState(ctx(), dana, samsRef, tick, by); err != nil {
		t.Fatalf("dana, once sam can edit the data page too: %v", err)
	}
	if _, err := dashboards.ChangeState(ctx(), sam, samsRef, []dashboard.Change{add("votes", 1)}, by); err != nil {
		t.Fatalf("sam: %v", err)
	}
	if s := stateOf(t, dashboards, dana, issues.Document.ID.String()); s["done.1"] != "true" || s["votes"] != "1" {
		t.Errorf("the data page keeps %v", s)
	}
	if s := stateOf(t, dashboards, dana, samsRef); len(s) != 0 {
		t.Errorf("the dashboard's own page keeps %v, want nothing", s)
	}
	body, second := serve(t, dashboards, sam, path)
	if !strings.Contains(body, `"state":{"done.1":true,"votes":1}`) || first == second {
		t.Errorf("the drawing was not given what the data page keeps, or its ETag did not change")
	}
	for name, by := range map[string]dashboard.By{
		"a name the page does not give": {Drawing: "dashboard.html", On: "projects"},
		"no drawing":                    {On: "issues"},
		"a drawing it does not show":    {Drawing: "other.html", On: "issues"},
	} {
		if _, err := dashboards.ChangeState(ctx(), sam, samsRef, tick, by); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("%s: %v, want refused", name, err)
		}
	}
	if _, err := dashboards.ChangeState(ctx(), erin, samsRef, tick, by); err == nil {
		t.Error("erin changed what a page she cannot read keeps")
	}

	// A tab showing the dashboard hears of its data pages: those its reader
	// can read.
	if ids, err := dashboards.SourceIDs(ctx(), sam, samsRef); err != nil || len(ids) != 1 || ids[0] != issues.Document.ID {
		t.Errorf("sam's sources = %v (%v)", ids, err)
	}
	if ids, err := dashboards.SourceIDs(ctx(), erin, samsRef); err != nil || len(ids) != 0 {
		t.Errorf("erin's sources = %v (%v)", ids, err)
	}
	given, err := dashboards.SourceStates(ctx(), dana, samsRef, "dashboard.html")
	if err != nil || len(given) != 1 || given[0].Name != "issues" || !given[0].Editable || len(given[0].State) != 2 {
		t.Errorf("dana's source states = %+v (%v)", given, err)
	}

	// Sam loses the data page: his drawing is handed none of it, for
	// anyone, and says why to those who can still read it.
	if err := shares.Revoke(ctx(), dana, issues.Document.ID.String(), "sam@codna.test"); err != nil {
		t.Fatal(err)
	}
	body, third := serve(t, dashboards, dana, path)
	if strings.Contains(body, "issues/tasks") || !strings.Contains(body, `"problems":{"issues":"it was not given to this drawing: `) || third == second {
		t.Errorf("served to dana after sam lost the data page:\n%s", body[strings.Index(body, `{"page"`):strings.Index(body, "</script>")])
	}
	if _, err := dashboards.ChangeState(ctx(), dana, samsRef, tick, by); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("dana, through a drawing whose publisher lost the data page: %v", err)
	}

	// Taking the name out of the page takes the data out of the drawing.
	if _, err := dashboards.Publish(ctx(), sam, dashboard.PublishInput{
		Document: samsRef, Sources: []dashboard.SourceInput{{Name: "issues"}},
	}); err != nil {
		t.Fatal(err)
	}
	if body, _ := serve(t, dashboards, sam, path); strings.Contains(body, `"issues"`) {
		t.Error("a data page no longer named is still spoken of")
	}
}

func TestADashboardNamesAtMostEightDataPages(t *testing.T) {
	dashboards, _ := setup(t)
	dana := person(t, "dana")
	var sources []dashboard.SourceInput
	for _, name := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i"} {
		if _, err := dashboards.Publish(ctx(), dana, dashboard.PublishInput{
			Document: "output:data/" + name, Title: name, Description: "Data.", Data: data("rows", `[]`),
		}); err != nil {
			t.Fatal(err)
		}
		sources = append(sources, dashboard.SourceInput{Name: name, Document: "output:data/" + name})
	}
	in := dashboard.PublishInput{Document: "output:views/all", Title: "All", Description: "All of it.", HTML: drawing, Sources: sources}
	if _, err := dashboards.Publish(ctx(), dana, in); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("nine data pages: %v", err)
	}
	in.Sources = sources[:8]
	if _, err := dashboards.Publish(ctx(), dana, in); err != nil {
		t.Fatal(err)
	}
	body, _ := serve(t, dashboards, dana, "output/views/all.files/dashboard.html")
	if !strings.Contains(body, `"h/rows":[]`) || strings.Contains(body, `"problems"`) {
		t.Error("eight data pages were not all given")
	}
	// A page cannot draw from itself, or from a data page as a data page.
	if _, err := dashboards.Publish(ctx(), dana, dashboard.PublishInput{
		Document: "output:views/all", Sources: []dashboard.SourceInput{{Name: "h", Document: "output:views/all"}},
	}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("drawing from itself: %v", err)
	}
	if _, err := dashboards.Publish(ctx(), dana, dashboard.PublishInput{
		Document: "output:data/new", Title: "New", Description: "Data.", Data: data("rows", `[]`),
		Sources: []dashboard.SourceInput{{Name: "a", Document: "output:data/a"}},
	}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("a data page that draws from another: %v", err)
	}
}

// A drawing is handed so much and no more: a data page that would take it
// past that is left out whole, and the drawing is told.
func TestADataPageTooBigToHandOverIsLeftOutWhole(t *testing.T) {
	big := `"` + strings.Repeat("x", dashboard.MaxGivenBytes) + `"`
	body := string(dashboard.Drawing([]byte("<p>x</p>"), dashboard.Page{
		Title: "View", Address: "output:views/v", Theme: "light",
		Datasets: []markdown.Dataset{{Name: "own", Value: "[1]"}},
		Sources: []dashboard.GivenSource{
			{Name: "small", Title: "Small", Address: "output:data/small", Datasets: []markdown.Dataset{{Name: "rows", Value: "[2]"}}},
			{Name: "huge", Title: "Huge", Address: "output:data/huge", Datasets: []markdown.Dataset{{Name: "rows", Value: big}}},
			{Name: "gone", Problem: "there is no such page, or you cannot read it"},
		},
	}))
	if !strings.Contains(body, `"small/rows":[2]`) || strings.Contains(body, `"huge/rows"`) || strings.Contains(body, "xxxxxxxx") ||
		!strings.Contains(body, `"huge":"too much data: a drawing is handed at most 2 MB altogether"`) ||
		!strings.Contains(body, `"gone":"there is no such page, or you cannot read it"`) {
		t.Errorf("served:\n%.600s", body)
	}
}
