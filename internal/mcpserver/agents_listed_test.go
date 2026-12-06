package mcpserver_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/chat"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/people"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// What the instructions add for the agents a person may ask, as the code of
// 2026-11-18 wrote them for the same data: taken from a run of that code, so a
// change to how the list is made shows here as a change in what every AI
// tool is told.
const (
	twoAgentsListed = "\n" +
		"\n" +
		"Agents you may ask with ask_agent, when a question is theirs; each answers from pages this person may not open:\n" +
		"  - admin-helper (Admin helper): Knows the admin panel: partners, offers and fields. Ask it how to do things there.\n" +
		"  - payroll (Payroll helper): Answers questions on pay dates, payslips and tax forms."

	cappedAgentsListed = "\n" +
		"\n" +
		"Agents you may ask with ask_agent, when a question is theirs; each answers from pages this person may not open:\n" +
		"  - agent-01 (Agent 01): Agent number 1 knows its own corner.\n" +
		"  - agent-02 (Agent 02): Agent number 2 knows its own corner.\n" +
		"  - agent-03 (Agent 03): Agent number 3 knows its own corner.\n" +
		"  - agent-04 (Agent 04): Agent number 4 knows its own corner.\n" +
		"  - agent-05 (Agent 05): Agent number 5 knows its own corner.\n" +
		"  - agent-06 (Agent 06): Agent number 6 knows its own corner.\n" +
		"  - agent-07 (Agent 07): Agent number 7 knows its own corner.\n" +
		"  - agent-08 (Agent 08): Agent number 8 knows its own corner.\n" +
		"  - agent-09 (Agent 09): Agent number 9 knows its own corner.\n" +
		"  - agent-10 (Agent 10): Agent number 10 knows its own corner.\n" +
		"  - agent-11 (Agent 11): Agent number 11 knows its own corner.\n" +
		"  - agent-12 (Agent 12): Agent number 12 knows its own corner.\n" +
		"  - agent-13 (Agent 13): Agent number 13 knows its own corner.\n" +
		"  - agent-14 (Agent 14): Agent number 14 knows its own corner.\n" +
		"  - agent-15 (Agent 15): Agent number 15 knows its own corner.\n" +
		"  - agent-16 (Agent 16): Agent number 16 knows its own corner.\n" +
		"  - agent-17 (Agent 17): Agent number 17 knows its own corner.\n" +
		"  - agent-18 (Agent 18): Agent number 18 knows its own corner.\n" +
		"  - agent-19 (Agent 19): Agent number 19 knows its own corner.\n" +
		"  - agent-20 (Agent 20): Agent number 20 knows its own corner.\n" +
		"  - and 2 more"
)

// The agents a person may ask (docs/adr/0051) end the instructions every AI
// tool reads when it connects: by name, each with its slug and the first
// paragraph of its instructions, at most chat.MaxListedAgents and the rest
// counted. Someone who may ask none is told nothing about agents.
func TestTheInstructionsNameTheAgentsThePersonMayAsk(t *testing.T) {
	h := setup(t)
	h.mcp.SetAsking(chat.New(st, h.models, h.mcp, chat.WithDocuments(h.docs)))
	h.connect(t, "sub-dana", "dana@acme.test")
	h.connect(t, "sub-erin", "erin@acme.test")
	h.connect(t, "sub-gus", "gus@acme.test")
	dana := actorFor(t, h, "dana@acme.test")
	gus := actorFor(t, h, "gus@acme.test")
	mgmt := domain.Management(domain.AuthCLI, uuid.Nil)
	sonnet := "anthropic/claude-sonnet-5-5"
	askable := func(slug, name, instructions string, askers ...uuid.UUID) {
		a, err := people.New(st, people.WithAgentIssuer(h.idp.Issuer())).CreateAgent(context.Background(), mgmt,
			people.AgentInput{Slug: slug, Name: name, Subject: "svc-" + slug, Responsible: []string{"dana@acme.test"}})
		if err != nil {
			t.Fatal(err)
		}
		page := createWith(t, h, dana, "agents", name+" instructions", instructions)
		if err := st.SetAgentAsking(context.Background(), sqlcgen.SetAgentAskingParams{AgentID: a.ID, InstructionsID: &page.ID, Model: &sonnet}); err != nil {
			t.Fatal(err)
		}
		for _, who := range askers {
			if _, err := st.AddAgentAsker(context.Background(), sqlcgen.AddAgentAskerParams{AgentID: a.ID, PrincipalType: "user", PrincipalID: who}); err != nil {
				t.Fatal(err)
			}
		}
	}
	askable("payroll", "Payroll helper", "Answers questions on pay dates, payslips and tax forms.\n\nNever say what anyone earns.", dana.ID)
	askable("admin-helper", "Admin helper", "Knows the admin panel: partners, offers and fields. Ask it how to do things there.\n\nAnswer briefly.", dana.ID)
	for i := 22; i >= 1; i-- {
		askable(fmt.Sprintf("agent-%02d", i), fmt.Sprintf("Agent %02d", i), fmt.Sprintf("Agent number %d knows its own corner.\n\nMore.", i), gus.ID)
	}
	// What is particular to each connection comes last (docs/adr/0061), and
	// differs from one person to the next: the lists are compared before it.
	told := func(who string) string {
		all := h.connect(t, "sub-"+who, who+"@acme.test").InitializeResult().Instructions
		before, _, _ := strings.Cut(all, "\n\nThis connection, as of when you connected: ")
		return before
	}
	none, two, capped := told("erin"), told("dana"), told("gus")

	if strings.Contains(none, "Agents you may ask") || strings.Contains(none, "ask_agent") {
		t.Errorf("someone who may ask no agent was told of agents:\n%s", none)
	}
	// The list is added after the rest and changes nothing before it.
	if two != none+twoAgentsListed {
		t.Errorf("for two agents the instructions end\n%q\nwant\n%q", strings.TrimPrefix(two, none), twoAgentsListed)
	}
	if capped != none+cappedAgentsListed {
		t.Errorf("past the cap the instructions end\n%q\nwant\n%q", strings.TrimPrefix(capped, none), cappedAgentsListed)
	}
	if n := strings.Count(capped, "\n  - agent-"); n != chat.MaxListedAgents {
		t.Errorf("%d agents named, want chat.MaxListedAgents (%d)", n, chat.MaxListedAgents)
	}
	if want := fmt.Sprintf("\n  - and %d more", 22-chat.MaxListedAgents); !strings.HasSuffix(capped, want) {
		t.Errorf("past the cap the list does not end %q", want)
	}
}
