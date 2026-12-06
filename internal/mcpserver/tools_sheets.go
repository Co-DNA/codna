package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Co-DNA/codna/internal/dashboard"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/markdown"
)

// Sheets (docs/adr/0044): a data page whose datasets are rows, which CoDNA
// draws as a grid. write_sheet publishes one through the same service as
// publish_dashboard with data and no HTML; it has its own name because an
// AI tool asked to put a spreadsheet into CoDNA looks for a sheet.

type writeSheetIn struct {
	Document        string         `json:"document" jsonschema:"The page: an address for a new one, such as output:finance/q3-figures (output for one an automation or AI tool refreshes, wiki for one kept by hand), or an existing page's address or id"`
	Title           string         `json:"title,omitempty" jsonschema:"What people call it. Needed for a new page"`
	Description     string         `json:"description,omitempty" jsonschema:"Markdown: what the sheet holds, where its figures come from and how any column was worked out. Search and other AI tools read it. Needed for a new page. Given, the page's text is replaced; left out, only the sheets given change"`
	Sheets          map[string]any `json:"sheets" jsonschema:"Sheets by name (letters, digits, - and _), like a workbook's worksheets: each an array of rows, every row an object of column to value (text, a number, true, false or null). Each replaces the sheet of that name or is added; null takes one out; a sheet left out stays as it is"`
	ChangeSummary   string         `json:"change_summary,omitempty" jsonschema:"Why: shown in the page's history"`
	ExpectedVersion int            `json:"expected_version,omitempty" jsonschema:"The version you read. Refused if the page changed since"`
}

type writeSheetOut struct {
	Document documentOut `json:"document"`
	Created  bool        `json:"created"`
	Sheets   []sheetOut  `json:"sheets"`
	URL      string      `json:"url,omitempty" jsonschema:"Where a person opens it"`
}

type sheetOut struct {
	Name    string `json:"name"`
	Rows    int    `json:"rows"`
	Columns int    `json:"columns"`
}

func (s *Server) addWriteSheet() {
	addTool(s, &mcp.Tool{
		Name:  "write_sheet",
		Title: "Write a sheet",
		Description: "Put a table on CoDNA as a page people open as a grid, sort and filter, and every AI tool " +
			"reads back: a spreadsheet, a list of figures, anything of more than a few rows. Use it rather " +
			"than a markdown table.\n\n" +
			"To add a spreadsheet (.xlsx, .csv): read the file yourself, then give each worksheet as a " +
			"sheet, its first row as the keys and each later row as an object. Give values, not formulas: " +
			"take what a formula worked out, and say in the description how a column was worked out when " +
			"it matters. Merged cells, formatting and charts are left behind.\n\n" +
			"The page is markdown: your description, then each sheet as a fenced block (```json <name>) " +
			"under ## Data, so get_document returns the rows, every change is in the page's history, and " +
			"an automation keeps it current with actions.write({ into, data }). A dashboard on another " +
			"page draws it when named in publish_dashboard's sources.\n\n" +
			"A new page is private to this person until shared. At most 1 MB for the page, 50 sheets and " +
			"500 columns: keep what people read, not a whole export.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptrTrue()},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in writeSheetIn) (*mcp.CallToolResult, writeSheetOut, error) {
		fail := func(format string, args ...any) (*mcp.CallToolResult, writeSheetOut, error) {
			res, _ := toolError(format, args...)
			return res, writeSheetOut{}, nil
		}
		actor, err := actorFrom(req)
		if err != nil {
			return fail("%v", err)
		}
		if s.cfg.Dashboards == nil {
			return fail("This CoDNA keeps no sheets.")
		}
		// Read from the arguments as sent, so sheets, and each row's
		// columns, keep the order they were given in.
		var raw struct {
			Sheets json.RawMessage `json:"sheets"`
		}
		if req.Params != nil {
			_ = json.Unmarshal(req.Params.Arguments, &raw)
		}
		given := bytes.TrimSpace(raw.Sheets)
		if len(given) == 0 || string(given) == "null" {
			return fail("Could not write %s: give sheets, such as {\"regions\": [{\"region\": \"Tbilisi\", \"sales\": 1200}]}.", in.Document)
		}
		changes, err := markdown.DatasetChanges(given)
		if err != nil {
			return fail("Could not write %s: %v.", in.Document, strings.Replace(err.Error(), "data is", "sheets is", 1))
		}
		if len(changes) == 0 {
			return fail("Could not write %s: give at least one sheet.", in.Document)
		}
		for _, c := range changes {
			if c.Value == nil {
				continue
			}
			if _, err := markdown.ReadSheet(c.Value); err != nil {
				return fail("Could not write %s: the sheet %s is not rows: %v.", in.Document, c.Name, err)
			}
		}

		// The page as it would be, to hold it to a sheet's limits before
		// anything is written.
		before := ""
		if strings.TrimSpace(in.Document) != "" {
			doc, err := s.cfg.Documents.Get(ctx, actor, in.Document)
			switch {
			case err == nil:
				before = doc.Content
			case !errors.Is(err, domain.ErrNotFound):
				return fail("%s", describeError("read "+in.Document, err))
			}
		}
		after, err := markdown.SetDatasets(before, changes)
		if err != nil {
			return fail("Could not write %s: %v.", in.Document, err)
		}
		if n := len(after) + len(in.Description); n > markdown.SheetMaxPage {
			return fail("Could not write %s: the page would be %d KB, and a sheet's page is at most %d KB. Keep what people read, "+
				"such as this quarter's figures or totals, and leave the whole export where it came from.",
				in.Document, n>>10, markdown.SheetMaxPage>>10)
		}
		if n := len(markdown.Datasets(after)); n > markdown.SheetMaxDatasets {
			return fail("Could not write %s: it would have %d sheets, and a page has at most %d.", in.Document, n, markdown.SheetMaxDatasets)
		}

		publish := dashboard.PublishInput{
			Document: in.Document, Title: in.Title, Description: in.Description, Data: changes,
			ChangeSummary: in.ChangeSummary,
		}
		if publish.ChangeSummary == "" && before == "" {
			publish.ChangeSummary = "Wrote a sheet"
		}
		if in.ExpectedVersion > 0 {
			v := int32(in.ExpectedVersion)
			publish.ExpectedVersion = &v
		}
		got, err := s.cfg.Dashboards.Publish(ctx, actor, publish)
		if err != nil {
			msg := describeError("write a sheet to "+in.Document, err)
			// The service speaks of dashboards and data pages; a sheet is one.
			msg = strings.NewReplacer("a new dashboard needs a title", "a new sheet needs a title",
				"a new dashboard needs a description: what it shows, and where its numbers come from",
				"a new sheet needs a description: what it holds, and where its figures come from").Replace(msg)
			return fail("%s", msg)
		}
		out := writeSheetOut{
			Document: s.viewOne(ctx, got.Document, false),
			Created:  got.Created, URL: s.pageURL(got.Document.Address.String()),
		}
		sheets := markdown.SheetsOf(got.Document.Content)
		named := make([]string, len(sheets))
		for i, sh := range sheets {
			out.Sheets = append(out.Sheets, sheetOut{Name: sh.Name, Rows: sh.Rows, Columns: sh.Columns})
			named[i] = sh.String()
		}
		said := fmt.Sprintf("Wrote %s, v%d.", got.Document.Address, got.Document.Version)
		if len(named) > 0 {
			said += fmt.Sprintf(" %s: %s.", plural(len(named), "Its sheet", "Its sheets"), strings.Join(named, ", "))
		}
		if got.Created {
			said += " Only you can see it until you share it."
		}
		if out.URL != "" {
			said += " Open it at " + out.URL
		}
		return &mcp.CallToolResult{Content: text("%s", said)}, out, nil
	})
}
