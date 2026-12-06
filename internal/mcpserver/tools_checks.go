package mcpserver

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Co-DNA/codna/internal/check"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
)

// A wiki page's check (docs/adr/0056): marked by check_document, and said
// on every read: get_document's check: line, and check on search, list and
// backlink results.

type checkDocumentIn struct {
	Document string `json:"document" jsonschema:"Address like wiki:ops/deploy, or a document id: a wiki page"`
	State    string `json:"state" jsonschema:"checked: you looked and it is current (only people who can edit the page). outdated: it is wrong or out of date, and reason says why (anyone who can read it). unchecked: take the page's latest mark off -- an outdated mark, back to how it was, or else its check"`
	Until    string `json:"until,omitempty" jsonschema:"For checked: when the check runs out -- a date (2027-02-26), a number of days (90d), or none for no end. 90 days if left out"`
	TimeZone string `json:"time_zone,omitempty" jsonschema:"For checked: the person's IANA time zone (Asia/Tbilisi), if you know it: a date runs to the end of that day there. UTC if left out"`
	Reason   string `json:"reason,omitempty" jsonschema:"For outdated: what is wrong, and where, at most 2 KB"`
}

type checkDocumentOut struct {
	Address string `json:"address"`
	State   string `json:"state" jsonschema:"Where the page stands now: checked, expired, outdated or unchecked"`
	Line    string `json:"line,omitempty" jsonschema:"The check as get_document's header says it"`
}

func (s *Server) addCheckDocument() {
	addTool(s, &mcp.Tool{
		Name:  "check_document",
		Title: "Mark a wiki page checked or outdated",
		Description: "Say whether a wiki page is still true. checked: the person you work for looked at it and it " +
			"is current, until a date (only if they can edit it; never on your own judgment). outdated: it is wrong " +
			"or out of date, with a reason saying what and where -- do this when you find a page wrong, and its " +
			"owner is told. unchecked: take the latest mark off. get_document's check: line says where a page stands.",
		Annotations: &mcp.ToolAnnotations{IdempotentHint: false, DestructiveHint: ptrFalse()},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in checkDocumentIn) (*mcp.CallToolResult, checkDocumentOut, error) {
		actor, err := actorFrom(req)
		if err != nil {
			res, _ := toolError("%v", err)
			return res, checkDocumentOut{}, nil
		}
		state := check.State(strings.ToLower(strings.TrimSpace(in.State)))
		c, doc, err := s.cfg.Checks.Mark(ctx, actor, in.Document, check.Input{State: state, Until: in.Until, TimeZone: in.TimeZone, Reason: in.Reason})
		if err != nil {
			res, _ := toolError("%s", describeError("mark "+in.Document, err))
			return res, checkDocumentOut{}, nil
		}
		out := checkDocumentOut{Address: doc.Address.String(), State: string(c.State), Line: strings.TrimSuffix(check.Line(c, doc.Version), "\n")}
		var msg string
		switch state {
		case check.Checked:
			msg = fmt.Sprintf("Marked %s checked.", doc.Address)
		case check.Outdated:
			msg = fmt.Sprintf("Marked %s outdated; its owner and whoever last checked it are told.", doc.Address)
		default:
			msg = fmt.Sprintf("Took the mark off %s; it is %s now.", doc.Address, c.State)
		}
		if out.Line != "" {
			msg += " " + out.Line
		}
		return &mcp.CallToolResult{Content: text("%s", msg)}, out, nil
	})
}

// checkLine is a page's check: line for get_document's header, or "" when
// it has none or it cannot be read.
func (s *Server) checkLine(ctx context.Context, doc document.Document) string {
	if s.cfg.Checks == nil || doc.Address.Space != domain.SpaceWiki {
		return ""
	}
	c, err := s.cfg.Checks.Of(ctx, doc)
	if err != nil {
		s.log.Warn("mcp: could not read a page's check", "document", doc.ID, "error", err)
		return ""
	}
	return check.Line(c, doc.Version)
}

// checkStates is where each wiki page among docs stands, as a word, by id,
// for search, list and backlink results. A page outside the wiki, an
// unchecked one, or one whose check cannot be read has no entry.
func (s *Server) checkStates(ctx context.Context, docs map[uuid.UUID]domain.Space) map[uuid.UUID]string {
	out := map[uuid.UUID]string{}
	if s.cfg.Checks == nil {
		return out
	}
	var ids []uuid.UUID
	for id, space := range docs {
		if space == domain.SpaceWiki {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return out
	}
	all, err := s.cfg.Checks.OfMany(ctx, ids)
	if err != nil {
		s.log.Warn("mcp: could not read checks", "error", err)
		return out
	}
	for id, c := range all {
		if c.State != check.Unchecked {
			out[id] = string(c.State)
		}
	}
	return out
}
