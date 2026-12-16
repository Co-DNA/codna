package model

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/version"
)

// answer is what a model wrote, and the tokens it took: In counts them all,
// Cached and Written the part of them read from or written to the
// provider's cache.
type answer struct {
	Text    string
	In      int64
	Out     int64
	Cached  int64
	Written int64
}

// cost is what the answer cost at a price, in millionths of a dollar.
func (a answer) cost(ref string, p Price) int64 {
	return p.cost(provider(ref), tokens{in: a.In, cached: a.Cached, written: a.Written, out: a.Out})
}

// askError is why an ask did not come back with a page, in words that never
// carry a key, and whether trying again could help.
type askError struct {
	reason string
	retry  bool
	// spent are tokens the provider counted all the same.
	in, out int64
}

func (e *askError) Error() string { return e.reason }

// call asks one provider's model: the frame as its system prompt, the
// material as the person's message. One request, no tools.
func (s *Service) call(ctx context.Context, ref, key, frame, material string) (answer, error) {
	prov, id, _ := strings.Cut(ref, "/")
	switch prov {
	case Anthropic:
		return s.anthropic(ctx, id, key, frame, material)
	case Gemini:
		return s.gemini(ctx, id, key, frame, material)
	case OpenAI:
		return s.openai(ctx, id, key, frame, material)
	}
	return answer{}, &askError{reason: fmt.Sprintf("%q is not a provider CoDNA asks", prov)}
}

// providerNames are the providers as people know them.
var providerNames = map[string]string{Anthropic: "Anthropic", Gemini: "Gemini", OpenAI: "OpenAI"}

// statusError is a provider's refusal, by its status: tried again when it
// says to wait or failed on its side.
func statusError(prov string, status int, detail string) *askError {
	detail = strings.TrimSpace(detail)
	detail = domain.CutText(detail, 300)
	reason := fmt.Sprintf("%s answered %d", providerNames[prov], status)
	if detail != "" {
		reason += ": " + detail
	}
	return &askError{reason: reason, retry: status == http.StatusTooManyRequests || status >= 500}
}

/* ---------------------------------------------------------- anthropic -- */

// anthropic asks a Claude model through the Messages API.
func (s *Service) anthropic(ctx context.Context, id, key, frame, material string) (answer, error) {
	client := anthropic.NewClient(
		option.WithAPIKey(key),
		option.WithBaseURL(s.bases[Anthropic]),
		// The outbox tries again, with its backoff; the SDK's own retries
		// would hide how many attempts an ask took.
		option.WithMaxRetries(0),
		option.WithRequestTimeout(AskTimeout),
		option.WithHeader("User-Agent", "CoDNA/"+version.Version),
	)
	resp, err := client.Messages.New(ctx, anthropic.MessageNewParams{
		Model:     anthropic.Model(id),
		MaxTokens: MaxOutputTokens,
		System:    []anthropic.TextBlockParam{{Text: frame}},
		Messages:  []anthropic.MessageParam{anthropic.NewUserMessage(anthropic.NewTextBlock(material))},
	})
	if err != nil {
		var apiErr *anthropic.Error
		if errors.As(err, &apiErr) {
			return answer{}, statusError(Anthropic, apiErr.StatusCode, apiMessage(apiErr.RawJSON()))
		}
		return answer{}, &askError{reason: "Anthropic could not be reached", retry: true}
	}
	u := resp.Usage
	a := answer{In: u.InputTokens + u.CacheCreationInputTokens + u.CacheReadInputTokens, Out: u.OutputTokens,
		Cached: u.CacheReadInputTokens, Written: u.CacheCreationInputTokens}
	if resp.StopReason == anthropic.StopReasonRefusal {
		return answer{}, &askError{reason: "the model declined to write it", in: a.In, out: a.Out}
	}
	var text strings.Builder
	for _, block := range resp.Content {
		if t, ok := block.AsAny().(anthropic.TextBlock); ok {
			text.WriteString(t.Text)
		}
	}
	a.Text = text.String()
	return a, nil
}

// apiMessage is a provider's error message, from its JSON.
func apiMessage(raw string) string {
	var body struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
		Message string `json:"message"`
	}
	if json.Unmarshal([]byte(raw), &body) != nil {
		return ""
	}
	if body.Error.Message != "" {
		return body.Error.Message
	}
	return body.Message
}

/* ------------------------------------------------------------- gemini -- */

// gemini asks a Gemini model with generateContent.
// geminiThinking is how hard a Gemini model is asked to think. Writing a page
// from material it was given needs little reasoning, and Gemini 3.8 Flash's
// default (medium) took 90 seconds and three times the report's length in
// thinking for a weekly report of 400 words, which no client waits for in a
// preview. Gemini 3 and later take a thinking level, low on every one that
// writes text; earlier ones take a token budget instead, and keep their own.
func geminiThinking(id string) string {
	if !strings.HasPrefix(id, "gemini-3") && !strings.HasPrefix(id, "gemini-4") || strings.Contains(id, "image") {
		return ""
	}
	return "low"
}

func (s *Service) gemini(ctx context.Context, id, key, frame, material string) (answer, error) {
	type part struct {
		Text    string `json:"text,omitempty"`
		Thought bool   `json:"thought,omitempty"`
	}
	type content struct {
		Role  string `json:"role,omitempty"`
		Parts []part `json:"parts"`
	}
	config := map[string]any{"maxOutputTokens": MaxOutputTokens}
	if level := geminiThinking(id); level != "" {
		config["thinkingConfig"] = map[string]any{"thinkingLevel": level}
	}
	body, _ := json.Marshal(map[string]any{
		"systemInstruction": content{Parts: []part{{Text: frame}}},
		"contents":          []content{{Role: "user", Parts: []part{{Text: material}}}},
		"generationConfig":  config,
	})
	url := strings.TrimRight(s.bases[Gemini], "/") + "/v1beta/models/" + id + ":generateContent"
	raw, status, err := s.post(ctx, url, body, map[string]string{"x-goog-api-key": key})
	if err != nil {
		return answer{}, &askError{reason: "Gemini could not be reached", retry: true}
	}
	if status != http.StatusOK {
		return answer{}, statusError(Gemini, status, apiMessage(string(raw)))
	}
	var resp struct {
		Candidates []struct {
			Content      content `json:"content"`
			FinishReason string  `json:"finishReason"`
		} `json:"candidates"`
		PromptFeedback *struct {
			BlockReason string `json:"blockReason"`
		} `json:"promptFeedback"`
		UsageMetadata struct {
			Prompt   int64 `json:"promptTokenCount"`
			Cached   int64 `json:"cachedContentTokenCount"`
			Output   int64 `json:"candidatesTokenCount"`
			Thoughts int64 `json:"thoughtsTokenCount"`
		} `json:"usageMetadata"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return answer{}, &askError{reason: "Gemini's answer could not be read"}
	}
	// Thinking is billed as output. The prompt's count takes in what Gemini
	// read from its cache.
	um := resp.UsageMetadata
	a := answer{In: um.Prompt, Out: um.Output + um.Thoughts, Cached: um.Cached}
	if resp.PromptFeedback != nil && resp.PromptFeedback.BlockReason != "" {
		return answer{}, &askError{reason: "the model declined to write it: " + resp.PromptFeedback.BlockReason, in: a.In, out: a.Out}
	}
	if len(resp.Candidates) == 0 {
		return answer{}, &askError{reason: "Gemini gave no answer", in: a.In, out: a.Out}
	}
	c := resp.Candidates[0]
	if c.FinishReason == "SAFETY" || c.FinishReason == "PROHIBITED_CONTENT" || c.FinishReason == "BLOCKLIST" {
		return answer{}, &askError{reason: "the model declined to write it: " + c.FinishReason, in: a.In, out: a.Out}
	}
	var text strings.Builder
	for _, p := range c.Content.Parts {
		if !p.Thought {
			text.WriteString(p.Text)
		}
	}
	a.Text = text.String()
	return a, nil
}

/* ------------------------------------------------------------- openai -- */

// openai asks an OpenAI model with chat completions.
func (s *Service) openai(ctx context.Context, id, key, frame, material string) (answer, error) {
	body, _ := json.Marshal(map[string]any{
		"model": id,
		"messages": []map[string]string{
			{"role": "system", "content": frame},
			{"role": "user", "content": material},
		},
		"max_completion_tokens": MaxOutputTokens,
	})
	url := strings.TrimRight(s.bases[OpenAI], "/") + "/v1/chat/completions"
	raw, status, err := s.post(ctx, url, body, map[string]string{"Authorization": "Bearer " + key})
	if err != nil {
		return answer{}, &askError{reason: "OpenAI could not be reached", retry: true}
	}
	if status != http.StatusOK {
		return answer{}, statusError(OpenAI, status, apiMessage(string(raw)))
	}
	var resp struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
				Refusal string `json:"refusal"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage openaiUsage `json:"usage"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return answer{}, &askError{reason: "OpenAI's answer could not be read"}
	}
	a := answer{In: resp.Usage.Prompt, Out: resp.Usage.Completion,
		Cached: resp.Usage.Details.Cached, Written: resp.Usage.Details.Written}
	if len(resp.Choices) == 0 {
		return answer{}, &askError{reason: "OpenAI gave no answer", in: a.In, out: a.Out}
	}
	c := resp.Choices[0]
	if c.Message.Refusal != "" || c.FinishReason == "content_filter" {
		return answer{}, &askError{reason: "the model declined to write it", in: a.In, out: a.Out}
	}
	a.Text = c.Message.Content
	return a, nil
}

// openaiUsage is what OpenAI counted for a chat completion: the prompt's
// count takes in what it read from and wrote to its cache.
type openaiUsage struct {
	Prompt     int64 `json:"prompt_tokens"`
	Completion int64 `json:"completion_tokens"`
	Details    struct {
		Cached  int64 `json:"cached_tokens"`
		Written int64 `json:"cache_write_tokens"`
	} `json:"prompt_tokens_details"`
}

// post sends a JSON request and reads its answer, at most 8 MB.
func (s *Service) post(ctx context.Context, url string, body []byte, headers map[string]string) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "CoDNA/"+version.Version)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := s.http.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	return raw, resp.StatusCode, err
}
