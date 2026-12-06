package connection

import (
	"errors"
	"net"
	"net/url"
	"strings"
	"testing"
)

// Whether a post may have got to its destination decides whether a routine is
// posted to again: not when no connection was made, since nothing was sent.
func TestARoutineIsPostedAgainOnlyWhenNothingWasSent(t *testing.T) {
	refused := &url.Error{Op: "Post", URL: "https://x/secret", Err: &net.OpError{Op: "dial", Err: errors.New("connection refused")}}
	reset := &url.Error{Op: "Post", URL: "https://x/secret", Err: &net.OpError{Op: "read", Err: errors.New("connection reset by peer")}}
	for _, c := range []struct {
		name  string
		kind  string
		f     *failure
		retry bool
	}{
		{"never connected", KindClaudeRoutine, describe(refused, "api.anthropic.com"), true},
		{"reset after it went", KindClaudeRoutine, describe(reset, "api.anthropic.com"), false},
		{"no answer in time", KindClaudeRoutine, &failure{reason: "api.anthropic.com did not answer within 10s", retry: true, reached: true}, false},
		{"a webhook is tried again", KindWebhook, describe(reset, "hooks.example.com"), true},
	} {
		f := startsOnce(c.kind, c.f)
		if f.retry != c.retry {
			t.Errorf("%s: retry = %v, want %v (%s)", c.name, f.retry, c.retry, f.reason)
		}
		if !c.retry && !strings.Contains(f.reason, "may have started a run") {
			t.Errorf("%s: the reason does not say why: %s", c.name, f.reason)
		}
		if strings.Contains(f.reason, "secret") {
			t.Errorf("%s: the reason names the URL: %s", c.name, f.reason)
		}
	}
}

// Only a claude.ai link is kept from what a fire endpoint answered.
func TestOnlyASessionOnClaudeIsKept(t *testing.T) {
	for answer, want := range map[string]string{
		`{"claude_code_session_url":"https://claude.ai/code/session_1"}`: "https://claude.ai/code/session_1",
		`{"claude_code_session_url":"https://evil.example/code/s"}`:      "",
		`{"claude_code_session_url":"http://claude.ai/code/s"}`:          "",
		`not json`: "",
	} {
		if got := sessionLink([]byte(answer)); got != want {
			t.Errorf("sessionLink(%s) = %q, want %q", answer, got, want)
		}
	}
}
