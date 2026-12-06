package mcpserver

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Co-DNA/codna/internal/chat"
	"github.com/Co-DNA/codna/internal/domain"
)

// The keeper's proposals (docs/adr/0063): changes it proposed to wiki pages
// from the person's own raw pages, held for them. Nobody else sees one until
// the person sends it on. pending_decisions lists them with what waits on
// the person, and decide_proposal settles one.

type proposalOut struct {
	ProposalID string `json:"proposal_id" jsonschema:"Pass to decide_proposal"`
	Page       string `json:"page" jsonschema:"The wiki page it would change"`
	Title      string `json:"title"`
	From       string `json:"from,omitempty" jsonschema:"The raw page it came from; absent when that page is gone"`
	Reason     string `json:"reason"`
	Diff       string `json:"diff" jsonschema:"What it would change, as a unified diff of the page when it was proposed"`
	Problem    string `json:"problem,omitempty" jsonschema:"Why it no longer applies to the page as it is now; then it can only be dropped"`
	CanApply   bool   `json:"can_apply" jsonschema:"Whether this person can edit the page, and so apply it themselves"`
	Resolution string `json:"how_to_resolve"`
}

// heldProposals lists what the keeper holds for the actor, or nothing for
// anyone who has no keeper: an agent account, a run nobody watches.
func (s *Server) heldProposals(ctx context.Context, actor domain.Actor) ([]proposalOut, []string) {
	out := []proposalOut{}
	if s.asking == nil || actor.Kind != domain.KindPerson || actor.Unattended {
		return out, nil
	}
	held, err := s.asking.Proposals(ctx, actor, 50)
	if err != nil {
		s.log.Warn("mcp held proposals", "actor", actor.Email, "error", err)
		return out, nil
	}
	var lines []string
	for _, p := range held {
		how := "decide_proposal with send, to suggest it to the page's editors in their name, or drop"
		if p.CanApply {
			how = "decide_proposal with apply, to change the page now, send, to leave it to the page's other editors, or drop"
		}
		if p.Problem != "" {
			how = "decide_proposal with drop: " + p.Problem
		}
		out = append(out, proposalOut{
			ProposalID: p.ID.String(), Page: p.Document.Address, Title: p.Document.Title, From: p.Source.Address,
			Reason: p.Reason, Diff: p.Diff, Problem: p.Problem, CanApply: p.CanApply, Resolution: how,
		})
		lines = append(lines, fmt.Sprintf("  the keeper proposes a change to %s: %s", p.Document.Address, p.Reason))
	}
	return out, lines
}

type decideProposalIn struct {
	ProposalID string `json:"proposal_id" jsonschema:"From pending_decisions"`
	Decision   string `json:"decision" jsonschema:"send: suggest it to the page's editors, in this person's name. apply: change the page now, when this person can edit it. drop: withdraw it; the same change is not proposed again."`
}

type decideProposalOut struct {
	Decision     string `json:"decision"`
	Page         string `json:"page,omitempty"`
	SuggestionID string `json:"suggestion_id,omitempty" jsonschema:"The suggestion sending it made, which the page's editors now decide"`
	Version      int32  `json:"version,omitempty" jsonschema:"The page's version after applying it"`
}

func (s *Server) addDecideProposal() {
	addTool(s, &mcp.Tool{
		Name:  "decide_proposal",
		Title: "Send on, apply or drop a proposal the keeper made",
		Description: "Settle a change the keeper proposed from this person's own raw pages (a transcript, a " +
			"note of a work session), which only they can see until they decide. Show the person the diff " +
			"and the reason first, and decide only what they said: the proposal is drawn from their private " +
			"material, and send puts it before the page's editors. send makes it an ordinary suggestion " +
			"in their name; apply changes the page now, when they can edit it; drop withdraws it for good.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptrTrue()},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in decideProposalIn) (*mcp.CallToolResult, decideProposalOut, error) {
		actor, err := actorFrom(req)
		if err != nil {
			res, _ := toolError("%v", err)
			return res, decideProposalOut{}, nil
		}
		if s.asking == nil {
			res, _ := toolError("This CoDNA has no keeper.")
			return res, decideProposalOut{}, nil
		}
		id, err := uuid.Parse(in.ProposalID)
		if err != nil {
			res, _ := toolError("%q is not a proposal id. Use pending_decisions to find it.", in.ProposalID)
			return res, decideProposalOut{}, nil
		}
		switch in.Decision {
		case chat.ProposalSend, chat.ProposalApply, chat.ProposalDrop:
		default:
			res, _ := toolError("decision is send, apply or drop.")
			return res, decideProposalOut{}, nil
		}
		got, err := s.asking.DecideProposal(ctx, actor, id, in.Decision)
		if err != nil {
			res, _ := toolError("%s", describeError("settle the proposal", err))
			return res, decideProposalOut{}, nil
		}
		out := decideProposalOut{Decision: got.Decision, Page: got.Document.Address, Version: got.Version}
		said := "Dropped: it is withdrawn, and the same change is not proposed again."
		switch got.Decision {
		case chat.ProposalSend:
			out.SuggestionID = got.Suggestion.String()
			said = fmt.Sprintf("Sent on: %s's editors now have it as a suggestion in this person's name (%s).", got.Document.Address, out.SuggestionID)
		case chat.ProposalApply:
			said = fmt.Sprintf("Applied: %s is now v%d.", got.Document.Address, got.Version)
		}
		return &mcp.CallToolResult{Content: text("%s", said)}, out, nil
	})
}
