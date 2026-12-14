// Package mcpserver exposes CoDNA's knowledge base over the Model Context
// Protocol.
//
// This is the surface CoDNA is built for: an agent connects on behalf of a
// person and gets exactly that person's visibility. It adds no rules of its
// own -- every tool resolves an Actor from the bearer token and calls the same
// services the REST API calls, so the two cannot drift apart.
package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/modelcontextprotocol/go-sdk/oauthex"

	"github.com/Co-DNA/codna/internal/attachment"
	codnaauth "github.com/Co-DNA/codna/internal/auth"
	"github.com/Co-DNA/codna/internal/automation"
	"github.com/Co-DNA/codna/internal/chat"
	"github.com/Co-DNA/codna/internal/check"
	"github.com/Co-DNA/codna/internal/comment"
	"github.com/Co-DNA/codna/internal/connection"
	"github.com/Co-DNA/codna/internal/dashboard"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/gap"
	"github.com/Co-DNA/codna/internal/ingest"
	"github.com/Co-DNA/codna/internal/model"
	"github.com/Co-DNA/codna/internal/notify"
	"github.com/Co-DNA/codna/internal/people"
	"github.com/Co-DNA/codna/internal/question"
	"github.com/Co-DNA/codna/internal/ratelimit"
	"github.com/Co-DNA/codna/internal/reads"
	"github.com/Co-DNA/codna/internal/recording"
	"github.com/Co-DNA/codna/internal/search"
	"github.com/Co-DNA/codna/internal/sharing"
	"github.com/Co-DNA/codna/internal/suggest"
	"github.com/Co-DNA/codna/internal/usage"
	"github.com/Co-DNA/codna/internal/version"
)

// ResourceMetadataPath is where clients discover which identity provider to
// authenticate against, per RFC 9728.
const ResourceMetadataPath = "/.well-known/oauth-protected-resource"

// ResourceMetadataForMCP is the same metadata where RFC 9728 puts it for a
// resource with a path: the well-known suffix goes between the host and the
// path, so https://x.codna.me/mcp is described at
// /.well-known/oauth-protected-resource/mcp. Clients try this first. It used
// to fall through to the web UI and answer with its HTML; Claude Code read
// that as discovery failing and went back to an identity provider it had
// cached months earlier.
const ResourceMetadataForMCP = ResourceMetadataPath + "/mcp"

// UnattendedPath is the address for runs nobody watches (docs/adr/0060): a
// person's AI tool connected here reads as them and writes as an agent
// would. It has metadata of its own, naming it as the resource, for clients
// that check the metadata names the address they connected to.
const UnattendedPath = "/mcp/unattended"

// ResourceMetadataForUnattended is UnattendedPath's metadata, where RFC 9728
// puts it.
const ResourceMetadataForUnattended = ResourceMetadataPath + UnattendedPath

// actorKey is the entry under TokenInfo.Extra carrying the resolved actor, so
// the token is verified once per request rather than once per tool call.
const actorKey = "codna.actor"

// scopeKey is the entry under TokenInfo.Extra saying where an in-process
// session's calls are made, such as a chat's conversation (docs/adr/0051).
const scopeKey = "codna.scope"

type Config struct {
	// Costly holds one caller's uploads and calls that reach a model to so
	// many a minute, counted with the web app's (the REST API is given the
	// same limiter). Nil limits nothing.
	Costly *ratelimit.Limiter

	Auth      *codnaauth.Service
	Documents *document.Service
	Sharing   *sharing.Service
	Notify    *notify.Service
	Ingest    *ingest.Service
	// Recordings become raw transcripts: list_ingestions says how far each
	// has got. Nil lists none still arriving.
	Recordings *recording.Service
	// Files are pages' images and PDFs: get_file reads them. Nil keeps none.
	Files *attachment.Service
	// Dashboards publish pages that are dashboards (docs/adr/0036). Nil
	// refuses publish_dashboard.
	Dashboards  *dashboard.Service
	Automations *automation.Service
	// Runner runs an automation by hand: run_automation, dry runs included.
	Runner *automation.Runner
	// Connections answers list_connections: what a script may post to.
	Connections *connection.Service
	// Models answers list_models: which models an automation may ask.
	Models  *model.Service
	People  *people.Service
	Suggest *suggest.Service
	// Questions are put to people, who answer in the web pages (docs/adr/0045).
	Questions *question.Service
	// Comments are threads beside a page (docs/adr/0048); nil leaves the
	// comment tools out.
	Comments *comment.Service
	// Checks are wiki pages' checks (docs/adr/0056); nil leaves out
	// check_document and the check on every read.
	Checks *check.Service
	// Gaps are what AI tools could not find (docs/adr/0058); nil leaves out
	// report_gap, list_gaps and close_gap.
	Gaps   *gap.Service
	Search *search.Searcher
	Logger *slog.Logger
	// Usage counts each tool call by person, tool and outcome. Nil counts
	// nothing; the log line is written either way.
	Usage *usage.Service
	// Reads learns which AI tool a token is, and counts the pages a
	// person's tools open (docs/adr/0033). Nil names no tool and counts
	// nothing.
	Reads *reads.Service

	// PublicURL is CoDNA's externally reachable base URL. It becomes the
	// resource identifier clients bind their tokens to.
	PublicURL string
	// PublicURLAliases are other addresses clients reach /mcp at, such as
	// one the instance had before it moved. A request that arrives at one
	// is told that address is the resource, so a client set up there keeps
	// its connection: clients refuse metadata naming another resource than
	// the one they asked (RFC 9728).
	PublicURLAliases []string
	// OIDCIssuer is the identity provider clients should authenticate against.
	OIDCIssuer string
	// OrgName is who this knowledge base belongs to. It goes into the server
	// title and the instructions, because a model connected to two CoDNA instances
	// otherwise sees two servers with identical names and no way to tell
	// which company's documents it is reading.
	OrgName string
}

type Server struct {
	cfg   Config
	log   *slog.Logger
	mcp   *mcp.Server
	tools []*mcp.Tool
	// asking asks agent accounts (docs/adr/0051): the chat's service, set
	// once it exists, since it reaches its tools through this server.
	asking *chat.Service
	// preface names the organisation at the head of the instructions.
	preface string
}

func New(cfg Config) *Server {
	log := cfg.Logger
	if log == nil {
		log = slog.Default()
	}

	title, preface := "CoDNA knowledge base", ""
	if cfg.OrgName != "" {
		title = cfg.OrgName + " knowledge base"
		preface = "This is " + cfg.OrgName + "'s knowledge base, running on CoDNA.\n\n"
	}

	s := &Server{cfg: cfg, log: log, preface: preface}
	s.mcp = mcp.NewServer(&mcp.Implementation{
		Name:    "codna",
		Title:   title,
		Version: version.Version,
	}, &mcp.ServerOptions{
		Instructions: preface + instructions,
		// Skills are served as resources and prompts (docs/adr/0059), by
		// withSkillResources, so no resource or prompt is registered here.
		HasResources: true,
		HasPrompts:   true,
		// Every list, and what a caller is told on connect, is made for that
		// caller: an agent has fewer tools, and the instructions end with the
		// caller's own skills. So only the caller's client may keep one.
		SetCacheable: func(_ context.Context, _ mcp.Request, c *mcp.Cacheable) { c.CacheScope = callerOnly.CacheScope },
	})
	// logCalls outermost, so what forAgents refuses is logged and counted;
	// withSkills outside forAgents, so an agent is told its skills too.
	s.mcp.AddReceivingMiddleware(s.logCalls, s.withSkills, s.withSkillResources, s.forAgents, s.notForChat, s.limitCostly, s.withTool)
	s.registerTools()
	return s
}

// instructions are sent to the client on connect. They exist to teach the
// model CoDNA's shape -- the three spaces and the permission model -- because
// an agent that does not know raw is immutable will keep trying to edit it,
// and one that does not know sharing is propose-then-confirm will grant access
// nobody asked for.
//
// They are kept short, because a client may keep only the start: Claude Code
// cuts a server's instructions at 2048 characters (seen 2026-10-24), and what
// the caller's skills are comes after these (skills.go). The details of each
// tool are in its own description. TestTheInstructionsFitWhereClientsCutThem
// holds the length.
const instructions = `CoDNA is a company knowledge base of markdown documents, each private to its
creator until shared. Three spaces:
  raw     Source material, as evidence. Read and cite it; never edit it.
  wiki    Curated knowledge. brief or search it first; answers belong here.
  output  Reports, drafts and summaries for a task.

Working here:
  - Extend the wiki page on a subject rather than start a second one.
  - Material you were given (an email, a transcript) goes into raw with
    ingest_text, as it is; what you conclude goes in wiki, linking to it
    as ../raw/2026/09/handbook.md.
  - You see what your person sees; a page you can't find may be private.
  - Share only when asked: preview_share, then the person chooses.
  - edit_document changes part of a page, quoting it as get_document showed it;
    update_document replaces it all; revert_document undoes an edit.
  - Read a long page's outline first (get_document outline).
  - Link to the address create_document returned, not a guess.
  - A diagram is a ` + "```mermaid" + ` block; agents cannot add images.
  - Dashboards and tables are pages: publish_dashboard, write_sheet.
  - Used a page: page_feedback (wrong: check_document). Found none: report_gap.
  - A skill is a page in wiki:skills; its first paragraph says when to use it.`

// Handler returns the HTTP handler for the MCP endpoint, wrapped in bearer
// token authentication.
func (s *Server) Handler() http.Handler {
	// Stateless: every request stands alone, with its caller resolved from
	// its own bearer token, and nothing is kept between requests. CoDNA
	// never sends a client a request of its own, so it gives up nothing,
	// while a session per client would live in this process's memory with no
	// end -- and pin each client to one replica.
	//
	// The library's own check of the Host header is switched off because
	// ownHost does it, letting in the one thing the library's cannot know:
	// the instance's own name.
	handler := s.ownHost(mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return s.mcp },
		&mcp.StreamableHTTPOptions{Stateless: true, DisableLocalhostProtection: true}))

	return s.perBase(func(base string) http.Handler {
		mcpURL := auth.RequireBearerToken(s.verifyToken, &auth.RequireBearerTokenOptions{
			// Sent in WWW-Authenticate on a rejection, so a client that has no
			// token knows where to go and get one instead of simply failing.
			ResourceMetadataURL: base + ResourceMetadataForMCP,
		})(handler)
		unattended := auth.RequireBearerToken(s.verifyToken, &auth.RequireBearerTokenOptions{
			ResourceMetadataURL: base + ResourceMetadataForUnattended,
		})(handler)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if isUnattended(r) {
				unattended.ServeHTTP(w, r)
				return
			}
			mcpURL.ServeHTTP(w, r)
		})
	})
}

// isUnattended reports a request to the address for runs nobody watches.
func isUnattended(r *http.Request) bool {
	return strings.TrimRight(r.URL.Path, "/") == UnattendedPath
}

// ownHost refuses a request that arrives on a loopback address under a host
// name that is neither a loopback one nor the instance's own. A web page
// attacks a server on someone's own machine by pointing a name of its own at
// 127.0.0.1 (DNS rebinding), and the request then arrives on loopback, named
// for the attacker. The library refuses every name but localhost there, which
// also refuses an instance behind a proxy on the same machine: nginx or Caddy
// in front, as deploy/README.md describes, arrives on loopback too, under the
// instance's public name. So the public URL's host and its aliases' are let
// in, and nothing else is.
func (s *Server) ownHost(next http.Handler) http.Handler {
	own := map[string]bool{}
	for _, address := range append([]string{s.cfg.PublicURL}, s.cfg.PublicURLAliases...) {
		if u, err := url.Parse(strings.TrimSpace(address)); err == nil && u.Hostname() != "" {
			own[strings.ToLower(u.Hostname())] = true
		}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if local, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr); ok && local != nil &&
			loopback(local.String()) && !loopback(r.Host) && !own[strings.ToLower(hostname(r.Host))] {
			http.Error(w, fmt.Sprintf("Forbidden: invalid Host header %q", r.Host), http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// hostname is a host as a request or an address names it, without its port.
func hostname(hostport string) string {
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		return h
	}
	return strings.Trim(hostport, "[]")
}

// loopback says whether a host, with or without a port, is this machine by
// its loopback name or address.
func loopback(hostport string) bool {
	h := hostname(hostport)
	if strings.EqualFold(h, "localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// perBase is a handler for each address the instance is reached at, the
// public URL and its aliases, chosen by the host a request names.
func (s *Server) perBase(build func(base string) http.Handler) http.Handler {
	public := strings.TrimRight(s.cfg.PublicURL, "/")
	byHost := map[string]http.Handler{}
	for _, alias := range s.cfg.PublicURLAliases {
		alias = strings.TrimRight(alias, "/")
		if u, err := url.Parse(alias); err == nil && u.Host != "" && alias != public {
			byHost[strings.ToLower(u.Host)] = build(alias)
		}
	}
	main := build(public)
	if len(byHost) == 0 {
		return main
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h, ok := byHost[strings.ToLower(r.Host)]; ok {
			h.ServeHTTP(w, r)
			return
		}
		main.ServeHTTP(w, r)
	})
}

// Register puts the MCP endpoint and its metadata on mux.
//
// The metadata is published unauthenticated and with permissive CORS on
// purpose: it is how a client that has no token discovers where to get one.
// It is served at both addresses, the RFC's and the bare one older clients
// ask for.
func (s *Server) Register(mux *http.ServeMux) {
	handler := s.Handler()
	mux.Handle("/mcp", handler)
	mux.Handle("/mcp/", handler)
	mux.Handle(ResourceMetadataPath, s.MetadataHandler())
	mux.Handle(ResourceMetadataForMCP, s.MetadataHandler())
	mux.Handle(ResourceMetadataForUnattended, s.metadataFor(UnattendedPath))
}

// MetadataHandler serves RFC 9728 protected resource metadata.
func (s *Server) MetadataHandler() http.Handler { return s.metadataFor("/mcp") }

// metadataFor is the metadata of the MCP endpoint at path: the same identity
// provider at every address, each naming itself as the resource.
func (s *Server) metadataFor(path string) http.Handler {
	return s.perBase(func(base string) http.Handler {
		return auth.ProtectedResourceMetadataHandler(&oauthex.ProtectedResourceMetadata{
			Resource:               base + path,
			AuthorizationServers:   []string{s.cfg.OIDCIssuer},
			ScopesSupported:        []string{"openid", "email", "profile"},
			BearerMethodsSupported: []string{"header"},
		})
	})
}

// verifyToken adapts CoDNA's OIDC verification to the SDK's TokenVerifier.
//
// The resolved actor is carried in Extra so tools do not re-verify: a call
// that used five tools would otherwise hit the identity provider five times.
func (s *Server) verifyToken(ctx context.Context, token string, r *http.Request) (*auth.TokenInfo, error) {
	// Service tokens are for operators' tooling against the REST API. An agent
	// holding one would be exactly the long-lived, shared, un-offboardable
	// credential ADR 0012 keeps out of MCP, so it is refused here by shape
	// before anything is looked up.
	if strings.HasPrefix(token, codnaauth.ServiceTokenPrefix) {
		s.log.Warn("mcp token rejected", "path", r.URL.Path,
			"reason", "a service token was presented; MCP authenticates against the identity provider")
		return nil, fmt.Errorf("%w: service tokens are not accepted here; "+
			"MCP clients authenticate against the identity provider", auth.ErrInvalidToken)
	}

	actor, claims, err := s.cfg.Auth.ResolveBearerClaims(ctx, token)
	if err != nil {
		// Logged with the reason, because "why was my token rejected" is the
		// question every MCP client author asks first. The token is not logged.
		s.log.Warn("mcp token rejected", "path", r.URL.Path, "reason", err)

		// The middleware maps errors to status codes by unwrapping, and only
		// auth.ErrInvalidToken becomes a 401. Returning CoDNA's own error
		// unwrapped produces a 500 -- so every expired token would look like a
		// server fault, and clients would retry it instead of going back to
		// the identity provider for a new one.
		if errors.Is(err, codnaauth.ErrUnauthenticated) {
			return nil, fmt.Errorf("%w: %v", auth.ErrInvalidToken, err)
		}
		// Anything else -- a misconfigured or unreachable identity provider --
		// is genuinely a server-side fault and should read as one. The client
		// is told only that: the reason, logged above, can name addresses
		// inside the hosting network.
		return nil, errors.New("the identity provider could not be reached; try again shortly")
	}
	// A person's run at the unattended address writes as an agent would
	// (docs/adr/0060); an agent is held to that wherever it connects.
	if isUnattended(r) && actor.Kind == domain.KindPerson {
		actor.Unattended = true
	}
	return &auth.TokenInfo{
		UserID: actor.ID.String(),
		// Expiration is required by the middleware, which re-checks it on
		// every request. A long-lived MCP session therefore stops working when
		// the token expires rather than running on indefinitely.
		Expiration: claims.Expiry,
		Extra:      map[string]any{actorKey: actor, clientKey: claims.ClientID},
	}, nil
}

// logCalls writes a line per tool call: which tool, for whom, how long, and
// how it ended. The request log sees only "POST /mcp 200" -- a refused share
// and a successful search look the same there, and so does a call that took
// twenty-five seconds -- so without this a report like "CoDNA said
// not_owner" could not be found afterwards.
//
// A refusal is the tool's answer, not a fault, and is logged at info with its
// text; only an error the protocol carries is a warning.
func (s *Server) logCalls(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		call, ok := req.(*mcp.CallToolRequest)
		if !ok || method != "tools/call" {
			return next(ctx, method, req)
		}
		started := time.Now()
		res, err := next(ctx, method, req)

		attrs := []any{"duration", time.Since(started)}
		tool := ""
		if call.Params != nil {
			tool = call.Params.Name
			attrs = append(attrs, "tool", tool)
		}
		actor, aerr := actorFrom(call)
		if aerr == nil {
			attrs = append(attrs, "actor", actor.Email)
		}
		outcome := usage.OK
		switch result, _ := res.(*mcp.CallToolResult); {
		case err != nil:
			outcome = usage.Error
			s.log.Warn("mcp call", append(attrs, "outcome", outcome, "error", err)...)
		case result != nil && result.IsError:
			outcome = usage.Refused
			s.log.Info("mcp call", append(attrs, "outcome", outcome, "message", resultText(result, 300))...)
		default:
			s.log.Info("mcp call", append(attrs, "outcome", outcome)...)
		}
		if aerr == nil {
			if !s.hasTool(tool) {
				tool = usage.UnknownTool
			}
			s.cfg.Usage.CalledTool(ctx, actor.ID, tool, outcome)
		}
		return res, err
	}
}

// hasTool reports whether this server has a tool of that name.
func (s *Server) hasTool(name string) bool {
	for _, t := range s.tools {
		if t.Name == name {
			return true
		}
	}
	return false
}

// resultText is the start of a result's text, for a log line.
func resultText(res *mcp.CallToolResult, limit int) string {
	var b strings.Builder
	for _, c := range res.Content {
		if t, ok := c.(*mcp.TextContent); ok {
			b.WriteString(t.Text)
		}
	}
	text := strings.Join(strings.Fields(b.String()), " ")
	if runes := []rune(text); len(runes) > limit {
		text = string(runes[:limit]) + "…"
	}
	return text
}

// actorFrom retrieves the caller resolved during token verification.
func actorFrom(req *mcp.CallToolRequest) (domain.Actor, error) {
	if req == nil || req.Extra.TokenInfo == nil {
		return domain.Actor{}, errors.New("no authenticated caller")
	}
	actor, ok := req.Extra.TokenInfo.Extra[actorKey].(domain.Actor)
	if !ok {
		return domain.Actor{}, errors.New("authenticated caller is unreadable")
	}
	return actor, nil
}

// toolError renders a failure as tool output rather than a protocol error.
//
// A model handles "that document does not exist, try searching" far better
// than a transport-level failure, and can recover within the same turn. Only
// genuine faults propagate as errors.
func toolError(format string, args ...any) (*mcp.CallToolResult, error) {
	return &mcp.CallToolResult{
		IsError: true,
		Content: []mcp.Content{&mcp.TextContent{Text: fmt.Sprintf(format, args...)}},
	}, nil
}

// describeError turns a domain error into something a model can act on.
func describeError(action string, err error) string {
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return fmt.Sprintf(
			"Could not %s: no such document, or it is private to someone else. "+
				"Try search to find what you can see.", action)
	case errors.Is(err, domain.ErrForbidden):
		return fmt.Sprintf("Could not %s: %s", action, domain.Message(err))
	case errors.Is(err, domain.ErrVersionConflict):
		return fmt.Sprintf(
			"Could not %s: the document changed since you read it. "+
				"Read it again and reapply your edit.", action)
	case errors.Is(err, domain.ErrConflict):
		return fmt.Sprintf("Could not %s: %s", action, domain.Message(err))
	case errors.Is(err, domain.ErrInvalid):
		return fmt.Sprintf("Could not %s: %s", action, domain.Message(err))
	default:
		return fmt.Sprintf("Could not %s: an internal error occurred.", action)
	}
}
