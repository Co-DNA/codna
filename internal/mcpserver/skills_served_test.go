package mcpserver_test

import (
	"context"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
)

// Skills served as resources and prompts (docs/adr/0059): each caller is
// given the skills it can read, as skill://<name> and as the prompt <name>,
// made from the page when asked for; drafts, pages beneath skills/ and
// skills nobody shared with the caller are not there; a skill served counts
// as reading its page.
func TestSkillsAreServedAsResourcesAndPrompts(t *testing.T) {
	h := setup(t)
	ctx := context.Background()
	dana := h.connect(t, "sub-dana", "dana@acme.test")
	danaActor := actorFor(t, h, "dana@acme.test")
	erin := h.connect(t, "sub-erin", "erin@acme.test")
	newAgent(t, h, "bot", "svc-bot", "dana@acme.test")

	proposal := createSkill(t, h, danaActor, document.CreateInput{
		Title: "Write a proposal", Content: "# Write a proposal\n\nUse when a customer asks for an offer.\n\n1. Read the brief.\n",
	})
	createSkill(t, h, danaActor, document.CreateInput{Title: "Half done", Content: "# Half done\n\nNot yet.\n", Status: domain.StatusDraft})
	if _, err := h.docs.Create(ctx, danaActor, document.CreateInput{
		Space: domain.SpaceWiki, Path: "skills/templates", Title: "Offer template", Content: "# Offer template\n",
	}); err != nil {
		t.Fatal(err)
	}
	share(t, h, danaActor, proposal.ID.String(), "agent:bot", domain.PermissionRead)
	agent := h.connectAgent(t, "svc-bot")

	if caps := dana.InitializeResult().Capabilities; caps.Resources == nil || caps.Prompts == nil {
		t.Fatalf("the server does not say it has resources and prompts: %+v", caps)
	}

	res, err := dana.ListResources(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	// What is served is the caller's own, and says so: the field is required
	// on the wire, and a client that checks refuses a result without it.
	if res.CacheScope != "private" {
		t.Errorf("resources/list cacheScope = %q, want private", res.CacheScope)
	}
	if tmpl, err := dana.ListResourceTemplates(ctx, nil); err != nil || tmpl.CacheScope != "private" {
		t.Errorf("resources/templates/list cacheScope = %+v, %v", tmpl, err)
	}
	if tools, err := dana.ListTools(ctx, nil); err != nil || tools.CacheScope != "private" {
		t.Errorf("tools/list cacheScope = %q, %v", tools.CacheScope, err)
	}
	if len(res.Resources) != 1 || res.Resources[0].URI != "skill://write-a-proposal" || res.Resources[0].Description != "Use when a customer asks for an offer." {
		t.Fatalf("resources = %+v", res.Resources)
	}
	read, err := dana.ReadResource(ctx, &mcp.ReadResourceParams{URI: "skill://write-a-proposal"})
	if err != nil {
		t.Fatal(err)
	}
	if read.CacheScope != "private" {
		t.Errorf("resources/read cacheScope = %q, want private", read.CacheScope)
	}
	text := read.Contents[0].Text
	if !strings.HasPrefix(text, "---\n") || !strings.Contains(text, "name: write-a-proposal") || !strings.Contains(text, "1. Read the brief.") {
		t.Fatalf("SKILL.md =\n%s", text)
	}
	for _, uri := range []string{"skill://half-done", "skill://templates/offer-template", "skill://nothing", "wiki:skills/write-a-proposal"} {
		if _, err := dana.ReadResource(ctx, &mcp.ReadResourceParams{URI: uri}); err == nil {
			t.Fatalf("%s was served", uri)
		}
	}

	prompts, err := dana.ListPrompts(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if prompts.CacheScope != "private" {
		t.Errorf("prompts/list cacheScope = %q, want private", prompts.CacheScope)
	}
	if len(prompts.Prompts) != 1 || prompts.Prompts[0].Name != "write-a-proposal" || prompts.Prompts[0].Arguments[0].Name != "task" {
		t.Fatalf("prompts = %+v", prompts.Prompts)
	}
	got, err := dana.GetPrompt(ctx, &mcp.GetPromptParams{Name: "write-a-proposal", Arguments: map[string]string{"task": "an offer for Lantern"}})
	if err != nil {
		t.Fatal(err)
	}
	msg := got.Messages[0].Content.(*mcp.TextContent).Text
	if !strings.Contains(msg, "The task: an offer for Lantern") || !strings.Contains(msg, "1. Read the brief.") || !strings.Contains(msg, "wiki:skills/write-a-proposal") {
		t.Fatalf("prompt =\n%s", msg)
	}

	// Erin was given no skill; the agent was given one.
	if res, err := erin.ListResources(ctx, nil); err != nil || len(res.Resources) != 0 {
		t.Fatalf("erin's resources = %+v, %v", res, err)
	}
	if _, err := erin.GetPrompt(ctx, &mcp.GetPromptParams{Name: "write-a-proposal"}); err == nil {
		t.Fatal("erin got a skill nobody shared with her")
	}
	if res, err := agent.ListPrompts(ctx, nil); err != nil || len(res.Prompts) != 1 {
		t.Fatalf("the agent's prompts = %+v, %v", res, err)
	}

	// Dana's two uses of the skill are counted as reads of its page.
	var reads int
	if err := st.Pool().QueryRow(ctx, "SELECT coalesce(sum(count), 0) FROM document_reads WHERE document_id = $1", proposal.ID).Scan(&reads); err != nil || reads != 2 {
		t.Fatalf("reads of the skill = %d (%v), want 2", reads, err)
	}
}
