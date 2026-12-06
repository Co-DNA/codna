package mcpserver_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/people"
	"github.com/Co-DNA/codna/internal/sharing"
	"github.com/Co-DNA/codna/internal/testidp"
)

// newAgent makes an agent as management would, answered for by responsible.
func newAgent(t *testing.T, h *harness, slug, subject string, responsible ...string) people.Agent {
	t.Helper()
	a, err := people.New(st, people.WithAgentIssuer(h.idp.Issuer())).CreateAgent(context.Background(),
		domain.Management(domain.AuthCLI, uuid.Nil), people.AgentInput{
			Slug: slug, Name: "Support Bot", Subject: subject, Responsible: responsible,
		})
	if err != nil {
		t.Fatalf("make agent %s: %v", slug, err)
	}
	return a
}

// connectAgent connects as an agent's service account: a token with a subject
// and the MCP audience, and no email, as client credentials give.
func (h *harness) connectAgent(t *testing.T, subject string) *mcp.ClientSession {
	t.Helper()
	return h.connectWithToken(t, h.idp.Mint(t, testidp.TokenOpts{Subject: subject, Audience: "codna-mcp"}))
}

// An agent (adr/0021) reads what its responsible people shared with it, and
// nothing else: not what is shared with Everyone, not anyone's private pages.
// Its tools are cut to reading and writing its own pages in output.
func TestAnAgentReadsWhatItWasGivenAndNothingElse(t *testing.T) {
	h := setup(t)
	h.connect(t, "sub-dana", "dana@acme.test")
	h.connect(t, "sub-erin", "erin@acme.test")
	dana := actorFor(t, h, "dana@acme.test")
	erin := actorFor(t, h, "erin@acme.test")
	newAgent(t, h, "bot", "svc-bot", "dana@acme.test")

	given := createWith(t, h, dana, "support", "Refund policy", "Refunds within 30 days.")
	toEveryone := createWith(t, h, dana, "support", "Office hours", "We open at nine.")
	private := createWith(t, h, dana, "support", "Salaries", "Private numbers.")
	erinsPage := createWith(t, h, erin, "support", "Erins notes", "Erin's page.")
	share(t, h, dana, given.ID.String(), "agent:bot", domain.PermissionRead)
	share(t, h, dana, toEveryone.ID.String(), "everyone", domain.PermissionRead)
	h.drain(t)

	t.Run("only its responsible people share with it, and only to read", func(t *testing.T) {
		_, err := h.sharing.Share(context.Background(), erin, sharing.ShareRequest{
			DocumentRefs: []string{erinsPage.ID.String()}, Recipient: "agent:bot",
		})
		if !errors.Is(err, domain.ErrForbidden) {
			t.Errorf("someone not responsible for the agent shared with it: %v", err)
		}
		_, err = h.sharing.Share(context.Background(), dana, sharing.ShareRequest{
			DocumentRefs: []string{private.ID.String()}, Recipient: "agent:bot", Permission: domain.PermissionWrite,
		})
		if !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("an agent was given write: %v", err)
		}
	})

	agent := h.connectAgent(t, "svc-bot")

	t.Run("it is told it is an agent", func(t *testing.T) {
		got := agent.InitializeResult().Instructions
		if !strings.Contains(got, "You are connected to CoDNA as an agent") || !strings.Contains(got, "Acme") {
			t.Errorf("instructions = %q", got)
		}
		out, _ := call(t, agent, "whoami", nil)
		if !strings.Contains(out, "You are Support Bot, an agent") {
			t.Errorf("whoami = %q", out)
		}
	})

	t.Run("its tools are reading, and writing its own pages", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		res, err := agent.ListTools(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, tool := range res.Tools {
			names = append(names, tool.Name)
		}
		for _, want := range []string{"search", "get_document", "create_document", "edit_document"} {
			if !slices.Contains(names, want) {
				t.Errorf("tools %v lack %s", names, want)
			}
		}
		for _, never := range []string{"share_document", "share_folder", "delete_document", "ingest_text", "create_automation", "propose_link"} {
			if slices.Contains(names, never) {
				t.Errorf("an agent is offered %s", never)
			}
		}
		out, isErr := call(t, agent, "share_document", map[string]any{
			"documents": given.Address.String(), "recipient": "erin@acme.test",
		})
		if !isErr || !strings.Contains(out, "not for agents") {
			t.Errorf("an agent called share_document: %v %q", isErr, out)
		}
	})

	t.Run("it finds what it was given, and nothing else", func(t *testing.T) {
		var found struct {
			Hits []struct {
				Address string `json:"address"`
			} `json:"hits"`
		}
		structured(t, agent, "search", map[string]any{"query": "*"}, &found)
		if len(found.Hits) != 1 || found.Hits[0].Address != given.Address.String() {
			t.Errorf("an agent searching everything found %+v, want only %s", found.Hits, given.Address)
		}
		for _, d := range []string{toEveryone.Address.String(), private.Address.String(), erinsPage.Address.String()} {
			if out, isErr := call(t, agent, "get_document", map[string]any{"document": d}); !isErr {
				t.Errorf("an agent read %s: %s", d, out)
			}
		}
		if out, isErr := call(t, agent, "get_document", map[string]any{"document": given.Address.String()}); isErr || !strings.Contains(out, "30 days") {
			t.Errorf("an agent could not read what it was given: %s", out)
		}
	})

	t.Run("it writes only in output, and edits nothing it was given", func(t *testing.T) {
		if out, isErr := call(t, agent, "create_document", map[string]any{
			"space": "wiki", "title": "My answer", "content": "# My answer\n",
		}); !isErr {
			t.Errorf("an agent wrote to the wiki: %s", out)
		}
		var note struct {
			Address string `json:"address"`
		}
		structured(t, agent, "create_document", map[string]any{
			"space": "output", "title": "Common questions", "content": "# Common questions\n",
		}, &note)
		if !strings.HasPrefix(note.Address, "output:") {
			t.Errorf("the agent's note is at %s", note.Address)
		}
		if out, isErr := call(t, agent, "move_document", map[string]any{
			"document": note.Address, "to": "wiki:common-questions",
		}); !isErr {
			t.Errorf("an agent moved its note into the wiki: %s", out)
		}
		if out, isErr := call(t, agent, "update_document", map[string]any{
			"document": given.Address.String(), "content": "# Refund policy\n\nNo refunds.\n",
		}); !isErr {
			t.Errorf("an agent rewrote what it was given: %s", out)
		}
	})
}

// A disabled or deleted agent's token stops working at once, and an agent is
// refused by the REST API whatever its token says.
func TestAnAgentEnds(t *testing.T) {
	h := setup(t)
	h.connect(t, "sub-dana", "dana@acme.test")
	a := newAgent(t, h, "bot", "svc-bot", "dana@acme.test")
	agent := h.connectAgent(t, "svc-bot")
	var note struct {
		Address string `json:"address"`
	}
	structured(t, agent, "create_document", map[string]any{
		"space": "output", "title": "Common questions", "content": "# Common questions\n",
	}, &note)

	ppl := people.New(st, people.WithAgentIssuer(h.idp.Issuer()))
	mgmt := domain.Management(domain.AuthCLI, uuid.Nil)
	token := func() string { return h.idp.Mint(t, testidp.TokenOpts{Subject: "svc-bot", Audience: "codna-mcp"}) }
	off := false
	if _, err := ppl.UpdateAgent(context.Background(), mgmt, a.Slug, people.AgentChange{Active: &off}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.auth.ResolveBearer(context.Background(), token()); err == nil {
		t.Error("a disabled agent's token still resolved")
	}

	if err := ppl.DeleteAgent(context.Background(), mgmt, a.Slug, "dana@acme.test"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.auth.ResolveBearer(context.Background(), token()); err == nil {
		t.Error("a deleted agent's token resolved")
	}
	// What it wrote is the person's now.
	dana := h.connect(t, "sub-dana", "dana@acme.test")
	if out, isErr := call(t, dana, "get_document", map[string]any{"document": note.Address}); isErr {
		t.Errorf("dana cannot read the deleted agent's note: %s", out)
	}
}

// A page's access list says who answers for an agent that can read it, as
// far as the person asking could already know them: themself, and the people
// they could name when sharing. It is not a way to learn who stands behind an
// agent (adr/0021).
func TestAnAgentsAccessNamesWhoAnswersForIt(t *testing.T) {
	h := setup(t)
	h.connect(t, "sub-dana", "dana@acme.test")
	h.connect(t, "sub-erin", "erin@acme.test")
	h.connect(t, "sub-gus", "gus@acme.test")
	dana := actorFor(t, h, "dana@acme.test")
	erin := actorFor(t, h, "erin@acme.test")
	newAgent(t, h, "digest", "svc-digest", "dana@acme.test", "gus@acme.test")

	page := createWith(t, h, dana, "support", "Refund policy", "Refunds within 30 days.")
	share(t, h, dana, page.ID.String(), "agent:digest", domain.PermissionRead)
	share(t, h, dana, page.ID.String(), "erin@acme.test", domain.PermissionWrite)

	answering := func(actor domain.Actor) []string {
		t.Helper()
		grants, err := h.sharing.ListAccess(context.Background(), actor, page.ID.String())
		if err != nil {
			t.Fatalf("list access: %v", err)
		}
		var names []string
		for _, g := range grants {
			if g.Principal.Agent {
				for _, n := range g.Principal.Responsible {
					names = append(names, n.Name)
				}
				return names
			}
		}
		t.Fatal("the agent is not in the access list")
		return nil
	}
	// Dana answers for it, and has never shared with Gus.
	if got := answering(dana); !slices.Equal(got, []string{"dana@acme.test"}) {
		t.Errorf("Dana is told %v answer for it", got)
	}
	// Erin edits the page and knows Dana, who shared it with her; Gus she
	// has never met, so his name is not hers to learn here.
	if got := answering(erin); !slices.Equal(got, []string{"dana@acme.test"}) {
		t.Errorf("Erin is told %v answer for it", got)
	}
	// Once Gus has shared something with her, she could name him anyway.
	gusPage := createWith(t, h, actorFor(t, h, "gus@acme.test"), "support", "Gus notes", "Notes.")
	share(t, h, actorFor(t, h, "gus@acme.test"), gusPage.ID.String(), "erin@acme.test", domain.PermissionRead)
	if got := answering(erin); !slices.Equal(got, []string{"dana@acme.test", "gus@acme.test"}) {
		t.Errorf("Erin, who knows both, is told %v answer for it", got)
	}
}
