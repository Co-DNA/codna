package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Co-DNA/codna/internal/api"
	"github.com/Co-DNA/codna/internal/chat"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/model"
)

// chatTools stands in for CoDNA's MCP tools: one that only reads.
type chatTools struct{ srv *mcp.Server }

func (f chatTools) Session(ctx context.Context, _ domain.Actor, _ string) (*mcp.ClientSession, error) {
	a, b := mcp.NewInMemoryTransports()
	if _, err := f.srv.Connect(ctx, a, nil); err != nil {
		return nil, err
	}
	return mcp.NewClient(&mcp.Implementation{Name: "CoDNA chat"}, nil).Connect(ctx, b, nil)
}

// stream posts and reads the server-sent events the answer streams, as
// event names and their data.
func (c *client) stream(path string, body any) (int, []string, []map[string]any) {
	c.t.Helper()
	raw, _ := json.Marshal(body)
	method := "POST"
	if body == nil {
		method = "GET"
	}
	req, _ := http.NewRequest(method, srv.URL+path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	all, _ := io.ReadAll(resp.Body)
	var names []string
	var data []map[string]any
	for _, chunk := range strings.Split(string(all), "\n\n") {
		var name, payload string
		for _, line := range strings.Split(chunk, "\n") {
			if v, ok := strings.CutPrefix(line, "event: "); ok {
				name = v
			}
			if v, ok := strings.CutPrefix(line, "data: "); ok {
				payload = v
			}
		}
		if name == "" {
			continue
		}
		var d map[string]any
		_ = json.Unmarshal([]byte(payload), &d)
		names = append(names, name)
		data = append(data, d)
	}
	return resp.StatusCode, names, data
}

// A person chats over HTTP, the answer streamed as events; management sets
// budgets and sees what each person spent, and never chats.
func TestAPersonChatsAndManagementSetsTheBudget(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, e := range []string{
			`{"type":"message_start","message":{"usage":{"input_tokens":1000,"output_tokens":1}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hello, Dana."}}`,
			`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":5}}`,
		} {
			_, _ = io.WriteString(w, "data: "+e+"\n\n")
		}
	}))
	t.Cleanup(provider.Close)
	tools := mcp.NewServer(&mcp.Implementation{Name: "codna"}, nil)
	setup(t, func(c *api.Config) {
		models := model.New(st, testBox, model.WithBaseURLs(map[string]string{model.Anthropic: provider.URL}))
		c.Models = models
		c.Chat = chat.New(st, models, chatTools{tools})
	})
	m := managementClient(t)
	dana := personClient(t, "dana@acme.test", "Dana")

	_, state := dana.do("GET", "/api/chat", nil)
	if !strings.Contains(state["refusal"].(string), "No chat budget") || len(state["models"].([]any)) != 0 {
		t.Errorf("a new instance's chat = %v", state)
	}

	if status, _ := m.do("PUT", "/api/manage/model/keys/anthropic", map[string]any{"key": "sk-ant-test"}); status != http.StatusNoContent && status != http.StatusOK {
		t.Fatalf("key: %d", status)
	}
	if status, body := m.do("PATCH", "/api/manage/model", map[string]any{
		"allowed": []string{"anthropic/claude-sonnet-5-5"}, "default": "anthropic/claude-sonnet-5-5", "budget_cents": 1000,
	}); status != http.StatusOK {
		t.Fatalf("models: %d %v", status, body)
	}
	if status, _ := dana.do("PATCH", "/api/manage/chat", map[string]any{"default_budget_cents": 300}); status != http.StatusForbidden {
		t.Errorf("a person set the chat budget: %d", status)
	}
	if status, body := m.do("PATCH", "/api/manage/chat", map[string]any{"default_budget_cents": 300}); status != http.StatusOK || body["default_budget_cents"] != float64(300) {
		t.Fatalf("default budget: %d %v", status, body)
	}

	_, state = dana.do("GET", "/api/chat", nil)
	if state["refusal"] != "" || state["model"] != "anthropic/claude-sonnet-5-5" || state["budget"].(map[string]any)["cents"] != float64(300) {
		t.Errorf("chat = %v", state)
	}
	// No agent lets her ask it: a list, empty (the chat package tests one that does).
	if agents, ok := state["agents"].([]any); !ok || len(agents) != 0 {
		t.Errorf("the agents dana may ask = %v", state["agents"])
	}

	status, names, data := dana.stream("/api/chat/messages", map[string]any{"text": "Hello"})
	if status != http.StatusOK || strings.Join(names, " ") != "started text done" || data[1]["text"] != "Hello, Dana." ||
		data[0]["seq"] != float64(1) || data[2]["seq"] != float64(3) {
		t.Errorf("streamed %d %v %v", status, names, data)
	}
	// The answer ran on the server (adr/0070): its conversation's stream
	// follows it again, and ends at once now it has ended.
	conv, _ := data[0]["conversation"].(string)
	if status, names, _ := dana.stream("/api/chat/conversations/"+conv+"/stream?after=0", nil); status != http.StatusOK || len(names) != 0 {
		t.Errorf("following an ended answer: %d %v", status, names)
	}
	if status, _ := dana.do("GET", "/api/chat/conversations/"+conv+"/stream?after=x", nil); status != http.StatusBadRequest {
		t.Errorf("following from nowhere: %d", status)
	}
	for _, call := range []string{"stop", "seen"} {
		if status, _ := dana.do("POST", "/api/chat/conversations/"+conv+"/"+call, nil); status != http.StatusNoContent {
			t.Errorf("%s: %d", call, status)
		}
	}
	_, names, data = dana.stream("/api/chat/messages", map[string]any{"text": "  "})
	if strings.Join(names, " ") != "failed" || data[0]["code"] != "invalid" {
		t.Errorf("an empty message streamed %v %v", names, data)
	}

	_, state = dana.do("GET", "/api/chat", nil)
	items := state["conversation"].(map[string]any)["items"].([]any)
	if len(items) != 2 || items[1].(map[string]any)["text"] != "Hello, Dana." {
		t.Errorf("items = %v", items)
	}

	// Several conversations (adr/0070, phase 2): a new one, a message to the
	// one named, and closing one.
	_, _, data = dana.stream("/api/chat/messages", map[string]any{"text": "Elsewhere", "new": true})
	other, _ := data[0]["conversation"].(string)
	if other == "" || other == conv {
		t.Fatalf("a new conversation: %v", data)
	}
	if _, names, _ := dana.stream("/api/chat/messages", map[string]any{"text": "Back", "conversation": conv}); strings.Join(names, " ") != "started text done" {
		t.Errorf("to the first: %v", names)
	}
	_, state = dana.do("GET", "/api/chat", nil)
	if open := state["open"].([]any); len(open) != 2 || open[0].(map[string]any)["id"] != conv || open[0].(map[string]any)["state"] != "idle" {
		t.Errorf("open = %v", state["open"])
	}
	if status, _ := dana.do("POST", "/api/chat/conversations/"+other+"/close", nil); status != http.StatusNoContent {
		t.Errorf("close: %d", status)
	}
	if _, names, data := dana.stream("/api/chat/messages", map[string]any{"text": "Again", "conversation": other}); strings.Join(names, " ") != "failed" || data[0]["code"] != "invalid" {
		t.Errorf("to a closed conversation: %v %v", names, data)
	}
	_, state = dana.do("GET", "/api/chat", nil)
	if len(state["open"].([]any)) != 1 || len(state["closed"].([]any)) != 1 {
		t.Errorf("after close: open %v closed %v", state["open"], state["closed"])
	}

	if status, _ := m.do("GET", "/api/chat", nil); status != http.StatusForbidden {
		t.Errorf("management read a chat: %d", status)
	}
	if status, body := m.do("PUT", "/api/manage/chat/budgets/dana@acme.test", map[string]any{"budget_cents": 50}); status != http.StatusOK || body["budget_cents"] != float64(50) {
		t.Errorf("dana's budget: %d %v", status, body)
	}
	_, got := m.do("GET", "/api/manage/chat", nil)
	people := got["people"].([]any)
	if len(people) != 1 || people[0].(map[string]any)["email"] != "dana@acme.test" || people[0].(map[string]any)["spent_micros"].(float64) <= 0 {
		t.Errorf("budgets = %v", got)
	}
	if uses := got["uses"].([]any); len(uses) != 1 || uses[0].(map[string]any)["model"] != "anthropic/claude-sonnet-5-5" {
		t.Errorf("uses = %v", got["uses"])
	}

	// A group's chat (step 2): a model and a budget for each member.
	_, grp := m.do("POST", "/api/groups", map[string]any{"name": "Lending", "slug": "lending"})
	if status, body := m.do("POST", "/api/groups/"+grp["group"].(map[string]any)["id"].(string)+"/members", map[string]any{"user": "dana@acme.test"}); status >= 300 {
		t.Fatalf("join: %d %v", status, body)
	}
	if status, _ := dana.do("PUT", "/api/manage/chat/groups/lending", map[string]any{"model": nil, "budget_cents": 900}); status != http.StatusForbidden {
		t.Errorf("a person set a group's chat: %d", status)
	}
	if status, _ := m.do("PUT", "/api/manage/chat/groups/nobody", map[string]any{"model": nil, "budget_cents": 900}); status != http.StatusBadRequest {
		t.Errorf("a group that is not there: %d", status)
	}
	status, g := m.do("PUT", "/api/manage/chat/groups/lending", map[string]any{"model": "anthropic/claude-sonnet-5-5", "budget_cents": 900})
	if status != http.StatusOK || g["model"] != "anthropic/claude-sonnet-5-5" || g["budget_cents"] != float64(900) || g["members"] != float64(1) {
		t.Errorf("lending: %d %v", status, g)
	}
	// Dana's own $0.50 still comes first; without it, the group's.
	m.do("PUT", "/api/manage/chat/budgets/dana@acme.test", map[string]any{"budget_cents": nil})
	if _, state = dana.do("GET", "/api/chat", nil); state["budget"].(map[string]any)["cents"] != float64(900) || state["budget"].(map[string]any)["group"] != "Lending" {
		t.Errorf("dana's budget from lending: %v", state["budget"])
	}
	m.do("PUT", "/api/manage/chat/budgets/dana@acme.test", map[string]any{"budget_cents": 50})

	if status, _ := dana.do("POST", "/api/chat/start-over", nil); status != http.StatusNoContent {
		t.Errorf("start over: %d", status)
	}
	_, state = dana.do("GET", "/api/chat", nil)
	closed := state["closed"].([]any)
	if state["conversation"] != nil || len(closed) != 2 {
		t.Fatalf("after start over: %v", state)
	}
	id := closed[0].(map[string]any)["id"].(string)
	if status, _ := dana.do("GET", "/api/chat/conversations/"+id, nil); status != http.StatusOK {
		t.Errorf("dana could not read her closed conversation: %d", status)
	}
	erin := personClient(t, "erin@acme.test", "Erin")
	if status, _ := erin.do("GET", "/api/chat/conversations/"+id, nil); status != http.StatusNotFound {
		t.Errorf("erin read dana's conversation: %d", status)
	}
	for _, call := range []string{"stop", "seen", "close"} {
		if status, _ := erin.do("POST", "/api/chat/conversations/"+id+"/"+call, nil); status != http.StatusNotFound {
			t.Errorf("erin's %s on dana's conversation: %d", call, status)
		}
	}
	if _, names, data := erin.stream("/api/chat/conversations/"+id+"/stream", nil); strings.Join(names, " ") != "failed" || data[0]["code"] != "not_found" {
		t.Errorf("erin followed dana's conversation: %v %v", names, data)
	}
}
