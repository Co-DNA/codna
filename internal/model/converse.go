package model

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/version"
)

// A conversation is how a person's chat talks to a model (docs/adr/0050):
// one call at a time, with the frame, the tools it may call and what was said
// so far, the answer streamed as it is written. The chat runs the loop, calls
// the tools and decides what to ask the person; this file only speaks each
// provider's language.

// The kinds of block a message holds.
const (
	BlockText       = "text"
	BlockToolUse    = "tool_use"
	BlockToolResult = "tool_result"
)

// Block is one part of a message, in CoDNA's own shape, so a conversation
// can move from one provider's model to another's.
type Block struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
	// ID ties a tool's result to the call it answers.
	ID string `json:"id,omitempty"`
	// Name is the tool called, on a call and on its result.
	Name    string          `json:"name,omitempty"`
	Input   json.RawMessage `json:"input,omitempty"`
	IsError bool            `json:"is_error,omitempty"`
	// Signature is what Gemini asks to be given back with what it wrote
	// (its thought signature), or it refuses the next call.
	Signature string `json:"signature,omitempty"`
	// Keep is what the caller stores with a block for itself, such as the
	// page a tool's result named. It is never sent to a model.
	Keep json.RawMessage `json:"keep,omitempty"`
}

// Message is what one side said: the person (role user, which also carries
// tools' results) or the model (role assistant).
type Message struct {
	Role   string  `json:"role"`
	Blocks []Block `json:"blocks"`
}

// ToolSpec is a tool the model may call: its name, what it does, and the
// JSON Schema of what it takes.
type ToolSpec struct {
	Name        string
	Description string
	Schema      json.RawMessage
}

// Turn is one call to a model in a conversation.
type Turn struct {
	// Model is provider/model, already checked against what the instance
	// allows.
	Model    string
	Frame    string
	Tools    []ToolSpec
	Messages []Message
	// MaxTokens bounds the answer; 0 is MaxOutputTokens.
	MaxTokens int
	// Owner is whose own key the call runs on, when Model is an own:
	// reference (docs/adr/0072).
	Owner uuid.UUID
}

// How a call stopped.
const (
	StopEnd       = "end"
	StopToolUse   = "tool_use"
	StopMaxTokens = "max_tokens"
	StopRefused   = "refused"
)

// Reply is what the model said in one call, and what the call cost.
type Reply struct {
	Blocks []Block
	// In and Out are the tokens the provider counted: in includes what it
	// read from its cache.
	In, Out int64
	// CostMicros is what the call cost at list price, in millionths of a
	// dollar.
	CostMicros int64
	Stop       string
}

// ConverseError is a call that did not come back, in words for the person,
// with whatever the provider counted all the same.
type ConverseError struct {
	Reason     string
	In, Out    int64
	CostMicros int64
	// cause is the context's error when the call was cut short: stopped by
	// the person, or out of time.
	cause error
}

func (e *ConverseError) Error() string { return e.Reason }
func (e *ConverseError) Unwrap() error { return e.cause }

// cut makes a provider's count so far the error of a call that its context
// ended, keeping the context's error underneath.
func cut(counted error, cause error) error {
	ce, _ := counted.(*ConverseError)
	if ce == nil {
		ce = &ConverseError{}
	}
	ce.cause = cause
	ce.Reason = "The call was stopped before the model finished."
	if errors.Is(cause, context.DeadlineExceeded) {
		ce.Reason = "The model took too long to answer."
	}
	return ce
}

// charsPerToken turns text into a rough count of tokens, for a call that was
// cut short before its provider said what it counted.
const charsPerToken = 4

// approxTokens is roughly what a turn costs to read.
func approxTokens(t Turn) int64 {
	n := len(t.Frame)
	for _, tl := range t.Tools {
		n += len(tl.Name) + len(tl.Description) + len(tl.Schema)
	}
	for _, m := range t.Messages {
		for _, b := range m.Blocks {
			n += len(b.Text) + len(b.Input) + len(b.Name)
		}
	}
	return int64(n / charsPerToken)
}

// ConverseProviders are the providers a chat can talk to.
var ConverseProviders = []string{Anthropic, Gemini, OpenAI}

// CanConverse says whether a chat can talk to ref's provider.
func CanConverse(ref string) bool { return slices.Contains(ConverseProviders, provider(ref)) }

// Converse makes one call, streaming the model's text to onText as it comes.
// The price is the model's, as Settings has it.
func (s *Service) Converse(ctx context.Context, t Turn, price Price, onText func(string)) (Reply, error) {
	if m, own := IsOwn(t.Model); own {
		t.Model = m
		key, err := s.ownKey(ctx, t.Owner, provider(m))
		if err != nil || t.Owner == uuid.Nil {
			return Reply{}, &ConverseError{Reason: fmt.Sprintf("you keep no %s key here any more", providerNames[provider(m)])}
		}
		return s.converse(ctx, key, t, price, onText)
	}
	key, err := s.key(ctx, provider(t.Model))
	if err != nil {
		return Reply{}, &ConverseError{Reason: fmt.Sprintf("this instance has no %s key", providerNames[provider(t.Model)])}
	}
	return s.converse(ctx, key, t, price, onText)
}

// converse is Converse with the key in hand.
func (s *Service) converse(ctx context.Context, key string, t Turn, price Price, onText func(string)) (Reply, error) {
	prov, id, _ := strings.Cut(t.Model, "/")
	if t.MaxTokens <= 0 {
		t.MaxTokens = MaxOutputTokens
	}
	if onText == nil {
		onText = func(string) {}
	}
	ctx, cancel := context.WithTimeout(ctx, AskTimeout)
	defer cancel()
	t.Messages = alternate(t.Messages)
	var (
		reply Reply
		err   error
		wrote int
		told  = onText
	)
	onText = func(text string) { wrote += len(text); told(text) }
	switch prov {
	case Anthropic:
		reply, err = s.anthropicConverse(ctx, id, key, t, price, onText)
	case Gemini:
		reply, err = s.geminiConverse(ctx, id, key, t, price, onText)
	case OpenAI:
		reply, err = s.openaiConverse(ctx, id, key, t, price, onText)
	default:
		return Reply{}, &ConverseError{Reason: fmt.Sprintf("a chat cannot talk to %s models yet", providerNames[prov])}
	}
	// A call cut short while the model was writing was read in full and is
	// charged for, though a provider that counts only at the end had not
	// said so yet. Recorded as nothing, stopping every answer early would
	// be a way around a budget; so what was sent and what came back are
	// estimated where the provider's count is missing.
	var ce *ConverseError
	if errors.As(err, &ce) && ce.cause != nil && wrote > 0 {
		if ce.In == 0 {
			ce.In = approxTokens(t)
			ce.CostMicros += int64(math.Round(micros(ce.In, price.In)))
		}
		if est := int64(wrote / charsPerToken); est > ce.Out {
			ce.CostMicros += int64(math.Round(micros(est-ce.Out, price.Out)))
			ce.Out = est
		}
	}
	return reply, err
}

// alternate merges messages from the same side that follow each other, as a
// call that failed after tools answered leaves them, and drops empty ones:
// providers want the two sides to take turns.
func alternate(in []Message) []Message {
	var out []Message
	for _, m := range in {
		if len(m.Blocks) == 0 {
			continue
		}
		if n := len(out); n > 0 && out[n-1].Role == m.Role {
			merged := append(append([]Block{}, out[n-1].Blocks...), m.Blocks...)
			out[n-1] = Message{Role: m.Role, Blocks: merged}
			continue
		}
		out = append(out, m)
	}
	return out
}

// newCallID names a tool call a provider gave no id of its own.
func newCallID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return "call_" + hex.EncodeToString(b[:])
}

// micros is what tokens cost at a price in dollars per million tokens.
func micros(tokens int64, perMillion float64) float64 { return float64(tokens) * perMillion }

// stream posts a JSON body and hands each server-sent event's data to fn.
// A refusal before the stream starts comes back as a ConverseError.
func (s *Service) stream(ctx context.Context, prov, url string, body []byte, headers map[string]string, fn func(event, data string) error) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("User-Agent", "CoDNA/"+version.Version)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := s.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &ConverseError{Reason: providerNames[prov] + " could not be reached"}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		return &ConverseError{Reason: statusError(prov, resp.StatusCode, apiMessage(string(raw))).reason}
	}
	r := bufio.NewReaderSize(resp.Body, 64<<10)
	var event string
	var data strings.Builder
	for {
		line, err := r.ReadString('\n')
		line = strings.TrimRight(line, "\r\n")
		switch {
		case strings.HasPrefix(line, "event:"):
			event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		case strings.HasPrefix(line, "data:"):
			if data.Len() > 0 {
				data.WriteByte('\n')
			}
			data.WriteString(strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
		case line == "" && data.Len() > 0:
			if ferr := fn(event, data.String()); ferr != nil {
				return ferr
			}
			event = ""
			data.Reset()
		}
		if err != nil {
			if data.Len() > 0 {
				if ferr := fn(event, data.String()); ferr != nil {
					return ferr
				}
			}
			if errors.Is(err, io.EOF) {
				return nil
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return &ConverseError{Reason: providerNames[prov] + "'s answer broke off"}
		}
	}
}

/* ---------------------------------------------------------- anthropic -- */

func (s *Service) anthropicConverse(ctx context.Context, id, key string, t Turn, price Price, onText func(string)) (Reply, error) {
	type obj = map[string]any
	var msgs []obj
	for _, m := range t.Messages {
		var content []obj
		for _, b := range m.Blocks {
			switch b.Type {
			case BlockText:
				if strings.TrimSpace(b.Text) != "" {
					content = append(content, obj{"type": "text", "text": b.Text})
				}
			case BlockToolUse:
				content = append(content, obj{"type": "tool_use", "id": b.ID, "name": b.Name, "input": inputObject(b.Input)})
			case BlockToolResult:
				content = append(content, obj{"type": "tool_result", "tool_use_id": b.ID, "content": orNothing(b.Text), "is_error": b.IsError})
			}
		}
		if len(content) == 0 {
			continue
		}
		msgs = append(msgs, obj{"role": m.Role, "content": content})
	}
	// The frame, the tools and the conversation so far are read again on
	// every call of a turn: cached, they cost a tenth.
	if n := len(msgs); n > 0 {
		content := msgs[n-1]["content"].([]obj)
		content[len(content)-1]["cache_control"] = obj{"type": "ephemeral"}
	}
	var tools []obj
	for i, tl := range t.Tools {
		tool := obj{"name": tl.Name, "description": tl.Description, "input_schema": schemaObject(tl.Schema)}
		if i == len(t.Tools)-1 {
			tool["cache_control"] = obj{"type": "ephemeral"}
		}
		tools = append(tools, tool)
	}
	body := obj{
		"model":      id,
		"max_tokens": t.MaxTokens,
		"system":     []obj{{"type": "text", "text": t.Frame, "cache_control": obj{"type": "ephemeral"}}},
		"messages":   msgs,
		"stream":     true,
	}
	if len(tools) > 0 {
		body["tools"] = tools
	}
	raw, _ := json.Marshal(body)

	var (
		blocks                    []*Block
		inputs                    = map[int]*strings.Builder{}
		in, cacheWrite, cacheRead int64
		out                       int64
		stop                      string
	)
	cost := func() int64 {
		return price.cost(Anthropic, tokens{in: in + cacheWrite + cacheRead, cached: cacheRead, written: cacheWrite, out: out})
	}
	failed := func(reason string) error {
		return &ConverseError{Reason: reason, In: in + cacheWrite + cacheRead, Out: out, CostMicros: cost()}
	}
	type usage struct {
		Input      int64 `json:"input_tokens"`
		CacheWrite int64 `json:"cache_creation_input_tokens"`
		CacheRead  int64 `json:"cache_read_input_tokens"`
		Output     int64 `json:"output_tokens"`
	}
	took := func(u usage) {
		in, cacheWrite, cacheRead = max(in, u.Input), max(cacheWrite, u.CacheWrite), max(cacheRead, u.CacheRead)
		out = max(out, u.Output)
	}
	err := s.stream(ctx, Anthropic, strings.TrimRight(s.bases[Anthropic], "/")+"/v1/messages", raw,
		map[string]string{"x-api-key": key, "anthropic-version": "2023-06-01"},
		func(_, data string) error {
			var ev struct {
				Type    string `json:"type"`
				Index   int    `json:"index"`
				Message struct {
					Usage usage `json:"usage"`
				} `json:"message"`
				ContentBlock struct {
					Type string `json:"type"`
					ID   string `json:"id"`
					Name string `json:"name"`
					Text string `json:"text"`
				} `json:"content_block"`
				Delta struct {
					Type        string `json:"type"`
					Text        string `json:"text"`
					PartialJSON string `json:"partial_json"`
					StopReason  string `json:"stop_reason"`
				} `json:"delta"`
				Usage usage `json:"usage"`
				Error struct {
					Message string `json:"message"`
				} `json:"error"`
			}
			if json.Unmarshal([]byte(data), &ev) != nil {
				return nil
			}
			switch ev.Type {
			case "message_start":
				took(ev.Message.Usage)
			case "content_block_start":
				for len(blocks) <= ev.Index {
					blocks = append(blocks, nil)
				}
				switch ev.ContentBlock.Type {
				case "text":
					blocks[ev.Index] = &Block{Type: BlockText, Text: ev.ContentBlock.Text}
				case "tool_use":
					blocks[ev.Index] = &Block{Type: BlockToolUse, ID: ev.ContentBlock.ID, Name: ev.ContentBlock.Name}
					inputs[ev.Index] = &strings.Builder{}
				}
			case "content_block_delta":
				if ev.Index >= len(blocks) || blocks[ev.Index] == nil {
					return nil
				}
				switch ev.Delta.Type {
				case "text_delta":
					blocks[ev.Index].Text += ev.Delta.Text
					onText(ev.Delta.Text)
				case "input_json_delta":
					inputs[ev.Index].WriteString(ev.Delta.PartialJSON)
				}
			case "message_delta":
				if ev.Delta.StopReason != "" {
					stop = ev.Delta.StopReason
				}
				took(ev.Usage)
			case "error":
				return failed("Anthropic stopped: " + ev.Error.Message)
			}
			return nil
		})
	if err != nil {
		var ce *ConverseError
		if errors.As(err, &ce) && ce.In == 0 && ce.Out == 0 {
			return Reply{}, failed(ce.Reason)
		}
		if ce == nil {
			// Cancelled, or out of time: the provider charges for what it
			// read and wrote all the same.
			return Reply{}, cut(failed(""), err)
		}
		return Reply{}, err
	}
	reply := Reply{In: in + cacheWrite + cacheRead, Out: out, CostMicros: cost()}
	for i, b := range blocks {
		if b == nil {
			continue
		}
		if b.Type == BlockToolUse {
			b.Input = json.RawMessage(strings.TrimSpace(inputs[i].String()))
			if len(b.Input) == 0 || !json.Valid(b.Input) {
				b.Input = json.RawMessage("{}")
			}
		}
		reply.Blocks = append(reply.Blocks, *b)
	}
	switch stop {
	case "tool_use":
		reply.Stop = StopToolUse
	case "max_tokens":
		reply.Stop = StopMaxTokens
	case "refusal":
		reply.Stop = StopRefused
	default:
		reply.Stop = StopEnd
	}
	return reply, nil
}

/* ------------------------------------------------------------- gemini -- */

// geminiSkipSignature stands in for a thought signature Gemini never gave,
// on a call another provider's model made: Gemini's documented way to let
// such a call through (docs/adr/0050 lets a person change models mid-way).
const geminiSkipSignature = "skip_thought_signature_validator"

func (s *Service) geminiConverse(ctx context.Context, id, key string, t Turn, price Price, onText func(string)) (Reply, error) {
	type obj = map[string]any
	var contents []obj
	for _, m := range t.Messages {
		role := "user"
		if m.Role == "assistant" {
			role = "model"
		}
		var parts []obj
		for _, b := range m.Blocks {
			switch b.Type {
			case BlockText:
				if strings.TrimSpace(b.Text) == "" && b.Signature == "" {
					continue
				}
				p := obj{"text": b.Text}
				if b.Signature != "" {
					p["thoughtSignature"] = b.Signature
				}
				parts = append(parts, p)
			case BlockToolUse:
				sig := b.Signature
				if sig == "" {
					sig = geminiSkipSignature
				}
				parts = append(parts, obj{"functionCall": obj{"name": b.Name, "args": inputObject(b.Input)}, "thoughtSignature": sig})
			case BlockToolResult:
				response := obj{"result": b.Text}
				if b.IsError {
					response = obj{"error": b.Text}
				}
				parts = append(parts, obj{"functionResponse": obj{"name": b.Name, "response": response}})
			}
		}
		if len(parts) == 0 {
			continue
		}
		contents = append(contents, obj{"role": role, "parts": parts})
	}
	config := obj{"maxOutputTokens": t.MaxTokens}
	if level := geminiThinking(id); level != "" {
		config["thinkingConfig"] = obj{"thinkingLevel": level}
	}
	body := obj{
		"systemInstruction": obj{"parts": []obj{{"text": t.Frame}}},
		"contents":          contents,
		"generationConfig":  config,
	}
	if len(t.Tools) > 0 {
		var decls []obj
		for _, tl := range t.Tools {
			decls = append(decls, obj{"name": tl.Name, "description": tl.Description, "parametersJsonSchema": schemaObject(tl.Schema)})
		}
		body["tools"] = []obj{{"functionDeclarations": decls}}
	}
	raw, _ := json.Marshal(body)

	var (
		blocks                      []Block
		prompt, cached, outT, think int64
		finish                      string
		blocked                     string
	)
	// The prompt's count takes in what Gemini read from its cache.
	cost := func() int64 { return price.cost(Gemini, tokens{in: prompt, cached: cached, out: outT + think}) }
	failed := func(reason string) error {
		return &ConverseError{Reason: reason, In: prompt, Out: outT + think, CostMicros: cost()}
	}
	url := strings.TrimRight(s.bases[Gemini], "/") + "/v1beta/models/" + id + ":streamGenerateContent?alt=sse"
	err := s.stream(ctx, Gemini, url, raw, map[string]string{"x-goog-api-key": key}, func(_, data string) error {
		var chunk struct {
			Candidates []struct {
				Content struct {
					Parts []struct {
						Text         string `json:"text"`
						Thought      bool   `json:"thought"`
						Signature    string `json:"thoughtSignature"`
						FunctionCall *struct {
							ID   string          `json:"id"`
							Name string          `json:"name"`
							Args json.RawMessage `json:"args"`
						} `json:"functionCall"`
					} `json:"parts"`
				} `json:"content"`
				FinishReason string `json:"finishReason"`
			} `json:"candidates"`
			PromptFeedback *struct {
				BlockReason string `json:"blockReason"`
			} `json:"promptFeedback"`
			UsageMetadata *struct {
				Prompt   int64 `json:"promptTokenCount"`
				Cached   int64 `json:"cachedContentTokenCount"`
				Output   int64 `json:"candidatesTokenCount"`
				Thoughts int64 `json:"thoughtsTokenCount"`
			} `json:"usageMetadata"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal([]byte(data), &chunk) != nil {
			return nil
		}
		if chunk.Error != nil {
			return failed("Gemini stopped: " + chunk.Error.Message)
		}
		if u := chunk.UsageMetadata; u != nil {
			prompt, cached, outT, think = max(prompt, u.Prompt), max(cached, u.Cached), max(outT, u.Output), max(think, u.Thoughts)
		}
		if chunk.PromptFeedback != nil && chunk.PromptFeedback.BlockReason != "" {
			blocked = chunk.PromptFeedback.BlockReason
		}
		if len(chunk.Candidates) == 0 {
			return nil
		}
		c := chunk.Candidates[0]
		if c.FinishReason != "" {
			finish = c.FinishReason
		}
		for _, p := range c.Content.Parts {
			switch {
			case p.Thought:
				continue
			case p.FunctionCall != nil:
				id := p.FunctionCall.ID
				if id == "" {
					id = newCallID()
				}
				input := p.FunctionCall.Args
				if len(input) == 0 || string(input) == "null" {
					input = json.RawMessage("{}")
				}
				blocks = append(blocks, Block{Type: BlockToolUse, ID: id, Name: p.FunctionCall.Name, Input: input, Signature: p.Signature})
			default:
				if n := len(blocks); n > 0 && blocks[n-1].Type == BlockText {
					blocks[n-1].Text += p.Text
					if p.Signature != "" {
						blocks[n-1].Signature = p.Signature
					}
				} else if p.Text != "" || p.Signature != "" {
					blocks = append(blocks, Block{Type: BlockText, Text: p.Text, Signature: p.Signature})
				}
				if p.Text != "" {
					onText(p.Text)
				}
			}
		}
		return nil
	})
	if err != nil {
		var ce *ConverseError
		if errors.As(err, &ce) && ce.In == 0 && ce.Out == 0 {
			return Reply{}, failed(ce.Reason)
		}
		if ce == nil {
			// Cancelled, or out of time: the provider charges for what it
			// read and wrote all the same.
			return Reply{}, cut(failed(""), err)
		}
		return Reply{}, err
	}
	if blocked != "" {
		return Reply{}, failed("the model declined to answer: " + blocked)
	}
	reply := Reply{Blocks: blocks, In: prompt, Out: outT + think, CostMicros: cost(), Stop: StopEnd}
	for _, b := range blocks {
		if b.Type == BlockToolUse {
			reply.Stop = StopToolUse
		}
	}
	switch finish {
	case "MAX_TOKENS":
		if reply.Stop != StopToolUse {
			reply.Stop = StopMaxTokens
		}
	case "SAFETY", "PROHIBITED_CONTENT", "BLOCKLIST", "SPII", "RECITATION":
		reply.Stop = StopRefused
	case "MALFORMED_FUNCTION_CALL":
		return reply, failed("Gemini wrote a tool call it could not finish")
	}
	return reply, nil
}

/* ------------------------------------------------------------- openai -- */

// openaiCallIDMax is the longest id OpenAI takes back on a tool call.
const openaiCallIDMax = 40

// openaiCallID is a tool call's id as OpenAI takes it back: as it is, unless
// another provider's model gave it a longer one, which is shortened the same
// way on the call and on its result.
func openaiCallID(id string) string {
	if id != "" && len(id) <= openaiCallIDMax {
		return id
	}
	sum := sha256.Sum256([]byte(id))
	return "call_" + hex.EncodeToString(sum[:12])
}

// openaiConverse talks to an OpenAI model with chat completions, as an ask
// does. What it reads from OpenAI's cache counts at the price's cached
// figure, or at the full price without one (Price.CachedRate).
func (s *Service) openaiConverse(ctx context.Context, id, key string, t Turn, price Price, onText func(string)) (Reply, error) {
	type obj = map[string]any
	var msgs []obj
	if strings.TrimSpace(t.Frame) != "" {
		msgs = append(msgs, obj{"role": "system", "content": t.Frame})
	}
	for _, m := range t.Messages {
		var texts []string
		var calls, results []obj
		for _, b := range m.Blocks {
			switch b.Type {
			case BlockText:
				if strings.TrimSpace(b.Text) != "" {
					texts = append(texts, b.Text)
				}
			case BlockToolUse:
				calls = append(calls, obj{"id": openaiCallID(b.ID), "type": "function",
					"function": obj{"name": b.Name, "arguments": string(inputObject(b.Input))}})
			case BlockToolResult:
				// OpenAI has no mark for a result that failed: it is said.
				content := orNothing(b.Text)
				if b.IsError {
					content = "Error: " + content
				}
				results = append(results, obj{"role": "tool", "tool_call_id": openaiCallID(b.ID), "content": content})
			}
		}
		text := strings.Join(texts, "\n\n")
		if m.Role == "assistant" {
			if text == "" && len(calls) == 0 {
				continue
			}
			msg := obj{"role": "assistant"}
			if text != "" {
				msg["content"] = text
			}
			if len(calls) > 0 {
				msg["tool_calls"] = calls
			}
			msgs = append(msgs, msg)
			continue
		}
		// Each result is a message of its own, right after the calls it
		// answers; what the person wrote with them comes after.
		msgs = append(msgs, results...)
		if text != "" {
			msgs = append(msgs, obj{"role": "user", "content": text})
		}
	}
	body := obj{
		"model":                 id,
		"messages":              msgs,
		"max_completion_tokens": t.MaxTokens,
		"stream":                true,
		"stream_options":        obj{"include_usage": true},
	}
	if len(t.Tools) > 0 {
		var tools []obj
		for _, tl := range t.Tools {
			tools = append(tools, obj{"type": "function", "function": obj{"name": tl.Name, "description": tl.Description, "parameters": schemaObject(tl.Schema)}})
		}
		body["tools"] = tools
	}
	raw, _ := json.Marshal(body)

	type call struct {
		id, name string
		args     strings.Builder
	}
	var (
		text                     strings.Builder
		calls                    []*call
		in, cached, written, out int64
		finish                   string
		refused                  bool
	)
	cost := func() int64 {
		return price.cost(OpenAI, tokens{in: in, cached: cached, written: written, out: out})
	}
	failed := func(reason string) error {
		return &ConverseError{Reason: reason, In: in, Out: out, CostMicros: cost()}
	}
	url := strings.TrimRight(s.bases[OpenAI], "/") + "/v1/chat/completions"
	err := s.stream(ctx, OpenAI, url, raw, map[string]string{"Authorization": "Bearer " + key}, func(_, data string) error {
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content   string `json:"content"`
					Refusal   string `json:"refusal"`
					ToolCalls []struct {
						Index    int    `json:"index"`
						ID       string `json:"id"`
						Function struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"delta"`
				FinishReason string `json:"finish_reason"`
			} `json:"choices"`
			Usage *openaiUsage `json:"usage"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		// The stream ends with [DONE], which is not a chunk.
		if json.Unmarshal([]byte(data), &chunk) != nil {
			return nil
		}
		if chunk.Error != nil {
			return failed("OpenAI stopped: " + chunk.Error.Message)
		}
		if u := chunk.Usage; u != nil {
			in, out = max(in, u.Prompt), max(out, u.Completion)
			cached, written = max(cached, u.Details.Cached), max(written, u.Details.Written)
		}
		if len(chunk.Choices) == 0 {
			return nil
		}
		c := chunk.Choices[0]
		if c.FinishReason != "" {
			finish = c.FinishReason
		}
		if d := c.Delta.Content; d != "" {
			text.WriteString(d)
			onText(d)
		}
		// A refusal is the model's own words: the person reads them.
		if d := c.Delta.Refusal; d != "" {
			refused = true
			text.WriteString(d)
			onText(d)
		}
		for _, tc := range c.Delta.ToolCalls {
			if tc.Index < 0 || tc.Index > 255 {
				continue
			}
			for len(calls) <= tc.Index {
				calls = append(calls, nil)
			}
			if calls[tc.Index] == nil {
				calls[tc.Index] = &call{}
			}
			cl := calls[tc.Index]
			if cl.id == "" {
				cl.id = tc.ID
			}
			cl.name += tc.Function.Name
			cl.args.WriteString(tc.Function.Arguments)
		}
		return nil
	})
	if err != nil {
		var ce *ConverseError
		if errors.As(err, &ce) && ce.In == 0 && ce.Out == 0 {
			return Reply{}, failed(ce.Reason)
		}
		if ce == nil {
			// Cancelled, or out of time: the provider charges for what it
			// read and wrote all the same.
			return Reply{}, cut(failed(""), err)
		}
		return Reply{}, err
	}
	reply := Reply{In: in, Out: out, CostMicros: cost(), Stop: StopEnd}
	if text.Len() > 0 {
		reply.Blocks = append(reply.Blocks, Block{Type: BlockText, Text: text.String()})
	}
	for _, cl := range calls {
		// A call without a name cannot be run, nor given back.
		if cl == nil || cl.name == "" {
			continue
		}
		input := json.RawMessage(strings.TrimSpace(cl.args.String()))
		if len(input) == 0 || !json.Valid(input) {
			input = json.RawMessage("{}")
		}
		callID := cl.id
		if callID == "" {
			callID = newCallID()
		}
		reply.Blocks = append(reply.Blocks, Block{Type: BlockToolUse, ID: callID, Name: cl.name, Input: input})
		reply.Stop = StopToolUse
	}
	switch {
	case refused || finish == "content_filter":
		reply.Stop = StopRefused
	case finish == "length":
		reply.Stop = StopMaxTokens
	}
	return reply, nil
}

/* -------------------------------------------------------------- shapes -- */

// inputObject is a tool call's input as a JSON object, {} when it has none.
func inputObject(raw json.RawMessage) json.RawMessage {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '{' || !json.Valid(raw) {
		return json.RawMessage("{}")
	}
	return raw
}

// schemaObject is a tool's input schema as providers take it: an object
// schema, without the keywords that only say which draft it is.
func schemaObject(raw json.RawMessage) map[string]any {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil || m == nil {
		return map[string]any{"type": "object", "properties": map[string]any{}}
	}
	delete(m, "$schema")
	delete(m, "$id")
	if _, ok := m["type"]; !ok {
		m["type"] = "object"
	}
	return m
}

// orNothing keeps a tool's empty result from being refused as empty.
func orNothing(s string) string {
	if strings.TrimSpace(s) == "" {
		return "(nothing)"
	}
	return s
}
