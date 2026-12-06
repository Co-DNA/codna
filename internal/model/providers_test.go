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

// fake is one provider's endpoint: it records what it was sent, and answers
// with status and body.
type fake struct {
	path, header string
	got          map[string]any
	status       int
	body         string
}

func (f *fake) serve(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.path = r.URL.Path
		f.header = r.Header.Get("x-goog-api-key") + r.Header.Get("Authorization") + r.Header.Get("X-Api-Key")
		raw, _ := io.ReadAll(r.Body)
		f.got = map[string]any{}
		_ = json.Unmarshal(raw, &f.got)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(f.status)
		_, _ = io.WriteString(w, f.body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func service(prov, base string) *Service {
	return New(nil, nil, WithBaseURLs(map[string]string{prov: base}))
}

// Each provider is asked once, with the frame as its system prompt and the
// material as the person's message, and its answer read with the tokens it
// took.
func TestEachProviderIsAskedAndAnswers(t *testing.T) {
	for _, c := range []struct {
		prov, ref, path, header, body string
		in, out                       int64
	}{
		{Anthropic, "anthropic/claude-sonnet-5-5", "/v1/messages", "sk-ant",
			`{"id":"m","type":"message","role":"assistant","model":"claude-sonnet-5-5","content":[{"type":"text","text":"# Report\n"}],"stop_reason":"end_turn","usage":{"input_tokens":120,"output_tokens":30}}`,
			120, 30},
		{Gemini, "gemini/gemini-3.8-flash", "/v1beta/models/gemini-3.8-flash:generateContent", "g-key",
			`{"candidates":[{"content":{"role":"model","parts":[{"text":"thinking…","thought":true},{"text":"# Report\n"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":120,"candidatesTokenCount":20,"thoughtsTokenCount":10}}`,
			120, 30},
		{OpenAI, "openai/gpt-5.2", "/v1/chat/completions", "Bearer o-key",
			`{"choices":[{"message":{"role":"assistant","content":"# Report\n"},"finish_reason":"stop"}],"usage":{"prompt_tokens":120,"completion_tokens":30}}`,
			120, 30},
	} {
		t.Run(c.prov, func(t *testing.T) {
			f := &fake{status: 200, body: c.body}
			srv := f.serve(t)
			key := strings.TrimPrefix(c.header, "Bearer ")
			got, err := service(c.prov, srv.URL).call(context.Background(), c.ref, key, "the frame", "the material")
			if err != nil {
				t.Fatal(err)
			}
			if got.Text != "# Report\n" || got.In != c.in || got.Out != c.out {
				t.Errorf("answer = %+v", got)
			}
			if f.path != c.path || !strings.Contains(f.header, c.header) {
				t.Errorf("sent to %s with %q", f.path, f.header)
			}
			sent, _ := json.Marshal(f.got)
			if !strings.Contains(string(sent), "the frame") || !strings.Contains(string(sent), "the material") {
				t.Errorf("sent %s", sent)
			}
		})
	}
}

// A Gemini 3 model is asked to think little: a page from given material needs
// little reasoning, and thinking is slow and billed as output. An earlier
// Gemini, which takes a token budget instead, keeps its own.
func TestGeminiThreeIsAskedToThinkLittle(t *testing.T) {
	answer := `{"candidates":[{"content":{"role":"model","parts":[{"text":"# Report\n"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":1}}`
	for ref, want := range map[string]string{
		"gemini/gemini-3.8-flash": `{"maxOutputTokens":16000,"thinkingConfig":{"thinkingLevel":"low"}}`,
		"gemini/gemini-2.5-flash": `{"maxOutputTokens":16000}`,
	} {
		f := &fake{status: 200, body: answer}
		srv := f.serve(t)
		if _, err := service(Gemini, srv.URL).call(context.Background(), ref, "g-key", "frame", "material"); err != nil {
			t.Fatal(err)
		}
		if got, _ := json.Marshal(f.got["generationConfig"]); string(got) != want {
			t.Errorf("%s was sent generationConfig %s, want %s", ref, got, want)
		}
	}
}

// A provider that says to wait, or fails on its side, is tried again; one
// that refuses the request, or declines to write it, is not.
func TestAProvidersRefusalSaysWhetherToTryAgain(t *testing.T) {
	for _, c := range []struct {
		name, prov, ref string
		status          int
		body, want      string
		retry           bool
	}{
		{"anthropic busy", Anthropic, "anthropic/claude-sonnet-5-5", 429, `{"type":"error","error":{"type":"rate_limit_error","message":"slow down"}}`, "Anthropic answered 429: slow down", true},
		{"anthropic bad key", Anthropic, "anthropic/claude-sonnet-5-5", 401, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`, "Anthropic answered 401: invalid x-api-key", false},
		{"anthropic declines", Anthropic, "anthropic/claude-sonnet-5-5", 200, `{"id":"m","type":"message","role":"assistant","model":"claude-sonnet-5-5","content":[],"stop_reason":"refusal","usage":{"input_tokens":5,"output_tokens":1}}`, "declined", false},
		{"gemini down", Gemini, "gemini/gemini-3.8-flash", 503, `{"error":{"code":503,"message":"overloaded"}}`, "Gemini answered 503: overloaded", true},
		{"gemini blocked", Gemini, "gemini/gemini-3.8-flash", 200, `{"promptFeedback":{"blockReason":"SAFETY"},"usageMetadata":{"promptTokenCount":7}}`, "declined to write it: SAFETY", false},
		{"openai unknown model", OpenAI, "openai/gpt-0", 404, `{"error":{"message":"The model gpt-0 does not exist"}}`, "OpenAI answered 404: The model gpt-0 does not exist", false},
		{"openai refuses", OpenAI, "openai/gpt-5.2", 200, `{"choices":[{"message":{"content":null,"refusal":"I can't"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":2}}`, "declined", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := &fake{status: c.status, body: c.body}
			srv := f.serve(t)
			_, err := service(c.prov, srv.URL).call(context.Background(), c.ref, "k", "frame", "material")
			var ae *askError
			if !errors.As(err, &ae) {
				t.Fatalf("err = %v", err)
			}
			if !strings.Contains(ae.reason, c.want) || ae.retry != c.retry {
				t.Errorf("reason %q retry %v, want %q retry %v", ae.reason, ae.retry, c.want, c.retry)
			}
			if strings.Contains(ae.reason, "k\"") {
				t.Errorf("the key is in the reason: %q", ae.reason)
			}
		})
	}
}

// Cost is the list price per million tokens, in millionths of a dollar.
func TestCostIsTheListPrice(t *testing.T) {
	if got := Cost(Price{In: 0.75, Out: 3.75}, 120_000, 4_000); got != 90_000+15_000 {
		t.Errorf("cost = %d", got)
	}
}

// An answer fenced as a whole is the Markdown inside; one fenced as code, or
// with a fence inside it, is left as written.
func TestAFencedAnswerIsUnfenced(t *testing.T) {
	for in, want := range map[string]string{
		"```markdown\n# Report\n\nText\n```": "# Report\n\nText",
		"```\n# Report\n```":                 "# Report",
		"```go\nfunc main() {}\n```":         "```go\nfunc main() {}\n```",
		"# Report\n\n```sh\nls\n```":         "# Report\n\n```sh\nls\n```",
	} {
		if got := unfence(in); got != want {
			t.Errorf("unfence(%q) = %q, want %q", in, got, want)
		}
	}
}
