package markdown

import "testing"

// A page reads aloud as a person would read it: headings and items as
// sentences, tables by their cells, no code, a diagram named, links by their
// words and addresses by their site.
func TestSpeechText(t *testing.T) {
	body := "# Onboarding\n\n" +
		"Welcome to the team. Read the [handbook](../wiki/handbook.md) first\n\n" +
		"## Steps\n\n" +
		"- Sign in with your work account\n" +
		"- Turn on disk encryption\n" +
		"  - FileVault on a Mac\n\n" +
		"| Tool | Owner |\n|---|---|\n| Jira | **Nino** |\n| Slack | Levan. |\n\n" +
		"```sh\nmake install\n```\n\n" +
		"```mermaid\ngraph TD; A-->B\n```\n\n" +
		"Details are at https://www.example.com/docs/setup?x=1.\n\n" +
		"---\n\n" +
		"> Ask in #help!\n\n" +
		"![screenshot](shot.png)\n"
	want := "Onboarding.\n\n" +
		"Welcome to the team. Read the handbook first.\n\n" +
		"Steps.\n\n" +
		"Sign in with your work account.\nTurn on disk encryption.\nFileVault on a Mac.\n\n" +
		"Tool, Owner.\nJira, Nino.\nSlack, Levan.\n\n" +
		"Diagram.\n\n" +
		"Details are at example.com.\n\n" +
		"Ask in #help!"
	if got := SpeechText(body); got != want {
		t.Fatalf("got:\n%s\n\nwant:\n%s", got, want)
	}
}

func TestSpeechTextGeorgian(t *testing.T) {
	got := SpeechText("## შეხვედრა\n\nგადაწყვეტილება მიღებულია")
	if want := "შეხვედრა.\n\nგადაწყვეტილება მიღებულია."; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestSpeechTextOfNothing(t *testing.T) {
	if got := SpeechText("```go\nfunc main() {}\n```\n\n---\n"); got != "" {
		t.Fatalf("got %q", got)
	}
}
