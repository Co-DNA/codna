package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/markdown"
)

// Editing for agents. Measured on agents keeping a wiki over MCP: 40 saves,
// every one sending the whole page back (5–27 KB), each changing a median of
// 3% of it in a dozen scattered places, and five full reads per save. So an
// edit is a list of small changes, each naming the exact text it touches,
// applied as one revision; the answer is the diff, so checking it needs no
// second read; and the page is read as markdown, a section at a time if it is
// long. Results are text rather than structured output, for the reason
// get_document's is.

type editOpIn struct {
	Op      string `json:"op" jsonschema:"replace, insert_after, insert_before, append, replace_section, or delete_section"`
	Old     string `json:"old,omitempty" jsonschema:"replace: the exact text to change, copied from the page. It must occur once, unless all is set."`
	New     string `json:"new,omitempty" jsonschema:"replace: what old becomes; empty removes it. A diagram goes in as a fenced code block marked mermaid; CoDNA draws it."`
	All     bool   `json:"all,omitempty" jsonschema:"replace: change every occurrence of old"`
	Anchor  string `json:"anchor,omitempty" jsonschema:"insert_after and insert_before: exact text occurring once. The text goes on new lines after the line the anchor ends on, or before the line it starts on."`
	Text    string `json:"text,omitempty" jsonschema:"insert_after, insert_before, append, replace_section: the markdown to put in, as written; end it with a blank line to leave one. A diagram goes in as a fenced code block marked mermaid; CoDNA draws it."`
	Section string `json:"section,omitempty" jsonschema:"A heading, with or without its #s. append adds to the end of this section (else of the page); replace_section and delete_section act on it; replace and insert_* look only within it."`
}

type editDocumentIn struct {
	Document        string     `json:"document" jsonschema:"Address or id"`
	Edits           []editOpIn `json:"edits,omitempty" jsonschema:"Applied in order, each to the page as the ones before left it, and saved as one revision -- or, if any cannot apply, none of them"`
	Title           string     `json:"title,omitempty" jsonschema:"A new title, in the same revision"`
	Tags            string     `json:"tags,omitempty" jsonschema:"Comma-separated; replaces the tags, in the same revision"`
	ChangeSummary   string     `json:"change_summary,omitempty" jsonschema:"Why: shown in the document's history"`
	ExpectedVersion int        `json:"expected_version,omitempty" jsonschema:"Refuse if the page is no longer this version. Usually leave it out: edits name the text they change, so they apply to the page as it is or fail loudly."`
	DryRun          bool       `json:"dry_run,omitempty" jsonschema:"Show the diff these edits would make, and save nothing"`
}

// diffLimit bounds the diff an answer carries. A bigger change says how much
// was left out; the page itself is one get_document away.
const diffLimit = 8000

func (s *Server) addEditDocument() {
	addTool(s, &mcp.Tool{
		Name:  "edit_document",
		Title: "Change part of a document",
		Description: "Change a document without sending it back: a list of edits, each naming the " +
			"exact text it changes or goes next to, applied in order and saved as one revision -- " +
			"or, if any cannot apply, none of them. Put every change to a page in one call.\n\n" +
			"  {op: replace, old, new}            exact text, once (all: true for every one); new \"\" removes it\n" +
			"  {op: insert_after, anchor, text}   new lines after the line the anchor ends on\n" +
			"  {op: insert_before, anchor, text}  new lines before the line the anchor starts on\n" +
			"  {op: append, text, section?}       at the end of the page, or of a section\n" +
			"  {op: replace_section, section, text}   everything under a heading, keeping it\n" +
			"  {op: delete_section, section}      a heading and everything under it\n\n" +
			"Copy old and anchor from get_document's text exactly; give section to look only " +
			"within one. If text is not found, the answer names the closest line; if it occurs " +
			"more than once, the lines it is on. The answer is the diff of what changed, so " +
			"there is no need to read the page again to check. dry_run shows the diff and saves " +
			"nothing. A title or tags can change in the same revision. Raw cannot be edited.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptrTrue()},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in editDocumentIn) (*mcp.CallToolResult, any, error) {
		actor, err := actorFrom(req)
		if err != nil {
			res, _ := toolError("%v", err)
			return res, nil, nil
		}

		edit := document.EditInput{ChangeSummary: in.ChangeSummary, DryRun: in.DryRun}
		for _, e := range in.Edits {
			edit.Edits = append(edit.Edits, markdown.Edit{
				Op: e.Op, Old: e.Old, New: e.New, All: e.All,
				Anchor: e.Anchor, Text: e.Text, Section: e.Section,
			})
		}
		if in.Title != "" {
			edit.Title = &in.Title
		}
		if in.Tags != "" {
			tags := splitList(in.Tags)
			edit.Tags = &tags
		}
		if in.ExpectedVersion > 0 {
			v := int32(in.ExpectedVersion)
			edit.ExpectedVersion = &v
		}

		res, err := s.cfg.Documents.Edit(ctx, actor, in.Document, edit)
		if err != nil {
			if errors.Is(err, domain.ErrVersionConflict) && edit.ExpectedVersion != nil {
				result, _ := toolError("%s", s.changedSince(ctx, actor, in.Document, *edit.ExpectedVersion))
				return result, nil, nil
			}
			result, _ := toolError("%s", describeError("edit "+in.Document, err))
			return result, nil, nil
		}

		doc := res.Document
		var b strings.Builder
		switch {
		case in.DryRun:
			fmt.Fprintf(&b, "Dry run: nothing was saved. These edits would change %s (v%d) like this:", doc.Address, doc.Version)
		case !res.Saved:
			fmt.Fprintf(&b, "Nothing changed: %s stays at v%d.", doc.Address, doc.Version)
		default:
			fmt.Fprintf(&b, "Saved %s as v%d (%s).", doc.Address, doc.Version, describeChanges(edit))
		}
		for _, n := range res.Notes {
			b.WriteString("\nNote: " + n)
		}
		if res.Saved && !in.DryRun {
			if n := s.skillNote(ctx, actor, doc); n != "" {
				b.WriteString("\nNote: " + n)
			}
		}
		if diff := document.UnifiedDiff(res.Before, res.After); diff != "" {
			b.WriteString("\n\n```diff\n" + clipDiff(diff) + "```")
		}
		return &mcp.CallToolResult{Content: text("%s", b.String())}, nil, nil
	})
}

// changedSince answers a pinned edit whose version moved on with what moved:
// the edits name the text they change, so an agent shown the difference can
// usually send them again unpinned, without reading the page again.
func (s *Server) changedSince(ctx context.Context, actor domain.Actor, ref string, version int32) string {
	current, err := s.cfg.Documents.Get(ctx, actor, ref)
	if err != nil {
		return describeError("edit "+ref, err)
	}
	msg := fmt.Sprintf("Nothing was saved: %s changed since v%d; it is now v%d.", current.Address, version, current.Version)
	if d, err := s.cfg.Documents.Diff(ctx, actor, ref, version, current.Version); err == nil && d.Unified != "" {
		msg += " What changed in between:\n\n```diff\n" + clipDiff(d.Unified) + "```\n\n"
	} else {
		msg += " "
	}
	return msg + "Your edits name the text they change: if they still make sense, send them again " +
		"without expected_version and they apply to the page as it is now."
}

func describeChanges(in document.EditInput) string {
	var parts []string
	if n := len(in.Edits); n == 1 {
		parts = append(parts, "1 edit")
	} else if n > 1 {
		parts = append(parts, fmt.Sprintf("%d edits", n))
	}
	if in.Title != nil {
		parts = append(parts, "title")
	}
	if in.Tags != nil {
		parts = append(parts, "tags")
	}
	return strings.Join(parts, ", ")
}

// clipDiff keeps a diff to diffLimit, at a line, saying how much is left out.
func clipDiff(diff string) string {
	if len(diff) <= diffLimit {
		return diff
	}
	cut := strings.LastIndexByte(diff[:diffLimit], '\n') + 1
	rest := strings.Count(diff[cut:], "\n")
	return diff[:cut] + fmt.Sprintf("… %d more lines of diff left out\n", rest)
}

type revertDocumentIn struct {
	Document      string `json:"document" jsonschema:"Address or id"`
	Version       int    `json:"version" jsonschema:"The earlier version to bring back, from document_history"`
	ChangeSummary string `json:"change_summary,omitempty" jsonschema:"Why it is being undone"`
}

func (s *Server) addRevertDocument() {
	addTool(s, &mcp.Tool{
		Name:  "revert_document",
		Title: "Undo changes to a document",
		Description: "Bring back an earlier version's title, tags and content, as a new revision: " +
			"the history keeps both what was undone and the undoing. Use it to undo an edit that " +
			"went wrong; document_history lists the versions. The document stays where it is.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptrTrue()},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in revertDocumentIn) (*mcp.CallToolResult, any, error) {
		actor, err := actorFrom(req)
		if err != nil {
			res, _ := toolError("%v", err)
			return res, nil, nil
		}
		before, err := s.cfg.Documents.Get(ctx, actor, in.Document)
		if err != nil {
			res, _ := toolError("%s", describeError("read "+in.Document, err))
			return res, nil, nil
		}
		doc, err := s.cfg.Documents.Revert(ctx, actor, in.Document, int32(in.Version), in.ChangeSummary)
		if err != nil {
			res, _ := toolError("%s", describeError("restore "+in.Document, err))
			return res, nil, nil
		}
		msg := fmt.Sprintf("Restored %s to v%d as v%d.%s", doc.Address, in.Version, doc.Version, s.andSkillNote(ctx, actor, doc))
		if diff := document.UnifiedDiff(before.Content, doc.Content); diff != "" {
			msg += "\n\n```diff\n" + clipDiff(diff) + "```"
		}
		return &mcp.CallToolResult{Content: text("%s", msg)}, nil, nil
	})
}
