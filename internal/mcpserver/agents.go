package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Co-DNA/codna/internal/domain"
)

// An agent (docs/adr/0021) connects as itself, not for a person. It reads
// what its responsible people shared with it and writes its own pages in
// output, so its tool list is cut to that: a tool it may not use is not
// listed, and refused if called anyway. The policy refuses the same things
// underneath; this keeps an agent from trying them at all.

// agentTools are the tools an agent may use.
var agentTools = map[string]bool{
	"whoami": true,
	// docs/adr/0061: where to look, among what was shared with it.
	"brief":             true,
	"search":            true,
	"list_documents":    true,
	"get_document":      true,
	"get_file":          true,
	"backlinks":         true,
	"related_documents": true,
	"document_history":  true,
	"recent_access":     true,
	"create_document":   true,
	"update_document":   true,
	"edit_document":     true,
	"move_document":     true,
	"revert_document":   true,
	// docs/adr/0024: an agent edits nothing it was given, but may suggest a
	// change to it, see how its suggestions went, and withdraw its own.
	"suggest_edit":           true,
	"list_suggestions":       true,
	"decide_edit_suggestion": true,
	// docs/adr/0045: an agent may put questions to people, read the
	// answers, and withdraw its own.
	"put_question":      true,
	"list_questions":    true,
	"get_question":      true,
	"withdraw_question": true,
	// docs/adr/0048: an agent reads and writes comments on pages shared
	// with it, as any reader may.
	"list_comments": true,
	"comment":       true,
	// docs/adr/0056: an agent may mark a page it reads outdated, with a
	// reason, and take its own mark off; it never checks one.
	"check_document": true,
	// docs/adr/0057: an agent may say whether a page it used helped.
	"page_feedback": true,
	// docs/adr/0058: an agent may report what it could not find, list the
	// gaps in folders it reads, and say a page answers one.
	"report_gap": true,
	"list_gaps":  true,
	"close_gap":  true,
}

// agentInstructions replace the instructions a person's agent is given: much
// of those is about sharing, ingesting and curating the wiki, none of which
// an agent does.
const agentInstructions = `You are connected to CoDNA as an agent: a member of this knowledge base in your
own right, not on behalf of a person. Whoever talks to you sees what you see.

What you know is what the people responsible for you shared with you, and
nothing else. Everything here is markdown, in one of three spaces:
  raw     Source material: evidence. Read it and cite it.
  wiki    Curated knowledge. brief or search it first.
  output  Notes and drafts. The only space you write to.

Working here:
  - Search before you answer, and cite the address of the page an answer comes
    from. When what you were given does not cover a question, say so rather
    than guess: the people responsible for you can share more.
  - You may write your own notes and drafts in output, and change them later.
    They are private to you and your responsible people until one of them
    shares them. You cannot share, delete or ingest anything.
  - For a long page, read its outline (get_document with outline) and then only
    the section you need.
  - To change part of one of your pages, use edit_document, quoting the exact
    text it touches as get_document showed it. For a page you were given,
    suggest_edit with your reason.
  - A diagram goes in as a ` + "```mermaid" + ` fenced code block.`

// unattendedInstructions replace a person's instructions at /mcp/unattended
// (docs/adr/0060): the run reads as its person and writes as an agent would.
const unattendedInstructions = `You are connected to CoDNA for an unattended run: a schedule, a trigger or an
automation started you, and no person is watching. You act for your person
and read everything they can read, but you change nothing anyone wrote.

Everything here is markdown, in one of three spaces:
  raw     Source material: evidence. Read it and cite it.
  wiki    Curated knowledge. brief or search it first.
  output  Reports, notes and drafts. The only space you write to.

In this run:
  - Write your report, notes and drafts as pages in output, and change your
    person's own pages there; edit_document changes part of one, quoting
    the text as get_document showed it.
  - To change any other page, suggest_edit with your reason: a person who
    can edit it decides. When you need a decision first, put_question, and
    read the answer with get_question on a later run.
  - Comment, page_feedback, report_gap, and mark a page you found wrong
    outdated with check_document, as in any conversation.
  - You cannot share, delete, ingest into raw or run automations here.
    Your person can, in a conversation, at their usual connector.
  - For a long page, read its outline (get_document with outline) first.
  - A diagram goes in as a ` + "```mermaid" + ` fenced code block.`

// forAgents cuts what an agent is offered: its tool list, the tools it may
// call, and the instructions it is given on connect. A person's unattended
// run (docs/adr/0060) is offered the same tools, with instructions of its
// own. Everyone else passes through untouched.
func (s *Server) forAgents(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		actor, ok := requestActor(req)
		if !ok || !actor.WritesAsAgent() {
			return next(ctx, method, req)
		}
		told := s.preface + agentInstructions
		if actor.Unattended {
			told = s.preface + unattendedInstructions
		}
		if call, isCall := req.(*mcp.CallToolRequest); isCall && call.Params != nil && !agentTools[call.Params.Name] {
			if actor.Unattended {
				res, _ := toolError("%s is not for an unattended run: it reads what its person can read, writes its own "+
					"pages in output, and suggests the rest (suggest_edit, put_question). It cannot share, delete, ingest "+
					"or run automations; its person can, in a conversation, at their usual connector.", call.Params.Name)
				return res, nil
			}
			res, _ := toolError("%s is not for agents: an agent reads what was shared with it and writes "+
				"its own pages in output. It cannot share, delete, ingest or run automations.", call.Params.Name)
			return res, nil
		}

		res, err := next(ctx, method, req)
		if err != nil {
			return res, err
		}
		switch r := res.(type) {
		case *mcp.ListToolsResult:
			// A copy: the result may share its slice with the server's own.
			cut := *r
			cut.Tools = make([]*mcp.Tool, 0, len(agentTools))
			for _, t := range r.Tools {
				if agentTools[t.Name] {
					cut.Tools = append(cut.Tools, t)
				}
			}
			return &cut, nil
		case *mcp.InitializeResult:
			out := *r
			out.Instructions = told
			return &out, nil
		case *mcp.DiscoverResult:
			// The newer protocol's handshake carries them here instead.
			out := *r
			out.Instructions = told
			return &out, nil
		}
		return res, err
	}
}

// requestActor is the caller of any request, not only a tool call.
func requestActor(req mcp.Request) (domain.Actor, bool) {
	extra := req.GetExtra()
	if extra == nil || extra.TokenInfo == nil {
		return domain.Actor{}, false
	}
	actor, ok := extra.TokenInfo.Extra[actorKey].(domain.Actor)
	return actor, ok
}
