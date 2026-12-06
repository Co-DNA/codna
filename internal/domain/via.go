package domain

import (
	"context"
	"strings"

	"github.com/google/uuid"
)

// How a change was made, as its version records it (docs/adr/0033): the
// editor, a person's token on the REST API (until 2026-12-05, when the REST
// API stopped taking one: older versions keep the mark), an AI tool over MCP, an accepted
// suggestion, an automation, an import, or the codna command. Who made it is
// the version's author either way; this is through what.
const (
	ViaWeb        = "web"
	ViaAPI        = "api"
	ViaMCP        = "mcp"
	ViaSuggestion = "suggestion"
	ViaAutomation = "automation"
	ViaImport     = "import"
	ViaCLI        = "cli"
)

// ViaTool is an AI tool over MCP, by the name it goes by ("Claude"): "mcp:
// Claude". A tool CoDNA has no name for is plain "mcp".
func ViaTool(label string) string {
	if label == "" {
		return ViaMCP
	}
	return ViaMCP + ":" + label
}

// ViaAutomationNamed is an automation's script, by its name: "automation:
// campaign-numbers" (docs/adr/0035). Without a name it is plain "automation".
func ViaAutomationNamed(name string) string {
	if name == "" {
		return ViaAutomation
	}
	return ViaAutomation + ":" + name
}

// AutomationOf is the automation a via names, or "" for a via that is not a
// named automation's.
func AutomationOf(via string) string {
	name, _ := strings.CutPrefix(via, ViaAutomation+":")
	if name == via {
		return ""
	}
	return name
}

type viaKey struct{}

// viaValue is what WithVia said, and what it had said before.
type viaValue struct{ via, outside string }

// WithVia says how the changes made with ctx are being made. The innermost
// one wins: an automation's edit made through an accepted suggestion is the
// suggestion's.
func WithVia(ctx context.Context, via string) context.Context {
	return context.WithValue(ctx, viaKey{}, viaValue{via: via, outside: ViaFrom(ctx)})
}

// ViaOutside is what WithVia had said before the innermost one, or "":
// through what an accepted suggestion was accepted.
func ViaOutside(ctx context.Context) string {
	v, _ := ctx.Value(viaKey{}).(viaValue)
	return v.outside
}

// ViaFrom is what WithVia said, or "".
func ViaFrom(ctx context.Context) string {
	v, _ := ctx.Value(viaKey{}).(viaValue)
	return v.via
}

// ViaOf is how a change by actor is being made: what ctx says, else what
// the actor signed in with. "" when neither says: a version from before
// versions recorded it reads the same.
func ViaOf(ctx context.Context, actor Actor) string {
	if v := ViaFrom(ctx); v != "" {
		return v
	}
	switch actor.Via {
	case AuthSession:
		return ViaWeb
	case AuthOIDC:
		return ViaAPI
	case AuthAutomation:
		return ViaAutomation
	case AuthCLI, AuthToken:
		return ViaCLI
	}
	return ""
}

// ViaPtr is ViaOf as a version stores it: none when nothing says.
func ViaPtr(ctx context.Context, actor Actor) *string {
	if v := ViaOf(ctx, actor); v != "" {
		return &v
	}
	return nil
}

type automationKey struct{}

// WithAutomation says the changes made with ctx are a run of the automation
// id, so the versions they make name it (docs/adr/0036): how a dashboard
// knows what keeps its numbers current.
func WithAutomation(ctx context.Context, id uuid.UUID) context.Context {
	return context.WithValue(ctx, automationKey{}, id)
}

// AutomationFrom is the automation WithAutomation named, or nil.
func AutomationFrom(ctx context.Context) *uuid.UUID {
	if id, ok := ctx.Value(automationKey{}).(uuid.UUID); ok {
		return &id
	}
	return nil
}
