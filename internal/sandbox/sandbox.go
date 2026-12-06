// Package sandbox runs untrusted user JavaScript with hard limits.
//
// Automation scripts are written by AI agents on request and run inside CoDNA
// on behalf of whoever owns them. Their author is an authenticated colleague,
// which makes them untrusted in the security sense rather than the adversarial
// one: the realistic failure is a script that loops forever or allocates
// without bound, not one attacking the host. Both have to be survivable.
//
// The interface here is deliberately narrow -- compile nothing, hold nothing,
// take a script and a context and return proposed actions -- so the engine
// underneath is swappable. See docs/adr/0007.
package sandbox

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

// Limits bound a single run. Zero values mean the defaults below.
type Limits struct {
	Timeout     time.Duration
	MemoryBytes int64
	MaxActions  int
	MaxReads    int
	MaxRows     int
}

const (
	DefaultTimeout     = 500 * time.Millisecond
	DefaultMemoryBytes = 16 << 20
	DefaultMaxActions  = 50
	DefaultMaxReads    = 20
	DefaultMaxRows     = 200
	// MaxScriptBytes is checked at registration rather than at run time: a
	// script too large to be reviewed by the person who owns it is the problem,
	// not the cost of parsing it.
	MaxScriptBytes = 64 << 10
)

func (l Limits) withDefaults() Limits {
	if l.Timeout <= 0 {
		l.Timeout = DefaultTimeout
	}
	if l.MemoryBytes <= 0 {
		l.MemoryBytes = DefaultMemoryBytes
	}
	if l.MaxActions <= 0 {
		l.MaxActions = DefaultMaxActions
	}
	if l.MaxReads <= 0 {
		l.MaxReads = DefaultMaxReads
	}
	if l.MaxRows <= 0 {
		l.MaxRows = DefaultMaxRows
	}
	return l
}

// Host is what a script may reach. It is the entire surface: everything else
// a JavaScript program can normally touch is removed before the script runs.
//
// JSON at the boundary rather than Go types, so this package knows nothing
// about documents and the engine underneath can be replaced without either
// side learning about the other.
type Host interface {
	// Find answers codna.find(query). Both argument and result are JSON.
	Find(query json.RawMessage) (json.RawMessage, error)
	// Get answers codna.get(ref), returning JSON null when there is no such
	// document or the owner cannot see it -- which are the same answer.
	Get(ref string) (json.RawMessage, error)
	// Backlinks answers codna.backlinks(ref).
	Backlinks(ref string) (json.RawMessage, error)
	// Gaps answers codna.gaps(query): what AI tools could not find, in the
	// folders the owner reads (docs/adr/0058). Both are JSON.
	Gaps(query json.RawMessage) (json.RawMessage, error)
	// MediaLink answers codna.mediaLink(ref, options): a stand-in for a link
	// to the recording the page ref holds, made only where a call sends it,
	// or JSON null when there is no such page or the owner cannot read it
	// (docs/adr/0055). Options are JSON.
	MediaLink(ref string, options json.RawMessage) (json.RawMessage, error)
}

// Action is a mutation the script asked for. Nothing is performed here: the
// caller validates each one against the owner's permissions and applies the
// survivors itself.
type Action struct {
	Type string `json:"type"`
	// Document is the target address or id. Empty means the subject document.
	Document   string `json:"document,omitempty"`
	Principal  string `json:"principal,omitempty"`
	Permission string `json:"permission,omitempty"`
	Tag        string `json:"tag,omitempty"`
	Message    string `json:"message,omitempty"`
	Target     string `json:"target,omitempty"`
	Rationale  string `json:"rationale,omitempty"`
	// Payload is what a post sends its connection (Target), as the script
	// gave it, or the question a script puts to people (docs/adr/0045).
	Payload json.RawMessage `json:"payload,omitempty"`
	// Subject and Body are an email's, sent to Principal.
	Subject string `json:"subject,omitempty"`
	Body    string `json:"body,omitempty"`
	// Title and Content are a page a write puts at Document, in output
	// (docs/adr/0026).
	Title   string `json:"title,omitempty"`
	Content string `json:"content,omitempty"`
	// Data are datasets a write puts into a dashboard's page in place of
	// Content, by name (docs/adr/0036).
	Data json.RawMessage `json:"data,omitempty"`
	// Drawing is a page whose drawing a write copies onto the page it
	// writes, with Content and Data, making it a dashboard (docs/adr/0037).
	Drawing string `json:"drawing,omitempty"`
	// Prompt and Documents are an ask: what the automation's model is told,
	// and the pages it is given. Its answer is the page at Document.
	Prompt    string   `json:"prompt,omitempty"`
	Documents []string `json:"documents,omitempty"`
	// Then is what a call's answer's next step is handed back
	// (docs/adr/0030), or a later step (docs/adr/0031).
	Then json.RawMessage `json:"then,omitempty"`
	// Key names a step waiting for later, which asking again replaces.
	Key string `json:"key,omitempty"`
	// Tags are a suggested change's new tags (docs/adr/0035); its edits are
	// in Payload, its reason in Rationale and a new title in Title.
	Tags []string `json:"tags,omitempty"`
}

// Result is what a completed run produced.
type Result struct {
	Actions  []Action
	Logs     []string
	Reads    int
	Duration time.Duration
	// Truncated is set when a read returned more rows than MaxRows, so a
	// script that silently saw a partial answer is visible in the run record.
	Truncated bool
	// Inputs is what the script's inputs export asked to read, as JSON, from
	// a run in the inputs phase ({"phase": "inputs"} in its context); null
	// when it has none (docs/adr/0025).
	Inputs json.RawMessage
}

// The ways a run can end badly. Callers map these onto run statuses, so they
// are values rather than strings formatted at the point of failure.
var (
	// ErrTimeout means the script exceeded its wall clock. Nothing is applied.
	ErrTimeout = errors.New("script exceeded its time limit")
	// ErrMemory means the script exceeded its heap.
	ErrMemory = errors.New("script exceeded its memory limit")
	// ErrTooManyActions means the script proposed more actions than allowed.
	//
	// The whole run is rejected rather than the first N applied: a script that
	// meant to share 4,000 documents and got cut off at 50 has done something
	// nobody asked for, and half-doing it is worse than not doing it.
	ErrTooManyActions = errors.New("script proposed more actions than allowed")
	// ErrTooManyReads means the read budget was exhausted.
	ErrTooManyReads = errors.New("script exceeded its read budget")
	// ErrScriptFailed means the script threw, or did not export a function.
	ErrScriptFailed = errors.New("script failed")
)

// Runtime executes a script.
type Runtime interface {
	// Run executes script with contextJSON as its single argument.
	//
	// The context passed in bounds the whole call; limits bound the script
	// itself. A returned error is a failure of the run, not of the host.
	Run(ctx context.Context, script string, contextJSON json.RawMessage, host Host, limits Limits) (Result, error)

	// Check compiles script and confirms it exports a synchronous default
	// function, without calling it. Registration asks this, so a script that
	// cannot run is refused when it is written rather than failing, unseen,
	// on the first event that reaches it, within the limits its runs get.
	// Its errors are Run's.
	Check(ctx context.Context, script string, limits Limits) error
}
