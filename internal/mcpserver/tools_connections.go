package mcpserver

import (
	"context"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Co-DNA/codna/internal/connection"
)

// What a script may reach outside CoDNA (docs/adr/0023, docs/adr/0025). The
// instance's management switches each capability on and makes the instance's
// connections; people make their own, when management lets them, and share
// them for use. An agent writing a script has to know which its person may use
// and how a script names each, or it writes a post that is refused on every
// run. No tool makes a connection or changes its secret: a secret never passes
// through a conversation.

type listConnectionsIn struct{}

type capabilitiesOut struct {
	Connections bool `json:"connections" jsonschema:"Scripts may post to the connections below"`
	Email       bool `json:"email" jsonschema:"Scripts may email the instance's members"`
	Model       bool `json:"model" jsonschema:"Scripts may ask a model"`
}

type connectionOut struct {
	Name        string `json:"name" jsonschema:"How a script names it: its name, or owner/name or instance/name when that alone would mean another"`
	Owner       string `json:"owner,omitempty" jsonschema:"Whose it is: a person's email when it is theirs or shared with them; empty for the instance's"`
	Yours       bool   `json:"yours,omitempty" jsonschema:"It is this person's own, which they may share"`
	Kind        string `json:"kind" jsonschema:"webhook: the payload is sent as JSON. slack: a string is sent as the message, an object as it is. teams: a Teams channel, through its workflow; a string, or { title, text, url, button }, is posted as a card with a button opening url. claude-routine: starts a run of a Claude routine, given the payload as its text (a string as it is, anything else as JSON); each post starts one run. http, postgres and jira are sources, read by a script's inputs export before it runs: an http source a JSON API (path, query, method, body), a postgres source a database (sql, params), read only, a jira source a Jira site (jql, fields, max; or path, query). incoming: other apps send to its address, and an automation listens to it"`
	Host        string `json:"host" jsonschema:"Where it posts; empty for an incoming one"`
	Description string `json:"description,omitempty" jsonschema:"What it is for and what it expects, from whoever made it"`
	Example     string `json:"example,omitempty" jsonschema:"A payload it takes, as JSON; for an incoming one, what its app sends"`
	Call        string `json:"call" jsonschema:"How a script posts to it, or for a source how its inputs export reads it, or for an incoming one how an automation listens"`
	// Methods are what a script may send an API connection, and Headers
	// its plain headers (docs/adr/0028).
	Methods []string          `json:"methods,omitempty" jsonschema:"An http connection: the methods actions.call may send it, as its owner allows; empty, it is only read"`
	Headers map[string]string `json:"headers,omitempty" jsonschema:"Plain headers sent with every read and call"`
	// SignedInAs is whose account a connection that signs in with OAuth acts
	// as (docs/adr/0032), and NeedsSignIn why it can't be used until its
	// owner signs it in again.
	SignedInAs  string `json:"signed_in_as,omitempty" jsonschema:"It signs in with OAuth, as this account: reads and calls act as them"`
	NeedsSignIn string `json:"needs_sign_in,omitempty" jsonschema:"It can't be used until its owner signs it in again on the Connections page, and why"`
	// Signature is what an incoming connection checks requests with.
	Signature string `json:"signature,omitempty" jsonschema:"An incoming connection: the signature it checks (github, stripe, standard-webhooks or hmac-sha256), set on its page with the app's secret; empty, the address alone is the credential"`
	// LatestRequest is what last arrived at an incoming connection of the
	// person's own, its body cut short: what a script is written for.
	LatestRequest *requestOut `json:"latest_request,omitempty" jsonschema:"An incoming connection of this person's own: the last request it took, as a script gets it in event.request"`
}

type requestOut struct {
	At          string            `json:"at"`
	Method      string            `json:"method"`
	ContentType string            `json:"contentType,omitempty"`
	Query       map[string]string `json:"query"`
	Headers     map[string]string `json:"headers"`
	Body        any               `json:"body,omitempty"`
	Text        string            `json:"text,omitempty"`
	// Cut says the body was longer than an agent is shown, and Text holds
	// its start.
	Cut bool `json:"cut,omitempty"`
}

// shownRequestBytes is how much of a request's body an agent is shown.
const shownRequestBytes = 16 << 10

func viewRequestOut(r connection.ReceivedRequest) *requestOut {
	out := &requestOut{
		At: r.At.UTC().Format("2006-01-02T15:04:05Z"), Method: r.Method, ContentType: r.ContentType,
		Query: r.Query, Headers: r.Headers, Body: payloadOf(r.Body), Text: r.Text,
	}
	if len(r.Body) > shownRequestBytes {
		out.Text, out.Body, out.Cut = string(r.Body[:shownRequestBytes]), nil, true
	}
	if len(out.Text) > shownRequestBytes {
		out.Text, out.Cut = out.Text[:shownRequestBytes], true
	}
	return out
}

type listConnectionsOut struct {
	Capabilities capabilitiesOut `json:"capabilities"`
	Connections  []connectionOut `json:"connections"`
	MayMake      bool            `json:"may_make" jsonschema:"This person may make connections of their own, on CoDNA's Connections page"`
	Page         string          `json:"page,omitempty" jsonschema:"Where they make one and paste its secret"`
}

func (s *Server) addListConnections() {
	addTool(s, &mcp.Tool{
		Name:  "list_connections",
		Title: "What an automation may reach outside CoDNA",
		Description: "List what this person's automations may reach outside CoDNA: the capabilities " +
			"managers switched on, and the connections their scripts may use, each with whose it is, what it is for, an example and the exact call. Read it before writing a script that posts, emails, reads, calls or imports. A " +
			"script names a connection, never its URL. When one is missing and the person may make " +
			"their own, send them to the page it names, never here.\n\n" +
			"Sources (kinds http and postgres) are read BEFORE a run: the script also exports\n" +
			"  export function inputs({ event }) { return { ads: source('ads', { path: '/v1/stats', " +
			"query: { day } }), spend: source('db', { sql: 'select … $1', params: [day] }) } }\n" +
			"and its default export gets inputs.ads.data (JSON), inputs.spend.rows, or inputs.x.error " +
			"when that read failed. An http read may POST a body. A dry run " +
			"reads nothing. Per run: 10 reads, 30s, 5MB and 10,000 rows each.\n\n" +
			"Calls: an http or jira connection whose methods its owner allows is also written, AFTER the run: " +
			"actions.call('crm', { method: 'PATCH', path: '/deals/1', query, body (JSON) or form, " +
			"headers }, { then }), in order. With then (any JSON), the answer runs this " +
			"automation again: event.type 'call.answered', event.answer { status, data | text | error }, " +
			"event.then. 20 calls a run, 256KB each, 10 steps a chain. codna.mediaLink(page, { expires: " +
			"'2h', as: actor }) is a stand-in for a link to a recording page: in a call's body or query it is sent " +
			"as a link, good 5m to 6h.\n\n" +
			"Files: actions.import('studio', { path, query, into: 'raw:folder', title, tags }, { then }) " +
			"GETs audio or video from an http connection AFTER the run and keeps it as a recording; " +
			"then's event.answer has address. 5 a run.\n\n" +
			"Incoming (kind incoming): other apps POST to its address, which the person copies " +
			"from its page, never here. An automation listens with create_automation from: name; " +
			"its script gets event.request { from, method, contentType, query, headers, body, text }, " +
			"body the JSON or a form's fields. latest_request is what last arrived: try the script on it.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in listConnectionsIn) (*mcp.CallToolResult, listConnectionsOut, error) {
		actor, err := actorFrom(req)
		if err != nil {
			res, _ := toolError("%v", err)
			return res, listConnectionsOut{}, nil
		}
		if s.cfg.Connections == nil {
			res, _ := toolError("This server does not post to connections.")
			return res, listConnectionsOut{}, nil
		}
		caps, err := s.cfg.Connections.Capabilities(ctx)
		if err != nil {
			res, _ := toolError("%s", describeError("read what automations may reach", err))
			return res, listConnectionsOut{}, nil
		}
		list, err := s.cfg.Connections.List(ctx, actor)
		if err != nil {
			res, _ := toolError("%s", describeError("list connections", err))
			return res, listConnectionsOut{}, nil
		}

		out := listConnectionsOut{
			Capabilities: capabilitiesOut{Connections: caps.Connections, Email: caps.Email, Model: caps.Model},
			Connections:  make([]connectionOut, 0, len(list)),
		}
		var lines []string
		for _, c := range list {
			o := connectionOut{
				Name: c.Ref, Kind: c.Kind, Host: c.Host, Description: c.Description,
				Example: c.Example, Call: c.Call(), Methods: c.Methods,
				SignedInAs: c.OAuthAccount, NeedsSignIn: c.NeedsSignIn,
			}
			if len(c.PlainHeaders) > 0 {
				o.Headers = c.PlainHeaders
			}
			whose := "the instance's"
			if c.Owner != nil {
				o.Owner, o.Yours = c.Owner.Email, c.Owner.ID == actor.ID
				whose = c.Owner.Email + "'s"
				if o.Yours {
					whose = "yours"
				}
			}
			if c.Kind == connection.KindIncoming {
				o.Signature = c.Signature
				if o.Yours {
					if got, err := s.cfg.Connections.Requests(ctx, actor, c.ID.String(), 0); err == nil {
						for _, r := range got {
							if r.Status == 202 {
								o.LatestRequest = viewRequestOut(r)
								break
							}
						}
					}
				}
				out.Connections = append(out.Connections, o)
				arrived := ""
				if o.Yours {
					arrived = ", nothing sent yet"
					if o.LatestRequest != nil {
						arrived = ", last sent " + o.LatestRequest.At
					}
				}
				lines = append(lines, fmt.Sprintf("  %s (incoming, %s%s): %s", c.Ref, whose, arrived, c.Call()))
				continue
			}
			out.Connections = append(out.Connections, o)
			lines = append(lines, fmt.Sprintf("  %s (%s, %s, posts to %s): %s", c.Ref, c.Kind, whose, c.Host, c.Call()))
		}
		policy, err := s.cfg.Connections.Policy(ctx)
		if err != nil {
			res, _ := toolError("%s", describeError("read who may make connections", err))
			return res, listConnectionsOut{}, nil
		}
		out.MayMake = policy.Members && !actor.IsManagement() && !actor.IsAgent()
		if out.MayMake && s.cfg.PublicURL != "" {
			out.Page = strings.TrimRight(s.cfg.PublicURL, "/") + "/connections"
		}

		var summary string
		switch {
		case !caps.Connections:
			summary = "Connections are switched off on this instance: a script cannot post anywhere."
		case len(list) == 0:
			summary = "Connections are switched on, but there are none this person may use yet."
		default:
			summary = fmt.Sprintf("%d connection(s) a script may post to:\n%s", len(list), strings.Join(lines, "\n"))
		}
		switch {
		case out.MayMake && out.Page != "":
			summary += "\nThis person may make their own connections, and share them, at " + out.Page + "."
		case out.MayMake:
			summary += "\nThis person may make their own connections, and share them, on CoDNA's Connections page."
		case !actor.IsManagement():
			summary += "\nOnly this instance's managers make connections here; ask them for one that is missing."
		}
		if caps.Email {
			summary += "\nEmail is switched on: actions.email(principal, subject, body) reaches members " +
				"only -- an address, 'me', 'group:slug' or 'everyone' -- in plain text, at most 100 a day."
		}
		var off []string
		if !caps.Email {
			off = append(off, "email")
		}
		if caps.Model {
			summary += "\nAsking a model is switched on: list_models says which, and how to ask."
		} else {
			off = append(off, "asking a model")
		}
		if len(off) > 0 {
			summary += "\nNot switched on here: " + strings.Join(off, ", ") + "."
		}
		return &mcp.CallToolResult{Content: text("%s", summary)}, out, nil
	})
}

type shareConnectionIn struct {
	Connection string `json:"connection" jsonschema:"One of this person's own connections, by name or id"`
	With       string `json:"with" jsonschema:"A person's email, group:slug, or everyone"`
	Permission string `json:"permission,omitempty" jsonschema:"see: they read the pages holding its data, such as a dashboard it refreshes; use (the default): their scripts may name it too"`
}

type unshareConnectionIn struct {
	Connection string `json:"connection" jsonschema:"One of this person's own connections, by name or id"`
	With       string `json:"with" jsonschema:"A person's email, group:slug, or everyone"`
}

type shareConnectionOut struct {
	Connection string   `json:"connection"`
	SharedWith []string `json:"shared_with" jsonschema:"Everyone it is shared with now, besides its owner, each with what it allows: see or use"`
}

// addShareConnection lets a person share a connection of their own, so their
// team's scripts use it without making their own, or stop sharing it.
func (s *Server) addShareConnection() {
	run := func(ctx context.Context, req *mcp.CallToolRequest, in shareConnectionIn, share bool) (*mcp.CallToolResult, shareConnectionOut, error) {
		actor, err := actorFrom(req)
		if err != nil {
			res, _ := toolError("%v", err)
			return res, shareConnectionOut{}, nil
		}
		if s.cfg.Connections == nil {
			res, _ := toolError("This server does not post to connections.")
			return res, shareConnectionOut{}, nil
		}
		verb := "share"
		if share {
			_, err = s.cfg.Connections.Share(ctx, actor, in.Connection, in.With, in.Permission)
		} else {
			verb = "unshare"
			err = s.cfg.Connections.Unshare(ctx, actor, in.Connection, in.With)
		}
		if err != nil {
			res, _ := toolError("%s", describeError(verb+" "+in.Connection, err))
			return res, shareConnectionOut{}, nil
		}
		c, err := s.cfg.Connections.Get(ctx, actor, in.Connection)
		if err != nil {
			res, _ := toolError("%s", describeError("read "+in.Connection, err))
			return res, shareConnectionOut{}, nil
		}
		out := shareConnectionOut{Connection: c.Name, SharedWith: make([]string, 0, len(c.Shared))}
		for _, g := range c.Shared {
			out.SharedWith = append(out.SharedWith, g.Ref()+" ("+g.Permission+")")
		}
		done := "Shared " + c.Name + " with " + in.With + ", who is told"
		if share && in.Permission == connection.ShareSee {
			done = "Shared " + c.Name + " with " + in.With + " to see its data, in the pages holding it; they are told"
		}
		if !share {
			done = "Stopped sharing " + c.Name + " with " + in.With + ", who is told; the pages holding its data are " +
				"hidden from them, and their scripts naming it are refused from their next run"
		}
		with := "nobody else"
		if len(out.SharedWith) > 0 {
			with = strings.Join(out.SharedWith, ", ")
		}
		return &mcp.CallToolResult{Content: text("%s. It is shared with %s.", done, with)}, out, nil
	}
	addTool(s, &mcp.Tool{
		Name:  "share_connection",
		Title: "Let others use a connection of mine",
		Description: "Let a person or a group see the data of one of this person's own connections, or use it. " +
			"A page an automation wrote that connection's data into, such as a dashboard it refreshes, is read " +
			"only by those it is shared with, whoever the page is shared with. Share it to see for that; to " +
			"use, so their scripts name it too. Only its owner changes it, and nobody reads its secret. Those " +
			"it is shared with are told. Share only when the person asks.",
		Annotations: &mcp.ToolAnnotations{IdempotentHint: true},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in shareConnectionIn) (*mcp.CallToolResult, shareConnectionOut, error) {
		return run(ctx, req, in, true)
	})
	addTool(s, &mcp.Tool{
		Name:  "unshare_connection",
		Title: "Stop others using a connection of mine",
		Description: "Stop a person or a group seeing or using one of this person's own connections. They are " +
			"told; the pages holding its data are hidden from them, and their scripts naming it are refused " +
			"from their next run.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptrTrue(), IdempotentHint: true},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in unshareConnectionIn) (*mcp.CallToolResult, shareConnectionOut, error) {
		return run(ctx, req, shareConnectionIn{Connection: in.Connection, With: in.With}, false)
	})
}
