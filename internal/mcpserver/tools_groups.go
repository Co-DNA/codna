package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Groups are read-only over MCP on purpose.
//
// An agent needs to know a group exists and how large it is, because "share
// this with the ops team" is a thing people say and the agent has to resolve
// it. Creating groups and moving people between them is management's: it
// changes what a named group means, and every past grant to that name silently
// changes with it. That belongs to the organisation's managers, not to an
// agent acting for one person.

type groupOut struct {
	ID      string `json:"id"`
	Slug    string `json:"slug" jsonschema:"Use this when sharing: 'group:ops'"`
	Name    string `json:"name"`
	Members int64  `json:"member_count"`
}

type listGroupsOut struct {
	Groups []groupOut `json:"groups"`
	// MyGroups is the subset this person belongs to, which is the answer to
	// "why can I see this?" when a grant was made to a group rather than to
	// them.
	MyGroups []groupOut `json:"my_groups"`
}

func (s *Server) addListGroups() {
	addTool(s, &mcp.Tool{
		Name:  "list_groups",
		Title: "Teams that can be shared with",
		Description: "List the groups in this organisation and which of them this person belongs " +
			"to. Use it to resolve a name someone says out loud -- \"share this with the ops " +
			"team\" -- into the 'group:<slug>' that share_document takes, and to check how many " +
			"people that actually is before proposing it. 'everyone' is the whole organisation. " +
			"Creating groups and changing who is in them is done by the organisation's managers, " +
			"not here.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true},
	}, func(ctx context.Context, req *mcp.CallToolRequest, _ emptyIn) (*mcp.CallToolResult, listGroupsOut, error) {
		actor, err := actorFrom(req)
		if err != nil {
			res, _ := toolError("%v", err)
			return res, listGroupsOut{}, nil
		}

		all, err := s.cfg.People.ListGroups(ctx, actor)
		if err != nil {
			res, _ := toolError("%s", describeError("list groups", err))
			return res, listGroupsOut{}, nil
		}
		mine, err := s.cfg.People.MyGroups(ctx, actor)
		if err != nil {
			res, _ := toolError("%s", describeError("list your groups", err))
			return res, listGroupsOut{}, nil
		}

		out := listGroupsOut{
			Groups:   make([]groupOut, 0, len(all)),
			MyGroups: make([]groupOut, 0, len(mine)),
		}
		for _, g := range all {
			out.Groups = append(out.Groups, groupOut{
				ID: g.ID.String(), Slug: g.Slug, Name: g.Name, Members: g.MemberCount,
			})
		}
		for _, g := range mine {
			out.MyGroups = append(out.MyGroups, groupOut{
				ID: g.ID.String(), Slug: g.Slug, Name: g.Name, Members: g.MemberCount,
			})
		}

		return &mcp.CallToolResult{
			Content: text("%d group(s); this person belongs to %d.", len(out.Groups), len(out.MyGroups)),
		}, out, nil
	})
}
