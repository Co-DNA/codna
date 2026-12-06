package sandbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/fastschema/qjs"

	"github.com/Co-DNA/codna/internal/domain"
)

// QuickJS runs scripts in QuickJS compiled to WebAssembly, under wazero.
//
// A fresh runtime per run, not a pool. Warm construction is around 3ms --
// cheap enough that isolation by construction beats the bookkeeping of
// returning runtimes to a pool and remembering which ones a breach poisoned.
type QuickJS struct {
	// warm ensures the wasm module is compiled once. The first construction
	// takes roughly half a second and every later one takes milliseconds; doing
	// it lazily on the first automation would charge that to a user's first
	// script rather than to startup.
	warm sync.Once

	// afterEval, when set, runs between Eval returning and the clock being
	// stopped: the window in which the clock can still go off on a script that
	// has already finished. Tests set it to land the clock there every time,
	// rather than once in thousands of runs.
	afterEval func(clock *time.Timer, cancelled <-chan struct{})
}

func NewQuickJS() *QuickJS { return &QuickJS{} }

// Warm compiles the wasm module ahead of first use. Safe to call repeatedly
// and safe not to call at all.
//
// It must construct the runtime exactly the way a real run does. The binding
// compiles the wasm module once and caches it globally, and wazero's
// termination behaviour is fixed on that compiled module -- so whichever
// runtime is built first in the process decides, for every later one, whether
// a runaway script can be stopped at all. Warming with the flag unset silently
// disabled every timeout in the process, and the only symptom was scripts
// running forever.
func (q *QuickJS) Warm() {
	q.warm.Do(func() {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		if rt, err := newRuntime(ctx, DefaultMemoryBytes); err == nil {
			rt.Close()
		}
	})
}

// newRuntime is the single place a QuickJS runtime is constructed, so the
// options that decide whether a script can be stopped cannot diverge between
// warming and running. See Warm.
//
// It is also the one place that decides what the runtime is given of the
// machine, which is nothing. The binding mounts a directory at the script's
// "/" whatever it is told -- left unsaid, the directory the server was started
// in, where the stored files are -- and wires an output stream. So the
// directory is one made for the purpose, empty and not writable, and what a
// script prints goes nowhere. Neither should be reachable at all: the prelude
// takes away QuickJS's own std and os before a script is compiled, and the
// script is refused if it could import them. This is the wall behind that one.
func newRuntime(ctx context.Context, memoryBytes int64) (*qjs.Runtime, error) {
	root, err := scriptRoot()
	if err != nil {
		return nil, err
	}
	return qjs.New(qjs.Option{
		CWD:                root,
		Stdout:             io.Discard,
		Stderr:             io.Discard,
		MemoryLimit:        int(memoryBytes),
		MaxStackSize:       1 << 20,
		Context:            ctx,
		CloseOnContextDone: true,
	})
}

var (
	rootMu  sync.Mutex
	rootDir string
)

// scriptRoot is the directory every runtime is given as its "/": empty, and
// with no permission to write, made once for the process.
//
// It is looked at before each use, not trusted from the last one. Whatever
// tidies the temporary directory may take an unused one away, and one that has
// come to hold something is no longer what a script may be given: either way a
// new one is made.
func scriptRoot() (string, error) {
	rootMu.Lock()
	defer rootMu.Unlock()
	if rootDir != "" {
		if entries, err := os.ReadDir(rootDir); err == nil && len(entries) == 0 {
			return rootDir, nil
		}
		rootDir = ""
	}
	dir, err := os.MkdirTemp("", "codna-sandbox-")
	if err != nil {
		return "", fmt.Errorf("make the sandbox's empty directory: %w", err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		_ = os.Remove(dir)
		return "", fmt.Errorf("make the sandbox's empty directory: %w", err)
	}
	rootDir = dir
	return dir, nil
}

// importsSomething reports whether a script's text holds what could be a
// dynamic import, import('qjs:os'), which is how a script would reach
// QuickJS's own modules once the globals for them are gone: the file system,
// and a sleep that no clock here can interrupt.
//
// It reads text, not syntax, and errs toward refusing. An import expression is
// the word import followed by "(" or ".", with only space and comments
// between, and a comment starts with "/", "<" or "-". Nothing else can stand
// there, and the word cannot be spelled another way, so no script that imports
// passes. What passes is the word as part of a name (imports, importRows), as
// a property (actions.import), and in a sentence, where a letter follows it.
// The price is that "import (" in a string or a comment is refused too.
//
// Sound only because a script cannot make code from text while it runs: eval
// and the function constructors are taken away in the prelude.
func importsSomething(script string) bool {
	const word = "import"
	for at := 0; ; {
		i := strings.Index(script[at:], word)
		if i < 0 {
			return false
		}
		i += at
		at = i + len(word)

		if r, _ := utf8.DecodeLastRuneInString(script[:i]); i > 0 && namePart(r) {
			continue
		}
		rest := strings.TrimLeftFunc(script[at:], scriptSpace)
		if rest == "" {
			return false
		}
		if r, _ := utf8.DecodeRuneInString(script[at:]); namePart(r) {
			continue
		}
		// A property, x.import, but not a spread, [...import('m')].
		before := strings.TrimRightFunc(script[:i], scriptSpace)
		if strings.HasSuffix(before, ".") && !strings.HasSuffix(before, "...") {
			continue
		}
		switch rest[0] {
		case '(', '.', '/', '<', '-':
			return true
		}
	}
}

// namePart is a character a JavaScript name can hold. A backslash counts: a
// name may be written with \u escapes.
func namePart(r rune) bool {
	return r == '_' || r == '$' || r == '\\' || unicode.IsLetter(r) || unicode.IsDigit(r) ||
		unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Mc, r) || unicode.Is(unicode.Pc, r) ||
		r == '\u200c' || r == '\u200d'
}

// scriptSpace is what JavaScript reads as space between tokens.
func scriptSpace(r rune) bool { return unicode.IsSpace(r) || r == '\ufeff' }

func (q *QuickJS) Run(
	ctx context.Context, script string, contextJSON json.RawMessage,
	host Host, limits Limits,
) (Result, error) {
	return q.start(ctx, script, contextJSON, host, limits, false)
}

// Check takes the script as far as its export and stops: its top-level code
// runs, as it does on every run, and the function it exports is not called.
// Nothing is read, since by then nothing is left to read with.
func (q *QuickJS) Check(ctx context.Context, script string, limits Limits) error {
	_, err := q.start(ctx, script, json.RawMessage(`{}`), noReads{}, limits, true)
	return err
}

func (q *QuickJS) start(
	ctx context.Context, script string, contextJSON json.RawMessage,
	host Host, limits Limits, check bool,
) (Result, error) {
	if importsSomething(script) {
		return Result{}, fmt.Errorf("%w: a script cannot import anything: everything it may use is in what it is "+
			"called with. If the word is only in a string or a comment, word it so that no \"(\" or \".\" follows it",
			ErrScriptFailed)
	}
	q.Warm()
	limits = limits.withDefaults()

	type outcome struct {
		result Result
		err    error
	}
	done := make(chan outcome, 1)

	// The script runs on its own goroutine because stopping it means closing
	// the wasm module out from under it, which surfaces as a panic on the
	// goroutine that was executing. That is the library's abort mechanism, not
	// a fault: it is caught here and reported as a limit breach.
	go func() {
		r, err := q.run(ctx, script, contextJSON, host, limits, check)
		done <- outcome{r, err}
	}()

	select {
	case o := <-done:
		return o.result, o.err
	case <-ctx.Done():
		return Result{}, ctx.Err()
	case <-time.After(limits.Timeout + 10*time.Second):
		// The runtime should have been torn down long before this. Reaching
		// here means the abort itself wedged, which is worth reporting as its
		// own failure rather than blocking a worker forever.
		return Result{}, fmt.Errorf("%w: the sandbox did not stop when asked", ErrTimeout)
	}
}

func (q *QuickJS) run(
	parent context.Context, script string, contextJSON json.RawMessage,
	host Host, limits Limits, check bool,
) (result Result, err error) {
	collector := &collector{host: host, limits: limits}

	// A breach tears the wasm module down mid-call, which panics. Which limit
	// was hit is not in the panic -- it is whatever the collector was doing --
	// so the cause is decided from the state below.
	defer func() {
		if r := recover(); r != nil {
			// The panic says only that the module was closed mid-call. Which
			// limit closed it is whatever the collector recorded on its way
			// out; with nothing recorded, the wall clock ran out.
			if collector.failure != nil {
				err = collector.failure
			} else {
				err = fmt.Errorf("%w (%v)", ErrTimeout, limits.Timeout)
			}
			result = Result{}
		}
	}()

	runCtx, cancel := context.WithCancel(parent)
	defer cancel()

	// A budget breach tears the sandbox down exactly as a timeout does. The
	// alternative -- returning an error into JavaScript -- is catchable, and a
	// limit a script can catch is a limit a script can ignore.
	collector.abort = cancel

	// Constructed before the clock starts. Charging wasm instantiation to the
	// script's time would leave almost nothing for the script, and would make
	// the limit depend on how busy the machine is.
	rt, err := newRuntime(runCtx, limits.MemoryBytes)
	if err != nil {
		return Result{}, fmt.Errorf("%w: could not start the sandbox: %v", ErrScriptFailed, err)
	}
	defer closeQuietly(rt)

	jsCtx := rt.Context()
	collector.ctx = jsCtx

	// The host functions. These are the only doors out of the sandbox.
	jsCtx.SetFunc("__codna_find", collector.find)
	jsCtx.SetFunc("__codna_get", collector.get)
	jsCtx.SetFunc("__codna_backlinks", collector.backlinks)
	jsCtx.SetFunc("__codna_gaps", collector.gaps)
	jsCtx.SetFunc("__codna_media_link", collector.mediaLink)
	jsCtx.SetFunc("__codna_action", collector.action)
	jsCtx.SetFunc("__codna_log", collector.log)
	jsCtx.SetFunc("__codna_inputs", collector.inputsAsked)

	jsCtx.Global().SetPropertyStr("__codna_context", jsCtx.NewString(string(contextJSON)))
	jsCtx.Global().SetPropertyStr("__codna_script", jsCtx.NewString(script))
	jsCtx.Global().SetPropertyStr("__codna_check", jsCtx.NewBool(check))

	started := time.Now()
	timer := time.AfterFunc(limits.Timeout, cancel)
	defer timer.Stop()

	value, evalErr := jsCtx.Eval("automation.js", qjs.Code(prelude))
	elapsed := time.Since(started)
	if q.afterEval != nil {
		q.afterEval(timer, runCtx.Done())
	}
	// The clock can still go off between Eval returning and this Stop. The
	// script finished in time, so it is judged on what it did -- but the context
	// is cancelled by then and wazero refuses every further call, so nothing
	// more can be read out of the runtime.
	inTime := timer.Stop()

	if collector.failure != nil {
		return Result{}, collector.failure
	}
	if evalErr != nil {
		return Result{}, fmt.Errorf("%w: %s", ErrScriptFailed, scriptError(evalErr, script))
	}
	// The prelude returns '' when the script ran cleanly. Checking that means a
	// call into wasm, which only works while the clock has not gone off; when
	// it has, the failure and the Eval error above have already decided.
	if value != nil && inTime {
		if thrown := strings.TrimSpace(value.String()); thrown != "" && thrown != "undefined" {
			return Result{}, fmt.Errorf("%w: %s", ErrScriptFailed, thrown)
		}
	}

	return Result{
		Actions:   collector.actions,
		Logs:      collector.logs,
		Reads:     collector.reads,
		Duration:  elapsed,
		Truncated: collector.truncated,
		Inputs:    collector.inputs,
	}, nil
}

// noReads is the host a check runs with. The prelude removes the doors to it
// before the script is compiled and a check never calls the script, so it is
// never asked; were it asked, it refuses.
type noReads struct{}

var errNoReads = errors.New("nothing can be read while a script is being checked")

func (noReads) Find(json.RawMessage) (json.RawMessage, error) { return nil, errNoReads }
func (noReads) Get(string) (json.RawMessage, error)           { return nil, errNoReads }
func (noReads) Backlinks(string) (json.RawMessage, error)     { return nil, errNoReads }
func (noReads) Gaps(json.RawMessage) (json.RawMessage, error) { return nil, errNoReads }
func (noReads) MediaLink(string, json.RawMessage) (json.RawMessage, error) {
	return nil, errNoReads
}

// closeQuietly frees a runtime once its run is over, however the run ended.
//
// After the run's context is cancelled -- by the clock, a breach or the caller
// -- wazero refuses every call, including the free, and the binding panics on
// the refusal. That panic is not news about the script: wazero closed the
// module when it refused the call, and closing the module is all teardown is
// for. Let through, it would reach run's recover and replace what a finished
// script actually did with ErrTimeout.
//
// The recover sits in its own deferred function so that it can only ever see
// Close's panic. During a real timeout, Eval's panic unwinds through this
// call; Close panics again on the way, that second panic stops here, and the
// first one carries on to run's recover to be reported as the timeout it is.
func closeQuietly(rt *qjs.Runtime) {
	defer func() { _ = recover() }()
	rt.Close()
}

// scriptError trims QuickJS's error text to the part a script author can act
// on, and for a syntax error, where in their script it is. The frames
// underneath are noise to them.
func scriptError(err error, script string) string {
	text := err.Error()
	if i := strings.Index(text, "\n    at "); i > 0 {
		message := strings.TrimSpace(text[:i])
		if strings.HasPrefix(message, "SyntaxError") {
			message += syntaxPlace(text[i:], script)
		}
		return message + readOnlyHint(message)
	}
	if len(text) > 500 {
		return domain.CutText(text, 500) + "…"
	}
	return text + readOnlyHint(text)
}

// readOnlyHint says why a write failed, when it was to what a run is handed:
// event, doc, state and inputs are frozen, and a script runs strict, so a
// write to them throws rather than being dropped.
func readOnlyHint(message string) string {
	if !strings.Contains(message, "is read-only") && !strings.Contains(message, "object is not extensible") {
		return ""
	}
	return ": event, doc, state and inputs are read-only. Copy what you change, such as " +
		"JSON.parse(JSON.stringify(state.days)), and keep it with actions.remember"
}

// inputFrame is where the parser stopped: QuickJS calls code compiled by
// Function "<input>".
var inputFrame = regexp.MustCompile(`<input>:(\d+):\d+`)

// syntaxPlace says which line of the script the parser stopped on. Only for
// syntax errors: QuickJS places an error thrown while running a line or so
// away from it, and a wrong line is worse than none. Function puts two lines
// of its own above the body it compiles, and the prelude two more ("use
// strict", and where the exports are declared); what comes after it is where
// an unclosed brace is found.
func syntaxPlace(stack, script string) string {
	const above = 4
	m := inputFrame.FindStringSubmatch(stack)
	if m == nil {
		return ""
	}
	n, err := strconv.Atoi(m[1])
	if err != nil || n <= above {
		return ""
	}
	if line := n - above; line <= strings.Count(strings.TrimRight(script, "\n"), "\n")+1 {
		return fmt.Sprintf(" (line %d)", line)
	}
	return " (at the end of the script)"
}
