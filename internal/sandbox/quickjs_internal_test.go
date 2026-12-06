package sandbox

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fastschema/qjs"
)

type emptyHost struct{}

func (emptyHost) Find(json.RawMessage) (json.RawMessage, error) { return json.RawMessage(`[]`), nil }
func (emptyHost) Get(string) (json.RawMessage, error)           { return json.RawMessage(`null`), nil }
func (emptyHost) Backlinks(string) (json.RawMessage, error)     { return json.RawMessage(`[]`), nil }
func (emptyHost) Gaps(json.RawMessage) (json.RawMessage, error) { return json.RawMessage(`[]`), nil }
func (emptyHost) MediaLink(string, json.RawMessage) (json.RawMessage, error) {
	return json.RawMessage(`null`), nil
}

// The clock can go off after a script has finished but before the run has
// stopped it. The context is cancelled by then, so every further call into
// wasm is refused -- reading the result, freeing the runtime -- and a refused
// call panics exactly as a real timeout does. A script that finished in time
// must still be judged on what it did, not reported as having run out of time.
//
// The window is a few microseconds wide and never showed up in thousands of
// loaded runs, so the clock is set off in it on purpose here.
func TestTheClockGoingOffAfterAScriptFinishedChangesNothing(t *testing.T) {
	cases := []struct {
		name    string
		script  string
		limits  Limits
		wantErr error
		says    string
		actions int
	}{
		{
			name:    "a working script succeeds",
			script:  `export default function ({ actions }) { actions.addTag('done') }`,
			actions: 1,
		},
		{
			name:    "a syntax error is still a script failure",
			script:  `export default function ( { `,
			wantErr: ErrScriptFailed,
			says:    "SyntaxError",
		},
		{
			name:    "a thrown error is still a script failure",
			script:  `export default function () { throw new Error('the vendor list is empty') }`,
			wantErr: ErrScriptFailed,
			says:    "vendor list is empty",
		},
		{
			// A breach tears the module down during Eval, so the clock may never
			// reach the window at all; either way the breach is the answer.
			name: "a budget breach still wins",
			script: `export default function ({ actions }) {
				for (let i = 0; i < 100; i++) actions.addTag('t' + i)
			}`,
			limits:  Limits{MaxActions: 10},
			wantErr: ErrTooManyActions,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fired := 0
			q := &QuickJS{afterEval: func(clock *time.Timer, cancelled <-chan struct{}) {
				fired++
				clock.Reset(0)
				<-cancelled
			}}

			// Long enough that the script itself never meets the clock, however
			// busy the machine: only the hook sets it off.
			limits := tc.limits
			limits.Timeout = 5 * time.Second

			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			res, err := q.Run(ctx, tc.script, json.RawMessage(`{"event":{},"doc":{"id":"d1"}}`), emptyHost{}, limits)

			if tc.wantErr == nil {
				if err != nil {
					t.Fatalf("err = %v, want the finished script to succeed", err)
				}
				if fired != 1 {
					t.Fatalf("the clock was set off %d times after Eval, want 1", fired)
				}
				if len(res.Actions) != tc.actions {
					t.Errorf("actions = %+v, want %d", res.Actions, tc.actions)
				}
				return
			}
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if tc.says != "" {
				if fired != 1 {
					t.Fatalf("the clock was set off %d times after Eval, want 1", fired)
				}
				if !strings.Contains(err.Error(), tc.says) {
					t.Errorf("err = %v, want it to say %q", err, tc.says)
				}
			}
		})
	}
}

// The wall behind the prelude. The binding mounts a directory at the script's
// "/" and wires an output stream whatever it is told; left unsaid, that was
// the directory the server runs in, where the stored files are, and the
// server's own output. This runs QuickJS's std and os with no prelude in the
// way, as a script would have them if every other guard failed, and finds an
// empty directory that takes no writes.
func TestTheRuntimeIsGivenNothingOfTheMachine(t *testing.T) {
	// Something a script must not find: a file beside the test, in the
	// directory the process runs in.
	here, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	bait := filepath.Join(here, "bait.txt")
	if err := os.WriteFile(bait, []byte("a stored file"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(bait) })

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rt, err := newRuntime(ctx, DefaultMemoryBytes)
	if err != nil {
		t.Fatalf("runtime: %v", err)
	}
	defer closeQuietly(rt)

	value, err := rt.Context().Eval("probe.js", qjs.Code(`
		(function () {
			var found = os.readdir('/')[0].filter(function (n) { return n !== '.' && n !== '..' });
			var bait = std.loadFile('/bait.txt');
			var wrote = 'no';
			try {
				var f = std.open('/written.txt', 'w');
				if (f) { f.puts('x'); f.close(); wrote = 'yes'; }
			} catch (e) {}
			var made = os.mkdir('/made');
			var removed = os.remove('/bait.txt');
			var above = std.loadFile('/../bait.txt');
			print('printed by a script');
			return JSON.stringify({ found: found, bait: bait, wrote: wrote, made: made === 0, removed: removed === 0,
				above: above, env: Object.keys(std.getenviron()).length });
		})()
	`))
	if err != nil {
		t.Fatalf("eval: %v", err)
	}
	const want = `{"found":[],"bait":null,"wrote":"no","made":false,"removed":false,"above":null,"env":0}`
	if got := value.String(); got != want {
		t.Errorf("the runtime reached the machine:\n got %s\nwant %s", got, want)
	}

	if _, err := os.Stat(bait); err != nil {
		t.Errorf("the file beside the test is gone: %v", err)
	}
	root, err := scriptRoot()
	if err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(root); len(entries) != 0 {
		t.Errorf("the sandbox's directory holds %d entries, want none", len(entries))
	}
	if info, err := os.Stat(root); err != nil || info.Mode().Perm() != 0o500 {
		t.Errorf("the sandbox's directory: %v, %v; want it there with mode 0500", info, err)
	}
}

// The directory is looked at before each use: one that is gone, or that has
// come to hold something, is not handed to a script.
func TestTheSandboxDirectoryIsMadeAgainWhenItIsNotEmpty(t *testing.T) {
	first, err := scriptRoot()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(first, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(first, "left-here"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(first) })

	second, err := scriptRoot()
	if err != nil {
		t.Fatal(err)
	}
	if second == first {
		t.Fatal("a directory that holds a file was handed out again")
	}
	if err := os.Remove(second); err != nil {
		t.Fatal(err)
	}
	third, err := scriptRoot()
	if err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(third); err != nil || len(entries) != 0 {
		t.Errorf("after the directory was removed: %v, %d entries; want a new empty one", err, len(entries))
	}
}

func TestImportsSomething(t *testing.T) {
	for script, want := range map[string]bool{
		"import('m')":                      true,
		"x = import ('m')":                 true,
		"import\u00a0('m')":                true,
		"import\ufeff('m')":                true,
		"import\u2028('m')":                true,
		"import\n--> a comment\n('m')":     true,
		"import.meta":                      true,
		"[...import('m')]":                 true,
		"f(...import('m'))":                true,
		"a.import('m')":                    false,
		"a?.import('m')":                   false,
		"a . import ('m')":                 false,
		"imports('m')":                     false,
		"reimport('m')":                    false,
		"$import('m')":                     false,
		"import_('m')":                     false,
		"// import them":                   false,
		"'import, then export'":            false,
		"import":                           false,
		"":                                 false,
		"a.import('m'); b = import('m')":   true,
		"imports(); x.import(); import(1)": true,
	} {
		if got := importsSomething(script); got != want {
			t.Errorf("importsSomething(%q) = %v, want %v", script, got, want)
		}
	}
}
