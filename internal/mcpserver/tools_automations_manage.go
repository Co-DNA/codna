package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Co-DNA/codna/internal/automation"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/model"
)

// Reading, changing and trying an automation. Changing one used to mean
// deleting it and registering it again, which gave it a new id and threw its
// run history away; trying one meant making a page for it to fire on.

type automationIn struct {
	Automation string `json:"automation" jsonschema:"The automation's id, from list_automations."`
}

type scopeOut struct {
	Space string   `json:"space,omitempty"`
	Path  string   `json:"path,omitempty" jsonschema:"A folder and every folder beneath it"`
	Tags  []string `json:"tags,omitempty"`
	// Document is the one page it hears of (docs/adr/0055), by id.
	Document string `json:"document,omitempty"`
}

type automationDetailOut struct {
	automationOut
	Script string `json:"script"`
	// State is what it keeps between runs (docs/adr/0029). Not a
	// RawMessage, which the output schema takes for bytes.
	State any `json:"state,omitempty" jsonschema:"What it keeps between runs, as its runs left it: the state each run is given"`
	// Waiting is what it asked to run later (docs/adr/0031).
	Waiting []waitingOut `json:"waiting,omitempty" jsonschema:"Steps that will run later, soonest first: when, their key and then. Cancel with update_automation."`
}

type waitingOut struct {
	ID   string `json:"id"`
	Due  string `json:"due"`
	Key  string `json:"key,omitempty"`
	Then any    `json:"then,omitempty"`
}

func (s *Server) viewAutomationDetail(a automation.Automation, ownerEmail string) automationDetailOut {
	out := automationDetailOut{automationOut: s.viewAutomation(a, ownerEmail), Script: a.Script}
	var state map[string]any
	if json.Unmarshal(a.State, &state) == nil && len(state) > 0 {
		out.State = state
	}
	return out
}

func parseAutomationID(ref string) (uuid.UUID, *mcp.CallToolResult) {
	id, err := uuid.Parse(strings.TrimSpace(ref))
	if err != nil {
		res, _ := toolError("%q is not an automation id. Use list_automations to find it.", ref)
		return uuid.Nil, res
	}
	return id, nil
}

func (s *Server) addGetAutomation() {
	addTool(s, &mcp.Tool{
		Name:  "get_automation",
		Title: "Read an automation",
		Description: "Read one of this person's automations in full: its script, what fires it, " +
			"and its scope. Read it before changing it with update_automation.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in automationIn) (*mcp.CallToolResult, automationDetailOut, error) {
		actor, err := actorFrom(req)
		if err != nil {
			res, _ := toolError("%v", err)
			return res, automationDetailOut{}, nil
		}
		id, bad := parseAutomationID(in.Automation)
		if bad != nil {
			return bad, automationDetailOut{}, nil
		}
		a, err := s.cfg.Automations.Get(ctx, actor, id)
		if err != nil {
			res, _ := toolError("%s", describeError("read this automation", err))
			return res, automationDetailOut{}, nil
		}
		out := s.viewAutomationDetail(a, actor.Email)
		if a.Waiting > 0 {
			laters, err := s.cfg.Automations.Laters(ctx, actor, id, 50)
			if err == nil {
				for _, l := range laters {
					if l.Status != "waiting" {
						continue
					}
					w := waitingOut{ID: l.ID.String(), Due: l.Due.UTC().Format(time.RFC3339), Key: l.Key}
					if len(l.Then) > 0 {
						_ = json.Unmarshal(l.Then, &w.Then)
					}
					out.Waiting = append(out.Waiting, w)
				}
			}
		}
		return &mcp.CallToolResult{
			Content: text("%s (%s)\n\n%s", a.Name, enabledWord(a.Enabled), a.Script),
		}, out, nil
	})
}

type updateAutomationIn struct {
	Automation  string  `json:"automation" jsonschema:"The automation's id."`
	Name        *string `json:"name,omitempty"`
	Description *string `json:"description,omitempty"`
	Script      *string `json:"script,omitempty" jsonschema:"The whole new script; the contract is in create_automation's description."`
	Triggers    *string `json:"triggers,omitempty" jsonschema:"Comma-separated event types. Makes it an event automation."`
	Schedule    *string `json:"schedule,omitempty" jsonschema:"Five-field cron. Makes it a scheduled automation."`
	Timezone    *string `json:"timezone,omitempty"`
	ScopeSpace  *string `json:"scope_space,omitempty" jsonschema:"Empty clears it."`
	ScopePath   *string `json:"scope_path,omitempty" jsonschema:"A folder and every folder beneath it. Empty clears it."`
	ScopeTags   *string `json:"scope_tags,omitempty" jsonschema:"Comma-separated. Empty clears them."`
	ScopeDoc    *string `json:"scope_document,omitempty" jsonschema:"One page, by address or id. Empty clears it."`
	Enabled     *bool   `json:"enabled,omitempty" jsonschema:"Left as it is unless given."`
	Model       *string `json:"model,omitempty" jsonschema:"The model its actions.ask goes to, provider/model, from list_models. Empty is the instance's default."`
	From        *string `json:"from,omitempty" jsonschema:"An incoming automation: another incoming connection for it to listen to."`
	ClearState  bool    `json:"clear_state,omitempty" jsonschema:"Forget everything it keeps between runs, so its next run starts afresh. Only when the person asks."`
	Forget      string  `json:"forget,omitempty" jsonschema:"Forget one key of what it keeps. Only when the person asks."`
	Cancel      string  `json:"cancel_waiting,omitempty" jsonschema:"Cancel a step waiting to run later, by its id from get_automation, or all. Only when the person asks."`
}

func (s *Server) addUpdateAutomation() {
	addTool(s, &mcp.Tool{
		Name:  "update_automation",
		Title: "Change an automation",
		Description: "Change an automation in place: its script, triggers or schedule, scope, " +
			"name, or whether it is on. Only what you give changes; it keeps its id and its " +
			"run history. A change to an enabled automation takes effect at once, so show the " +
			"person the change first -- or pass enabled: false, try it with run_automation " +
			"dry_run, and enable it once they agree.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptrTrue(), IdempotentHint: true},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in updateAutomationIn) (*mcp.CallToolResult, automationDetailOut, error) {
		actor, err := actorFrom(req)
		if err != nil {
			res, _ := toolError("%v", err)
			return res, automationDetailOut{}, nil
		}
		id, bad := parseAutomationID(in.Automation)
		if bad != nil {
			return bad, automationDetailOut{}, nil
		}
		current, err := s.cfg.Automations.Get(ctx, actor, id)
		if err != nil {
			res, _ := toolError("%s", describeError("read this automation", err))
			return res, automationDetailOut{}, nil
		}
		if in.Cancel != "" {
			var one *uuid.UUID
			if in.Cancel != "all" {
				parsed, err := uuid.Parse(in.Cancel)
				if err != nil {
					res, _ := toolError("cancel_waiting is a waiting step's id from get_automation, or all")
					return res, automationDetailOut{}, nil
				}
				one = &parsed
			}
			if _, err := s.cfg.Automations.CancelLaters(ctx, actor, id, one); err != nil {
				res, _ := toolError("%s", describeError("cancel what waits", err))
				return res, automationDetailOut{}, nil
			}
			if current, err = s.cfg.Automations.Get(ctx, actor, id); err != nil {
				res, _ := toolError("%s", describeError("read this automation", err))
				return res, automationDetailOut{}, nil
			}
		}
		if in.ClearState || in.Forget != "" {
			key := in.Forget
			if in.ClearState {
				key = ""
			}
			if current, err = s.cfg.Automations.ClearState(ctx, actor, id, key); err != nil {
				res, _ := toolError("%s", describeError("forget what it keeps", err))
				return res, automationDetailOut{}, nil
			}
		}
		if (in.ClearState || in.Forget != "" || in.Cancel != "") &&
			in.Name == nil && in.Description == nil && in.Script == nil && in.Triggers == nil && in.Schedule == nil &&
			in.Timezone == nil && in.ScopeSpace == nil && in.ScopePath == nil && in.ScopeTags == nil && in.ScopeDoc == nil &&
			in.Enabled == nil && in.Model == nil && in.From == nil {
			return &mcp.CallToolResult{Content: text("Done: %s forgot or cancelled what you asked.", current.Name)},
				s.viewAutomationDetail(current, actor.Email), nil
		}

		next, err := mergeAutomation(current, in)
		if err != nil {
			res, _ := toolError("%s", describeError("change this automation", err))
			return res, automationDetailOut{}, nil
		}
		a, err := s.cfg.Automations.Update(ctx, actor, id, next)
		if err != nil {
			res, _ := toolError("%s", describeError("change this automation", err))
			return res, automationDetailOut{}, nil
		}
		return &mcp.CallToolResult{
			Content: text("Changed %s; it is %s.", a.Name, enabledWord(a.Enabled)),
		}, s.viewAutomationDetail(a, actor.Email), nil
	})
}

// mergeAutomation lays what was given over what is there.
func mergeAutomation(a automation.Automation, in updateAutomationIn) (automation.Input, error) {
	next := automation.Input{
		Name: a.Name, Description: a.Description, Kind: a.Kind, Enabled: a.Enabled,
		Triggers: a.Triggers, Scope: a.Scope, Schedule: a.Schedule, Timezone: a.Timezone,
		Script: a.Script, Model: a.Model,
	}
	set := func(dst *string, src *string) {
		if src != nil {
			*dst = *src
		}
	}
	set(&next.Name, in.Name)
	set(&next.Description, in.Description)
	set(&next.Script, in.Script)
	set(&next.Timezone, in.Timezone)
	set(&next.Model, in.Model)
	set(&next.From, in.From)
	set(&next.Scope.Space, in.ScopeSpace)
	set(&next.Scope.PathPrefix, in.ScopePath)
	set(&next.Scope.Document, in.ScopeDoc)
	if in.ScopeTags != nil {
		next.Scope.Tags = splitList(*in.ScopeTags)
	}
	if in.Enabled != nil {
		next.Enabled = *in.Enabled
	}

	triggers := in.Triggers != nil && strings.TrimSpace(*in.Triggers) != ""
	schedule := in.Schedule != nil && strings.TrimSpace(*in.Schedule) != ""
	switch {
	case triggers && schedule:
		return automation.Input{}, domain.Invalid("give triggers or a schedule, not both")
	case triggers:
		next.Kind, next.Triggers, next.Schedule = automation.KindEvent, splitList(*in.Triggers), ""
	case schedule:
		next.Kind, next.Schedule, next.Triggers = automation.KindSchedule, strings.TrimSpace(*in.Schedule), nil
	}
	return next, nil
}

type runAutomationIn struct {
	Automation string `json:"automation" jsonschema:"The automation's id."`
	Document   string `json:"document,omitempty" jsonschema:"Run it on this one document, as if its trigger had fired for it."`
	Documents  string `json:"documents,omitempty" jsonschema:"Comma-separated addresses or ids, at most 200: run it once on each. After a dry run over its scope, these are the documents it said it would change, run for real. Every one is looked up first; if one has gone, nothing runs."`
	AllInScope bool   `json:"all_in_scope,omitempty" jsonschema:"Run it on every existing document its scope matches -- what it would have done to them had it been running when they were written. A page at a time; see more."`
	DryRun     bool   `json:"dry_run,omitempty" jsonschema:"Report what it would do, change nothing and record nothing."`
	Preview    bool   `json:"preview,omitempty" jsonschema:"A dry run that reads its sources and makes its asks for real, and answers with the pages the model wrote, writing none. Once: on one document, or as a tick. Its asks draw on the month's budget."`
	Event      string `json:"event,omitempty" jsonschema:"Which of its triggers the script is told fired; its first by default."`
	At         string `json:"at,omitempty" jsonschema:"A scheduled automation's tick, run as of this time, which has passed (such as 2026-10-26T09:00:00+04:00): to try it on a period that had something in it. Now by default."`
	Limit      int    `json:"limit,omitempty" jsonschema:"Documents per page with all_in_scope, at most 200."`
	Offset     int    `json:"offset,omitempty" jsonschema:"Where the page starts: next_offset from the previous call."`
	Request    string `json:"request,omitempty" jsonschema:"An incoming automation: a body to run it on, as JSON, as if its app had sent it. Without it, the latest request its connection took."`
	Answer     string `json:"answer,omitempty" jsonschema:"Run it as a call's next step, on this answer as JSON: { status, data } or { error }. Give then too."`
	Then       string `json:"then,omitempty" jsonschema:"With answer or later: what it would have been handed back, as JSON."`
	Later      bool   `json:"later,omitempty" jsonschema:"Run it as a step it asked for later, come due now. Give then too."`
	Question   string `json:"question,omitempty" jsonschema:"Run one on question.put or question.reminder on this question, by id: one put to you, or one you asked."`
}

type runActionDetailOut struct {
	runActionOut
	Document   string `json:"document,omitempty"`
	Permission string `json:"permission,omitempty"`
	Message    string `json:"message,omitempty"`
	WouldApply bool   `json:"would_apply,omitempty" jsonschema:"In a dry run: it passed every check and would have been applied"`
	// Payload is what a post sends, or would: any JSON. Not a RawMessage,
	// which the output schema takes for an array of bytes, so an object
	// failed validation. An email's is whom it goes to, { "to": [...] }.
	Payload any `json:"payload,omitempty"`
	// Body is an email's plain text, as the script gave it.
	Body string `json:"body,omitempty"`
	// Answer is a preview's: the page the model wrote for an ask, or why
	// it wrote none.
	Answer *model.Answer `json:"answer,omitempty" jsonschema:"In a preview: the page the model wrote, as Markdown, or why it wrote none, with what it cost"`
}

type manualRunOut struct {
	Document string               `json:"document,omitempty"`
	Status   string               `json:"status"`
	Actions  []runActionDetailOut `json:"actions"`
	Logs     string               `json:"logs,omitempty"`
	Error    string               `json:"error,omitempty"`
	Reads    any                  `json:"reads,omitempty" jsonschema:"The sources its inputs read, or in a dry run would read; a dry run reads nothing"`
}

type runAutomationOut struct {
	DryRun     bool           `json:"dry_run"`
	Preview    bool           `json:"preview,omitempty"`
	Event      string         `json:"event"`
	Runs       []manualRunOut `json:"runs"`
	More       bool           `json:"more" jsonschema:"all_in_scope has more documents: call again with offset next_offset"`
	NextOffset int            `json:"next_offset,omitempty"`
}

func (s *Server) addRunAutomation() {
	addTool(s, &mcp.Tool{
		Name:  "run_automation",
		Title: "Run an automation now",
		Description: "Run an automation by hand, disabled or not: on one document, on the " +
			"documents you name, or on every document already in its scope (automations " +
			"otherwise only act on what happens after they are enabled), or -- for a scheduled " +
			"one -- as a tick, or for an incoming one on a request, or as a call's next step on an answer, or on a question for one on question.put or question.reminder. With dry_run it runs the script and checks every action it " +
			"proposes, and applies nothing: use that to show the person what a new or changed " +
			"automation will do before it is enabled. To catch up on what was already there, " +
			"dry-run it over its scope, tell the person what it would change, and once they " +
			"agree run it for real with documents set to the ones where an action would_apply " +
			"-- not the rest, where it would change nothing. With preview, a dry run reads its " +
			"sources and makes its asks for real and returns what the model wrote: show the " +
			"person the report, and change the script or its template until they accept it. A " +
			"real run is recorded like any other and acts as its owner.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptrTrue()},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in runAutomationIn) (*mcp.CallToolResult, runAutomationOut, error) {
		actor, err := actorFrom(req)
		if err != nil {
			res, _ := toolError("%v", err)
			return res, runAutomationOut{}, nil
		}
		id, bad := parseAutomationID(in.Automation)
		if bad != nil {
			return bad, runAutomationOut{}, nil
		}
		a, err := s.cfg.Automations.Get(ctx, actor, id)
		if err != nil {
			res, _ := toolError("%s", describeError("read this automation", err))
			return res, runAutomationOut{}, nil
		}
		var at time.Time
		if in.At != "" {
			if at, err = time.Parse(time.RFC3339, in.At); err != nil {
				res, _ := toolError("at is a time such as 2026-10-26T09:00:00+04:00")
				return res, runAutomationOut{}, nil
			}
		}
		result, err := s.cfg.Runner.RunNow(ctx, a, automation.ManualRun{
			At:       at,
			Document: in.Document, Documents: splitList(in.Documents), AllInScope: in.AllInScope, DryRun: in.DryRun,
			Preview: in.Preview, Event: in.Event, Limit: in.Limit, Offset: in.Offset,
			Request: requestBody(in.Request), Answer: requestBody(in.Answer), Then: requestBody(in.Then), Later: in.Later,
			Question: in.Question,
		})
		if err != nil {
			res, _ := toolError("%s", describeError("run this automation", err))
			return res, runAutomationOut{}, nil
		}

		out := runAutomationOut{
			DryRun: in.DryRun, Preview: in.Preview, Event: result.Event, More: result.More, NextOffset: result.NextOffset,
			Runs: make([]manualRunOut, 0, len(result.Outcomes)),
		}
		applied, unchanged, refused := 0, 0, 0
		var lines, answers []string
		for _, o := range result.Outcomes {
			run := manualRunOut{Status: string(o.Status), Logs: o.Logs, Error: o.Error, Actions: []runActionDetailOut{}, Reads: payloadOf(o.Reads)}
			where := "(no document)"
			if o.Document != nil {
				run.Document = o.Document.Address.String()
				where = run.Document
			}
			var said []string
			for _, act := range o.Actions {
				run.Actions = append(run.Actions, runActionDetailOut{
					runActionOut: runActionOut{
						Type: act.Type, Principal: act.Principal, Tag: act.Tag, Target: act.Target, Subject: act.Subject,
						Applied: act.Applied, Reason: act.Reason, Unchanged: act.Unchanged,
						Delivery: deliveryWords(act.Delivery),
					},
					Document: act.Document, Permission: act.Permission, Message: act.Message,
					WouldApply: act.WouldApply, Payload: payloadOf(act.Payload), Body: act.Body, Answer: act.Answer,
				})
				if a := act.Answer; a != nil {
					cost := fmt.Sprintf("%s, %d tokens in and %d out, $%.4f", a.Model, a.TokensIn, a.TokensOut, float64(a.CostMicros)/1e6)
					if a.Page != "" {
						answers = append(answers, fmt.Sprintf("The page for %s (%s):\n\n%s", act.Document, cost, a.Page))
					} else {
						answers = append(answers, fmt.Sprintf("No page for %s (%s): %s", act.Document, cost, a.Error))
					}
				}
				switch {
				case act.Applied || act.WouldApply:
					applied++
					said = append(said, describeAct(act))
				case act.Unchanged:
					unchanged++
					said = append(said, describeAct(act)+" (unchanged: "+act.Reason+")")
				case act.Reason != "":
					refused++
					said = append(said, describeAct(act)+" REFUSED: "+act.Reason)
				}
			}
			if run.Error != "" {
				said = append(said, string(o.Status)+": "+run.Error)
			}
			if len(said) == 0 {
				said = []string{"nothing"}
			}
			out.Runs = append(out.Runs, run)
			lines = append(lines, fmt.Sprintf("  %s: %s", where, strings.Join(said, "; ")))
		}

		verb := "Applied"
		switch {
		case in.Preview:
			verb = "Preview: would apply"
		case in.DryRun:
			verb = "Dry run: would apply"
		}
		summary := fmt.Sprintf("%s %d action(s) over %d run(s), %d unchanged, %d refused, as %s.\n%s",
			verb, applied, len(out.Runs), unchanged, refused, out.Event, strings.Join(lines, "\n"))
		if out.More {
			summary += fmt.Sprintf("\n\nMore documents are in scope: call again with offset %d.", out.NextOffset)
		}
		if len(answers) > 0 {
			summary += "\n\nWritten nowhere, as a preview:\n\n" + strings.Join(answers, "\n\n---\n\n")
		}
		return &mcp.CallToolResult{Content: text("%s", summary)}, out, nil
	})
}

// payloadOf decodes JSON for a tool's output -- a post's payload, a run's
// reads -- or nil for none.
func payloadOf(raw json.RawMessage) any {
	if len(raw) == 0 {
		return nil
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil
	}
	return v
}

// describeAct says what an action does, as a run's summary lists it.
func describeAct(act automation.AppliedAction) string {
	switch act.Type {
	case "post":
		return "post to " + act.Target
	case "email":
		return fmt.Sprintf("email %s %q", act.Principal, act.Subject)
	case "write":
		return "write " + act.Document
	case "ask":
		return "ask its model to write " + act.Document
	}
	return describeAction(act.Type, act.Principal, act.Permission, act.Tag)
}

// deliveryWords is how a post or an email went, in a word or a sentence.
func deliveryWords(d *automation.Delivery) string {
	if d == nil {
		return ""
	}
	return deliveryStatus(d) + linkWords(d.Links)
}

func deliveryStatus(d *automation.Delivery) string {
	switch {
	case d.Error != "" && d.Status == "failed":
		return "failed: " + d.Error
	case d.Link != "":
		return d.Status + ", and started " + d.Link
	case d.Page != "" && d.Bytes > 0:
		return fmt.Sprintf("%s: %s, %d bytes", d.Status, d.Page, d.Bytes)
	case d.Page != "":
		return d.Status + ": " + d.Page
	default:
		return d.Status
	}
}

// linkWords says what media links a call carried (docs/adr/0055): to which
// recording, until when, and how each was used.
func linkWords(links []automation.LinkMade) string {
	out := ""
	for _, l := range links {
		page := l.Page
		if page == "" {
			page = "a page since deleted"
		}
		out += fmt.Sprintf("; a link to %s until %s, used %d times", page, l.Expires.UTC().Format("2006-01-02 15:04 UTC"), l.Uses)
		if len(l.Latest) > 0 {
			u := l.Latest[0]
			out += fmt.Sprintf(" (last %s, %d", u.At.UTC().Format("15:04:05"), u.Status)
			if u.Address != "" {
				out += " from " + u.Address
			}
			out += ")"
		}
	}
	return out
}

func describeAction(kind, principal, permission, tag string) string {
	switch {
	case principal != "" && permission != "":
		return fmt.Sprintf("%s %s (%s)", kind, principal, permission)
	case principal != "":
		return kind + " " + principal
	case tag != "":
		return kind + " " + tag
	default:
		return kind
	}
}

func enabledWord(on bool) string {
	if on {
		return "enabled"
	}
	return "disabled"
}

// requestBody is the body an incoming automation is run on, or nil for the
// latest its connection took.
func requestBody(raw string) json.RawMessage {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	return json.RawMessage(raw)
}
