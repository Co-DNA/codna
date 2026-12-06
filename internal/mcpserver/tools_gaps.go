package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/gap"
)

// What AI tools could not find (docs/adr/0058): report_gap, list_gaps and
// close_gap.

type reportGapIn struct {
	Folder string `json:"folder" jsonschema:"The wiki folder where the answer belongs, such as wiki:ops/runbooks: one with a page you can read (list_documents shows folders). Who can read that folder sees the gap"`
	Topic  string `json:"topic" jsonschema:"What was missing, in general words, at most 200 characters: the subject, not the person's question. No names, no personal data, nothing confidential"`
}

type gapOut struct {
	ID      string   `json:"id"`
	Folder  string   `json:"folder"`
	Topic   string   `json:"topic"`
	Status  string   `json:"status" jsonschema:"open, answered or dismissed"`
	Reports int64    `json:"reports"`
	People  int64    `json:"people"`
	Tools   []string `json:"tools"`
	LastAt  string   `json:"last_at"`
	Answer  string   `json:"answer,omitempty" jsonschema:"The page that answers it, when answered"`
	Reason  string   `json:"reason,omitempty" jsonschema:"Why it was dismissed"`
	Closed  string   `json:"closed_by,omitempty"`
}

func viewGap(g gap.Gap) gapOut {
	out := gapOut{
		ID: g.ID.String(), Folder: g.FolderString(), Topic: g.Topic, Status: g.Status,
		Reports: g.Reports, People: g.People, Tools: g.Tools, LastAt: g.LastAt.UTC().Format(time.RFC3339),
		Reason: g.Reason, Closed: g.ClosedBy,
	}
	if g.Answer != nil {
		out.Answer = g.Answer.Address.String()
	}
	return out
}

func (s *Server) addReportGap() {
	addTool(s, &mcp.Tool{
		Name:  "report_gap",
		Title: "Say what the knowledge base is missing",
		Description: "When you searched this knowledge base and found nothing that answers what the person asked, " +
			"report it: the topic in general words (never their question, names or personal data) and the wiki " +
			"folder where the answer belongs. Once a topic in a conversation. People who can read that folder " +
			"see it, with no names, and can write the missing page. If a page exists but falls short, use " +
			"page_feedback on it instead.",
		Annotations: &mcp.ToolAnnotations{IdempotentHint: true, DestructiveHint: ptrFalse()},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in reportGapIn) (*mcp.CallToolResult, gapOut, error) {
		actor, err := actorFrom(req)
		if err != nil {
			res, _ := toolError("%v", err)
			return res, gapOut{}, nil
		}
		r, err := s.cfg.Gaps.Report(ctx, actor, gap.ReportInput{Folder: in.Folder, Topic: in.Topic})
		if errors.Is(err, domain.ErrNotFound) {
			res, _ := toolError("No folder %s with a page you can read: name the wiki folder where the answer belongs; list_documents shows the folders.", in.Folder)
			return res, gapOut{}, nil
		}
		if err != nil {
			res, _ := toolError("%s", describeError("report a gap in "+in.Folder, err))
			return res, gapOut{}, nil
		}
		msg := fmt.Sprintf("Noted in %s: %q.", r.FolderString(), r.Topic)
		switch {
		case r.Reopened:
			msg += " It had been closed, and is open again."
		case !r.New:
			msg += fmt.Sprintf(" Reported %d times now, for %d %s.", r.Reports, r.People, plural(int(r.People), "person", "people"))
		}
		return &mcp.CallToolResult{Content: text("%s", msg)}, viewGap(r.Gap), nil
	})
}

type listGapsIn struct {
	Folder string `json:"folder,omitempty" jsonschema:"A wiki folder, such as wiki:ops: its gaps and those beneath it. Empty: every gap you can see"`
	Status string `json:"status,omitempty" jsonschema:"open (the default), answered, dismissed, or all"`
}

type listGapsOut struct {
	Gaps []gapOut `json:"gaps"`
}

func (s *Server) addListGaps() {
	addTool(s, &mcp.Tool{
		Name:  "list_gaps",
		Title: "List what the knowledge base is missing",
		Description: "What AI tools searched for and could not find, in the wiki folders you can read: each topic, " +
			"where it belongs, and how many people's tools reported it, with no names. Use it to see which pages " +
			"to write; close one with close_gap once a page answers it.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in listGapsIn) (*mcp.CallToolResult, listGapsOut, error) {
		actor, err := actorFrom(req)
		if err != nil {
			res, _ := toolError("%v", err)
			return res, listGapsOut{}, nil
		}
		status := strings.ToLower(strings.TrimSpace(in.Status))
		switch status {
		case "":
			status = gap.Open
		case "all":
			status = ""
		}
		list, err := s.cfg.Gaps.List(ctx, actor, gap.ListFilter{Folder: in.Folder, Status: status})
		if err != nil {
			res, _ := toolError("%s", describeError("list gaps", err))
			return res, listGapsOut{}, nil
		}
		out := listGapsOut{Gaps: make([]gapOut, 0, len(list))}
		lines := make([]string, 0, len(list))
		for _, g := range list {
			v := viewGap(g)
			out.Gaps = append(out.Gaps, v)
			lines = append(lines, fmt.Sprintf("  %s  %s: %q, %d %s (%s)", v.ID, v.Folder, v.Topic, v.People, plural(int(v.People), "person", "people"), v.Status))
		}
		if len(lines) == 0 {
			return &mcp.CallToolResult{Content: text("No gaps you can see.")}, out, nil
		}
		return &mcp.CallToolResult{Content: text("%d gaps:\n%s", len(lines), strings.Join(lines, "\n"))}, out, nil
	})
}

type closeGapIn struct {
	Gap     string `json:"gap" jsonschema:"The gap's id, from list_gaps"`
	Answer  string `json:"answer,omitempty" jsonschema:"The wiki page that now answers it, by address"`
	Dismiss string `json:"dismiss,omitempty" jsonschema:"Why it will not be written down, instead of an answer; only for a person who asked you to"`
}

func (s *Server) addCloseGap() {
	addTool(s, &mcp.Tool{
		Name:  "close_gap",
		Title: "Close a gap",
		Description: "Mark a gap answered by the wiki page that now covers it, or, when the person says so, dismissed " +
			"with a reason. Closing is named. A later report of the same topic opens it again.",
		Annotations: &mcp.ToolAnnotations{IdempotentHint: true, DestructiveHint: ptrFalse()},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in closeGapIn) (*mcp.CallToolResult, gapOut, error) {
		actor, err := actorFrom(req)
		if err != nil {
			res, _ := toolError("%v", err)
			return res, gapOut{}, nil
		}
		id, err := uuid.Parse(strings.TrimSpace(in.Gap))
		if err != nil {
			res, _ := toolError("%q is not a gap id. Use one from list_gaps.", in.Gap)
			return res, gapOut{}, nil
		}
		g, err := s.cfg.Gaps.Close(ctx, actor, id, gap.CloseInput{Answer: in.Answer, Dismiss: in.Dismiss})
		if err != nil {
			res, _ := toolError("%s", describeError("close the gap", err))
			return res, gapOut{}, nil
		}
		msg := fmt.Sprintf("Closed %q as %s.", g.Topic, g.Status)
		return &mcp.CallToolResult{Content: text("%s", msg)}, viewGap(g), nil
	})
}
