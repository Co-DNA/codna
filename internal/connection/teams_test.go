package connection_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/connection"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/secrets"
)

const workflowURL = "https://prod-12.westeurope.logic.azure.com:443/workflows/abc/triggers/manual/paths/invoke?api-version=2016-06-01&sig=very-secret"

// A Teams connection is a workflow's URL, at Power Automate and nowhere else,
// with no header; its URL is kept secret like any connection's.
func TestATeamsConnectionIsAWorkflowsURL(t *testing.T) {
	reset(t)
	c, err := svc.Create(ctx(), mgmt, connection.Input{Name: "approvals", Kind: connection.KindTeams, URL: workflowURL})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if c.Host != "prod-12.westeurope.logic.azure.com" || c.Call() != `actions.post('approvals', { text: '…', url: '…' })` {
		t.Errorf("host %q, call %q", c.Host, c.Call())
	}
	if _, err := svc.Create(ctx(), mgmt, connection.Input{Name: "approvals-2", Kind: connection.KindTeams,
		URL: "https://default1234.ab.environment.api.powerplatform.com:443/powerautomate/automations/direct/workflows/x/triggers/manual/paths/invoke?sig=s"}); err != nil {
		t.Errorf("a Power Platform workflow URL was refused: %v", err)
	}
	for name, in := range map[string]connection.Input{
		"another host":        {Name: "a", Kind: connection.KindTeams, URL: "https://example.com/workflows/x"},
		"a lookalike host":    {Name: "a", Kind: connection.KindTeams, URL: "https://evil-logic.azure.com.example.com/x"},
		"an old O365 webhook": {Name: "a", Kind: connection.KindTeams, URL: "https://contoso.webhook.office.com/webhookb2/x"},
		"a header":            {Name: "a", Kind: connection.KindTeams, URL: workflowURL, HeaderName: "X-Token", HeaderValue: "t"},
		"plain http":          {Name: "a", Kind: connection.KindTeams, URL: strings.Replace(workflowURL, "https", "http", 1)},
	} {
		if _, err := svc.Create(ctx(), mgmt, in); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("%s: err = %v, want it refused", name, err)
		}
	}
}

// A script's line, or { title, text, url, button }, becomes the Adaptive Card
// a Teams workflow posts; a message that carries its own cards goes as it is.
func TestWhatATeamsPostSends(t *testing.T) {
	card := func(payload string) map[string]any {
		t.Helper()
		body, reason := connection.Body(connection.KindTeams, json.RawMessage(payload))
		if reason != "" {
			t.Fatalf("Body(%s): %s", payload, reason)
		}
		var msg struct {
			Type        string `json:"type"`
			Attachments []struct {
				ContentType string         `json:"contentType"`
				Content     map[string]any `json:"content"`
			} `json:"attachments"`
		}
		if err := json.Unmarshal(body, &msg); err != nil || msg.Type != "message" || len(msg.Attachments) != 1 ||
			msg.Attachments[0].ContentType != "application/vnd.microsoft.card.adaptive" {
			t.Fatalf("Body(%s) = %s", payload, body)
		}
		return msg.Attachments[0].Content
	}

	line := card(`"A question waits for you"`)
	if b := line["body"].([]any); len(b) != 1 || b[0].(map[string]any)["text"] != "A question waits for you" || line["actions"] != nil {
		t.Errorf("a line: %v", line)
	}
	full := card(`{"title": "Approve the blast?", "text": "Madona: a question waits for you.", "url": "https://codna.example/questions/1", "button": "Answer"}`)
	body, actions := full["body"].([]any), full["actions"].([]any)
	if len(body) != 2 || body[0].(map[string]any)["weight"] != "Bolder" || len(actions) != 1 {
		t.Fatalf("a full message: %v", full)
	}
	if a := actions[0].(map[string]any); a["type"] != "Action.OpenUrl" || a["title"] != "Answer" || a["url"] != "https://codna.example/questions/1" {
		t.Errorf("its button: %v", a)
	}
	if a := card(`{"text": "x", "url": "https://codna.example/q"}`)["actions"].([]any)[0].(map[string]any); a["title"] != "Open" {
		t.Errorf("a button with no words says %v", a["title"])
	}

	own := `{"type":"message","attachments":[{"contentType":"application/vnd.microsoft.card.adaptive","content":{"type":"AdaptiveCard"}}]}`
	if body, reason := connection.Body(connection.KindTeams, json.RawMessage(own)); string(body) != own || reason != "" {
		t.Errorf("a message with its own card was changed: %s, %q", body, reason)
	}
	for payload, why := range map[string]string{
		`3`:                                "Teams takes a message",
		`{"url": "https://codna.example"}`: "needs its text",
		`{"text": "x", "url": "javascript:alert(1)"}`: "is a web address",
	} {
		if _, reason := connection.Body(connection.KindTeams, json.RawMessage(payload)); !strings.Contains(reason, why) {
			t.Errorf("Body(%s) = %q, want %q", payload, reason, why)
		}
	}
}

// A Teams workflow answers 202, and a test post that lands says so.
func TestATeamsTestPostLands(t *testing.T) {
	reset(t)
	rcv := &receiver{codes: []int{http.StatusAccepted}}
	server := httptest.NewServer(rcv)
	defer server.Close()
	box, _ := secrets.New(key)
	local := connection.New(st, box, connection.TestPrivateAddresses())
	stored(t, "approvals", connection.KindTeams, server.URL+"/workflows/x", "", true)

	res, err := local.Test(ctx(), mgmt, "approvals")
	if err != nil || !res.Delivered {
		t.Fatalf("test post: %+v, %v", res, err)
	}
	if len(rcv.bodies) != 1 || !strings.Contains(rcv.bodies[0], `"application/vnd.microsoft.card.adaptive"`) ||
		!strings.Contains(rcv.bodies[0], "the connection approvals works") {
		t.Errorf("sent %v", rcv.bodies)
	}
}
