package model

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// sse is a provider streaming its answer: it records what it was sent and
// writes the events given.
type sse struct {
	path, header string
	got          map[string]any
	status       int
	events       []string
}

func (f *sse) serve(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.path = r.URL.Path + "?" + r.URL.RawQuery
		f.header = r.Header.Get("x-goog-api-key") + r.Header.Get("X-Api-Key") + r.Header.Get("Authorization")
		raw, _ := io.ReadAll(r.Body)
		f.got = map[string]any{}
		_ = json.Unmarshal(raw, &f.got)
		if f.status != 0 && f.status != 200 {
			w.WriteHeader(f.status)
			_, _ = io.WriteString(w, `{"error":{"message":"slow down"}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, e := range f.events {
			_, _ = io.WriteString(w, e+"\n\n")
			w.(http.Flusher).Flush()
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// A conversation as the chat keeps it: the person asked, the model called a
// tool, the tool answered.
var conversation = []Message{
	{Role: "user", Blocks: []Block{{Type: BlockText, Text: "How do I request leave?"}}},
	{Role: "assistant", Blocks: []Block{
		{Type: BlockText, Text: "Let me look."},
		{Type: BlockToolUse, ID: "toolu_1", Name: "search", Input: json.RawMessage(`{"query":"leave"}`), Signature: "sig-1"},
	}},
	{Role: "user", Blocks: []Block{{Type: BlockToolResult, ID: "toolu_1", Name: "search", Text: "wiki:hr/leave"}}},
}

var tools = []ToolSpec{{Name: "search", Description: "Search pages", Schema: json.RawMessage(`{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object","properties":{"query":{"type":"string"}}}`)}}

// Anthropic is sent the frame, the tools and the conversation in its own
// shape, cached, and its stream is read into text, tool calls and what they
// cost.
func TestAnthropicConversesWithTools(t *testing.T) {
	f := &sse{events: []string{
		`event: message_start` + "\n" + `data: {"type":"message_start","message":{"usage":{"input_tokens":100,"cache_creation_input_tokens":1000,"cache_read_input_tokens":2000,"output_tokens":1}}}`,
		`event: content_block_start` + "\n" + `data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		`event: content_block_delta` + "\n" + `data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Reading "}}`,
		`event: content_block_delta` + "\n" + `data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"it."}}`,
		`event: content_block_stop` + "\n" + `data: {"type":"content_block_stop","index":0}`,
		`event: content_block_start` + "\n" + `data: {"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"toolu_2","name":"get_document","input":{}}}`,
		`event: content_block_delta` + "\n" + `data: {"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"document\":"}}`,
		`event: content_block_delta` + "\n" + `data: {"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"\"wiki:hr/leave\"}"}}`,
		`event: content_block_stop` + "\n" + `data: {"type":"content_block_stop","index":1}`,
		`event: message_delta` + "\n" + `data: {"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":50}}`,
		`event: message_stop` + "\n" + `data: {"type":"message_stop"}`,
	}}
	srv := f.serve(t)
	var streamed strings.Builder
	got, err := service(Anthropic, srv.URL).converse(context.Background(), "sk-ant",
		Turn{Model: "anthropic/claude-sonnet-5-5", Frame: "the frame", Tools: tools, Messages: conversation},
		Price{In: 2, Out: 10}, func(s string) { streamed.WriteString(s) })
	if err != nil {
		t.Fatal(err)
	}
	if f.path != "/v1/messages?" || f.header != "sk-ant" {
		t.Errorf("asked %s with %q", f.path, f.header)
	}
	if streamed.String() != "Reading it." {
		t.Errorf("streamed %q", streamed.String())
	}
	if got.Stop != StopToolUse || len(got.Blocks) != 2 || got.Blocks[0].Text != "Reading it." ||
		got.Blocks[1].Type != BlockToolUse || got.Blocks[1].ID != "toolu_2" || string(got.Blocks[1].Input) != `{"document":"wiki:hr/leave"}` {
		t.Errorf("reply = %+v", got)
	}
	// 100 in, 1000 written to the cache at 1.25×, 2000 read from it at 0.1×,
	// 50 out: 100×2 + 1000×2.5 + 2000×0.2 + 50×10 micros.
	if got.In != 3100 || got.Out != 50 || got.CostMicros != 200+2500+400+500 {
		t.Errorf("counted in %d out %d cost %d", got.In, got.Out, got.CostMicros)
	}

	if f.got["stream"] != true || f.got["model"] != "claude-sonnet-5-5" {
		t.Errorf("sent %v", f.got)
	}
	tool := f.got["tools"].([]any)[0].(map[string]any)
	if _, ok := tool["input_schema"].(map[string]any)["$schema"]; ok || tool["cache_control"] == nil {
		t.Errorf("tool sent as %v", tool)
	}
	msgs := f.got["messages"].([]any)
	if len(msgs) != 3 {
		t.Fatalf("sent %d messages", len(msgs))
	}
	call := msgs[1].(map[string]any)["content"].([]any)[1].(map[string]any)
	if call["type"] != "tool_use" || call["id"] != "toolu_1" || call["input"].(map[string]any)["query"] != "leave" {
		t.Errorf("tool call sent as %v", call)
	}
	result := msgs[2].(map[string]any)["content"].([]any)[0].(map[string]any)
	if result["type"] != "tool_result" || result["tool_use_id"] != "toolu_1" || result["content"] != "wiki:hr/leave" || result["cache_control"] == nil {
		t.Errorf("tool result sent as %v", result)
	}
}

// Gemini is sent the conversation as contents, with each call's thought
// signature given back, and its stream is read the same way.
func TestGeminiConversesWithTools(t *testing.T) {
	f := &sse{events: []string{
		`data: {"candidates":[{"content":{"role":"model","parts":[{"text":"thinking","thought":true}]}}]}`,
		`data: {"candidates":[{"content":{"role":"model","parts":[{"text":"Reading "}]}}]}`,
		`data: {"candidates":[{"content":{"role":"model","parts":[{"text":"it."}]}}]}`,
		`data: {"candidates":[{"content":{"role":"model","parts":[{"functionCall":{"name":"get_document","args":{"document":"wiki:hr/leave"}},"thoughtSignature":"sig-2"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":1000,"candidatesTokenCount":40,"thoughtsTokenCount":10}}`,
	}}
	srv := f.serve(t)
	var streamed strings.Builder
	got, err := service(Gemini, srv.URL).converse(context.Background(), "g-key",
		Turn{Model: "gemini/gemini-3.8-flash", Frame: "the frame", Tools: tools, Messages: conversation},
		Price{In: 0.75, Out: 3.75}, func(s string) { streamed.WriteString(s) })
	if err != nil {
		t.Fatal(err)
	}
	if f.path != "/v1beta/models/gemini-3.8-flash:streamGenerateContent?alt=sse" || f.header != "g-key" {
		t.Errorf("asked %s with %q", f.path, f.header)
	}
	if streamed.String() != "Reading it." {
		t.Errorf("streamed %q", streamed.String())
	}
	if got.Stop != StopToolUse || len(got.Blocks) != 2 || got.Blocks[0].Text != "Reading it." ||
		got.Blocks[1].Name != "get_document" || got.Blocks[1].Signature != "sig-2" || got.Blocks[1].ID == "" {
		t.Errorf("reply = %+v", got)
	}
	if got.In != 1000 || got.Out != 50 || got.CostMicros != 750+188 {
		t.Errorf("counted in %d out %d cost %d", got.In, got.Out, got.CostMicros)
	}

	contents := f.got["contents"].([]any)
	if len(contents) != 3 {
		t.Fatalf("sent %d contents", len(contents))
	}
	model := contents[1].(map[string]any)
	if model["role"] != "model" {
		t.Errorf("the model's turn sent as %v", model)
	}
	call := model["parts"].([]any)[1].(map[string]any)
	if call["thoughtSignature"] != "sig-1" || call["functionCall"].(map[string]any)["name"] != "search" {
		t.Errorf("call sent as %v", call)
	}
	resp := contents[2].(map[string]any)["parts"].([]any)[0].(map[string]any)["functionResponse"].(map[string]any)
	if resp["name"] != "search" || resp["response"].(map[string]any)["result"] != "wiki:hr/leave" {
		t.Errorf("result sent as %v", resp)
	}
	decl := f.got["tools"].([]any)[0].(map[string]any)["functionDeclarations"].([]any)[0].(map[string]any)
	if _, ok := decl["parametersJsonSchema"].(map[string]any)["$schema"]; ok {
		t.Errorf("declared as %v", decl)
	}
}

// A call another provider's model made is given to Gemini with the
// signature that lets it through, and messages from one side that follow
// each other are sent as one.
func TestGeminiTakesAnotherModelsCalls(t *testing.T) {
	f := &sse{events: []string{`data: {"candidates":[{"content":{"parts":[{"text":"ok"}]},"finishReason":"STOP"}]}`}}
	srv := f.serve(t)
	msgs := append([]Message{}, conversation...)
	msgs[1].Blocks = []Block{{Type: BlockToolUse, ID: "toolu_1", Name: "search", Input: json.RawMessage(`{"query":"leave"}`)}}
	msgs = append(msgs, Message{Role: "user", Blocks: []Block{{Type: BlockText, Text: "and sick days?"}}})
	if _, err := service(Gemini, srv.URL).converse(context.Background(), "g", Turn{Model: "gemini/gemini-3.8-flash", Messages: msgs}, Price{}, nil); err != nil {
		t.Fatal(err)
	}
	contents := f.got["contents"].([]any)
	if len(contents) != 3 {
		t.Fatalf("sent %d contents, want the last two from the person as one", len(contents))
	}
	call := contents[1].(map[string]any)["parts"].([]any)[0].(map[string]any)
	if call["thoughtSignature"] != geminiSkipSignature {
		t.Errorf("call sent as %v", call)
	}
	if parts := contents[2].(map[string]any)["parts"].([]any); len(parts) != 2 {
		t.Errorf("the person's turn has %d parts", len(parts))
	}
}

// OpenAI is sent the frame as the system message, each call's input as a
// string and each result as a message of its own, and its stream of chunks
// is read into text, tool calls and what they cost.
func TestOpenAIConversesWithTools(t *testing.T) {
	if !CanConverse("openai/gpt-5.2") || CanConverse("mistral/large") {
		t.Error("the chat should talk to OpenAI, and only to the providers it knows")
	}
	f := &sse{events: []string{
		`data: {"choices":[{"index":0,"delta":{"role":"assistant","content":""},"finish_reason":null}],"usage":null}`,
		`data: {"choices":[{"index":0,"delta":{"content":"Reading "},"finish_reason":null}],"usage":null}`,
		`data: {"choices":[{"index":0,"delta":{"content":"it."},"finish_reason":null}],"usage":null}`,
		`data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_2","type":"function","function":{"name":"get_document","arguments":""}}]},"finish_reason":null}],"usage":null}`,
		`data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"document\":"}}]},"finish_reason":null}],"usage":null}`,
		`data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"wiki:hr/leave\"}"}}]},"finish_reason":null}],"usage":null}`,
		`data: {"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}],"usage":null}`,
		`data: {"choices":[],"usage":{"prompt_tokens":1000,"completion_tokens":50,"prompt_tokens_details":{"cached_tokens":800}}}`,
		`data: [DONE]`,
	}}
	srv := f.serve(t)
	var streamed strings.Builder
	got, err := service(OpenAI, srv.URL).converse(context.Background(), "o-key",
		Turn{Model: "openai/gpt-5.2", Frame: "the frame", Tools: tools, Messages: conversation},
		Price{In: 1.25, Out: 10}, func(s string) { streamed.WriteString(s) })
	if err != nil {
		t.Fatal(err)
	}
	if f.path != "/v1/chat/completions?" || f.header != "Bearer o-key" {
		t.Errorf("asked %s with %q", f.path, f.header)
	}
	if streamed.String() != "Reading it." {
		t.Errorf("streamed %q", streamed.String())
	}
	if got.Stop != StopToolUse || len(got.Blocks) != 2 || got.Blocks[0].Text != "Reading it." ||
		got.Blocks[1].Type != BlockToolUse || got.Blocks[1].ID != "call_2" || got.Blocks[1].Name != "get_document" ||
		string(got.Blocks[1].Input) != `{"document":"wiki:hr/leave"}` {
		t.Errorf("reply = %+v", got)
	}
	// With no cached figure in the price, what was read from the cache counts
	// at the full price: 1000×1.25 + 50×10 micros.
	if got.In != 1000 || got.Out != 50 || got.CostMicros != 1250+500 {
		t.Errorf("counted in %d out %d cost %d", got.In, got.Out, got.CostMicros)
	}

	if f.got["stream"] != true || f.got["model"] != "gpt-5.2" || f.got["max_completion_tokens"] != float64(MaxOutputTokens) ||
		f.got["stream_options"].(map[string]any)["include_usage"] != true {
		t.Errorf("sent %v", f.got)
	}
	tool := f.got["tools"].([]any)[0].(map[string]any)
	fn := tool["function"].(map[string]any)
	if _, ok := fn["parameters"].(map[string]any)["$schema"]; ok || tool["type"] != "function" || fn["name"] != "search" {
		t.Errorf("tool sent as %v", tool)
	}
	msgs := f.got["messages"].([]any)
	if len(msgs) != 4 {
		t.Fatalf("sent %d messages", len(msgs))
	}
	if m := msgs[0].(map[string]any); m["role"] != "system" || m["content"] != "the frame" {
		t.Errorf("frame sent as %v", m)
	}
	if m := msgs[1].(map[string]any); m["role"] != "user" || m["content"] != "How do I request leave?" {
		t.Errorf("question sent as %v", m)
	}
	asked := msgs[2].(map[string]any)
	call := asked["tool_calls"].([]any)[0].(map[string]any)
	if asked["role"] != "assistant" || asked["content"] != "Let me look." || call["id"] != "toolu_1" ||
		call["function"].(map[string]any)["arguments"] != `{"query":"leave"}` {
		t.Errorf("tool call sent as %v", asked)
	}
	if _, ok := call["thoughtSignature"]; ok {
		t.Errorf("Gemini's signature went to OpenAI: %v", call)
	}
	if m := msgs[3].(map[string]any); m["role"] != "tool" || m["tool_call_id"] != "toolu_1" || m["content"] != "wiki:hr/leave" {
		t.Errorf("tool result sent as %v", m)
	}
}

// A call another provider's model made with a long id reaches OpenAI with
// one it takes, the same on its result; a failed result says so; and what
// the person wrote after the results follows them.
func TestOpenAITakesAnotherModelsCalls(t *testing.T) {
	f := &sse{events: []string{`data: {"choices":[{"index":0,"delta":{"content":"ok"},"finish_reason":"stop"}]}`, `data: [DONE]`}}
	srv := f.serve(t)
	long := "projects/acme/locations/global/calls/" + strings.Repeat("x", 30)
	msgs := []Message{
		conversation[0],
		{Role: "assistant", Blocks: []Block{{Type: BlockToolUse, ID: long, Name: "search", Input: json.RawMessage(`not json`), Signature: "sig-1"}}},
		{Role: "user", Blocks: []Block{{Type: BlockToolResult, ID: long, Name: "search", Text: "The tool failed: no index", IsError: true}}},
		{Role: "user", Blocks: []Block{{Type: BlockText, Text: "and sick days?"}}},
	}
	got, err := service(OpenAI, srv.URL).converse(context.Background(), "o", Turn{Model: "openai/gpt-5.2", Messages: msgs}, Price{}, nil)
	if err != nil || got.Stop != StopEnd || len(got.Blocks) != 1 || got.Blocks[0].Text != "ok" {
		t.Fatalf("reply = %+v, %v", got, err)
	}
	sent := f.got["messages"].([]any)
	if len(sent) != 4 {
		t.Fatalf("sent %d messages, want no frame, the question, the call, its result and the next question", len(sent))
	}
	asked := sent[1].(map[string]any)
	call := asked["tool_calls"].([]any)[0].(map[string]any)
	id, _ := call["id"].(string)
	if _, ok := asked["content"]; ok || id == "" || len(id) > openaiCallIDMax || call["function"].(map[string]any)["arguments"] != "{}" {
		t.Errorf("call sent as %v", asked)
	}
	if m := sent[2].(map[string]any); m["role"] != "tool" || m["tool_call_id"] != id || m["content"] != "Error: The tool failed: no index" {
		t.Errorf("result sent as %v", m)
	}
	if m := sent[3].(map[string]any); m["role"] != "user" || m["content"] != "and sick days?" {
		t.Errorf("next question sent as %v", m)
	}
	if _, ok := f.got["tools"]; ok {
		t.Errorf("tools sent with none given: %v", f.got["tools"])
	}
}

// How OpenAI's answer ended is read as the chat's stops: a refusal in its
// own words, an answer cut at its length, and an error in the stream.
func TestOpenAIStops(t *testing.T) {
	for _, c := range []struct {
		name   string
		events []string
		stop   string
		text   string
		err    string
	}{
		{"refusal", []string{
			`data: {"choices":[{"index":0,"delta":{"refusal":"I can't "},"finish_reason":null}]}`,
			`data: {"choices":[{"index":0,"delta":{"refusal":"help with that."},"finish_reason":"stop"}]}`,
		}, StopRefused, "I can't help with that.", ""},
		{"filtered", []string{`data: {"choices":[{"index":0,"delta":{},"finish_reason":"content_filter"}]}`}, StopRefused, "", ""},
		{"too long", []string{`data: {"choices":[{"index":0,"delta":{"content":"and so"},"finish_reason":"length"}]}`}, StopMaxTokens, "and so", ""},
		{"broke", []string{
			`data: {"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":0}}`,
			`data: {"error":{"message":"The server had an error"}}`,
		}, "", "", "OpenAI stopped: The server had an error"},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := (&sse{events: c.events}).serve(t)
			got, err := service(OpenAI, srv.URL).converse(context.Background(), "o",
				Turn{Model: "openai/gpt-5.2", Messages: conversation[:1]}, Price{In: 1, Out: 1}, nil)
			if c.err != "" {
				var ce *ConverseError
				if !errors.As(err, &ce) || ce.Reason != c.err || ce.In != 10 || ce.CostMicros != 10 {
					t.Errorf("err = %#v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			text := ""
			if len(got.Blocks) > 0 {
				text = got.Blocks[0].Text
			}
			if got.Stop != c.stop || text != c.text {
				t.Errorf("stopped %q with %q", got.Stop, text)
			}
		})
	}
}

// A refusal before the stream starts says what the provider said, without
// the key.
func TestAConversationsRefusalIsReadable(t *testing.T) {
	f := &sse{status: http.StatusTooManyRequests}
	srv := f.serve(t)
	_, err := service(Anthropic, srv.URL).converse(context.Background(), "sk-ant-secret",
		Turn{Model: "anthropic/claude-sonnet-5-5", Messages: conversation[:1]}, Price{}, nil)
	var ce *ConverseError
	if !errors.As(err, &ce) || !strings.Contains(ce.Reason, "429") || !strings.Contains(ce.Reason, "slow down") || strings.Contains(ce.Reason, "secret") {
		t.Errorf("err = %v", err)
	}
}

// A call the person stops, or that runs out of time, was read in full by the
// provider and is charged for. It is recorded with what it cost: the
// provider's own count where it had given one, an estimate where it gives
// one only at the end. Recorded as nothing, stopping every answer early would
// go around a budget.
func TestACallCutShortStillCosts(t *testing.T) {
	for _, c := range []struct {
		name, provider, model string
		events                []string
		exactIn               int64
	}{
		{"anthropic counted the prompt", Anthropic, "anthropic/claude-sonnet-5-5", []string{
			`event: message_start` + "\n" + `data: {"type":"message_start","message":{"usage":{"input_tokens":1200,"output_tokens":1}}}`,
			`event: content_block_start` + "\n" + `data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
			`event: content_block_delta` + "\n" + `data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"To request leave, open the HR page and "}}`,
		}, 1200},
		{"openai counts at the end", OpenAI, "openai/gpt-5.2", []string{
			`data: {"choices":[{"index":0,"delta":{"content":"To request leave, open the HR page and "},"finish_reason":null}]}`,
		}, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			hold := make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				for _, e := range c.events {
					_, _ = io.WriteString(w, e+"\n\n")
					w.(http.Flusher).Flush()
				}
				<-hold // the model is still writing
			}))
			t.Cleanup(func() { close(hold); srv.Close() })

			wrote := ""
			_, err := service(c.provider, srv.URL).converse(ctx, "k",
				Turn{Model: c.model, Frame: strings.Repeat("You answer from the company's pages. ", 40), Messages: conversation[:1]},
				Price{In: 2, Out: 10}, func(text string) {
					wrote += text
					cancel() // the person presses Stop as the answer begins
				})
			var ce *ConverseError
			if !errors.As(err, &ce) || !errors.Is(err, context.Canceled) {
				t.Fatalf("err = %#v, want what it cost, with the cancellation underneath", err)
			}
			if wrote == "" || ce.In == 0 || ce.Out == 0 || ce.CostMicros == 0 {
				t.Fatalf("wrote %q, recorded in %d out %d cost %d: a stopped call is recorded as free", wrote, ce.In, ce.Out, ce.CostMicros)
			}
			if c.exactIn != 0 && ce.In != c.exactIn {
				t.Errorf("in = %d, want the provider's own count %d", ce.In, c.exactIn)
			}
			if want := ce.In*2 + ce.Out*10; ce.CostMicros != want {
				t.Errorf("cost = %d, want %d for in %d out %d", ce.CostMicros, want, ce.In, ce.Out)
			}
		})
	}
}

// A call that never reached the model costs nothing, stopped or not.
func TestACallStoppedBeforeTheModelWroteIsFree(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	hold := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cancel()
		<-hold
	}))
	t.Cleanup(func() { close(hold); srv.Close() })
	_, err := service(OpenAI, srv.URL).converse(ctx, "k", Turn{Model: "openai/gpt-5.2", Messages: conversation[:1]}, Price{In: 2, Out: 10}, nil)
	var ce *ConverseError
	if !errors.As(err, &ce) || !errors.Is(err, context.Canceled) || ce.In != 0 || ce.Out != 0 || ce.CostMicros != 0 {
		t.Fatalf("err = %#v", err)
	}
}
