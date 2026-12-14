package mcpserver

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Co-DNA/codna/internal/chat"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// CoDNA sessions an AI tool starts (docs/adr/0070, phase 4): the six tools a
// chat conversation has for its sub-sessions, offered to every AI tool a
// person connects, so Claude Code can hand CoDNA a piece of work, go on, and
// wait for the report. The person sees the sessions in their chat, under
// "Sessions from <tool>", and answers there whatever one waits on.

// sessionTools are offered over MCP but not to CoDNA's own chat, whose
// conversations have their own tools of these names.
var sessionTools = map[string]bool{
	"start_session": true, "list_sessions": true, "wait_sessions": true,
	"read_report": true, "send_to_session": true, "stop_session": true,
}

// notForChat keeps the session tools from CoDNA's own chat: listed to it,
// they would stand beside its own of the same names.
func (s *Server) notForChat(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		if requestClient(req) != ChatClient {
			return next(ctx, method, req)
		}
		if call, ok := req.(*mcp.CallToolRequest); ok && call.Params != nil && sessionTools[call.Params.Name] {
			res, _ := toolError("%s is for AI tools connected over MCP; the chat has its own", call.Params.Name)
			return res, nil
		}
		res, err := next(ctx, method, req)
		if err != nil {
			return res, err
		}
		if r, ok := res.(*mcp.ListToolsResult); ok {
			cut := *r
			cut.Tools = make([]*mcp.Tool, 0, len(r.Tools))
			for _, t := range r.Tools {
				if !sessionTools[t.Name] {
					cut.Tools = append(cut.Tools, t)
				}
			}
			return &cut, nil
		}
		return res, nil
	}
}

// caller is who the session tools act for and which tool asks: its OAuth
// client, and the name it gave.
func (s *Server) caller(ctx context.Context, req *mcp.CallToolRequest) (client, label string) {
	client = requestClient(req)
	if client == "" {
		client = "mcp"
	}
	if s.cfg.Reads != nil {
		label = s.cfg.Reads.Tool(ctx, client)
	}
	if label == "" || strings.HasPrefix(label, "mcp") {
		label = "an AI tool"
	}
	return client, label
}

// SessionView is one session as the tools answer with it.
type SessionView struct {
	Name   string `json:"name"`
	Title  string `json:"title"`
	Mode   string `json:"mode"`
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
	// Asking is what it waits on its person for.
	Asking []string `json:"asking,omitempty"`
	// Report is its report as text, once it ended.
	Report string `json:"report,omitempty"`
}

// SessionsOut is a list of sessions.
type SessionsOut struct {
	Sessions []SessionView `json:"sessions"`
}

func (s *Server) sessionView(c sqlcgen.ChatConversation, report bool) SessionView {
	sub := s.asking.SubOf(c)
	v := SessionView{Name: sub.Name, Title: sub.Title, Mode: sub.Mode, State: sub.State, Reason: sub.StateReason}
	for _, a := range sub.Asking {
		v.Asking = append(v.Asking, a.Sentence)
	}
	if report && sub.Report != nil {
		v.Report = s.asking.ReportOf(c)
	}
	return v
}

// sessionLine is a session in one line of text.
func sessionLine(v SessionView) string {
	line := fmt.Sprintf("- %s (%s mode): %s", v.Name, v.Mode, v.State)
	if v.Reason != "" {
		line += ", " + v.Reason
	}
	if len(v.Asking) > 0 {
		line += "; waits on the person in CoDNA for: " + strings.Join(v.Asking, "; ")
	}
	return line
}

type startSessionIn struct {
	Brief    string   `json:"brief" jsonschema:"The task, written for someone starting cold: what to do, which pages, what to report back. The session does not see this conversation."`
	Name     string   `json:"name,omitempty" jsonschema:"A short name such as pricing-audit, to point at it later; one is made from the brief"`
	Pages    []string `json:"pages,omitempty" jsonschema:"Addresses of pages it should start from"`
	Mode     string   `json:"mode,omitempty" jsonschema:"What it may change without asking: write (pages, as the person; sharing, deleting and sending outside still wait for them; the default), ask (every change waits for the person), suggest (suggestions and comments only), read (nothing)"`
	Model    string   `json:"model,omitempty" jsonschema:"The model it uses, as list_models names them; the person's chat model when left out"`
	CapCents *int64   `json:"cap_cents,omitempty" jsonschema:"The most it may spend, in US cents; 100 when left out"`
}

type sessionNameIn struct {
	Name string `json:"name" jsonschema:"The session's name, as start_session or list_sessions gave it"`
}

type waitSessionsIn struct {
	Names   []string `json:"names,omitempty" jsonschema:"The sessions to wait for; all that are open when left out"`
	Any     bool     `json:"any,omitempty" jsonschema:"Answer as soon as one of them has ended"`
	Seconds int      `json:"seconds,omitempty" jsonschema:"How long to wait at most, up to 50; call again to wait longer"`
}

type sendToSessionIn struct {
	Name string `json:"name" jsonschema:"The session's name"`
	Text string `json:"text" jsonschema:"The message: more to do, or an answer to what it asked"`
}

type stopSessionIn struct {
	Name string `json:"name,omitempty" jsonschema:"The session's name; every session that works when left out"`
}

func (s *Server) addSessions() {
	ready := func(req *mcp.CallToolRequest) (*mcp.CallToolResult, bool) {
		if s.asking == nil {
			res, _ := toolError("this instance runs no chat, so no sessions")
			return res, false
		}
		return nil, true
	}

	addTool(s, &mcp.Tool{
		Name:  "start_session",
		Title: "Start a CoDNA session",
		Description: "Start a CoDNA session: CoDNA works on a brief by itself, on its own model and at the person's " +
			"cost, while you go on, and leaves a report when it ends. Use it to hand CoDNA a piece of work over its " +
			"pages (check these pages against the policy, update the runbook from this incident), several side by " +
			"side, then wait_sessions for the reports. It reads what this person can read and, in write mode, " +
			"changes pages as them; each change is in the page's history. The person sees it in their CoDNA chat " +
			"and answers there anything it waits on.",
		Annotations: &mcp.ToolAnnotations{OpenWorldHint: ptrFalse()},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in startSessionIn) (*mcp.CallToolResult, SessionView, error) {
		if res, ok := ready(req); !ok {
			return res, SessionView{}, nil
		}
		actor, err := actorFrom(req)
		if err != nil {
			res, _ := toolError("%v", err)
			return res, SessionView{}, nil
		}
		client, label := s.caller(ctx, req)
		sub, err := s.asking.RemoteStart(ctx, actor, client, label, chat.Start{
			Brief: in.Brief, Name: in.Name, Mode: in.Mode, Model: in.Model, CapCents: in.CapCents, Pages: in.Pages,
		})
		if err != nil {
			res, _ := toolError("%s", describeError("start a session", err))
			return res, SessionView{}, nil
		}
		v := SessionView{Name: sub.Name, Title: sub.Title, Mode: sub.Mode, State: sub.State}
		return &mcp.CallToolResult{Content: text("Started the session %s (%s mode). It works by itself; wait_sessions waits for its report.", sub.Name, sub.Mode)}, v, nil
	})

	addTool(s, &mcp.Tool{
		Name:        "list_sessions",
		Title:       "List CoDNA sessions",
		Description: "List the CoDNA sessions you started that are still open, and where each stands: working, waiting on the person, done, failed or stopped.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptrFalse()},
	}, func(ctx context.Context, req *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, SessionsOut, error) {
		if res, ok := ready(req); !ok {
			return res, SessionsOut{}, nil
		}
		actor, err := actorFrom(req)
		if err != nil {
			res, _ := toolError("%v", err)
			return res, SessionsOut{}, nil
		}
		client, _ := s.caller(ctx, req)
		all, err := s.asking.RemoteSessions(ctx, actor, client)
		if err != nil {
			res, _ := toolError("%s", describeError("list the sessions", err))
			return res, SessionsOut{}, nil
		}
		out := SessionsOut{Sessions: []SessionView{}}
		var lines []string
		for _, c := range all {
			v := s.sessionView(c, false)
			out.Sessions = append(out.Sessions, v)
			lines = append(lines, sessionLine(v))
		}
		if len(lines) == 0 {
			return &mcp.CallToolResult{Content: text("You have started no session that is still open.")}, out, nil
		}
		return &mcp.CallToolResult{Content: text("%s", strings.Join(lines, "\n"))}, out, nil
	})

	addTool(s, &mcp.Tool{
		Name:  "wait_sessions",
		Title: "Wait for CoDNA sessions",
		Description: "Wait for CoDNA sessions you started to end, then read their reports: what each found and did, " +
			"the pages it read and changed, and what it cost. It waits up to 50 seconds; what is still working is " +
			"named, and you call it again to wait longer. A session waiting on the person has not ended: tell them " +
			"to answer it in CoDNA.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptrFalse()},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in waitSessionsIn) (*mcp.CallToolResult, SessionsOut, error) {
		if res, ok := ready(req); !ok {
			return res, SessionsOut{}, nil
		}
		actor, err := actorFrom(req)
		if err != nil {
			res, _ := toolError("%v", err)
			return res, SessionsOut{}, nil
		}
		client, _ := s.caller(ctx, req)
		ended, still, err := s.asking.RemoteWait(ctx, actor, client, in.Names, in.Any, time.Duration(in.Seconds)*time.Second)
		if err != nil {
			res, _ := toolError("%s", describeError("wait for the sessions", err))
			return res, SessionsOut{}, nil
		}
		out := SessionsOut{Sessions: []SessionView{}}
		var b strings.Builder
		for _, c := range ended {
			v := s.sessionView(c, true)
			out.Sessions = append(out.Sessions, v)
			b.WriteString(s.asking.ReportOf(c) + "\n")
		}
		if len(still) > 0 {
			b.WriteString("Not ended yet:\n")
			for _, c := range still {
				v := s.sessionView(c, false)
				out.Sessions = append(out.Sessions, v)
				b.WriteString(sessionLine(v) + "\n")
			}
			b.WriteString("Call wait_sessions again to keep waiting.")
		}
		return &mcp.CallToolResult{Content: text("%s", strings.TrimSpace(b.String()))}, out, nil
	})

	addTool(s, &mcp.Tool{
		Name:        "read_report",
		Title:       "Read a CoDNA session's report",
		Description: "Read the report a CoDNA session you started left when it ended: its last answer, the pages it read and changed, and what it cost; or where it stands, if it has not ended.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptrFalse()},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in sessionNameIn) (*mcp.CallToolResult, SessionView, error) {
		if res, ok := ready(req); !ok {
			return res, SessionView{}, nil
		}
		actor, err := actorFrom(req)
		if err != nil {
			res, _ := toolError("%v", err)
			return res, SessionView{}, nil
		}
		client, _ := s.caller(ctx, req)
		c, err := s.asking.RemoteNamed(ctx, actor, client, in.Name)
		if err != nil {
			res, _ := toolError("%s", describeError("read the report", err))
			return res, SessionView{}, nil
		}
		return &mcp.CallToolResult{Content: text("%s", s.asking.ReportOf(c))}, s.sessionView(c, true), nil
	})

	addTool(s, &mcp.Tool{
		Name:        "send_to_session",
		Title:       "Write to a CoDNA session",
		Description: "Write to a CoDNA session you started, as a new message to it: more to do, or an answer to what it asked. It works on it at once, and ends again with a new report.",
		Annotations: &mcp.ToolAnnotations{OpenWorldHint: ptrFalse()},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in sendToSessionIn) (*mcp.CallToolResult, SessionView, error) {
		if res, ok := ready(req); !ok {
			return res, SessionView{}, nil
		}
		actor, err := actorFrom(req)
		if err != nil {
			res, _ := toolError("%v", err)
			return res, SessionView{}, nil
		}
		client, _ := s.caller(ctx, req)
		c, err := s.asking.RemoteSend(ctx, actor, client, in.Name, in.Text)
		if err != nil {
			res, _ := toolError("%s", describeError("write to the session", err))
			return res, SessionView{}, nil
		}
		return &mcp.CallToolResult{Content: text("Sent to %s; it is working on it.", c.Name)}, s.sessionView(c, false), nil
	})

	addTool(s, &mcp.Tool{
		Name:        "stop_session",
		Title:       "Stop a CoDNA session",
		Description: "Stop a CoDNA session you started that is working, or all of them. What it changed stays changed; its report says how far it got.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptrFalse(), OpenWorldHint: ptrFalse()},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in stopSessionIn) (*mcp.CallToolResult, SessionsOut, error) {
		if res, ok := ready(req); !ok {
			return res, SessionsOut{}, nil
		}
		actor, err := actorFrom(req)
		if err != nil {
			res, _ := toolError("%v", err)
			return res, SessionsOut{}, nil
		}
		client, _ := s.caller(ctx, req)
		stopped, err := s.asking.RemoteStop(ctx, actor, client, in.Name)
		if err != nil {
			res, _ := toolError("%s", describeError("stop the session", err))
			return res, SessionsOut{}, nil
		}
		out := SessionsOut{Sessions: []SessionView{}}
		for _, n := range stopped {
			out.Sessions = append(out.Sessions, SessionView{Name: n, State: chat.StateStopped})
		}
		if len(stopped) == 0 {
			return &mcp.CallToolResult{Content: text("Nothing was working to stop.")}, out, nil
		}
		return &mcp.CallToolResult{Content: text("Stopped %s.", strings.Join(stopped, ", "))}, out, nil
	})
}
