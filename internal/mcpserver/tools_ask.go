package mcpserver

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Co-DNA/codna/internal/chat"
	"github.com/Co-DNA/codna/internal/domain"
)

// Asking an agent account (docs/adr/0051): one tool, in the chat and over
// MCP, so the same agents are there in every AI tool.

// SetAsking gives the server the chat's service, which asks agents: made
// after the server, since it reaches its tools through it.
func (s *Server) SetAsking(c *chat.Service) { s.asking = c }

// agentsFor is the agents the caller may ask, as the instructions end, or ""
// when there are none: each with what it knows and when to ask it.
func (s *Server) agentsFor(ctx context.Context, req mcp.Request) string {
	actor, ok := requestActor(req)
	if !ok || s.asking == nil || actor.Kind != domain.KindPerson {
		return ""
	}
	agents, all, err := s.asking.AskableListed(ctx, actor)
	if err != nil {
		s.log.Warn("mcp askable agents", "actor", actor.Email, "error", err)
		return ""
	}
	if len(agents) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n\nAgents you may ask with ask_agent, when a question is theirs; each answers from pages this person may not open:")
	for _, a := range agents {
		fmt.Fprintf(&b, "\n  - %s (%s): %s", a.Slug, a.Name, a.About)
	}
	if more := all - len(agents); more > 0 {
		fmt.Fprintf(&b, "\n  - and %d more", more)
	}
	return b.String()
}

type askAgentIn struct {
	Agent    string `json:"agent" jsonschema:"The agent's slug, as the instructions list the agents this person may ask"`
	Question string `json:"question" jsonschema:"The question, in your own words and complete in itself: the agent sees nothing else, not this conversation and not who asks"`
	Exchange string `json:"exchange,omitempty" jsonschema:"To answer a question the agent asked back, the exchange its last answer gave; leave it out to ask afresh"`
}

func (s *Server) addAskAgent() {
	addTool(s, &mcp.Tool{
		Name:  "ask_agent",
		Title: "Ask an agent",
		Description: "Ask an agent account a question it is there to answer, as this person: CoDNA runs " +
			"it on its own model, from the pages shared with it, which the person may not be able to " +
			"open. The agents they may ask are listed in this server's instructions, each with what it " +
			"knows; ask only when a question is one of theirs, or when the person names the agent. " +
			"It reads only, and answers in text naming the pages it used. When it asks something " +
			"back, put that to the person and ask again with its exchange. Its cost is the person's " +
			"chat budget's; it may take tens of seconds.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptrFalse()},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in askAgentIn) (*mcp.CallToolResult, chat.Answer, error) {
		actor, err := actorFrom(req)
		if err != nil {
			res, _ := toolError("%v", err)
			return res, chat.Answer{}, nil
		}
		if s.asking == nil {
			res, _ := toolError("this instance runs no agents")
			return res, chat.Answer{}, nil
		}
		var exchange *uuid.UUID
		if strings.TrimSpace(in.Exchange) != "" {
			id, err := uuid.Parse(strings.TrimSpace(in.Exchange))
			if err != nil {
				res, _ := toolError("exchange is the id an earlier answer gave")
				return res, chat.Answer{}, nil
			}
			exchange = &id
		}
		answer, err := s.asking.Ask(ctx, actor, askScope(req), in.Agent, in.Question, exchange)
		if err != nil {
			res, _ := toolError("%s", describeError("ask "+in.Agent, err))
			return res, chat.Answer{}, nil
		}
		var titles []string
		for _, p := range answer.Pages {
			titles = append(titles, p.Title)
		}
		said := fmt.Sprintf("%s answered", answer.Agent)
		if len(titles) > 0 {
			said += ", from " + strings.Join(titles, ", ")
		}
		return &mcp.CallToolResult{Content: text("%s (exchange %s):\n\n%s", said, answer.Exchange, answer.Text)}, answer, nil
	})
}

// askScope is where an ask is made, and so where its exchange continues: a
// chat's conversation, or else the MCP session.
func askScope(req *mcp.CallToolRequest) string {
	if req.Extra != nil && req.Extra.TokenInfo != nil {
		if scope, ok := req.Extra.TokenInfo.Extra[scopeKey].(string); ok && scope != "" {
			return scope
		}
	}
	if req.Session != nil {
		return "mcp:" + req.Session.ID()
	}
	return "mcp"
}
