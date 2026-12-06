package api_test

import (
	"context"
	"net/http"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/testidp"
	"github.com/Co-DNA/codna/internal/usage"
)

// Agents (adr/0021) are made, named and ended by management, over the API
// the console uses. A person asks only which agents they answer for.
func TestManagementMakesAndEndsAgents(t *testing.T) {
	setup(t)
	m := managementClient(t)
	dana := personClient(t, "dana@acme.test", "Dana")
	erin := personClient(t, "erin@acme.test", "Erin")

	// A console offers agents only where the instance says it has them.
	_, inst := m.do("GET", "/api/instance", nil)
	if caps, _ := inst["capabilities"].([]any); !slices.Contains(caps, any("agents")) {
		t.Errorf("capabilities = %v, want agents among them", inst["capabilities"])
	}

	create := func(body map[string]any) (int, map[string]any) {
		return m.do("POST", "/api/manage/agents", body)
	}
	status, body := create(map[string]any{
		"slug": "support-bot", "name": "Support Bot", "description": "Answers customers",
		"subject": "svc-1", "responsible": []string{"dana@acme.test"},
	})
	if status != http.StatusCreated {
		t.Fatalf("create = %d %v", status, body)
	}
	agent := body["agent"].(map[string]any)
	if agent["slug"] != "support-bot" || agent["active"] != true || agent["subject"] != "svc-1" || agent["last_used_at"] != nil {
		t.Errorf("agent = %v", agent)
	}
	if who := agent["responsible"].([]any); len(who) != 1 || who[0].(map[string]any)["email"] != "dana@acme.test" {
		t.Errorf("responsible = %v", who)
	}

	t.Run("what it refuses", func(t *testing.T) {
		for name, c := range map[string]struct {
			body map[string]any
			want int
		}{
			"a taken slug":         {map[string]any{"slug": "support-bot", "name": "B", "subject": "svc-2"}, http.StatusConflict},
			"a taken subject":      {map[string]any{"slug": "other", "name": "B", "subject": "svc-1"}, http.StatusConflict},
			"a bad slug":           {map[string]any{"slug": "Support Bot!", "name": "B", "subject": "svc-3"}, http.StatusBadRequest},
			"no subject":           {map[string]any{"slug": "other", "name": "B"}, http.StatusBadRequest},
			"a stranger to answer": {map[string]any{"slug": "other", "name": "B", "subject": "svc-4", "responsible": []string{"nobody@acme.test"}}, http.StatusBadRequest},
		} {
			if status, body := create(c.body); status != c.want {
				t.Errorf("%s: %d %v, want %d", name, status, body, c.want)
			}
		}
		if status, _ := dana.do("POST", "/api/manage/agents", map[string]any{"slug": "mine", "name": "Mine", "subject": "svc-5"}); status != http.StatusForbidden {
			t.Errorf("a person made an agent: %d", status)
		}
	})

	t.Run("its responsible people are told, and see it among theirs", func(t *testing.T) {
		_, body := dana.do("GET", "/api/me/notifications", nil)
		if !hasNotification(body, "agent.responsible_added") {
			t.Errorf("dana's inbox = %v", body)
		}
		_, mine := dana.do("GET", "/api/me/agents", nil)
		if got := mine["agents"].([]any); len(got) != 1 || got[0].(map[string]any)["slug"] != "support-bot" {
			t.Errorf("dana's agents = %v", got)
		}
		_, theirs := erin.do("GET", "/api/me/agents", nil)
		if got := theirs["agents"].([]any); len(got) != 0 {
			t.Errorf("erin answers for %v", got)
		}
	})

	t.Run("the list of who answers for it is replaced whole", func(t *testing.T) {
		status, body := m.do("PUT", "/api/manage/agents/support-bot/responsible", map[string]any{"people": []string{"erin@acme.test"}})
		if status != http.StatusOK {
			t.Fatalf("set responsible = %d %v", status, body)
		}
		if who := body["agent"].(map[string]any)["responsible"].([]any); len(who) != 1 || who[0].(map[string]any)["email"] != "erin@acme.test" {
			t.Errorf("responsible = %v", who)
		}
		_, inbox := dana.do("GET", "/api/me/notifications", nil)
		if !hasNotification(inbox, "agent.responsible_removed") {
			t.Errorf("dana was not told she no longer answers for it: %v", inbox)
		}
	})

	t.Run("it connects only over MCP", func(t *testing.T) {
		c := newClient(t)
		c.auth = idp.Mint(t, testidp.TokenOpts{Subject: "svc-1", Audience: "codna-mcp"})
		if status, body := c.do("GET", "/api/auth/me", nil); status != http.StatusForbidden {
			t.Errorf("an agent on the REST API = %d %v, want 403", status, body)
		}
	})

	t.Run("disabled, renamed, then deleted", func(t *testing.T) {
		off := false
		status, body := m.do("PATCH", "/api/manage/agents/support-bot", map[string]any{"active": off, "name": "Helpdesk"})
		if status != http.StatusOK || body["agent"].(map[string]any)["active"] != false || body["agent"].(map[string]any)["name"] != "Helpdesk" {
			t.Errorf("patch = %d %v", status, body)
		}
		if status, _ := m.do("DELETE", "/api/manage/agents/support-bot", nil); status != http.StatusBadRequest {
			t.Errorf("a delete that names nobody to take its pages = %d, want 400", status)
		}
		if status, body := m.do("DELETE", "/api/manage/agents/support-bot?transfer_to=erin@acme.test", nil); status != http.StatusNoContent {
			t.Fatalf("delete = %d %v", status, body)
		}
		if status, _ := m.do("GET", "/api/manage/agents/support-bot", nil); status != http.StatusNotFound {
			t.Errorf("a deleted agent is still there: %d", status)
		}
		// Its slug and subject are free again.
		if status, body := create(map[string]any{"slug": "support-bot", "name": "Support Bot", "subject": "svc-1"}); status != http.StatusCreated {
			t.Errorf("remake = %d %v", status, body)
		}
	})
}

func hasNotification(body map[string]any, kind string) bool {
	list, _ := body["notifications"].([]any)
	for _, n := range list {
		if n.(map[string]any)["type"] == kind {
			return true
		}
	}
	return false
}

// agentActor makes an agent answered for by responsible, and returns it as
// a caller, as its service account's token resolves.
func agentActor(t *testing.T, m *client, slug, subject string, responsible ...string) domain.Actor {
	t.Helper()
	if status, body := m.do("POST", "/api/manage/agents", map[string]any{
		"slug": slug, "name": "Support Bot", "subject": subject, "responsible": responsible,
	}); status != http.StatusCreated {
		t.Fatalf("make agent: %d %v", status, body)
	}
	a, err := authSvc.ResolveBearer(context.Background(), idp.Mint(t, testidp.TokenOpts{Subject: subject, Audience: "codna-mcp"}))
	if err != nil || !a.IsAgent() {
		t.Fatalf("resolve the agent: %+v %v", a, err)
	}
	return a
}

// The people responsible for an agent answer for it (adr/0021): they stand
// in for its creator, see its page, take pages out of what it knows, and
// view as it, read only.
func TestResponsiblePeopleAnswerForTheirAgent(t *testing.T) {
	setup(t)
	m := managementClient(t)
	dana := personClient(t, "dana@acme.test", "Dana")
	erin := personClient(t, "erin@acme.test", "Erin")
	stranger := personClient(t, "sam@acme.test", "Sam")
	bot := agentActor(t, m, "bot", "svc-bot", "dana@acme.test", "erin@acme.test")

	note, err := document.New(st).Create(context.Background(), bot, document.CreateInput{
		Space: domain.SpaceOutput, Title: "Common questions", Content: "# Common questions\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	given := writeDoc(t, dana, "Refund policy")
	private := writeDoc(t, dana, "Salaries")
	if status, body := dana.do("POST", "/api/share", map[string]any{
		"documents": []string{given}, "recipient": "agent:bot", "permission": "read",
	}); status != http.StatusOK {
		t.Fatalf("share with the agent: %d %v", status, body)
	}
	usage.New(st, nil).AgentRead(context.Background(), bot.ID, mustUUID(t, given))

	t.Run("they stand in for its creator", func(t *testing.T) {
		status, body := erin.do("GET", "/api/documents/"+note.ID.String(), nil)
		if status != http.StatusOK {
			t.Fatalf("a responsible person reading what the agent wrote: %d %v", status, body)
		}
		access := body["document"].(map[string]any)["access"].(map[string]any)
		if access["can_write"] != true || access["can_share"] != true || access["can_delete"] != true {
			t.Errorf("a responsible person's access to the agent's page = %v", access)
		}
		if status, _ := stranger.do("GET", "/api/documents/"+note.ID.String(), nil); status != http.StatusNotFound {
			t.Errorf("someone else read the agent's page: %d", status)
		}
	})

	t.Run("its versions say an agent account wrote them", func(t *testing.T) {
		_, body := erin.do("GET", "/api/documents/"+note.ID.String()+"/history", nil)
		revs, _ := body["revisions"].([]any)
		if len(revs) != 1 {
			t.Fatalf("history = %v", body)
		}
		if author, _ := revs[0].(map[string]any)["author"].(map[string]any); author["agent"] != "bot" || author["name"] != "Support Bot" {
			t.Errorf("the agent's version's author = %v, want Support Bot, agent bot", author)
		}
		// A person's version names no agent.
		_, body = dana.do("GET", "/api/documents/"+given+"/history", nil)
		if author := body["revisions"].([]any)[0].(map[string]any)["author"].(map[string]any); author["agent"] != nil {
			t.Errorf("a person's version's author = %v, want no agent", author)
		}
	})

	t.Run("they see its page; nobody else does", func(t *testing.T) {
		status, body := erin.do("GET", "/api/agents/bot", nil)
		if status != http.StatusOK {
			t.Fatalf("agent page = %d %v", status, body)
		}
		knowledge := body["knowledge"].([]any)
		if len(knowledge) != 1 || knowledge[0].(map[string]any)["granted_by"].(map[string]any)["email"] != "dana@acme.test" {
			t.Errorf("knowledge = %v", knowledge)
		}
		if pages := body["pages"].([]any); len(pages) != 1 {
			t.Errorf("pages = %v", pages)
		}
		if reads := body["reads"].([]any); len(reads) != 1 || reads[0].(map[string]any)["count"] != float64(1) {
			t.Errorf("reads = %v", reads)
		}
		if _, has := body["agent"].(map[string]any)["subject"]; has {
			t.Error("the agent page shows its subject")
		}
		if status, _ := stranger.do("GET", "/api/agents/bot", nil); status != http.StatusNotFound {
			t.Errorf("someone not responsible saw the agent page: %d", status)
		}
	})

	t.Run("viewing as it is reading what it reads, and nothing else", func(t *testing.T) {
		dana.headers = map[string]string{"X-Codna-View-As": "bot"}
		defer func() { dana.headers = nil }()
		status, body := dana.do("GET", "/api/documents", nil)
		if status != http.StatusOK {
			t.Fatalf("list as the agent = %d %v", status, body)
		}
		var ids []string
		for _, d := range body["documents"].([]any) {
			ids = append(ids, d.(map[string]any)["id"].(string))
		}
		if !slices.Contains(ids, given) || !slices.Contains(ids, note.ID.String()) || slices.Contains(ids, private) {
			t.Errorf("as the agent, dana lists %v; want the given page and the agent's own, not her private one", ids)
		}
		if status, _ := dana.do("GET", "/api/documents/"+private, nil); status != http.StatusNotFound {
			t.Errorf("as the agent, dana read her private page: %d", status)
		}
		status, body = dana.do("GET", "/api/documents/"+note.ID.String(), nil)
		if access := body["document"].(map[string]any)["access"].(map[string]any); status != http.StatusOK || access["can_write"] != false {
			t.Errorf("as the agent, its own page = %d %v; want readable, read only", status, access)
		}
		if status, _ := dana.do("POST", "/api/documents", map[string]any{"space": "wiki", "title": "X", "content": "# X\n"}); status != http.StatusForbidden {
			t.Errorf("a write while viewing as the agent = %d, want 403", status)
		}
		stranger.headers = map[string]string{"X-Codna-View-As": "bot"}
		defer func() { stranger.headers = nil }()
		if status, _ := stranger.do("GET", "/api/documents", nil); status != http.StatusNotFound {
			t.Errorf("someone not responsible viewed as the agent: %d", status)
		}
		_, page := erin.do("GET", "/api/agents/bot", nil)
		if views := page["views"].([]any); len(views) != 1 || views[0].(map[string]any)["person"].(map[string]any)["email"] != "dana@acme.test" {
			t.Errorf("views = %v; erin should see that dana viewed as it", views)
		}
	})

	t.Run("any of them takes a page out of what it knows", func(t *testing.T) {
		if status, _ := stranger.do("DELETE", "/api/agents/bot/knowledge/"+given, nil); status != http.StatusNotFound {
			t.Errorf("someone not responsible removed a page from the agent: %d", status)
		}
		if status, body := erin.do("DELETE", "/api/agents/bot/knowledge/"+given, nil); status != http.StatusNoContent {
			t.Fatalf("erin removing dana's share = %d %v", status, body)
		}
		_, body := erin.do("GET", "/api/agents/bot", nil)
		if knowledge := body["knowledge"].([]any); len(knowledge) != 0 {
			t.Errorf("knowledge after removing = %v", knowledge)
		}
		// A page that is not there, a private page of someone else's and one
		// the agent was never given answer alike: removing is not a way to
		// ask which addresses exist.
		for _, ref := range []string{"wiki:no-such-page", uuid.NewString(), private, given} {
			if status, body := erin.do("DELETE", "/api/agents/bot/knowledge/"+ref, nil); status != http.StatusNoContent {
				t.Errorf("removing %s from the agent = %d %v, want 204", ref, status, body)
			}
		}
	})

	t.Run("taken off it, they no longer stand in for it", func(t *testing.T) {
		if status, body := m.do("PUT", "/api/manage/agents/bot/responsible", map[string]any{"people": []string{"dana@acme.test"}}); status != http.StatusOK {
			t.Fatalf("set responsible = %d %v", status, body)
		}
		if status, _ := erin.do("GET", "/api/documents/"+note.ID.String(), nil); status != http.StatusNotFound {
			t.Errorf("erin still reads the agent's page after being taken off it: %d", status)
		}
	})
}

func mustUUID(t *testing.T, s string) uuid.UUID {
	t.Helper()
	id, err := uuid.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return id
}
