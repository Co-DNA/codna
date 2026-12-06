package mcpserver_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/chat"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/markdown"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
	"github.com/Co-DNA/codna/internal/suggest"
)

// A proposal the keeper holds is listed to its person alone, among what
// waits on them, and they send it on over MCP: then the page's editor has an
// ordinary suggestion.
func TestAHeldProposalIsItsPersonsToSendOnOverMCP(t *testing.T) {
	h := setup(t)
	h.mcp.SetAsking(chat.New(st, h.models, h.mcp, chat.WithDocuments(h.docs), chat.WithSuggestions(suggest.New(st, h.docs))))
	dana := h.connect(t, "sub-dana", "dana@acme.test")
	ben := h.connect(t, "sub-ben", "ben@acme.test")
	danaActor, benActor := actorFor(t, h, "dana@acme.test"), actorFor(t, h, "ben@acme.test")

	page := createWith(t, h, benActor, "billing", "Refunds", "How refunds work.\n\n## Policy\n\nIn full within 30 days.\n")
	share(t, h, benActor, page.ID.String(), "dana@acme.test", domain.PermissionRead)

	// What a night of the keeper leaves: a proposal held for Dana.
	edits := []markdown.Edit{{Op: markdown.OpAppend, Section: "Policy", Text: "\nPro rata after 30 days.\n"}}
	after, _, err := markdown.ApplyEdits(page.Content, edits)
	if err != nil {
		t.Fatal(err)
	}
	blob, _ := json.Marshal(edits)
	hash := sha256.Sum256(blob)
	held, err := st.CreateKeeperProposal(context.Background(), sqlcgen.CreateKeeperProposalParams{
		ID: domain.NewID(), PersonID: danaActor.ID, DocumentID: page.ID, BaseVersion: page.Version,
		Edits: blob, EditsHash: hash[:], Reason: "From Billing sync (raw:2026/11/billing-sync): pro rata refunds were decided.",
		Diff: document.UnifiedDiff(page.Content, after),
	})
	if err != nil {
		t.Fatal(err)
	}

	var waiting struct {
		Proposals []struct {
			ProposalID string `json:"proposal_id"`
			Page       string `json:"page"`
			Reason     string `json:"reason"`
			Diff       string `json:"diff"`
			CanApply   bool   `json:"can_apply"`
		} `json:"proposals"`
		EditSuggestions []struct {
			SuggestionID string `json:"suggestion_id"`
			Reason       string `json:"reason"`
		} `json:"edit_suggestions"`
	}
	structured(t, dana, "pending_decisions", nil, &waiting)
	if len(waiting.Proposals) != 1 || waiting.Proposals[0].ProposalID != held.ID.String() || waiting.Proposals[0].Page != page.Address.String() ||
		waiting.Proposals[0].CanApply || !strings.Contains(waiting.Proposals[0].Diff, "+Pro rata after 30 days.") {
		t.Fatalf("dana's pending_decisions = %+v", waiting)
	}

	// Ben edits the page, and sees nothing of it yet; nor may he settle it.
	structured(t, ben, "pending_decisions", nil, &waiting)
	if len(waiting.Proposals) != 0 || len(waiting.EditSuggestions) != 0 {
		t.Fatalf("ben was shown a held proposal: %+v", waiting)
	}
	if out, isErr := call(t, ben, "decide_proposal", map[string]any{"proposal_id": held.ID.String(), "decision": "send"}); !isErr {
		t.Errorf("ben settled dana's proposal: %q", out)
	}

	// Dana cannot edit the page: apply is refused, send goes to Ben.
	if out, isErr := call(t, dana, "decide_proposal", map[string]any{"proposal_id": held.ID.String(), "decision": "apply"}); !isErr || !strings.Contains(out, "send") {
		t.Errorf("apply on a page dana cannot edit: %v %q", isErr, out)
	}
	var sent struct {
		Decision     string `json:"decision"`
		SuggestionID string `json:"suggestion_id"`
	}
	structured(t, dana, "decide_proposal", map[string]any{"proposal_id": held.ID.String(), "decision": "send"}, &sent)
	if sent.Decision != "send" || sent.SuggestionID == "" {
		t.Fatalf("send = %+v", sent)
	}
	structured(t, ben, "pending_decisions", nil, &waiting)
	if len(waiting.EditSuggestions) != 1 || waiting.EditSuggestions[0].SuggestionID != sent.SuggestionID ||
		!strings.HasPrefix(waiting.EditSuggestions[0].Reason, "From Billing sync") {
		t.Fatalf("ben's pending_decisions after dana sent it: %+v", waiting)
	}
	structured(t, dana, "pending_decisions", nil, &waiting)
	if len(waiting.Proposals) != 0 {
		t.Errorf("the proposal is still held after it was sent: %+v", waiting.Proposals)
	}

	// An agent account and a run nobody watches have no such tool.
	newAgent(t, h, "bot", "svc-bot", "dana@acme.test")
	if out, isErr := call(t, h.connectAgent(t, "svc-bot"), "decide_proposal", map[string]any{"proposal_id": held.ID.String(), "decision": "drop"}); !isErr {
		t.Errorf("an agent settled a proposal: %q", out)
	}
	if out, isErr := call(t, h.connectUnattended(t, "sub-dana", "dana@acme.test"), "decide_proposal", map[string]any{"proposal_id": held.ID.String(), "decision": "drop"}); !isErr {
		t.Errorf("an unattended run settled a proposal: %q", out)
	}
}
