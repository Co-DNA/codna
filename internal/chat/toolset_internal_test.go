package chat

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/model"
)

func TestACatalogueLineIsTheFirstSentence(t *testing.T) {
	for in, want := range map[string]string{
		"Search across every document. Start here.":      "Search across every document.",
		"Show an automation's recent runs: each with ok": "Show an automation's recent runs:",
		"Read v1.2 of the page. Then more.":              "Read v1.2 of the page.",
		"No full stop at all":                            "No full stop at all",
		strings.Repeat("a", 200):                         strings.Repeat("a", 159) + "…",
	} {
		if got := firstSentence(in, 160); got != want {
			t.Errorf("firstSentence(%q) = %q, want %q", in, got, want)
		}
	}
}

// The order the session lists tools in is kept, so a call's list starts the
// same as the last one's and a provider's cache can serve it.
func TestTheToolSetKeepsTheSessionsOrder(t *testing.T) {
	all := []model.ToolSpec{{Name: "write_sheet"}, {Name: "search"}, {Name: "read_connection"}, {Name: "get_document"}}
	sent := []stored{{Message: model.Message{Role: "assistant", Blocks: []model.Block{
		{Type: model.BlockToolUse, Name: moreToolsName, Input: json.RawMessage(`{"tools":["read_connection"]}`)}}}}}
	var got []string
	for _, t := range toolSet(all, sent) {
		got = append(got, t.Name)
	}
	if want := "search read_connection get_document more_tools"; strings.Join(got, " ") != want {
		t.Errorf("toolSet = %v, want %s", got, want)
	}
	var none []string
	for _, t := range toolSet(all[1:2], nil) {
		none = append(none, t.Name)
	}
	if strings.Join(none, " ") != "search" {
		t.Errorf("with nothing left out, toolSet = %v", none)
	}
	if catalogue(all[1:2]) != "" {
		t.Error("a catalogue with nothing in it")
	}
}

func TestMoreToolsSaysWhatItTurnedOn(t *testing.T) {
	all := map[string]toolInfo{"search": {}, "write_sheet": {}}
	for in, want := range map[string]struct {
		text  string
		error bool
	}{
		`{"tools":["write_sheet"]}`: {"On now: write_sheet.", false},
		`{"tools":["search"]}`:      {"Already given to you: search.", false},
		`{"tools":["nope"]}`:        {"There is no tool called nope", true},
		`{}`:                        {"Name the tools to turn on", true},
	} {
		got := moreTools(model.Block{ID: "c", Name: moreToolsName, Input: json.RawMessage(in)}, all)
		if !strings.HasPrefix(got.Text, want.text) || got.IsError != want.error {
			t.Errorf("%s: %q, error %v", in, got.Text, got.IsError)
		}
	}
}
