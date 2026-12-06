package api_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/api"
	"github.com/Co-DNA/codna/internal/domain"
)

// A management token runs the instance and may not reach what it holds. This
// is what a hosting console holds: it keeps the lights on, and the content
// stays the people's.
func TestAManagementTokenRunsTheInstanceAndCannotReachTheKnowledgeBase(t *testing.T) {
	setup(t)
	owner := personClient(t, "owner@codna.test", "Owner")
	_, body := owner.do("POST", "/api/documents", map[string]any{
		"space": "wiki", "title": "Salary Bands", "content": "# Salary Bands\n\nConfidential.\n",
	})
	id := docID(body)
	console := managementClient(t)

	// What it is for.
	for _, tc := range []struct {
		method, path string
		body         any
		want         int
	}{
		{"GET", "/api/auth/me", nil, http.StatusOK},
		{"GET", "/api/instance", nil, http.StatusOK},
		{"GET", "/api/admin/status", nil, http.StatusOK},
		{"GET", "/api/admin/events/dead", nil, http.StatusOK},
		{"GET", "/api/users", nil, http.StatusOK},
		{"GET", "/api/groups", nil, http.StatusOK},
		{"GET", "/api/tokens", nil, http.StatusOK},
		{"GET", "/api/manage/audit", nil, http.StatusOK},
		{"POST", "/api/groups", map[string]string{"name": "Ops"}, http.StatusCreated},
		{"POST", "/api/users", map[string]any{"email": "new@codna.test", "name": "New", "password": "a-long-enough-password"}, http.StatusCreated},
	} {
		if status, resp := console.do(tc.method, tc.path, tc.body); status != tc.want {
			t.Errorf("%s %s: status %d, want %d (%v)", tc.method, tc.path, status, tc.want, resp)
		}
	}

	// What it must never be able to do: read or change the knowledge base.
	for _, tc := range []struct {
		method, path string
		body         any
	}{
		{"GET", "/api/documents", nil},
		{"GET", "/api/documents/tree?space=wiki", nil},
		{"GET", "/api/folders?space=wiki", nil},
		{"GET", "/api/documents/" + id, nil},
		{"GET", "/api/documents/by-address?address=wiki:salary-bands", nil},
		{"GET", "/api/search?q=confidential", nil},
		{"POST", "/api/documents", map[string]any{"space": "wiki", "title": "X", "content": "# X\n"}},
		{"PATCH", "/api/documents/" + id, map[string]any{"content": "# Changed\n"}},
		{"DELETE", "/api/documents/" + id, nil},
		{"POST", "/api/share", map[string]any{"documents": []string{id}, "recipient": "new@codna.test"}},
		{"GET", "/api/documents/" + id + "/access", nil},
		{"GET", "/api/automations", nil},
		{"GET", "/api/me/notifications", nil},
		{"GET", "/api/me/ingestions", nil},
		{"GET", "/api/me/export", nil},
	} {
		status, resp := console.do(tc.method, tc.path, tc.body)
		if status != http.StatusForbidden {
			t.Errorf("%s %s with a management token: status %d, want 403 (%v)", tc.method, tc.path, status, resp)
		}
		// And a refusal must not carry the thing it refused.
		if msg := toJSON(resp); containsAny(msg, "Salary Bands", "Confidential") {
			t.Errorf("%s %s: the refusal leaked content: %s", tc.method, tc.path, msg)
		}
	}
}

// /me tells a console what it holds: management, through a token, and no
// role, because there are none.
func TestMeSaysManagement(t *testing.T) {
	setup(t)
	status, body := managementClient(t).do("GET", "/api/auth/me", nil)
	if status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	me, _ := body["user"].(map[string]any)
	if me["kind"] != "management" || me["via"] != "token" || me["token_id"] == nil {
		t.Errorf("me = %v, want management via a token, with its id", me)
	}
	if _, present := me["role"]; present {
		t.Errorf("me carries a role: %v", me)
	}

	status, body = personClient(t, "dana@codna.test", "Dana").do("GET", "/api/auth/me", nil)
	if status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	if me, _ := body["user"].(map[string]any); me["kind"] != "person" {
		t.Errorf("a person's me = %v", me)
	}
}

// Every route's class holds for every route in it -- not only the ones a test
// happened to name. A management token is refused by every content route, and
// a person by every management route, before any handler runs.
func TestEveryRouteClassHolds(t *testing.T) {
	setup(t)
	console := managementClient(t)
	dana := personClient(t, "dana@codna.test", "Dana")

	classes := api.New(api.Config{}).RouteClasses()
	counted := map[string]int{}
	for pattern, class := range classes {
		counted[class]++
		method, path, ok := strings.Cut(pattern, " ")
		if !ok {
			t.Fatalf("pattern %q has no method", pattern)
		}
		path = strings.NewReplacer("{id}", uuid.NewString(), "{version}", "1", "{path...}", "wiki/x.files/y.png").Replace(path)

		switch class {
		case "content":
			status, body := console.do(method, path, nil)
			if status != http.StatusForbidden || !strings.Contains(errMessage(body), "management token") {
				t.Errorf("%s with a management token: %d %q, want 403 naming the management token",
					pattern, status, errMessage(body))
			}
		case "manage", "watch":
			status, body := dana.do(method, path, nil)
			if status != http.StatusForbidden || !strings.Contains(errMessage(body), "management_only") {
				t.Errorf("%s as a person: %d %q, want 403 management_only", pattern, status, errMessage(body))
			}
		case "authed", "public":
		default:
			t.Errorf("%s has class %q", pattern, class)
		}
	}
	if counted["content"] < 30 || counted["manage"] < 15 {
		t.Errorf("classes = %v; the table looks truncated", counted)
	}
}

// A watch token reads how the instance is doing and nothing else: every
// other route in the table turns it away before its handler runs, the ones
// that issue tokens, add people and move what someone owns among them.
func TestAWatchTokenOnlyLooks(t *testing.T) {
	setup(t)
	console := managementClient(t)
	// The instance says it has them, so a console offers the choice.
	_, about := console.do("GET", "/api/instance", nil)
	if !strings.Contains(toJSON(about["capabilities"]), `"watch_tokens"`) {
		t.Errorf("capabilities = %v, want watch_tokens among them", about["capabilities"])
	}
	status, body := console.do("POST", "/api/tokens", map[string]any{"name": "zabbix", "scope": "watch"})
	if status != http.StatusCreated {
		t.Fatalf("issue a watch token: %d (%v)", status, body)
	}
	if scope := body["token"].(map[string]any)["scope"]; scope != "watch" {
		t.Errorf("the token's scope = %v", scope)
	}
	monitor := newClient(t)
	monitor.auth = body["secret"].(string)

	watched := 0
	for pattern, class := range api.New(api.Config{}).RouteClasses() {
		method, path, _ := strings.Cut(pattern, " ")
		path = strings.NewReplacer("{id}", uuid.NewString(), "{version}", "1", "{path...}", "wiki/x.files/y.png").Replace(path)
		status, body := monitor.do(method, path, nil)
		switch class {
		case "watch":
			watched++
			if status == http.StatusForbidden || status == http.StatusUnauthorized {
				t.Errorf("%s with a watch token: %d %q, want it answered", pattern, status, errMessage(body))
			}
		case "public":
		default:
			if status != http.StatusForbidden || !strings.Contains(errMessage(body), "watch token") {
				t.Errorf("%s with a watch token: %d %q, want 403 naming the watch token", pattern, status, errMessage(body))
			}
		}
	}
	if watched != 3 {
		t.Errorf("%d routes take a watch token, want status, usage and model usage", watched)
	}

	// What it reads is what management reads.
	if status, body := monitor.do("GET", "/api/manage/usage", nil); status != http.StatusOK || body["weeks"] == nil {
		t.Errorf("usage with a watch token = %d (%v)", status, body)
	}
	// It widens nothing: no token of either scope, no person.
	for _, scope := range []string{"manage", "watch"} {
		if status, _ := monitor.do("POST", "/api/tokens", map[string]any{"name": "wider", "scope": scope}); status != http.StatusForbidden {
			t.Errorf("a watch token issued a %s token: %d", scope, status)
		}
	}
	if _, _, err := authSvc.IssueToken(context.Background(), domain.Watch(uuid.New()), "wider", "", 0); err == nil {
		t.Error("the service let a watch token issue a token")
	}
	// It is listed with its scope, and revoking it ends it.
	_, list := console.do("GET", "/api/tokens", nil)
	var id string
	for _, tk := range list["tokens"].([]any) {
		if tk := tk.(map[string]any); tk["name"] == "zabbix" {
			id = tk["id"].(string)
			if tk["scope"] != "watch" {
				t.Errorf("listed as %v", tk)
			}
		}
	}
	if status, _ := console.do("DELETE", "/api/tokens/"+id, nil); status != http.StatusNoContent && status != http.StatusOK {
		t.Fatalf("revoke = %d", status)
	}
	if status, _ := monitor.do("GET", "/api/manage/usage", nil); status != http.StatusUnauthorized {
		t.Errorf("a revoked watch token = %d, want 401", status)
	}
}

// Nothing a token does widens it: there is no admin to make, mint or become.
func TestAManagementTokenCannotWidenItself(t *testing.T) {
	setup(t)
	console := managementClient(t)
	dana := makeUser(t, "dana@codna.test", "Dana", testPassword)

	for _, tc := range []struct {
		name, method, path string
		body               any
		want               int
	}{
		{"mint an admin token", "POST", "/api/tokens", map[string]any{"name": "wider", "scope": "admin"}, http.StatusBadRequest},
		{"mint a read token", "POST", "/api/tokens", map[string]any{"name": "wider", "scope": "read"}, http.StatusBadRequest},
		{"create an admin", "POST", "/api/users", map[string]any{"email": "root@codna.test", "name": "Root", "role": "admin"}, http.StatusBadRequest},
		{"promote someone", "POST", "/api/users/" + dana.ID.String() + "/role", map[string]string{"role": "admin"}, http.StatusGone},
	} {
		if status, resp := console.do(tc.method, tc.path, tc.body); status != tc.want {
			t.Errorf("%s: status %d, want %d (%v)", tc.name, status, tc.want, resp)
		}
	}

	// A console from before there was management still sends role "member".
	if status, resp := console.do("POST", "/api/users", map[string]any{
		"email": "old-console@codna.test", "name": "Old", "role": "member",
	}); status != http.StatusCreated {
		t.Errorf("role member: status %d (%v)", status, resp)
	}
	// And the narrow versions of the same operations are its job.
	if status, _ := console.do("POST", "/api/tokens", map[string]any{"name": "another console"}); status != http.StatusCreated {
		t.Errorf("a management token could not issue a management token: %d", status)
	}
	if status, _ := console.do("POST", "/api/users/"+dana.ID.String()+"/active", map[string]bool{"active": false}); status != http.StatusOK {
		t.Errorf("a management token could not deactivate someone: %d", status)
	}
}

// Every change management makes is recorded, and the record holds ids, never
// content.
func TestManagementIsAudited(t *testing.T) {
	setup(t)
	console := managementClient(t)
	console.do("POST", "/api/users", map[string]any{"email": "dana@codna.test", "name": "Dana"})
	createGroup(t, console, "Ops")

	status, body := console.do("GET", "/api/manage/audit", nil)
	if status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	entries, _ := body["entries"].([]any)
	var actions []string
	for _, e := range entries {
		entry, _ := e.(map[string]any)
		action := entry["action"].(string)
		actions = append(actions, action+" via "+entry["via"].(string))
		if entry["via"] == "token" && entry["token_id"] == nil {
			t.Errorf("entry %v is not tied to the token that made it", entry)
		}
	}
	// Newest first; the console's token itself was made on the command line.
	want := "group.create via token,user.create via token,token.create via cli"
	if strings.Join(actions, ",") != want {
		t.Errorf("actions = %v, want %s", actions, want)
	}
}

func containsAny(s string, needles ...string) bool {
	for _, n := range needles {
		if strings.Contains(s, n) {
			return true
		}
	}
	return false
}
