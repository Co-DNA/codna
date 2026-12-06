package mcpserver_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Co-DNA/codna/internal/testidp"
)

// A field added to a tool's output must not break a client holding the
// schema it read before: on 2026-10-14 five tools failed in sessions open
// across a deploy, because every object in their schemas was closed.
func TestOutputSchemasLeaveRoomForNewFields(t *testing.T) {
	h := setup(t)
	session := h.connect(t, "sub-schemas", "schemas@acme.test")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	tools, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	withOutput := 0
	for _, tool := range tools.Tools {
		if tool.OutputSchema == nil {
			continue
		}
		withOutput++
		raw, _ := json.Marshal(tool.OutputSchema)
		if strings.Contains(string(raw), `"additionalProperties":false`) {
			t.Errorf("%s closes an object in its output schema:\n%s", tool.Name, raw)
		}
	}
	if withOutput < 20 {
		t.Errorf("only %d tools have an output schema; the check proves little", withOutput)
	}
}

// An empty list is [], never null: the same field said null in one answer
// and [] in another.
func TestAnEmptyListIsEmptyNotNull(t *testing.T) {
	h := setup(t)
	session := h.connect(t, "sub-empty", "empty@acme.test")
	actor := actorFor(t, h, "empty@acme.test")
	doc := create(t, h, actor, "x", "Alone")

	for _, c := range []struct {
		tool  string
		args  map[string]any
		field string
	}{
		{"backlinks", map[string]any{"document": doc.Address.String()}, "backlinks"},
		{"recent_access", map[string]any{}, "granted"},
		{"list_folder_shares", map[string]any{}, "folder_shares"},
	} {
		res, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: c.tool, Arguments: c.args})
		if err != nil || res.IsError {
			t.Fatalf("%s: %v %+v", c.tool, err, res)
		}
		raw, _ := json.Marshal(res.StructuredContent)
		if !strings.Contains(string(raw), `"`+c.field+`":[]`) {
			t.Errorf("%s answered %s, want %s as []", c.tool, raw, c.field)
		}
	}
}

// A client keeps the tools it read when it connected. After a release it is
// told to read them again.
func TestListeningClientsAreToldToReadTheToolsAgain(t *testing.T) {
	h := setup(t)
	changed := make(chan struct{}, 8)
	token := h.idp.Mint(t, testidp.TokenOpts{Subject: "sub-listen", Email: "listen@acme.test", Audience: "codna-mcp"})
	h.connectWithOptions(t, token, &mcp.ClientOptions{
		ToolListChangedHandler: func(context.Context, *mcp.ToolListChangedRequest) { changed <- struct{}{} },
	})

	h.mcp.AnnounceTools()
	select {
	case <-changed:
	case <-time.After(5 * time.Second):
		t.Fatal("a listening client was not told the tools changed")
	}
}

// Every structured answer, on an instance with nothing in it, says [] where
// there is nothing -- never null.
func TestNoToolAnswersNull(t *testing.T) {
	h := setup(t)
	session := h.connect(t, "sub-blank", "blank@acme.test")
	actor := actorFor(t, h, "blank@acme.test")
	doc := create(t, h, actor, "x", "Alone")
	addr := doc.Address.String()

	calls := map[string]map[string]any{
		"whoami": {}, "brief": {}, "search": {"query": "nothing-matches-this"}, "list_documents": {"path": "nowhere"},
		"document_history": {"document": addr}, "backlinks": {"document": addr},
		"preview_share": {"document": addr, "recipient": "everyone"},
		"recent_access": {}, "list_access": {"document": addr}, "shared_with": {"person": "everyone"},
		"list_folder_shares": {}, "list_groups": {}, "list_automations": {}, "pending_decisions": {},
		"list_ingestions": {}, "related_documents": {"document": addr},
	}
	for name, args := range calls {
		res, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if res.IsError {
			t.Errorf("%s failed: %+v", name, res.Content)
			continue
		}
		raw, _ := json.Marshal(res.StructuredContent)
		if strings.Contains(string(raw), ":null") {
			t.Errorf("%s answered with null: %s", name, raw)
		}
	}
}
