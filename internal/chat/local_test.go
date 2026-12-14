package chat_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/chat"
	"github.com/Co-DNA/codna/internal/domain"
)

// A folder on the person's computer (docs/adr/0071): the desktop app sends
// it with a message, the model is given local_* tools, and the app runs
// them in the folder and answers. A change there waits for the person, as a
// change to a page does.

func inFolder() *chat.Context {
	return &chat.Context{Local: &chat.Local{Name: "billing", Path: "~/Code/billing", NotesFile: "CLAUDE.md", Notes: "Run go test ./... before you say it works.", Tree: "go.mod\nmain.go\ninternal/"}}
}

// toolNames is the tools the last call offered the model.
func (p *provider) toolNames() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []string
	tools, _ := p.sent[len(p.sent)-1]["tools"].([]any)
	for _, t := range tools {
		out = append(out, t.(map[string]any)["name"].(string))
	}
	return out
}

func (p *provider) lastSystem() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	raw, _ := json.Marshal(p.sent[len(p.sent)-1]["system"])
	return string(raw)
}

func TestAFolderReadIsHandedToTheDesktopApp(t *testing.T) {
	h := setup(t)
	_ = h.chat.SetDefaultBudget(ctx(), mgmt, 500)
	h.prov.scripts = [][]string{
		callsTool("toolu_1", "local_read", `{"path":"main.go"}`, 1000),
		says("It prints hello."),
	}
	var ev events
	if err := h.chat.Send(ctx(), h.ana, "What does main.go do?", "", inFolder(), ev.emit); err != nil {
		t.Fatal(err)
	}
	if got := ev.kinds(); got != "local:local device" {
		t.Fatalf("streamed %s", got)
	}
	if tl := ev[0].Tool; tl.Sentence != "Read main.go" || tl.Asks || string(tl.Input) != `{"path":"main.go"}` {
		t.Errorf("handed over %+v", tl)
	}
	if names := strings.Join(h.prov.toolNames(), ","); !strings.Contains(names, "local_read") || !strings.Contains(names, "local_run") {
		t.Errorf("tools offered: %s", names)
	}
	if sys := h.prov.lastSystem(); !strings.Contains(sys, "Run go test ./...") || !strings.Contains(sys, "billing") {
		t.Errorf("the model was not told of the folder: %s", sys)
	}

	// Nothing asks the person; the conversation waits for the app, which
	// finds the call to run in the conversation as kept.
	state, _ := h.chat.State(ctx(), h.ana)
	if len(state.Open) != 1 || state.Open[0].State != chat.StateWaiting || len(state.Open[0].Asking) != 0 {
		t.Errorf("listed as %+v", state.Open)
	}
	tl := state.Conversation.Items[1].Tools[0]
	var in struct{ Path string }
	if _ = json.Unmarshal(tl.Input, &in); tl.State != chat.ToolLocal || in.Path != "main.go" {
		t.Errorf("tool shown as %+v", tl)
	}
	if err := h.chat.Decide(ctx(), h.ana, []chat.Decision{{ID: "toolu_1", Do: true}}, ev.emit); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("the person decided on a read: %v", err)
	}

	ev = nil
	conv := state.Conversation.ID
	if err := h.chat.Local(ctx(), h.ana, conv, []chat.LocalResult{{ID: "toolu_1", Text: "1\tpackage main"}}, ev.emit); err != nil {
		t.Fatal(err)
	}
	if got := ev.kinds(); got != "tool:done text done" {
		t.Errorf("streamed %s", got)
	}
	msgs := h.prov.lastMessages()
	result := msgs[len(msgs)-1].(map[string]any)["content"].([]any)[0].(map[string]any)
	if result["type"] != "tool_result" || !strings.Contains(result["content"].(string), "package main") {
		t.Errorf("the model was given %v", result)
	}
	if err := h.chat.Local(ctx(), h.ana, conv, []chat.LocalResult{{ID: "toolu_1", Text: "again"}}, ev.emit); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("answered twice: %v", err)
	}
}

func TestWithoutAFolderThereAreNoLocalTools(t *testing.T) {
	h := setup(t)
	_ = h.chat.SetDefaultBudget(ctx(), mgmt, 500)
	h.prov.scripts = [][]string{
		callsTool("toolu_1", "local_read", `{"path":"/etc/passwd"}`, 1000),
		says("I can't."),
	}
	var ev events
	if err := h.chat.Send(ctx(), h.ana, "Read it", "", nil, ev.emit); err != nil {
		t.Fatal(err)
	}
	if names := strings.Join(h.prov.toolNames(), ","); strings.Contains(names, "local_") {
		t.Errorf("tools offered: %s", names)
	}
	if got := ev.kinds(); got != "text done" {
		t.Errorf("streamed %s", got)
	}
}

func TestAFolderChangeWaitsForThePersonThenTheApp(t *testing.T) {
	h := setup(t)
	_ = h.chat.SetDefaultBudget(ctx(), mgmt, 500)
	h.prov.scripts = [][]string{
		callsTool("toolu_1", "local_edit", `{"path":"main.go","old_text":"hello","new_text":"hi"}`, 1000),
		says("Changed."),
	}
	var ev events
	if err := h.chat.Send(ctx(), h.ana, "Say hi instead", "", inFolder(), ev.emit); err != nil {
		t.Fatal(err)
	}
	if got := ev.kinds(); got != "confirm:waiting waiting" {
		t.Fatalf("streamed %s", got)
	}
	if pv := ev[0].Tool.Preview; pv == nil || pv.Address != "main.go" || !strings.Contains(pv.Diff, "-hello") || !strings.Contains(pv.Diff, "+hi") {
		t.Errorf("preview %+v", ev[0].Tool.Preview)
	}
	ev = nil
	if err := h.chat.Decide(ctx(), h.ana, []chat.Decision{{ID: "toolu_1", Do: true}}, ev.emit); err != nil {
		t.Fatal(err)
	}
	if got := ev.kinds(); got != "local:local device" {
		t.Fatalf("streamed %s", got)
	}
	state, _ := h.chat.State(ctx(), h.ana)
	ev = nil
	if err := h.chat.Local(ctx(), h.ana, state.Conversation.ID, []chat.LocalResult{{ID: "toolu_1", Text: "Edited main.go"}}, ev.emit); err != nil {
		t.Fatal(err)
	}
	if got := ev.kinds(); got != "tool:done text done" {
		t.Errorf("streamed %s", got)
	}
}

func TestWritingAgainLeavesAFolderCallUnrun(t *testing.T) {
	h := setup(t)
	_ = h.chat.SetDefaultBudget(ctx(), mgmt, 500)
	h.prov.scripts = [][]string{
		callsTool("toolu_1", "local_list", `{}`, 1000),
		says("Fine."),
	}
	var ev events
	_ = h.chat.Send(ctx(), h.ana, "What's here?", "", inFolder(), ev.emit)
	if err := h.chat.Send(ctx(), h.ana, "Never mind", "", inFolder(), ev.emit); err != nil {
		t.Fatal(err)
	}
	last := h.prov.lastMessages()
	turn := last[len(last)-1].(map[string]any)["content"].([]any)
	if r := turn[0].(map[string]any); r["type"] != "tool_result" || !strings.Contains(r["content"].(string), "desktop app had not run it") {
		t.Errorf("the model was told %v", turn)
	}
}
