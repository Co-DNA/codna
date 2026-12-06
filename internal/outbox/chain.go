package outbox

import (
	"context"
	"encoding/json"
)

// MaxChainDepth bounds how far a change may cascade through automations.
//
// An automation that writes a document causes a document.updated event, which
// can match that same automation -- or a second one that writes back. Both are
// loops, and both are easy to write by accident: the first script that occurred
// to me during testing re-fired itself and only stopped because adding a tag
// that is already present does nothing.
//
// Depth is the guard rather than "do not re-trigger the automation that caused
// this", because that check misses two automations triggering each other, which
// is the same loop wearing a disguise.
const MaxChainDepth = 3

// ChainDepthKey is the payload field carrying how many automation runs deep a
// change already is. Absent means zero: a change a person made.
const ChainDepthKey = "chain_depth"

type chainKey struct{}

// WithChainDepth marks a context as operating at a given cascade depth.
//
// Carried on the context rather than threaded through every service signature:
// the value has exactly one producer (the automation runner) and one consumer
// (the event payload), and putting it in ten function signatures would spread
// a concern neither side otherwise has.
func WithChainDepth(ctx context.Context, depth int) context.Context {
	return context.WithValue(ctx, chainKey{}, depth)
}

// ChainDepth reports the depth a context is operating at.
func ChainDepth(ctx context.Context) int {
	if d, ok := ctx.Value(chainKey{}).(int); ok {
		return d
	}
	return 0
}

// StampChainDepth adds the current depth to an event payload, so the next
// consumer can tell how far the cascade has already run.
func StampChainDepth(ctx context.Context, payload map[string]any) map[string]any {
	depth := ChainDepth(ctx)
	if depth <= 0 {
		return payload
	}
	if payload == nil {
		payload = map[string]any{}
	}
	payload[ChainDepthKey] = depth
	return payload
}

// DepthOf reads the depth an event was emitted at.
func DepthOf(ev Event) int {
	if len(ev.Payload) == 0 {
		return 0
	}
	var payload struct {
		Depth int `json:"chain_depth"`
	}
	if err := json.Unmarshal(ev.Payload, &payload); err != nil {
		return 0
	}
	return payload.Depth
}
