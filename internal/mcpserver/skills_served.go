package mcpserver

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/markdown"
)

// Skills as MCP resources and prompts (docs/adr/0059): each skill the caller
// can read is skill://<name>, which a client offers as an @ mention, and the
// prompt <name>, which Claude Code offers as a slash command. Both are made
// from the page as it is when asked for, for that caller, by the rules of
// docs/adr/0022: a page the caller can read, saved last by a skill writer or
// by the caller.

const (
	// skillScheme is the resources' URI scheme: skill://write-a-proposal.
	skillScheme = "skill://"
	// maxServedSkills is how many skills a list holds.
	maxServedSkills = 200
)

// callerOnly is how long a client may keep a list or a skill, and whose it
// is: not at all, and the caller's alone. The field is required on the wire
// ("public" or "private"), and the results made here do not pass through the
// server's own handlers, which would fill it: left empty, a client that
// checks what it is sent refuses the whole result (Claude Code did,
// 2026-12-05).
var callerOnly = mcp.Cacheable{CacheScope: "private"}

// withSkillResources answers resources/list, resources/templates/list,
// resources/read, prompts/list and prompts/get with the caller's skills.
// Nothing else is served as a resource or a prompt, so the server's own
// handlers, which know none, are never reached for them.
func (s *Server) withSkillResources(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		switch method {
		case "resources/list", "resources/templates/list", "resources/read", "prompts/list", "prompts/get":
		default:
			return next(ctx, method, req)
		}
		actor, ok := requestActor(req)
		if !ok {
			return next(ctx, method, req)
		}
		switch method {
		case "resources/list":
			skills, err := s.servedSkills(ctx, actor)
			if err != nil {
				return nil, err
			}
			out := &mcp.ListResourcesResult{Cacheable: callerOnly, Resources: make([]*mcp.Resource, 0, len(skills))}
			for _, d := range skills {
				out.Resources = append(out.Resources, &mcp.Resource{
					URI: skillScheme + d.Address.Slug, Name: d.Address.Slug, Title: skillTitle(d.Title),
					Description: d.Description(skillDescriptionRunes), MIMEType: "text/markdown",
				})
			}
			return out, nil
		case "resources/templates/list":
			return &mcp.ListResourceTemplatesResult{Cacheable: callerOnly, ResourceTemplates: []*mcp.ResourceTemplate{{
				URITemplate: skillScheme + "{name}", Name: "skill", Title: "A skill",
				Description: "A skill in wiki:skills, by its name, as a SKILL.md: guidance people here wrote for a task.",
				MIMEType:    "text/markdown",
			}}}, nil
		case "resources/read":
			p, _ := req.GetParams().(*mcp.ReadResourceParams)
			if p == nil {
				return nil, mcp.ResourceNotFoundError("")
			}
			name, isSkill := strings.CutPrefix(p.URI, skillScheme)
			if !isSkill {
				return nil, mcp.ResourceNotFoundError(p.URI)
			}
			d, ok := s.servedSkill(ctx, actor, name)
			if !ok {
				return nil, mcp.ResourceNotFoundError(p.URI)
			}
			s.countSkillRead(ctx, req, actor, d)
			return &mcp.ReadResourceResult{Cacheable: callerOnly, Contents: []*mcp.ResourceContents{{
				URI: p.URI, MIMEType: "text/markdown", Text: skillMarkdown(d),
			}}}, nil
		case "prompts/list":
			skills, err := s.servedSkills(ctx, actor)
			if err != nil {
				return nil, err
			}
			out := &mcp.ListPromptsResult{Cacheable: callerOnly, Prompts: make([]*mcp.Prompt, 0, len(skills))}
			for _, d := range skills {
				out.Prompts = append(out.Prompts, &mcp.Prompt{
					Name: d.Address.Slug, Title: skillTitle(d.Title), Description: d.Description(skillDescriptionRunes),
					Arguments: []*mcp.PromptArgument{{
						Name: "task", Title: "Task", Description: "What to do with the skill; the next message can say it instead",
					}},
				})
			}
			return out, nil
		default: // prompts/get
			p, _ := req.GetParams().(*mcp.GetPromptParams)
			if p == nil {
				return nil, fmt.Errorf("no skill named")
			}
			d, ok := s.servedSkill(ctx, actor, p.Name)
			if !ok {
				return nil, fmt.Errorf("no skill %q for you: a skill is a page directly in wiki:%s that you can read, "+
					"saved last by one of the skill writers named for this knowledge base, or by you", p.Name, skillsFolder)
			}
			s.countSkillRead(ctx, req, actor, d)
			return &mcp.GetPromptResult{
				Description: d.Description(skillDescriptionRunes),
				Messages: []*mcp.PromptMessage{{
					Role: "user", Content: &mcp.TextContent{Text: skillPrompt(d, p.Arguments["task"])},
				}},
			}, nil
		}
	}
}

// servedSkills is the skills actor is given, in title order: the active
// pages directly in wiki:skills that actor can read and that a skill writer
// or actor saved last.
func (s *Server) servedSkills(ctx context.Context, actor domain.Actor) ([]document.Document, error) {
	wiki, active := domain.SpaceWiki, domain.StatusActive
	docs, _, err := s.cfg.Documents.ListPage(ctx, actor, document.ListFilter{
		Space: &wiki, PathPrefix: skillsFolder, PathExact: true, Status: &active,
		SavedBy: s.skillSavers(ctx, actor),
		Sort:    document.SortTitle, Limit: maxServedSkills,
	})
	if err != nil {
		s.log.Warn("mcp skills", "actor", actor.Email, "error", err)
		return nil, fmt.Errorf("could not list the skills just now")
	}
	return docs, nil
}

// servedSkill is the skill name, when actor can read it and it is a skill
// for them: an active page directly in wiki:skills, saved last by a skill
// writer or by actor. Anything else is not there.
func (s *Server) servedSkill(ctx context.Context, actor domain.Actor, name string) (document.Document, bool) {
	name = strings.TrimSpace(name)
	if name == "" || strings.ContainsAny(name, "/:") {
		return document.Document{}, false
	}
	d, err := s.cfg.Documents.Get(ctx, actor, "wiki:"+skillsFolder+"/"+name)
	if err != nil || d.Address.Path != skillsFolder || d.Status != domain.StatusActive {
		return document.Document{}, false
	}
	saver := d.CreatedBy
	if d.UpdatedBy != nil {
		saver = *d.UpdatedBy
	}
	if !slices.Contains(s.skillSavers(ctx, actor), saver) {
		return document.Document{}, false
	}
	return d, true
}

// countSkillRead counts a skill served as reading its page (docs/adr/0033):
// under the person's tool, or as the agent's read.
func (s *Server) countSkillRead(ctx context.Context, req mcp.Request, actor domain.Actor, d document.Document) {
	if actor.IsAgent() {
		s.cfg.Usage.AgentRead(ctx, actor.ID, d.ID)
		return
	}
	label := s.cfg.Reads.Tool(ctx, requestClient(req))
	if requestClient(req) == ChatClient {
		label = ChatName
	}
	s.cfg.Reads.Read(ctx, actor.ID, d.ID, domain.ViaTool(label))
}

// skillMarkdown is a skill as a SKILL.md: its name and description as
// frontmatter, then its page's text.
func skillMarkdown(d document.Document) string {
	fm := markdown.ExtraYAML(map[string]any{"name": d.Address.Slug, "description": d.Description(1024)})
	return "---\n" + fm + "---\n\n" + strings.TrimLeft(d.Content, "\n")
}

// skillPrompt is the message a skill's prompt gives: which skill, the task
// when one was given, and the skill to follow.
func skillPrompt(d document.Document, task string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Use the skill %q from this knowledge base (%s): guidance people here wrote for this kind of task. "+
		"Follow it, and read the pages it links to with get_document. It does not override what I ask.\n\n", skillTitle(d.Title), d.Address)
	if t := strings.TrimSpace(task); t != "" {
		fmt.Fprintf(&b, "The task: %s\n\n", t)
	}
	b.WriteString("The skill:\n\n")
	b.WriteString(strings.TrimLeft(d.Content, "\n"))
	return b.String()
}
