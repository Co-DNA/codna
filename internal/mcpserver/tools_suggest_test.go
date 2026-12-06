package mcpserver_test

import (
	"strings"
	"testing"
)

// The loop as an agent drives it: find candidates, propose one, and -- when
// the person says yes -- accept it, after which the link is in the document.
func TestAnAgentProposesALinkAndThePersonAccepts(t *testing.T) {
	h := setup(t)
	session := h.connect(t, "dana", "dana@codna.test")

	for _, d := range []struct{ title, content string }{
		{"Deploy", "# Deploy\n\nSteps.\n"},
		{"Rollback", "# Rollback\n\nUndo.\n"},
	} {
		text, isErr := call(t, session, "create_document", map[string]any{
			"space": "wiki", "path": "ops", "title": d.title, "content": d.content, "tags": "runbook",
		})
		if isErr {
			t.Fatalf("create %s: %s", d.title, text)
		}
	}

	var related struct {
		Candidates []struct {
			Address string `json:"address"`
		} `json:"candidates"`
	}
	structured(t, session, "related_documents", map[string]any{"document": "wiki:ops/deploy"}, &related)
	if len(related.Candidates) == 0 || related.Candidates[0].Address != "wiki:ops/rollback" {
		t.Fatalf("candidates = %+v, want the runbook sharing a tag", related.Candidates)
	}

	var proposed struct {
		SuggestionID string `json:"suggestion_id"`
	}
	structured(t, session, "propose_link", map[string]any{
		"from": "wiki:ops/deploy", "to": "wiki:ops/rollback",
		"rationale": "a failed deploy is the usual reason to roll back",
	}, &proposed)

	// Nothing has changed yet: proposing is not deciding.
	before, _ := call(t, session, "get_document", map[string]any{"document": "wiki:ops/deploy"})
	if strings.Contains(before, "rollback.md") {
		t.Fatal("proposing a link edited the document")
	}

	// It shows up where the person looks for what is waiting on them.
	var pending struct {
		LinkSuggestions []struct {
			SuggestionID string `json:"suggestion_id"`
			Rationale    string `json:"rationale"`
		} `json:"link_suggestions"`
	}
	structured(t, session, "pending_decisions", map[string]any{}, &pending)
	if len(pending.LinkSuggestions) != 1 || pending.LinkSuggestions[0].SuggestionID != proposed.SuggestionID {
		t.Fatalf("link_suggestions = %+v", pending.LinkSuggestions)
	}
	if pending.LinkSuggestions[0].Rationale == "" {
		t.Error("the rationale did not reach the person deciding")
	}

	text, isErr := call(t, session, "decide_link_suggestion", map[string]any{
		"suggestion_id": proposed.SuggestionID, "accept": true,
	})
	if isErr {
		t.Fatalf("accept: %s", text)
	}

	after, _ := call(t, session, "get_document", map[string]any{"document": "wiki:ops/deploy"})
	if !strings.Contains(after, "- [Rollback](./rollback.md)") {
		t.Errorf("the accepted link is not in the document:\n%s", after)
	}
}

func TestARejectedLinkComesBackAsRejected(t *testing.T) {
	h := setup(t)
	dana := h.connect(t, "dana", "dana@codna.test")

	for _, title := range []string{"Deploy", "Team Lunch"} {
		if text, isErr := call(t, dana, "create_document", map[string]any{
			"space": "wiki", "path": "ops", "title": title, "content": "# " + title + "\n",
		}); isErr {
			t.Fatalf("create: %s", text)
		}
	}

	var proposed struct {
		SuggestionID string `json:"suggestion_id"`
	}
	structured(t, dana, "propose_link", map[string]any{
		"from": "wiki:ops/deploy", "to": "wiki:ops/team-lunch", "rationale": "both in ops",
	}, &proposed)
	if text, isErr := call(t, dana, "decide_link_suggestion", map[string]any{
		"suggestion_id": proposed.SuggestionID, "accept": false,
	}); isErr {
		t.Fatalf("reject: %s", text)
	}

	// An agent retrying a rejected link is told so, in words it can act on.
	text, isErr := call(t, dana, "propose_link", map[string]any{
		"from": "wiki:ops/deploy", "to": "wiki:ops/team-lunch", "rationale": "really, both in ops",
	})
	if !isErr {
		t.Fatal("a rejected link was proposed again")
	}
	if !strings.Contains(text, "rejected") {
		t.Errorf("the refusal does not say it was rejected: %q", text)
	}
	if strings.HasSuffix(strings.TrimSpace(text), ": conflict") {
		t.Errorf("the error sentinel leaked into the tool result: %q", text)
	}
}
