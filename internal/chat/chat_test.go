package chat_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Co-DNA/codna/internal/auth"
	"github.com/Co-DNA/codna/internal/chat"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/markdown"
	"github.com/Co-DNA/codna/internal/model"
	"github.com/Co-DNA/codna/internal/secrets"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
	"github.com/Co-DNA/codna/internal/testdb"
)

// A person's chat (docs/adr/0050): it reads with CoDNA's tools straight
// away, asks before anything that changes something, and stops at the
// person's budget.

var (
	st      *store.Store
	authSvc *auth.Service
)

func TestMain(m *testing.M) {
	s, err := testdb.Open(context.Background(), "chat")
	if err != nil {
		fmt.Fprintf(os.Stderr, "skipping chat tests: %v\n", err)
		os.Exit(m.Run())
	}
	st = s
	authSvc = auth.New(s)
	code := m.Run()
	s.Close()
	os.Exit(code)
}

func ctx() context.Context { return context.Background() }

var mgmt = domain.Management(domain.AuthCLI, uuid.Nil)

const sonnet = "anthropic/claude-sonnet-5-5"

/* ------------------------------------------------- a provider, scripted -- */

// provider answers each call with the next of its scripts, and keeps what
// it was sent.
type provider struct {
	mu      sync.Mutex
	scripts [][]string
	sent    []map[string]any
	// gate, when set, holds each answer after its first three events, until
	// it is closed or the call is given up; begun hears of each one held.
	gate  chan struct{}
	begun chan struct{}
	// pick, when set, chooses the script for a call from what it was sent,
	// for answers that run side by side; nil falls back to scripts.
	pick func(sent string) []string
	// keys are the API keys the calls came with, in order.
	keys []string
}

func (p *provider) serve(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/v1/models" {
			// Which models a person's own key reaches (docs/adr/0072).
			if r.Header.Get("x-api-key") == "sk-ant-refused" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = io.WriteString(w, `{"error":{"message":"invalid x-api-key"}}`)
				return
			}
			_, _ = io.WriteString(w, `{"data":[{"id":"claude-opus-5-5"},{"id":"claude-sonnet-5-5"}]}`)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		p.mu.Lock()
		p.keys = append(p.keys, r.Header.Get("x-api-key"))
		p.mu.Unlock()
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		p.mu.Lock()
		p.sent = append(p.sent, body)
		pick := p.pick
		p.mu.Unlock()
		var script []string
		if pick != nil {
			script = pick(string(raw))
		}
		p.mu.Lock()
		if script == nil && len(p.scripts) > 0 {
			script, p.scripts = p.scripts[0], p.scripts[1:]
		}
		p.mu.Unlock()
		if script == nil {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, `{"error":{"message":"no more scripts"}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		p.mu.Lock()
		gate, begun := p.gate, p.begun
		p.mu.Unlock()
		for i, e := range script {
			if i == 3 && gate != nil {
				w.(http.Flusher).Flush()
				if begun != nil {
					begun <- struct{}{}
				}
				select {
				case <-gate:
				case <-r.Context().Done():
					return
				}
			}
			_, _ = io.WriteString(w, "data: "+e+"\n\n")
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func (p *provider) calls() int { p.mu.Lock(); defer p.mu.Unlock(); return len(p.sent) }

// lastMessages is what the last call was sent as the conversation.
func (p *provider) lastMessages() []any {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.sent[len(p.sent)-1]["messages"].([]any)
}

// says is a script that answers with text.
func says(text string) []string {
	return []string{
		`{"type":"message_start","message":{"usage":{"input_tokens":1000,"output_tokens":1}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		fmt.Sprintf(`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":%q}}`, text),
		`{"type":"content_block_stop","index":0}`,
		`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":20}}`,
	}
}

// calls is a script that calls a tool, having read in tokens.
func callsTool(id, name, input string, in int) []string {
	return []string{
		fmt.Sprintf(`{"type":"message_start","message":{"usage":{"input_tokens":%d,"output_tokens":1}}}`, in),
		fmt.Sprintf(`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":%q,"name":%q,"input":{}}}`, id, name),
		fmt.Sprintf(`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":%q}}`, input),
		`{"type":"content_block_stop","index":0}`,
		`{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":30}}`,
	}
}

/* ------------------------------------------------------ tools, faked -- */

// tools stands in for CoDNA's MCP tools: search only reads, create_document
// changes something.
type tools struct {
	mu     sync.Mutex
	srv    *mcp.Server
	called []string
	// docs and as are the pages get_document and edit_document work on, and
	// whom as.
	docs *document.Service
	as   domain.Actor
}

func newTools() *tools {
	f := &tools{srv: mcp.NewServer(&mcp.Implementation{Name: "codna"}, &mcp.ServerOptions{Instructions: "CoDNA's instructions."})}
	type searchIn struct {
		Query string `json:"query"`
	}
	type createIn struct {
		Title string `json:"title"`
		Space string `json:"space"`
	}
	mcp.AddTool(f.srv, &mcp.Tool{Name: "search", Description: "Search pages", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
		func(_ context.Context, _ *mcp.CallToolRequest, in searchIn) (*mcp.CallToolResult, any, error) {
			f.note("search:" + in.Query)
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "wiki:hr/leave-policy"}}}, nil, nil
		})
	mcp.AddTool(f.srv, &mcp.Tool{Name: "create_document", Description: "Create a page"},
		func(_ context.Context, _ *mcp.CallToolRequest, in createIn) (*mcp.CallToolResult, any, error) {
			f.note("create:" + in.Title)
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "created output:" + in.Title}}}, nil, nil
		})
	type connIn struct {
		Connection string `json:"connection"`
		Path       string `json:"path,omitempty"`
		Method     string `json:"method,omitempty"`
		Body       any    `json:"body,omitempty"`
		Payload    any    `json:"payload,omitempty"`
	}
	mcp.AddTool(f.srv, &mcp.Tool{Name: "read_connection", Description: "Read through a connection", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
		func(_ context.Context, _ *mcp.CallToolRequest, in connIn) (*mcp.CallToolResult, any, error) {
			f.note("read:" + in.Connection + in.Path)
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: `{"tasks":["CAMP-1"]}`}}}, nil, nil
		})
	mcp.AddTool(f.srv, &mcp.Tool{Name: "send_to_connection", Description: "Send through a connection"},
		func(_ context.Context, _ *mcp.CallToolRequest, in connIn) (*mcp.CallToolResult, any, error) {
			f.note(fmt.Sprintf("send:%s:%v", in.Connection, in.Payload))
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "Sent to " + in.Connection}}}, nil, nil
		})
	type docIn struct {
		Document string          `json:"document"`
		Edits    []markdown.Edit `json:"edits,omitempty"`
	}
	mcp.AddTool(f.srv, &mcp.Tool{Name: "get_document", Description: "Read a page", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
		func(ctx context.Context, _ *mcp.CallToolRequest, in docIn) (*mcp.CallToolResult, any, error) {
			f.note("get:" + in.Document)
			d, err := f.docs.Get(ctx, f.as, in.Document)
			if err != nil {
				return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}}}, nil, nil
			}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "Read " + d.Address.String()}},
				StructuredContent: map[string]any{"id": d.ID.String(), "address": d.Address.String(), "title": d.Title, "version": d.Version, "content": d.Content}}, nil, nil
		})
	mcp.AddTool(f.srv, &mcp.Tool{Name: "edit_document", Description: "Change part of a page"},
		func(ctx context.Context, _ *mcp.CallToolRequest, in docIn) (*mcp.CallToolResult, any, error) {
			f.note("edit:" + in.Document)
			if _, err := f.docs.Edit(ctx, f.as, in.Document, document.EditInput{Edits: in.Edits}); err != nil {
				return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}}}, nil, nil
			}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "Saved"}}}, nil, nil
		})
	return f
}

func (f *tools) note(s string) { f.mu.Lock(); f.called = append(f.called, s); f.mu.Unlock() }
func (f *tools) list() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.called...)
}

func (f *tools) Session(ctx context.Context, _ domain.Actor, _ string) (*mcp.ClientSession, error) {
	a, b := mcp.NewInMemoryTransports()
	if _, err := f.srv.Connect(ctx, a, nil); err != nil {
		return nil, err
	}
	return mcp.NewClient(&mcp.Implementation{Name: chatName}, nil).Connect(ctx, b, nil)
}

const chatName = "CoDNA chat"

/* ------------------------------------------------------------ harness -- */

type harness struct {
	chat   *chat.Service
	models *model.Service
	prov   *provider
	tools  *tools
	ana    domain.Actor
}

// setup is an instance whose model budget is $10 and whose chat may use
// Claude Sonnet, with Ana in it. The chat's own budget is the test's to set.
func setup(t *testing.T) *harness {
	t.Helper()
	if st == nil {
		t.Skip("postgres unavailable")
	}
	if err := testdb.Reset(ctx(), st); err != nil {
		t.Fatalf("reset: %v", err)
	}
	box, err := secrets.New(strings.Repeat("ab", 32))
	if err != nil {
		t.Fatal(err)
	}
	p := &provider{}
	srv := p.serve(t)
	models := model.New(st, box, model.WithBaseURLs(map[string]string{model.Anthropic: srv.URL, model.OpenAI: srv.URL}))
	if err := models.SetKey(ctx(), mgmt, model.Anthropic, "sk-ant-test"); err != nil {
		t.Fatal(err)
	}
	allowed, def, budget := []string{sonnet}, sonnet, int64(1000)
	if _, err := models.Set(ctx(), mgmt, model.Change{Allowed: &allowed, Default: &def, BudgetCents: &budget}); err != nil {
		t.Fatal(err)
	}
	f := newTools()
	h := &harness{chat: chat.New(st, models, f, chat.WithOrgName("Acme"), chat.WithDocuments(document.New(st))), models: models, prov: p, tools: f}
	h.ana = person(t, "ana")
	f.docs, f.as = document.New(st), h.ana
	return h
}

func person(t *testing.T, name string) domain.Actor {
	t.Helper()
	u, err := authSvc.CreatePerson(ctx(), mgmt, name+"@codna.test", name, "a-sufficiently-long-password")
	if err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
	a, err := authSvc.ActorByID(ctx(), u.ID)
	if err != nil {
		t.Fatal(err)
	}
	a.Via = domain.AuthSession
	return a
}

// events collects what a message streamed.
type events []chat.Event

// emit keeps what the answer streams after it started: which conversation
// it runs in, and each event's number, are tested on their own.
func (e *events) emit(ev chat.Event) {
	if ev.Type == chat.EventStarted {
		return
	}
	ev.Seq = 0
	*e = append(*e, ev)
}

func (e events) kinds() string {
	var out []string
	for _, ev := range e {
		k := ev.Type
		if ev.Tool != nil {
			k += ":" + ev.Tool.State
		}
		if n := len(out); n > 0 && out[n-1] == k && k == chat.EventText {
			continue
		}
		out = append(out, k)
	}
	return strings.Join(out, " ")
}

func (e events) last() chat.Event { return e[len(e)-1] }

/* -------------------------------------------------------------- tests -- */

// An OpenAI model the instance allows, with a key and a price, is one the
// chat talks to: it calls CoDNA's tools in OpenAI's shape, is given their
// results back, and is paid for at the price management set, what OpenAI
// read from its cache at the cached figure.
func TestTheChatTalksToOpenAI(t *testing.T) {
	h := setup(t)
	const gpt = "openai/gpt-5.2"
	if err := h.models.SetKey(ctx(), mgmt, model.OpenAI, "sk-openai-test"); err != nil {
		t.Fatal(err)
	}
	allowed, def := []string{sonnet, gpt}, gpt
	if _, err := h.models.Set(ctx(), mgmt, model.Change{Prices: map[string]model.Price{gpt: {In: 1.25, Out: 10, Cached: -1}}}); err == nil {
		t.Error("a cached price below nothing was taken")
	}
	if _, err := h.models.Set(ctx(), mgmt, model.Change{Allowed: &allowed, Default: &def, Prices: map[string]model.Price{gpt: {In: 1.25, Out: 10, Cached: 0.125}}}); err != nil {
		t.Fatal(err)
	}
	if err := h.chat.SetDefaultBudget(ctx(), mgmt, 500); err != nil {
		t.Fatal(err)
	}
	if state, err := h.chat.State(ctx(), h.ana); err != nil || !slices.Equal(state.Models, []string{gpt}) {
		t.Fatalf("the chat's models: %v, %v", state.Models, err)
	}
	if set, err := h.chat.Budgets(ctx(), mgmt); err != nil || !slices.Equal(set.Models, []string{gpt, sonnet}) ||
		!slices.Contains(set.Providers, model.OpenAI) {
		t.Errorf("management is told models %v and providers %v, %v", set.Models, set.Providers, err)
	}
	h.prov.scripts = [][]string{
		{
			`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"search","arguments":"{\"query\":\"leave\"}"}}]},"finish_reason":null}]}`,
			`{"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":2000,"completion_tokens":30}}`,
			`[DONE]`,
		},
		{
			`{"choices":[{"index":0,"delta":{"content":"Leave is in [Leave policy](/d/wiki:hr/leave-policy)."},"finish_reason":"stop"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":3000,"completion_tokens":20,"prompt_tokens_details":{"cached_tokens":2000}}}`,
			`[DONE]`,
		},
	}
	var ev events
	if err := h.chat.Send(ctx(), h.ana, "How do I request leave?", gpt, nil, ev.emit); err != nil {
		t.Fatal(err)
	}
	if got := ev.kinds(); got != "tool:running tool:done text done" {
		t.Errorf("streamed %s", got)
	}
	if got := h.tools.list(); len(got) != 1 || got[0] != "search:leave" {
		t.Errorf("tools called: %v", got)
	}
	if tl := h.prov.sent[0]["tools"].([]any); len(tl) == 0 || tl[0].(map[string]any)["type"] != "function" {
		t.Errorf("tools sent as %v", tl)
	}
	msgs := h.prov.lastMessages()
	if len(msgs) != 4 || msgs[0].(map[string]any)["role"] != "system" {
		t.Fatalf("the model was given %v", msgs)
	}
	if m := msgs[3].(map[string]any); m["role"] != "tool" || m["tool_call_id"] != "call_1" || m["content"] != "wiki:hr/leave-policy" {
		t.Errorf("the tool's result was given as %v", m)
	}

	state, err := h.chat.State(ctx(), h.ana)
	if err != nil {
		t.Fatal(err)
	}
	items := state.Conversation.Items
	if len(items) != 3 || !strings.Contains(items[2].Text, "Leave policy") || items[2].Model != gpt {
		t.Errorf("items = %+v", items)
	}
	// 2000 + 1000 in at $1.25, 2000 read from OpenAI's cache at $0.125, and
	// 30 + 20 out at $10 a million tokens.
	if want := int64(3000*1.25 + 2000*0.125 + 50*10); state.Budget.SpentMicros != want {
		t.Errorf("spent %d micros, want %d", state.Budget.SpentMicros, want)
	}
}

// The instance's prices follow Gemini 3.8 Flash's list price to Google's new
// rates on 1 January 2027 by themselves; a price management set stays.
func TestTheListPriceChangesOnItsDate(t *testing.T) {
	setup(t)
	const flash = "gemini/gemini-3.8-flash"
	box, err := secrets.New(strings.Repeat("ab", 32))
	if err != nil {
		t.Fatal(err)
	}
	at := func(when time.Time) model.Settings {
		t.Helper()
		st, err := model.New(st, box, model.WithClock(func() time.Time { return when })).Settings(ctx())
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	allowed := []string{sonnet, flash}
	if _, err := model.New(st, box).Set(ctx(), mgmt, model.Change{Allowed: &allowed}); err != nil {
		t.Fatal(err)
	}
	if p := at(time.Date(2026, 12, 31, 23, 59, 0, 0, time.UTC)).Prices[flash]; p != (model.Price{In: 0.75, Out: 3.75, Cached: 0.075}) {
		t.Errorf("on new year's eve: %+v", p)
	}
	if p := at(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)).Prices[flash]; p != (model.Price{In: 1.50, Out: 7.50, Cached: 0.15}) {
		t.Errorf("on new year's day: %+v", p)
	}
	if p := at(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)).Prices[sonnet]; p != (model.Price{In: 2, Out: 10}) {
		t.Errorf("sonnet on new year's day: %+v", p)
	}
	if _, err := model.New(st, box).Set(ctx(), mgmt, model.Change{Prices: map[string]model.Price{flash: {In: 1, Out: 5, Cached: 0.1}}}); err != nil {
		t.Fatal(err)
	}
	if p := at(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)).Prices[flash]; p != (model.Price{In: 1, Out: 5, Cached: 0.1}) {
		t.Errorf("management's price on new year's day: %+v", p)
	}
}

// Once the person writes again, a page a tool read in the turn before is
// sent cut to its start; in the turn it was read, the model has it whole.
func TestAnEarlierTurnsPageReadIsSentCut(t *testing.T) {
	h := setup(t)
	_ = h.chat.SetDefaultBudget(ctx(), mgmt, 500)
	long := strings.Repeat("Leave is booked in the HR system. ", 400)
	if _, err := document.New(st).Create(ctx(), h.ana, document.CreateInput{Space: domain.SpaceWiki, Path: "hr", Title: "Leave policy", Content: long}); err != nil {
		t.Fatal(err)
	}
	h.prov.scripts = [][]string{
		callsTool("toolu_1", "get_document", `{"document":"wiki:hr/leave-policy"}`, 1000),
		says("It says leave is booked in the HR system."),
		says("Yes, that is all it says."),
	}
	var ev events
	if err := h.chat.Send(ctx(), h.ana, "What does the leave policy say?", "", nil, ev.emit); err != nil {
		t.Fatal(err)
	}
	if err := h.chat.Send(ctx(), h.ana, "Is that all?", "", nil, ev.emit); err != nil {
		t.Fatal(err)
	}
	resultIn := func(call int) string {
		h.prov.mu.Lock()
		defer h.prov.mu.Unlock()
		for _, m := range h.prov.sent[call]["messages"].([]any) {
			for _, c := range m.(map[string]any)["content"].([]any) {
				if b := c.(map[string]any); b["type"] == "tool_result" {
					return b["content"].(string)
				}
			}
		}
		return ""
	}
	if whole := resultIn(1); !strings.Contains(whole, long) {
		t.Errorf("in the turn it was read, the page was sent as %d characters", len(whole))
	}
	cut := resultIn(2)
	if strings.Contains(cut, long) || len([]rune(cut)) > chat.OldResultChars+200 || !strings.Contains(cut, "Call the tool again for the rest.") {
		t.Errorf("a turn later, the page was sent as %d characters", len(cut))
	}
	state, err := h.chat.State(ctx(), h.ana)
	if err != nil {
		t.Fatal(err)
	}
	if state.Conversation.Long {
		t.Error("the conversation says earlier messages are left out")
	}
}

// With no budget set, nobody can chat, and the page says why.
func TestThereIsNoChatWithoutABudget(t *testing.T) {
	h := setup(t)
	state, err := h.chat.State(ctx(), h.ana)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(state.Refusal, "No chat budget") || state.Model != sonnet {
		t.Errorf("state = %+v", state)
	}
	var ev events
	if err := h.chat.Send(ctx(), h.ana, "hello", "", nil, ev.emit); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("sent without a budget: %v", err)
	}
	if h.prov.calls() != 0 {
		t.Error("the model was called")
	}
}

// A question is answered after the chat reads with a tool, which runs
// without asking; the message is recorded with what it cost, against the
// person's budget and the instance's.
func TestTheChatReadsAndAnswers(t *testing.T) {
	h := setup(t)
	if err := h.chat.SetDefaultBudget(ctx(), mgmt, 500); err != nil {
		t.Fatal(err)
	}
	h.prov.scripts = [][]string{
		callsTool("toolu_1", "search", `{"query":"leave"}`, 2000),
		says("Leave is in [Leave policy](/d/wiki:hr/leave-policy)."),
	}
	var ev events
	if err := h.chat.Send(ctx(), h.ana, "How do I request leave?", "", nil, ev.emit); err != nil {
		t.Fatal(err)
	}
	if got := ev.kinds(); got != "tool:running tool:done text done" {
		t.Errorf("streamed %s", got)
	}
	if ev[0].Tool.Sentence != "Search for “leave”" {
		t.Errorf("sentence = %q", ev[0].Tool.Sentence)
	}
	if got := h.tools.list(); len(got) != 1 || got[0] != "search:leave" {
		t.Errorf("tools called: %v", got)
	}
	// The second call was given the tool's result.
	msgs := h.prov.lastMessages()
	result := msgs[2].(map[string]any)["content"].([]any)[0].(map[string]any)
	if result["type"] != "tool_result" || result["content"] != "wiki:hr/leave-policy" {
		t.Errorf("the model was given %v", result)
	}
	frame := h.prov.sent[0]["system"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(frame, "Acme's CoDNA") || !strings.Contains(frame, "CoDNA's instructions.") || !strings.Contains(frame, "ana") {
		t.Errorf("frame = %s", frame)
	}

	state, err := h.chat.State(ctx(), h.ana)
	if err != nil {
		t.Fatal(err)
	}
	items := state.Conversation.Items
	if len(items) != 3 || items[0].Role != "user" || items[1].Tools[0].State != chat.ToolDone || !strings.Contains(items[2].Text, "Leave policy") {
		t.Errorf("items = %+v", items)
	}
	if state.Conversation.Title != "How do I request leave?" {
		t.Errorf("title = %q", state.Conversation.Title)
	}
	// 2000 + 1000 in at $2, 30 + 20 out at $10 a million tokens.
	if want := int64(3000*2 + 50*10); state.Budget.SpentMicros != want {
		t.Errorf("spent %d, want %d", state.Budget.SpentMicros, want)
	}
	settings, err := h.models.Settings(ctx())
	if err != nil {
		t.Fatal(err)
	}
	if settings.SpentMicros != state.Budget.SpentMicros {
		t.Errorf("the instance spent %d", settings.SpentMicros)
	}
	var calls int
	var used []string
	if err := st.Pool().QueryRow(ctx(), `SELECT calls, tools FROM chat_uses WHERE person_id = $1`, h.ana.ID).Scan(&calls, &used); err != nil {
		t.Fatal(err)
	}
	if calls != 2 || len(used) != 1 || used[0] != "search" {
		t.Errorf("recorded %d calls, tools %v", calls, used)
	}
}

// A tool that changes something waits for the person, and runs only when
// they say Do it.
func TestAChangeWaitsForThePerson(t *testing.T) {
	h := setup(t)
	_ = h.chat.SetDefaultBudget(ctx(), mgmt, 500)
	h.prov.scripts = [][]string{
		callsTool("toolu_1", "create_document", `{"title":"leave-summary","space":"output"}`, 1000),
		says("Done."),
	}
	var ev events
	if err := h.chat.Send(ctx(), h.ana, "Write it up as a page", "", nil, ev.emit); err != nil {
		t.Fatal(err)
	}
	if got := ev.kinds(); got != "confirm:waiting waiting" {
		t.Errorf("streamed %s", got)
	}
	if ev[0].Tool.Sentence != "Create the page “leave-summary” in output" {
		t.Errorf("sentence = %q", ev[0].Tool.Sentence)
	}
	if len(h.tools.list()) != 0 {
		t.Fatal("the change ran before the person decided")
	}
	state, _ := h.chat.State(ctx(), h.ana)
	if tl := state.Conversation.Items[1].Tools[0]; tl.State != chat.ToolWaiting || !tl.Asks {
		t.Errorf("tool shown as %+v", tl)
	}
	// Another message cannot jump in while it waits for a decision on its
	// own: Decide carries on.
	ev = nil
	if err := h.chat.Decide(ctx(), h.ana, []chat.Decision{{ID: "toolu_1", Do: true}}, ev.emit); err != nil {
		t.Fatal(err)
	}
	if got := ev.kinds(); got != "tool:running tool:done text done" {
		t.Errorf("streamed %s", got)
	}
	if got := h.tools.list(); len(got) != 1 || got[0] != "create:leave-summary" {
		t.Errorf("tools called: %v", got)
	}
	if err := h.chat.Decide(ctx(), h.ana, []chat.Decision{{ID: "toolu_1", Do: true}}, ev.emit); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("decided twice: %v", err)
	}
}

// Don't is told to the model, which is asked not to try another way; and
// writing again instead of deciding leaves the change undone too.
func TestAChangeThePersonDeclinesIsNotDone(t *testing.T) {
	h := setup(t)
	_ = h.chat.SetDefaultBudget(ctx(), mgmt, 500)
	h.prov.scripts = [][]string{
		callsTool("toolu_1", "create_document", `{"title":"a"}`, 1000),
		says("All right."),
		callsTool("toolu_2", "create_document", `{"title":"b"}`, 1000),
		says("Then what?"),
	}
	var ev events
	_ = h.chat.Send(ctx(), h.ana, "Make a page", "", nil, ev.emit)
	if err := h.chat.Decide(ctx(), h.ana, []chat.Decision{{ID: "toolu_1", Do: false}}, ev.emit); err != nil {
		t.Fatal(err)
	}
	result := h.prov.lastMessages()[2].(map[string]any)["content"].([]any)[0].(map[string]any)
	if result["is_error"] != true || !strings.Contains(result["content"].(string), "chose not to") {
		t.Errorf("the model was told %v", result)
	}

	_ = h.chat.Send(ctx(), h.ana, "Make another", "", nil, ev.emit)
	if err := h.chat.Send(ctx(), h.ana, "No, never mind", "", nil, ev.emit); err != nil {
		t.Fatal(err)
	}
	last := h.prov.lastMessages()
	turn := last[len(last)-1].(map[string]any)["content"].([]any)
	if len(turn) != 2 || turn[0].(map[string]any)["type"] != "tool_result" || turn[1].(map[string]any)["text"] != "No, never mind" {
		t.Errorf("the person's turn was sent as %v", turn)
	}
	if len(h.tools.list()) != 0 {
		t.Errorf("tools called: %v", h.tools.list())
	}
	state, _ := h.chat.State(ctx(), h.ana)
	var states []string
	for _, it := range state.Conversation.Items {
		for _, tl := range it.Tools {
			states = append(states, tl.State)
		}
	}
	if strings.Join(states, ",") != "declined,declined" {
		t.Errorf("tools shown as %v", states)
	}
}

// The budget is checked before every call: once the person's month is
// spent, the chat stops between calls and says so.
func TestTheChatStopsAtThePersonsBudget(t *testing.T) {
	h := setup(t)
	_ = h.chat.SetDefaultBudget(ctx(), mgmt, 500)
	if _, err := h.chat.SetBudget(ctx(), mgmt, "ana@codna.test", ptr(int64(1))); err != nil {
		t.Fatal(err)
	}
	// 10,000 tokens in at $2 a million is 2 cents: more than Ana's 1.
	h.prov.scripts = [][]string{callsTool("toolu_1", "search", `{"query":"leave"}`, 10000), says("never sent")}
	var ev events
	if err := h.chat.Send(ctx(), h.ana, "How do I request leave?", "", nil, ev.emit); err != nil {
		t.Fatal(err)
	}
	if ev.last().Type != chat.EventStopped || !strings.Contains(ev.last().Reason, "Your chat budget") {
		t.Errorf("ended with %+v", ev.last())
	}
	if h.prov.calls() != 1 {
		t.Errorf("the model was called %d times", h.prov.calls())
	}
	state, _ := h.chat.State(ctx(), h.ana)
	if !strings.Contains(state.Refusal, "Your chat budget") || !state.Budget.Own || state.Budget.Cents != 1 {
		t.Errorf("state = %+v", state)
	}

	// Management sees what everyone spent, never what they wrote; a budget
	// of 0 switches the chat off for one person.
	got, err := h.chat.Budgets(ctx(), mgmt)
	if err != nil {
		t.Fatal(err)
	}
	if got.DefaultBudgetCents != 500 || len(got.People) != 1 || got.People[0].SpentMicros != 20300 || *got.People[0].BudgetCents != 1 {
		t.Errorf("budgets = %+v", got)
	}
	if _, err := h.chat.SetBudget(ctx(), mgmt, "ana@codna.test", ptr(int64(0))); err != nil {
		t.Fatal(err)
	}
	state, _ = h.chat.State(ctx(), h.ana)
	if !strings.Contains(state.Refusal, "switched off for you") {
		t.Errorf("refusal = %q", state.Refusal)
	}
	if _, err := h.chat.Budgets(ctx(), h.ana); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("a person read everyone's budgets: %v", err)
	}
}

// Start over closes the conversation, which stays readable by its person
// only; the next message opens a new one.
func TestStartOverKeepsTheOldConversationForItsPerson(t *testing.T) {
	h := setup(t)
	_ = h.chat.SetDefaultBudget(ctx(), mgmt, 500)
	h.prov.scripts = [][]string{says("Hello."), says("Hi again.")}
	var ev events
	_ = h.chat.Send(ctx(), h.ana, "Hello", "", nil, ev.emit)
	if err := h.chat.StartOver(ctx(), h.ana); err != nil {
		t.Fatal(err)
	}
	state, _ := h.chat.State(ctx(), h.ana)
	if state.Conversation != nil || len(state.Closed) != 1 || state.Closed[0].Title != "Hello" {
		t.Fatalf("state = %+v", state)
	}
	old, err := h.chat.Closed(ctx(), h.ana, state.Closed[0].ID)
	if err != nil || len(old.Items) != 2 {
		t.Errorf("closed = %+v, %v", old, err)
	}
	ben := person(t, "ben")
	if _, err := h.chat.Closed(ctx(), ben, state.Closed[0].ID); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("ben read ana's conversation: %v", err)
	}
	_ = h.chat.Send(ctx(), h.ana, "Again", "", nil, ev.emit)
	if msgs := h.prov.lastMessages(); len(msgs) != 1 {
		t.Errorf("the new conversation carried %d messages", len(msgs))
	}

	// Leaving takes them all (people.SetActive calls this as an account is
	// switched off).
	if err := st.Tx(ctx(), func(q *sqlcgen.Queries) error { return chat.Leaving(ctx(), q, h.ana.ID) }); err != nil {
		t.Fatal(err)
	}
	var n int
	_ = st.Pool().QueryRow(ctx(), `SELECT count(*) FROM chat_conversations WHERE owner_id = $1`, h.ana.ID).Scan(&n)
	if n != 0 {
		t.Errorf("%d conversations stayed after ana left", n)
	}
}

// Management runs the instance and never chats; nor does an agent account.
func TestOnlyPeopleChat(t *testing.T) {
	h := setup(t)
	var ev events
	if err := h.chat.Send(ctx(), mgmt, "hello", "", nil, ev.emit); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("management chatted: %v", err)
	}
	if _, err := h.chat.State(ctx(), domain.Actor{ID: uuid.New(), Kind: domain.KindAgent}); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("an agent chatted: %v", err)
	}
}

func ptr[T any](v T) *T { return &v }

// A message carries what the person was looking at: the page, named as
// they may see it, and a passage they selected. The model is told it ahead
// of the message, so "this" means that page; a page they cannot read is
// never named.
func TestAMessageKnowsWhichPageItIsAbout(t *testing.T) {
	h := setup(t)
	_ = h.chat.SetDefaultBudget(ctx(), mgmt, 500)
	docs := document.New(st)
	page, err := docs.Create(ctx(), h.ana, document.CreateInput{Space: domain.SpaceWiki, Path: "hr", Title: "Leave policy", Content: "24 days."})
	if err != nil {
		t.Fatal(err)
	}
	ben := person(t, "ben")
	private, err := docs.Create(ctx(), ben, document.CreateInput{Space: domain.SpaceOutput, Title: "Ben's notes", Content: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	h.prov.scripts = [][]string{says("It gives 24 days."), says("Here.")}
	var ev events
	where := &chat.Context{DocumentID: page.ID.String(), Selection: "24 days."}
	if err := h.chat.Send(ctx(), h.ana, "Summarise this", "", where, ev.emit); err != nil {
		t.Fatal(err)
	}
	first := h.prov.lastMessages()[0].(map[string]any)["content"].([]any)
	note := first[0].(map[string]any)["text"].(string)
	if len(first) != 2 || !strings.Contains(note, `"Leave policy", wiki:hr/leave-policy`) || !strings.Contains(note, "24 days.") ||
		first[1].(map[string]any)["text"] != "Summarise this" {
		t.Errorf("the model was sent %v", first)
	}
	state, _ := h.chat.State(ctx(), h.ana)
	cx := state.Conversation.Items[0].Context
	if cx == nil || cx.Title != "Leave policy" || cx.Address != "wiki:hr/leave-policy" || cx.Selection != "24 days." {
		t.Errorf("the message shows %+v", cx)
	}

	// Ben's page is not Ana's to name: it goes without a page.
	if err := h.chat.Send(ctx(), h.ana, "And this?", "", &chat.Context{DocumentID: private.ID.String()}, ev.emit); err != nil {
		t.Fatal(err)
	}
	state, _ = h.chat.State(ctx(), h.ana)
	if cx := state.Conversation.Items[2].Context; cx != nil {
		t.Errorf("a page ana cannot read was named: %+v", cx)
	}
	raw, _ := json.Marshal(h.prov.lastMessages())
	if strings.Contains(string(raw), "Ben's notes") {
		t.Error("the model was told the name of a page ana cannot read")
	}
}

// A message can point to pages: ones the person just added to raw from the
// chat, and ones they picked with @. Each is named as they may see it; the
// model is told which were just added; a page they cannot read is left out.
func TestAMessagePointsToThePagesItWasGiven(t *testing.T) {
	h := setup(t)
	_ = h.chat.SetDefaultBudget(ctx(), mgmt, 500)
	docs := document.New(st)
	report, err := docs.Create(ctx(), h.ana, document.CreateInput{Space: domain.SpaceOutput, Title: "Q3 HR report", Content: "Numbers."})
	if err != nil {
		t.Fatal(err)
	}
	policy, err := docs.Create(ctx(), h.ana, document.CreateInput{Space: domain.SpaceWiki, Path: "hr", Title: "Leave policy", Content: "24 days."})
	if err != nil {
		t.Fatal(err)
	}
	ben := person(t, "ben")
	private, err := docs.Create(ctx(), ben, document.CreateInput{Space: domain.SpaceOutput, Title: "Ben's notes", Content: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	h.prov.scripts = [][]string{says("Read them.")}
	var ev events
	where := &chat.Context{Pages: []chat.PageRef{
		{DocumentID: report.ID.String(), Added: true},
		{DocumentID: policy.ID.String()},
		{DocumentID: private.ID.String()},
		{DocumentID: report.ID.String()},
	}}
	if err := h.chat.Send(ctx(), h.ana, "Does the report agree with the policy?", "", where, ev.emit); err != nil {
		t.Fatal(err)
	}
	note := h.prov.lastMessages()[0].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(note, `added to raw, as source material: "Q3 HR report"`) || !strings.Contains(note, `points this message at these pages: "Leave policy" (wiki:hr/leave-policy)`) ||
		strings.Contains(note, "Ben's notes") {
		t.Errorf("the model was told %q", note)
	}
	state, _ := h.chat.State(ctx(), h.ana)
	pages := state.Conversation.Items[0].Context.Pages
	if len(pages) != 2 || !pages[0].Added || pages[0].Title != "Q3 HR report" || pages[1].Added {
		t.Errorf("the message shows %+v", pages)
	}
}

// An answer says which pages it read and which it changed, and a change that
// waits shows what it would do; what the chat keeps for that never reaches
// the model.
func TestAnAnswerSaysWhichPagesItUsed(t *testing.T) {
	h := setup(t)
	_ = h.chat.SetDefaultBudget(ctx(), mgmt, 500)
	docs := document.New(st)
	policy, err := docs.Create(ctx(), h.ana, document.CreateInput{Space: domain.SpaceWiki, Path: "hr", Title: "Leave policy", Content: "Annual leave is 24 days.\n"})
	if err != nil {
		t.Fatal(err)
	}
	h.prov.scripts = [][]string{
		callsTool("toolu_1", "get_document", `{"document":"wiki:hr/leave-policy"}`, 1000),
		callsTool("toolu_2", "edit_document", `{"document":"wiki:hr/leave-policy","edits":[{"op":"replace","old":"24 days","new":"25 days"}]}`, 1000),
		says("Changed it."),
	}
	var ev events
	if err := h.chat.Send(ctx(), h.ana, "Make it 25 days", "", nil, ev.emit); err != nil {
		t.Fatal(err)
	}
	if got := ev.kinds(); got != "tool:running tool:done confirm:waiting waiting" {
		t.Fatalf("streamed %s", got)
	}
	if p := ev[1].Tool.Page; p == nil || p.Address != "wiki:hr/leave-policy" || p.Title != "Leave policy" || p.DocumentID != policy.ID.String() || ev[1].Tool.Changed {
		t.Errorf("read shown as %+v", ev[1].Tool)
	}
	pv := ev[2].Tool.Preview
	if pv == nil || pv.Address != "wiki:hr/leave-policy" || !strings.Contains(pv.Diff, "-Annual leave is 24 days.") || !strings.Contains(pv.Diff, "+Annual leave is 25 days.") || pv.Problem != "" {
		t.Errorf("preview %+v", pv)
	}
	for _, m := range h.prov.lastMessages() {
		if raw, _ := json.Marshal(m); strings.Contains(string(raw), `"keep"`) || strings.Contains(string(raw), `"page"`) {
			t.Errorf("the model was sent what the chat keeps: %s", raw)
		}
	}
	state, _ := h.chat.State(ctx(), h.ana)
	read, change := state.Conversation.Items[1].Tools[0], state.Conversation.Items[2].Tools[0]
	if read.Page == nil || read.Page.Title != "Leave policy" {
		t.Errorf("read kept as %+v", read)
	}
	if change.State != chat.ToolWaiting || change.Preview == nil || !strings.Contains(change.Preview.Diff, "+Annual leave is 25 days.") {
		t.Errorf("waiting change shown as %+v", change)
	}
	if d, _ := docs.Get(ctx(), h.ana, policy.ID.String()); d.Version != 1 {
		t.Fatal("the preview changed the page")
	}

	ev = nil
	if err := h.chat.Decide(ctx(), h.ana, []chat.Decision{{ID: "toolu_2", Do: true}}, ev.emit); err != nil {
		t.Fatal(err)
	}
	if p := ev[1].Tool.Page; p == nil || !ev[1].Tool.Changed || p.Version != 2 {
		t.Errorf("change shown as %+v", ev[1].Tool)
	}
	state, _ = h.chat.State(ctx(), h.ana)
	if tl := state.Conversation.Items[2].Tools[0]; tl.Page == nil || !tl.Changed || tl.Preview != nil {
		t.Errorf("change kept as %+v", tl)
	}
}

// A change that would not apply as written says so before the person
// decides.
func TestAChangeThatWouldNotApplySaysSo(t *testing.T) {
	h := setup(t)
	_ = h.chat.SetDefaultBudget(ctx(), mgmt, 500)
	if _, err := document.New(st).Create(ctx(), h.ana, document.CreateInput{Space: domain.SpaceWiki, Title: "Leave policy", Content: "24 days.\n"}); err != nil {
		t.Fatal(err)
	}
	h.prov.scripts = [][]string{
		callsTool("toolu_1", "edit_document", `{"document":"wiki:leave-policy","edits":[{"op":"replace","old":"30 days","new":"31 days"}]}`, 1000),
	}
	var ev events
	if err := h.chat.Send(ctx(), h.ana, "Fix it", "", nil, ev.emit); err != nil {
		t.Fatal(err)
	}
	if pv := ev[0].Tool.Preview; pv == nil || !strings.Contains(pv.Problem, `"30 days" does not occur`) || strings.HasSuffix(pv.Problem, "invalid") ||
		strings.Contains(pv.Problem, "nothing was saved") || pv.Diff != "" || pv.Title != "Leave policy" {
		t.Errorf("preview %+v", pv)
	}
}

/* ------------------------------------------------------------- groups -- */

func group(t *testing.T, slug, name string) sqlcgen.Group {
	t.Helper()
	g, err := st.CreateGroup(ctx(), sqlcgen.CreateGroupParams{ID: uuid.Must(uuid.NewV7()), Slug: slug, Name: name})
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func join(t *testing.T, g sqlcgen.Group, who domain.Actor) {
	t.Helper()
	if err := st.AddGroupMember(ctx(), sqlcgen.AddGroupMemberParams{GroupID: g.ID, UserID: who.ID}); err != nil {
		t.Fatal(err)
	}
}

// A group gives its members a model and a budget (docs/adr/0050, step 2): a
// person's own budget comes first, then the highest of their groups', then
// everyone's; they pick among their groups' models and the chat's default.
func TestAGroupGivesItsMembersAModelAndABudget(t *testing.T) {
	h := setup(t)
	const haiku = "anthropic/claude-haiku-5-5"
	allowed, def := []string{sonnet, haiku}, sonnet
	if _, err := h.models.Set(ctx(), mgmt, model.Change{Allowed: &allowed, Default: &def}); err != nil {
		t.Fatal(err)
	}
	_ = h.chat.SetDefaultBudget(ctx(), mgmt, 100)
	docs, ops := group(t, "docs", "Documents team"), group(t, "ops", "Operations")
	ben, cara := person(t, "ben"), person(t, "cara")
	join(t, docs, h.ana)
	join(t, ops, h.ana)
	join(t, docs, ben)

	state, _ := h.chat.State(ctx(), h.ana)
	if !slices.Equal(state.Models, []string{sonnet}) || state.Budget.Cents != 100 || state.Budget.Group != "" {
		t.Errorf("before groups have a chat: %v, %+v", state.Models, state.Budget)
	}

	if _, err := h.chat.SetGroup(ctx(), mgmt, "docs", ptr("openai/gpt-9"), nil); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("a model the chat cannot use: %v", err)
	}
	if _, err := h.chat.SetGroup(ctx(), h.ana, "docs", ptr(haiku), nil); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("a person set a group's chat: %v", err)
	}
	if _, err := h.chat.SetGroup(ctx(), mgmt, "nobody", nil, ptr[int64](5)); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("a group that is not there: %v", err)
	}
	if _, err := h.chat.SetGroup(ctx(), mgmt, domain.EveryoneGroupID.String(), nil, ptr[int64](5)); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("everyone set as a group: %v", err)
	}
	g, err := h.chat.SetGroup(ctx(), mgmt, "docs", ptr(haiku), ptr[int64](300))
	if err != nil || g.Members != 2 || g.Model == nil || *g.Model != haiku || g.BudgetCents == nil || *g.BudgetCents != 300 {
		t.Fatalf("set docs: %+v, %v", g, err)
	}
	if _, err := h.chat.SetGroup(ctx(), mgmt, ops.ID.String(), nil, ptr[int64](500)); err != nil {
		t.Fatal(err)
	}

	// Ana is in both: the higher budget, and the documents team's model first.
	state, _ = h.chat.State(ctx(), h.ana)
	if !slices.Equal(state.Models, []string{haiku, sonnet}) || state.Model != haiku || state.Budget.Cents != 500 || state.Budget.Group != "Operations" {
		t.Errorf("ana: %v %s, %+v", state.Models, state.Model, state.Budget)
	}
	state, _ = h.chat.State(ctx(), ben)
	if !slices.Equal(state.Models, []string{haiku, sonnet}) || state.Budget.Cents != 300 || state.Budget.Group != "Documents team" {
		t.Errorf("ben: %v, %+v", state.Models, state.Budget)
	}
	state, _ = h.chat.State(ctx(), cara)
	if !slices.Equal(state.Models, []string{sonnet}) || state.Budget.Cents != 100 || state.Budget.Group != "" {
		t.Errorf("cara, in no group: %v, %+v", state.Models, state.Budget)
	}

	// A person's own budget comes before their groups'.
	if _, err := h.chat.SetBudget(ctx(), mgmt, ben.ID.String(), ptr[int64](50)); err != nil {
		t.Fatal(err)
	}
	if state, _ = h.chat.State(ctx(), ben); state.Budget.Cents != 50 || !state.Budget.Own || state.Budget.Group != "" {
		t.Errorf("ben's own: %+v", state.Budget)
	}
	// A group's $0 switches the chat off for members with nothing higher.
	_, _ = h.chat.SetBudget(ctx(), mgmt, ben.ID.String(), nil)
	_, _ = h.chat.SetGroup(ctx(), mgmt, "docs", ptr(haiku), ptr[int64](0))
	if state, _ = h.chat.State(ctx(), ben); state.Refusal != "The chat is switched off for Documents team. Management can set a budget." {
		t.Errorf("ben, switched off: %q", state.Refusal)
	}

	// A model that is not among a person's is refused.
	var ev events
	if err := h.chat.Send(ctx(), cara, "Hello", haiku, nil, ev.emit); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("cara sent to haiku: %v", err)
	}
	h.prov.scripts = [][]string{says("Hi.")}
	if err := h.chat.Send(ctx(), h.ana, "Hello", haiku, nil, ev.emit); err != nil {
		t.Fatal(err)
	}

	// Management sees each group, and spending by group, person and model.
	set, err := h.chat.Budgets(ctx(), mgmt)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(set.Models, []string{sonnet, haiku}) || len(set.Groups) != 2 {
		t.Fatalf("settings: %v, %+v", set.Models, set.Groups)
	}
	for _, g := range set.Groups {
		if g.Messages != 1 || g.SpentMicros <= 0 {
			t.Errorf("%s spent %+v", g.Slug, g)
		}
	}
	if len(set.Uses) != 1 || set.Uses[0].Email != "ana@codna.test" || set.Uses[0].Model != haiku || set.Uses[0].Messages != 1 {
		t.Errorf("uses %+v", set.Uses)
	}
	for _, p := range set.People {
		if p.Email == "ana@codna.test" && (p.EffectiveCents != 500 || p.Group != "Operations") {
			t.Errorf("ana as management sees her: %+v", p)
		}
	}

	// Both cleared, the group has no chat of its own again.
	if g, err := h.chat.SetGroup(ctx(), mgmt, "docs", nil, nil); err != nil || g.Model != nil || g.BudgetCents != nil {
		t.Errorf("cleared: %+v, %v", g, err)
	}
	if state, _ = h.chat.State(ctx(), ben); !slices.Equal(state.Models, []string{sonnet}) || state.Budget.Cents != 100 {
		t.Errorf("ben after docs was cleared: %v, %+v", state.Models, state.Budget)
	}
}

/* -------------------------------------------------------- connections -- */

// Step 3 (docs/adr/0050): a read through a connection runs at once; a send
// waits for the person, saying where it goes and showing exactly what.
func TestTheChatReadsAtOnceAndAsksBeforeItSends(t *testing.T) {
	h := setup(t)
	_ = h.chat.SetDefaultBudget(ctx(), mgmt, 500)
	h.prov.scripts = [][]string{
		callsTool("toolu_1", "read_connection", `{"connection":"jira","path":"/mine"}`, 1000),
		callsTool("toolu_2", "send_to_connection", `{"connection":"campaigns","payload":"The March campaign is live."}`, 1000),
		says("Sent."),
	}
	var ev events
	if err := h.chat.Send(ctx(), h.ana, "Bring my tasks, then tell the campaigns channel", "", nil, ev.emit); err != nil {
		t.Fatal(err)
	}
	if got := ev.kinds(); got != "tool:running tool:done confirm:waiting waiting" {
		t.Fatalf("streamed %s", got)
	}
	if ev[0].Tool.Sentence != "Read /mine from jira" {
		t.Errorf("read: %q", ev[0].Tool.Sentence)
	}
	send := ev[2].Tool
	if send.Sentence != "Send to campaigns: “The March campaign is live.”" || send.Preview == nil ||
		send.Preview.Sends != "The March campaign is live." || send.Preview.Address != "campaigns" {
		t.Errorf("send asked as %+v %+v", send, send.Preview)
	}
	if got := h.tools.list(); len(got) != 1 || got[0] != "read:jira/mine" {
		t.Fatalf("before deciding, the tools did %v", got)
	}
	ev = nil
	if err := h.chat.Decide(ctx(), h.ana, []chat.Decision{{ID: "toolu_2", Do: true}}, ev.emit); err != nil {
		t.Fatal(err)
	}
	if got := h.tools.list(); len(got) != 2 || got[1] != "send:campaigns:The March campaign is live." {
		t.Errorf("after Do it, the tools did %v", got)
	}
}

func TestASendSaysWhatItDoes(t *testing.T) {
	for input, want := range map[string]string{
		`{"connection":"jira","payload":{"transition":{"key":"CAMP-1","to":"Done"}}}`:   "Move CAMP-1 to Done in jira",
		`{"connection":"jira","payload":{"comment":{"key":"CAMP-1","body":"Shipped"}}}`: "Comment on CAMP-1 in jira: “Shipped”",
		`{"connection":"crm","payload":{"method":"patch","path":"/deals/7"}}`:           "PATCH /deals/7 through crm",
		`{"connection":"teams","payload":{"text":"Hello"}}`:                             "Send to teams: “Hello”",
		`{"connection":"hook","payload":{"event":"x"}}`:                                 "Send a message to hook",
		`{"connection":"tasks","jql":"assignee = currentUser()"}`:                       "",
	} {
		name := "send_to_connection"
		if strings.Contains(input, "jql") {
			name, want = "read_connection", "Search tasks for “assignee = currentUser()”"
		}
		if got := chat.Describe(name, json.RawMessage(input)); got != want {
			t.Errorf("%s = %q, want %q", input, got, want)
		}
	}
}
