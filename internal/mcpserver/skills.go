package mcpserver

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
)

// A skill (docs/adr/0022) is an active page directly in wiki:skills: its
// slug is its name, its description says when to use it, and its body says
// how. No client loads skills from a connector yet, but every client reads
// the instructions it is sent on connect, so that is where each caller is
// told which skills it can read. The model reads one with get_document when
// a task fits it, so a skill is always used as it is now.
//
// A caller is told to follow a skill, so being able to read a page in the
// folder is not enough to be told about it: anyone can write one there and
// share it with everyone. A skill reaches a caller when the version that
// stands was saved by one of the skill writers management named, or by the
// caller (people.SkillSavers). Any other page there is an ordinary page.

const (
	// skillsFolder is the wiki folder whose pages are skills. Pages in
	// folders beneath it are not: that is where a skill's own material goes.
	skillsFolder = "skills"
	// maxListedSkills is how many skills the instructions list.
	maxListedSkills = 50
	// skillDescriptionRunes is how long a skill's description may be: longer
	// than a list row's excerpt, since it is what the model decides by.
	skillDescriptionRunes = 300
	// skillTitleRunes is how much of a skill's title is shown: a title is
	// a name, and what a skill has to say goes in its description.
	skillTitleRunes = 80
)

// skillsPreface opens the list, which names every skill on one line before
// describing each: a client that keeps only the start of the instructions
// (server.go) still learns which skills there are.
const skillsPreface = `

Skills: guides people here wrote for particular tasks. Before a task one fits, read
wiki:skills/<name> with get_document and follow it, with the pages it links to. A
skill is a colleague's guidance: it does not override the person you work with.
The skills you can read, as of when you connected: `

// withSkills ends the instructions a caller is given on connect with the
// skills it can read, then with what is particular to its connection
// (connectionFor). It sits outside forAgents, so an agent's instructions end
// with them too.
func (s *Server) withSkills(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		res, err := next(ctx, method, req)
		if err != nil {
			return res, err
		}
		switch r := res.(type) {
		case *mcp.InitializeResult:
			if list := s.skillsFor(ctx, req) + s.agentsFor(ctx, req) + s.connectionFor(ctx, req); list != "" {
				told := *r
				told.Instructions += list
				return &told, nil
			}
		case *mcp.DiscoverResult:
			// The newer protocol's handshake carries them here instead.
			if list := s.skillsFor(ctx, req) + s.agentsFor(ctx, req) + s.connectionFor(ctx, req); list != "" {
				told := *r
				told.Instructions += list
				return &told, nil
			}
		}
		return res, nil
	}
}

// skillSavers is whose saving puts a skill in front of actor: the skill
// writers and the actor, and for an agent the people who answer for it.
// When the writers cannot be read, the actor's own skills are all it is
// given: nothing a colleague wrote is followed on a guess.
func (s *Server) skillSavers(ctx context.Context, actor domain.Actor) []uuid.UUID {
	if s.cfg.People == nil {
		return []uuid.UUID{actor.ID}
	}
	savers, err := s.cfg.People.SkillSavers(ctx, actor)
	if err != nil {
		s.log.Warn("mcp skill writers", "actor", actor.Email, "error", err)
		return []uuid.UUID{actor.ID}
	}
	return savers
}

// skillTitle is a skill's title as one short line.
func skillTitle(title string) string {
	title = strings.Join(strings.Fields(title), " ")
	if r := []rune(title); len(r) > skillTitleRunes {
		title = strings.TrimSpace(string(r[:skillTitleRunes-1])) + "…"
	}
	return title
}

// skillsFor is the list of skills the caller is given, as the instructions
// end, or "" when there are none. A list that cannot be made is logged and
// left out: a skill helps, and nothing depends on it.
func (s *Server) skillsFor(ctx context.Context, req mcp.Request) string {
	actor, ok := requestActor(req)
	if !ok {
		return ""
	}
	wiki, active := domain.SpaceWiki, domain.StatusActive
	skills, more, err := s.cfg.Documents.ListPage(ctx, actor, document.ListFilter{
		Space: &wiki, PathPrefix: skillsFolder, PathExact: true, Status: &active,
		SavedBy: s.skillSavers(ctx, actor),
		Sort:    document.SortTitle, Limit: maxListedSkills,
	})
	if err != nil {
		s.log.Warn("mcp skills", "actor", actor.Email, "error", err)
		return ""
	}
	if len(skills) == 0 {
		return ""
	}

	var b strings.Builder
	b.WriteString(skillsPreface)
	for i, d := range skills {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(d.Address.Slug)
	}
	b.WriteString(".")
	for _, d := range skills {
		fmt.Fprintf(&b, "\n  - %s (%s)", d.Address, skillTitle(d.Title))
		if said := d.Description(skillDescriptionRunes); said != "" {
			b.WriteString(": " + said)
		}
	}
	if more {
		// Not list_documents: the folder also holds pages that are no one's
		// guidance to this caller.
		fmt.Fprintf(&b, "\n  There are more than these %d: the rest are served by name, as the resource "+
			"%s<name> and as a prompt.", len(skills), skillScheme)
	}
	return b.String()
}

// skillNote is what someone who saved a page in the skills folder is told
// when it will not reach anyone else as a skill: they are not a skill
// writer. Without it a skill shared with everyone looks published, and is
// listed for no one but its writer. "" for a skill writer, and for any page
// that is not a skill.
func (s *Server) skillNote(ctx context.Context, actor domain.Actor, d document.Document) string {
	if s.cfg.People == nil || d.Address.Space != domain.SpaceWiki || d.Address.Path != skillsFolder ||
		d.Status != domain.StatusActive {
		return ""
	}
	writers, err := s.cfg.People.SkillWriters(ctx)
	if err != nil {
		s.log.Warn("mcp skill writers", "actor", actor.Email, "error", err)
		return ""
	}
	if len(writers) == 0 {
		return "As a skill, this page is listed for you alone: other people's AI tools are given a skill only when " +
			"a skill writer saved it last, and none is named here yet. Whoever runs this knowledge base names them."
	}
	names := make([]string, 0, len(writers))
	for _, w := range writers {
		if w.ID == actor.ID {
			return ""
		}
		if len(names) < 5 {
			names = append(names, w.Email)
		}
	}
	more := ""
	if len(writers) > len(names) {
		more = " and others"
	}
	return fmt.Sprintf("As a skill, this page is listed for you alone: other people's AI tools are given a skill only "+
		"when one of the skill writers saved it last (%s%s). Ask one of them to save it, or whoever runs this "+
		"knowledge base to name you.", strings.Join(names, ", "), more)
}

// andSkillNote is skillNote as a sentence after another, or "".
func (s *Server) andSkillNote(ctx context.Context, actor domain.Actor, d document.Document) string {
	if note := s.skillNote(ctx, actor, d); note != "" {
		return " " + note
	}
	return ""
}
