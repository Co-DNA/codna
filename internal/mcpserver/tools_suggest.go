package mcpserver

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Co-DNA/codna/internal/suggest"
)

// Linking is the agent's job to propose and the person's to decide. These
// tools are the proposing half; decide_link_suggestion is the deciding half,
// used only when the person has said yes or no.

type relatedIn struct {
	Document string `json:"document" jsonschema:"Address or id of the document to find links for"`
	Limit    int    `json:"limit,omitempty" jsonschema:"Maximum candidates, default 10"`
}

type relatedOut struct {
	Candidates []relatedCandidate `json:"candidates"`
}

type relatedCandidate struct {
	Address     string   `json:"address"`
	Title       string   `json:"title"`
	Tags        []string `json:"tags"`
	SharedTags  int      `json:"shared_tags"`
	CoCitations int      `json:"co_citations" jsonschema:"How many documents link to both. The stronger signal."`
}

func (s *Server) addRelatedDocuments() {
	addTool(s, &mcp.Tool{
		Name:  "related_documents",
		Title: "Documents worth linking from this one",
		Description: "Suggest documents that probably belong linked from this one, by shared tags " +
			"and by co-citation -- documents other pages already cite alongside it. Read the " +
			"candidates before proposing any: shared tags alone are weak evidence, and a link " +
			"is only worth proposing if a reader of this document would actually want to follow " +
			"it. Documents already linked, and pairs already proposed or rejected, are left out.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in relatedIn) (*mcp.CallToolResult, relatedOut, error) {
		actor, err := actorFrom(req)
		if err != nil {
			res, _ := toolError("%v", err)
			return res, relatedOut{}, nil
		}
		candidates, err := s.cfg.Suggest.Candidates(ctx, actor, in.Document, int32(in.Limit))
		if err != nil {
			res, _ := toolError("%s", describeError("find related documents", err))
			return res, relatedOut{}, nil
		}

		out := relatedOut{Candidates: make([]relatedCandidate, 0, len(candidates))}
		var lines []string
		for _, c := range candidates {
			out.Candidates = append(out.Candidates, relatedCandidate{
				Address: c.Address.String(), Title: c.Title, Tags: emptyIfNil(c.Tags),
				SharedTags: c.SharedTags, CoCitations: c.CoCitations,
			})
			lines = append(lines, fmt.Sprintf("  %s — %s", c.Address, why(c)))
		}
		if len(lines) == 0 {
			return &mcp.CallToolResult{Content: text("No related documents found.")}, out, nil
		}
		return &mcp.CallToolResult{
			Content: text("%d candidate(s):\n%s", len(lines), strings.Join(lines, "\n")),
		}, out, nil
	})
}

func why(c suggest.Candidate) string {
	var parts []string
	if c.CoCitations > 0 {
		parts = append(parts, fmt.Sprintf("cited alongside it by %d document(s)", c.CoCitations))
	}
	if c.SharedTags > 0 {
		parts = append(parts, fmt.Sprintf("%d shared tag(s)", c.SharedTags))
	}
	return strings.Join(parts, ", ")
}

type proposeLinkIn struct {
	From      string `json:"from" jsonschema:"The document the link would be added to"`
	To        string `json:"to" jsonschema:"The document it would point at"`
	Rationale string `json:"rationale" jsonschema:"Why a reader of 'from' would want to follow it. Shown to the person deciding."`
}

type proposeLinkOut struct {
	SuggestionID string `json:"suggestion_id"`
}

func (s *Server) addProposeLink() {
	addTool(s, &mcp.Tool{
		Name:  "propose_link",
		Title: "Suggest a link, for a person to decide",
		Description: "Propose adding a link from one document to another. Nothing changes yet: " +
			"the proposal waits for whoever can edit the source to accept or reject it, and " +
			"accepting adds an ordinary markdown link to the document. Use this rather than " +
			"editing a link in yourself when the document is not one you were asked to change. " +
			"Give a rationale a person can judge in one read. A rejected link is never proposed " +
			"again, so do not retry one that comes back as rejected.",
		Annotations: &mcp.ToolAnnotations{IdempotentHint: false},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in proposeLinkIn) (*mcp.CallToolResult, proposeLinkOut, error) {
		actor, err := actorFrom(req)
		if err != nil {
			res, _ := toolError("%v", err)
			return res, proposeLinkOut{}, nil
		}
		sg, err := s.cfg.Suggest.Propose(ctx, actor, in.From, in.To, in.Rationale)
		if err != nil {
			res, _ := toolError("%s", describeError("propose this link", err))
			return res, proposeLinkOut{}, nil
		}
		return &mcp.CallToolResult{
			Content: text("Proposed: %s → %s. It waits for someone who can edit %s to decide.",
				sg.Source.Address, sg.Target.Title, sg.Source.Address),
		}, proposeLinkOut{SuggestionID: sg.ID.String()}, nil
	})
}

type decideSuggestionIn struct {
	SuggestionID string `json:"suggestion_id" jsonschema:"From pending_decisions"`
	Accept       bool   `json:"accept" jsonschema:"true adds the link to the document; false rejects it for good"`
}

type decideSuggestionOut struct {
	Status string `json:"status"`
}

func (s *Server) addDecideLinkSuggestion() {
	addTool(s, &mcp.Tool{
		Name:  "decide_link_suggestion",
		Title: "Accept or reject a proposed link",
		Description: "Record the person's decision on a proposed link. Only call this when they " +
			"have said yes or no -- proposing is your job, deciding is theirs. Accepting adds the " +
			"link under a Related heading in the source document, as an ordinary edit with its " +
			"own revision. Rejecting is permanent: the same link will not be proposed again.",
		Annotations: &mcp.ToolAnnotations{IdempotentHint: false},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in decideSuggestionIn) (*mcp.CallToolResult, decideSuggestionOut, error) {
		actor, err := actorFrom(req)
		if err != nil {
			res, _ := toolError("%v", err)
			return res, decideSuggestionOut{}, nil
		}
		id, err := uuid.Parse(strings.TrimSpace(in.SuggestionID))
		if err != nil {
			res, _ := toolError("%q is not a suggestion id. Use pending_decisions to find it.", in.SuggestionID)
			return res, decideSuggestionOut{}, nil
		}

		decide, verb := s.cfg.Suggest.Reject, "reject"
		if in.Accept {
			decide, verb = s.cfg.Suggest.Accept, "accept"
		}
		sg, err := decide(ctx, actor, id)
		if err != nil {
			res, _ := toolError("%s", describeError(verb+" this link", err))
			return res, decideSuggestionOut{}, nil
		}

		msg := fmt.Sprintf("Rejected; %s → %s will not be proposed again.", sg.Source.Address, sg.Target.Title)
		if in.Accept {
			msg = fmt.Sprintf("Linked %s → %s.", sg.Source.Address, sg.Target.Title)
		}
		return &mcp.CallToolResult{Content: text("%s", msg)}, decideSuggestionOut{Status: sg.Status}, nil
	})
}
