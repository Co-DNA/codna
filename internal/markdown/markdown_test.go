package markdown_test

import (
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/markdown"
)

var source = domain.Address{Space: domain.SpaceWiki, Path: "engineering/onboarding", Slug: "laptop-setup"}

func TestExtractLinks(t *testing.T) {
	body := `# Laptop Setup

See the [onboarding guide](../onboarding.md) first, then the
[VPN notes](vpn-access.md). External docs are at
[example](https://example.com/guide.md).

![a diagram](diagram.png)

The [onboarding guide](../onboarding.md) is worth re-reading.

` + "```bash\n# not a link: [fake](../evil.md)\ncurl https://x\n```" + `

A [planned page](./payroll-2027.md) that does not exist yet.
`

	links := markdown.ExtractLinks(source, body)
	byHref := map[string]markdown.Link{}
	for _, l := range links {
		byHref[l.Href] = l
	}

	t.Run("links inside fenced code are not edges", func(t *testing.T) {
		if _, found := byHref["../evil.md"]; found {
			t.Error("extracted a link from inside a fenced code block")
		}
	})

	t.Run("images are not edges", func(t *testing.T) {
		if _, found := byHref["diagram.png"]; found {
			t.Error("an image was treated as a link")
		}
	})

	t.Run("external links are not internal", func(t *testing.T) {
		l, found := byHref["https://example.com/guide.md"]
		if !found {
			t.Fatal("external link was dropped entirely; it should be present but not internal")
		}
		if l.Internal {
			t.Error("an external URL was marked internal")
		}
	})

	t.Run("repeated hrefs are counted once with occurrences", func(t *testing.T) {
		l := byHref["../onboarding.md"]
		if l.Occurrences != 2 {
			t.Errorf("occurrences = %d, want 2", l.Occurrences)
		}
		if l.Text != "onboarding guide" {
			t.Errorf("text = %q, want the first occurrence's text", l.Text)
		}
	})

	t.Run("internal links resolve to addresses", func(t *testing.T) {
		cases := map[string]string{
			"../onboarding.md":  "wiki:engineering/onboarding",
			"vpn-access.md":     "wiki:engineering/onboarding/vpn-access",
			"./payroll-2027.md": "wiki:engineering/onboarding/payroll-2027",
		}
		for href, want := range cases {
			l, found := byHref[href]
			if !found {
				t.Errorf("%s was not extracted", href)
				continue
			}
			if !l.Internal {
				t.Errorf("%s was not marked internal", href)
				continue
			}
			if got := l.Target.String(); got != want {
				t.Errorf("%s resolved to %s, want %s", href, got, want)
			}
		}
	})

	t.Run("order is stable regardless of position in the document", func(t *testing.T) {
		reordered := strings.Replace(body, "# Laptop Setup\n", "# Laptop Setup\n\nMoved text.\n", 1)
		a := markdown.ExtractLinks(source, body)
		b := markdown.ExtractLinks(source, reordered)
		if len(a) != len(b) {
			t.Fatalf("link count changed: %d vs %d", len(a), len(b))
		}
		for i := range a {
			if a[i].Href != b[i].Href {
				t.Errorf("order changed at %d: %q vs %q", i, a[i].Href, b[i].Href)
			}
		}
	})
}

func TestInternalLinksFilter(t *testing.T) {
	body := "[a](../onboarding.md) [b](https://example.com) [c](vpn.md)"
	internal := markdown.InternalLinks(markdown.ExtractLinks(source, body))
	if len(internal) != 2 {
		t.Fatalf("got %d internal links, want 2", len(internal))
	}
	for _, l := range internal {
		if !l.Internal {
			t.Error("InternalLinks returned an external link")
		}
	}
}

func TestFrontmatterRoundTrip(t *testing.T) {
	raw := `---
id: 018f3c2a-7d41-7c9e-b3a5-2f1e8c4d6a90
title: Laptop Setup
space: wiki
path: engineering/onboarding
slug: laptop-setup
tags: [onboarding, it]
status: active
version: 7
created: 2026-09-22T10:14:00Z
updated: 2026-09-24T08:02:00Z
author: tornike@example.com
reviewed_by: dana
confluence_id: 12345
---

See the [onboarding guide](../onboarding.md).
`
	doc, err := markdown.Parse(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}

	fm := doc.Frontmatter
	if fm.Title != "Laptop Setup" || fm.Slug != "laptop-setup" || fm.Version != 7 {
		t.Errorf("reserved keys not parsed: %+v", fm)
	}
	if len(fm.Tags) != 2 || fm.Tags[0] != "onboarding" {
		t.Errorf("tags = %v", fm.Tags)
	}
	if fm.Created.IsZero() || fm.Updated.IsZero() {
		t.Error("timestamps were not parsed")
	}

	t.Run("unknown keys survive", func(t *testing.T) {
		if fm.Extra["reviewed_by"] != "dana" {
			t.Errorf("reviewed_by = %v, want dana", fm.Extra["reviewed_by"])
		}
		if _, ok := fm.Extra["confluence_id"]; !ok {
			t.Error("confluence_id was dropped")
		}
		// A reserved key must not leak into Extra.
		if _, ok := fm.Extra["title"]; ok {
			t.Error("a reserved key leaked into Extra")
		}
	})

	t.Run("compose reproduces a parseable document", func(t *testing.T) {
		out, err := markdown.Compose(fm, doc.Body)
		if err != nil {
			t.Fatalf("compose: %v", err)
		}
		again, err := markdown.Parse(out)
		if err != nil {
			t.Fatalf("reparse: %v", err)
		}
		if again.Frontmatter.Title != fm.Title || again.Frontmatter.Version != fm.Version {
			t.Errorf("round trip lost reserved keys: %+v", again.Frontmatter)
		}
		if again.Frontmatter.Extra["reviewed_by"] != "dana" {
			t.Error("round trip lost an unknown key")
		}
		if strings.TrimSpace(again.Body) != strings.TrimSpace(doc.Body) {
			t.Errorf("body changed:\n%q\nvs\n%q", again.Body, doc.Body)
		}
	})

	t.Run("compose is deterministic", func(t *testing.T) {
		first, _ := markdown.Compose(fm, doc.Body)
		for range 5 {
			next, _ := markdown.Compose(fm, doc.Body)
			if next != first {
				t.Fatal("compose is not deterministic; every export would show spurious diffs")
			}
		}
	})
}

func TestParseWithoutFrontmatter(t *testing.T) {
	// Importing from a docs repository or an Obsidian vault has to work, and
	// those files rarely carry frontmatter.
	raw := "# Just a heading\n\nSome prose.\n"
	doc, err := markdown.Parse(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if doc.Body != raw {
		t.Errorf("body = %q, want the whole input", doc.Body)
	}
	if doc.Frontmatter.Title != "" {
		t.Error("invented a title")
	}
}

func TestParseHorizontalRuleIsNotFrontmatter(t *testing.T) {
	raw := "---\n\nA document that opens with a horizontal rule.\n"
	doc, err := markdown.Parse(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if !strings.Contains(doc.Body, "horizontal rule") {
		t.Errorf("body was eaten: %q", doc.Body)
	}
}

func TestPlainTextAndExcerpt(t *testing.T) {
	body := "# Deploy Runbook\n\nRun the **deploy** script, then check [logs](../logs.md).\n\n" +
		"```bash\nkubectl rollout status deploy/app --timeout=300s\n```\n\n- verify health\n"

	plain := markdown.PlainText(body)
	if strings.Contains(plain, "kubectl") {
		t.Errorf("code block leaked into plain text: %q", plain)
	}
	if !strings.Contains(plain, "deploy script") {
		t.Errorf("emphasis was dropped: %q", plain)
	}
	if !strings.Contains(plain, "logs") {
		t.Errorf("link text was dropped: %q", plain)
	}

	if got := markdown.Excerpt(body, 20); len([]rune(got)) > 21 {
		t.Errorf("excerpt too long: %q", got)
	}
	if !strings.HasSuffix(markdown.Excerpt(body, 20), "…") {
		t.Error("truncated excerpt has no ellipsis")
	}
}

// A list row shows a document's title beside its excerpt, so the excerpt
// starts after what would repeat it, and after the callout so many pages open
// with -- unless the callout is all there is to say.
func TestLede(t *testing.T) {
	cases := []struct{ name, body, want string }{
		{"a heading that repeats the title goes", "# Plan\n\nWhat we will do.\n", "What we will do."},
		{"so does a callout before the prose",
			"# Permissions\n\n> Status: built. The policy is\n> internal/domain.\n\nAn agent sees what its person sees.\n",
			"An agent sees what its person sees."},
		{"with no heading too", "> Status: draft.\n\nThe plan.\n", "The plan."},
		{"and a run of them", "> Status: built.\n\n> Owner: ops.\n\nThe plan.\n", "The plan."},
		{"a callout that is all there is stays", "# Plan\n\n> Status: draft, nothing written yet.\n",
			"Status: draft, nothing written yet."},
		{"code after a callout is not prose", "> Status: built.\n\n```sh\nmake run\n```\n", "Status: built."},
		{"a quote further down is kept", "The plan.\n\n> A quote.\n\nMore.\n", "The plan. A quote. More."},
		{"a heading further down is prose, set apart", "# Plan\n\n> Status: built.\n\n## Goals\n\nShip it.\n", "Goals: Ship it."},
		{"a heading that asks keeps its own mark", "# Plan\n\nThe plan.\n\n## Why?\n\nTime.\n", "The plan. Why? Time."},
		{"list items read as sentences", "# Day one\n\nBefore you start:\n\n- Collect your laptop\n- Follow [Laptop setup](laptop.md)\n- Say hello.\n\nThen lunch\n",
			"Before you start: Collect your laptop. Follow Laptop setup. Say hello. Then lunch"},
		{"a status table before the prose goes too",
			"# Admin UI\n\n| | |\n|---|---|\n| Status | Production: prod-1.7.0. |\n| Owner | ops |\n\nThe super-app's back office.\n",
			"The super-app's back office."},
		{"a table that is all there is reads as its cells",
			"| | |\n|---|---|\n| Status | Production: prod-1.7.0. |\n| Owner | ops |\n",
			"Status · Production: prod-1.7.0. Owner · ops"},
		{"a table further down is prose, never pipes", "The plan.\n\n| Step | Who |\n|---|---|\n| Ship | **ops** |\n",
			"The plan. Step · Who. Ship · ops"},
		{"so does a diagram", "# Overview\n\n```mermaid\nflowchart LR\n  A --> B\n```\n\nThe parts, and how they talk.\n",
			"The parts, and how they talk."},
		{"a diagram that is all there is says so", "# Overview\n\n```mermaid\nflowchart LR\n  A --> B\n```\n", "[Diagram]"},
		{"a heading alone leaves nothing", "# Plan\n", ""},
		{"nothing is nothing", "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := markdown.Lede(c.body, 160); got != c.want {
				t.Errorf("Lede(%q) = %q, want %q", c.body, got, c.want)
			}
		})
	}

	t.Run("cut as an excerpt is", func(t *testing.T) {
		body := "> Status: built.\n\n" + strings.Repeat("A sentence that goes on and on. ", 10)
		got := markdown.Lede(body, 40)
		if len([]rune(got)) > 41 || !strings.HasSuffix(got, "…") || strings.Contains(got, "Status") {
			t.Errorf("Lede = %q", got)
		}
	})
}

// A skill's first paragraph says when to use it, and stops there: the steps
// after it are the skill, not its description.
func TestOpening(t *testing.T) {
	cases := []struct{ name, body, want string }{
		{"the first paragraph alone", "# Proposal\n\nUse when a customer asks.\n\n1. Start from the template.\n",
			"Use when a customer asks."},
		{"past a callout", "> Owner: sales.\n\nUse when a customer asks.\n\nMore.\n", "Use when a customer asks."},
		{"and past a heading over it", "# Proposal\n\n## When to use\n\nWhen a customer asks.\n\n## Steps\n",
			"When a customer asks."},
		{"a callout that is all there is stays", "# Plan\n\n> Status: draft.\n", "Status: draft."},
		{"code is not a paragraph", "# Plan\n\n```sh\nmake\n```\n\nThe plan.\n", "The plan."},
		{"a heading alone leaves nothing", "# Plan\n", ""},
		{"nothing is nothing", "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := markdown.Opening(c.body, 300); got != c.want {
				t.Errorf("Opening(%q) = %q, want %q", c.body, got, c.want)
			}
		})
	}
}

func TestInferTitle(t *testing.T) {
	cases := []struct{ body, want string }{
		{"# Laptop Setup\n\nbody", "Laptop Setup"},
		{"## Not an H1\n\nbody", "Not an H1: body"},
		{"Just prose here.", "Just prose here."},
		{"", "fallback"},
	}
	for _, c := range cases {
		if got := markdown.InferTitle(c.body, "fallback"); got != c.want {
			t.Errorf("InferTitle(%q) = %q, want %q", c.body, got, c.want)
		}
	}
}

// Georgian must survive excerpting and truncation intact.
// A diagram is text in the page and a picture to its reader, and an excerpt
// or a search result says what the reader sees: a diagram, never its code.
func TestDiagramsReadAsTheWord(t *testing.T) {
	body := "How the parts fit.\n\n```mermaid\nflowchart LR\n  Browser --> Core\n```\n\n```Mermaid title\npie\n```\n\n```sh\nmake run\n```\n\nThe core serves both.\n"
	got := markdown.PlainText(body)
	if want := "How the parts fit. [Diagram] [Diagram] The core serves both."; got != want {
		t.Errorf("PlainText = %q, want %q", got, want)
	}
	if strings.Contains(markdown.Excerpt(body, 240), "flowchart") {
		t.Errorf("an excerpt shows a diagram's code")
	}
}

func TestNonLatinExcerpt(t *testing.T) {
	body := "# ცოდნის ბაზა\n\nეს არის დოკუმენტი ქართულ ენაზე რომელიც უნდა დარჩეს წაკითხვადი.\n"
	excerpt := markdown.Excerpt(body, 20)
	for _, r := range excerpt {
		if r == '�' {
			t.Fatalf("truncation split a rune: %q", excerpt)
		}
	}
	if markdown.InferTitle(body, "x") != "ცოდნის ბაზა" {
		t.Errorf("title = %q", markdown.InferTitle(body, "x"))
	}
}

// Markdown wraps prose across source lines. goldmark represents each wrapped
// line as a separate Text node with a soft break rather than a trailing space,
// and ignoring that welds the lines into a word that does not exist.
//
// This is not a display nicety: PlainText feeds the search index, so
// "validateseach" is indexed as one token and no search for "validates" finds
// it. Caught by reading real search results, which is the only place it shows.
func TestSoftLineBreaksBecomeSpaces(t *testing.T) {
	body := "The host validates\neach request against the owner's\npermissions before applying.\n"

	plain := markdown.PlainText(body)
	for _, welded := range []string{"validateseach", "ownerspermissions", "owner'spermissions"} {
		if strings.Contains(plain, welded) {
			t.Errorf("line break was dropped, producing %q in: %s", welded, plain)
		}
	}
	for _, word := range []string{"validates", "each", "permissions", "before"} {
		if !strings.Contains(plain, word) {
			t.Errorf("%q is missing from: %s", word, plain)
		}
	}

	t.Run("hard breaks too", func(t *testing.T) {
		got := markdown.PlainText("first line  \nsecond line\n")
		if strings.Contains(got, "linesecond") {
			t.Errorf("hard break dropped: %s", got)
		}
	})

	t.Run("emphasis across a break still separates", func(t *testing.T) {
		got := markdown.PlainText("the host **validates**\neach request\n")
		if strings.Contains(got, "validateseach") {
			t.Errorf("break after emphasis dropped: %s", got)
		}
	})

	t.Run("headings are unaffected", func(t *testing.T) {
		if got := markdown.InferTitle("# Deploy Runbook\n\nbody", "x"); got != "Deploy Runbook" {
			t.Errorf("title = %q", got)
		}
	})
}

// A quote or a list item can hold more than one block: two paragraphs, a
// paragraph and a list, an item and the items under it. Each is set apart as
// the blocks of a page are, or the last word of one welds to the first of
// the next ("oneQuote") and no search for the second word finds it.
func TestBlocksInsideBlocksStayApart(t *testing.T) {
	cases := []struct{ name, body, want string }{
		{"a quote's paragraphs", "> Quote one\n>\n> Quote two\n", "Quote one. Quote two"},
		{"a callout's two lines", "> Status: built.\n>\n> Owner: ops\n", "Status: built. Owner: ops"},
		{"a quote's paragraph and list", "> Intro\n> - item a\n", "Intro. item a"},
		{"a list item's paragraphs", "- First para\n\n  Second para\n- Next\n", "First para. Second para. Next"},
		{"an item and the items under it", "- Parent\n  - Child one\n  - Child two\n", "Parent. Child one. Child two"},
		{"a heading in a quote is a label", "> ## Note\n>\n> Back up first.\n", "Note: Back up first."},
		{"code in an item is not prose", "- Run it:\n\n  ```sh\n  make run\n  ```\n- Done.\n", "Run it: Done."},
		{"one item, one line, as before", "- Collect your laptop\n- Say hello.\n", "Collect your laptop. Say hello."},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := markdown.PlainText(c.body); got != c.want {
				t.Errorf("PlainText(%q) = %q, want %q", c.body, got, c.want)
			}
		})
	}
	if got := markdown.Lede("# Plan\n\n> Status: built.\n>\n> Owner: ops\n", 160); got != "Status: built. Owner: ops" {
		t.Errorf("a callout that is all there is = %q", got)
	}
}

func TestReplaceAndUnlinkHref(t *testing.T) {
	body := `See the [onboarding guide](../onboarding.md) for context.

Also mentioned in [onboarding](../onboarding.md) below, and in
[something else](../other.md).
`

	t.Run("replace rewrites every matching link, keeping the text", func(t *testing.T) {
		got := markdown.ReplaceLinkHref(body, "../onboarding.md", "../eng/onboarding.md")
		if strings.Contains(got, "(../onboarding.md)") {
			t.Errorf("an old href survived:\n%s", got)
		}
		if strings.Count(got, "(../eng/onboarding.md)") != 2 {
			t.Errorf("expected both links rewritten:\n%s", got)
		}
		if !strings.Contains(got, "[onboarding guide]") {
			t.Error("link text was lost")
		}
		if !strings.Contains(got, "(../other.md)") {
			t.Error("an unrelated link was touched")
		}
	})

	t.Run("unlink keeps the sentence readable", func(t *testing.T) {
		got := markdown.UnlinkHref(body, "../onboarding.md")
		if strings.Contains(got, "../onboarding.md") {
			t.Errorf("href survived:\n%s", got)
		}
		if !strings.Contains(got, "See the onboarding guide for context.") {
			t.Errorf("text did not survive unlinking:\n%s", got)
		}
	})
}

// A knowledge base that documents its own link format is full of fenced
// examples containing links. Rewriting those would corrupt the documentation
// explaining how links work -- so code is left alone.
func TestLinkEditsSkipCode(t *testing.T) {
	body := "Real link: [guide](../guide.md)\n\n" +
		"```markdown\n" +
		"Write it as [guide](../guide.md) and it resolves.\n" +
		"```\n\n" +
		"Inline example: `[guide](../guide.md)` stays as written.\n"

	got := markdown.ReplaceLinkHref(body, "../guide.md", "../moved/guide.md")

	if !strings.Contains(got, "Real link: [guide](../moved/guide.md)") {
		t.Errorf("the real link was not rewritten:\n%s", got)
	}
	fenced := got[strings.Index(got, "```markdown"):strings.LastIndex(got, "```")]
	if !strings.Contains(fenced, "[guide](../guide.md)") {
		t.Errorf("a link inside a fenced example was rewritten:\n%s", fenced)
	}
	if !strings.Contains(got, "`[guide](../guide.md)`") {
		t.Errorf("a link inside a code span was rewritten:\n%s", got)
	}
}

// A screenshot is found by its caption, and an excerpt does not open with it.
func TestCaptionsAreSearchedButNotExcerpted(t *testing.T) {
	body := "![The deploy pipeline](onboarding.files/pipeline.png)\n\nAsk IT first.\n\n" +
		"| Step | Shot |\n| --- | --- |\n| One | ![a login form](x.files/login.png) |\n\n" +
		"```markdown\n![not an image](x.png)\n```\n"
	if got := markdown.PlainText(body); strings.Contains(got, "pipeline") || strings.Contains(got, "login form") {
		t.Errorf("alt text in the prose: %q", got)
	}
	if got := markdown.Captions(body); got != "The deploy pipeline a login form" {
		t.Errorf("captions = %q", got)
	}
	if got := markdown.FileWords("deploy-pipeline_v2.png"); got != "deploy pipeline v2 png" {
		t.Errorf("file words = %q", got)
	}
}
