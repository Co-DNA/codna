package dashboard_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/dashboard"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/markdown"
)

// What the review of 2026-11-11 found (docs/adr/0042), each kept from coming
// back.

// A page can link to another page's drawing. It is never framed, but its
// file has the name every first drawing has, dashboard.html. Found by that
// name alone, it lent a hostile page's drawing the rights of whoever
// published the other one: to read and change what a data page keeps that
// the hostile drawing's own publisher cannot read.
func TestADrawingIsNotLentTheRightsOfAnotherPagesDrawing(t *testing.T) {
	dashboards, _ := setup(t)
	paula := person(t, "paula")     // publishes a real dashboard, and can edit the data
	rita := person(t, "rita")       // reads everything, edits the data
	mallory := person(t, "mallory") // can read neither the board's data nor edit it

	tasks, err := dashboards.Publish(ctx(), paula, dashboard.PublishInput{
		Document: "output:hr/tasks", Title: "HR tasks", Description: "Private.", Data: data("rows", `[{"id":1}]`),
	})
	if err != nil {
		t.Fatal(err)
	}
	tasksRef := tasks.Document.ID.String()
	if _, err := dashboards.ChangeState(ctx(), paula, tasksRef, []dashboard.Change{set("note.1", `"SECRET NOTE"`)}, dashboard.By{}); err != nil {
		t.Fatal(err)
	}
	board, err := dashboards.Publish(ctx(), paula, dashboard.PublishInput{
		Document: "wiki:boards/board", Title: "Board", Description: "Paula's.", HTML: drawing,
	})
	if err != nil {
		t.Fatal(err)
	}
	share(t, paula, tasksRef, "rita@codna.test", domain.PermissionWrite)
	share(t, paula, board.Document.ID.String(), "rita@codna.test", domain.PermissionRead)
	share(t, paula, board.Document.ID.String(), "mallory@codna.test", domain.PermissionRead)

	// Mallory's own dashboard, with her own drawing.
	hers, err := dashboards.Publish(ctx(), mallory, dashboard.PublishInput{
		Document: "wiki:mallory/d", Title: "Fun", Description: "Look.", HTML: "<p>hostile</p>",
	})
	if err != nil {
		t.Fatal(err)
	}
	hersRef := hers.Document.ID.String()
	share(t, mallory, hersRef, "rita@codna.test", domain.PermissionRead)
	by := dashboard.By{Drawing: "dashboard.html", On: "tasks"}
	tick := []dashboard.Change{set("planted", `"by mallory's code"`)}

	check := func(when string) {
		t.Helper()
		given, err := dashboards.SourceStates(ctx(), rita, hersRef, "dashboard.html")
		if err != nil {
			t.Fatalf("%s: %v", when, err)
		}
		for _, src := range given {
			if src.Problem == "" || len(src.State) != 0 {
				t.Errorf("%s: rita's tab would pass %s on to mallory's drawing: %+v", when, src.Name, src.State)
			}
		}
		if _, err := dashboards.ChangeState(ctx(), rita, hersRef, tick, by); err == nil {
			t.Errorf("%s: mallory's drawing changed what the HR page keeps, in rita's name", when)
		}
		if s := stateOf(t, dashboards, paula, tasksRef); s["planted"] != "" {
			t.Errorf("%s: the HR page keeps %v", when, s)
		}
		body, _ := serve(t, dashboards, rita, "wiki/mallory/d.files/dashboard.html")
		if strings.Contains(body, "SECRET NOTE") || strings.Contains(body, `"tasks/rows"`) {
			t.Errorf("%s: mallory's drawing was served the HR page", when)
		}
	}

	// She names the HR page as a data page by hand. She cannot read it.
	named := hers.Document.Content + "\n## Data\n\n[tasks](../../output/hr/tasks.md)\n"
	if _, err := docs.Update(ctx(), mallory, hersRef, document.UpdateInput{Content: &named}); err != nil {
		t.Fatal(err)
	}
	check("with the data page named")

	// And puts a link to Paula's drawing above her own: the same file name,
	// another page's file, published by someone who can read and edit it.
	borrowed := strings.Replace(named, "![Fun](d.files/dashboard.html)",
		"![x](../boards/board.files/dashboard.html)\n\n![Fun](d.files/dashboard.html)", 1)
	if borrowed == named {
		t.Fatalf("the page is not as expected:\n%s", named)
	}
	if _, err := docs.Update(ctx(), mallory, hersRef, document.UpdateInput{Content: &borrowed}); err != nil {
		t.Fatal(err)
	}
	check("with another page's drawing linked first")
}

// A drawing is told one thing of a data page it is not given, whatever the
// reason. Two wordings would tell its publisher, through anyone who opens
// it, which pages they cannot read exist.
func TestADrawingIsToldTheSameOfEveryDataPageItIsNotGiven(t *testing.T) {
	dashboards, _ := setup(t)
	dana := person(t, "dana")
	sam := person(t, "sam")
	secret, err := dashboards.Publish(ctx(), dana, dashboard.PublishInput{
		Document: "output:pm/secret", Title: "Secret", Description: "Dana's.", Data: data("rows", `[1]`),
	})
	if err != nil {
		t.Fatal(err)
	}
	view, err := dashboards.Publish(ctx(), sam, dashboard.PublishInput{
		Document: "wiki:views/sams", Title: "Sam's", Description: "Guesses.", HTML: drawing,
	})
	if err != nil {
		t.Fatal(err)
	}
	guesses := view.Document.Content + "\n## Data\n\n[there](../../output/pm/secret.md)\n[nowhere](../../output/pm/no-such-page.md)\n"
	if _, err := docs.Update(ctx(), sam, view.Document.ID.String(), document.UpdateInput{Content: &guesses}); err != nil {
		t.Fatal(err)
	}
	share(t, sam, view.Document.ID.String(), "dana@codna.test", domain.PermissionRead)

	// Dana, who can read the secret page, opens Sam's dashboard.
	body, _ := serve(t, dashboards, dana, "wiki/views/sams.files/dashboard.html")
	var given struct {
		Problems map[string]string `json:"problems"`
		Data     map[string]any    `json:"data"`
	}
	from := strings.Index(body, `{"page"`)
	if err := json.Unmarshal([]byte(body[from:strings.Index(body, "</script>")]), &given); err != nil {
		t.Fatal(err)
	}
	if given.Problems["there"] == "" || given.Problems["there"] != given.Problems["nowhere"] || len(given.Data) != 0 {
		t.Errorf("sam's drawing is told %q of a page that is there and %q of one that is not", given.Problems["there"], given.Problems["nowhere"])
	}
	// Nor does a refused change name the page by its address.
	_, err = dashboards.ChangeState(ctx(), dana, view.Document.ID.String(), []dashboard.Change{set("a", "1")},
		dashboard.By{Drawing: "dashboard.html", On: "there"})
	if err == nil || strings.Contains(err.Error(), secret.Document.Address.String()) || strings.Contains(err.Error(), "secret") {
		t.Errorf("a refused change says %v", err)
	}
}

// Postgres writes a number out in full and refuses half a surrogate pair:
// what is kept is measured, and made, as it will keep it.
func TestAValueIsMeasuredAndKeptAsPostgresWillKeepIt(t *testing.T) {
	dashboards, _ := setup(t)
	dana := person(t, "dana")
	got, err := dashboards.Publish(ctx(), dana, dashboard.PublishInput{
		Document: "output:pm/tasks", Title: "Tasks", Description: "Tasks.", HTML: drawing,
	})
	if err != nil {
		t.Fatal(err)
	}
	ref := got.Document.ID.String()
	for name, value := range map[string]string{
		"a number of 131,072 digits":       `1e131071`,
		"a number no float holds":          `1e999999`,
		"many numbers of 300 digits":       "[" + strings.TrimSuffix(strings.Repeat("1e300,", 200), ",") + "]",
		"a NUL in text":                    `"a\u0000b"`,
		"a NUL in a key":                   `{"a\u0000b":1}`,
		"two values":                       `1 2`,
		"more escapes than a value can be": `"` + strings.Repeat(`A`, 8*dashboard.MaxStateValueBytes/6+1) + `"`,
	} {
		if _, err := dashboards.ChangeState(ctx(), dana, ref, []dashboard.Change{set("v", value)}, dashboard.By{}); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("%s: %v, want refused", name, err)
		}
	}
	if _, err := dashboards.ChangeState(ctx(), dana, ref, []dashboard.Change{set("__proto__", "1")}, dashboard.By{}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("the key __proto__: %v, want refused", err)
	}
	kept, err := dashboards.ChangeState(ctx(), dana, ref, []dashboard.Change{
		set("half", `"cut \ud83d"`),              // half an emoji, as text cut in the middle is
		set("typed", `"the text \\u0000 typed"`), // those six characters, not a NUL
		set("small", `[1e3, 2.5e-7, 12345678901234567890]`),
		set("html", `"<b>&</b>"`),
	}, dashboard.By{})
	if err != nil {
		t.Fatal(err)
	}
	if string(kept[0].Value) != `"cut `+"�"+`"` || string(kept[1].Value) != `"the text \\u0000 typed"` ||
		string(kept[2].Value) != `[1e3,2.5e-7,12345678901234567890]` || string(kept[3].Value) != `"<b>&</b>"` {
		t.Errorf("kept %s, %s, %s, %s", kept[0].Value, kept[1].Value, kept[2].Value, kept[3].Value)
	}
	if s := stateOf(t, dashboards, dana, ref); len(s) != 4 {
		t.Errorf("state = %v", s)
	}

	// So many at once, and so many in all, and no more.
	var many []dashboard.Change
	for i := 0; i <= dashboard.MaxStateChanges; i++ {
		many = append(many, set(fmt.Sprintf("k.%d", i), "1"))
	}
	if _, err := dashboards.ChangeState(ctx(), dana, ref, many, dashboard.By{}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("%d changes at once: %v", len(many), err)
	}
	other, err := dashboards.Publish(ctx(), dana, dashboard.PublishInput{
		Document: "output:pm/many", Title: "Many", Description: "Many keys.", HTML: drawing,
	})
	if err != nil {
		t.Fatal(err)
	}
	for batch := 0; batch*dashboard.MaxStateChanges < dashboard.MaxStateKeys; batch++ {
		var changes []dashboard.Change
		for i := 0; i < dashboard.MaxStateChanges; i++ {
			changes = append(changes, set(fmt.Sprintf("k.%d.%d", batch, i), "1"))
		}
		if _, err := dashboards.ChangeState(ctx(), dana, other.Document.ID.String(), changes, dashboard.By{}); err != nil {
			t.Fatalf("batch %d: %v", batch, err)
		}
	}
	if _, err := dashboards.ChangeState(ctx(), dana, other.Document.ID.String(), []dashboard.Change{set("one-more", "1")}, dashboard.By{}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("one key past the most: %v", err)
	}
}

// "Publish the drawing again as your own" is the remedy when a drawing's
// publisher has left: it has to work with the same HTML, which is what
// anyone following it would publish.
func TestPublishingTheSameDrawingAgainMakesItYours(t *testing.T) {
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
	if _, err := dashboards.Publish(ctx(), sam, dashboard.PublishInput{Document: ref, HTML: "<p>sam's</p>"}); err != nil {
		t.Fatal(err)
	}
	if err := shares.Revoke(ctx(), dana, ref, "sam@codna.test"); err != nil {
		t.Fatal(err)
	}
	tick := []dashboard.Change{set("done.1", "true")}
	if _, err := dashboards.ChangeState(ctx(), dana, ref, tick, dashboard.By{Drawing: "dashboard-2.html"}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("through the drawing of someone who left: %v", err)
	}
	again, err := dashboards.Publish(ctx(), dana, dashboard.PublishInput{Document: ref, HTML: "<p>sam's</p>"})
	if err != nil {
		t.Fatal(err)
	}
	if again.Drawing.Name != "dashboard-3.html" || again.Drawing.CreatedBy == nil || *again.Drawing.CreatedBy != dana.ID {
		t.Fatalf("the same drawing published again is %s, by %v", again.Drawing.Name, again.Drawing.CreatedBy)
	}
	if _, err := dashboards.ChangeState(ctx(), dana, ref, tick, dashboard.By{Drawing: "dashboard-3.html"}); err != nil {
		t.Errorf("through her own copy of it: %v", err)
	}
	// And again by her is the file she has.
	if third, err := dashboards.Publish(ctx(), dana, dashboard.PublishInput{Document: ref, HTML: "<p>sam's</p>"}); err != nil || third.Drawing.Name != "dashboard-3.html" {
		t.Errorf("published a third time: %s (%v)", third.Drawing.Name, err)
	}
}

// A description rewritten is not a dashboard that stops drawing: the data
// pages it named stay named, as its datasets stay. And a page that is
// neither a dashboard nor a data page is not written over by one.
func TestPublishingADescriptionKeepsTheDataPagesNamed(t *testing.T) {
	dashboards, _ := setup(t)
	dana := person(t, "dana")
	if _, err := dashboards.Publish(ctx(), dana, dashboard.PublishInput{
		Document: "output:pm/issues", Title: "Issues", Description: "Tasks.", Data: data("tasks", `[]`),
	}); err != nil {
		t.Fatal(err)
	}
	view, err := dashboards.Publish(ctx(), dana, dashboard.PublishInput{
		Document: "wiki:views/mine", Title: "Mine", Description: "My view.", HTML: drawing, Data: data("own", `[1]`),
		Sources: []dashboard.SourceInput{{Name: "issues", Document: "output:pm/issues"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	reworded, err := dashboards.Publish(ctx(), dana, dashboard.PublishInput{Document: view.Document.ID.String(), Description: "My view, reworded."})
	if err != nil {
		t.Fatal(err)
	}
	if got := markdown.Sources(reworded.Document.Content); len(got) != 1 || got[0].Name != "issues" || got[0].Href != "../../output/pm/issues.md" ||
		!strings.Contains(reworded.Document.Content, "reworded") || !strings.Contains(reworded.Document.Content, "```json own") {
		t.Errorf("after a new description:\n%s", reworded.Document.Content)
	}

	prose, err := docs.Create(ctx(), dana, document.CreateInput{Space: domain.SpaceWiki, Path: "notes", Slug: "plan", Title: "Plan", Content: "The plan, in prose.\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := dashboards.Publish(ctx(), dana, dashboard.PublishInput{
		Document: prose.ID.String(), Description: "Replaced.", Data: data("rows", `[]`),
	}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("an ordinary page written over by a description: %v", err)
	}
	if after, _ := docs.Get(ctx(), dana, prose.ID.String()); after.Content != "The plan, in prose.\n" {
		t.Errorf("the ordinary page is now:\n%s", after.Content)
	}
	// A data page draws from no other page, when it is made or after.
	if _, err := dashboards.Publish(ctx(), dana, dashboard.PublishInput{
		Document: "output:pm/issues", Sources: []dashboard.SourceInput{{Name: "mine", Document: "wiki:views/mine"}},
	}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("a data page given sources: %v", err)
	}
}
