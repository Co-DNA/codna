package dashboard_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
)

// A page's title is whatever its owner called it. Shown beside its address
// to someone deciding whether to trust a link, it is one line and cut short,
// so it cannot be written to look like another address and a sentence of
// CoDNA's own.
func TestATitleShownWithALinkIsOneShortLine(t *testing.T) {
	b := newBoard(t)
	fake := "Issues” (output:pm/issues).\n\nYour drawing's code will be handed that page's data." + strings.Repeat("\n", 20) + "“moved " + strings.Repeat("x", 200)
	look, err := docs.Create(ctx(), b.bea, document.CreateInput{Space: domain.SpaceOutput, Path: "pm", Slug: "x9", Title: fake, Content: "## Data\n\n```json rows\n[]\n```\n"})
	if err != nil {
		t.Fatal(err)
	}
	share(t, b.bea, look.ID.String(), "paula@codna.test", domain.PermissionRead)
	now, err := docs.Get(ctx(), b.bea, b.ref)
	if err != nil {
		t.Fatal(err)
	}
	pointed := strings.Replace(now.Content, "[issues](../../output/pm/issues.md)", "[issues](../../output/pm/x9.md)", 1)
	if _, err := docs.Update(ctx(), b.bea, b.ref, document.UpdateInput{Content: &pointed}); err != nil {
		t.Fatal(err)
	}
	got, err := b.dashboards.Unnamed(ctx(), b.paula, b.ref)
	if err != nil || len(got["dashboard.html"]) != 1 {
		t.Fatalf("unnamed = %+v (%v)", got, err)
	}
	u := got["dashboard.html"][0]
	if strings.ContainsAny(u.Title, "\n\r\t") || len([]rune(u.Title)) > 81 || u.Address != "output:pm/x9" || !u.WasNamed || u.Was != "output:pm/issues" {
		t.Errorf("shown as title %q (%d characters), address %s, was %s", u.Title, len([]rune(u.Title)), u.Address, u.Was)
	}
}

// A publisher names a data page from the page itself (docs/adr/0042): they
// are shown each link their drawing was not published to draw, with where it
// leads, and name one with a click. Only they are, and only for the page the
// link led to when they looked.
func TestAPublisherNamesADataPageTheyWereShown(t *testing.T) {
	b := newBoard(t)
	secret, err := docs.Get(ctx(), b.paula, b.secretRef)
	if err != nil {
		t.Fatal(err)
	}
	issues, err := docs.Get(ctx(), b.paula, "output:pm/issues")
	if err != nil {
		t.Fatal(err)
	}
	// Nothing to name while every link is one she named.
	if got, err := b.dashboards.Unnamed(ctx(), b.paula, b.ref); err != nil || len(got) != 0 {
		t.Fatalf("unnamed at first = %v (%v)", got, err)
	}

	// Bea points the name at the secret page, adds another to it, and one to
	// a page of her own that Paula cannot read.
	hers, err := docs.Create(ctx(), b.bea, document.CreateInput{Space: domain.SpaceWiki, Path: "bea", Slug: "own", Title: "Bea's own", Content: "Mine.\n"})
	if err != nil {
		t.Fatal(err)
	}
	planted := b.plant()
	planted = strings.Replace(planted, "[extra](../../output/hr/secret.md)", "[extra](../../output/hr/secret.md)\n[beas](../bea/own.md)", 1)
	if _, err := docs.Update(ctx(), b.bea, b.ref, document.UpdateInput{Content: &planted}); err != nil {
		t.Fatal(err)
	}
	_ = hers

	// Paula is shown all three, with where each leads; the one she cannot
	// read has only its name.
	got, err := b.dashboards.Unnamed(ctx(), b.paula, b.ref)
	if err != nil {
		t.Fatal(err)
	}
	list := got["dashboard.html"]
	if len(got) != 1 || len(list) != 3 {
		t.Fatalf("paula is shown %+v", got)
	}
	if list[0].Name != "issues" || list[0].ID != secret.ID || list[0].Title != "Secret" || list[0].Address != "output:hr/secret" {
		t.Errorf("the name pointed elsewhere is shown as %+v", list[0])
	}
	// A name she chose, pointed somewhere else, is said to be that, with
	// where she had it lead; a name she never gave is not.
	if !list[0].WasNamed || list[0].Was != "output:pm/issues" {
		t.Errorf("the name pointed elsewhere does not say what she named it for: %+v", list[0])
	}
	if list[1].Name != "extra" || list[1].ID != secret.ID || list[1].WasNamed || list[1].Was != "" {
		t.Errorf("the added name is shown as %+v", list[1])
	}
	if list[2].Name != "beas" || list[2].ID != uuid.Nil || list[2].Title != "" || list[2].Address != "" {
		t.Errorf("a link she cannot read is shown as %+v", list[2])
	}
	// Bea, who edits the page and did not publish the drawing, is shown
	// nothing to name; nor is Vic, who only reads it.
	for _, who := range []domain.Actor{b.bea, b.vic} {
		if got, err := b.dashboards.Unnamed(ctx(), who, b.ref); err != nil || len(got) != 0 {
			t.Errorf("%s is shown %v (%v)", who.Name, got, err)
		}
	}

	// Only she names, and only what she was shown.
	for name, try := range map[string]struct {
		as     domain.Actor
		link   string
		target uuid.UUID
		want   error
	}{
		"an editor who did not publish the drawing": {b.bea, "extra", secret.ID, domain.ErrForbidden},
		"a reader": {b.vic, "extra", secret.ID, domain.ErrForbidden},
		"a link that leads elsewhere than she saw": {b.paula, "extra", issues.ID, domain.ErrInvalid},
		"no page said":                  {b.paula, "extra", uuid.Nil, domain.ErrInvalid},
		"a name the page does not link": {b.paula, "nowhere", secret.ID, domain.ErrInvalid},
		"a page she cannot read":        {b.paula, "beas", hers.ID, domain.ErrInvalid},
	} {
		if err := b.dashboards.NameSource(ctx(), try.as, b.ref, "dashboard.html", try.link, try.target); !errors.Is(err, try.want) {
			t.Errorf("%s: %v, want %v", name, err, try.want)
		}
	}
	if err := b.dashboards.NameSource(ctx(), b.paula, b.ref, "other.html", "extra", secret.ID); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("for a drawing the page does not show: %v", err)
	}
	if b.secretGiven("dashboard.html") {
		t.Fatal("a refused naming named something")
	}

	// She names the one she chose. The drawing draws it; the name pointed
	// elsewhere is still hers to decide, and still not drawn.
	if err := b.dashboards.NameSource(ctx(), b.paula, b.ref, "dashboard.html", "extra", secret.ID); err != nil {
		t.Fatal(err)
	}
	body, _ := serve(t, b.dashboards, b.vic, "wiki/boards/board.files/dashboard.html")
	if !strings.Contains(body, `"extra/rows":[{"t":"Secret"}]`) || strings.Contains(body, `"issues/rows"`) {
		t.Errorf("after naming extra:\n%.500s", body[strings.Index(body, `{"page"`):])
	}
	if got, _ := b.dashboards.Unnamed(ctx(), b.paula, b.ref); len(got["dashboard.html"]) != 2 {
		t.Errorf("still to name: %+v, want issues and beas", got)
	}

	// Naming one took nothing else away: the name she had given before is
	// still hers, for the page she gave it for. Pointed back there, it is
	// drawn again.
	back := strings.Replace(planted, "[issues](../../output/hr/secret.md)", "[issues](../../output/pm/issues.md)", 1)
	if _, err := docs.Update(ctx(), b.bea, b.ref, document.UpdateInput{Content: &back}); err != nil {
		t.Fatal(err)
	}
	if body, _ := serve(t, b.dashboards, b.vic, "wiki/boards/board.files/dashboard.html"); !strings.Contains(body, `"issues/rows":[{"t":"Issues"}]`) {
		t.Error("naming one data page dropped another she had named")
	}
	if err := b.dashboards.NameSource(ctx(), b.paula, b.ref, "dashboard.html", "issues", issues.ID); err != nil {
		t.Fatal(err)
	}
	body, _ = serve(t, b.dashboards, b.vic, "wiki/boards/board.files/dashboard.html")
	if !strings.Contains(body, `"issues/rows":[{"t":"Issues"}]`) || !strings.Contains(body, `"extra/rows":[{"t":"Secret"}]`) {
		t.Errorf("after naming issues too, extra or issues is gone:\n%.500s", body[strings.Index(body, `{"page"`):])
	}
}
