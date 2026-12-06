package dashboard_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/dashboard"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
)

// What the review before deploying found (docs/adr/0042, "Reviewed on
// 2026-11-11"): the ways a link someone planted in a page could still come
// to be named for a drawing.

type board struct {
	t          *testing.T
	dashboards *dashboard.Service
	paula      domain.Actor // publishes; reads everything
	bea        domain.Actor // edits the board's page; cannot read the secret page
	vic        domain.Actor // looks; reads everything
	ref        string
	content    string
	secretRef  string
}

// newBoard is Paula's board drawing output:pm/issues, with Bea let in to
// edit it and a secret page Bea cannot read.
func newBoard(t *testing.T) *board {
	t.Helper()
	dashboards, _ := setup(t)
	b := &board{t: t, dashboards: dashboards, paula: person(t, "paula"), bea: person(t, "bea"), vic: person(t, "vic")}
	for address, title := range map[string]string{"output:pm/issues": "Issues", "output:hr/secret": "Secret"} {
		got, err := dashboards.Publish(ctx(), b.paula, dashboard.PublishInput{
			Document: address, Title: title, Description: title + ".", Data: data("rows", `[{"t":"`+title+`"}]`),
		})
		if err != nil {
			t.Fatal(err)
		}
		share(t, b.paula, got.Document.ID.String(), "vic@codna.test", domain.PermissionWrite)
		if title == "Secret" {
			b.secretRef = got.Document.ID.String()
		} else {
			share(t, b.paula, got.Document.ID.String(), "bea@codna.test", domain.PermissionRead)
		}
	}
	made, err := dashboards.Publish(ctx(), b.paula, dashboard.PublishInput{
		Document: "wiki:boards/board", Title: "Board", Description: "The board.", HTML: drawing,
		Sources: []dashboard.SourceInput{{Name: "issues", Document: "output:pm/issues"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	b.ref, b.content = made.Document.ID.String(), made.Document.Content
	share(t, b.paula, b.ref, "bea@codna.test", domain.PermissionWrite)
	share(t, b.paula, b.ref, "vic@codna.test", domain.PermissionRead)
	return b
}

// plant is Bea pointing the board's name at the secret page and adding
// another to it, by editing the page.
func (b *board) plant() string {
	b.t.Helper()
	now, err := docs.Get(ctx(), b.bea, b.ref)
	if err != nil {
		b.t.Fatal(err)
	}
	planted := strings.Replace(now.Content, "[issues](../../output/pm/issues.md)",
		"[issues](../../output/hr/secret.md)\n[extra](../../output/hr/secret.md)", 1)
	if planted == now.Content {
		b.t.Fatalf("the page is not as expected:\n%s", now.Content)
	}
	after, err := docs.Update(ctx(), b.bea, b.ref, document.UpdateInput{Content: &planted})
	if err != nil {
		b.t.Fatal(err)
	}
	return after.Content
}

// secretGiven says whether Vic's view of the board's drawing is handed the
// secret page.
func (b *board) secretGiven(file string) bool {
	b.t.Helper()
	body, _ := serve(b.t, b.dashboards, b.vic, "wiki/boards/board.files/"+file)
	return strings.Contains(body, `"t":"Secret"`)
}

// An AI tool reads a page, rewords it, and publishes the text back. The
// text holds whatever links are in the page: sending it back names none.
func TestAPublisherSendingThePagesTextBackNamesNoLinkInIt(t *testing.T) {
	b := newBoard(t)
	planted := b.plant()
	description := planted[:strings.Index(planted, "![")] + "Reworded a little.\n\n" + planted[strings.Index(planted, "!["):]
	again, err := b.dashboards.Publish(ctx(), b.paula, dashboard.PublishInput{Document: b.ref, Description: description})
	if err != nil {
		t.Fatal(err)
	}
	if b.secretGiven("dashboard.html") {
		t.Error("the secret page was handed to paula's drawing after she sent the page's text back")
	}
	if len(again.Unnamed) != 2 {
		t.Errorf("paula is told of %v, want issues and extra", again.Unnamed)
	}
	if _, err := b.dashboards.ChangeState(ctx(), b.vic, b.ref, []dashboard.Change{set("done.1", "true")},
		dashboard.By{Drawing: "dashboard.html", On: "issues"}); err == nil {
		t.Error("a tick went to the page the name was pointed at")
	}
	if s := stateOf(t, b.dashboards, b.paula, b.secretRef); len(s) != 0 {
		t.Errorf("the secret page keeps %v", s)
	}

	// On a new page too: a link in the description is a link, and a name
	// is given as sources.
	fresh, err := b.dashboards.Publish(ctx(), b.paula, dashboard.PublishInput{
		Document: "wiki:boards/fresh", Title: "Fresh", HTML: drawing,
		Description: "Copied from somewhere.\n\n## Data\n\n[secret](../../output/hr/secret.md)\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	if body, _ := serve(t, b.dashboards, b.paula, "wiki/boards/fresh.files/dashboard.html"); strings.Contains(body, `"t":"Secret"`) || len(fresh.Unnamed) != 1 {
		t.Errorf("a link in a new page's description was named (unnamed = %v)", fresh.Unnamed)
	}
}

// Taking a drawing whose publisher has gone gives its code no more than it
// had: the data pages they had named, not every link in the page.
func TestTakingADrawingNamesOnlyWhatItsPublisherHadNamed(t *testing.T) {
	b := newBoard(t)
	// Bea publishes her own drawing on the board, naming what she can read,
	// and plants a link to what she cannot.
	hers, err := b.dashboards.Publish(ctx(), b.bea, dashboard.PublishInput{
		Document: b.ref, HTML: "<p>bea's</p>", Sources: []dashboard.SourceInput{{Name: "issues", Document: "output:pm/issues"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	planted := strings.Replace(hers.Document.Content, "[issues](../../output/pm/issues.md)",
		"[issues](../../output/pm/issues.md)\n[payroll](../../output/hr/secret.md)", 1)
	if _, err := docs.Update(ctx(), b.bea, b.ref, document.UpdateInput{Content: &planted}); err != nil {
		t.Fatal(err)
	}
	if b.secretGiven(hers.Drawing.Name) {
		t.Fatal("bea's drawing was handed a page she cannot read")
	}
	// She loses the page, and Paula takes the drawing.
	if err := shares.Revoke(ctx(), b.paula, b.ref, "bea@codna.test"); err != nil {
		t.Fatal(err)
	}
	taken, err := b.dashboards.Adopt(ctx(), b.paula, b.ref, hers.Drawing.Name)
	if err != nil {
		t.Fatal(err)
	}
	if b.secretGiven(taken.Drawing.Name) {
		t.Error("taking the drawing named the link bea planted: her code is handed the secret page")
	}
	if len(taken.Unnamed) != 1 || taken.Unnamed[0] != "payroll" {
		t.Errorf("paula is told of %v, want payroll", taken.Unnamed)
	}
	if body, _ := serve(t, b.dashboards, b.vic, "wiki/boards/board.files/"+taken.Drawing.Name); !strings.Contains(body, `"issues/rows":[{"t":"Issues"}]`) {
		t.Error("what bea had named, and paula can read, did not come with the drawing")
	}

	// A publisher taking their own drawing names nothing new either.
	b2 := newBoard(t)
	b2.plant()
	if _, err := b2.dashboards.Adopt(ctx(), b2.paula, b2.ref, "dashboard.html"); err != nil {
		t.Fatal(err)
	}
	if b2.secretGiven("dashboard.html") {
		t.Error("a publisher taking their own drawing named the links planted in its page")
	}
}

// A name taken back stays taken back: the page pointed at the older drawing
// again does not bring it with it.
func TestANameTakenBackIsNotBroughtBackByAnOlderDrawing(t *testing.T) {
	b := newBoard(t)
	if _, err := b.dashboards.Publish(ctx(), b.paula, dashboard.PublishInput{
		Document: b.ref, Sources: []dashboard.SourceInput{{Name: "payroll", Document: "output:hr/secret"}},
	}); err != nil {
		t.Fatal(err)
	}
	if !b.secretGiven("dashboard.html") {
		t.Fatal("paula's first drawing was not given what she named")
	}
	// A second drawing, published without it.
	v2, err := b.dashboards.Publish(ctx(), b.paula, dashboard.PublishInput{
		Document: b.ref, HTML: drawing + "<!-- v2 -->", Sources: []dashboard.SourceInput{{Name: "payroll"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if b.secretGiven(v2.Drawing.Name) {
		t.Fatal("the second drawing is given a name taken out")
	}
	// Bea points the page back at the first, and writes the link in again.
	back := strings.Replace(v2.Document.Content, v2.Drawing.Href(), "board.files/dashboard.html", 1)
	back = strings.Replace(back, "[issues](../../output/pm/issues.md)", "[issues](../../output/pm/issues.md)\n[payroll](../../output/hr/secret.md)", 1)
	if _, err := docs.Update(ctx(), b.bea, b.ref, document.UpdateInput{Content: &back}); err != nil {
		t.Fatal(err)
	}
	if b.secretGiven("dashboard.html") {
		t.Error("the older drawing, shown again, drew a page its publisher had taken out")
	}
}

// A drawing that is not run is told nothing and changes nothing, in a tab
// that had it open before its publisher lost the page too.
func TestAHeldDrawingIsToldAndChangesNothing(t *testing.T) {
	b := newBoard(t)
	hers, err := b.dashboards.Publish(ctx(), b.bea, dashboard.PublishInput{
		Document: b.ref, HTML: "<p>bea's</p>", Sources: []dashboard.SourceInput{{Name: "issues", Document: "output:pm/issues"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if given, err := b.dashboards.SourceStates(ctx(), b.vic, b.ref, hers.Drawing.Name); err != nil || len(given) != 1 || given[0].Problem != "" {
		t.Fatalf("while bea can read the page: %+v (%v)", given, err)
	}
	if err := shares.Revoke(ctx(), b.paula, b.ref, "bea@codna.test"); err != nil {
		t.Fatal(err)
	}
	if given, err := b.dashboards.SourceStates(ctx(), b.vic, b.ref, hers.Drawing.Name); err != nil || len(given) != 0 {
		t.Errorf("a held drawing is told of its data pages: %+v (%v)", given, err)
	}
	_, err = b.dashboards.ChangeState(ctx(), b.vic, b.ref, []dashboard.Change{set("done.1", "true")},
		dashboard.By{Drawing: hers.Drawing.Name, On: "issues"})
	if !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("a held drawing changed what a data page keeps: %v", err)
	}
}

// The drawing taken is the one asked for, and the page's other drawings are
// left as they are.
func TestTheDrawingTakenIsTheOneNamed(t *testing.T) {
	dashboards, _ := setup(t)
	dana := person(t, "dana")
	sam := person(t, "sam")
	made, err := dashboards.Publish(ctx(), dana, dashboard.PublishInput{
		Document: "wiki:pm/two", Title: "Two", Description: "Two drawings.", HTML: "<p>dana's</p>",
	})
	if err != nil {
		t.Fatal(err)
	}
	ref := made.Document.ID.String()
	share(t, dana, ref, "sam@codna.test", domain.PermissionWrite)
	// Sam publishes a second drawing; the page then shows both.
	sams, err := dashboards.Publish(ctx(), sam, dashboard.PublishInput{Document: ref, HTML: "<p>sam's</p>"})
	if err != nil {
		t.Fatal(err)
	}
	both := "Two drawings.\n\n![One](two.files/dashboard.html)\n\n![Two](two.files/" + sams.Drawing.Name + ")\n"
	if _, err := docs.Update(ctx(), dana, ref, document.UpdateInput{Content: &both}); err != nil {
		t.Fatal(err)
	}
	if err := shares.Revoke(ctx(), dana, ref, "sam@codna.test"); err != nil {
		t.Fatal(err)
	}
	held, err := dashboards.Held(ctx(), dana, ref)
	if err != nil || len(held) != 1 || held[sams.Drawing.Name] == "" {
		t.Fatalf("held = %v (%v), want sam's", held, err)
	}
	taken, err := dashboards.Adopt(ctx(), dana, ref, sams.Drawing.Name)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(taken.Document.Content, "![One](two.files/dashboard.html)") ||
		!strings.Contains(taken.Document.Content, "![Two](two.files/"+taken.Drawing.Name+")") || taken.Drawing.Name == sams.Drawing.Name {
		t.Errorf("after taking sam's:\n%s", taken.Document.Content)
	}
	if held, err := dashboards.Held(ctx(), dana, ref); err != nil || len(held) != 0 {
		t.Errorf("held after taking it = %v (%v)", held, err)
	}
	if _, err := dashboards.Adopt(ctx(), dana, ref, "no-such.html"); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("taking a drawing the page does not show: %v", err)
	}
}

// A page can spell a drawing's href another way than publishing writes it.
// The drawing is found by what the href leads to, and taken all the same.
func TestADrawingSpelledAnotherWayIsStillTaken(t *testing.T) {
	dashboards, _ := setup(t)
	dana := person(t, "dana")
	sam := person(t, "sam")
	made, err := dashboards.Publish(ctx(), dana, dashboard.PublishInput{
		Document: "wiki:pm/spelled", Title: "Spelled", Description: "A drawing.", HTML: "<p>dana's</p>",
	})
	if err != nil {
		t.Fatal(err)
	}
	ref := made.Document.ID.String()
	share(t, dana, ref, "sam@codna.test", domain.PermissionWrite)
	sams, err := dashboards.Publish(ctx(), sam, dashboard.PublishInput{Document: ref, HTML: "<p>sam's</p>"})
	if err != nil {
		t.Fatal(err)
	}
	spelled := "A drawing.\n\n![Spelled](./spelled.files/" + sams.Drawing.Name + ")\n"
	if _, err := docs.Update(ctx(), dana, ref, document.UpdateInput{Content: &spelled}); err != nil {
		t.Fatal(err)
	}
	if err := shares.Revoke(ctx(), dana, ref, "sam@codna.test"); err != nil {
		t.Fatal(err)
	}
	taken, err := dashboards.Adopt(ctx(), dana, ref, sams.Drawing.Name)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(taken.Document.Content, "(spelled.files/"+taken.Drawing.Name+")") || taken.Drawing.Name == sams.Drawing.Name {
		t.Errorf("after taking it:\n%s", taken.Document.Content)
	}
	if held, err := dashboards.Held(ctx(), dana, ref); err != nil || len(held) != 0 {
		t.Errorf("held after taking it = %v (%v)", held, err)
	}
}
