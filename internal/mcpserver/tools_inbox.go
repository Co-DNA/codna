package mcpserver

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Co-DNA/codna/internal/question"
)

type decisionOut struct {
	LinkID     string `json:"link_id"`
	InDocument string `json:"in_document"`
	PointsAt   string `json:"points_at"`
	WrittenAs  string `json:"written_as"`
	ShouldBe   string `json:"should_be,omitempty" jsonschema:"The corrected href, when the target still exists"`
	Problem    string `json:"problem" jsonschema:"moved or deleted"`
	Resolution string `json:"how_to_resolve"`
}

type suggestionOut struct {
	SuggestionID string `json:"suggestion_id" jsonschema:"Pass to decide_link_suggestion"`
	From         string `json:"from" jsonschema:"The document the link would be added to"`
	To           string `json:"to"`
	ToTitle      string `json:"to_title"`
	Rationale    string `json:"rationale,omitempty"`
}

type decisionsOut struct {
	Decisions []decisionOut `json:"decisions"`
	// LinkSuggestions are proposed links into documents this person can edit.
	// Both kinds live in one tool because both answer the same question --
	// what is waiting on me -- and an agent asked that should not have to
	// know there are two places to look.
	LinkSuggestions []suggestionOut `json:"link_suggestions"`
	// EditSuggestions are suggested changes to documents this person can
	// edit (docs/adr/0024).
	EditSuggestions []editSuggestionOut `json:"edit_suggestions"`
	// Questions are questions put to this person that wait for their
	// answer, which they give in the web pages (docs/adr/0045).
	Questions []questionOut `json:"questions"`
	// Comments are open threads with a comment that mentions this person
	// (docs/adr/0048).
	Comments []threadOut `json:"comments"`
	// Proposals are changes the keeper proposed from this person's own raw
	// pages, held for them alone (docs/adr/0063).
	Proposals []proposalOut `json:"proposals"`
}

func (s *Server) addPendingDecisions() {
	addTool(s, &mcp.Tool{
		Name:  "pending_decisions",
		Title: "What in my documents needs a decision",
		Description: "List what is waiting on this person's decision. Three kinds: links in their " +
			"documents that point at something which moved or was deleted (resolve with " +
			"update_link, keep_link to leave it as written -- a stale link still resolves to the " +
			"right document -- or drop_link); links someone proposed adding to a document they " +
			"can edit (resolve with decide_link_suggestion); and changes someone suggested to a " +
			"document they can edit, with the diff (resolve with decide_edit_suggestion). CoDNA " +
			"never rewrites a document on its own, so these wait for a person. Also questions put to " +
			"them (put_question), which they answer themselves in CoDNA's web pages: no tool answers. " +
			"And open comments that mention them (answer with comment). And changes the keeper " +
			"proposed from their own raw pages, which only they see until they decide " +
			"(decide_proposal). " +
			"Worth checking when asked what needs attention.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true},
	}, func(ctx context.Context, req *mcp.CallToolRequest, _ emptyIn) (*mcp.CallToolResult, decisionsOut, error) {
		actor, err := actorFrom(req)
		if err != nil {
			res, _ := toolError("%v", err)
			return res, decisionsOut{}, nil
		}

		pending, err := s.cfg.Notify.Pending(ctx, actor)
		if err != nil {
			s.log.Error("mcp pending decisions failed", "error", err)
			res, _ := toolError("Could not read pending decisions.")
			return res, decisionsOut{}, nil
		}

		out := decisionsOut{Decisions: make([]decisionOut, 0, len(pending))}
		var lines []string
		for _, d := range pending {
			problem, how := "moved", "update_link to point at its new address, keep_link to leave it as written, or drop_link"
			if d.TargetDeleted {
				problem = "deleted"
				how = "drop_link, or restore the document: anyone who could read it may, from its page in the web UI"
			}
			out.Decisions = append(out.Decisions, decisionOut{
				LinkID: d.LinkID.String(), InDocument: d.Source.Address.String(),
				PointsAt: d.Target.Address.String(), WrittenAs: d.Href,
				ShouldBe: d.SuggestedHref, Problem: problem, Resolution: how,
			})
			lines = append(lines, fmt.Sprintf("  %s links to %s (%s) — written as %s",
				d.Source.Address, d.Target.Title, problem, d.Href))
		}

		out.LinkSuggestions = []suggestionOut{}
		if s.cfg.Suggest != nil {
			suggestions, err := s.cfg.Suggest.Pending(ctx, actor, 50)
			if err != nil {
				s.log.Error("mcp pending suggestions failed", "error", err)
				res, _ := toolError("Could not read pending link suggestions.")
				return res, decisionsOut{}, nil
			}
			for _, sg := range suggestions {
				out.LinkSuggestions = append(out.LinkSuggestions, suggestionOut{
					SuggestionID: sg.ID.String(), From: sg.Source.Address.String(),
					To: sg.Target.Address.String(), ToTitle: sg.Target.Title,
					Rationale: sg.Rationale,
				})
				lines = append(lines, fmt.Sprintf("  proposed: link %s → %s", sg.Source.Address, sg.Target.Title))
			}
		}

		out.EditSuggestions = []editSuggestionOut{}
		if s.cfg.Suggest != nil {
			edits, err := s.cfg.Suggest.PendingEdits(ctx, actor, 50)
			if err != nil {
				s.log.Error("mcp pending edit suggestions failed", "error", err)
				res, _ := toolError("Could not read suggested changes.")
				return res, decisionsOut{}, nil
			}
			for _, sg := range edits {
				out.EditSuggestions = append(out.EditSuggestions, viewEditSuggestion(sg, true))
				lines = append(lines, "  suggested change: "+suggestionLine(sg))
			}
		}

		out.Questions = []questionOut{}
		if s.cfg.Questions != nil {
			waiting, err := s.cfg.Questions.List(ctx, actor, "for_me", question.Waiting, 50)
			if err != nil {
				s.log.Error("mcp pending questions failed", "error", err)
				res, _ := toolError("Could not read the questions put to you.")
				return res, decisionsOut{}, nil
			}
			for _, q := range waiting {
				out.Questions = append(out.Questions, s.viewQuestion(q))
				lines = append(lines, "  question: "+questionLine(q)+", answered at "+s.questionURL(q.ID))
			}
		}

		out.Comments = []threadOut{}
		if s.cfg.Comments != nil {
			mine, err := s.cfg.Comments.Mine(ctx, actor, true, 50)
			if err != nil {
				s.log.Error("mcp pending comments failed", "error", err)
				res, _ := toolError("Could not read the comments that mention you.")
				return res, decisionsOut{}, nil
			}
			for _, m := range mine {
				if m.Kind != "mention" {
					continue
				}
				v := viewThreadOut(m.Document, m.Thread, m.Kind)
				out.Comments = append(out.Comments, v)
				lines = append(lines, fmt.Sprintf("  comment: you are mentioned in %s, thread %s", m.Document.Address, m.Thread.ID))
			}
		}

		held, heldLines := s.heldProposals(ctx, actor)
		out.Proposals = held
		lines = append(lines, heldLines...)

		if len(lines) == 0 {
			return &mcp.CallToolResult{
				Content: text("Nothing needs a decision."),
			}, out, nil
		}
		return &mcp.CallToolResult{
			Content: text("%d item(s) need a decision:\n%s", len(lines), strings.Join(lines, "\n")),
		}, out, nil
	})
}

type linkActionIn struct {
	LinkID string `json:"link_id" jsonschema:"From pending_decisions"`
}

func (s *Server) addUpdateLink() {
	addTool(s, &mcp.Tool{
		Name:  "update_link",
		Title: "Point a stale link at its target's new address",
		Description: "Rewrite a link whose target moved, keeping the link text. This edits the " +
			"document containing the link and produces a normal revision attributed to this " +
			"user -- which is why CoDNA asks rather than doing it automatically on every rename.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptrTrue()},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in linkActionIn) (*mcp.CallToolResult, okOut, error) {
		actor, err := actorFrom(req)
		if err != nil {
			res, _ := toolError("%v", err)
			return res, okOut{}, nil
		}
		id, err := uuid.Parse(in.LinkID)
		if err != nil {
			res, _ := toolError("%q is not a link id. Use one from pending_decisions.", in.LinkID)
			return res, okOut{}, nil
		}

		result, err := s.cfg.Notify.UpdateLink(ctx, actor, id)
		if err != nil {
			res, _ := toolError("%s", describeError("update that link", err))
			return res, okOut{}, nil
		}
		msg := fmt.Sprintf("Updated the link from %s to %s.", result.Href, result.SuggestedHref)
		return &mcp.CallToolResult{Content: text("%s", msg)}, okOut{OK: true, Message: msg}, nil
	})
}

func (s *Server) addKeepLink() {
	addTool(s, &mcp.Tool{
		Name:  "keep_link",
		Title: "Leave a moved link as written",
		Description: "Answer a link whose target moved by leaving it as it is. It still reaches the " +
			"right document; only the address written in the text is out of date. Nothing in the " +
			"document changes, and the link stops being listed by pending_decisions until its " +
			"target moves again or is deleted. Not for links to deleted documents: those can only " +
			"be dropped, or the document restored.",
		Annotations: &mcp.ToolAnnotations{IdempotentHint: true, DestructiveHint: ptrFalse()},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in linkActionIn) (*mcp.CallToolResult, okOut, error) {
		actor, err := actorFrom(req)
		if err != nil {
			res, _ := toolError("%v", err)
			return res, okOut{}, nil
		}
		id, err := uuid.Parse(in.LinkID)
		if err != nil {
			res, _ := toolError("%q is not a link id. Use one from pending_decisions.", in.LinkID)
			return res, okOut{}, nil
		}
		if err := s.cfg.Notify.KeepLink(ctx, actor, id); err != nil {
			res, _ := toolError("%s", describeError("keep that link", err))
			return res, okOut{}, nil
		}
		return &mcp.CallToolResult{
			Content: text("Kept the link as written. It still reaches its document."),
		}, okOut{OK: true, Message: "link kept"}, nil
	})
}

func (s *Server) addDropLink() {
	addTool(s, &mcp.Tool{
		Name:  "drop_link",
		Title: "Remove a link, keeping its words",
		Description: "Remove the link markup around a reference, leaving the text that was " +
			"linked so the sentence still reads. Use when the target is gone for good and the " +
			"mention still makes sense without a link.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptrTrue()},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in linkActionIn) (*mcp.CallToolResult, okOut, error) {
		actor, err := actorFrom(req)
		if err != nil {
			res, _ := toolError("%v", err)
			return res, okOut{}, nil
		}
		id, err := uuid.Parse(in.LinkID)
		if err != nil {
			res, _ := toolError("%q is not a link id. Use one from pending_decisions.", in.LinkID)
			return res, okOut{}, nil
		}
		if err := s.cfg.Notify.DropLink(ctx, actor, id); err != nil {
			res, _ := toolError("%s", describeError("drop that link", err))
			return res, okOut{}, nil
		}
		return &mcp.CallToolResult{
			Content: text("Removed the link, keeping the text."),
		}, okOut{OK: true, Message: "link removed"}, nil
	})
}
