package chat_test

import (
	"slices"
	"strings"
	"testing"
)

// toolNames are the tools one call to the model was given.
func toolNames(body map[string]any) []string {
	var out []string
	for _, t := range body["tools"].([]any) {
		out = append(out, t.(map[string]any)["name"].(string))
	}
	return out
}

// The model is given CoDNA's core tools and the frame's list of the rest.
// A tool it turns on is given from the next call, to the end of the
// conversation, and turning it on is nothing the person sees.
func TestTheChatTurnsOnTheToolsItNeeds(t *testing.T) {
	h := setup(t)
	_ = h.chat.SetDefaultBudget(ctx(), mgmt, 500)
	h.prov.scripts = [][]string{
		callsTool("toolu_1", "more_tools", `{"tools":["read_connection","nonsense"]}`, 1000),
		callsTool("toolu_2", "read_connection", `{"connection":"jira","path":"/mine"}`, 1000),
		says("You have CAMP-1."),
		says("Still CAMP-1."),
	}
	var ev events
	if err := h.chat.Send(ctx(), h.ana, "What are my tasks?", "", nil, ev.emit); err != nil {
		t.Fatal(err)
	}
	if got := ev.kinds(); got != "tool:running tool:done text done" {
		t.Errorf("streamed %s", got)
	}

	first := toolNames(h.prov.sent[0])
	for _, want := range []string{"search", "get_document", "create_document", "edit_document", "more_tools"} {
		if !slices.Contains(first, want) {
			t.Errorf("the first call was not given %s: %v", want, first)
		}
	}
	if slices.Contains(first, "read_connection") || slices.Contains(first, "send_to_connection") {
		t.Errorf("the first call was given tools outside the core: %v", first)
	}
	frame := h.prov.sent[0]["system"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(frame, "- read_connection: Read through a connection") || !strings.Contains(frame, "- send_to_connection: ") ||
		strings.Contains(frame, "- search: ") {
		t.Errorf("the frame names the wrong tools: %s", frame)
	}

	answered := h.prov.sent[1]["messages"].([]any)[2].(map[string]any)["content"].([]any)[0].(map[string]any)
	if got := answered["content"].(string); !strings.Contains(got, "On now: read_connection.") || !strings.Contains(got, "no tool called nonsense") {
		t.Errorf("more_tools answered %q", got)
	}
	for i := 1; i < 3; i++ {
		if got := toolNames(h.prov.sent[i]); !slices.Contains(got, "read_connection") || slices.Contains(got, "send_to_connection") {
			t.Errorf("call %d was given %v", i, got)
		}
	}

	ev = nil
	if err := h.chat.Send(ctx(), h.ana, "And now?", "", nil, ev.emit); err != nil {
		t.Fatal(err)
	}
	if got := toolNames(h.prov.sent[3]); !slices.Equal(got, toolNames(h.prov.sent[2])) {
		t.Errorf("the next message's call was given %v, not %v", got, toolNames(h.prov.sent[2]))
	}

	state, err := h.chat.State(ctx(), h.ana)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range state.Conversation.Items {
		for _, tl := range it.Tools {
			if tl.Name == "more_tools" {
				t.Errorf("the page shows more_tools: %+v", it)
			}
		}
	}
}

// A tool outside the core that the model calls without turning it on runs
// all the same, and is given from then on.
func TestAToolCalledByNameStaysOn(t *testing.T) {
	h := setup(t)
	_ = h.chat.SetDefaultBudget(ctx(), mgmt, 500)
	h.prov.scripts = [][]string{
		callsTool("toolu_1", "read_connection", `{"connection":"jira","path":"/mine"}`, 1000),
		says("You have CAMP-1."),
	}
	var ev events
	if err := h.chat.Send(ctx(), h.ana, "What are my tasks?", "", nil, ev.emit); err != nil {
		t.Fatal(err)
	}
	if got := h.tools.list(); len(got) != 1 || got[0] != "read:jira/mine" {
		t.Errorf("the tools did %v", got)
	}
	if got := toolNames(h.prov.sent[1]); !slices.Contains(got, "read_connection") {
		t.Errorf("the second call was given %v", got)
	}
}
