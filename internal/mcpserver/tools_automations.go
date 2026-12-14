package mcpserver

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Co-DNA/codna/internal/automation"
)

// Automations are the one surface where an agent writes code that keeps
// running after the conversation ends. The tool descriptions therefore carry
// the contract in full: what the script is called with, what it may ask for,
// and what will be refused. A model that has to guess the shape writes a
// script that registers cleanly and never does anything.

const scriptContract = `Script: one default-exported synchronous function:

  export default function ({ event, doc, actor, recipient, codna, actions, state }) { }

  event      { type, at, id }; a schedule's tick: 'schedule.tick', period [previous, due)
  doc        the subject, frozen, absent on a schedule: { id, address, space, path,
             slug, title, tags, status, version, content, createdBy, createdAt,
             updatedAt }
  actor      who caused it; recipient who gained or lost access: { id, email, name }

Reads, as the owner:
  codna.find({ space, pathPrefix, tags, status, updatedBefore, updatedAfter, limit,
    includeContent })  -> docs as above
  codna.get(ref) -> doc or null   codna.backlinks(ref) -> [{ address, title }]

Actions are PROPOSED, then checked as the owner:
  actions.share(principal, 'read'|'write')   email or 'group:ops'
  actions.unshare(principal)   actions.addTag(tag)   actions.removeTag(tag)
  actions.notify(principal, message)   'me' is the owner
  actions.suggestLink(targetRef, rationale)   actions.log(message)
  actions.remember(key, value)   actions.add(key, n): the state later runs get
  actions.later('3d', then, { key }): runs it again, event.type 'later'
Each takes a last { document: ref } for another page.
After the run:
  actions.post(conn, payload)   actions.call(conn, request)   see list_connections
  actions.email(principal, subject, body)   to members, 'me' or 'group:ops'
  actions.write({ into, title, content|data, drawing })   in output
  actions.ask(prompt, { into, documents })   see list_models
  actions.suggestEdit(page, edits, reason)   for its editors to accept

No fetch, require, Date, Math.random or async.
Per run: 500ms, 16MB, 50 actions, 20 reads.`

type createAutomationIn struct {
	Name        string `json:"name" jsonschema:"Short name, shown to the owner in their list of automations."`
	Description string `json:"description,omitempty" jsonschema:"What this does and why, in a sentence, for whoever reads it in six months."`
	Script      string `json:"script" jsonschema:"The JavaScript. One default-exported synchronous function. A wiki page's doc.check is { state: checked|expired|outdated|unchecked, checked, outdated }; codna.find takes check; actions.markOutdated(reason) marks a wiki page wrong, and a script never marks one checked."`
	Triggers    string `json:"triggers,omitempty" jsonschema:"Comma-separated event types for an event automation, for example document.created,document.updated. question.put and question.reminder run it on a question its owner may see (asked, or put to them) with event.question { id, url, text, answers, who, waiting_on: [{ email, name }], due, status }: post its notice to Teams or Slack with actions.post. document.checked: a wiki page's check changed, with event.check { state, was, mark }. document.feedback: an AI tool's verdict on a page, event.feedback { verdict, note, tool }. gap.reported: what an AI tool could not find, event.gap { topic, folder }, and codna.gaps({ pathPrefix }) lists them. session.ended: one of its owner's chat sub-sessions, or a session an AI tool started, ended, with event.session { name, title, state, answer, pages, changed, costMicros }."`
	Schedule    string `json:"schedule,omitempty" jsonschema:"Five-field cron for a scheduled automation, for example '0 9 * * 1'. Give this or triggers, not both."`
	Timezone    string `json:"timezone,omitempty" jsonschema:"IANA timezone for the schedule, for example Asia/Tbilisi. Defaults to UTC."`
	ScopeSpace  string `json:"scope_space,omitempty" jsonschema:"Only fire for documents in this space."`
	ScopePath   string `json:"scope_path,omitempty" jsonschema:"Only fire for documents in this folder or any folder beneath it: 'se' covers se/proposals, never se-old. Every scope given must match."`
	ScopeTags   string `json:"scope_tags,omitempty" jsonschema:"Comma-separated; only fire for documents carrying all of them. Much cheaper than checking inside the script."`
	ScopeDoc    string `json:"scope_document,omitempty" jsonschema:"One page, by address or id: only fire for it. With state.changed, a dashboard's click runs it at once, given event.state { changes: [{ key, value }], drawing }."`
	Enabled     bool   `json:"enabled,omitempty" jsonschema:"Start it running. Default false: register it, show the person what it does, then enable it. The chat in CoDNA always makes it switched off."`
	Model       string `json:"model,omitempty" jsonschema:"The model its actions.ask goes to, provider/model, from list_models. Empty is the instance's default."`
	From        string `json:"from,omitempty" jsonschema:"An incoming connection from list_connections: it runs when another app sends to it, given event.request. Give this, triggers or a schedule."`
}

type automationOut struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Kind        string   `json:"kind"`
	Enabled     bool     `json:"enabled"`
	Triggers    []string `json:"triggers,omitempty"`
	Schedule    string   `json:"schedule,omitempty"`
	Timezone    string   `json:"timezone,omitempty"`
	Scope       scopeOut `json:"scope"`
	NextRunAt   string   `json:"next_run_at,omitempty"`
	Owner       string   `json:"owner"`
	// Model is what its actions.ask goes to; empty is the instance's default.
	Model string `json:"model,omitempty"`
	// From is the incoming connection it listens to.
	From string `json:"from,omitempty"`
	// DisabledReason is why CoDNA switched it off after it kept failing, for
	// as long as it stays off: the first thing to tell its owner.
	DisabledReason string `json:"disabled_reason,omitempty"`
	DisabledAt     string `json:"disabled_at,omitempty"`
	// URL is its page in CoDNA, where its owner reads it, tries it and
	// switches it on: the link to give them.
	URL string `json:"url,omitempty"`
}

func (s *Server) viewAutomation(a automation.Automation, ownerEmail string) automationOut {
	out := automationOut{
		ID: a.ID.String(), Name: a.Name, Description: a.Description, Kind: string(a.Kind),
		Enabled: a.Enabled, Triggers: a.Triggers, Schedule: a.Schedule, Timezone: a.Timezone, Model: a.Model,
		From:  a.From,
		Scope: scopeOut{Space: a.Scope.Space, Path: a.Scope.PathPrefix, Tags: a.Scope.Tags, Document: a.Scope.Document},
		Owner: ownerEmail,
	}
	if a.NextRunAt != nil {
		out.NextRunAt = a.NextRunAt.Format(time.RFC3339)
	}
	if s.cfg.PublicURL != "" {
		out.URL = strings.TrimRight(s.cfg.PublicURL, "/") + "/automations/" + a.ID.String()
	}
	if a.DisabledReason != "" {
		out.DisabledReason = a.DisabledReason
		if a.DisabledAt != nil {
			out.DisabledAt = a.DisabledAt.Format(time.RFC3339)
		}
	}
	return out
}

func (s *Server) addCreateAutomation() {
	addTool(s, &mcp.Tool{
		Name:  "create_automation",
		Title: "Register a script that keeps running",
		Description: "Register JavaScript that runs, as the person you act for, on an event or a " +
			"schedule. For something once, just do it; to share a folder, share_folder. " +
			"Register it disabled, show them the " +
			"script and a run_automation dry_run, and enable it once they agree, or give them " +
			"its url. " +
			"To reach outside CoDNA, read list_connections first.\n\n" +
			scriptContract,
		Annotations: &mcp.ToolAnnotations{IdempotentHint: false},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in createAutomationIn) (*mcp.CallToolResult, automationOut, error) {
		actor, err := actorFrom(req)
		if err != nil {
			res, _ := toolError("%v", err)
			return res, automationOut{}, nil
		}

		// The chat's person says yes to a card; a script that keeps running
		// as them starts only from its own page, where they can read it and
		// try it first (docs/adr/0050).
		fromChat := requestClient(req) == ChatClient
		input := automation.Input{
			Model: in.Model,
			Name:  in.Name, Description: in.Description, Script: in.Script,
			Enabled: in.Enabled && !fromChat, Schedule: in.Schedule, Timezone: in.Timezone,
			Scope: automation.Scope{
				Space: in.ScopeSpace, PathPrefix: in.ScopePath,
				Tags: splitList(in.ScopeTags), Document: in.ScopeDoc,
			},
		}
		switch {
		case in.From != "":
			input.Kind, input.From = automation.KindIncoming, in.From
			input.Triggers = splitList(in.Triggers)
		case in.Schedule != "":
			input.Kind = automation.KindSchedule
		default:
			input.Kind = automation.KindEvent
			input.Triggers = splitList(in.Triggers)
		}

		a, err := s.cfg.Automations.Create(ctx, actor, input)
		if err != nil {
			res, _ := toolError("%s", describeError("register this automation", err))
			return res, automationOut{}, nil
		}

		out := s.viewAutomation(a, actor.Email)
		summary := "Registered " + a.Name + "."
		switch {
		case fromChat && in.Enabled:
			summary += " It is switched off, though it was asked switched on: from the chat an automation is always made off. Tell the person so, and that they switch it on from its page once they have read it and tried it."
		case !a.Enabled:
			summary += " It is disabled: show the person what it does, then enable it with set_automation_enabled."
		}
		if out.URL != "" {
			summary += " Its page, where they can read it, try it and switch it on: " + out.URL
		}
		if a.NextRunAt != nil {
			summary += " First run " + a.NextRunAt.Format(time.RFC3339) + "."
		}
		return &mcp.CallToolResult{Content: text("%s", summary)}, out, nil
	})
}

type listAutomationsIn struct {
	Limit int `json:"limit,omitempty" jsonschema:"Maximum results, default 50."`
}

type listAutomationsOut struct {
	Automations []automationOut `json:"automations"`
	Triggers    []string        `json:"available_triggers"`
}

func (s *Server) addListAutomations() {
	addTool(s, &mcp.Tool{
		Name:  "list_automations",
		Title: "What is running for this person",
		Description: "List the automations this person owns, whether each is enabled, and what " +
			"fires it. Check here before writing a new one: an automation that duplicates an " +
			"existing one is two scripts fighting over the same documents.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in listAutomationsIn) (*mcp.CallToolResult, listAutomationsOut, error) {
		actor, err := actorFrom(req)
		if err != nil {
			res, _ := toolError("%v", err)
			return res, listAutomationsOut{}, nil
		}
		limit := int32(in.Limit)
		if limit <= 0 {
			limit = 50
		}

		list, err := s.cfg.Automations.List(ctx, actor, limit)
		if err != nil {
			res, _ := toolError("%s", describeError("list automations", err))
			return res, listAutomationsOut{}, nil
		}

		out := listAutomationsOut{
			Automations: make([]automationOut, 0, len(list)),
			Triggers:    automation.TriggerEvents,
		}
		failing := 0
		for _, a := range list {
			out.Automations = append(out.Automations, s.viewAutomation(a, actor.Email))
			if a.DisabledReason != "" {
				failing++
			}
		}
		summary := fmt.Sprintf("%d automation(s).", len(out.Automations))
		if failing > 0 {
			summary += fmt.Sprintf(" %d switched off by CoDNA after failing: disabled_reason says why.", failing)
		}
		return &mcp.CallToolResult{Content: text("%s", summary)}, out, nil
	})
}

type automationRunsIn struct {
	Automation string `json:"automation" jsonschema:"The automation's id."`
	Limit      int    `json:"limit,omitempty" jsonschema:"Maximum runs, default 10."`
}

type runActionOut struct {
	Type      string `json:"type"`
	Principal string `json:"principal,omitempty"`
	Tag       string `json:"tag,omitempty"`
	// Target is a post's connection, or a suggested link's page.
	Target string `json:"target,omitempty"`
	// Subject is an email's.
	Subject string `json:"subject,omitempty"`
	// Delivery is how a post or an email went: queued, delivered, or failed
	// with why.
	Delivery string `json:"delivery,omitempty"`
	Applied  bool   `json:"applied"`
	// Reason is why an action was refused. This is the field that explains a
	// script which appears to work and changes nothing.
	Reason string `json:"reason,omitempty"`
	// Unchanged says its effect already held, which Reason says how: not a
	// refusal.
	Unchanged bool `json:"unchanged,omitempty"`
}

type runOut struct {
	Status   string         `json:"status" jsonschema:"ok, failed, timeout, or rejected"`
	When     string         `json:"when"`
	Duration int32          `json:"duration_ms"`
	LimitHit string         `json:"limit_hit,omitempty"`
	Actions  []runActionOut `json:"actions"`
	Logs     string         `json:"logs,omitempty"`
	Error    string         `json:"error,omitempty"`
	// Inputs is what the run's reads of sources answered, each cut short.
	Inputs any `json:"inputs,omitempty" jsonschema:"What each source the script's inputs read answered, or its error; kept 30 days"`
}

type automationRunsOut struct {
	Runs []runOut `json:"runs"`
}

func (s *Server) addAutomationRuns() {
	addTool(s, &mcp.Tool{
		Name:  "automation_runs",
		Title: "Why an automation is not doing what was expected",
		Description: "Show an automation's recent runs: what it proposed, what was applied, and " +
			"what was refused and why. Start here whenever someone says a script \"is not " +
			"working\" -- the usual answer is that its actions are being refused because the " +
			"owner cannot share or edit the documents it is reaching for, which the run record " +
			"states outright.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in automationRunsIn) (*mcp.CallToolResult, automationRunsOut, error) {
		actor, err := actorFrom(req)
		if err != nil {
			res, _ := toolError("%v", err)
			return res, automationRunsOut{}, nil
		}
		id, err := uuid.Parse(strings.TrimSpace(in.Automation))
		if err != nil {
			res, _ := toolError("%q is not an automation id. Use list_automations to find it.", in.Automation)
			return res, automationRunsOut{}, nil
		}
		limit := int32(in.Limit)
		if limit <= 0 {
			limit = 10
		}

		runs, err := s.cfg.Automations.Runs(ctx, actor, id, limit)
		if err != nil {
			res, _ := toolError("%s", describeError("read this automation's runs", err))
			return res, automationRunsOut{}, nil
		}

		out := automationRunsOut{Runs: make([]runOut, 0, len(runs))}
		refused := 0
		for _, r := range runs {
			v := runOut{
				Status: string(r.Status), When: r.CreatedAt.Format(time.RFC3339),
				Duration: r.DurationMS, LimitHit: r.LimitHit, Logs: r.Logs, Error: r.Error, Inputs: payloadOf(r.Inputs),
			}
			for _, a := range r.Actions {
				if !a.Applied && !a.Unchanged {
					refused++
				}
				v.Actions = append(v.Actions, runActionOut{
					Type: a.Type, Principal: a.Principal, Tag: a.Tag, Target: a.Target, Subject: a.Subject,
					Applied: a.Applied, Reason: a.Reason, Unchanged: a.Unchanged,
					Delivery: deliveryWords(a.Delivery),
				})
			}
			out.Runs = append(out.Runs, v)
		}

		summary := "%d run(s)."
		if refused > 0 {
			summary += " Some actions were refused -- read the reasons."
		}
		return &mcp.CallToolResult{Content: text(summary, len(out.Runs))}, out, nil
	})
}

type setAutomationEnabledIn struct {
	Automation string `json:"automation" jsonschema:"The automation's id."`
	Enabled    bool   `json:"enabled"`
}

func (s *Server) addSetAutomationEnabled() {
	addTool(s, &mcp.Tool{
		Name:  "set_automation_enabled",
		Title: "Turn an automation on or off",
		Description: "Enable or disable an automation without losing it or its history. Enable " +
			"only when the person has seen what the script does and agreed to it.",
		Annotations: &mcp.ToolAnnotations{IdempotentHint: true},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in setAutomationEnabledIn) (*mcp.CallToolResult, automationOut, error) {
		actor, err := actorFrom(req)
		if err != nil {
			res, _ := toolError("%v", err)
			return res, automationOut{}, nil
		}
		id, err := uuid.Parse(strings.TrimSpace(in.Automation))
		if err != nil {
			res, _ := toolError("%q is not an automation id.", in.Automation)
			return res, automationOut{}, nil
		}

		a, err := s.cfg.Automations.SetEnabled(ctx, actor, id, in.Enabled)
		if err != nil {
			res, _ := toolError("%s", describeError("change this automation", err))
			return res, automationOut{}, nil
		}

		state := "disabled"
		if a.Enabled {
			state = "enabled"
		}
		return &mcp.CallToolResult{
			Content: text("%s is now %s.", a.Name, state),
		}, s.viewAutomation(a, actor.Email), nil
	})
}

func (s *Server) addDeleteAutomation() {
	addTool(s, &mcp.Tool{
		Name:  "delete_automation",
		Title: "Remove an automation",
		Description: "Delete an automation and its run history. Prefer disabling it: a disabled " +
			"automation can be read, explained, and turned back on, and its history still says " +
			"what it did.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptrTrue()},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in struct {
		Automation string `json:"automation" jsonschema:"The automation's id."`
	}) (*mcp.CallToolResult, struct {
		Deleted bool `json:"deleted"`
	}, error) {
		type out = struct {
			Deleted bool `json:"deleted"`
		}
		actor, err := actorFrom(req)
		if err != nil {
			res, _ := toolError("%v", err)
			return res, out{}, nil
		}
		id, err := uuid.Parse(strings.TrimSpace(in.Automation))
		if err != nil {
			res, _ := toolError("%q is not an automation id.", in.Automation)
			return res, out{}, nil
		}
		if err := s.cfg.Automations.Delete(ctx, actor, id); err != nil {
			res, _ := toolError("%s", describeError("delete this automation", err))
			return res, out{}, nil
		}
		return &mcp.CallToolResult{Content: text("Deleted.")}, out{Deleted: true}, nil
	})
}
