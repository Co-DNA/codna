package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Co-DNA/codna/internal/dashboard"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/markdown"
)

// Pages that are dashboards (docs/adr/0036): an AI tool publishes one, or
// rebuilds one it made elsewhere, and people open and share it as a page.

type publishDashboardIn struct {
	Document        string         `json:"document" jsonschema:"The page: an address for a new one, such as output:dashboards/campaigns (output for one an automation refreshes, wiki for one kept by hand), or an existing page's address or id"`
	Title           string         `json:"title,omitempty" jsonschema:"What people call it. Needed for a new page"`
	Description     string         `json:"description,omitempty" jsonschema:"Markdown: what the dashboard shows and where its numbers come from, which is what search and other AI tools read. Needed for a new page. Given, the page is written whole; left out, the page keeps its own text and only the drawing and the datasets given change"`
	HTML            string         `json:"html,omitempty" jsonschema:"The drawing: a whole HTML document or a fragment, at most 1 MB. Left out, the page keeps the one it shows; a new page with data and no html is a data page, which shows no drawing and is drawn by dashboards on other pages"`
	Data            map[string]any `json:"data,omitempty" jsonschema:"Datasets by name (letters, digits, - and _): rows as an array of objects, or any other JSON. Each replaces the page's dataset of that name or is added; null takes one out; one left out stays as the page has it"`
	Sources         map[string]any `json:"sources,omitempty" jsonschema:"Data pages this dashboard draws from, by the name the drawing reads each by: a page's address or id, or null to take one out. The drawing reads their datasets as codna.data('<name>/<dataset>') and what they keep as codna.stateOf('<name>'), and changes that with codna.remember(key, value, { on: '<name>' }). So one page holds a team's data and each person publishes a view of it. At most 8, and each is given only if both the reader and you can read it"`
	Remember        map[string]any `json:"remember,omitempty" jsonschema:"Keys to set in what the page keeps of what people change in the dashboard (its state, which the drawing reads as codna.state): any JSON value, at most 16 KB each; null takes a key out. No version of the page. Given alone, with the page, only the state changes"`
	ChangeSummary   string         `json:"change_summary,omitempty" jsonschema:"Why: shown in the page's history"`
	ExpectedVersion int            `json:"expected_version,omitempty" jsonschema:"The version you read. Refused if the page changed since"`
}

type publishDashboardOut struct {
	Document documentOut `json:"document"`
	Drawing  string      `json:"drawing" jsonschema:"The drawing's file, as the page links it"`
	Created  bool        `json:"created"`
	URL      string      `json:"url,omitempty" jsonschema:"Where a person opens it"`
}

func (s *Server) addPublishDashboard() {
	addTool(s, &mcp.Tool{
		Name:  "publish_dashboard",
		Title: "Publish a dashboard",
		Description: "Put a dashboard on CoDNA as a page people open and share like any other: charts, numbers " +
			"and tables, drawn by HTML you write, over data the page holds. Use it for a dashboard a team " +
			"shares, or to move one made elsewhere: each live query or attached file becomes a dataset " +
			"of its rows.\n\n" +
			"The page is markdown: your description, then the drawing, then its datasets as fenced blocks " +
			"(```json <name>) under ## Data. AI tools read the numbers there, every change is in " +
			"the page's history, and an automation keeps them current with actions.write({ into, data }), " +
			"or writes pages drawn alike with { into, content, data, drawing: this page } " +
			"(create_automation describes scripts). Keep each dataset to what the dashboard shows, " +
			"summed up: every version is kept.\n\n" +
			"The drawing runs in a sandbox. In it, codna.data('<name>') is a dataset as given (undefined " +
			"if there is none), codna.datasets their names, codna.page the page's title, address and " +
			"version, and codna.theme 'light' or 'dark'. To keep what people change in it (a tick, a " +
			"note): codna.state is what the page keeps, codna.remember(key, value) and codna.add(key, n) " +
			"change it and answer with a promise, for whoever can edit the page (codna.page.editable), " +
			"and a codna:state event on window says it changed. After a click, codna.copy(text) copies " +
			"and a mailto: link opens the mail app. " +
			"CSS variables match the page around it: " +
			"--codna-fg, and likewise -muted, -bg, -panel, -border, -accent, -ok, -warn, -bad, " +
			"-series-1 to -series-8, -font, -font-mono. Scripts and styles are inline, or loaded from " +
			"cdnjs.cloudflare.com/ajax/libs, cdn.jsdelivr.net/npm or unpkg.com at an exact version; fonts " +
			"from Google Fonts. No fetch, outside image (use data: URLs), form, storage, window.open, " +
			"download or alert. Draw to the width you are given (narrow on a phone) and let the height " +
			"follow the content: never size to the window's height. A link opens in a new tab.\n\n" +
			"A new page is private to this person until shared, and needs a title, a description " +
			"and the HTML. Data with no HTML makes a data page (see sources).",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptrTrue()},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in publishDashboardIn) (*mcp.CallToolResult, publishDashboardOut, error) {
		actor, err := actorFrom(req)
		if err != nil {
			res, _ := toolError("%v", err)
			return res, publishDashboardOut{}, nil
		}
		if s.cfg.Dashboards == nil {
			res, _ := toolError("This CoDNA keeps no dashboards.")
			return res, publishDashboardOut{}, nil
		}
		publish := dashboard.PublishInput{
			Document: in.Document, Title: in.Title, Description: in.Description, HTML: in.HTML,
			ChangeSummary: in.ChangeSummary,
		}
		if in.ExpectedVersion > 0 {
			v := int32(in.ExpectedVersion)
			publish.ExpectedVersion = &v
		}
		// Read from the arguments as sent, so datasets, and each row's
		// columns, keep the order they were given in.
		var raw struct {
			Data     json.RawMessage            `json:"data"`
			Remember map[string]json.RawMessage `json:"remember"`
			Sources  map[string]json.RawMessage `json:"sources"`
		}
		if req.Params != nil {
			_ = json.Unmarshal(req.Params.Arguments, &raw)
		}
		for name, given := range raw.Sources {
			// A page's address or id, or null to take the name out. Anything
			// else is a mistake to say, not a name to take out.
			src := dashboard.SourceInput{Name: name}
			if string(bytes.TrimSpace(given)) != "null" {
				if err := json.Unmarshal(given, &src.Document); err != nil || strings.TrimSpace(src.Document) == "" {
					res, _ := toolError("Could not publish %s: the data page %q must be a page's address or id as text, or null to take it out.", in.Document, name)
					return res, publishDashboardOut{}, nil
				}
			}
			publish.Sources = append(publish.Sources, src)
		}
		slices.SortFunc(publish.Sources, func(a, b dashboard.SourceInput) int { return strings.Compare(a.Name, b.Name) })
		// What to keep in the page's state (docs/adr/0042), in the order of
		// its keys, so what is said of it reads the same each time.
		var remember []dashboard.Change
		for key, value := range raw.Remember {
			remember = append(remember, dashboard.Change{Key: key, Value: value})
		}
		slices.SortFunc(remember, func(a, b dashboard.Change) int { return strings.Compare(a.Key, b.Key) })
		// Only the state: nothing of the page is published again.
		if len(remember) > 0 && in.Title == "" && in.Description == "" && in.HTML == "" && len(bytes.TrimSpace(raw.Data)) == 0 &&
			len(publish.Sources) == 0 {
			if _, err := s.cfg.Dashboards.ChangeState(ctx, actor, in.Document, remember, dashboard.By{}); err != nil {
				res, _ := toolError("%s", describeError("change what "+in.Document+" keeps", err))
				return res, publishDashboardOut{}, nil
			}
			doc, err := s.cfg.Documents.Get(ctx, actor, in.Document)
			if err != nil {
				res, _ := toolError("%s", describeError("read "+in.Document, err))
				return res, publishDashboardOut{}, nil
			}
			out := publishDashboardOut{Document: s.viewOne(ctx, doc, false), URL: s.pageURL(doc.Address.String())}
			return &mcp.CallToolResult{Content: text(
				"%s now keeps %s. The page itself is as it was, v%d; read what it keeps with get_document and state: true.",
				doc.Address, keptKeys(remember), doc.Version)}, out, nil
		}
		if data := bytes.TrimSpace(raw.Data); len(data) > 0 && string(data) != "null" {
			if publish.Data, err = markdown.DatasetChanges(data); err != nil {
				res, _ := toolError("Could not publish %s: %v.", in.Document, err)
				return res, publishDashboardOut{}, nil
			}
		}
		got, err := s.cfg.Dashboards.Publish(ctx, actor, publish)
		if err != nil {
			res, _ := toolError("%s", describeError("publish a dashboard to "+in.Document, err))
			return res, publishDashboardOut{}, nil
		}
		out := publishDashboardOut{
			Document: s.viewOne(ctx, got.Document, false),
			Created:  got.Created, URL: s.pageURL(got.Document.Address.String()),
		}
		said := fmt.Sprintf("Published %s, v%d, a data page: it shows no drawing, and a dashboard on another page "+
			"draws it when its publisher names it in sources.", got.Document.Address, got.Document.Version)
		if got.Drawing.Name != "" {
			out.Drawing = got.Drawing.Href()
			said = fmt.Sprintf("Published %s, v%d, showing %s.", got.Document.Address, got.Document.Version, got.Drawing.Href())
		}
		if got.Created {
			said += " Only you can see it until you share it."
		}
		if sets := markdown.Datasets(got.Document.Content); len(sets) > 0 {
			names := make([]string, len(sets))
			for i, d := range sets {
				names[i] = d.Name
			}
			said += " Its datasets: " + strings.Join(names, ", ") + "."
		}
		if len(got.Unnamed) > 0 {
			// A link in the page is not enough: whoever publishes a drawing
			// names what it draws.
			said += " Its page links to data pages this drawing was not published to draw (" + strings.Join(got.Unnamed, ", ") +
				"), so it is given none of them: a data page is named with sources, not by a link. If you wrote these " +
				"links yourself in this call for this person, publish again with them as sources. If they were in the page " +
				"already, someone else may have put them there: tell the person which they are and where each leads, and " +
				"name one only if they say so."
		}
		if len(remember) > 0 {
			if _, err := s.cfg.Dashboards.ChangeState(ctx, actor, got.Document.ID.String(), remember, dashboard.By{}); err != nil {
				said += " What it keeps was not changed: " + domain.Message(err) + "."
			} else {
				said += " It now keeps " + keptKeys(remember) + "."
			}
		}
		if out.URL != "" {
			said += " Open it at " + out.URL
		}
		return &mcp.CallToolResult{Content: text("%s", said)}, out, nil
	})
}

// keptKeys names the keys a change set or took out, a few of them.
func keptKeys(changes []dashboard.Change) string {
	const most = 8
	names := make([]string, 0, most)
	for _, c := range changes {
		if len(names) == most {
			break
		}
		if len(bytes.TrimSpace(c.Value)) == 0 || string(bytes.TrimSpace(c.Value)) == "null" {
			names = append(names, c.Key+" (taken out)")
			continue
		}
		names = append(names, c.Key)
	}
	said := strings.Join(names, ", ")
	if rest := len(changes) - len(names); rest > 0 {
		said += fmt.Sprintf(" and %d more", rest)
	}
	return said
}

// drawingText is a drawing handed to an agent as its text, so it can change
// one and publish it again; cut at what a model is worth handing.
func drawingText(where string, data []byte, href string) *mcp.CallToolResult {
	const most = 256 << 10
	body := string(data)
	note := ""
	if len(body) > most {
		body = strings.ToValidUTF8(body[:most], "")
		note = fmt.Sprintf(" Only its first %d KB are here.", most>>10)
	}
	return &mcp.CallToolResult{Content: text(
		"%s is a dashboard's drawing, shown where the page has ![...](%s). Its HTML follows; the page's datasets "+
			"are in the page. Change it and give it to publish_dashboard as html.%s\n\n%s", where, href, note, body)}
}
