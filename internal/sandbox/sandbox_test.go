package sandbox_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Co-DNA/codna/internal/sandbox"
)

var rt = sandbox.NewQuickJS()

// stubHost answers reads with fixtures and counts what was asked.
type stubHost struct {
	rows      json.RawMessage
	doc       json.RawMessage
	findCalls int
	err       error
}

func (h *stubHost) Find(json.RawMessage) (json.RawMessage, error) {
	h.findCalls++
	if h.err != nil {
		return nil, h.err
	}
	if h.rows == nil {
		return json.RawMessage(`[]`), nil
	}
	return h.rows, nil
}

func (h *stubHost) Get(string) (json.RawMessage, error) {
	if h.doc == nil {
		return json.RawMessage(`null`), nil
	}
	return h.doc, nil
}

func (h *stubHost) Backlinks(string) (json.RawMessage, error) {
	return json.RawMessage(`[]`), nil
}

func (h *stubHost) Gaps(json.RawMessage) (json.RawMessage, error) {
	return json.RawMessage(`[{"topic":"refunds for annual plans","folder":"wiki:billing"}]`), nil
}

func (h *stubHost) MediaLink(ref string, _ json.RawMessage) (json.RawMessage, error) {
	if ref == "" {
		return json.RawMessage(`null`), nil
	}
	return json.RawMessage(`"codna-media-stub-1"`), nil
}

func run(t *testing.T, script string, ctxJSON string, host sandbox.Host, limits sandbox.Limits) (sandbox.Result, error) {
	t.Helper()
	if host == nil {
		host = &stubHost{}
	}
	if ctxJSON == "" {
		ctxJSON = `{"event":{"type":"document.updated"},"doc":{"id":"d1","title":"Deploy","tags":["runbook"],"space":"wiki"}}`
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return rt.Run(ctx, script, json.RawMessage(ctxJSON), host, limits)
}

func TestScriptProposesActions(t *testing.T) {
	res, err := run(t, `
		export default function ({ doc, actions }) {
			if (doc.tags.includes('runbook')) {
				actions.share('group:ops', 'read')
				actions.log('shared ' + doc.title)
			}
		}
	`, "", nil, sandbox.Limits{})
	if err != nil {
		t.Fatalf("run: %v", err)
	}

	if len(res.Actions) != 1 {
		t.Fatalf("actions = %+v", res.Actions)
	}
	if res.Actions[0].Type != "share" || res.Actions[0].Principal != "group:ops" {
		t.Errorf("action = %+v", res.Actions[0])
	}
	if res.Actions[0].Permission != "read" {
		t.Errorf("permission = %q", res.Actions[0].Permission)
	}
	if len(res.Logs) != 1 || !strings.Contains(res.Logs[0], "Deploy") {
		t.Errorf("logs = %v", res.Logs)
	}
}

// Agents write both shapes. Rejecting either would be a trap rather than a
// rule, since nothing in the tool description tells them which to use.
func TestBothExportShapesWork(t *testing.T) {
	for name, script := range map[string]string{
		"function declaration": `export default function ({ actions }) { actions.addTag('x') }`,
		"arrow expression":     `export default ({ actions }) => { actions.addTag('x') }`,
	} {
		t.Run(name, func(t *testing.T) {
			res, err := run(t, script, "", nil, sandbox.Limits{})
			if err != nil {
				t.Fatalf("run: %v", err)
			}
			if len(res.Actions) != 1 || res.Actions[0].Tag != "x" {
				t.Errorf("actions = %+v", res.Actions)
			}
		})
	}
}

/* ------------------------------------------------------------- the limits -- */

// The failure that actually happens: an agent writes a loop whose exit
// condition is wrong. Without a working wall clock this wedges a worker
// goroutine permanently.
func TestAnInfiniteLoopIsStopped(t *testing.T) {
	start := time.Now()
	_, err := run(t, `export default function () { while (true) {} }`, "", nil,
		sandbox.Limits{Timeout: 150 * time.Millisecond})

	if !errors.Is(err, sandbox.ErrTimeout) {
		t.Fatalf("err = %v, want ErrTimeout", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("took %v to stop a runaway script", elapsed)
	}
}

// A script must not be able to catch its own abort and report success.
func TestATimeoutCannotBeCaught(t *testing.T) {
	_, err := run(t, `
		export default function ({ actions }) {
			try { while (true) {} } catch (e) { actions.log('caught') }
			actions.share('someone@example.com', 'write')
		}
	`, "", nil, sandbox.Limits{Timeout: 150 * time.Millisecond})

	if !errors.Is(err, sandbox.ErrTimeout) {
		t.Fatalf("err = %v, want ErrTimeout", err)
	}
}

func TestAMemoryBombIsStopped(t *testing.T) {
	_, err := run(t, `
		export default function () {
			const held = []
			for (;;) held.push(new Array(100000).fill(7))
		}
	`, "", nil, sandbox.Limits{Timeout: 3 * time.Second, MemoryBytes: 8 << 20})

	// Either limit may trip first depending on allocation speed; what matters
	// is that it stops and says why.
	if err == nil {
		t.Fatal("a memory bomb ran to completion")
	}
	if !errors.Is(err, sandbox.ErrMemory) && !errors.Is(err, sandbox.ErrTimeout) {
		t.Errorf("err = %v, want a limit breach", err)
	}
}

// Exceeding the action cap rejects the whole run. A script that meant to share
// 4,000 documents and got cut off at 50 has done something nobody asked for,
// and half-doing it is worse than not doing it.
func TestExceedingTheActionCapRejectsTheWholeRun(t *testing.T) {
	res, err := run(t, `
		export default function ({ actions }) {
			for (let i = 0; i < 100; i++) actions.share('user' + i + '@example.com', 'read')
		}
	`, "", nil, sandbox.Limits{MaxActions: 10})

	if !errors.Is(err, sandbox.ErrTooManyActions) {
		t.Fatalf("err = %v, want ErrTooManyActions", err)
	}
	if len(res.Actions) != 0 {
		t.Errorf("%d actions survived a rejected run", len(res.Actions))
	}
}

func TestTheActionCapCannotBeCaught(t *testing.T) {
	_, err := run(t, `
		export default function ({ actions }) {
			for (let i = 0; i < 100; i++) {
				try { actions.share('user' + i + '@example.com', 'read') } catch (e) {}
			}
		}
	`, "", nil, sandbox.Limits{MaxActions: 10})

	if !errors.Is(err, sandbox.ErrTooManyActions) {
		t.Fatalf("err = %v, want the run rejected despite the catch", err)
	}
}

func TestTheReadBudgetIsEnforced(t *testing.T) {
	host := &stubHost{}
	_, err := run(t, `
		export default function ({ codna }) {
			for (let i = 0; i < 50; i++) codna.find({ space: 'wiki' })
		}
	`, "", host, sandbox.Limits{MaxReads: 5})

	if !errors.Is(err, sandbox.ErrTooManyReads) {
		t.Fatalf("err = %v, want ErrTooManyReads", err)
	}
	if host.findCalls > 5 {
		t.Errorf("the host was called %d times past a budget of 5", host.findCalls)
	}
}

func TestReadsAreTruncatedAndFlagged(t *testing.T) {
	rows := make([]map[string]string, 500)
	for i := range rows {
		rows[i] = map[string]string{"id": "d"}
	}
	encoded, _ := json.Marshal(rows)

	res, err := run(t, `
		export default function ({ codna, actions }) {
			actions.log('rows: ' + codna.find({}).length)
		}
	`, "", &stubHost{rows: encoded}, sandbox.Limits{MaxRows: 25})
	if err != nil {
		t.Fatalf("run: %v", err)
	}

	if !res.Truncated {
		t.Error("a truncated read was not flagged, so the script saw a partial answer silently")
	}
	if len(res.Logs) != 1 || res.Logs[0] != "rows: 25" {
		t.Errorf("logs = %v, want the capped count", res.Logs)
	}
}

/* ------------------------------------------------------- the ambient world -- */

// The context object is meant to be the entire surface. This is the test that
// says what "entire" means, and it should fail loudly if a future engine swap
// quietly reintroduces any of it.
func TestNothingAmbientIsReachable(t *testing.T) {
	for _, global := range []string{
		"fetch", "XMLHttpRequest", "WebSocket",
		"require", "process", "module",
		"WebAssembly", "Deno", "Bun",
		"Date", "console", "eval", "Function",
		"setTimeout", "setInterval", "queueMicrotask",
		// What QuickJS brings of its own. std and os open files, sleep and
		// print; they were reachable until every global had to be named to stay.
		"std", "os", "bjson", "print", "scriptArgs", "gc",
		"performance", "navigator", "WeakRef", "FinalizationRegistry",
		"SharedArrayBuffer", "Atomics",
	} {
		t.Run(global, func(t *testing.T) {
			res, err := run(t, `
				export default function ({ actions }) {
					actions.log(typeof globalThis[`+"`"+global+"`"+`])
				}
			`, "", nil, sandbox.Limits{})
			if err != nil {
				t.Fatalf("run: %v", err)
			}
			if len(res.Logs) != 1 {
				t.Fatalf("logs = %v", res.Logs)
			}
			if res.Logs[0] != "undefined" {
				t.Errorf("globalThis.%s is %s; the script can reach outside its context", global, res.Logs[0])
			}
		})
	}
}

// Withheld so a run replays from its record and produces the same actions.
func TestRunsAreReproducible(t *testing.T) {
	t.Run("Math.random throws rather than returning a number", func(t *testing.T) {
		_, err := run(t, `export default function () { Math.random() }`, "", nil, sandbox.Limits{})
		if err == nil {
			t.Fatal("Math.random returned a value")
		}
		if !strings.Contains(err.Error(), "reproducible") {
			t.Errorf("err = %v, want it to explain why", err)
		}
	})

	t.Run("the timestamp comes from the event", func(t *testing.T) {
		res, err := run(t, `
			export default function ({ event, actions }) { actions.log(event.at) }
		`, `{"event":{"type":"document.updated","at":"2026-09-23T09:00:00Z"}}`, nil, sandbox.Limits{})
		if err != nil {
			t.Fatalf("run: %v", err)
		}
		if len(res.Logs) != 1 || res.Logs[0] != "2026-09-23T09:00:00Z" {
			t.Errorf("logs = %v", res.Logs)
		}
	})
}

// A script that mutated its subject and then acted on the edit would read as
// though CoDNA had agreed to the change.
func TestTheSubjectDocumentIsFrozen(t *testing.T) {
	res, err := run(t, `
		export default function ({ doc, actions }) {
			try { doc.tags.push('injected') } catch (e) {}
			try { doc.space = 'raw' } catch (e) {}
			actions.log(doc.tags.join(',') + '|' + doc.space)
		}
	`, "", nil, sandbox.Limits{})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(res.Logs) != 1 || res.Logs[0] != "runbook|wiki" {
		t.Errorf("the script mutated its subject: %v", res.Logs)
	}
}

/* ------------------------------------------------------------- bad scripts -- */

func TestAScriptWithoutADefaultExportIsRejected(t *testing.T) {
	_, err := run(t, `const x = 1`, "", nil, sandbox.Limits{})
	if !errors.Is(err, sandbox.ErrScriptFailed) {
		t.Fatalf("err = %v, want ErrScriptFailed", err)
	}
	if !strings.Contains(err.Error(), "default function") {
		t.Errorf("err = %v, want it to say what is missing", err)
	}
}

// What a run is handed is frozen, and a script runs strict, as the module
// it is written as would: a write to it throws and says what to do, rather
// than being dropped while the run says ok (2026-11-06).
func TestAWriteToWhatARunIsHandedThrowsAndSaysWhy(t *testing.T) {
	ctx := `{"event":{"type":"x"},"state":{"days":{"2026-11-04":{"orders":1}}},"doc":{"id":"d1","title":"T","tags":[]}}`
	for _, body := range []string{
		`state.days['2026-11-05'] = { orders: 2 }`,
		`state.days['2026-11-04'].orders += 1`,
		`state.added = true`,
		`doc.title = 'changed'`,
		`event.type = 'other'`,
	} {
		_, err := run(t, "export default function ({ state, doc, event }) { "+body+" }", ctx, nil, sandbox.Limits{})
		if !errors.Is(err, sandbox.ErrScriptFailed) || !strings.Contains(err.Error(), "read-only") ||
			!strings.Contains(err.Error(), "JSON.parse(JSON.stringify(") {
			t.Errorf("%s: err = %v, want a read-only error that says to copy", body, err)
		}
	}
	// A copy is the script's own.
	if _, err := run(t, `export default function ({ state, actions }) {
		const days = JSON.parse(JSON.stringify(state.days)); days['2026-11-05'] = { orders: 2 }; actions.remember('days', days)
	}`, ctx, nil, sandbox.Limits{}); err != nil {
		t.Errorf("a copy: %v", err)
	}
	// An undeclared name is an error too, not a global.
	if _, err := run(t, `export default function () { total = 1 }`, ctx, nil, sandbox.Limits{}); err == nil ||
		!strings.Contains(err.Error(), "total is not defined") {
		t.Errorf("undeclared: %v", err)
	}
}

func TestASyntaxErrorIsReportedReadably(t *testing.T) {
	_, err := run(t, `export default function ( { `, "", nil, sandbox.Limits{})
	if !errors.Is(err, sandbox.ErrScriptFailed) {
		t.Fatalf("err = %v, want ErrScriptFailed", err)
	}
	// The wasm frames underneath mean nothing to a script author.
	if strings.Contains(err.Error(), "wazero") || strings.Count(err.Error(), "\n") > 3 {
		t.Errorf("err is not readable by a script author: %v", err)
	}
}

// The line is the script's own, counted from its first line.
func TestASyntaxErrorSaysWhere(t *testing.T) {
	cases := []struct{ script, want string }{
		{"export default function ({ actions }) {\n  actions.addTag('x'\n}\n", "(line 3)"},
		{"const a = 1\n\nexport default function ({ actions }) {\n  actions.addTag('x'\n}", "(line 5)"},
		{"export default function ({ actions }) {\n  if (true) {\n    actions.log('a')\n}\n", "(at the end of the script)"},
	}
	for _, c := range cases {
		if err := check(t, c.script); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("check(%q) = %v, want %s", c.script, err, c.want)
		}
	}
}

func TestAThrownErrorFailsTheRun(t *testing.T) {
	_, err := run(t, `
		export default function ({ actions }) {
			actions.addTag('first')
			throw new Error('the vendor list is empty')
		}
	`, "", nil, sandbox.Limits{})

	if !errors.Is(err, sandbox.ErrScriptFailed) {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(err.Error(), "vendor list is empty") {
		t.Errorf("err = %v, want the script's own message", err)
	}
}

// There is no event loop, so a promise would be dropped silently along with
// every action queued after the first await.
func TestAnAsyncScriptIsRefusedRatherThanHalfRun(t *testing.T) {
	_, err := run(t, `
		export default async function ({ actions }) {
			actions.addTag('before')
			await null
			actions.addTag('after')
		}
	`, "", nil, sandbox.Limits{})

	if err == nil {
		t.Fatal("an async script was accepted, so half its actions would be dropped")
	}
	if !strings.Contains(err.Error(), "synchronous") {
		t.Errorf("err = %v, want it to say what to change", err)
	}
}

/* ------------------------------------------------------------------ check -- */

func check(t *testing.T, script string) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return rt.Check(ctx, script, sandbox.Limits{})
}

// A check never calls the script: it has no event to call it with. The arrow
// function below would throw on the missing doc if it were called.
func TestACheckPassesWhatWouldRun(t *testing.T) {
	for _, script := range []string{
		`export default function ({ actions }) { actions.addTag('runbook') }`,
		`export default ({ doc, actions }) => { if (doc.tags.includes('runbook')) actions.log('seen') }`,
	} {
		if err := check(t, script); err != nil {
			t.Errorf("check(%q) = %v, want nil", script, err)
		}
	}
}

func TestACheckRefusesWhatCannotRun(t *testing.T) {
	cases := []struct {
		name, script, want string
	}{
		{"syntax error", `export default function ( { `, ""},
		{"no default export", `const x = 1`, "default function"},
		{"async", `export default async function ({ actions }) { await null; actions.addTag('x') }`, "synchronous"},
		{"throws while loading", `throw new Error('not yet written'); export default function () {}`, "not yet written"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := check(t, c.script)
			if !errors.Is(err, sandbox.ErrScriptFailed) {
				t.Fatalf("err = %v, want ErrScriptFailed", err)
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v, want it to mention %q", err, c.want)
			}
		})
	}
}

// Top-level code runs during a check as it does on every run, so it is
// bounded the same way.
func TestACheckIsBoundedLikeARun(t *testing.T) {
	err := check(t, `while (true) {} export default function () {}`)
	if !errors.Is(err, sandbox.ErrTimeout) {
		t.Fatalf("err = %v, want ErrTimeout", err)
	}
}

// One bad run must not poison the next: the runtime is rebuilt per run.
func TestARuntimeSurvivesABreachedRun(t *testing.T) {
	if _, err := run(t, `export default function () { while (true) {} }`, "", nil,
		sandbox.Limits{Timeout: 100 * time.Millisecond}); err == nil {
		t.Fatal("the runaway script was not stopped")
	}

	res, err := run(t, `export default function ({ actions }) { actions.addTag('fine') }`,
		"", nil, sandbox.Limits{})
	if err != nil {
		t.Fatalf("a later run failed after an aborted one: %v", err)
	}
	if len(res.Actions) != 1 {
		t.Errorf("actions = %+v", res.Actions)
	}
}

// A post is proposed with its connection and its payload, and nothing else:
// the script names where, never how.
func TestAPostIsProposedWithItsPayload(t *testing.T) {
	res, err := run(t, `export default function ({ doc, actions }) {
		actions.post('slack-ops', { text: doc.title + ' changed', n: 2 })
		actions.post('slack-ops', 'plain words')
	}`, "", nil, sandbox.Limits{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Actions) != 2 {
		t.Fatalf("actions = %+v", res.Actions)
	}
	first := res.Actions[0]
	if first.Type != "post" || first.Target != "slack-ops" || string(first.Payload) != `{"text":"Deploy changed","n":2}` {
		t.Errorf("first post = %+v (payload %s)", first, first.Payload)
	}
	if string(res.Actions[1].Payload) != `"plain words"` {
		t.Errorf("second payload = %s", res.Actions[1].Payload)
	}
}

// An inputs export says what to read before the run (docs/adr/0025): asked in
// the inputs phase, its answer goes back as JSON, and the default export is
// called with what was read. Either export may come first.
func TestInputsAreAskedThenGivenToTheScript(t *testing.T) {
	scripts := map[string]string{
		"inputs first": `
export function inputs({ event }) {
  return { ads: source('ads', { path: '/v1/stats', query: { day: event.at.slice(0, 10) } }) }
}
export default function ({ inputs, actions }) {
  actions.log('clicks ' + inputs.ads.data.clicks)
}`,
		"default first": `
export default function ({ inputs, actions }) {
  actions.log('clicks ' + inputs.ads.data.clicks)
}
export function inputs({ event }) {
  return { ads: source('ads', { path: '/v1/stats', query: { day: event.at.slice(0, 10) } }) }
}`,
		"a const": `
export const inputs = ({ event }) => ({
  ads: source('ads', { path: '/v1/stats', query: { day: event.at.slice(0, 10) } }),
})
export default ({ inputs, actions }) => { actions.log('clicks ' + inputs.ads.data.clicks) }`,
	}
	for name, script := range scripts {
		t.Run(name, func(t *testing.T) {
			asked, err := run(t, script, `{"phase":"inputs","event":{"type":"schedule.tick","at":"2026-10-28T09:00:00Z"}}`, &stubHost{}, sandbox.Limits{})
			if err != nil {
				t.Fatal(err)
			}
			var reqs map[string]map[string]any
			if err := json.Unmarshal(asked.Inputs, &reqs); err != nil {
				t.Fatalf("inputs = %s: %v", asked.Inputs, err)
			}
			ads := reqs["ads"]
			if ads["source"] != "ads" || ads["path"] != "/v1/stats" || ads["query"].(map[string]any)["day"] != "2026-10-28" {
				t.Errorf("asked for %v", reqs)
			}
			if len(asked.Actions) != 0 || len(asked.Logs) != 0 {
				t.Errorf("the inputs phase ran the script: %+v", asked)
			}

			res, err := run(t, script, `{"event":{"type":"schedule.tick","at":"2026-10-28T09:00:00Z"},"inputs":{"ads":{"connection":"dana@acme.test/ads","data":{"clicks":42}}}}`, &stubHost{}, sandbox.Limits{})
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Logs) != 1 || res.Logs[0] != "clicks 42" {
				t.Errorf("logs = %v", res.Logs)
			}
		})
	}

	// A script without one answers null, and an async one is refused when it
	// is checked.
	plain, err := run(t, `export default function () {}`, `{"phase":"inputs","event":{}}`, &stubHost{}, sandbox.Limits{})
	if err != nil || string(plain.Inputs) != "null" {
		t.Errorf("no inputs export = %s (%v)", plain.Inputs, err)
	}
	if err := rt.Check(context.Background(), "export async function inputs() { return {} }\nexport default function () {}", sandbox.Limits{}); err == nil ||
		!strings.Contains(err.Error(), "synchronous") {
		t.Errorf("an async inputs was not refused: %v", err)
	}
	if _, err := run(t, "export function inputs() { return [1, 2] }\nexport default function () {}", `{"phase":"inputs","event":{}}`, &stubHost{}, sandbox.Limits{}); err == nil {
		t.Error("an inputs export returning a list was taken")
	}
}

// actions.write proposes a page: where, its title and its text, and the
// page whose drawing makes it a dashboard, by address or as found.
func TestAScriptProposesAPageToWrite(t *testing.T) {
	res, err := run(t, `export default function ({ actions }) {
  actions.write({ into: 'output:reports/today', title: 'Today', content: '# Today\n' })
  actions.write({ into: 'output:reports/drawn', content: 'Drawn.', data: { n: 1 }, drawing: { id: 'abc', address: 'output:reports/dashboard' } })
}`, `{"event":{}}`, &stubHost{}, sandbox.Limits{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Actions) != 2 {
		t.Fatalf("actions = %+v", res.Actions)
	}
	w := res.Actions[0]
	if w.Type != "write" || w.Document != "output:reports/today" || w.Title != "Today" || w.Content != "# Today\n" || w.Drawing != "" {
		t.Errorf("write = %+v", w)
	}
	if d := res.Actions[1]; d.Drawing != "output:reports/dashboard" || string(d.Data) != `{"n":1}` {
		t.Errorf("write with a drawing = %+v (%s)", d, d.Data)
	}
}

// actions.ask proposes an ask: the prompt, the pages it gives, by address or
// as found, and where the answer goes.
func TestAScriptProposesAnAsk(t *testing.T) {
	res, err := run(t, `export default function ({ actions }) {
  actions.ask('Compare the campaigns', { documents: ['wiki:templates/report', { id: 'abc' }], into: 'output:reports/today', title: 'Today' })
  actions.ask('Just this')
}`, `{"event":{}}`, &stubHost{}, sandbox.Limits{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Actions) != 2 {
		t.Fatalf("actions = %+v", res.Actions)
	}
	a := res.Actions[0]
	if a.Type != "ask" || a.Prompt != "Compare the campaigns" || a.Document != "output:reports/today" || a.Title != "Today" ||
		strings.Join(a.Documents, ",") != "wiki:templates/report,abc" {
		t.Errorf("ask = %+v", a)
	}
	if b := res.Actions[1]; b.Prompt != "Just this" || b.Document != "" || len(b.Documents) != 0 {
		t.Errorf("bare ask = %+v", b)
	}
}

// The globals a script has are the ones named as kept, so one the engine adds
// in a later version is not handed to scripts by default. This is the list;
// a new name here is a decision, not an upgrade's side effect.
func TestTheGlobalsAreTheOnesNamed(t *testing.T) {
	res, err := run(t, `
		export default function ({ actions }) {
			actions.log(Object.getOwnPropertyNames(globalThis).sort().join(' '))
		}
	`, "", nil, sandbox.Limits{})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	want := "AggregateError Array ArrayBuffer BigInt BigInt64Array BigUint64Array Boolean DOMException " +
		"DataView Error EvalError Float16Array Float32Array Float64Array Infinity Int16Array Int32Array " +
		"Int8Array InternalError Iterator JSON Map Math NaN Number Object Promise Proxy QJS_PROXY_VALUE " +
		"RangeError ReferenceError Reflect RegExp Set String Symbol SyntaxError TypeError URIError " +
		"Uint16Array Uint32Array Uint8Array Uint8ClampedArray WeakMap WeakSet decodeURI decodeURIComponent " +
		"encodeURI encodeURIComponent escape globalThis isFinite isNaN parseFloat parseInt undefined unescape"
	if len(res.Logs) != 1 || res.Logs[0] != want {
		t.Errorf("globals = %v\nwant      %s", res.Logs, want)
	}
}

// QuickJS's own modules can also be imported by name, which no global decides.
// A script that could is refused before any of it runs, at a check as at a run.
func TestAScriptCannotImport(t *testing.T) {
	refused := map[string]string{
		"an import":            `export default function () { import('qjs:os').then(function (os) { os.sleep(60000) }) }`,
		"at the top":           `import('qjs:std'); export default function () {}`,
		"space between":        "export default function () { import\n\t ('qjs:std') }",
		"a comment between":    `export default function () { import /* quiet */ ('qjs:std') }`,
		"a line comment":       "export default function () { import // quiet\n('qjs:std') }",
		"an html comment":      "export default function () { import <!-- quiet\n('qjs:std') }",
		"spread":               `export default function () { return [...import('qjs:std')] }`,
		"import.meta":          `export default function () { return import.meta }`,
		"in a template string": "export default function ({ actions }) { actions.log(`${import('qjs:std')}`) }",
	}
	for name, script := range refused {
		t.Run(name, func(t *testing.T) {
			_, err := run(t, script, "", nil, sandbox.Limits{})
			if !errors.Is(err, sandbox.ErrScriptFailed) || !strings.Contains(err.Error(), "cannot import") {
				t.Errorf("run: err = %v, want a refusal that says a script cannot import", err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if err := rt.Check(ctx, script, sandbox.Limits{}); !errors.Is(err, sandbox.ErrScriptFailed) {
				t.Errorf("check: err = %v, want the same refusal", err)
			}
		})
	}

	// The word cannot be spelled another way: with an escape in it, the engine
	// reads a reserved word used as a name, and refuses the script itself.
	t.Run("spelled with an escape", func(t *testing.T) {
		_, err := run(t, "export default function () { \\u0069mport('qjs:os') }", "", nil, sandbox.Limits{})
		if !errors.Is(err, sandbox.ErrScriptFailed) {
			t.Errorf("err = %v, want the script refused", err)
		}
	})

	// The word is ordinary, and actions.import is how a script brings a file in
	// (docs/adr/0055). None of these imports anything.
	allowed := map[string]string{
		"actions.import": `export default function ({ actions }) {
			actions.import('drive', { path: '/report.pdf' }, { into: 'raw:reports' })
		}`,
		"a property, spaced": "export default function ({ actions }) { actions\n  .import('drive', { path: '/a' }, { into: 'raw:a' }) }",
		"in a comment":       "// import the rows the vendor sent\nexport default function () {}",
		"in a string":        `export default function ({ actions }) { actions.log('import finished, 3 rows') }`,
		"part of a name":     `export default function ({ actions }) { var imports = 2; function importRows() { return imports } actions.log(String(importRows())) }`,
		"the last word":      "export default function () {}\n// what is left to import",
	}
	for name, script := range allowed {
		t.Run(name, func(t *testing.T) {
			if _, err := run(t, script, "", nil, sandbox.Limits{}); err != nil {
				t.Errorf("run: %v", err)
			}
		})
	}
}

// The import check reads the script's text, so it holds only while a script
// cannot make code from text as it runs. eval and Function are gone as
// globals; the constructors are also reachable from any function.
func TestAScriptCannotMakeCodeFromText(t *testing.T) {
	for name, reach := range map[string]string{
		"a function":         `(function () {}).constructor`,
		"an arrow":           `(() => 1).constructor`,
		"an async function":  `(async function () {}).constructor`,
		"a generator":        `(function* () {}).constructor`,
		"an async generator": `(async function* () {}).constructor`,
		"by its prototype":   `Object.getPrototypeOf(function () {}).constructor`,
		"a method":           `[].map.constructor`,
		"a class":            `(class A {}).constructor`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := run(t, `
				export default function ({ actions }) {
					var make = `+reach+`
					actions.log(String(make('return typeof std')()))
				}
			`, "", nil, sandbox.Limits{})
			if err == nil || !strings.Contains(err.Error(), "cannot make code from text") {
				t.Errorf("err = %v, want code from text refused", err)
			}
		})
	}

	t.Run("the constructor cannot be put back", func(t *testing.T) {
		res, err := run(t, `
			export default function ({ actions }) {
				var proto = Object.getPrototypeOf(function () {})
				try { proto.constructor = 1 } catch (e) {}
				try { Object.defineProperty(proto, 'constructor', { value: 1 }) } catch (e) { actions.log('fixed') }
			}
		`, "", nil, sandbox.Limits{})
		if err != nil {
			t.Fatalf("run: %v", err)
		}
		if len(res.Logs) != 1 || res.Logs[0] != "fixed" {
			t.Errorf("logs = %v, want the constructor left as it was set", res.Logs)
		}
	})
}

// A check runs the script's top-level code, where an error's text goes back
// to whoever is setting the automation up: it has what a run has, no more.
func TestACheckReachesNoMoreThanARun(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	err := rt.Check(ctx, `
		throw new Error('has ' + [typeof std, typeof os, typeof print, typeof Date].join(' '))
		export default function () {}
	`, sandbox.Limits{})
	if err == nil || !strings.Contains(err.Error(), "has undefined undefined undefined undefined") {
		t.Errorf("err = %v, want the top-level code to find none of them", err)
	}
}
