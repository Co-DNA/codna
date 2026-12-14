package automation

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/check"
	"github.com/Co-DNA/codna/internal/connection"
	"github.com/Co-DNA/codna/internal/dashboard"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/markdown"
	"github.com/Co-DNA/codna/internal/model"
	"github.com/Co-DNA/codna/internal/outbox"
	"github.com/Co-DNA/codna/internal/question"
	"github.com/Co-DNA/codna/internal/sandbox"
	"github.com/Co-DNA/codna/internal/sharing"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
	"github.com/Co-DNA/codna/internal/suggest"
)

// failureWindow is how many recent runs are examined when deciding to disable
// a persistently broken automation.
const failureWindow = 5

// Runner executes automations and applies what they propose.
type Runner struct {
	store    *store.Store
	docs     *document.Service
	sharing  *sharing.Service
	auth     ActorResolver
	runtime  sandbox.Runtime
	limits   sandbox.Limits
	log      *slog.Logger
	now      func() time.Time
	disabled func(context.Context, Automation, string)
	// conns is where posts go (docs/adr/0023); nil, a post is refused.
	conns *connection.Service
	// models is what an ask goes to (docs/adr/0026); nil, an ask is refused.
	models *model.Service
	// dashboards copies drawings onto the pages scripts write
	// (docs/adr/0037); nil, a write with a drawing is refused.
	dashboards *dashboard.Service
	// checks says where wiki pages stand, on the pages scripts read, and
	// marks pages outdated (docs/adr/0056); nil leaves both out.
	checks *check.Service
	// publicURL is the address the instance is reached at, from which a
	// question's link is made; empty, a script gets the path alone.
	publicURL string
}

// ActorResolver turns an automation's owner id into the Actor its reads and
// writes are evaluated as. Group membership matters here, so this cannot be
// reconstructed from the automations row alone.
type ActorResolver interface {
	ActorByID(ctx context.Context, id uuid.UUID) (domain.Actor, error)
}

type RunnerOption func(*Runner)

func WithLimits(l sandbox.Limits) RunnerOption { return func(r *Runner) { r.limits = l } }
func WithLogger(l *slog.Logger) RunnerOption   { return func(r *Runner) { r.log = l } }

// WithConnections lets scripts post to the instance's connections, where it
// has them switched on.
func WithConnections(c *connection.Service) RunnerOption { return func(r *Runner) { r.conns = c } }

// WithModels lets scripts ask the instance's models, where it has them
// switched on.
func WithModels(m *model.Service) RunnerOption { return func(r *Runner) { r.models = m } }

// WithDashboards lets a script's write copy a drawing its owner published.
func WithDashboards(d *dashboard.Service) RunnerOption { return func(r *Runner) { r.dashboards = d } }

// WithChecks lets scripts read where wiki pages stand, find them by it, and
// mark them outdated (docs/adr/0056).
func WithChecks(c *check.Service) RunnerOption { return func(r *Runner) { r.checks = c } }

// WithPublicURL is the address the instance is reached at, so a question's
// notice can link to it.
func WithPublicURL(u string) RunnerOption {
	return func(r *Runner) { r.publicURL = strings.TrimRight(u, "/") }
}

func WithRunnerClock(f func() time.Time) RunnerOption {
	return func(r *Runner) { r.now = f }
}

func NewRunner(
	st *store.Store, docs *document.Service, shares *sharing.Service,
	auth ActorResolver, rt sandbox.Runtime, opts ...RunnerOption,
) *Runner {
	r := &Runner{
		store: st, docs: docs, sharing: shares, auth: auth, runtime: rt,
		log: slog.Default(), now: func() time.Time { return time.Now().UTC() },
	}
	for _, o := range opts {
		o(r)
	}
	return r
}

// Trigger is what caused a run.
type Trigger struct {
	// Depth is how many automation runs deep this cascade already is. A change
	// a person made is depth 0; anything an automation writes is one deeper.
	Depth int

	// EventID links the run back to the outbox row that caused it; nil for a
	// scheduled run.
	EventID *uuid.UUID
	Type    string
	At      time.Time
	// Due and Previous are a scheduled tick's window (Window): when it was
	// due, and when the tick before it was. Zero for any other trigger.
	Due, Previous time.Time
	// Document is the subject, absent for scheduled runs.
	Document *document.Document
	Actor    *domain.Actor
	// Recipient is set for access events, where "who gained access" is the
	// fact the script is reacting to.
	Recipient *domain.Actor
	// Request is what another app sent, for an incoming automation
	// (docs/adr/0027), and From how its owner names the connection.
	Request *sqlcgen.IncomingRequest
	From    string
	// State is what the automation keeps (docs/adr/0029), as it was when
	// the run started; its own by default.
	State json.RawMessage
	// Answer is a call's, for the next step it runs (docs/adr/0030), with
	// what the call asked to be handed back and which step of its chain
	// this is.
	Answer *connection.Answered
	Then   json.RawMessage
	Step   int
	// AskedBy is the run that asked for a later step (docs/adr/0031),
	// whose time is Due.
	AskedBy *uuid.UUID
	// Reply is a question's answer, for the next step its script asked for
	// (docs/adr/0045), with Then and Step as a call's.
	Reply *question.Reply
	// Kept is what a state.changed run hears of (docs/adr/0055): the keys
	// that changed on the page, as they now are, and the drawing that asked.
	// The page is Document.
	Kept json.RawMessage
	// Check is where a page's check stands, stood before, and the mark that
	// moved it, for a document.checked run (docs/adr/0056). The page is
	// Document.
	Check json.RawMessage
	// DocCheck is where the subject's check stands, when it is a wiki page:
	// doc.check (docs/adr/0056).
	DocCheck map[string]any
	// Gap is what an AI tool could not find, for a gap.reported run
	// (docs/adr/0058), as the owner sees it. There is no subject page.
	Gap json.RawMessage
	// Session is a chat session that ended (docs/adr/0070): its name,
	// state and report, for a session.ended run.
	Session json.RawMessage
	// Feedback is an AI tool's verdict on the page, for a document.feedback
	// run (docs/adr/0057): verdict, note, tool, version, and agent for an
	// agent account. The page is Document.
	Feedback json.RawMessage
	// Comment is the new comment a comment.created run hears of
	// (docs/adr/0048): its id, thread, text, quote, whether it is a reply,
	// and who it mentions. The page is Document.
	Comment json.RawMessage
	// Question is the question a question.put or question.reminder run
	// hears of, as its owner may see it, and WaitingOn the people it waits
	// on: whom its notice goes to (docs/adr/0045).
	Question    *question.Question
	WaitingOn   []question.Person
	QuestionURL string
}

// Run executes one automation for one trigger and records the outcome.
//
// It returns an error only for a host failure. A script that throws, times
// out, or exceeds a budget is a recorded run, not an error: the automation
// misbehaved, the system did not.
func (r *Runner) Run(ctx context.Context, a Automation, trigger Trigger) (Run, error) {
	if trigger.State == nil {
		trigger.State = a.State
	}
	ex, err := r.execute(ctx, a, trigger, false)
	if err != nil {
		return Run{}, err
	}
	owner, result, duration, runErr := ex.owner, ex.result, ex.duration, ex.err
	inputs := withRequest(recordedInputs(ex.inputs), trigger)
	// Known before anything is applied: a post queued by this run names it.
	runID := domain.NewID()

	if runErr != nil {
		return r.record(ctx, a, trigger, runRecord{
			id:       runID,
			status:   statusFor(runErr),
			limitHit: limitFor(runErr),
			duration: duration,
			reads:    int32(result.Reads),
			logs:     strings.Join(result.Logs, "\n"),
			err:      runErr.Error(),
			inputs:   inputs,
		})
	}

	// Propose-then-validate: nothing above this line touched the database.
	//
	// Writes from here carry the cascade depth, so an automation that edits
	// the document that triggered it cannot re-trigger itself indefinitely.
	// Its versions say an automation made them (docs/adr/0033), and which
	// (docs/adr/0036).
	applyCtx := domain.WithVia(outbox.WithChainDepth(ctx, trigger.Depth+1), domain.ViaAutomation)
	applyCtx = domain.WithAutomation(applyCtx, a.ID)
	// What it writes is marked with where its data came from, and read only
	// by those who may see that data (docs/adr/0038).
	applyCtx = domain.WithMarks(applyCtx, marksOf(a, trigger, ex))
	applied, applyErr := r.apply(applyCtx, owner, a, trigger, runID, result.Actions, ex.links)
	if applyErr != nil {
		return r.record(ctx, a, trigger, runRecord{
			id:     runID,
			status: StatusFailed, duration: duration, reads: int32(result.Reads),
			actions: applied, logs: strings.Join(result.Logs, "\n"),
			err: domain.Message(applyErr), inputs: inputs,
		})
	}

	logs := result.Logs
	if result.Truncated {
		logs = append(logs, "note: a read returned more rows than the limit and was truncated")
	}
	return r.record(ctx, a, trigger, runRecord{
		id:     runID,
		status: StatusOK, duration: duration, reads: int32(result.Reads),
		actions: applied, logs: strings.Join(logs, "\n"), inputs: inputs,
	})
}

// execution is a script run before anything it proposed is looked at.
type execution struct {
	owner    domain.Actor
	result   sandbox.Result
	duration int32
	// err is the script's failure -- it threw, ran out of time, went over a
	// budget -- which is an outcome to record, not a fault of the host's.
	err error
	// inputs is what its sources answered, by the name its inputs export
	// gave each read; nil when it read none.
	inputs map[string]connection.Answer
	// pages are those whose content the script read.
	pages []uuid.UUID
	// links are the media links it asked for (docs/adr/0055).
	links *mediaLinks
}

// marksOf is where the data a run has may have come from (docs/adr/0038):
// the sources it read, the app that started it, the call whose answer it was
// handed, the pages it was given or read, and the automation itself, whose
// state may carry data from earlier runs.
func marksOf(a Automation, t Trigger, ex execution) domain.Marks {
	id := a.ID
	m := domain.Marks{Automation: &id}
	connection := func(c uuid.UUID) {
		if c != uuid.Nil && !slices.Contains(m.Connections, c) {
			m.Connections = append(m.Connections, c)
		}
	}
	page := func(p uuid.UUID) {
		if p != uuid.Nil && !slices.Contains(m.Pages, p) {
			m.Pages = append(m.Pages, p)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(ex.inputs)) {
		connection(ex.inputs[key].ID)
	}
	if t.Request != nil {
		connection(t.Request.ConnectionID)
	}
	if t.Answer != nil {
		connection(t.Answer.ConnectionID)
	}
	if t.Document != nil {
		page(t.Document.ID)
	}
	for _, p := range ex.pages {
		page(p)
	}
	return m
}

// execute runs the script in the sandbox, as its owner, and returns what it
// proposed. Nothing is touched: it is the first half of Run, and all of a
// dry run.
//
// A script with an inputs export runs twice (docs/adr/0025): once to say what
// sources to read, then, once CoDNA has read them outside the sandbox, with
// the answers. A dry run reads nothing, and its script is told so in each
// answer.
func (r *Runner) execute(ctx context.Context, a Automation, trigger Trigger, dryRun bool) (execution, error) {
	owner, err := r.auth.ActorByID(ctx, a.OwnerID)
	if err != nil {
		return execution{}, fmt.Errorf("resolve automation owner: %w", err)
	}

	if trigger.State == nil {
		trigger.State = a.State
	}
	if a.Kind == KindSchedule && trigger.Type == "schedule.tick" && trigger.Due.IsZero() {
		trigger.Due, trigger.Previous, _ = Window(a.Schedule, a.Timezone, trigger.At)
	}
	// The subject's check, when it is a wiki page (docs/adr/0056). One that
	// cannot be read is left off: the page is still the page.
	if d := trigger.Document; d != nil && r.checks != nil && d.Address.Space == domain.SpaceWiki && trigger.DocCheck == nil {
		if c, err := r.checks.Of(ctx, *d); err == nil {
			trigger.DocCheck = check.ScriptView(c)
		}
	}
	contextJSON, err := buildContext(trigger, nil)
	if err != nil {
		return execution{}, err
	}

	limits := r.limits
	if limits.MaxRows <= 0 {
		limits.MaxRows = sandbox.DefaultMaxRows
	}
	readCtx := withNow(ctx, trigger.At)
	h := &host{ctx: readCtx, docs: r.docs, owner: owner, limit: limits.MaxRows, kept: r.dashboards, checks: r.checks,
		store: r.store, links: newMediaLinks(), auth: r.auth}

	started := r.now()
	took := func() int32 { return int32(r.now().Sub(started).Milliseconds()) }
	var answers map[string]connection.Answer
	if hasInputs(a.Script) {
		phase, err := withPhase(contextJSON)
		if err != nil {
			return execution{}, err
		}
		asked, runErr := r.runtime.Run(ctx, a.Script, phase, h, limits)
		if runErr != nil {
			return execution{owner: owner, result: asked, err: runErr, duration: took()}, nil
		}
		reqs, reason := readRequests(asked.Inputs)
		if reason != "" {
			return execution{owner: owner, result: asked, duration: took(),
				err: fmt.Errorf("%w: %s", sandbox.ErrScriptFailed, reason)}, nil
		}
		if len(reqs) > 0 {
			answers = r.read(ctx, owner, reqs, dryRun)
			if contextJSON, err = buildContext(trigger, answers); err != nil {
				return execution{}, err
			}
			limits.Timeout = withTimeFor(limits.Timeout, answers)
		}
	}
	if trigger.Request != nil {
		limits.Timeout = withTimeFor(limits.Timeout, map[string]connection.Answer{"": {Data: trigger.Request.Body}})
	}
	result, runErr := r.runtime.Run(ctx, a.Script, contextJSON, h, limits)
	return execution{owner: owner, result: result, err: runErr, duration: took(), inputs: answers, pages: h.read, links: h.links}, nil
}

// A script given what its sources answered has to parse it first, which in
// the sandbox takes about a third of a second for each MB on a laptop, and
// nearly two on an older server CPU, more when it is busy. Its run gets four
// seconds a MB on top of its own, up to ReadTimeout (5 MB, the most a read
// brings, gets 20). Without it, any answer of a megabyte would end the run
// before the script began; at one second a MB, until 2026-11-30, a 2 MB
// answer ran out of time on such a CPU every time, idle or not.
const timePerMB = 4 * time.Second

func withTimeFor(base time.Duration, answers map[string]connection.Answer) time.Duration {
	if base <= 0 {
		base = sandbox.DefaultTimeout
	}
	total := 0
	for _, a := range answers {
		total += len(a.Data) + len(a.Rows)
	}
	extra := time.Duration(int64(timePerMB) * int64(total) / (1 << 20))
	return min(base+extra, connection.ReadTimeout)
}

// inputsExport finds a script's inputs export, in the shapes the sandbox
// takes. A script without one runs once, as before sources.
var inputsExport = regexp.MustCompile(`export\s+(?:async\s+)?function\s+inputs\b|export\s+(?:const|let|var)\s+inputs\s*=`)

func hasInputs(script string) bool { return inputsExport.MatchString(script) }

// asksCall finds a call to actions.ask. An automation whose script makes one
// is an agent in the web UI (docs/adr/0026), listed apart from those that ask
// no model.
var asksCall = regexp.MustCompile(`\bactions\s*\.\s*ask\s*\(`)

// AsksModel says whether a script asks its automation's model.
func AsksModel(script string) bool { return asksCall.MatchString(script) }

func withPhase(contextJSON []byte) ([]byte, error) {
	var ctx map[string]any
	if err := json.Unmarshal(contextJSON, &ctx); err != nil {
		return nil, err
	}
	ctx["phase"] = "inputs"
	return json.Marshal(ctx)
}

var inputNameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)

// readRequests is what an inputs export asked to read, or why it will not
// do: more reads than a run may make, a name a script cannot use, or no
// source named.
func readRequests(raw json.RawMessage) (map[string]connection.ReadRequest, string) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, ""
	}
	var reqs map[string]connection.ReadRequest
	if err := json.Unmarshal(raw, &reqs); err != nil {
		return nil, "inputs must return an object, each of its fields a source(name, request)"
	}
	if len(reqs) > connection.MaxSourceReads {
		return nil, fmt.Sprintf("inputs asked for %d reads; a run makes at most %d", len(reqs), connection.MaxSourceReads)
	}
	for key, req := range reqs {
		if !inputNameRe.MatchString(key) {
			return nil, fmt.Sprintf("%q is not a name an input can have: letters, digits and _", key)
		}
		if strings.TrimSpace(req.Source) == "" {
			return nil, fmt.Sprintf("inputs.%s names no source: give it source(name, request)", key)
		}
	}
	return reqs, ""
}

// read carries out the reads, as the owner may use each source.
func (r *Runner) read(ctx context.Context, owner domain.Actor, reqs map[string]connection.ReadRequest, dryRun bool) map[string]connection.Answer {
	if r.conns == nil {
		out := make(map[string]connection.Answer, len(reqs))
		for key, req := range reqs {
			out[key] = connection.Answer{Connection: req.Source, Error: "this server reads no sources"}
		}
		return out
	}
	return r.conns.Read(ctx, owner, reqs, dryRun)
}

// withRequest adds what another app sent to what a run's record keeps of its
// reads, first, as event.request: so a run can be traced to the request it
// was given, after the request itself is gone (docs/adr/0027).
func withRequest(inputs json.RawMessage, t Trigger) json.RawMessage {
	if t.Answer != nil {
		return withAnswer(inputs, t)
	}
	if t.Reply != nil {
		return withReply(inputs, t)
	}
	if t.Type == EventLater {
		return withLater(inputs, t)
	}
	if t.Request == nil {
		return inputs
	}
	var list []map[string]any
	if len(inputs) > 0 {
		if err := json.Unmarshal(inputs, &list); err != nil {
			return inputs
		}
	}
	entry := map[string]any{
		"input": "event.request", "connection": t.From, "kind": connection.KindIncoming,
		"bytes": len(t.Request.Body), "request_id": t.Request.ID,
	}
	if body := t.Request.Body; len(body) > connection.RecordedBytes {
		entry["answer"], entry["answer_cut"] = string(body[:connection.RecordedBytes]), true
	} else if json.Valid(body) && len(body) > 0 {
		entry["answer"] = json.RawMessage(body)
	} else {
		entry["answer"] = string(body)
	}
	raw, err := json.Marshal(append([]map[string]any{entry}, list...))
	if err != nil {
		return inputs
	}
	return raw
}

// recordedInputs is what a run's record keeps of its reads, in name order.
func recordedInputs(answers map[string]connection.Answer) json.RawMessage {
	if len(answers) == 0 {
		return nil
	}
	keys := make([]string, 0, len(answers))
	for key := range answers {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := make([]map[string]any, 0, len(keys))
	for _, key := range keys {
		out = append(out, answers[key].Recorded(key))
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return nil
	}
	return raw
}

// vet decides whether one proposed action may go ahead, before anything is
// applied: the document it targets, whether the owner may do it, and whether
// whoever it names is there. A non-empty reason is a refusal.
//
// t is what this run's earlier actions took of its limits and whom their
// shares let read, and grows by this one's.
func (r *Runner) vet(
	ctx context.Context, owner domain.Actor, a Automation, trigger Trigger, action sandbox.Action, t *tally,
) (vetted, string) {
	if reason := t.links.misplaced(action); reason != "" {
		return vetted{}, reason
	}
	if holdsALink(r.publicURL, action) {
		return vetted{}, "it holds a media link an API passed back: a link is made only by codna.mediaLink, in the call that sends it, and never passed on"
	}
	switch action.Type {
	case "post":
		_, _, reason := r.postTo(ctx, owner, action)
		return vetted{}, reason
	case "remember", "add":
		return vetted{}, t.keep(a, action)
	case "later":
		l, reason := r.laterOf(ctx, a, trigger, action, t)
		return vetted{later: l}, reason
	case "call":
		if t.calls >= connection.MaxCallsPerRun {
			return vetted{}, fmt.Sprintf("a run makes at most %d calls", connection.MaxCallsPerRun)
		}
		conn, call, reason := r.callTo(ctx, owner, action)
		if reason != "" {
			return vetted{}, reason
		}
		if call.Media, reason = t.links.in(call); reason != "" {
			return vetted{}, reason
		}
		if then := bytes.TrimSpace(action.Then); len(then) > 0 && string(then) != "null" {
			switch {
			case len(then) > connection.MaxThenBytes:
				return vetted{}, fmt.Sprintf("its then is %d KB; a call hands back at most %d KB", len(then)>>10, connection.MaxThenBytes>>10)
			case trigger.Step >= connection.MaxSteps:
				return vetted{}, fmt.Sprintf("this is step %d of its chain, and a chain runs at most %d: this call can't ask for its answer", trigger.Step, connection.MaxSteps)
			}
			call.Then = json.RawMessage(then)
		}
		t.calls++
		if t.called == nil {
			t.called = map[uuid.UUID]bool{}
		}
		first := !t.called[conn.ID]
		t.called[conn.ID] = true
		return vetted{call: &queuedCall{conn: conn, call: call, first: first, step: trigger.Step + 1}}, ""
	case "import":
		if t.imports >= connection.MaxImportsPerRun {
			return vetted{}, fmt.Sprintf("a run imports at most %d files", connection.MaxImportsPerRun)
		}
		if r.conns == nil {
			return vetted{}, "this server has no connections"
		}
		if t.importedToday < 0 {
			n, err := r.store.ImportsSince(ctx, sqlcgen.ImportsSinceParams{AutomationID: a.ID, Since: r.now().Add(-24 * time.Hour)})
			if err != nil {
				return vetted{}, "could not count what it imported today"
			}
			t.importedToday = int(n)
		}
		if t.importedToday+t.imports >= connection.MaxImportsPerDay {
			return vetted{}, fmt.Sprintf("an automation imports at most %d files a day", connection.MaxImportsPerDay)
		}
		conn, imp, reason := r.conns.Importable(ctx, owner, action.Target, action.Payload)
		if reason != "" {
			return vetted{}, reason
		}
		if then := bytes.TrimSpace(action.Then); len(then) > 0 && string(then) != "null" {
			switch {
			case len(then) > connection.MaxThenBytes:
				return vetted{}, fmt.Sprintf("its then is %d KB; an import hands back at most %d KB", len(then)>>10, connection.MaxThenBytes>>10)
			case trigger.Step >= connection.MaxSteps:
				return vetted{}, fmt.Sprintf("this is step %d of its chain, and a chain runs at most %d: this import can't ask for its page", trigger.Step, connection.MaxSteps)
			}
			imp.Then = json.RawMessage(then)
		}
		t.imports++
		return vetted{imp: &queuedImport{conn: conn, imp: imp, step: trigger.Step + 1, depth: trigger.Depth}}, ""
	case "email":
		to, reason := r.emailTo(ctx, owner, a, trigger, action, t)
		return vetted{to: to}, reason
	case "write":
		if action.Drawing != "" {
			doc, d, reason := r.dashboardTo(ctx, owner, action)
			return vetted{doc: doc, drawing: d}, reason
		}
		doc, reason := r.writeTo(ctx, owner, action)
		return vetted{doc: doc}, reason
	case "put_question":
		q, reason := r.questionOf(ctx, owner, a, trigger, action, t)
		return vetted{question: q}, reason
	case "mark_outdated":
		if t.outdated >= MaxOutdatedPerRun {
			return vetted{}, fmt.Sprintf("a run marks at most %d pages outdated", MaxOutdatedPerRun)
		}
		doc, reason := r.outdatedOf(ctx, owner, trigger, action)
		if reason == "" {
			t.outdated++
		}
		return vetted{doc: doc}, reason
	case "suggest_edit":
		if t.suggests >= MaxSuggestionsPerRun {
			return vetted{}, fmt.Sprintf("a run suggests at most %d changes", MaxSuggestionsPerRun)
		}
		sg, reason := r.suggestionOf(ctx, owner, action)
		if reason == "" {
			t.suggests++
		}
		return vetted{suggestion: sg}, reason
	case "ask":
		if t.asks >= model.MaxAsksPerRun {
			return vetted{}, fmt.Sprintf("a run asks at most %d times", model.MaxAsksPerRun)
		}
		ask, reason := r.askOf(ctx, owner, a, action)
		if reason == "" {
			t.asks++
		}
		return vetted{ask: ask}, reason
	}
	doc, err := r.subject(ctx, owner, trigger, action)
	if err != nil {
		return vetted{}, domain.Message(err)
	}
	if reason := r.permitted(owner, action, doc); reason != "" {
		return vetted{}, reason
	}
	// An editor takes back only the shares they made (adr/0020). Refused
	// here, so it is recorded like any refusal, rather than failing inside the
	// transaction and taking every other action down with it.
	if action.Type == "unshare" {
		if d, err := r.sharing.MayRevoke(ctx, owner, doc.ID.String(), action.Principal); err == nil && !d.Allowed {
			return vetted{}, fmt.Sprintf("%s did not share %s with %s, so cannot take it back", owner.Email, doc.Address, action.Principal)
		}
	}
	if reason := r.reachable(ctx, owner, action, doc, t); reason != "" {
		return vetted{}, reason
	}
	if action.Type == "share" {
		r.willRead(ctx, doc, action.Principal, t)
	}
	return vetted{doc: doc}, ""
}

// willRead notes whom a share lets read its document, for the actions after
// it in the run: they are checked before the share is made.
func (r *Runner) willRead(ctx context.Context, doc *document.Document, ref string, t *tally) {
	principal, err := r.sharing.ResolvePrincipal(ctx, ref)
	if err != nil {
		return
	}
	// Everyone has no member rows: it is every active person.
	people := []uuid.UUID{uuid.Nil}
	if principal.Type != domain.PrincipalGroup || principal.Label != "everyone" {
		if people, err = r.sharing.ExpandPrincipal(ctx, principal); err != nil {
			return
		}
	}
	if t.shared == nil {
		t.shared = map[uuid.UUID]map[uuid.UUID]bool{}
	}
	if t.shared[doc.ID] == nil {
		t.shared[doc.ID] = map[uuid.UUID]bool{}
	}
	for _, id := range people {
		t.shared[doc.ID][id] = true
	}
}

// mayRead says whether this person can read the document by the time the
// run's notifications and emails go: they can now, or a share earlier in
// the run gives it to them.
func (r *Runner) mayRead(ctx context.Context, id uuid.UUID, doc *document.Document, t *tally) bool {
	shared := t.shared[doc.ID]
	return shared[uuid.Nil] || shared[id] || r.visibleTo(ctx, id, doc.ID.String())
}

// vetted is what an action that may go ahead resolved to: the page it acts
// on, whom an email goes to, or the ask a run queues.
type vetted struct {
	doc        *document.Document
	to         []connection.Recipient
	ask        *model.Ask
	call       *queuedCall
	imp        *queuedImport
	later      *queuedLater
	suggestion *queuedSuggestion
	drawing    *drawnWrite
	question   *queuedQuestion
}

// drawnWrite is a write that makes a dashboard (docs/adr/0037): the drawing
// it copies, the datasets it writes, and whether the page holds all of it
// already.
type drawnWrite struct {
	copy      dashboard.Copy
	changes   []markdown.DatasetChange
	unchanged bool
}

// MaxSuggestionsPerRun is how many changes one run may suggest
// (docs/adr/0035): suggest's own limits hold too, per page and in all.
const MaxSuggestionsPerRun = 10

// queuedSuggestion is a suggested change that may be made: the page, what
// to suggest, and the diff it makes of the page as it is now.
type queuedSuggestion struct {
	doc  document.Document
	in   suggest.SuggestEditInput
	diff string
}

// queuedCall is a call that may be made: to which connection, what, and
// whether it is the run's first to that connection, whose event makes them
// all in order (docs/adr/0028).
type queuedCall struct {
	conn  connection.Connection
	call  connection.Call
	first bool
	// step is the step its answer's next step will be (docs/adr/0030).
	step int
}

// queuedImport is an import that may be made (docs/adr/0055): from which
// connection, what, the step its page's next step will be, and the depth of
// the run that asked for it.
type queuedImport struct {
	conn  connection.Connection
	imp   connection.Import
	step  int
	depth int
}

// tally is what a run's actions have taken of its limits so far: whom its
// emails go to, which the automation's daily limit counts, its asks, and
// whom its shares let read.
type tally struct {
	emailed int
	asks    int
	calls   int
	// called are the connections this run calls, so the first call to each
	// carries the event that makes them.
	called map[uuid.UUID]bool
	// shared is whom the run's shares so far let read which document
	// (document -> people; uuid.Nil is everyone), so a notification or email
	// to someone the run is about to share with is not refused.
	shared map[uuid.UUID]map[uuid.UUID]bool
	// state is the automation's state as this run's changes so far leave it
	// (docs/adr/0029), to hold it within MaxStateBytes.
	state map[string]json.RawMessage
	// laters is how many later steps this run asked for, and waiting how
	// many its automation had waiting when the first was (docs/adr/0031).
	laters  int
	waiting int
	// suggests is how many changes this run suggested (docs/adr/0035).
	suggests int
	// outdated is how many pages this run marked outdated (docs/adr/0056).
	outdated int
	// questions is how many questions this run put (docs/adr/0045).
	questions int
	// links are the media links the run asked for, which go only in its
	// calls (docs/adr/0055), and imports how many files it imports.
	links   *mediaLinks
	imports int
	// importedToday is how many it imported in the last day, once looked
	// up; -1 until then.
	importedToday int
}

// apply validates every proposed action against the owner's permissions and
// performs the survivors in one transaction.
//
// Partial application never happens: either every surviving action commits or
// none do. A script whose third action failed should not leave the first two
// behind for someone to discover later. A refused action is not a failure --
// it is recorded, and the others go ahead -- and neither is one whose effect
// already holds, such as a share with someone who has access.
func (r *Runner) apply(
	ctx context.Context, owner domain.Actor, a Automation,
	trigger Trigger, runID uuid.UUID, proposed []sandbox.Action, links *mediaLinks,
) ([]AppliedAction, error) {
	out := make([]AppliedAction, 0, len(proposed))
	if len(proposed) == 0 {
		return out, nil
	}

	// Resolved outside the transaction: a rejection is a recorded outcome, not
	// a reason to abort, and resolving inside would roll back the record of
	// why an action was refused.
	type pending struct {
		index  int
		action sandbox.Action
		vetted
	}
	var ready []pending

	t := tally{links: links, importedToday: -1}
	for i, action := range proposed {
		entry := AppliedAction{Action: recorded(action)}
		v, reason := r.vet(ctx, owner, a, trigger, action, &t)
		entry.Reason = reason
		entry.Payload = r.sends(ctx, owner, action, v, reason)
		out = append(out, entry)
		if reason == "" {
			ready = append(ready, pending{index: i, action: action, vetted: v})
		}
	}

	// One transaction for all of them, which the services each action calls
	// join (store.InTx): their reads too, so a notification to someone the
	// script just shared with finds the share.
	var failed *pending
	err := r.store.InTx(ctx, func(ctx context.Context) error {
		for i, p := range ready {
			err := r.perform(ctx, owner, a, p.action, p.vetted, runID, p.index)
			var done alreadyDone
			switch {
			case errors.As(err, &done):
				out[p.index].Reason, out[p.index].Unchanged = string(done), true
			case err != nil:
				out[p.index].Reason = domain.Message(err)
				failed = &ready[i]
				return err
			default:
				out[p.index].Applied = true
				if p.action.Type == "post" || p.action.Type == "email" || p.action.Type == "ask" || p.action.Type == "call" || p.action.Type == "import" {
					// Sent once the run commits; the run's record says how it went.
					out[p.index].Delivery = &Delivery{Status: connection.StatusQueued}
				}
			}
		}
		// What the run had may stay in its state for later runs, which
		// mark what they write with it too (docs/adr/0038).
		if m, ok := domain.MarksFrom(ctx); ok && (len(m.Connections) > 0 || len(m.Pages) > 0) {
			if err := r.store.CarrySources(ctx, sqlcgen.CarrySourcesParams{
				AutomationID: a.ID, ConnectionIds: orNone(m.Connections), PageIds: orNone(m.Pages),
			}); err != nil {
				return fmt.Errorf("mark the automation with where its data came from: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		for _, p := range ready {
			if out[p.index].Applied {
				out[p.index].Applied = false
				out[p.index].Delivery = nil
				out[p.index].Reason = "undone: another action in this run failed"
			}
		}
		if failed == nil {
			return out, err
		}
		return out, fmt.Errorf("%s failed (%s), so nothing this run proposed was applied",
			strings.ReplaceAll(failed.action.Type, "_", " "), out[failed.index].Reason)
	}
	return out, nil
}

// alreadyDone is an action whose effect already holds: not applied, and not
// a failure either, so it neither undoes the run nor counts against the
// automation.
type alreadyDone string

func (d alreadyDone) Error() string { return string(d) }

// subject resolves which document an action targets: the one it names, as
// the owner sees it, or the run's. A notification is about one when the run
// has one, and needs none.
func (r *Runner) subject(
	ctx context.Context, owner domain.Actor, trigger Trigger, action sandbox.Action,
) (*document.Document, error) {
	if !actionNeedsDocument(action.Type) && action.Type != "notify" {
		return nil, nil
	}
	ref := action.Document
	if ref == "" {
		if trigger.Document == nil && action.Type != "notify" {
			return nil, errors.New(
				"this action needs a document, and a scheduled run has no subject: pass { document: ref }")
		}
		return trigger.Document, nil
	}
	doc, err := r.docs.Get(ctx, owner, ref)
	if err != nil {
		return nil, fmt.Errorf("no document %q visible to the automation's owner", ref)
	}
	return &doc, nil
}

// permitted is the gate. It asks the same policy the REST API and MCP ask, of
// the automation's owner, so a script cannot reach past its author.
func (r *Runner) permitted(owner domain.Actor, action sandbox.Action, doc *document.Document) string {
	switch action.Type {
	case "share", "unshare":
		if doc == nil {
			return "no document to share"
		}
		if !doc.Access.CanShare {
			return fmt.Sprintf("%s cannot share %s", owner.Email, doc.Address)
		}
	case "add_tag", "remove_tag":
		if doc == nil {
			return "no document to tag"
		}
		if !doc.Access.CanWrite {
			return fmt.Sprintf("%s cannot edit %s", owner.Email, doc.Address)
		}
	case "notify", "suggest_link":
		// Both are proposals to a person rather than changes to state, and
		// both are bounded by what the recipient can already see when they act
		// on them.
	default:
		return fmt.Sprintf("unknown action %q", action.Type)
	}
	return ""
}

// sends is what a post will send its connection, as its record says it: the
// body, which for Slack wraps a string, not the payload as the script gave it.
// An email's is whom it goes to. Any other action keeps what it had.
func (r *Runner) sends(ctx context.Context, owner domain.Actor, action sandbox.Action, v vetted, reason string) json.RawMessage {
	if action.Type == "email" && reason == "" {
		addresses := make([]string, 0, len(v.to))
		for _, t := range v.to {
			addresses = append(addresses, t.Address)
		}
		raw, _ := json.Marshal(map[string]any{"to": addresses})
		return raw
	}
	if action.Type == "write" && action.Drawing != "" {
		// Which drawing, which datasets, and how much.
		said := map[string]any{"title": action.Title, "drawing": action.Drawing, "bytes": len(action.Content) + len(action.Data)}
		if names := datasetNames(action); len(names) > 0 {
			said["datasets"] = names
		}
		raw, _ := json.Marshal(said)
		return raw
	}
	if action.Type == "write" && writesData(action) {
		// Which datasets, and how much: the page's history has the numbers.
		raw, _ := json.Marshal(map[string]any{"title": action.Title, "datasets": datasetNames(action), "bytes": len(action.Data)})
		return raw
	}
	if action.Type == "write" {
		raw, _ := json.Marshal(map[string]any{"title": action.Title, "bytes": len(action.Content)})
		return raw
	}
	if action.Type == "suggest_edit" && v.suggestion != nil {
		// The diff, as its reviewers will see it: what a dry run shows.
		said := map[string]any{"document": v.suggestion.doc.Address.String(), "diff": clipDiff(v.suggestion.diff)}
		if v.suggestion.in.Title != nil {
			said["title"] = *v.suggestion.in.Title
		}
		if v.suggestion.in.Tags != nil {
			said["tags"] = *v.suggestion.in.Tags
		}
		raw, _ := json.Marshal(said)
		return raw
	}
	if action.Type == "put_question" && v.question != nil {
		// Whom it goes to and what it offers: what a dry run shows.
		labels := make([]string, 0, len(v.question.in.Answers))
		for _, o := range v.question.in.Answers {
			labels = append(labels, o.Label)
		}
		raw, _ := json.Marshal(map[string]any{"to": v.question.in.To, "answers": labels, "then": v.question.step.Then})
		return raw
	}
	if action.Type == "ask" {
		said := map[string]any{"documents": len(action.Documents), "prompt_bytes": len(action.Prompt)}
		if v.ask != nil {
			said["model"] = v.ask.Model
		}
		raw, _ := json.Marshal(said)
		return raw
	}
	if action.Type == "remember" {
		return recorded(action).Payload
	}
	if action.Type == "later" && v.later != nil {
		raw, _ := json.Marshal(map[string]any{"due": v.later.due.Format(time.RFC3339), "then": v.later.then, "key": v.later.key})
		return raw
	}
	if action.Type == "call" {
		if v.call == nil {
			return action.Payload
		}
		raw, _ := json.Marshal(v.call.call)
		return raw
	}
	if action.Type == "import" {
		if v.imp == nil {
			return action.Payload
		}
		raw, _ := json.Marshal(v.imp.imp)
		return raw
	}
	if action.Type != "post" || reason != "" {
		return action.Payload
	}
	_, body, why := r.postTo(ctx, owner, action)
	if why != "" {
		return action.Payload
	}
	return body
}

// MaxWriteBytes is the most a page written by a script holds (docs/adr/0026).
const MaxWriteBytes = 256 << 10

// writeTo answers the page a write goes to -- the one there, or nil when it
// will be made -- or why it may not: not an address, not in output, too
// large, or a page there its owner may not edit.
func (r *Runner) writeTo(ctx context.Context, owner domain.Actor, action sandbox.Action) (*document.Document, string) {
	if writesData(action) {
		return r.dataTo(ctx, owner, action)
	}
	if len(action.Content) > MaxWriteBytes {
		return nil, fmt.Sprintf("the page is %d KB; a script writes at most %d KB", len(action.Content)>>10, MaxWriteBytes>>10)
	}
	if strings.TrimSpace(action.Content) == "" {
		return nil, "a page needs content"
	}
	return r.pageAt(ctx, owner, action.Document)
}

// datasetNames are the datasets a write names, in order.
func datasetNames(action sandbox.Action) []string {
	var names []string
	if changes, err := markdown.DatasetChanges(action.Data); err == nil {
		for _, c := range changes {
			names = append(names, c.Name)
		}
	}
	return names
}

// writesData says a write gives datasets for a dashboard's page, not a
// whole page (docs/adr/0036).
func writesData(action sandbox.Action) bool {
	data := bytes.TrimSpace(action.Data)
	return len(data) > 0 && string(data) != "null"
}

// dataTo answers the dashboard's page a write of data goes to, or why it may
// not: content given too, datasets it cannot write, no page there yet, or
// one that would be too large. The page must be there: data is a
// dashboard's, and publishing it is what makes the page.
func (r *Runner) dataTo(ctx context.Context, owner domain.Actor, action sandbox.Action) (*document.Document, string) {
	if action.Content != "" {
		return nil, "a write gives content or data, not both, unless it gives a drawing too"
	}
	if _, reason := withData("", action); reason != "" {
		return nil, reason
	}
	doc, reason := r.pageAt(ctx, owner, action.Document)
	if reason != "" {
		return nil, reason
	}
	if doc == nil {
		return nil, fmt.Sprintf("there is no page at %s to write data into: publish its dashboard first", action.Document)
	}
	if _, reason := withData(doc.Content, action); reason != "" {
		return nil, reason
	}
	return doc, ""
}

// withData is a page's text with a write's datasets put in, or why they
// cannot be.
func withData(content string, action sandbox.Action) (string, string) {
	changes, err := markdown.DatasetChanges(action.Data)
	if err != nil {
		return "", err.Error()
	}
	if len(changes) == 0 {
		return "", "data names no dataset"
	}
	after, err := markdown.SetDatasets(content, changes)
	if err != nil {
		return "", err.Error()
	}
	if len(after) > MaxWriteBytes {
		return "", fmt.Sprintf("the page would be %d KB; a script writes at most %d KB", len(after)>>10, MaxWriteBytes>>10)
	}
	return after, ""
}

// pageAt answers the page a script's write or ask puts at ref -- the one
// there, or nil when it will be made -- or why it may not: not an address,
// not in output, or a page there its owner may not edit.
func (r *Runner) pageAt(ctx context.Context, owner domain.Actor, ref string) (*document.Document, string) {
	addr, err := domain.ParseAddress(ref)
	if err != nil {
		return nil, fmt.Sprintf("%q is not a page's address, such as output:reports/campaigns/2026-10-28", ref)
	}
	if addr.Space != domain.SpaceOutput {
		return nil, fmt.Sprintf("a script writes only in output, and %s is in %s", addr, addr.Space)
	}
	doc, err := r.docs.Get(ctx, owner, addr.String())
	switch {
	case errors.Is(err, domain.ErrNotFound):
		// A page there the owner cannot see is refused here, as making one
		// at its address would be: otherwise it would fail inside the run's
		// transaction and take every other action with it.
		if _, err := r.store.GetDocumentByAddress(ctx, sqlcgen.GetDocumentByAddressParams{
			Space: sqlcgen.Space(addr.Space), Path: domain.NormalizePath(addr.Path), Slug: addr.Slug,
		}); err == nil {
			return nil, fmt.Sprintf("a page is already at %s, which %s cannot edit", addr, owner.Email)
		}
		return nil, ""
	case err != nil:
		return nil, domain.Message(err)
	case !doc.Access.CanWrite:
		return nil, fmt.Sprintf("%s cannot edit %s", owner.Email, addr)
	}
	return &doc, ""
}

// writeData puts a write's datasets into the dashboard's page as it is now,
// inside the run's transaction: a version saved since the run was checked is
// written into, not over.
func (r *Runner) writeData(ctx context.Context, owner domain.Actor, a Automation, action sandbox.Action, doc *document.Document) error {
	if doc == nil {
		return errors.New("the page was not checked")
	}
	now, err := r.docs.Get(ctx, owner, doc.ID.String())
	if err != nil {
		return err
	}
	after, reason := withData(now.Content, action)
	if reason != "" {
		return errors.New(reason)
	}
	titled := action.Title != "" && action.Title != now.Title
	if after == now.Content && !titled {
		return alreadyDone(now.Address.String() + " holds this data already")
	}
	in := document.UpdateInput{
		Content: &after, ExpectedVersion: &now.Version,
		ChangeSummary: fmt.Sprintf("Data refreshed by the automation “%s”", a.Name),
	}
	if titled {
		in.Title = &action.Title
	}
	_, err = r.docs.Update(ctx, owner, now.ID.String(), in)
	return err
}

// dashboardTo answers the page a write with a drawing goes to -- the one
// there, or nil when it will be made -- and what it writes, or why it may
// not: no content, data it cannot write, a page it may not write, a drawing
// it may not copy, or a page that would be too large (docs/adr/0037).
func (r *Runner) dashboardTo(ctx context.Context, owner domain.Actor, action sandbox.Action) (*document.Document, *drawnWrite, string) {
	if r.dashboards == nil {
		return nil, nil, "this server does not draw dashboards"
	}
	if strings.TrimSpace(action.Content) == "" {
		return nil, nil, "a write with a drawing needs content too: what the dashboard shows"
	}
	var changes []markdown.DatasetChange
	if writesData(action) {
		var err error
		if changes, err = markdown.DatasetChanges(action.Data); err != nil {
			return nil, nil, err.Error()
		}
	}
	doc, reason := r.pageAt(ctx, owner, action.Document)
	if reason != "" {
		return nil, nil, reason
	}
	c, err := r.dashboards.CopyOf(ctx, owner, action.Drawing)
	if err != nil {
		return nil, nil, domain.Message(err)
	}
	title := action.Title
	var keep []markdown.Dataset
	var named []markdown.Source
	href, shown := "", ""
	if doc != nil {
		if title == "" {
			title = doc.Title
		}
		keep = markdown.Datasets(doc.Content)
		named = markdown.Sources(doc.Content)
		shown = r.dashboards.Drawn(ctx, owner, *doc, c)
		href = shown
	}
	if href == "" {
		// A new page's first file, or near enough to weigh the page by.
		addr, _ := domain.ParseAddress(action.Document)
		href = domain.FilesDir(domain.Slugify(addr.Slug)) + "/dashboard.html"
	}
	after, err := dashboard.Compose(action.Content, title, href, keep, named, changes)
	if err != nil {
		return nil, nil, err.Error()
	}
	if len(after) > MaxWriteBytes {
		return nil, nil, fmt.Sprintf("the page would be %d KB; a script writes at most %d KB", len(after)>>10, MaxWriteBytes>>10)
	}
	unchanged := doc != nil && shown != "" && after == doc.Content && title == doc.Title
	return doc, &drawnWrite{copy: c, changes: changes, unchanged: unchanged}, ""
}

// writeDashboard makes the page a write with a drawing names a dashboard,
// or a new version of it, as publishing does: the drawing copied onto it,
// the content, and the datasets (docs/adr/0037).
func (r *Runner) writeDashboard(ctx context.Context, owner domain.Actor, a Automation, action sandbox.Action, v vetted) error {
	if v.drawing == nil {
		return errors.New("the drawing was not checked")
	}
	ref, before := action.Document, int32(0)
	if v.doc != nil {
		now, err := r.docs.Get(ctx, owner, v.doc.ID.String())
		if err != nil {
			return err
		}
		ref, before = now.ID.String(), now.Version
	}
	title := action.Title
	if v.doc == nil && strings.TrimSpace(title) == "" {
		addr, _ := domain.ParseAddress(action.Document)
		title = addr.Slug
	}
	done, err := r.dashboards.Publish(ctx, owner, dashboard.PublishInput{
		Document: ref, Title: title, Description: action.Content, HTML: string(v.drawing.copy.HTML),
		// The data pages its owner named for the drawing it copies.
		Vouched: v.drawing.copy.Named,
		Data:    v.drawing.changes, ChangeSummary: fmt.Sprintf("Written by the automation “%s”", a.Name),
	})
	if err != nil {
		return err
	}
	if !done.Created && done.Document.Version == before {
		return alreadyDone(done.Document.Address.String() + " says this already")
	}
	return nil
}

// recorded is an action as its run's record keeps it: a written page's text
// is the page's, and an ask's prompt its own record's, not the run's.
func recorded(action sandbox.Action) sandbox.Action {
	action.Content = ""
	action.Data = nil
	action.Prompt = ""
	if action.Type == "suggest_edit" {
		// Its diff, in the record's payload, says what the edits do.
		action.Payload = nil
	}
	if action.Type == "remember" && len(action.Payload) > rememberedBytes {
		// A large value is the state's, not the record's: its size will do.
		action.Payload, _ = json.Marshal(map[string]int{"bytes": len(action.Payload)})
	}
	return action
}

// askOf answers the ask a script proposed, resolved -- the model it goes to,
// the pages it gives, by id, and where its answer goes -- or why it may not:
// no prompt, nowhere to put the answer, a page it gives the owner cannot
// read, too much, or the model refused it (switched off, not allowed, no key,
// no price, no budget left).
func (r *Runner) askOf(ctx context.Context, owner domain.Actor, a Automation, action sandbox.Action) (*model.Ask, string) {
	if r.models == nil {
		return nil, "this server does not ask models"
	}
	if strings.TrimSpace(action.Prompt) == "" {
		return nil, "an ask needs a prompt"
	}
	if action.Document == "" {
		return nil, "an ask needs into: the page its answer becomes, such as output:reports/campaigns/2026-10-28"
	}
	if _, reason := r.pageAt(ctx, owner, action.Document); reason != "" {
		return nil, reason
	}
	if len(action.Documents) > model.MaxDocuments {
		return nil, fmt.Sprintf("an ask gives at most %d pages, and this one gives %d", model.MaxDocuments, len(action.Documents))
	}
	size := len(action.Prompt)
	ids := make([]uuid.UUID, 0, len(action.Documents))
	for _, ref := range action.Documents {
		d, err := r.docs.Get(ctx, owner, ref)
		if err != nil {
			return nil, fmt.Sprintf("%s is not a page %s can read", ref, owner.Email)
		}
		if !slices.Contains(ids, d.ID) {
			ids = append(ids, d.ID)
			size += len(d.Content)
		}
	}
	if size > model.MaxAskBytes {
		return nil, fmt.Sprintf("the prompt and its pages are %d KB; an ask is at most %d KB", size>>10, model.MaxAskBytes>>10)
	}
	m, _, reason := r.models.Check(ctx, a.Model)
	if reason != "" {
		return nil, reason
	}
	addr, _ := domain.ParseAddress(action.Document)
	marks, _ := domain.MarksFrom(ctx)
	return &model.Ask{
		AutomationID: a.ID, AutomationName: a.Name, Owner: owner.ID, Model: m,
		Prompt: action.Prompt, Documents: ids, Into: addr.String(), Title: action.Title,
		Sources: marks.Connections, SourcePages: marks.Pages,
	}, ""
}

// postTo answers the connection a post names, as the automation's owner may
// use it (docs/adr/0025), and what it will send, or why it may not:
// connections switched off, no such connection for them, one switched off, or
// a payload it will not take.
func (r *Runner) postTo(ctx context.Context, owner domain.Actor, action sandbox.Action) (connection.Connection, json.RawMessage, string) {
	if r.conns == nil {
		return connection.Connection{}, nil, "this server does not post to connections"
	}
	conn, reason := r.conns.Usable(ctx, owner, action.Target)
	if reason != "" {
		return conn, nil, reason
	}
	body, reason := connection.Body(conn.Kind, action.Payload)
	return conn, body, reason
}

// callTo answers the API connection a call names, as the automation's owner
// may use it, and the call as it will be made, or why it may not be
// (docs/adr/0028).
func (r *Runner) callTo(ctx context.Context, owner domain.Actor, action sandbox.Action) (connection.Connection, connection.Call, string) {
	if r.conns == nil {
		return connection.Connection{}, connection.Call{}, "this server calls no connections"
	}
	return r.conns.Callable(ctx, owner, action.Target, action.Payload)
}

// emailTo answers whom an email goes to, or why it may not go: email switched
// off or without mail settings, a subject or body it will not take, nobody to
// send it to, or the automation's daily limit. "me" is the owner; a group is
// each of its members who is an active person, and Everyone is every one.
// A run with a subject document emails only those who can read it, or whom
// a share earlier in the run lets read it. t is what the run's earlier
// actions took, and grows by this one's recipients.
func (r *Runner) emailTo(
	ctx context.Context, owner domain.Actor, a Automation, trigger Trigger, action sandbox.Action, t *tally,
) ([]connection.Recipient, string) {
	if r.conns == nil {
		return nil, "this server does not send email"
	}
	if reason := r.conns.EmailRefused(ctx); reason != "" {
		return nil, reason
	}
	if reason := connection.CheckEmail(action.Subject, action.Body); reason != "" {
		return nil, reason
	}
	named := strings.TrimSpace(action.Principal)
	ref := named
	switch ref {
	case "":
		return nil, "an email needs someone to go to: a member's address, 'me' or 'group:slug'"
	case "me":
		ref = owner.ID.String()
	}
	principal, err := r.sharing.ResolvePrincipal(ctx, ref)
	if err != nil {
		return nil, domain.Message(err)
	}
	if principal.Agent {
		return nil, fmt.Sprintf("%s is an agent, which has no mailbox", named)
	}
	var ids []uuid.UUID
	if principal.Type == domain.PrincipalGroup && principal.Label == "everyone" {
		// Everyone has no member rows: it is every active person.
		active := true
		people, err := r.store.ListUsers(ctx, sqlcgen.ListUsersParams{ActiveOnly: &active, RowLimit: 10_000})
		if err != nil {
			return nil, "could not read who is a member"
		}
		for _, p := range people {
			ids = append(ids, p.ID)
		}
	} else if ids, err = r.sharing.ExpandPrincipal(ctx, principal); err != nil {
		return nil, domain.Message(err)
	}

	// The run's document: one the script names, or the run's subject.
	doc := trigger.Document
	if action.Document != "" {
		d, err := r.docs.Get(ctx, owner, action.Document)
		if err != nil {
			return nil, fmt.Sprintf("no document %q visible to the automation's owner", action.Document)
		}
		doc = &d
	}

	var to []connection.Recipient
	for _, id := range ids {
		u, err := r.store.GetUser(ctx, id)
		if err != nil || !u.IsActive || u.Kind != string(domain.KindPerson) {
			continue
		}
		// An email about a document goes only to those who can read it, as a
		// notification does: anyone else would learn of it from their inbox.
		// Someone an earlier share gives it to can read it once the run
		// commits, which is when the email is sent.
		if doc != nil && !r.mayRead(ctx, id, doc, t) {
			continue
		}
		to = append(to, connection.Recipient{ID: u.ID, Name: u.Name, Address: u.Email})
	}
	switch {
	case len(to) > 0:
	case doc != nil:
		return nil, fmt.Sprintf("nobody %s names can read %s", named, doc.Address)
	case principal.Type == domain.PrincipalUser:
		return nil, fmt.Sprintf("%s is not an active member", named)
	default:
		return nil, fmt.Sprintf("%s has no members to email", named)
	}

	sent, err := r.conns.SentToday(ctx, a.ID, r.now)
	if err != nil {
		return nil, "could not count the emails it sent today"
	}
	if sent+t.emailed+len(to) > connection.MaxEmailsPerDay {
		return nil, fmt.Sprintf("an automation sends at most %d emails a day: this one sent %d in the last 24 hours, and this would send %d more",
			connection.MaxEmailsPerDay, sent, t.emailed+len(to))
	}
	t.emailed += len(to)
	return to, ""
}

// reachable refuses an action naming someone who is not there to receive it:
// nobody by that address, a group with nobody in it, or a notification about
// a document none of them can read. That is the commonest reason a script
// "does nothing", and it is the script's mistake, not a failure of the run --
// so it is refused here, before the transaction, and the other actions go
// ahead.
func (r *Runner) reachable(
	ctx context.Context, owner domain.Actor, action sandbox.Action, doc *document.Document, t *tally,
) string {
	ref := action.Principal
	switch action.Type {
	case "share", "unshare":
	case "notify":
		// The owner can read the run's document: it was resolved as them.
		if ref == "" || ref == "me" {
			return ""
		}
	default:
		return ""
	}
	principal, err := r.sharing.ResolvePrincipal(ctx, ref)
	if err != nil {
		return domain.Message(err)
	}
	if action.Type != "notify" {
		return ""
	}
	members, err := r.sharing.ExpandPrincipal(ctx, principal)
	if err != nil {
		return domain.Message(err)
	}
	if len(members) == 0 {
		return fmt.Sprintf("%s has no members to notify", ref)
	}
	if doc == nil {
		return ""
	}
	// notify skips anyone who cannot read it, so with none who can it would
	// be recorded as applied and reach nobody.
	for _, id := range members {
		if r.mayRead(ctx, id, doc, t) {
			return ""
		}
	}
	return fmt.Sprintf("nobody %s names can read %s", ref, doc.Address)
}

func (r *Runner) perform(
	ctx context.Context, owner domain.Actor, a Automation,
	action sandbox.Action, v vetted, runID uuid.UUID, index int,
) error {
	doc, to := v.doc, v.to
	switch action.Type {
	case "ask":
		if v.ask == nil {
			return errors.New("the ask was not checked")
		}
		ask := *v.ask
		ask.RunID, ask.Index = runID, index
		return model.Queue(ctx, r.store.Queries, ask)

	case "post":
		conn, body, reason := r.postTo(ctx, owner, action)
		if reason != "" {
			return errors.New(reason)
		}
		return connection.Queue(ctx, r.store.Queries, a.ID, runID, index, conn, body)

	case "later":
		l := v.later
		if l == nil {
			return errors.New("the later step was not checked")
		}
		if l.key != nil {
			if err := r.store.ReplaceLater(ctx, sqlcgen.ReplaceLaterParams{AutomationID: a.ID, Key: l.key}); err != nil {
				return err
			}
		}
		return r.store.CreateLater(ctx, sqlcgen.CreateLaterParams{
			ID: domain.NewID(), AutomationID: a.ID, DueAt: l.due, Key: l.key, ThenValue: l.then,
			Step: int32(l.step), AskedByRun: runID,
		})

	case "remember":
		value := action.Payload
		if len(bytes.TrimSpace(value)) == 0 {
			value = json.RawMessage("null")
		}
		return r.store.RememberState(ctx, sqlcgen.RememberStateParams{ID: a.ID, Key: action.Target, Value: value})

	case "add":
		var by float64
		if err := json.Unmarshal(action.Payload, &by); err != nil {
			return errors.New("the number to add was not checked")
		}
		return r.store.AddState(ctx, sqlcgen.AddStateParams{ID: a.ID, Key: action.Target, By: by})

	case "call":
		if v.call == nil {
			return errors.New("the call was not checked")
		}
		return connection.QueueCall(ctx, r.store.Queries, a.ID, runID, index, v.call.conn, v.call.call, v.call.step, v.call.first)

	case "import":
		if v.imp == nil {
			return errors.New("the import was not checked")
		}
		return connection.QueueImport(ctx, r.store.Queries, a.ID, runID, index, v.imp.conn, v.imp.imp, v.imp.step, v.imp.depth)

	case "email":
		return connection.QueueEmail(ctx, r.store.Queries, a.ID, runID, index, to, action.Subject, action.Body)

	case "write":
		if action.Drawing != "" {
			return r.writeDashboard(ctx, owner, a, action, v)
		}
		if writesData(action) {
			return r.writeData(ctx, owner, a, action, doc)
		}
		// The page's history says what wrote it: the automation, as its
		// owner (docs/adr/0026).
		summary := fmt.Sprintf("Written by the automation “%s”", a.Name)
		if doc != nil {
			in := document.UpdateInput{Content: &action.Content, ChangeSummary: summary}
			if action.Title != "" {
				in.Title = &action.Title
			}
			_, err := r.docs.Update(ctx, owner, doc.ID.String(), in)
			return err
		}
		addr, err := domain.ParseAddress(action.Document)
		if err != nil {
			return err
		}
		title := action.Title
		if strings.TrimSpace(title) == "" {
			title = addr.Slug
		}
		_, err = r.docs.Create(ctx, owner, document.CreateInput{
			Space: addr.Space, Path: addr.Path, Slug: addr.Slug, Title: title, Content: action.Content,
			ChangeSummary: summary,
		})
		return err

	case "share":
		permission := domain.Permission(action.Permission)
		if permission == "" {
			permission = domain.PermissionRead
		}
		res, err := r.sharing.Share(ctx, owner, sharing.ShareRequest{
			DocumentRefs: []string{doc.ID.String()},
			Recipient:    action.Principal,
			Permission:   permission,
			// Recorded so "why can this person see this?" stays answerable
			// months later, and names the mechanism rather than a person.
			Reason: "script",
		})
		if err != nil {
			return err
		}
		if len(res.Granted) == 0 {
			if len(res.Skipped) > 0 {
				if res.Skipped[0].Reason == sharing.ReasonAlreadyHasAccess {
					return alreadyDone(res.Skipped[0].Reason)
				}
				return errors.New(res.Skipped[0].Reason)
			}
			return errors.New("nothing was shared")
		}
		return nil

	case "unshare":
		return r.sharing.Revoke(ctx, owner, doc.ID.String(), action.Principal)

	case "add_tag", "remove_tag":
		return r.retag(ctx, owner, action, doc)

	case "notify":
		return r.notify(ctx, owner, a, action, doc)

	case "suggest_link":
		return r.suggestLink(ctx, owner, a, action, doc)

	case "suggest_edit":
		return r.suggestEdit(ctx, owner, a, v.suggestion)

	case "mark_outdated":
		return r.markOutdated(ctx, owner, a, action, doc)

	case "put_question":
		return r.putQuestion(ctx, owner, a, v.question)
	}
	return fmt.Errorf("unknown action %q", action.Type)
}

func (r *Runner) retag(
	ctx context.Context, owner domain.Actor, action sandbox.Action, doc *document.Document,
) error {
	tag := domain.Slugify(action.Tag)
	if tag == "" {
		return fmt.Errorf("%q is not a usable tag", action.Tag)
	}

	// Read again, inside the run's transaction: an earlier action in the
	// same run may have tagged it already, and building on the copy from
	// before the run would quietly drop that tag again.
	current, err := r.docs.Get(ctx, owner, doc.ID.String())
	if err != nil {
		return err
	}
	doc = &current

	tags := make([]string, 0, len(doc.Tags)+1)
	present := false
	for _, t := range doc.Tags {
		if t == tag {
			present = true
			if action.Type == "remove_tag" {
				continue
			}
		}
		tags = append(tags, t)
	}
	// Already so: doing nothing is right, and writing a revision that changes
	// nothing would fill the history a user asked to keep clean. Recorded as
	// already so, in the words a dry run uses, not as applied.
	switch {
	case action.Type == "add_tag" && present:
		return alreadyDone("already tagged " + action.Tag)
	case action.Type == "remove_tag" && !present:
		return alreadyDone("not tagged " + action.Tag)
	case action.Type == "add_tag":
		tags = append(tags, tag)
	}

	summary := fmt.Sprintf("automation: %s %q", strings.ReplaceAll(action.Type, "_", " "), tag)
	_, err = r.docs.Update(ctx, owner, doc.ID.String(), document.UpdateInput{
		Tags: &tags, ChangeSummary: summary,
	})
	return err
}

func (r *Runner) notify(
	ctx context.Context, owner domain.Actor, a Automation,
	action sandbox.Action, doc *document.Document,
) error {
	// "me" is the owner, which is what a script means by it: the script runs
	// as them, and the inbox it can reach without asking anyone is theirs.
	ref := action.Principal
	if ref == "" || ref == "me" {
		ref = owner.ID.String()
	}
	principal, err := r.sharing.ResolvePrincipal(ctx, ref)
	if err != nil {
		return err
	}

	recipients, err := r.sharing.ExpandPrincipal(ctx, principal)
	if err != nil {
		return err
	}
	if len(recipients) == 0 {
		return fmt.Errorf("%s has no members to notify", ref)
	}

	payload := map[string]any{
		"automation":      a.Name,
		"automation_id":   a.ID,
		"message":         action.Message,
		"from":            owner.Email,
		"notified_via":    "automation",
		"subject_address": "",
	}
	var subjectID *uuid.UUID
	if doc != nil {
		payload["subject_address"] = doc.Address.String()
		payload["subject_title"] = doc.Title
		id := doc.ID
		subjectID = &id
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	batch := domain.NewID()
	for _, recipient := range recipients {
		// A notification naming a document the recipient cannot open is worse
		// than none: it discloses that the document exists and its title, and
		// leaves them with a dead end.
		if doc != nil && !r.visibleTo(ctx, recipient, doc.ID.String()) {
			continue
		}
		if _, err := r.store.CreateNotification(ctx, sqlcgen.CreateNotificationParams{
			ID: domain.NewID(), RecipientID: recipient, Type: "automation.message",
			SubjectType: "automation", SubjectID: subjectID,
			Payload: encoded, RequiresDecision: false, BatchID: &batch,
		}); err != nil {
			return err
		}
	}
	return nil
}

func (r *Runner) suggestLink(
	ctx context.Context, owner domain.Actor, a Automation,
	action sandbox.Action, doc *document.Document,
) error {
	if doc == nil {
		return errors.New("a link suggestion needs a source document")
	}
	rationale := action.Rationale
	if rationale == "" {
		rationale = "proposed by automation " + a.Name
	}
	// Through the same service an agent uses over MCP, so a script is held to
	// the same rules: no links from raw, and a rejected pair stays rejected.
	_, err := suggest.New(r.store, r.docs).Propose(ctx, owner, doc.ID.String(), action.Target, rationale)
	if errors.Is(err, domain.ErrConflict) {
		// Proposed before, and decided or waiting: nothing more to do.
		return alreadyDone(domain.Message(err))
	}
	return err
}

// suggestionOf answers the change a script suggested, resolved against the
// page as it is now, or why it may not be suggested: no reason, edits that
// are not edit_document's, a page the owner cannot read or in raw, edits
// that do not apply, or a change that changes nothing (docs/adr/0035).
// Checked here, so a refusal is recorded and the run's other actions go
// ahead, rather than failing inside the transaction.
func (r *Runner) suggestionOf(ctx context.Context, owner domain.Actor, action sandbox.Action) (*queuedSuggestion, string) {
	reason := strings.TrimSpace(action.Rationale)
	if reason == "" {
		return nil, "say why: a suggested change needs a reason, which its reviewer reads first"
	}
	var in suggest.SuggestEditInput
	in.Reason = reason
	if p := bytes.TrimSpace(action.Payload); len(p) > 0 && string(p) != "null" {
		if err := json.Unmarshal(p, &in.Edits); err != nil {
			return nil, "its edits are a list of edit_document's, such as [{ op: 'replace', old, new }]: " + err.Error()
		}
	}
	if action.Title != "" {
		title := action.Title
		in.Title = &title
	}
	if action.Tags != nil {
		tags := action.Tags
		in.Tags = &tags
	}
	if len(in.Edits) == 0 && in.Title == nil && in.Tags == nil {
		return nil, "nothing to suggest: give edits, a title, or tags"
	}
	if action.Document == "" {
		return nil, "a suggested change needs the page it changes, such as 'wiki:campaigns/welcome-series'"
	}
	doc, err := r.docs.Get(ctx, owner, action.Document)
	if err != nil {
		return nil, fmt.Sprintf("no document %q visible to the automation's owner", action.Document)
	}
	if doc.Address.Space == domain.SpaceRaw {
		return nil, fmt.Sprintf("%s is in raw, which is never edited", doc.Address)
	}
	after := doc.Content
	if len(in.Edits) > 0 {
		if after, _, err = markdown.ApplyEdits(doc.Content, in.Edits); err != nil {
			return nil, fmt.Sprintf("it does not apply to %s as it is now (v%d): %s", doc.Address, doc.Version, err)
		}
	}
	titled := in.Title != nil && strings.TrimSpace(*in.Title) != doc.Title
	if after == doc.Content && !titled && in.Tags == nil {
		return nil, fmt.Sprintf("it changes nothing: %s already reads that way", doc.Address)
	}
	return &queuedSuggestion{doc: doc, in: in, diff: document.UnifiedDiff(doc.Content, after)}, ""
}

// suggestEdit makes the suggestion through the same service an AI tool uses
// over MCP, as the owner, named with the automation (docs/adr/0035).
func (r *Runner) suggestEdit(ctx context.Context, owner domain.Actor, a Automation, sg *queuedSuggestion) error {
	if sg == nil {
		return errors.New("the suggestion was not checked")
	}
	ctx = domain.WithVia(ctx, domain.ViaAutomationNamed(a.Name))
	_, err := suggest.New(r.store, r.docs).SuggestEdit(ctx, owner, sg.doc.ID.String(), sg.in)
	if errors.Is(err, domain.ErrConflict) || errors.Is(err, domain.ErrInvalid) {
		// Waiting already, decided before, or the page moved since it was
		// checked: said in the record, and the run's other actions stand.
		return alreadyDone(domain.Message(err))
	}
	return err
}

// MaxOutdatedPerRun is how many pages one run may mark outdated
// (docs/adr/0056).
const MaxOutdatedPerRun = 20

// outdatedOf resolves the page a script marks outdated, the subject when it
// names none, or says why it may not be: no checks here, not a wiki page,
// or no reason given. Who may mark it is the check service's to say when
// the mark is made; anyone who can read a page may.
func (r *Runner) outdatedOf(ctx context.Context, owner domain.Actor, trigger Trigger, action sandbox.Action) (*document.Document, string) {
	if r.checks == nil {
		return nil, "this server keeps no checks"
	}
	if strings.TrimSpace(action.Rationale) == "" {
		return nil, "say why the page is outdated: what is wrong, and where"
	}
	if len(strings.TrimSpace(action.Rationale)) > check.MaxReasonBytes {
		return nil, fmt.Sprintf("a reason takes at most %d bytes", check.MaxReasonBytes)
	}
	doc, err := r.subject(ctx, owner, trigger, action)
	if err != nil {
		return nil, domain.Message(err)
	}
	if doc == nil {
		return nil, "no page to mark outdated: name one, such as 'wiki:ops/deploy'"
	}
	if doc.Address.Space != domain.SpaceWiki {
		return nil, fmt.Sprintf("%s is not in the wiki: only wiki pages are checked", doc.Address)
	}
	return doc, ""
}

// markOutdated marks a page outdated as the automation's owner, named with
// the automation, as a suggested change is (docs/adr/0035).
func (r *Runner) markOutdated(ctx context.Context, owner domain.Actor, a Automation, action sandbox.Action, doc *document.Document) error {
	if doc == nil || r.checks == nil {
		return errors.New("the page was not checked")
	}
	ctx = domain.WithVia(ctx, domain.ViaAutomationNamed(a.Name))
	_, _, err := r.checks.Mark(ctx, owner, doc.ID.String(), check.Input{
		State: check.Outdated, Reason: action.Rationale, Automation: &check.Automation{ID: a.ID, Name: a.Name},
	})
	if errors.Is(err, domain.ErrInvalid) || errors.Is(err, domain.ErrConflict) {
		return alreadyDone(domain.Message(err))
	}
	return err
}

// clipDiff keeps a run's record of a suggested diff short.
func clipDiff(diff string) string {
	const max = 16 << 10
	if len(diff) <= max {
		return diff
	}
	cut := diff[:max]
	if i := strings.LastIndexByte(cut, '\n'); i > 0 {
		cut = cut[:i+1]
	}
	return cut + "… (cut: the suggestion holds all of it)\n"
}

func (r *Runner) visibleTo(ctx context.Context, userID uuid.UUID, ref string) bool {
	actor, err := r.auth.ActorByID(ctx, userID)
	if err != nil {
		return false
	}
	_, err = r.docs.Get(ctx, actor, ref)
	return err == nil
}

/* --------------------------------------------------------------- records -- */

type runRecord struct {
	id       uuid.UUID
	status   Status
	limitHit string
	duration int32
	reads    int32
	actions  []AppliedAction
	logs     string
	err      string
	inputs   json.RawMessage
}

// refuse records a run that could not start, and why.
func (r *Runner) refuse(ctx context.Context, a Automation, trigger Trigger, reason string) (Run, error) {
	return r.record(ctx, a, trigger, runRecord{status: StatusFailed, err: reason, inputs: withRequest(nil, trigger)})
}

func (r *Runner) record(ctx context.Context, a Automation, trigger Trigger, rec runRecord) (Run, error) {
	encoded, err := json.Marshal(emptyActions(rec.actions))
	if err != nil {
		return Run{}, err
	}

	id := rec.id
	if id == uuid.Nil {
		id = domain.NewID()
	}
	var given json.RawMessage
	if len(trigger.State) > 2 && len(trigger.State) <= MaxStateBytes {
		given = trigger.State // a run can be replayed from its record (adr/0029)
	}
	row, err := r.store.RecordAutomationRun(ctx, sqlcgen.RecordAutomationRunParams{
		ID: id, AutomationID: a.ID, EventID: trigger.EventID,
		Status: sqlcgen.RunStatus(rec.status), DurationMs: &rec.duration,
		LimitHit: optional(rec.limitHit), Actions: encoded, Reads: rec.reads,
		Logs: optional(rec.logs), Error: optional(rec.err), Inputs: rec.inputs, State: given,
	})
	if err != nil {
		return Run{}, fmt.Errorf("record run: %w", err)
	}

	run := viewRun(row)
	if run.Failed() {
		r.disableIfPersistentlyBroken(ctx, a)
	}
	return run, nil
}

// disableIfPersistentlyBroken turns off an automation whose last several runs
// all failed, refusals included (Run.Failed), and keeps why on it.
//
// A script that has been erroring since a schema change three weeks ago should
// not stay quietly broken: it burns a sandbox on every matching event and its
// owner believes it is working.
func (r *Runner) disableIfPersistentlyBroken(ctx context.Context, a Automation) {
	// Already off: run by hand, most likely to find out what is wrong. Each
	// failure there is no news, and must not replace why it went off.
	if !a.Enabled {
		return
	}
	rows, err := r.store.RecentAutomationRuns(ctx, sqlcgen.RecentAutomationRunsParams{
		AutomationID: a.ID, RowLimit: failureWindow,
	})
	if err != nil || len(rows) < failureWindow {
		return
	}
	for _, row := range rows {
		if !viewRun(row).Failed() {
			return
		}
	}

	last := whatWentWrong(viewRun(rows[0]))
	reason := fmt.Sprintf("Switched off after %d runs in a row failed. The last one: %s",
		failureWindow, last)
	if err := r.store.SwitchOffFailingAutomation(ctx, sqlcgen.SwitchOffFailingAutomationParams{
		ID: a.ID, Reason: &reason,
	}); err != nil {
		r.log.Error("could not disable a failing automation", "automation", a.ID, "error", err)
		return
	}
	r.log.Warn("automation disabled after repeated failures",
		"automation", a.ID, "name", a.Name, "failures", failureWindow)

	payload, err := json.Marshal(map[string]any{
		"automation": a.Name, "automation_id": a.ID,
		"message": fmt.Sprintf("%q was switched off after %d runs in a row failed. The last one: %s",
			a.Name, failureWindow, last),
	})
	if err != nil {
		return
	}
	if _, err := r.store.CreateNotification(ctx, sqlcgen.CreateNotificationParams{
		ID: domain.NewID(), RecipientID: a.OwnerID, Type: "automation.disabled",
		SubjectType: "automation", SubjectID: &a.ID, Payload: payload,
		RequiresDecision: false,
	}); err != nil {
		r.log.Error("could not notify an automation owner", "automation", a.ID, "error", err)
	}

	if r.disabled != nil {
		r.disabled(ctx, a, reason)
	}
}

// whatWentWrong is a failed run in a sentence its owner can act on.
func whatWentWrong(run Run) string {
	if run.Error != "" {
		return run.Error
	}
	for _, a := range run.Actions {
		if a.refused() && a.Reason != "" {
			return "CoDNA refused everything it proposed: " + a.Reason
		}
	}
	return string(run.Status)
}

func statusFor(err error) Status {
	switch {
	case errors.Is(err, sandbox.ErrTimeout):
		return StatusTimeout
	case errors.Is(err, sandbox.ErrMemory),
		errors.Is(err, sandbox.ErrTooManyActions),
		errors.Is(err, sandbox.ErrTooManyReads):
		return StatusRejected
	default:
		return StatusFailed
	}
}

func limitFor(err error) string {
	switch {
	case errors.Is(err, sandbox.ErrTimeout):
		return "execution_time"
	case errors.Is(err, sandbox.ErrMemory):
		return "memory"
	case errors.Is(err, sandbox.ErrTooManyActions):
		return "actions"
	case errors.Is(err, sandbox.ErrTooManyReads):
		return "reads"
	default:
		return ""
	}
}

func actionNeedsDocument(kind string) bool {
	switch kind {
	case "share", "unshare", "add_tag", "remove_tag", "suggest_link", "mark_outdated":
		return true
	}
	return false
}

func emptyActions(a []AppliedAction) []AppliedAction {
	if a == nil {
		return []AppliedAction{}
	}
	return a
}

// buildContext assembles the single argument a script is called with.
func buildContext(t Trigger, answers map[string]connection.Answer) ([]byte, error) {
	ctx := map[string]any{
		"event": map[string]any{
			"type": t.Type,
			"at":   t.At.UTC().Format(time.RFC3339),
		},
	}
	if t.EventID != nil {
		ctx["event"].(map[string]any)["id"] = t.EventID.String()
	}
	if !t.Due.IsZero() {
		ctx["event"].(map[string]any)["due"] = t.Due.UTC().Format(time.RFC3339)
	}
	if !t.Previous.IsZero() {
		ctx["event"].(map[string]any)["previous"] = t.Previous.Format(time.RFC3339)
	}
	if t.Type == EventLater {
		event := ctx["event"].(map[string]any)
		event["step"] = t.Step
		if len(t.Then) > 0 {
			event["then"] = t.Then
		} else {
			event["then"] = nil
		}
	}
	if t.Document != nil {
		doc := viewScriptDoc(*t.Document, true)
		doc.Check = t.DocCheck
		ctx["doc"] = doc
	}
	if len(t.Comment) > 0 {
		var c any
		if json.Unmarshal(t.Comment, &c) == nil {
			ctx["event"].(map[string]any)["comment"] = c
		}
	}
	if t.Question != nil {
		ctx["event"].(map[string]any)["question"] = questionForScript(*t.Question, t.WaitingOn, t.QuestionURL)
	}
	if len(t.Kept) > 0 {
		var kept any
		if json.Unmarshal(t.Kept, &kept) == nil {
			ctx["event"].(map[string]any)["state"] = kept
		}
	}
	if len(t.Check) > 0 {
		var c any
		if json.Unmarshal(t.Check, &c) == nil {
			ctx["event"].(map[string]any)["check"] = c
		}
	}
	if len(t.Gap) > 0 {
		var g any
		if json.Unmarshal(t.Gap, &g) == nil {
			ctx["event"].(map[string]any)["gap"] = g
		}
	}
	if len(t.Session) > 0 {
		var v any
		if json.Unmarshal(t.Session, &v) == nil {
			ctx["event"].(map[string]any)["session"] = v
		}
	}
	if len(t.Feedback) > 0 {
		var f any
		if json.Unmarshal(t.Feedback, &f) == nil {
			ctx["event"].(map[string]any)["feedback"] = f
		}
	}
	if t.Actor != nil {
		ctx["actor"] = map[string]any{
			"id": t.Actor.ID.String(), "email": t.Actor.Email, "name": t.Actor.Name,
		}
	}
	if t.Recipient != nil {
		ctx["recipient"] = map[string]any{
			"id": t.Recipient.ID.String(), "email": t.Recipient.Email, "name": t.Recipient.Name,
		}
	}
	if len(t.State) > 0 {
		ctx["state"] = t.State
	}
	if t.Answer != nil {
		event := ctx["event"].(map[string]any)
		answer := map[string]any{"method": t.Answer.Method, "path": t.Answer.Path, "connection": t.Answer.Connection}
		if t.Answer.Status != 0 {
			answer["status"] = t.Answer.Status
		}
		if len(t.Answer.Data) > 0 {
			answer["data"] = t.Answer.Data
		}
		if t.Answer.Text != "" {
			answer["text"] = t.Answer.Text
		}
		if t.Answer.Error != "" {
			answer["error"] = t.Answer.Error
		}
		if t.Answer.Document != nil {
			// An import's page (docs/adr/0055).
			answer["address"], answer["document"], answer["bytes"] = t.Answer.Address, t.Answer.Document.String(), t.Answer.Bytes
		}
		event["answer"], event["step"] = answer, t.Step
		if len(t.Then) > 0 {
			event["then"] = t.Then
		} else {
			event["then"] = nil
		}
	}
	if t.Reply != nil {
		event := ctx["event"].(map[string]any)
		event["answer"], event["step"] = t.Reply, t.Step
		if len(t.Then) > 0 {
			event["then"] = t.Then
		} else {
			event["then"] = nil
		}
	}
	if t.Request != nil {
		ctx["event"].(map[string]any)["request"] = connection.ForScript(*t.Request, t.From)
		if t.EventID == nil {
			// Run by hand: the request's id stands for the event's, as it
			// does when one arrives.
			ctx["event"].(map[string]any)["id"] = t.Request.ID.String()
		}
	}
	if answers != nil {
		inputs := make(map[string]any, len(answers))
		for key, a := range answers {
			inputs[key] = a.ForScript()
		}
		ctx["inputs"] = inputs
	}
	return json.Marshal(ctx)
}

/* ----------------------------------------------------------- its state -- */

// What an automation keeps between runs (docs/adr/0029).
const (
	// MaxStateBytes is the most an automation's state may be, as JSON.
	MaxStateBytes = 64 << 10
	// maxStateKey is the longest a key may be.
	maxStateKey = 200
	// rememberedBytes is the most of a value a run's record keeps.
	rememberedBytes = 4 << 10
)

// keep checks one change to the state, as this run's changes before it leave
// the state, and makes it there: a key, a value or a number, and no more
// than MaxStateBytes in all. A non-empty reason is a refusal.
func (t *tally) keep(a Automation, action sandbox.Action) string {
	key := action.Target
	if strings.TrimSpace(key) == "" || len(key) > maxStateKey {
		return fmt.Sprintf("a key is a name of at most %d characters", maxStateKey)
	}
	if t.state == nil {
		t.state = map[string]json.RawMessage{}
		_ = json.Unmarshal(a.State, &t.state)
	}
	value := bytes.TrimSpace(action.Payload)
	switch action.Type {
	case "add":
		var by float64
		if err := json.Unmarshal(value, &by); err != nil || math.IsInf(by, 0) || math.IsNaN(by) {
			return "actions.add adds a number"
		}
		var have float64
		_ = json.Unmarshal(t.state[key], &have)
		value, _ = json.Marshal(have + by)
	default:
		if len(value) == 0 || string(value) == "null" {
			delete(t.state, key)
			return ""
		}
	}
	before, had := t.state[key]
	t.state[key] = json.RawMessage(value)
	if size, _ := json.Marshal(t.state); len(size) > MaxStateBytes {
		if had {
			t.state[key] = before
		} else {
			delete(t.state, key)
		}
		return fmt.Sprintf("that would take what it keeps to %d KB; an automation keeps at most %d KB", len(size)>>10, MaxStateBytes>>10)
	}
	return ""
}

// withAnswer adds the call's answer a next step was given to what its record
// keeps, first, as event.answer, cut as a read's answer is (docs/adr/0030).
func withAnswer(inputs json.RawMessage, t Trigger) json.RawMessage {
	var list []map[string]any
	if len(inputs) > 0 {
		if err := json.Unmarshal(inputs, &list); err != nil {
			return inputs
		}
	}
	a := t.Answer
	entry := map[string]any{
		"input": "event.answer", "connection": a.Connection, "kind": "call", "status": a.Status,
		"call": a.Method + " " + a.Path, "call_id": a.Call, "run_id": a.Run, "step": t.Step,
	}
	body := []byte(a.Data)
	if len(body) == 0 {
		body = []byte(a.Text)
	}
	entry["bytes"] = len(body)
	switch {
	case a.Error != "" && len(body) == 0:
		entry["error"] = a.Error
	case len(body) > connection.RecordedBytes:
		entry["answer"], entry["answer_cut"] = string(body[:connection.RecordedBytes]), true
	case len(a.Data) > 0:
		entry["answer"] = a.Data
	default:
		entry["answer"] = a.Text
	}
	if a.Error != "" {
		entry["error"] = a.Error
	}
	raw, err := json.Marshal(append([]map[string]any{entry}, list...))
	if err != nil {
		return inputs
	}
	return raw
}

/* ------------------------------------------------ a step that runs later -- */

// EventLater is what a later step is told it is (docs/adr/0031).
const EventLater = "later"

// What later steps may be.
const (
	MaxLatersPerRun = 20
	MaxWaiting      = 1000
	maxLaterAhead   = 90 * 24 * time.Hour
	maxLaterKey     = 200
)

// queuedLater is a later step that may be asked for: when, under what key,
// what it is handed back, and which step of its chain it is.
type queuedLater struct {
	due  time.Time
	key  *string
	then json.RawMessage
	step int
}

// laterOf checks a later a run asked for, or says why it may not be: a time
// it can't read, too soon or too far, too much then, the chain's last step,
// or too many waiting.
func (r *Runner) laterOf(ctx context.Context, a Automation, trigger Trigger, action sandbox.Action, t *tally) (*queuedLater, string) {
	now := r.now()
	base := trigger.At
	if base.IsZero() || base.Before(now.Add(-time.Minute)) {
		base = now // a run as of a time past counts from now
	}
	due, ok := parseWhen(strings.TrimSpace(action.Target), base)
	if !ok {
		return nil, "later takes when: a duration such as '30m', '2h' or '3d', or a time to come such as 2026-11-12T09:00:00+04:00"
	}
	// Measured from the run's own time, as a duration is: '1m' is a minute
	// ahead of the run, however long the run took to get here.
	switch ahead := due.Sub(base); {
	case ahead < time.Minute || due.Before(now):
		return nil, "a later step runs at least a minute ahead"
	case ahead > maxLaterAhead:
		return nil, "a later step runs at most 90 days ahead"
	}
	then := bytes.TrimSpace(action.Then)
	if len(then) == 0 {
		then = []byte("null")
	}
	if len(then) > connection.MaxThenBytes {
		return nil, fmt.Sprintf("its then is %d KB; a later step is handed back at most %d KB", len(then)>>10, connection.MaxThenBytes>>10)
	}
	if trigger.Step >= connection.MaxSteps {
		return nil, fmt.Sprintf("this is step %d of its chain, and a chain runs at most %d: it can't ask for later", trigger.Step, connection.MaxSteps)
	}
	var key *string
	if k := strings.TrimSpace(action.Key); k != "" {
		if len(k) > maxLaterKey {
			return nil, fmt.Sprintf("a key is at most %d characters", maxLaterKey)
		}
		key = &k
	}
	if t.laters >= MaxLatersPerRun {
		return nil, fmt.Sprintf("a run asks for at most %d later steps", MaxLatersPerRun)
	}
	if t.laters == 0 {
		n, err := r.store.WaitingCount(ctx, a.ID)
		if err != nil {
			return nil, "could not count what waits"
		}
		t.waiting = int(n)
	}
	if t.waiting+t.laters >= MaxWaiting {
		return nil, fmt.Sprintf("an automation has at most %d steps waiting", MaxWaiting)
	}
	t.laters++
	return &queuedLater{due: due.UTC(), key: key, then: json.RawMessage(then), step: trigger.Step + 1}, ""
}

// withLater adds what a later step was handed back, and which run asked for
// it, to what its record keeps (docs/adr/0031).
func withLater(inputs json.RawMessage, t Trigger) json.RawMessage {
	var list []map[string]any
	if len(inputs) > 0 {
		if err := json.Unmarshal(inputs, &list); err != nil {
			return inputs
		}
	}
	entry := map[string]any{"input": "event.later", "kind": "later", "step": t.Step, "bytes": len(t.Then)}
	if len(t.Then) > 0 {
		entry["answer"] = t.Then
	}
	if t.AskedBy != nil {
		entry["run_id"] = t.AskedBy
	}
	if !t.Due.IsZero() {
		entry["due"] = t.Due.UTC().Format(time.RFC3339)
	}
	raw, err := json.Marshal(append([]map[string]any{entry}, list...))
	if err != nil {
		return inputs
	}
	return raw
}

// orNone is ids, or an empty list for a query's array rather than NULL.
func orNone(ids []uuid.UUID) []uuid.UUID {
	if ids == nil {
		return []uuid.UUID{}
	}
	return ids
}
