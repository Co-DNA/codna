package sandbox

import (
	"encoding/json"
	"fmt"

	"github.com/fastschema/qjs"

	"github.com/Co-DNA/codna/internal/domain"
)

// collector holds everything a run accumulates, and is the Go side of every
// host function the script can call.
//
// Budgets are enforced here rather than in JavaScript. A limit a script could
// reach is a limit a script could change.
type collector struct {
	ctx    *qjs.Context
	host   Host
	limits Limits

	actions   []Action
	logs      []string
	reads     int
	truncated bool
	// inputs is what an inputs export asked to read.
	inputs json.RawMessage

	// abort tears the sandbox down. Budget breaches use it rather than
	// returning an error, because an error is catchable.
	abort func()
	// failure is what abort was called for, read back after the teardown panic.
	failure error
}

// breach records why the run must end and stops the sandbox.
//
// The script is not told: it is aborted. Returning an error would let a script
// wrap its own runaway loop in try/catch, swallow the limit, and report
// success -- with the first N of its actions already queued.
func (c *collector) breach(err error) (*qjs.Value, error) {
	if c.failure == nil {
		c.failure = err
	}
	if c.abort != nil {
		c.abort()
	}
	// The abort is asynchronous -- wazero notices the cancelled context on its
	// next check -- so this call still has to return something. Spinning until
	// the teardown lands would be the same wedge this whole mechanism exists
	// to prevent.
	return c.ctx.NewUndefined(), nil
}

// find answers codna.find(query).
func (c *collector) find(this *qjs.This) (*qjs.Value, error) {
	if err := c.chargeRead(); err != nil {
		return c.breach(err)
	}
	raw := argString(this, 0)
	rows, err := c.host.Find(json.RawMessage(raw))
	if err != nil {
		return nil, fmt.Errorf("find: %w", err)
	}
	return c.truncate(rows)
}

func (c *collector) get(this *qjs.This) (*qjs.Value, error) {
	if err := c.chargeRead(); err != nil {
		return c.breach(err)
	}
	doc, err := c.host.Get(argString(this, 0))
	if err != nil {
		return nil, fmt.Errorf("get: %w", err)
	}
	return c.ctx.NewString(string(doc)), nil
}

func (c *collector) backlinks(this *qjs.This) (*qjs.Value, error) {
	if err := c.chargeRead(); err != nil {
		return c.breach(err)
	}
	rows, err := c.host.Backlinks(argString(this, 0))
	if err != nil {
		return nil, fmt.Errorf("backlinks: %w", err)
	}
	return c.truncate(rows)
}

// gaps answers codna.gaps: a read.
func (c *collector) gaps(this *qjs.This) (*qjs.Value, error) {
	if err := c.chargeRead(); err != nil {
		return c.breach(err)
	}
	raw := argString(this, 0)
	if raw == "" {
		raw = "{}"
	}
	rows, err := c.host.Gaps(json.RawMessage(raw))
	if err != nil {
		return nil, fmt.Errorf("gaps: %w", err)
	}
	return c.truncate(rows)
}

// mediaLink answers codna.mediaLink: a read, since it looks the page up.
func (c *collector) mediaLink(this *qjs.This) (*qjs.Value, error) {
	if err := c.chargeRead(); err != nil {
		return c.breach(err)
	}
	options := json.RawMessage(argString(this, 1))
	if len(options) == 0 {
		options = json.RawMessage("{}")
	}
	got, err := c.host.MediaLink(argString(this, 0), options)
	if err != nil {
		return nil, fmt.Errorf("mediaLink: %w", err)
	}
	return c.ctx.NewString(string(got)), nil
}

// action queues a proposed mutation. Nothing is validated here: the host does
// that after the script returns, against the owner's permissions.
func (c *collector) action(this *qjs.This) (*qjs.Value, error) {
	if len(c.actions) >= c.limits.MaxActions {
		// The whole run is rejected, not the excess trimmed. A script that
		// meant to share 4,000 documents and got cut off at 50 has done
		// something nobody asked for, and half-doing it is worse.
		return c.breach(fmt.Errorf("%w (limit %d)", ErrTooManyActions, c.limits.MaxActions))
	}
	var a Action
	if err := json.Unmarshal([]byte(argString(this, 0)), &a); err != nil {
		return nil, fmt.Errorf("malformed action: %w", err)
	}
	if a.Type == "" {
		return nil, fmt.Errorf("action has no type")
	}
	c.actions = append(c.actions, a)
	return c.ctx.NewUndefined(), nil
}

func (c *collector) log(this *qjs.This) (*qjs.Value, error) {
	const maxLogs = 200
	if len(c.logs) < maxLogs {
		line := argString(this, 0)
		if len(line) > 2000 {
			line = domain.CutText(line, 2000) + "…"
		}
		c.logs = append(c.logs, line)
	}
	return c.ctx.NewUndefined(), nil
}

func (c *collector) chargeRead() error {
	if c.reads >= c.limits.MaxReads {
		return fmt.Errorf("%w (limit %d)", ErrTooManyReads, c.limits.MaxReads)
	}
	c.reads++
	return nil
}

// truncate caps a result set before it crosses into the sandbox, so a script
// cannot use a read to pull the whole knowledge base into a bounded heap.
func (c *collector) truncate(rows json.RawMessage) (*qjs.Value, error) {
	var list []json.RawMessage
	if err := json.Unmarshal(rows, &list); err != nil {
		return c.ctx.NewString(string(rows)), nil
	}
	if len(list) > c.limits.MaxRows {
		list = list[:c.limits.MaxRows]
		c.truncated = true
		capped, err := json.Marshal(list)
		if err != nil {
			return nil, err
		}
		return c.ctx.NewString(string(capped)), nil
	}
	return c.ctx.NewString(string(rows)), nil
}

func argString(this *qjs.This, i int) string {
	args := this.Args()
	if i >= len(args) || args[i] == nil {
		return ""
	}
	return args[i].String()
}

// inputsAsked keeps what the inputs export returned. It is asked once, in the
// inputs phase; the sources are read by the host, after the run.
func (c *collector) inputsAsked(this *qjs.This) (*qjs.Value, error) {
	raw := argString(this, 0)
	if len(raw) > maxInputsBytes {
		return c.breach(fmt.Errorf("%w: what inputs asked for is more than %d KB", ErrScriptFailed, maxInputsBytes>>10))
	}
	c.inputs = json.RawMessage(raw)
	return c.ctx.NewUndefined(), nil
}

// maxInputsBytes bounds what an inputs export may ask for: a few reads, each
// a path, a query or an SQL statement.
const maxInputsBytes = 64 << 10
