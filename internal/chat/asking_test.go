package chat_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/chat"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/people"
	"github.com/Co-DNA/codna/internal/sharing"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

/* ------------------------------------- an agent people may ask (0051) -- */

// An agent account is set up by its responsible people and asked by those
// they share asking with: it runs on its own model and instructions, reads
// only, sees the question and nothing else, and the asker pays.
func TestAnAgentIsAskedByThePeopleItIsSharedWith(t *testing.T) {
	h := setup(t)
	_ = h.chat.SetDefaultBudget(ctx(), mgmt, 500)
	docs := document.New(st)
	c := chat.New(st, h.models, h.tools, chat.WithOrgName("Acme"), chat.WithDocuments(docs), chat.WithSharing(sharing.New(st)))
	levan, ben := person(t, "levan"), person(t, "ben")
	if _, err := people.New(st, people.WithAgentIssuer("https://id.codna.test")).CreateAgent(ctx(), mgmt, people.AgentInput{Slug: "admin-helper", Name: "Admin helper",
		Subject: "admin-helper-sub", Responsible: []string{"levan@codna.test"}}); err != nil {
		t.Fatal(err)
	}
	guide, err := docs.Create(ctx(), levan, document.CreateInput{Space: domain.SpaceWiki, Title: "Admin helper",
		Content: "Knows the admin panel: partners, offers and fields. Ask it how to do things there.\n\nAnswer briefly."})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := docs.Create(ctx(), h.ana, document.CreateInput{Space: domain.SpaceWiki, Path: "admin", Title: "Adding a partner", Content: "Partners, then New."}); err != nil {
		t.Fatal(err)
	}

	// Nobody may ask it until it is set up and shared.
	if _, err := c.Ask(ctx(), h.ana, "chat:1", "admin-helper", "How do I add a partner?", nil); !errors.Is(err, domain.ErrInvalid) ||
		!strings.Contains(err.Error(), "nobody has let you ask any") {
		t.Errorf("before it was shared: %v", err)
	}
	if _, err := c.SetAgentAsking(ctx(), ben, "admin-helper", ptr(guide.Address.String()), ptr(sonnet)); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("someone not responsible set it up: %v", err)
	}
	if _, err := c.SetAgentAsking(ctx(), levan, "admin-helper", ptr(guide.Address.String()), ptr("openai/gpt-9")); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("a model the chat cannot use: %v", err)
	}
	set, err := c.SetAgentAsking(ctx(), levan, "admin-helper", ptr(guide.Address.String()), ptr(sonnet))
	if err != nil || !set.Ready || set.About != "Knows the admin panel: partners, offers and fields. Ask it how to do things there." {
		t.Fatalf("set up: %+v, %v", set, err)
	}
	if set, err = c.ShareAsking(ctx(), levan, "admin-helper", "ana@codna.test"); err != nil || set.AskersCount != 1 || len(set.Askers) != 1 {
		t.Fatalf("shared: %+v, %v", set, err)
	}
	if _, err := c.ShareAsking(ctx(), levan, "admin-helper", "agent:admin-helper"); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("an agent given asking: %v", err)
	}
	told, _ := st.ListNotifications(ctx(), sqlcgen.ListNotificationsParams{RecipientID: h.ana.ID, RowLimit: 10})
	if len(told) != 1 || told[0].Type != chat.NotifyAskable {
		t.Errorf("ana was told %+v", told)
	}
	if got, _ := c.Askable(ctx(), h.ana); len(got) != 1 || got[0].Slug != "admin-helper" || !strings.HasPrefix(got[0].About, "Knows the admin panel") {
		t.Errorf("ana may ask %+v", got)
	}
	if got, _ := c.Askable(ctx(), ben); len(got) != 0 {
		t.Errorf("ben may ask %+v", got)
	}

	// The chat's page lists them too, for those who can send a message.
	if state, _ := c.State(ctx(), h.ana); len(state.Agents) != 1 || state.Agents[0].Name != "Admin helper" ||
		!strings.HasPrefix(state.Agents[0].About, "Knows the admin panel") || state.MoreAgents != 0 {
		t.Errorf("ana's chat lists %+v, %d more", state.Agents, state.MoreAgents)
	}
	if state, _ := c.State(ctx(), ben); state.Agents == nil || len(state.Agents) != 0 {
		t.Errorf("ben's chat lists %+v", state.Agents)
	}
	if _, err := c.SetBudget(ctx(), mgmt, "ana@codna.test", ptr[int64](0)); err != nil {
		t.Fatal(err)
	}
	if state, _ := c.State(ctx(), h.ana); state.Refusal == "" || len(state.Agents) != 0 {
		t.Errorf("with the chat off for ana, it lists %+v", state.Agents)
	}
	if _, err := c.SetBudget(ctx(), mgmt, "ana@codna.test", nil); err != nil {
		t.Fatal(err)
	}

	// Ana asks. It reads, may not write, and answers naming the page.
	h.prov.scripts = [][]string{
		callsTool("toolu_1", "get_document", `{"document":"wiki:admin/adding-a-partner"}`, 1000),
		callsTool("toolu_2", "edit_document", `{"document":"wiki:admin/adding-a-partner","edits":[{"op":"replace","old":"New","new":"Old"}]}`, 1000),
		says("Open Partners, then New. From Adding a partner (wiki:admin/adding-a-partner)."),
	}
	got, err := c.Ask(ctx(), h.ana, "chat:1", "admin-helper", "How do I add a partner?", nil)
	if err != nil || !strings.HasPrefix(got.Text, "Open Partners, then New.") || got.Agent != "Admin helper" || len(got.Pages) != 1 ||
		got.Pages[0].Title != "Adding a partner" {
		t.Fatalf("answered %+v, %v", got, err)
	}
	if calls := h.tools.list(); len(calls) != 1 || calls[0] != "get:wiki:admin/adding-a-partner" {
		t.Errorf("the agent's tools did %v", calls)
	}
	first := h.prov.sent[0]
	frame, _ := json.Marshal(first["system"])
	if !strings.Contains(string(frame), "Knows the admin panel") || strings.Contains(string(frame), "ana") {
		t.Errorf("the agent was told %s", frame)
	}
	var offered []string
	for _, tl := range first["tools"].([]any) {
		offered = append(offered, tl.(map[string]any)["name"].(string))
	}
	for _, name := range offered {
		if name != "search" && name != "get_document" {
			t.Errorf("the agent was offered %s", name)
		}
	}
	if state, _ := c.State(ctx(), h.ana); state.Budget.SpentMicros <= 0 {
		t.Errorf("ana did not pay: %+v", state.Budget)
	}

	// Its responsible people see the question and answer, never who asked.
	qs, err := c.AgentQuestions(ctx(), levan, "admin-helper")
	if raw, _ := json.Marshal(qs); err != nil || len(qs) != 1 || qs[0].Question != "How do I add a partner?" || strings.Contains(string(raw), "ana") {
		t.Errorf("questions %s, %v", raw, err)
	}
	if _, err := c.AgentQuestions(ctx(), h.ana, "admin-helper"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("an asker read the agent's questions: %v", err)
	}
	// Nor does the kept question point at what would say who asked.
	var linked int
	if err := st.Pool().QueryRow(ctx(), `SELECT count(*) FROM agent_asks WHERE exchange_id IS NOT NULL OR use_id IS NOT NULL`).Scan(&linked); err != nil || linked != 0 {
		t.Errorf("%d kept questions link to their exchange or use: %v", linked, err)
	}
	if set, _ = c.AgentAsking(ctx(), levan, "admin-helper"); set.Asks != 1 || set.AskedBy != 1 || set.SpentMicros <= 0 {
		t.Errorf("its month: %+v", set)
	}

	// The exchange continues where it began, and only there.
	h.prov.scripts = [][]string{says("For an agent partner, pick Agent first.")}
	if _, err := c.Ask(ctx(), h.ana, "chat:1", "admin-helper", "An agent partner.", ptr(uuid.MustParse(got.Exchange))); err != nil {
		t.Errorf("continued: %v", err)
	}
	if msgs := h.prov.lastMessages(); len(msgs) < 5 {
		t.Errorf("the continued exchange carried %d messages", len(msgs))
	}
	if _, err := c.Ask(ctx(), h.ana, "chat:2", "admin-helper", "And then?", ptr(uuid.MustParse(got.Exchange))); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("continued in another conversation: %v", err)
	}

	// Others may not ask; Everyone may once it is shared with them.
	if _, err := c.Ask(ctx(), ben, "chat:3", "admin-helper", "Hi", nil); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("ben asked: %v", err)
	}
	if _, err := c.ShareAsking(ctx(), levan, "admin-helper", "everyone"); err != nil {
		t.Fatal(err)
	}
	if got, _ := c.Askable(ctx(), ben); len(got) != 1 {
		t.Errorf("ben, once everyone may ask: %+v", got)
	}

	// Management caps its month; an agent asks no agent.
	if _, err := c.SetAgentCap(ctx(), levan, "admin-helper", ptr[int64](0)); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("a responsible person capped it: %v", err)
	}
	if set, err := c.SetAgentCap(ctx(), mgmt, "admin-helper", ptr[int64](0)); err != nil || set.Instructions != nil {
		t.Fatalf("capped: %+v, %v", set, err)
	}
	if _, err := c.Ask(ctx(), h.ana, "chat:1", "admin-helper", "One more?", nil); err == nil || !strings.Contains(err.Error(), "spent its month") {
		t.Errorf("past its cap: %v", err)
	}
	bot := levan
	bot.Kind = domain.KindAgent
	if _, err := c.Ask(ctx(), bot, "chat:1", "admin-helper", "Hi", nil); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("an agent asked: %v", err)
	}
}
