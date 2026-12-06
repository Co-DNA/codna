package markdown

import (
	"reflect"
	"testing"
)

func TestSourcesAreTheLinksOnTheirOwnLinesUnderData(t *testing.T) {
	page := "Tasks for the week, from [the plan](../plans/week.md).\n\n" +
		"[not-data](../pm/elsewhere.md)\n\n" +
		"![Tasks](tasks.files/dashboard.html)\n\n" +
		"## Data\n\n" +
		"[issues](../pm/issues.md)\n[projects](../pm/projects.md)\n\n" +
		"Drawn from [issues](../pm/other.md), mostly.\n\n" +
		"```json own\n[]\n```\n\n" +
		"### More\n\n" +
		"[people](people.md)\n\n" +
		"[issues](../pm/again.md)\n\n" +
		"[has space](../pm/x.md)\n\n" +
		"[web](https://example.com/data.md)\n\n" +
		"[here](#data)\n\n" +
		"## Notes\n\n" +
		"[after](../pm/after.md)\n"
	want := []Source{
		{Name: "issues", Href: "../pm/issues.md"},
		{Name: "projects", Href: "../pm/projects.md"},
		{Name: "people", Href: "people.md"},
	}
	if got := Sources(page); !reflect.DeepEqual(got, want) {
		t.Errorf("Sources = %+v\nwant %+v", got, want)
	}
	if got := Sources("No data heading.\n\n[issues](../pm/issues.md)\n"); got != nil {
		t.Errorf("a page with no Data heading names %+v", got)
	}
}

func TestSetSourcesWritesTheLinksUnderData(t *testing.T) {
	for name, c := range map[string]struct {
		body    string
		changes []SourceChange
		want    string
	}{
		"a page with no Data heading gets one": {
			"Tasks.\n\n![Tasks](tasks.files/dashboard.html)\n",
			[]SourceChange{{"issues", "../pm/issues.md"}, {"projects", "../pm/projects.md"}},
			"Tasks.\n\n![Tasks](tasks.files/dashboard.html)\n\n## Data\n\n[issues](../pm/issues.md)\n[projects](../pm/projects.md)\n",
		},
		"before the datasets, under the heading": {
			"Tasks.\n\n## Data\n\n```json own\n[]\n```\n",
			[]SourceChange{{"issues", "../pm/issues.md"}},
			"Tasks.\n\n## Data\n\n[issues](../pm/issues.md)\n\n```json own\n[]\n```\n",
		},
		"one replaced in place, one added after it": {
			"Tasks.\n\n## Data\n\n[issues](../pm/old.md)\n\n```json own\n[]\n```\n\n## Notes\n\n[issues](../pm/kept.md)\n",
			[]SourceChange{{"issues", "../pm/issues.md"}, {"people", "people.md"}},
			"Tasks.\n\n## Data\n\n[issues](../pm/issues.md)\n[people](people.md)\n\n```json own\n[]\n```\n\n## Notes\n\n[issues](../pm/kept.md)\n",
		},
		"one taken out, with its blank line": {
			"Tasks.\n\n## Data\n\n[issues](../pm/issues.md)\n\n```json own\n[]\n```\n",
			[]SourceChange{{"issues", ""}, {"never-there", ""}},
			"Tasks.\n\n## Data\n\n```json own\n[]\n```\n",
		},
		"one of two taken out": {
			"## Data\n\n[issues](../pm/issues.md)\n[projects](../pm/projects.md)\n",
			[]SourceChange{{"issues", ""}},
			"## Data\n\n[projects](../pm/projects.md)\n",
		},
	} {
		got, err := SetSources(c.body, c.changes)
		if err != nil || got != c.want {
			t.Errorf("%s:\n%q\nwant\n%q (%v)", name, got, c.want, err)
		}
		// What it wrote is what Sources reads.
		for _, ch := range c.changes {
			found := ""
			for _, s := range Sources(got) {
				if s.Name == ch.Name {
					found = s.Href
				}
			}
			if found != ch.Href {
				t.Errorf("%s: %s reads back as %q, want %q", name, ch.Name, found, ch.Href)
			}
		}
	}
	// Prose right under the heading: the links get a line of their own, and
	// writing them again changes nothing.
	prose := "## Data\nThe numbers.\n"
	once, err := SetSources(prose, []SourceChange{{"issues", "../pm/issues.md"}})
	if err != nil || once != "## Data\n\n[issues](../pm/issues.md)\n\nThe numbers.\n" {
		t.Errorf("prose under the heading:\n%q (%v)", once, err)
	}
	if twice, err := SetSources(once, []SourceChange{{"issues", "../pm/issues.md"}}); err != nil || twice != once {
		t.Errorf("the same again:\n%q (%v)", twice, err)
	}
	// A Data section this cannot write into is refused, not left naming
	// something else than was asked.
	for name, body := range map[string]string{
		"a link inside a paragraph of prose": "## Data\n\nSee:\n[plan](plan.md)\n",
		"a heading with closing marks":       "## Data ##\n\n[issues](../pm/old.md)\n",
		"a setext heading":                   "Data\n----\n\n[issues](../pm/old.md)\n",
		"two links on one line":              "## Data\n\n[issues](../pm/old.md) [b](y.md)\n",
	} {
		got, err := SetSources(body, []SourceChange{{"issues", "../pm/issues.md"}})
		if err == nil {
			found := ""
			for _, s := range Sources(got) {
				if s.Name == "issues" {
					found = s.Href
				}
			}
			if found != "../pm/issues.md" {
				t.Errorf("%s: saved, and issues reads back as %q:\n%q", name, found, got)
			}
		}
	}
	for _, bad := range [][]SourceChange{
		{{"has space", "x.md"}}, {{"a", "x.md"}, {"a", "y.md"}}, {{"a", "x (1).md"}},
	} {
		if _, err := SetSources("## Data\n", bad); err == nil {
			t.Errorf("%+v: no error", bad)
		}
	}
}
