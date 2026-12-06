package mcpserver

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Co-DNA/codna/internal/markdown"
	"github.com/Co-DNA/codna/internal/suggest"
)

// Suggested changes (docs/adr/0024). An agent that found something to change
// on a page people wrote suggests it, with its reason, and a person who can
// edit the page accepts it in one step. Results are text with the diff, as
// edit_document's are, so a change is checked without a second read.

type suggestEditIn struct {
	Document string     `json:"document" jsonschema:"Address or id"`
	Edits    []editOpIn `json:"edits,omitempty" jsonschema:"edit_document's edits: applied in order, each to the page as the ones before left it"`
	Title    string     `json:"title,omitempty" jsonschema:"A new title, suggested with the edits"`
	Tags     string     `json:"tags,omitempty" jsonschema:"Comma-separated; suggested to replace the tags"`
	Reason   string     `json:"reason" jsonschema:"Why, in a sentence or two. Required: the reviewer reads it first, and it goes into the page's history if accepted"`
}

type suggestEditOut struct {
	SuggestionID string `json:"suggestion_id" jsonschema:"Pass to decide_edit_suggestion to withdraw it; list_suggestions says how it went"`
	URL          string `json:"url,omitempty" jsonschema:"The page, where its editors decide"`
}

func (s *Server) addSuggestEdit() {
	addTool(s, &mcp.Tool{
		Name:  "suggest_edit",
		Title: "Suggest a change to a page",
		Description: "Suggest a change to a page, for someone who can edit it to accept or reject " +
			"in one step. Use it for a page other people wrote, or one you may not edit: the change " +
			"waits, with your reason, in its editors' inbox and on the page, and nothing changes " +
			"until one of them accepts it. Takes edit_document's edits (and a title or tags), " +
			"which name the exact text they change, plus a reason, which is required. They are " +
			"tried on the page now, and refused at once if they do not apply. Accepted, they are " +
			"applied to the page as it is then, as one revision whose history names you and your " +
			"reason. The same change, once rejected, cannot be suggested again. list_suggestions " +
			"says how your suggestions went. Raw cannot be changed.",
		Annotations: &mcp.ToolAnnotations{IdempotentHint: false},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in suggestEditIn) (*mcp.CallToolResult, suggestEditOut, error) {
		actor, err := actorFrom(req)
		if err != nil {
			res, _ := toolError("%v", err)
			return res, suggestEditOut{}, nil
		}
		change := suggest.SuggestEditInput{Reason: in.Reason}
		for _, e := range in.Edits {
			change.Edits = append(change.Edits, markdown.Edit{
				Op: e.Op, Old: e.Old, New: e.New, All: e.All,
				Anchor: e.Anchor, Text: e.Text, Section: e.Section,
			})
		}
		if in.Title != "" {
			change.Title = &in.Title
		}
		if in.Tags != "" {
			tags := splitList(in.Tags)
			change.Tags = &tags
		}
		sg, err := s.cfg.Suggest.SuggestEdit(ctx, actor, in.Document, change)
		if err != nil {
			res, _ := toolError("%s", describeError("suggest a change to "+in.Document, err))
			return res, suggestEditOut{}, nil
		}

		var b strings.Builder
		fmt.Fprintf(&b, "Suggested a change to %s (v%d). It waits for someone who can edit the page "+
			"to accept or reject it. Suggestion %s.", sg.Document.Address, sg.BaseVersion, sg.ID)
		writeChange(&b, sg)
		out := suggestEditOut{SuggestionID: sg.ID.String(), URL: s.pageURL(sg.Document.Address.String())}
		if out.URL != "" {
			b.WriteString("\n\nThe page: " + out.URL)
		}
		return &mcp.CallToolResult{Content: text("%s", b.String())}, out, nil
	})
}

type listSuggestionsIn struct {
	Document string `json:"document,omitempty" jsonschema:"A page's address or id: its suggested changes, all of them if you can edit it, else your own. Leave it out for everything you suggested"`
	Limit    int    `json:"limit,omitempty" jsonschema:"At most this many, newest first; default 50"`
}

type editSuggestionOut struct {
	SuggestionID   string `json:"suggestion_id"`
	Document       string `json:"document"`
	Title          string `json:"title"`
	SuggestedBy    string `json:"suggested_by"`
	Reason         string `json:"reason"`
	Status         string `json:"status" jsonschema:"pending, accepted, rejected or withdrawn"`
	DecisionReason string `json:"decision_reason,omitempty" jsonschema:"Why it was rejected, when the person said"`
	BaseVersion    int32  `json:"base_version" jsonschema:"The version it was suggested against"`
	CurrentVersion int32  `json:"current_version"`
	AcceptedAs     int32  `json:"accepted_as,omitempty" jsonschema:"The version accepting made"`
	Problem        string `json:"no_longer_applies,omitempty" jsonschema:"Why a waiting suggestion's edits no longer apply to the page as it is now"`
	Diff           string `json:"diff,omitempty" jsonschema:"What it changes, against base_version"`
}

type listSuggestionsOut struct {
	Suggestions []editSuggestionOut `json:"suggestions"`
}

func (s *Server) addListSuggestions() {
	addTool(s, &mcp.Tool{
		Name:  "list_suggestions",
		Title: "Suggested changes to a page, or mine",
		Description: "List suggested changes. Given a page: its suggestions, waiting ones first -- " +
			"all of them if you can edit it, else only your own. Without one: everything you " +
			"suggested, newest first, with how each went: waiting, accepted (and as which " +
			"version), rejected (with the reason, if one was given) or withdrawn. Read it before " +
			"suggesting again, so a change already decided is not suggested twice.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in listSuggestionsIn) (*mcp.CallToolResult, listSuggestionsOut, error) {
		actor, err := actorFrom(req)
		if err != nil {
			res, _ := toolError("%v", err)
			return res, listSuggestionsOut{}, nil
		}
		var list []suggest.EditSuggestion
		if strings.TrimSpace(in.Document) != "" {
			list, err = s.cfg.Suggest.EditsFor(ctx, actor, in.Document, int32(in.Limit))
		} else {
			list, err = s.cfg.Suggest.MyEdits(ctx, actor, int32(in.Limit))
		}
		if err != nil {
			res, _ := toolError("%s", describeError("list suggested changes", err))
			return res, listSuggestionsOut{}, nil
		}
		out := listSuggestionsOut{Suggestions: make([]editSuggestionOut, 0, len(list))}
		lines := make([]string, 0, len(list))
		for _, sg := range list {
			out.Suggestions = append(out.Suggestions, viewEditSuggestion(sg, true))
			lines = append(lines, "  "+suggestionLine(sg))
		}
		if len(lines) == 0 {
			return &mcp.CallToolResult{Content: text("No suggested changes.")}, out, nil
		}
		return &mcp.CallToolResult{
			Content: text("%d suggested change(s):\n%s", len(lines), strings.Join(lines, "\n")),
		}, out, nil
	})
}

type decideEditIn struct {
	SuggestionID string `json:"suggestion_id" jsonschema:"From pending_decisions, list_suggestions or suggest_edit"`
	Decision     string `json:"decision" jsonschema:"accept, reject, or withdraw (your own, while it waits)"`
	Reason       string `json:"reason,omitempty" jsonschema:"reject: why, which the suggester reads"`
}

type decideEditOut struct {
	Status  string `json:"status"`
	Version int32  `json:"version,omitempty" jsonschema:"accept: the page's version now"`
}

func (s *Server) addDecideEditSuggestion() {
	addTool(s, &mcp.Tool{
		Name:  "decide_edit_suggestion",
		Title: "Accept or reject a suggested change",
		Description: "Record a decision on a suggested change. accept and reject are the person's " +
			"to make, for a page they can edit: only call them when they have said yes or no. " +
			"Accepting applies the change to the page as it is now, as one revision whose history " +
			"names who suggested it and why; if its text is no longer on the page it is refused, " +
			"and can only be rejected. Rejecting, with an optional reason, is for good: the same " +
			"change cannot be suggested again. withdraw takes back a suggestion of your own that " +
			"still waits.",
		Annotations: &mcp.ToolAnnotations{IdempotentHint: false},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in decideEditIn) (*mcp.CallToolResult, decideEditOut, error) {
		actor, err := actorFrom(req)
		if err != nil {
			res, _ := toolError("%v", err)
			return res, decideEditOut{}, nil
		}
		id, err := uuid.Parse(strings.TrimSpace(in.SuggestionID))
		if err != nil {
			res, _ := toolError("%q is not a suggestion id. Use pending_decisions or list_suggestions to find it.", in.SuggestionID)
			return res, decideEditOut{}, nil
		}
		switch strings.ToLower(strings.TrimSpace(in.Decision)) {
		case "accept":
			sg, doc, err := s.cfg.Suggest.AcceptEdit(ctx, actor, id)
			if err != nil {
				res, _ := toolError("%s", describeError("accept this change", err))
				return res, decideEditOut{}, nil
			}
			return &mcp.CallToolResult{Content: text("Accepted: %s is now v%d, with the change %s suggested.",
				doc.Address, doc.Version, sg.Who())}, decideEditOut{Status: sg.Status, Version: doc.Version}, nil
		case "reject":
			sg, err := s.cfg.Suggest.RejectEdit(ctx, actor, id, in.Reason)
			if err != nil {
				res, _ := toolError("%s", describeError("reject this change", err))
				return res, decideEditOut{}, nil
			}
			return &mcp.CallToolResult{Content: text("Rejected; %s is told, and the same change to %s cannot be suggested again.",
				sg.Who(), sg.Document.Address)}, decideEditOut{Status: sg.Status}, nil
		case "withdraw":
			sg, err := s.cfg.Suggest.WithdrawEdit(ctx, actor, id)
			if err != nil {
				res, _ := toolError("%s", describeError("withdraw this suggestion", err))
				return res, decideEditOut{}, nil
			}
			return &mcp.CallToolResult{Content: text("Withdrawn: it no longer waits on %s's editors.",
				sg.Document.Address)}, decideEditOut{Status: sg.Status}, nil
		default:
			res, _ := toolError("decision is accept, reject or withdraw, not %q", in.Decision)
			return res, decideEditOut{}, nil
		}
	})
}

// writeChange adds a suggestion's title, tags and diff to an answer.
func writeChange(b *strings.Builder, sg suggest.EditSuggestion) {
	if sg.Title != nil {
		fmt.Fprintf(b, "\nNew title: %s", *sg.Title)
	}
	if sg.Tags != nil {
		fmt.Fprintf(b, "\nNew tags: %s", strings.Join(*sg.Tags, ", "))
	}
	if sg.Diff != "" {
		b.WriteString("\n\n```diff\n" + clipDiff(sg.Diff) + "```")
	}
}

// suggestionLine is one suggestion in a list.
func suggestionLine(sg suggest.EditSuggestion) string {
	line := fmt.Sprintf("%s on %s by %s: %s [%s]", sg.ID, sg.Document.Address, sg.Who(), oneLine(sg.Reason), sg.Status)
	switch {
	case sg.Status == suggest.EditAccepted && sg.AcceptedVersion != nil:
		line += fmt.Sprintf(" as v%d", *sg.AcceptedVersion)
	case sg.Status == suggest.EditRejected && sg.DecisionReason != "":
		line += ": " + oneLine(sg.DecisionReason)
	case sg.Problem != "":
		line += " -- no longer applies: " + sg.Problem
	}
	return line
}

func viewEditSuggestion(sg suggest.EditSuggestion, withDiff bool) editSuggestionOut {
	out := editSuggestionOut{
		SuggestionID: sg.ID.String(), Document: sg.Document.Address.String(), Title: sg.Document.Title,
		SuggestedBy: sg.Who(), Reason: sg.Reason, Status: sg.Status,
		DecisionReason: sg.DecisionReason, BaseVersion: sg.BaseVersion, CurrentVersion: sg.CurrentVersion,
		Problem: sg.Problem,
	}
	if sg.AcceptedVersion != nil {
		out.AcceptedAs = *sg.AcceptedVersion
	}
	if withDiff {
		out.Diff = clipDiff(sg.Diff)
	}
	return out
}

func oneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 160 {
		return string(r[:160]) + "…"
	}
	return s
}

// pageURL is a page's address in the web UI, or "" without a public URL.
func (s *Server) pageURL(address string) string {
	if s.cfg.PublicURL == "" {
		return ""
	}
	return strings.TrimRight(s.cfg.PublicURL, "/") + "/d/" + address
}
