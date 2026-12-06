package markdown_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/markdown"
)

func addr(t *testing.T, s string) domain.Address {
	t.Helper()
	a, err := domain.ParseAddress(s)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// nowhere is a locate for a knowledge base where nothing has moved: every
// address is where it was written.
func nowhere(a domain.Address) (domain.Address, error) { return a, nil }

// targets lists what each internal link in body names, read from at.
func targets(at domain.Address, body string) []string {
	var out []string
	for _, l := range markdown.InternalLinks(markdown.ExtractLinks(at, body)) {
		out = append(out, l.Target.String())
	}
	return out
}

func TestRebaseLinksKeepsWhatAMovedDocumentLinksTo(t *testing.T) {
	cases := []struct {
		name     string
		from, to string
		href     string
		want     string
	}{
		// The case that went wrong: one level deeper.
		{"deeper", "wiki:a/page", "wiki:b/c/page", "../notes/y.md", "../../notes/y.md"},
		{"shallower", "wiki:b/c/page", "wiki:a/page", "../../notes/y.md", "../notes/y.md"},
		{"to the root", "wiki:a/page", "wiki:page", "../notes/y.md", "./notes/y.md"},
		{"from the root", "wiki:page", "wiki:a/b/page", "notes/y.md", "../../notes/y.md"},
		{"into another space", "wiki:a/page", "output:reports/page", "../notes/y.md", "../../wiki/notes/y.md"},
		{"a sibling, after a change of parent", "wiki:a/page", "wiki:b/page", "./sibling.md", "../a/sibling.md"},
		{"a sibling written without ./", "wiki:a/page", "wiki:b/page", "sibling.md", "../a/sibling.md"},
		{"keeps its fragment", "wiki:a/page", "wiki:b/c/page", "../notes/y.md#install", "../../notes/y.md#install"},
		{"keeps its query", "wiki:a/page", "wiki:b/c/page", "../notes/y.md?v=2", "../../notes/y.md?v=2"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			from, to := addr(t, tc.from), addr(t, tc.to)
			body := "See [y](" + tc.href + ") for more.\n"

			got, n, err := markdown.RebaseLinks(body, from, to, nowhere)
			if err != nil {
				t.Fatal(err)
			}
			if want := "See [y](" + tc.want + ") for more.\n"; got != want || n != 1 {
				t.Errorf("rebased to %q (%d), want %q", got, n, want)
			}
			if before, after := targets(from, body), targets(to, got); strings.Join(before, ",") != strings.Join(after, ",") {
				t.Errorf("now names %v, named %v before the move", after, before)
			}
		})
	}
}

func TestRebaseLinksLeavesAloneWhatTheMoveDoesNotBreak(t *testing.T) {
	from, to := addr(t, "wiki:a/page"), addr(t, "wiki:b/c/page")
	body := strings.Join([]string{
		"A [site](https://example.com/notes/y.md) and [mail](mailto:x@example.com).",
		"A [root-relative link](/wiki/notes/y.md) means the same from anywhere.",
		"A [heading](#install) in this page.",
		"An ![image](../img/diagram.png) and an ![odd one](../notes/y.md).",
		"Inline `[code](../notes/y.md)` is an example, not a link.",
		"A [pdf](../files/spec.pdf) is not a document.",
		"",
		"```markdown",
		"[fenced](../notes/y.md)",
		"```",
		"",
		"    [indented](../notes/y.md)",
		"",
	}, "\n")

	got, n, err := markdown.RebaseLinks(body, from, to, nowhere)
	if err != nil {
		t.Fatal(err)
	}
	if got != body || n != 0 {
		t.Errorf("rewrote %d links:\n%s", n, got)
	}
}

func TestRebaseLinksWithinAFolder(t *testing.T) {
	// Renaming in place changes no folder, so a link elsewhere means what it
	// meant. A link to the page itself follows it to its new name.
	from, to := addr(t, "wiki:a/page"), addr(t, "wiki:a/renamed")
	body := "[y](../notes/y.md), [sibling](./sibling.md), [top](./page.md#top)\n"

	got, n, err := markdown.RebaseLinks(body, from, to, nowhere)
	if err != nil {
		t.Fatal(err)
	}
	if want := "[y](../notes/y.md), [sibling](./sibling.md), [top](./renamed.md#top)\n"; got != want || n != 1 {
		t.Errorf("got %q (%d), want %q", got, n, want)
	}
}

func TestRebaseLinksFollowsTheSelfLinkAcrossFolders(t *testing.T) {
	from, to := addr(t, "wiki:a/page"), addr(t, "wiki:b/c/page")
	got, _, err := markdown.RebaseLinks("[top](page.md#top)\n", from, to, nowhere)
	if err != nil {
		t.Fatal(err)
	}
	if want := "[top](./page.md#top)\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestRebaseLinksPointsAtWhereATargetLivesNow(t *testing.T) {
	// The target moved away earlier, and the link still names its old
	// address. Being rewritten anyway, it is pointed at where the target is.
	from, to := addr(t, "wiki:a/page"), addr(t, "wiki:b/page")
	moved := addr(t, "wiki:a/old")
	locate := func(a domain.Address) (domain.Address, error) {
		if a == moved {
			return addr(t, "wiki:z/new"), nil
		}
		return a, nil
	}

	got, _, err := markdown.RebaseLinks("[old](./old.md#part)\n", from, to, locate)
	if err != nil {
		t.Fatal(err)
	}
	if want := "[old](../z/new.md#part)\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestRebaseLinksKeepsADanglingLinksAddress(t *testing.T) {
	// Nothing lives at wiki:a/planned yet. The link keeps naming it, so it
	// still resolves the day somebody writes it.
	from, to := addr(t, "wiki:a/page"), addr(t, "wiki:b/c/page")
	got, _, err := markdown.RebaseLinks("[plan](./planned.md)\n", from, to, nowhere)
	if err != nil {
		t.Fatal(err)
	}
	if want := "[plan](../../a/planned.md)\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := targets(to, got); len(got) != 1 || got[0] != "wiki:a/planned" {
		t.Errorf("names %v, want wiki:a/planned", got)
	}
}

func TestRebaseLinksRewritesOnlyTheDestination(t *testing.T) {
	from, to := addr(t, "wiki:a/page"), addr(t, "wiki:b/c/page")
	cases := []struct{ name, body, want string }{
		{"title", `[y](../notes/y.md "The Y page")`, `[y](../../notes/y.md "The Y page")`},
		{"angle brackets", `[y](<../notes/y.md>)`, `[y](<../../notes/y.md>)`},
		{"emphasis in the text", `[*the* y](../notes/y.md)`, `[*the* y](../../notes/y.md)`},
		{"an image as the text", `[![badge](b.png)](../notes/y.md)`, `[![badge](b.png)](../../notes/y.md)`},
		{"twice on a line", `[y](../notes/y.md) and [y again](../notes/y.md)`, `[y](../../notes/y.md) and [y again](../../notes/y.md)`},
		{"in a list", "- [y](../notes/y.md)\n- [z](../notes/z.md)", "- [y](../../notes/y.md)\n- [z](../../notes/z.md)"},
		{"in a quote", "> see [y](../notes/y.md)\n> and [z](../notes/z.md)", "> see [y](../../notes/y.md)\n> and [z](../../notes/z.md)"},
		{"in a table", "| a |\n|---|\n| [y](../notes/y.md) |", "| a |\n|---|\n| [y](../../notes/y.md) |"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, _, err := markdown.RebaseLinks(tc.body+"\n", from, to, nowhere)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want+"\n" {
				t.Errorf("got  %q\nwant %q", got, tc.want+"\n")
			}
		})
	}
}

func TestRebaseLinksRewritesAReferenceDefinitionOnce(t *testing.T) {
	from, to := addr(t, "wiki:a/page"), addr(t, "wiki:b/c/page")
	body := "Read [y][notes] and then [y again][notes].\n\n[notes]: ../notes/y.md \"Notes\"\n"

	got, n, err := markdown.RebaseLinks(body, from, to, nowhere)
	if err != nil {
		t.Fatal(err)
	}
	want := "Read [y][notes] and then [y again][notes].\n\n[notes]: ../../notes/y.md \"Notes\"\n"
	if got != want || n != 1 {
		t.Errorf("got %q (%d), want %q", got, n, want)
	}
}

func TestRebaseLinksLeavesALinkThatNeverNamedADocument(t *testing.T) {
	// From wiki:page, "../../x.md" climbs out of the knowledge base: it named
	// nothing before the move, and the move does not make it name something.
	from, to := addr(t, "wiki:page"), addr(t, "wiki:a/b/page")
	body := "[out](../../x.md)\n"
	got, n, err := markdown.RebaseLinks(body, from, to, nowhere)
	if err != nil {
		t.Fatal(err)
	}
	if got != body || n != 0 {
		t.Errorf("got %q (%d), want it untouched", got, n)
	}
}

func TestRebaseLinksReportsALookupFailure(t *testing.T) {
	failed := errors.New("database went away")
	_, _, err := markdown.RebaseLinks("[y](../notes/y.md)\n",
		addr(t, "wiki:a/page"), addr(t, "wiki:b/c/page"),
		func(domain.Address) (domain.Address, error) { return domain.Address{}, failed })
	if !errors.Is(err, failed) {
		t.Errorf("err = %v, want the lookup's failure", err)
	}
}

// A page's files are linked like pages are (docs/adr/0015): its own follow
// it, and another page's are still reached from the new folder.
func TestRebaseLinksToFiles(t *testing.T) {
	cases := []struct {
		name     string
		from, to string
		body     string
		want     string
	}{
		{"its own image, on a new slug", "wiki:a/onboarding", "wiki:a/setup",
			"![diagram](onboarding.files/diagram.png)", "![diagram](setup.files/diagram.png)"},
		{"its own image, in a new folder", "wiki:a/onboarding", "wiki:b/c/onboarding",
			"![diagram](onboarding.files/diagram.png)", "![diagram](onboarding.files/diagram.png)"},
		{"its own image, in a new folder on a new slug", "wiki:a/onboarding", "wiki:b/setup",
			"![d](./onboarding.files/d.png#x)", "![d](setup.files/d.png#x)"},
		{"its own PDF, linked", "wiki:a/onboarding", "wiki:a/setup",
			"The [contract](onboarding.files/contract.pdf).", "The [contract](setup.files/contract.pdf)."},
		{"another page's image", "wiki:a/page", "wiki:b/c/page",
			"![flow](../ops/deploy.files/flow.webp)", "![flow](../../ops/deploy.files/flow.webp)"},
		{"a neighbour's image, after a change of parent", "wiki:a/page", "wiki:b/page",
			"![x](deploy.files/x.png)", "![x](../a/deploy.files/x.png)"},
		{"root-relative stays", "wiki:a/page", "wiki:b/page",
			"![x](/wiki/a/deploy.files/x.png)", "![x](/wiki/a/deploy.files/x.png)"},
		{"an image of nothing stays", "wiki:a/onboarding", "wiki:b/setup",
			"![x](img/x.png) and ![y](onboarding.png)", "![x](img/x.png) and ![y](onboarding.png)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			from, to := addr(t, tc.from), addr(t, tc.to)
			got, _, err := markdown.RebaseLinks(tc.body+"\n", from, to, nowhere)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want+"\n" {
				t.Errorf("got %q, want %q", got, tc.want+"\n")
			}
		})
	}
}

// A file of a page that has itself moved is pointed at where that page is now.
func TestRebaseLinksToAMovedPagesFile(t *testing.T) {
	from, to := addr(t, "wiki:a/page"), addr(t, "wiki:b/page")
	moved := func(a domain.Address) (domain.Address, error) {
		if a.String() == "wiki:a/deploy" {
			return addr(t, "wiki:ops/deploy-runbook"), nil
		}
		return a, nil
	}
	got, n, err := markdown.RebaseLinks("![x](deploy.files/x.png)\n", from, to, moved)
	if err != nil {
		t.Fatal(err)
	}
	if want := "![x](../ops/deploy-runbook.files/x.png)\n"; got != want || n != 1 {
		t.Errorf("got %q (%d), want %q", got, n, want)
	}
}
