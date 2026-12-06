package connection_test

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/connection"
	"github.com/Co-DNA/codna/internal/domain"
)

/* ---------------------------------------- what scripts may send (0028) -- */

// An API connection is only read until its owner lets scripts send it a
// method; its plain headers go with every request and are no credential.
// Only its owner changes either, and only an API connection has them.
func TestAnAPIConnectionsOwnerChoosesWhatScriptsMaySend(t *testing.T) {
	reset(t)
	on(t)
	members(t)
	dana := person(t, "dana")
	c, err := svc.Create(ctx(), dana, connection.Input{Name: "crm", Kind: connection.KindHTTP,
		URL: "https://api.example.com/v3", HeaderName: "Authorization", HeaderValue: "Bearer t"})
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Methods) != 0 {
		t.Fatalf("made with methods %v, want none", c.Methods)
	}
	methods := []string{"patch", "POST", "PATCH"}
	plain := map[string]string{"Notion-Version": "2022-06-28"}
	if c, err = svc.Update(ctx(), dana, "crm", connection.Change{Methods: &methods, PlainHeaders: &plain}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(c.Methods, []string{"POST", "PATCH"}) || c.PlainHeaders["Notion-Version"] != "2022-06-28" {
		t.Fatalf("methods %v, headers %v", c.Methods, c.PlainHeaders)
	}
	if _, err := svc.Update(ctx(), mgmt, c.ID.String(), connection.Change{Methods: &[]string{"DELETE"}}); err == nil {
		t.Fatal("management changed what someone's connection lets scripts send")
	}
	for name, ch := range map[string]connection.Change{
		"GET":            {Methods: &[]string{"GET"}},
		"a credential":   {PlainHeaders: &map[string]string{"Cookie": "x"}},
		"its secret's":   {PlainHeaders: &map[string]string{"authorization": "x"}},
		"one CoDNA sets": {PlainHeaders: &map[string]string{"Host": "x"}},
		"two lines":      {PlainHeaders: &map[string]string{"X-A": "a\nb"}},
		"eleven of them": {PlainHeaders: &map[string]string{"A1": "1", "A2": "1", "A3": "1", "A4": "1", "A5": "1", "A6": "1", "A7": "1", "A8": "1", "A9": "1", "A10": "1", "A11": "1"}},
	} {
		if _, err := svc.Update(ctx(), dana, "crm", ch); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("%s: %v, want refused", name, err)
		}
	}
	if _, err := svc.Create(ctx(), dana, connection.Input{Name: "hook", Kind: connection.KindWebhook,
		URL: "https://hooks.example.com/x", Methods: []string{"PATCH"}}); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("a webhook with methods: %v, want refused", err)
	}
	none := []string{}
	if c, err = svc.Update(ctx(), dana, "crm", connection.Change{Methods: &none}); err != nil || len(c.Methods) != 0 {
		t.Fatalf("back to read only: %v, %v", c.Methods, err)
	}

	// A header some APIs take as the request's real method would send, by
	// a method the owner allows, one they do not: no script sends one, and
	// no connection keeps one.
	post := []string{"POST"}
	if _, err := svc.Update(ctx(), dana, "crm", connection.Change{Methods: &post}); err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{"X-HTTP-Method-Override", "x-method-override", "X-HTTP-Method"} {
		req, _ := json.Marshal(map[string]any{"method": "POST", "path": "/contacts/1", "headers": map[string]string{h: "DELETE"}})
		if _, _, reason := svc.Callable(ctx(), dana, "crm", req); !strings.Contains(reason, "another method") {
			t.Errorf("a call with %s: %q, want refused", h, reason)
		}
		if _, err := svc.Update(ctx(), dana, "crm", connection.Change{PlainHeaders: &map[string]string{h: "DELETE"}}); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("the connection keeping %s: %v, want refused", h, err)
		}
	}
}

// A Jira connection is called with a transition by its status's name, or a
// comment, once its owner lets scripts send POST; until then it is only read.
func TestAJiraConnectionTakesTransitionsAndComments(t *testing.T) {
	svc, _, dana, _ := jira(t, 1)
	move := json.RawMessage(`{"transition": {"key": "ncl-319", "to": "In Testing"}}`)
	if _, _, reason := svc.Callable(ctx(), dana, "jira", move); !strings.Contains(reason, "does not let scripts send") {
		t.Fatalf("a call before writes were allowed: %q", reason)
	}
	post := []string{"POST"}
	if _, err := svc.Update(ctx(), dana, "jira", connection.Change{Methods: &post}); err != nil {
		t.Fatal(err)
	}
	_, call, reason := svc.Callable(ctx(), dana, "jira", move)
	if reason != "" || call.Method != "POST" || call.Path != "/rest/api/3/issue/NCL-319/transitions" ||
		string(call.Body) != `{"transition":{"to":"In Testing"}}` {
		t.Fatalf("transition = %+v (%q)", call, reason)
	}
	_, call, reason = svc.Callable(ctx(), dana, "jira", json.RawMessage(`{"comment": {"key": "NCL-319", "body": "Done.\n\nSee the PR."}}`))
	if reason != "" || call.Path != "/rest/api/3/issue/NCL-319/comment" || !strings.Contains(string(call.Body), `"type":"doc"`) {
		t.Fatalf("comment = %+v (%q)", call, reason)
	}
	for name, req := range map[string]string{
		"no status": `{"transition": {"key": "NCL-319"}}`,
		"no key":    `{"comment": {"body": "x"}}`,
		"both":      `{"transition": {"key": "NCL-1", "to": "Done"}, "comment": {"key": "NCL-1", "body": "x"}}`,
	} {
		if _, _, reason := svc.Callable(ctx(), dana, "jira", json.RawMessage(req)); reason == "" {
			t.Errorf("%s was taken", name)
		}
	}
}
