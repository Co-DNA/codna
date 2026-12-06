package mcpserver

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/question"
	"github.com/Co-DNA/codna/internal/search"
)

// A brief (docs/adr/0061) is one call that says where to look. With no
// subject it is where things stand for the caller: what the knowledge base
// holds that they can read, what waits on them, what changed lately. With a
// subject it is the pages on it, the wiki's first, then the sources and
// reports, and what links to the best one.
//
// It carries no page's text beyond what search and a listing already show,
// so it opens no page: reading one is still get_document, which is what the
// read audit counts (docs/adr/0033).

const (
	// briefFolders is how many top folders of the wiki a brief names.
	briefFolders = 15
	// briefChanged is how many lately changed pages a brief lists.
	briefChanged = 8
	// briefPages is how many wiki pages a brief on a subject lists, and
	// briefSources how many from raw and from output each.
	briefPages   = 5
	briefSources = 3
	// briefLinks is how many pages linking to the best one it names.
	briefLinks = 5
	// waitingLimit bounds each kind of thing counted as waiting; at it, the
	// count is "that many or more".
	waitingLimit = 50
)

type briefIn struct {
	About string `json:"about,omitempty" jsonschema:"A subject in a few words: a customer, a project, a system, a policy. Leave it out for where things stand for this person: what is here, what waits on them, what changed lately."`
}

type briefFolderOut struct {
	Folder string `json:"folder" jsonschema:"A top folder of the wiki, as wiki:sales"`
	Pages  int64  `json:"pages" jsonschema:"Pages this person can read in it and beneath"`
}

// holdsOut is what the knowledge base holds that the caller can read.
type holdsOut struct {
	Wiki    int64            `json:"wiki" jsonschema:"Wiki pages this person can read"`
	Raw     int64            `json:"raw"`
	Output  int64            `json:"output"`
	Folders []briefFolderOut `json:"folders" jsonschema:"The wiki's top folders, the fullest first"`
	// MoreFolders is how many top folders were left off the list.
	MoreFolders int `json:"more_folders,omitempty"`
}

// briefWaitingOut counts what waits on the caller; pending_decisions lists it.
type briefWaitingOut struct {
	Links           int `json:"links" jsonschema:"Links in their pages whose target moved or was deleted"`
	LinkSuggestions int `json:"link_suggestions"`
	EditSuggestions int `json:"edit_suggestions" jsonschema:"Changes suggested to pages they can edit"`
	Questions       int `json:"questions" jsonschema:"Questions put to them, which they answer in the web pages"`
	Comments        int `json:"comments" jsonschema:"Open comments that mention them"`
}

// said is the count in words, one part per kind that has any.
func (w briefWaitingOut) said() string {
	var parts []string
	add := func(n int, one, many string) {
		switch {
		case n == 1:
			parts = append(parts, "1 "+one)
		case n >= waitingLimit:
			parts = append(parts, fmt.Sprintf("%d or more %s", n, many))
		case n > 1:
			parts = append(parts, fmt.Sprintf("%d %s", n, many))
		}
	}
	add(w.Questions, "question", "questions")
	add(w.EditSuggestions, "suggested change", "suggested changes")
	add(w.Comments, "comment that mentions them", "comments that mention them")
	add(w.Links, "link to fix", "links to fix")
	add(w.LinkSuggestions, "proposed link", "proposed links")
	return strings.Join(parts, ", ")
}

type briefPageOut struct {
	Address string `json:"address"`
	Title   string `json:"title"`
	Snippet string `json:"snippet,omitempty" jsonschema:"Matching text with the match marked; absent in a list of changed pages"`
	Updated string `json:"updated_at,omitempty"`
	Check   string `json:"check,omitempty" jsonschema:"A wiki page's check: checked, expired or outdated; absent when unchecked"`
}

type briefOut struct {
	For   string `json:"for" jsonschema:"Who this session acts for"`
	About string `json:"about,omitempty"`

	// Where things stand, when no subject was given.
	Holds   *holdsOut        `json:"holds,omitempty"`
	Waiting *briefWaitingOut `json:"waiting,omitempty"`
	Changed []briefPageOut   `json:"changed" jsonschema:"Wiki pages changed most lately, newest first"`

	// On a subject.
	Pages      []briefPageOut `json:"pages" jsonschema:"Wiki pages on the subject, best first: where the answer should be"`
	Sources    []briefPageOut `json:"sources" jsonschema:"Raw material on it: evidence to cite"`
	Reports    []briefPageOut `json:"reports" jsonschema:"Pages in output on it"`
	LinkedFrom []briefPageOut `json:"linked_from" jsonschema:"Pages that link to the first wiki page, which depend on it or build on it"`
}

func (s *Server) addBrief() {
	addTool(s, &mcp.Tool{
		Name:  "brief",
		Title: "Where to look",
		Description: "One call that says where to look. With no subject: where things stand for this " +
			"person -- what the knowledge base holds that they can read, folder by folder, what " +
			"waits on them (pending_decisions lists it), and the wiki pages changed most lately. " +
			"Worth calling once at the start of a conversation about the company's work. With " +
			"about: the wiki pages on that subject, best first, each with its check, then the raw " +
			"sources and the reports in output on it, and what links to the best page. It shows " +
			"no page's text beyond the matching line: read what you need with get_document. " +
			"When it finds nothing on a subject, say so rather than guess.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in briefIn) (*mcp.CallToolResult, briefOut, error) {
		actor, err := actorFrom(req)
		if err != nil {
			res, _ := toolError("%v", err)
			return res, briefOut{}, nil
		}
		out := briefOut{
			For: actorSaid(actor), About: strings.TrimSpace(in.About),
			Changed: []briefPageOut{}, Pages: []briefPageOut{}, Sources: []briefPageOut{},
			Reports: []briefPageOut{}, LinkedFrom: []briefPageOut{},
		}
		if out.About == "" {
			return s.briefStanding(ctx, actor, out)
		}
		return s.briefAbout(ctx, actor, out)
	})
}

// actorSaid names the caller as a brief and the connect instructions do.
func actorSaid(actor domain.Actor) string {
	if actor.IsAgent() {
		return actor.Name + ", an agent"
	}
	if actor.Name != "" && actor.Name != actor.Email {
		return actor.Name + " (" + actor.Email + ")"
	}
	return actor.Email
}

// briefStanding is a brief with no subject: what is here, what waits, what
// changed.
func (s *Server) briefStanding(ctx context.Context, actor domain.Actor, out briefOut) (*mcp.CallToolResult, briefOut, error) {
	holds, err := s.holds(ctx, actor)
	if err != nil {
		s.log.Error("mcp brief failed", "error", err)
		res, _ := toolError("Could not read what the knowledge base holds.")
		return res, briefOut{}, nil
	}
	out.Holds = &holds
	waiting := s.waiting(ctx, actor)
	out.Waiting = &waiting

	wiki, active := domain.SpaceWiki, domain.StatusActive
	changed, err := s.cfg.Documents.List(ctx, actor, document.ListFilter{
		Space: &wiki, Status: &active, Sort: document.SortUpdated, Limit: briefChanged,
	})
	if err != nil {
		s.log.Error("mcp brief failed", "error", err)
		res, _ := toolError("Could not list what changed lately.")
		return res, briefOut{}, nil
	}
	spaces := make(map[uuid.UUID]domain.Space, len(changed))
	for _, d := range changed {
		spaces[d.ID] = d.Address.Space
	}
	checks := s.checkStates(ctx, spaces)
	for _, d := range changed {
		out.Changed = append(out.Changed, briefPageOut{
			Address: d.Address.String(), Title: d.Title,
			Updated: d.UpdatedAt.Format(time.RFC3339), Check: checks[d.ID],
		})
	}

	var b strings.Builder
	fmt.Fprintf(&b, "Acting for %s.\n%s", out.For, holds.said())
	if said := waiting.said(); said != "" {
		fmt.Fprintf(&b, "\nWaiting on them: %s. pending_decisions lists them.", said)
	} else {
		b.WriteString("\nNothing waits on them.")
	}
	if len(out.Changed) > 0 {
		b.WriteString("\nChanged most lately in the wiki:")
		for _, p := range out.Changed {
			fmt.Fprintf(&b, "\n  %s  %s", p.Address, p.Title)
		}
	}
	return &mcp.CallToolResult{Content: text("%s", b.String())}, out, nil
}

// briefAbout is a brief on a subject: the pages on it by space, and what
// links to the best wiki page.
func (s *Server) briefAbout(ctx context.Context, actor domain.Actor, out briefOut) (*mcp.CallToolResult, briefOut, error) {
	find := func(space domain.Space, limit int) ([]briefPageOut, []uuid.UUID, error) {
		res, err := s.cfg.Search.Search(ctx, actor, search.Query{
			Text: out.About, Status: domain.StatusActive, Spaces: []domain.Space{space},
			PerPage: limit, Page: 1,
		})
		if err != nil {
			return nil, nil, err
		}
		spaces := make(map[uuid.UUID]domain.Space, len(res.Hits))
		ids := make([]uuid.UUID, 0, len(res.Hits))
		for _, h := range res.Hits {
			id, err := uuid.Parse(h.Document.ID)
			if err != nil {
				id = uuid.Nil
			} else {
				spaces[id] = space
			}
			ids = append(ids, id)
		}
		checks := s.checkStates(ctx, spaces)
		pages := make([]briefPageOut, 0, len(res.Hits))
		for i, h := range res.Hits {
			pages = append(pages, briefPageOut{
				Address: h.Document.Address, Title: h.Document.Title,
				Snippet: h.Snippet, Check: checks[ids[i]],
			})
		}
		return pages, ids, nil
	}

	var err error
	if out.Pages, _, err = find(domain.SpaceWiki, briefPages); err == nil {
		if out.Sources, _, err = find(domain.SpaceRaw, briefSources); err == nil {
			out.Reports, _, err = find(domain.SpaceOutput, briefSources)
		}
	}
	if err != nil {
		s.log.Error("mcp brief failed", "error", err)
		res, _ := toolError("Search is unavailable right now.")
		return res, briefOut{}, nil
	}

	if len(out.Pages) > 0 {
		// What links to the best page; a page that cannot be read any more
		// between the search and here simply has no links to show.
		if links, err := s.cfg.Documents.Backlinks(ctx, actor, out.Pages[0].Address); err == nil {
			spaces := make(map[uuid.UUID]domain.Space, len(links))
			for _, l := range links {
				spaces[l.Document.ID] = l.Document.Address.Space
			}
			checks := s.checkStates(ctx, spaces)
			for _, l := range links {
				if len(out.LinkedFrom) == briefLinks {
					break
				}
				out.LinkedFrom = append(out.LinkedFrom, briefPageOut{
					Address: l.Document.Address.String(), Title: l.Document.Title, Check: checks[l.Document.ID],
				})
			}
		}
	}

	if len(out.Pages)+len(out.Sources)+len(out.Reports) == 0 {
		msg := fmt.Sprintf("Nothing here is about %q, among what %s can read. Say so rather than guess.", out.About, out.For)
		if s.cfg.Gaps != nil {
			msg += " If other words find nothing either, report_gap with the wiki folder it belongs in."
		}
		return &mcp.CallToolResult{Content: text("%s", msg)}, out, nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "On %q:", out.About)
	list := func(label string, pages []briefPageOut) {
		if len(pages) == 0 {
			return
		}
		fmt.Fprintf(&b, "\n%s:", label)
		for _, p := range pages {
			fmt.Fprintf(&b, "\n  %s  %s", p.Address, p.Title)
			if p.Check != "" {
				fmt.Fprintf(&b, " (%s)", p.Check)
			}
		}
	}
	list("Wiki", out.Pages)
	list("Raw", out.Sources)
	list("Output", out.Reports)
	list("Linking to "+firstAddress(out.Pages), out.LinkedFrom)
	if len(out.Pages) == 0 {
		b.WriteString("\nNo wiki page is about it yet: what is known is in the sources above.")
	}
	return &mcp.CallToolResult{Content: text("%s", b.String())}, out, nil
}

func firstAddress(pages []briefPageOut) string {
	if len(pages) == 0 {
		return ""
	}
	return pages[0].Address
}

// holds counts what the actor can read in each space, and names the wiki's
// top folders, the fullest first.
func (s *Server) holds(ctx context.Context, actor domain.Actor) (holdsOut, error) {
	out := holdsOut{Folders: []briefFolderOut{}}
	for _, space := range []domain.Space{domain.SpaceWiki, domain.SpaceRaw, domain.SpaceOutput} {
		tree, err := s.cfg.Documents.Tree(ctx, actor, space, "")
		if err != nil {
			return holdsOut{}, err
		}
		total := int64(len(tree.Documents))
		for _, f := range tree.Folders {
			total += f.Documents
		}
		switch space {
		case domain.SpaceWiki:
			out.Wiki = total
			folders := make([]briefFolderOut, 0, len(tree.Folders))
			for _, f := range tree.Folders {
				folders = append(folders, briefFolderOut{Folder: "wiki:" + f.Path, Pages: f.Documents})
			}
			// The fullest first, and by name among equals, so the list is
			// the same each time.
			sortFolders(folders)
			if len(folders) > briefFolders {
				out.MoreFolders = len(folders) - briefFolders
				folders = folders[:briefFolders]
			}
			out.Folders = folders
		case domain.SpaceRaw:
			out.Raw = total
		case domain.SpaceOutput:
			out.Output = total
		}
	}
	return out, nil
}

func sortFolders(folders []briefFolderOut) {
	sort.Slice(folders, func(i, j int) bool {
		if folders[i].Pages != folders[j].Pages {
			return folders[i].Pages > folders[j].Pages
		}
		return folders[i].Folder < folders[j].Folder
	})
}

// said is what the knowledge base holds, in a sentence or two.
func (h holdsOut) said() string {
	if h.Wiki+h.Raw+h.Output == 0 {
		return "Nothing here can be read on this connection yet."
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Readable here: %s in the wiki, %d in raw and %d in output.", pagesSaid(h.Wiki), h.Raw, h.Output)
	if len(h.Folders) > 0 {
		b.WriteString(" The wiki's folders: ")
		for i, f := range h.Folders {
			if i > 0 {
				b.WriteString(", ")
			}
			fmt.Fprintf(&b, "%s (%d)", strings.TrimPrefix(f.Folder, "wiki:"), f.Pages)
		}
		if h.MoreFolders > 0 {
			fmt.Fprintf(&b, ", and %d more", h.MoreFolders)
		}
		b.WriteString(".")
	}
	return b.String()
}

func pagesSaid(n int64) string {
	if n == 1 {
		return "1 page"
	}
	return fmt.Sprintf("%d pages", n)
}

// waiting counts what waits on the actor, as pending_decisions lists it. A
// kind that cannot be counted is logged and counted as none: a brief says
// where to look, and nothing is decided from it.
func (s *Server) waiting(ctx context.Context, actor domain.Actor) briefWaitingOut {
	var out briefWaitingOut
	failed := func(what string, err error) {
		s.log.Warn("mcp brief: could not count "+what, "actor", actor.Email, "error", err)
	}
	if s.cfg.Notify != nil {
		if pending, err := s.cfg.Notify.Pending(ctx, actor); err != nil {
			failed("links", err)
		} else {
			out.Links = len(pending)
		}
	}
	if s.cfg.Suggest != nil {
		if links, err := s.cfg.Suggest.Pending(ctx, actor, waitingLimit); err != nil {
			failed("link suggestions", err)
		} else {
			out.LinkSuggestions = len(links)
		}
		if edits, err := s.cfg.Suggest.PendingEdits(ctx, actor, waitingLimit); err != nil {
			failed("suggested changes", err)
		} else {
			out.EditSuggestions = len(edits)
		}
	}
	if s.cfg.Questions != nil {
		if qs, err := s.cfg.Questions.List(ctx, actor, "for_me", question.Waiting, waitingLimit); err != nil {
			failed("questions", err)
		} else {
			out.Questions = len(qs)
		}
	}
	if s.cfg.Comments != nil {
		if mine, err := s.cfg.Comments.Mine(ctx, actor, true, waitingLimit); err != nil {
			failed("comments", err)
		} else {
			for _, m := range mine {
				if m.Kind == "mention" {
					out.Comments++
				}
			}
		}
	}
	return out
}

// connectionPreface opens what a caller is told about its own connection.
const connectionPreface = "\n\nThis connection, as of when you connected: "

// connectionFor ends the instructions a caller is given on connect with what
// is particular to it (docs/adr/0061): who it acts for, what the knowledge
// base holds that they can read, and what waits on them. It comes last, after
// the skills, so a client that keeps only the start of the instructions
// loses this and nothing else; brief says the same, and more, when asked.
// What cannot be made is logged and left out.
func (s *Server) connectionFor(ctx context.Context, req mcp.Request) string {
	actor, ok := requestActor(req)
	if !ok {
		return ""
	}
	holds, err := s.holds(ctx, actor)
	if err != nil {
		s.log.Warn("mcp connection brief", "actor", actor.Email, "error", err)
		return ""
	}
	var b strings.Builder
	b.WriteString(connectionPreface)
	if actor.IsAgent() {
		fmt.Fprintf(&b, "you are %s.", actorSaid(actor))
	} else {
		fmt.Fprintf(&b, "you act for %s.", actorSaid(actor))
	}
	b.WriteString(" " + holds.said())
	if !actor.IsAgent() {
		// An agent has no inbox: nothing is put to it to decide.
		if said := s.waiting(ctx, actor).said(); said != "" {
			fmt.Fprintf(&b, " Waiting on them: %s.", said)
		}
	}
	b.WriteString(" brief says this again as it stands now, or what is here on a subject; when nothing here answers, say so rather than guess.")
	return b.String()
}
