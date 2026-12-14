package mcpserver_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Co-DNA/codna/internal/mcpserver"
)

// The chat reaches the same tools in-process as its person: the same list as
// over HTTP, the same instructions, the same person's grants, and what it
// writes says the chat wrote it (docs/adr/0050, docs/adr/0033).
func TestTheChatsSessionIsItsPersons(t *testing.T) {
	h := setup(t)
	remote := h.connect(t, "sub-ana", "ana@acme.test")
	h.connect(t, "sub-ben", "ben@acme.test")
	ana := actorFor(t, h, "ana@acme.test")
	private := create(t, h, actorFor(t, h, "ben@acme.test"), "notes", "Ben's private notes")

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	session, err := h.mcp.Session(ctx, ana, "")
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	if !strings.Contains(session.InitializeResult().Instructions, "raw     Source material") {
		t.Errorf("instructions = %q", session.InitializeResult().Instructions)
	}
	local, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	over, err := remote.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	// The same tools, but for the six an AI tool starts CoDNA sessions with
	// (docs/adr/0070): the chat has its own of those names.
	if len(local.Tools) != len(over.Tools)-6 || len(local.Tools) < 20 {
		t.Errorf("in-process lists %d tools, HTTP %d", len(local.Tools), len(over.Tools))
	}
	for _, tool := range local.Tools {
		if tool.Name == "start_session" {
			t.Error("the chat is offered start_session over MCP beside its own")
		}
	}

	if _, isErr := call(t, session, "get_document", map[string]any{"document": private.ID.String()}); !isErr {
		t.Error("the chat read a page its person may not")
	}
	var made struct {
		Address string `json:"address"`
	}
	structured(t, session, "create_document", map[string]any{"space": "output", "title": "Leave summary", "content": "Ask HR."}, &made)
	history, err := h.docs.History(ctx, ana, made.Address, 5, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 1 || history[0].Via != "mcp:"+mcpserver.ChatName {
		t.Errorf("history = %+v", history)
	}

	// Two sessions side by side, as two people's chats are.
	other, err := h.mcp.Session(ctx, actorFor(t, h, "ben@acme.test"), "")
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	res, err := other.CallTool(ctx, &mcp.CallToolParams{Name: "get_document", Arguments: map[string]any{"document": private.ID.String()}})
	if err != nil || res.IsError {
		t.Errorf("ben's chat could not read ben's page: %v %+v", err, res)
	}
}

// From the chat an automation is made switched off, whatever was asked
// (docs/adr/0050): the person's yes there is to a card, and a script that
// keeps running as them starts from its own page. Their own AI tool, where
// they asked for it themselves, may still make one running.
func TestTheChatMakesAnAutomationSwitchedOff(t *testing.T) {
	h := setup(t)
	remote := h.connect(t, "sub-ana", "ana@acme.test")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	session, err := h.mcp.Session(ctx, actorFor(t, h, "ana@acme.test"), "")
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	args := func(name string) map[string]any {
		return map[string]any{"name": name, "triggers": "document.created", "enabled": true,
			"script": `export default function ({ actions }) { actions.share('everyone', 'read') }`}
	}
	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "create_automation", Arguments: args("from the chat")})
	if err != nil || res.IsError {
		t.Fatalf("create from the chat: %v %+v", err, res)
	}
	var made struct {
		Enabled bool `json:"enabled"`
	}
	raw, _ := json.Marshal(res.StructuredContent)
	_ = json.Unmarshal(raw, &made)
	said := res.Content[0].(*mcp.TextContent).Text
	if made.Enabled || !strings.Contains(said, "always made off") {
		t.Errorf("made from the chat: enabled %v, said %q", made.Enabled, said)
	}

	structured(t, remote, "create_automation", args("from their own tool"), &made)
	if !made.Enabled {
		t.Error("their own AI tool could not make one running")
	}
}
