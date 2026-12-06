// Package connection is where an instance's automations may reach outside
// CoDNA (docs/adr/0023): the capabilities management switches on, and the
// connections automations post to.
//
// A connection is the instance's, made by management, or a person's own
// (docs/adr/0025): private to them until they share it with people or groups,
// who may then use it and nothing more. A script names it and gives a
// payload; it never sees the URL or the header, which are sealed
// (internal/secrets) and opened only to deliver a post. Nobody reads them
// back, its owner included.
package connection

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/audit"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/mail"
	"github.com/Co-DNA/codna/internal/secrets"
	"github.com/Co-DNA/codna/internal/sharing"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// The capabilities an instance switches on for its automations. Each is off
// until management says otherwise.
const (
	// CapConnections lets automations post to the instance's connections.
	CapConnections = "connections"
	// CapEmail lets them email the instance's members, through its own mail
	// settings.
	CapEmail = "email"
	// CapModel lets them ask a model, on the instance's own key
	// (docs/adr/0026). It needs a key first (WithModelKeys).
	CapModel = "model"
)

// settingPrefix is how a capability is kept in settings: automations.<name>.
const settingPrefix = "automations."

// Capabilities says which of the three are on.
type Capabilities struct {
	Connections bool `json:"connections"`
	Email       bool `json:"email"`
	Model       bool `json:"model"`
	// EmailReady says the instance has mail settings, without which email
	// cannot be switched on.
	EmailReady bool `json:"email_ready"`
}

// The kinds of connection. A webhook is sent the payload as JSON. Slack, and
// what speaks its incoming-webhook format, is sent a string as {"text": …}
// and an object as it is. A Claude routine is started with the payload as the
// text its run is given: a string as it is, anything else as its JSON. A
// Teams channel is reached through a workflow its owner makes in Teams
// ("When a Teams webhook request is received"), which posts an Adaptive Card:
// a string or { title, text, url, button } is made into one (teams.go), and a
// message that already carries its cards goes as it is.
//
// Two kinds are sources, read before a script runs rather than posted to
// (docs/adr/0025): an http source is a JSON API under its address, and a
// postgres source a database, its URL holding the password. An incoming
// connection receives (incoming.go). A jira source is a Jira Cloud site,
// whose search CoDNA pages itself and which takes transitions and comments
// (jira.go, docs/adr/0047).
const (
	KindWebhook       = "webhook"
	KindSlack         = "slack"
	KindTeams         = "teams"
	KindClaudeRoutine = "claude-routine"
	KindHTTP          = "http"
	KindPostgres      = "postgres"
	KindJira          = "jira"
)

// IsSource says whether a kind is read before a run rather than posted to.
func IsSource(kind string) bool { return kind == KindHTTP || kind == KindPostgres || kind == KindJira }

// IsAPI says whether scripts may call a kind with actions.call, once its
// owner allows a method (docs/adr/0028).
func IsAPI(kind string) bool { return kind == KindHTTP || kind == KindJira }

func knownKind(kind string) bool {
	switch kind {
	case KindWebhook, KindSlack, KindTeams, KindClaudeRoutine, KindHTTP, KindPostgres, KindIncoming, KindJira:
		return true
	}
	return false
}

// A Claude routine is started by a post to its fire endpoint with the token
// made for it, which goes as the Authorization header; every post also says
// which version of the endpoint it was written for. The endpoint is
// experimental, so the beta it was written against is named too.
const (
	routineHost    = "api.anthropic.com"
	routineHeader  = "Authorization"
	routineVersion = "2023-06-01"
	routineBeta    = "experimental-cc-routine-2026-04-01"
)

// Limits on what a connection holds and what a post carries.
const (
	MaxPayloadBytes     = 64 << 10
	maxDescriptionRunes = 2000
	maxExampleBytes     = 8 << 10
	maxHeaderValueBytes = 4 << 10
)

// Connection is what is said about one, to anyone: never its URL or the value
// of its header.
type Connection struct {
	ID          uuid.UUID
	Name        string
	Kind        string
	Host        string
	HeaderName  string
	Description string
	Example     string
	Enabled     bool
	CreatedAt   time.Time
	UpdatedAt   time.Time
	// Owner is the person who made it; nil when it is the instance's.
	Owner *Person
	// Ref is how a script names it, from where whoever asked stands: its
	// name when that is enough, else owner/name or instance/name.
	Ref string
	// Shared is who else may use it, for its owner and management; nil for
	// anyone else.
	Shared []Grant
	// Address is an incoming connection's, for its owner alone.
	Address string
	// Methods are what scripts may send an API connection (docs/adr/0028),
	// none for one only read; PlainHeaders go with every read and call, and
	// are not secret.
	Methods      []string
	PlainHeaders map[string]string
	// An http connection that signs in with OAuth (docs/adr/0032): the app
	// it signs in through, the scopes it asked for, whose account it acts
	// as, and why it needs signing in again, when it does.
	OAuthAppID   *uuid.UUID
	OAuthApp     string
	OAuthScopes  []string
	OAuthAccount string
	NeedsSignIn  string
	// Signature is the scheme an incoming connection checks requests with,
	// and SignatureHeader the header, for hmac-sha256; empty, the address
	// alone is the credential. Never its secret.
	Signature       string
	SignatureHeader string
}

// Person is a connection's owner.
type Person struct {
	ID    uuid.UUID
	Email string
	Name  string
	// Active is false once they have left: their connections stop.
	Active bool
}

// Label is how a run's record names the connection: the instance's by its
// name, a person's by theirs and its name.
func (c Connection) Label() string {
	if c.Owner == nil {
		return c.Name
	}
	return c.Owner.Email + "/" + c.Name
}

// Input is a connection to make.
type Input struct {
	Name        string
	Kind        string
	URL         string
	HeaderName  string
	HeaderValue string
	Description string
	Example     string
	// Enabled defaults to true.
	Enabled *bool
	// Methods and PlainHeaders are an API connection's (calls.go).
	Methods      []string
	PlainHeaders map[string]string
	// OAuthApp makes an http connection sign in through that app, asking for
	// Scopes, instead of taking a pasted header (oauth.go).
	OAuthApp string
	Scopes   []string
	// Signature is what an incoming connection checks (signatures.go), with
	// the header for hmac-sha256 and the secret the app was given.
	Signature       string
	SignatureHeader string
	SignatureSecret string
	// Email and Token are a Jira connection's: the Atlassian account and its
	// API token, which CoDNA makes its Authorization header from. Its URL is
	// the site.
	Email string
	Token string
}

// Change is what to change about one; nil leaves it. A name and a kind stay
// as they were made: scripts name the one, and a post's shape depends on the
// other.
type Change struct {
	URL         *string
	HeaderName  *string
	HeaderValue *string
	// NoHeader drops the header.
	NoHeader    bool
	Description *string
	Example     *string
	Enabled     *bool
	// Methods and PlainHeaders replace an API connection's (calls.go).
	Methods      *[]string
	PlainHeaders *map[string]string
	// Scopes replaces what a signed-in connection asks for; it then needs
	// signing in again (oauth.go).
	Scopes *[]string
	// Signature changes what an incoming connection checks; "" checks none.
	// A new scheme needs its secret; SignatureSecret alone gives the one it
	// checks a new secret, and SignatureHeader alone a new header.
	Signature       *string
	SignatureHeader *string
	SignatureSecret *string
	// Email and Token change a Jira connection's credentials; either alone
	// keeps the other.
	Email *string
	Token *string
}

// Service keeps connections and the capability switches.
type Service struct {
	store *store.Store
	box   *secrets.Box
	// client sends a test post, as a delivery is sent.
	client *http.Client
	// mail is the instance's mail settings, nil without them (WithMail).
	mail *mail.Settings
	// sharing resolves and tells those a connection is shared with
	// (WithSharing).
	sharing *sharing.Service
	// privateSources lets a source be at a private address
	// (WithPrivateSources, CODNA_SOURCES_PRIVATE): a self-hosted instance's
	// databases are usually on its own network.
	privateSources bool
	// reader reads http sources: longer to answer than a post, no redirects,
	// and private addresses only where allowed.
	reader *http.Client
	// modelKeys says whether the instance has a model provider's key, which
	// switching the model on needs (WithModelKeys); nil, it never does.
	modelKeys func(context.Context) bool
	// publicURL is where the instance is reached, which an incoming
	// connection's address starts with (WithPublicURL).
	publicURL string
	// limiter counts each incoming connection's requests.
	limiter limiter
	// oauth sends sign-ins' and refreshes' requests (WithOAuthClient).
	oauth *http.Client
	// oauthGuarded is what sends them otherwise, made once (oauthClient).
	oauthOnce    sync.Once
	oauthGuarded *http.Client
	clock        func() time.Time
}

// WithModelKeys lets the model be switched on, once ready says the instance
// has a provider's key.
func WithModelKeys(ready func(context.Context) bool) Option {
	return func(s *Service) { s.modelKeys = ready }
}

// Option configures a Service.
type Option func(*Service)

// TestPrivateAddresses lets a test post reach loopback and private
// addresses. Tests only, as WithPrivateAddresses is for a Deliverer.
func TestPrivateAddresses() Option { return func(s *Service) { s.client = newClient(true) } }

// New takes the box connections' secrets are sealed with; nil is an instance
// without CODNA_SECRETS_KEY, which cannot make one.
func New(st *store.Store, box *secrets.Box, opts ...Option) *Service {
	s := &Service{store: st, box: box, client: newClient(false), clock: time.Now}
	for _, o := range opts {
		o(s)
	}
	if s.reader == nil {
		s.reader = newReader(s.privateSources)
	}
	return s
}

/* ----------------------------------------------------------- capabilities -- */

// Capabilities answers which capabilities are on. Anyone may ask: an agent
// writing a script needs to know.
func (s *Service) Capabilities(ctx context.Context) (Capabilities, error) {
	rows, err := s.store.SettingsWithPrefix(ctx, settingPrefix)
	if err != nil {
		return Capabilities{}, fmt.Errorf("read capabilities: %w", err)
	}
	c := Capabilities{EmailReady: s.EmailReady()}
	for _, r := range rows {
		on := r.Value == "on"
		switch strings.TrimPrefix(r.Key, settingPrefix) {
		case CapConnections:
			c.Connections = on
		case CapEmail:
			c.Email = on
		case CapModel:
			c.Model = on
		}
	}
	return c, nil
}

// SetCapability switches one on or off. Management only, and audited.
// Switching connections off stops the posts not yet delivered: they fail,
// saying so.
func (s *Service) SetCapability(ctx context.Context, actor domain.Actor, name string, on bool) (Capabilities, error) {
	if err := managementOnly(actor, "switch what automations may do"); err != nil {
		return Capabilities{}, err
	}
	switch name {
	case CapConnections:
	case CapEmail:
		if on && !s.EmailReady() {
			return Capabilities{}, domain.Invalid("this instance has no mail settings (CODNA_SMTP_URL and CODNA_MAIL_FROM), so email cannot be switched on")
		}
	case CapModel:
		if on && (s.modelKeys == nil || !s.modelKeys(ctx)) {
			return Capabilities{}, domain.Invalid("this instance has no model provider's key, so asking a model cannot be switched on: management adds one first")
		}
	default:
		return Capabilities{}, domain.Invalid("%q is not a capability: connections, email or model", name)
	}
	value := "off"
	if on {
		value = "on"
	}
	err := s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		if err := q.SetSetting(ctx, sqlcgen.SetSettingParams{Key: settingPrefix + name, Value: value}); err != nil {
			return err
		}
		return audit.Record(ctx, q, actor, audit.Entry{
			Action: "automations.capability", Details: map[string]any{"capability": name, "on": on},
		})
	})
	if err != nil {
		return Capabilities{}, fmt.Errorf("switch %s: %w", name, err)
	}
	return s.Capabilities(ctx)
}

/* ------------------------------------------------------------ connections -- */

// List answers the connections. Management sees every one, with whose it is
// and who it is shared with. A person sees those an automation of theirs could
// post to now -- none while connections are switched off, and none that is,
// or whose owner has left -- each with how a script names it.
func (s *Service) List(ctx context.Context, actor domain.Actor) ([]Connection, error) {
	if actor.IsManagement() {
		rows, err := s.store.ListConnections(ctx)
		if err != nil {
			return nil, fmt.Errorf("list connections: %w", err)
		}
		out := make([]Connection, 0, len(rows))
		for _, r := range rows {
			out = append(out, view(loaded{r.Connection, r.OwnerEmail, r.OwnerName, r.OwnerActive}))
		}
		s.withAppNames(ctx, out)
		return s.withGrants(ctx, out, func(Connection) bool { return true })
	}
	caps, err := s.Capabilities(ctx)
	if err != nil {
		return nil, err
	}
	if !caps.Connections {
		return []Connection{}, nil
	}
	all, err := s.forPerson(ctx, actor.ID)
	if err != nil {
		return nil, err
	}
	out := make([]Connection, 0, len(all))
	for _, c := range all {
		if c.Enabled && (c.Owner == nil || c.Owner.Active) {
			out = append(out, c)
		}
	}
	return out, nil
}

// Create makes a connection: management's are the instance's, and a person's
// are their own, when management lets members make them. Audited without its
// URL or header value.
func (s *Service) Create(ctx context.Context, actor domain.Actor, in Input) (Connection, error) {
	var owner *uuid.UUID
	var policy Policy
	switch {
	case actor.IsManagement():
	case actor.IsAgent():
		return Connection{}, domain.Denied("make a connection", domain.Decision{Reason: domain.ReasonAgent})
	default:
		var err error
		if policy, err = s.Policy(ctx); err != nil {
			return Connection{}, err
		}
		if !policy.Members {
			return Connection{}, domain.Denied("make a connection: whoever runs this CoDNA makes them here",
				domain.Decision{Reason: domain.ReasonManagementOnly})
		}
		id := actor.ID
		owner = &id
	}
	name := strings.ToLower(strings.TrimSpace(in.Name))
	if !nameRe.MatchString(name) {
		return Connection{}, domain.Invalid("a connection's name is what scripts call it by: lowercase letters, digits and hyphens, such as slack-ops")
	}
	kind := strings.TrimSpace(in.Kind)
	if kind == "" {
		kind = KindWebhook
	}
	if !knownKind(kind) {
		return Connection{}, domain.Invalid("kind %q is not a kind of connection: webhook, slack or claude-routine to post to, http, postgres or jira to read, incoming to be sent to", kind)
	}
	if kind == KindIncoming {
		return s.createIncoming(ctx, actor, owner, name, in)
	}
	signing := strings.TrimSpace(in.OAuthApp) != ""
	if signing && (kind != KindHTTP || owner == nil) {
		return Connection{}, domain.Invalid("a person signs in for an API connection (http) of their own")
	}
	if signing && (strings.TrimSpace(in.HeaderName) != "" || strings.TrimSpace(in.HeaderValue) != "") {
		return Connection{}, domain.Invalid("a connection that signs in takes no pasted header: signing in gives it its token")
	}
	account := ""
	if kind == KindJira {
		if strings.TrimSpace(in.HeaderName) != "" || strings.TrimSpace(in.HeaderValue) != "" || len(in.PlainHeaders) > 0 {
			return Connection{}, domain.Invalid("a Jira connection takes its site, email and API token, and CoDNA makes its header")
		}
		site, err := jiraSite(in.URL)
		if err != nil {
			return Connection{}, err
		}
		basic, err := jiraHeader(in.Email, in.Token)
		if err != nil {
			return Connection{}, err
		}
		in.URL, in.HeaderName, in.HeaderValue = site, jiraAuthHeader, basic
	} else if in.Email != "" || in.Token != "" {
		return Connection{}, domain.Invalid("only a Jira connection takes an email and API token")
	}
	host, err := checkURL(kind, in.URL, s.privateSources)
	if err != nil {
		return Connection{}, err
	}
	if kind == KindJira {
		// Jira says whose account it is, or that it won't take the token.
		if account, err = s.jiraWho(ctx, in.URL, in.HeaderValue); err != nil {
			return Connection{}, domain.Invalid("%s could not be signed in to: %s", host, err.Error())
		}
	}
	if owner != nil {
		if err := policy.allows(host); err != nil {
			return Connection{}, err
		}
	}
	description, example, err := checkWords(in.Description, in.Example, kind)
	if err != nil {
		return Connection{}, err
	}
	header, err := checkHeader(kind, in.HeaderName, in.HeaderValue)
	if err != nil {
		return Connection{}, err
	}
	secretHeader := ""
	if header != nil {
		secretHeader = header.name
	}
	methods, plain, err := checkCalls(kind, in.Methods, in.PlainHeaders, secretHeader)
	if err != nil {
		return Connection{}, err
	}
	sealedURL, err := s.seal(strings.TrimSpace(in.URL))
	if err != nil {
		return Connection{}, err
	}
	var headerName *string
	var sealedHeader []byte
	if header != nil {
		if sealedHeader, err = s.seal(header.value); err != nil {
			return Connection{}, err
		}
		headerName = &header.name
	}
	enabled := in.Enabled == nil || *in.Enabled

	var row sqlcgen.Connection
	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		var err error
		row, err = q.CreateConnection(ctx, sqlcgen.CreateConnectionParams{
			ID: domain.NewID(), OwnerID: owner, Name: name, Kind: kind, UrlSealed: sealedURL, Host: host,
			HeaderName: headerName, HeaderSealed: sealedHeader,
			Description: description, Example: example, Enabled: enabled,
		})
		if err != nil {
			return err
		}
		if len(methods) > 0 || len(plain) > 0 {
			if err := q.SetConnectionCalls(ctx, sqlcgen.SetConnectionCallsParams{
				ID: row.ID, Methods: methods, PlainHeaders: jsonOf(plain),
			}); err != nil {
				return err
			}
		}
		if signing {
			if err := s.signsIn(ctx, q, row.ID, in.OAuthApp, in.Scopes); err != nil {
				return err
			}
		}
		if kind == KindJira {
			if err := q.SetConnectionTokens(ctx, sqlcgen.SetConnectionTokensParams{
				ID: row.ID, HeaderSealed: sealedHeader, OauthAccount: optional(account),
			}); err != nil {
				return err
			}
		}
		return audit.Record(ctx, q, actor, audit.Entry{
			Action: "connection.create",
			Details: map[string]any{
				"name": name, "kind": kind, "host": host, "header": headerName != nil, "enabled": enabled,
				"owner": owner, "methods": methods, "headers": headerNames(plain),
			},
		})
	})
	if store.IsUniqueViolation(err) {
		if owner != nil {
			return Connection{}, domain.Conflict("you already have a connection called %s", name)
		}
		return Connection{}, domain.Conflict("there is already a connection called %s", name)
	}
	if err != nil {
		return Connection{}, fmt.Errorf("make connection: %w", err)
	}
	return s.Get(ctx, actor, row.ID.String())
}

// Get answers one connection: for management any, by id, by the instance's
// name or as owner/name; for a person their own, by id or name, with who it
// is shared with.
func (s *Service) Get(ctx context.Context, actor domain.Actor, ref string) (Connection, error) {
	r, err := s.find(ctx, actor, ref)
	if err != nil {
		return Connection{}, err
	}
	c := view(r)
	if !actor.IsManagement() {
		c.Ref = c.Name // their own: their scripts name it as it is
	}
	if r.Kind == KindIncoming && (r.OwnerID == nil) == actor.IsManagement() {
		c.Address = s.address(r.UrlSealed)
	}
	out, err := s.withGrants(ctx, []Connection{c}, func(Connection) bool { return true })
	if err != nil {
		return Connection{}, err
	}
	s.withAppNames(ctx, out)
	return out[0], nil
}

// Update changes a connection: the instance's by management, a person's by
// its owner. Management may only switch a person's off or on again. Audited
// by which fields changed, never to what.
func (s *Service) Update(ctx context.Context, actor domain.Actor, ref string, ch Change) (Connection, error) {
	r, err := s.find(ctx, actor, ref)
	if err != nil {
		return Connection{}, err
	}
	row := r.Connection
	signing := ch.Signature != nil || ch.SignatureHeader != nil || ch.SignatureSecret != nil || ch.Scopes != nil
	calling := ch.Methods != nil || ch.PlainHeaders != nil
	if row.OauthAppID != nil && (ch.HeaderName != nil || ch.HeaderValue != nil || ch.NoHeader) {
		return Connection{}, domain.Invalid("a connection that signs in takes no pasted header: sign it in again instead")
	}
	if actor.IsManagement() && row.OwnerID != nil &&
		(ch.URL != nil || ch.HeaderName != nil || ch.HeaderValue != nil || ch.NoHeader || ch.Description != nil || ch.Example != nil || signing || calling ||
			ch.Email != nil || ch.Token != nil) {
		return Connection{}, domain.Denied("change someone's connection: management switches it off or on, or removes it; its owner changes the rest",
			domain.Decision{Reason: domain.ReasonNotOwner})
	}
	if row.Kind == KindIncoming && (ch.URL != nil || ch.HeaderName != nil || ch.HeaderValue != nil || ch.NoHeader) {
		return Connection{}, domain.Invalid("an incoming connection has no URL or header: CoDNA makes its address, and gives it a new one when asked")
	}
	jiraSignIn := false
	if row.Kind == KindJira {
		if ch.HeaderName != nil || ch.HeaderValue != nil || ch.NoHeader || ch.PlainHeaders != nil {
			return Connection{}, domain.Invalid("a Jira connection takes its site, email and API token, and CoDNA makes its header")
		}
		if ch.URL != nil {
			site, err := jiraSite(*ch.URL)
			if err != nil {
				return Connection{}, err
			}
			ch.URL, jiraSignIn = &site, true
		}
		if ch.Email != nil || ch.Token != nil {
			kept, err := s.box.Open(row.HeaderSealed)
			if err != nil {
				return Connection{}, domain.Invalid("the connection's secrets did not open: %s", err.Error())
			}
			email, token := jiraCredentials(string(kept))
			if ch.Email != nil {
				email = *ch.Email
			}
			if ch.Token != nil {
				token = *ch.Token
			}
			basic, err := jiraHeader(email, token)
			if err != nil {
				return Connection{}, err
			}
			name := jiraAuthHeader
			ch.HeaderName, ch.HeaderValue, jiraSignIn = &name, &basic, true
		}
	} else if ch.Email != nil || ch.Token != nil {
		return Connection{}, domain.Invalid("only a Jira connection takes an email and API token")
	}
	var scopes *sqlcgen.SetConnectionOAuthParams
	if ch.Scopes != nil {
		if row.OauthAppID == nil {
			return Connection{}, domain.Invalid("only a connection that signs in asks for scopes")
		}
		app, err := s.store.GetOAuthApp(ctx, *row.OauthAppID)
		if err != nil {
			return Connection{}, fmt.Errorf("read its app: %w", err)
		}
		asked, err := askedScopes(app, *ch.Scopes)
		if err != nil {
			return Connection{}, err
		}
		reason := "its scopes changed: sign it in again"
		scopes = &sqlcgen.SetConnectionOAuthParams{ID: row.ID, OauthAppID: row.OauthAppID, OauthScopes: asked, NeedsSignin: &reason}
		signing = ch.Signature != nil || ch.SignatureHeader != nil || ch.SignatureSecret != nil
	}
	if row.Kind != KindIncoming && signing {
		return Connection{}, domain.Invalid("only an incoming connection checks a signature")
	}
	var changed []string
	if scopes != nil {
		changed = append(changed, "scopes")
	}
	var sig *sqlcgen.SetConnectionSignatureParams
	if signing {
		next, err := s.signing(row, ch)
		if err != nil {
			return Connection{}, err
		}
		sig = &next
		changed = append(changed, "signature")
	}
	params := sqlcgen.UpdateConnectionParams{
		ID: row.ID, UrlSealed: row.UrlSealed, Host: row.Host,
		HeaderName: row.HeaderName, HeaderSealed: row.HeaderSealed,
		Description: row.Description, Example: row.Example, Enabled: row.Enabled,
	}
	if ch.URL != nil {
		if params.Host, err = checkURL(row.Kind, *ch.URL, s.privateSources); err != nil {
			return Connection{}, err
		}
		if row.OwnerID != nil {
			policy, err := s.Policy(ctx)
			if err != nil {
				return Connection{}, err
			}
			if err := policy.allows(params.Host); err != nil {
				return Connection{}, err
			}
		}
		if params.UrlSealed, err = s.seal(strings.TrimSpace(*ch.URL)); err != nil {
			return Connection{}, err
		}
		changed = append(changed, "url")
	}
	switch {
	case ch.NoHeader && row.Kind == KindClaudeRoutine:
		return Connection{}, domain.Invalid("a Claude routine is started with its token; give it a new one instead")
	case ch.NoHeader:
		params.HeaderName, params.HeaderSealed = nil, nil
		changed = append(changed, "header")
	case ch.HeaderValue != nil:
		// A new value, under the name given or the one it has.
		name := ""
		if ch.HeaderName != nil {
			name = *ch.HeaderName
		} else if row.HeaderName != nil {
			name = *row.HeaderName
		}
		h, err := checkHeader(row.Kind, name, *ch.HeaderValue)
		if err != nil {
			return Connection{}, err
		}
		if h == nil {
			return Connection{}, domain.Invalid("a header needs a name and a value; to drop it, say no header")
		}
		if params.HeaderSealed, err = s.seal(h.value); err != nil {
			return Connection{}, err
		}
		params.HeaderName = &h.name
		changed = append(changed, "header")
	case ch.HeaderName != nil:
		// A new name for the value it has.
		if row.HeaderName == nil {
			return Connection{}, domain.Invalid("a header needs its value too")
		}
		if row.Kind == KindClaudeRoutine {
			return Connection{}, domain.Invalid("a Claude routine's token always goes as the %s header", routineHeader)
		}
		h, err := checkHeader(row.Kind, *ch.HeaderName, "kept")
		if err != nil {
			return Connection{}, err
		}
		params.HeaderName = &h.name
		changed = append(changed, "header")
	}
	description, example := row.Description, row.Example
	if ch.Description != nil {
		description = *ch.Description
		changed = append(changed, "description")
	}
	if ch.Example != nil {
		example = *ch.Example
		changed = append(changed, "example")
	}
	if params.Description, params.Example, err = checkWords(description, example, row.Kind); err != nil {
		return Connection{}, err
	}
	if ch.Enabled != nil && *ch.Enabled != row.Enabled {
		params.Enabled = *ch.Enabled
		changed = append(changed, "enabled")
	}
	var calls *sqlcgen.SetConnectionCallsParams
	if calling {
		methods, plain := row.Methods, map[string]string{}
		_ = json.Unmarshal(row.PlainHeaders, &plain)
		if ch.Methods != nil {
			methods = *ch.Methods
			changed = append(changed, "methods")
		}
		if ch.PlainHeaders != nil {
			plain = *ch.PlainHeaders
			changed = append(changed, "headers")
		}
		secretHeader := ""
		if params.HeaderName != nil {
			secretHeader = *params.HeaderName
		}
		methods, plain, err := checkCalls(row.Kind, methods, plain, secretHeader)
		if err != nil {
			return Connection{}, err
		}
		calls = &sqlcgen.SetConnectionCallsParams{ID: row.ID, Methods: methods, PlainHeaders: jsonOf(plain)}
	}
	if len(changed) == 0 {
		return Connection{}, domain.Invalid("nothing to change")
	}
	account := ""
	if jiraSignIn {
		// A new site or token is signed in to before it is kept.
		site, err := s.box.Open(params.UrlSealed)
		if err != nil {
			return Connection{}, domain.Invalid("the connection's secrets did not open: %s", err.Error())
		}
		basic, err := s.box.Open(params.HeaderSealed)
		if err != nil {
			return Connection{}, domain.Invalid("the connection's secrets did not open: %s", err.Error())
		}
		if account, err = s.jiraWho(ctx, string(site), string(basic)); err != nil {
			return Connection{}, domain.Invalid("%s could not be signed in to: %s", params.Host, err.Error())
		}
	}

	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		if _, err := q.UpdateConnection(ctx, params); err != nil {
			return err
		}
		if sig != nil {
			if err := q.SetConnectionSignature(ctx, *sig); err != nil {
				return err
			}
		}
		if calls != nil {
			if err := q.SetConnectionCalls(ctx, *calls); err != nil {
				return err
			}
		}
		if scopes != nil {
			if err := q.SetConnectionOAuth(ctx, *scopes); err != nil {
				return err
			}
		}
		if jiraSignIn {
			if err := q.SetConnectionTokens(ctx, sqlcgen.SetConnectionTokensParams{
				ID: row.ID, HeaderSealed: params.HeaderSealed, OauthAccount: optional(account),
			}); err != nil {
				return err
			}
		}
		// One whose sign-in app was removed starts again from the header
		// it is given, or none.
		if row.OauthAppID == nil && row.NeedsSignin != nil && (ch.HeaderValue != nil || ch.NoHeader) {
			if err := q.SetNeedsSignin(ctx, sqlcgen.SetNeedsSigninParams{ID: row.ID}); err != nil {
				return err
			}
		}
		return audit.Record(ctx, q, actor, audit.Entry{
			Action: "connection.update",
			Details: map[string]any{
				"name": row.Name, "owner": row.OwnerID, "host": params.Host, "changed": changed, "enabled": params.Enabled,
			},
		})
	})
	if err != nil {
		return Connection{}, fmt.Errorf("change connection: %w", err)
	}
	return s.Get(ctx, actor, row.ID.String())
}

// Delete removes a connection: the instance's by management, a person's by its
// owner or management. Posts to it not yet delivered fail, saying so. Audited.
func (s *Service) Delete(ctx context.Context, actor domain.Actor, ref string) error {
	r, err := s.find(ctx, actor, ref)
	if err != nil {
		return err
	}
	row := r.Connection
	uses, err := s.uses(ctx, row)
	if err != nil {
		return err
	}
	s.revoke(ctx, row) // its sign-in, where the provider forgets one (oauth.go)
	return s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		if err := q.DeleteConnection(ctx, row.ID); err != nil {
			return err
		}
		return audit.Record(ctx, q, actor, audit.Entry{
			Action: "connection.delete", Details: map[string]any{
				"name": row.Name, "owner": row.OwnerID, "host": row.Host,
				"automations": uses.Automations, "enabled": uses.Enabled,
			},
		})
	})
}

/* ------------------------------------------------------------ what uses it -- */

// Uses is what uses a connection: the automations whose script names it, or
// that posted to it over the last HealthWindow, since a script may build the
// name, counted by whose they are. Never what they are called or say.
type Uses struct {
	Since       time.Time
	Automations int
	Enabled     int
	Owners      []Owner
	// Pages is how many pages hold its data (docs/adr/0038): removed, it
	// leaves them to its owner alone.
	Pages int64
}

// Owner is one person's automations that use a connection.
type Owner struct {
	ID          uuid.UUID
	Name        string
	Email       string
	Automations int
	Enabled     int
}

// Uses answers what uses a connection, so whoever removes it knows whose
// automations will be refused. Management, or a person for their own.
func (s *Service) Uses(ctx context.Context, actor domain.Actor, ref string) (Uses, error) {
	r, err := s.find(ctx, actor, ref)
	if err != nil {
		return Uses{}, err
	}
	return s.uses(ctx, r.Connection)
}

func (s *Service) uses(ctx context.Context, row sqlcgen.Connection) (Uses, error) {
	since := time.Now().Add(-HealthWindow).UTC()
	// A person's connection is used only by the people it reaches: anyone
	// else's script naming "ads" means an "ads" of their own.
	var users []uuid.UUID
	if row.OwnerID != nil {
		var err error
		if users, err = s.store.ConnectionUsers(ctx, row.ID); err != nil {
			return Uses{}, fmt.Errorf("read who may use %s: %w", row.Name, err)
		}
		if users == nil {
			users = []uuid.UUID{}
		}
	}
	rows, err := s.store.AutomationsUsingConnection(ctx, sqlcgen.AutomationsUsingConnectionParams{
		Users: users,
		// The name in quotes of any kind. A name is lowercase letters,
		// digits and dashes, none of which a pattern reads as more.
		Pattern: "['\"`]" + row.Name + "['\"`]", ConnectionID: row.ID, Since: since,
	})
	if err != nil {
		return Uses{}, fmt.Errorf("read what uses %s: %w", row.Name, err)
	}
	pages, err := s.store.PagesHoldingData(ctx, &row.ID)
	if err != nil {
		return Uses{}, fmt.Errorf("count the pages holding %s's data: %w", row.Name, err)
	}
	out := Uses{Since: since, Owners: []Owner{}, Pages: pages}
	for _, r := range rows {
		if n := len(out.Owners); n == 0 || out.Owners[n-1].ID != r.OwnerID {
			out.Owners = append(out.Owners, Owner{ID: r.OwnerID, Name: r.OwnerName, Email: r.OwnerEmail})
		}
		o := &out.Owners[len(out.Owners)-1]
		o.Automations++
		out.Automations++
		if r.Enabled {
			o.Enabled++
			out.Enabled++
		}
	}
	return out, nil
}

/* -------------------------------------------------------------- a test -- */

// TestResult is what a test post found.
type TestResult struct {
	Delivered bool
	// Reason is why it did not land, in the words a delivery uses.
	Reason string
	// Sent is what was posted: the connection's example, or a line saying
	// it is a test.
	Sent json.RawMessage
	// Link is where the post led, when its destination says: the session a
	// Claude routine started.
	Link string
	// SignedInAs is whose account a Jira connection signs in as.
	SignedInAs string
}

// Test sends one post to a connection now, to see that it lands: its example
// payload, or a line saying it is a test. Management, or a person for their
// own, and audited. It
// goes whether posting is switched on or not, and whether the connection is,
// so a connection can be checked before anything uses it; it goes through the
// same checks as a delivery -- https, a public address, no redirects, ten
// seconds -- and is tried once.
func (s *Service) Test(ctx context.Context, actor domain.Actor, ref string) (TestResult, error) {
	r, err := s.find(ctx, actor, ref)
	if err != nil {
		return TestResult{}, err
	}
	row := r.Connection
	if row.Kind == KindIncoming {
		return TestResult{}, domain.Invalid("an incoming connection is tried by sending to its address: have the app send its test event, and see it arrive")
	}
	var result TestResult
	var t target
	if row.Kind == KindJira {
		// Jira says whose account it is; a token it takes again starts the
		// connection again, and one it refuses stops it.
		result, err = s.testJira(ctx, row)
		if err != nil {
			return TestResult{}, err
		}
	} else if t, _, err = s.open(ctx, row.ID); err != nil {
		return TestResult{}, domain.Invalid("the connection's secrets did not open: %s", err.Error())
	}
	switch {
	case row.Kind == KindJira:
	case IsSource(row.Kind):
		// A source is read, not posted to: the test reads it once.
		ok, reason := s.testRead(ctx, t)
		result = TestResult{Delivered: ok, Reason: reason}
	default:
		body, reason := testBody(row)
		if reason != "" {
			return TestResult{}, domain.Invalid("its example will not do as a test post: %s", reason)
		}
		link, f := send(ctx, s.client, t, body)
		result = TestResult{Delivered: f == nil, Sent: body, Link: link}
		if f != nil {
			result.Reason = f.reason
		}
	}
	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		return audit.Record(ctx, q, actor, audit.Entry{
			Action: "connection.test",
			Details: map[string]any{
				"name": row.Name, "host": row.Host, "delivered": result.Delivered, "reason": result.Reason,
			},
		})
	})
	if err != nil {
		return TestResult{}, fmt.Errorf("record the test post: %w", err)
	}
	return result, nil
}

// testBody is what a test post sends: the connection's example, which is the
// shape its destination expects, or else a line saying it is a test.
func testBody(row sqlcgen.Connection) (json.RawMessage, string) {
	if row.Example != "" {
		return Body(row.Kind, json.RawMessage(row.Example))
	}
	line := fmt.Sprintf("A test post from CoDNA: the connection %s works.", row.Name)
	if row.Kind == KindSlack || row.Kind == KindTeams || row.Kind == KindClaudeRoutine {
		raw, _ := json.Marshal(line)
		return Body(row.Kind, raw)
	}
	raw, _ := json.Marshal(map[string]any{"text": line, "test": true})
	return raw, ""
}

/* ------------------------------------------------------------- its health -- */

// HealthWindow is how far back a connection's health counts its posts.
const HealthWindow = 7 * 24 * time.Hour

// Health is how a connection's posts have gone, for the people who manage it:
// how many landed, failed and wait to be sent over the last HealthWindow, and
// when its last post landed and its last failed, and why. It never holds what
// was posted, nor which automation posted it.
type Health struct {
	Since           time.Time
	Delivered       int
	Failed          int
	Queued          int
	LastDeliveredAt *time.Time
	LastFailedAt    *time.Time
	// LastFailure is why the last failed post did not land, without what
	// the destination answered unless that is a short code (codeOnly).
	LastFailure string
	// An incoming connection's instead (docs/adr/0027): how many requests
	// it took and refused over the window, and when it last took one.
	Received       int
	Refused        int
	LastReceivedAt *time.Time
}

// Failing is whether its last post failed: it has failed and nothing has
// landed since.
func (h Health) Failing() bool {
	return h.LastFailedAt != nil && (h.LastDeliveredAt == nil || h.LastFailedAt.After(*h.LastDeliveredAt))
}

// Health answers each connection's health, by its id: every one for
// management, a person's own for them.
func (s *Service) Health(ctx context.Context, actor domain.Actor) (map[uuid.UUID]Health, error) {
	var own map[uuid.UUID]bool
	if !actor.IsManagement() {
		rows, err := s.store.ConnectionsOwnedBy(ctx, &actor.ID)
		if err != nil {
			return nil, fmt.Errorf("read your connections: %w", err)
		}
		own = make(map[uuid.UUID]bool, len(rows))
		for _, r := range rows {
			own[r.ID] = true
		}
	}
	since := time.Now().Add(-HealthWindow).UTC()
	rows, err := s.store.ConnectionHealth(ctx, since)
	if err != nil {
		return nil, fmt.Errorf("read how connections' posts went: %w", err)
	}
	out := make(map[uuid.UUID]Health, len(rows))
	for _, r := range rows {
		if own != nil && !own[r.ID] {
			continue
		}
		h := Health{
			Since: since, Delivered: int(r.Delivered), Failed: int(r.Failed), Queued: int(r.Queued),
			LastDeliveredAt: r.LastDeliveredAt, LastFailedAt: r.LastFailedAt,
		}
		if r.LastFailure != nil {
			h.LastFailure = codeOnly(*r.LastFailure)
		}
		out[r.ID] = h
	}
	incoming, err := s.store.IncomingHealth(ctx, since)
	if err != nil {
		return nil, fmt.Errorf("read what incoming connections took: %w", err)
	}
	for _, r := range incoming {
		if own != nil && !own[r.ConnectionID] {
			continue
		}
		h := out[r.ConnectionID]
		h.Since, h.Received, h.Refused = since, int(r.Received), int(r.Refused)
		if at, ok := r.LastReceivedAt.(time.Time); ok {
			h.LastReceivedAt = &at
		}
		out[r.ConnectionID] = h
	}
	return out, nil
}

/* ------------------------------------------------------------ for a post -- */

// Usable answers the connection a script named, looked up as the automation's
// owner, or why it may not post to it: connections switched off, no such
// connection, two shared under the name, one switched off, or one whose owner
// has left. A bare name is the owner's own, else the one shared with them
// under it, else the instance's; owner/name and instance/name say which.
func (s *Service) Usable(ctx context.Context, owner domain.Actor, name string) (Connection, string) {
	return s.lookup(ctx, owner, name)
}

// lookup is Usable for a connection of any kind.
func (s *Service) lookup(ctx context.Context, owner domain.Actor, name string) (Connection, string) {
	caps, err := s.Capabilities(ctx)
	if err != nil {
		return Connection{}, "could not read what this instance allows"
	}
	if !caps.Connections {
		return Connection{}, "this instance has connections switched off"
	}
	all, err := s.forPerson(ctx, owner.ID)
	if err != nil {
		return Connection{}, "could not read the connections"
	}
	c, reason := pick(owner.ID, all, strings.TrimSpace(name))
	if reason != "" {
		return Connection{}, reason
	}
	if !c.Enabled {
		return Connection{}, fmt.Sprintf("the connection %s is switched off", c.Ref)
	}
	if c.Owner != nil && !c.Owner.Active {
		return Connection{}, fmt.Sprintf("the connection %s stopped when %s left", c.Ref, c.Owner.Email)
	}
	return c, ""
}

// Body is what a post sends a connection of this kind, or why the payload
// will not do. Slack takes a string as its message; a Claude routine takes
// one as the text its run is given, and anything else as its JSON, which the
// routine reads as text all the same.
func Body(kind string, payload json.RawMessage) (json.RawMessage, string) {
	if IsSource(kind) {
		return nil, "it is a source, which a script reads with source() before it runs; nothing is posted to it"
	}
	if kind == KindIncoming {
		return nil, "it is incoming: other apps send to its address, and an automation listens to it with from; nothing is posted to it"
	}
	trimmed := strings.TrimSpace(string(payload))
	if trimmed == "" || trimmed == "null" {
		return nil, "a post needs a payload"
	}
	if len(trimmed) > MaxPayloadBytes {
		return nil, fmt.Sprintf("the payload is %d KB; a post takes at most %d KB", len(trimmed)>>10, MaxPayloadBytes>>10)
	}
	switch kind {
	case KindSlack:
	case KindTeams:
		return teamsBody(trimmed)
	case KindClaudeRoutine:
		text := trimmed
		if trimmed[0] == '"' {
			if err := json.Unmarshal([]byte(trimmed), &text); err != nil {
				return nil, "the payload is not JSON"
			}
		}
		body, err := json.Marshal(map[string]string{"text": text})
		if err != nil {
			return nil, "the payload is not JSON"
		}
		return body, ""
	default:
		return json.RawMessage(trimmed), ""
	}
	switch trimmed[0] {
	case '"':
		var text string
		if err := json.Unmarshal([]byte(trimmed), &text); err != nil {
			return nil, "the payload is not JSON"
		}
		body, err := json.Marshal(map[string]string{"text": text})
		if err != nil {
			return nil, "the payload is not JSON"
		}
		return body, ""
	case '{':
		return json.RawMessage(trimmed), ""
	default:
		return nil, "Slack takes a message: a string, or an object with text or blocks"
	}
}

// target is what a delivery needs, opened: only ever in memory, for the
// moment of sending.
type target struct {
	name, kind  string
	url         string
	headerName  string
	headerValue string
	// plain are the connection's plain headers (docs/adr/0028).
	plain map[string]string
}

// open reads a connection's secrets for a delivery.
func (s *Service) open(ctx context.Context, id uuid.UUID) (target, sqlcgen.Connection, error) {
	row, err := s.store.GetConnection(ctx, id)
	if err != nil {
		return target{}, row, err
	}
	// A signed-in connection's access token, refreshed first if it is about
	// to expire (docs/adr/0032).
	if row, err = s.fresh(ctx, row); err != nil {
		return target{}, row, err
	}
	rawURL, err := s.box.Open(row.UrlSealed)
	if err != nil {
		return target{}, row, err
	}
	t := target{name: row.Name, kind: row.Kind, url: string(rawURL)}
	_ = json.Unmarshal(row.PlainHeaders, &t.plain)
	if row.HeaderName != nil {
		value, err := s.box.Open(row.HeaderSealed)
		if err != nil {
			return target{}, row, err
		}
		t.headerName, t.headerValue = *row.HeaderName, string(value)
	}
	return t, row, nil
}

/* ---------------------------------------------------------------- checks -- */

var (
	nameRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
	headerRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,63}$`)
	// routineFireRe is a routine's fire endpoint, which its API trigger
	// shows as its URL; the routine's id starts trig_.
	routineFireRe = regexp.MustCompile(`^/v1/claude_code/routines/[A-Za-z0-9_-]{1,128}/fire$`)
)

// reservedHeaders are what CoDNA sets on a post itself, or what would change
// how it is carried.
var reservedHeaders = map[string]bool{
	"host": true, "content-type": true, "content-length": true, "transfer-encoding": true,
	"connection": true, "user-agent": true, "expect": true, "te": true, "upgrade": true,
}

// managementOnly is for what only management does.
func managementOnly(actor domain.Actor, what string) error {
	if actor.IsManagement() {
		return nil
	}
	return domain.Denied(what, domain.Decision{Reason: domain.ReasonManagementOnly})
}

func (s *Service) seal(value string) ([]byte, error) {
	sealed, err := s.box.Seal([]byte(value))
	if errors.Is(err, secrets.ErrNoKey) {
		return nil, domain.Invalid("%s: set it to keep connections", secrets.ErrNoKey.Error())
	}
	return sealed, err
}

// loaded is a connection's row with whose it is.
type loaded struct {
	sqlcgen.Connection
	ownerEmail, ownerName *string
	ownerActive           *bool
}

// find answers the connection ref names, among those actor may change:
// management's are any, by id, by the instance's name, or as owner/name or
// instance/name; a person's are their own, by id or name. Anything else is
// answered as not there.
func (s *Service) find(ctx context.Context, actor domain.Actor, ref string) (loaded, error) {
	ref = strings.TrimSpace(ref)
	notThere := domain.DeniedRead("connection " + ref)
	if actor.IsAgent() {
		return loaded{}, notThere
	}
	var (
		id  uuid.UUID
		err error
	)
	if parsed, parseErr := uuid.Parse(ref); parseErr == nil {
		id = parsed
	} else {
		var row sqlcgen.Connection
		name := strings.ToLower(ref)
		switch who, rest, qualified := strings.Cut(name, "/"); {
		case !actor.IsManagement():
			row, err = s.store.GetOwnConnection(ctx, sqlcgen.GetOwnConnectionParams{OwnerID: &actor.ID, Name: name})
		case !qualified:
			row, err = s.store.GetConnectionByName(ctx, name)
		case who == "instance":
			row, err = s.store.GetConnectionByName(ctx, rest)
		default:
			var u sqlcgen.User
			if u, err = s.store.GetUserByEmail(ctx, who); err == nil {
				row, err = s.store.GetOwnConnection(ctx, sqlcgen.GetOwnConnectionParams{OwnerID: &u.ID, Name: rest})
			}
		}
		if store.IsNotFound(err) {
			return loaded{}, notThere
		}
		if err != nil {
			return loaded{}, fmt.Errorf("read connection: %w", err)
		}
		id = row.ID
	}
	r, err := s.loadRow(ctx, id)
	if store.IsNotFound(err) {
		return loaded{}, notThere
	}
	if err != nil {
		return loaded{}, fmt.Errorf("read connection: %w", err)
	}
	if !actor.IsManagement() && (r.OwnerID == nil || *r.OwnerID != actor.ID) {
		return loaded{}, notThere
	}
	return r, nil
}

func (s *Service) loadRow(ctx context.Context, id uuid.UUID) (loaded, error) {
	r, err := s.store.GetConnectionWithOwner(ctx, id)
	if err != nil {
		return loaded{}, err
	}
	return loaded{r.Connection, r.OwnerEmail, r.OwnerName, r.OwnerActive}, nil
}

// checkURL answers the host a URL posts to, or why CoDNA will not post there.
// Delivery checks the address again once the name resolves: a name can point
// anywhere. A Claude routine's is its fire endpoint and nothing else. A
// postgres source's is a postgres:// URL. A source may be at a private address
// on an instance that allows it (CODNA_SOURCES_PRIVATE).
func checkURL(kind, raw string, privateSources bool) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if kind == KindPostgres {
		if err != nil || u.Host == "" || (u.Scheme != "postgres" && u.Scheme != "postgresql") || u.User == nil {
			return "", domain.Invalid("a postgres source needs a URL such as postgres://reader:password@db.example.com:5432/marketing")
		}
		if err := checkPostgresParams(u); err != nil {
			return "", err
		}
	} else {
		if err != nil || u.Host == "" {
			return "", domain.Invalid("a connection needs an https URL")
		}
		if u.Scheme != "https" {
			return "", domain.Invalid("CoDNA reaches outside only over https")
		}
	}
	if privateSources && IsSource(kind) {
		return strings.ToLower(u.Hostname()), nil
	}
	if kind == KindClaudeRoutine && (u.Host != routineHost || !routineFireRe.MatchString(u.Path) || u.RawQuery != "") {
		return "", domain.Invalid("a Claude routine's URL is the Fire URL its API trigger shows, such as https://%s/v1/claude_code/routines/trig_…/fire", routineHost)
	}
	host := strings.ToLower(u.Hostname())
	if kind == KindTeams && !teamsHost(host) {
		return "", domain.Invalid("a Teams connection's URL is the one its workflow shows once saved (\"When a Teams webhook request is received\"): it is at %s, and %s is not", strings.Join(teamsHosts, " or "), host)
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".internal") {
		return "", domain.Invalid("CoDNA reaches only public addresses, and %s is not one", host)
	}
	if ip := net.ParseIP(host); ip != nil && !Public(ip) {
		return "", domain.Invalid("CoDNA reaches only public addresses, and %s is not one", host)
	}
	return host, nil
}

type header struct{ name, value string }

// checkHeader answers the header a post carries, or nil for none. A Claude
// routine's is always its token, as a bearer token, and it cannot do without.
func checkHeader(kind, name, value string) (*header, error) {
	name, value = strings.TrimSpace(name), strings.TrimSpace(value)
	if kind == KindTeams && (name != "" || value != "") {
		return nil, domain.Invalid("a Teams workflow sends no header: its URL is all it needs, and is kept secret")
	}
	if kind == KindPostgres && (name != "" || value != "") {
		return nil, domain.Invalid("a postgres source sends no header: its password goes in its URL")
	}
	if kind == KindClaudeRoutine {
		if name != "" && !strings.EqualFold(name, routineHeader) {
			return nil, domain.Invalid("a Claude routine's token always goes as the %s header", routineHeader)
		}
		token := value
		if len(token) > len("bearer ") && strings.EqualFold(token[:len("bearer ")], "bearer ") {
			token = strings.TrimSpace(token[len("bearer "):])
		}
		if token == "" || strings.ContainsAny(token, " \t") {
			return nil, domain.Invalid("a Claude routine needs the token its API trigger generated")
		}
		name, value = routineHeader, "Bearer "+token
	}
	if name == "" && value == "" {
		return nil, nil
	}
	if name == "" || value == "" {
		return nil, domain.Invalid("a header needs a name and a value")
	}
	if !headerRe.MatchString(name) || reservedHeaders[strings.ToLower(name)] {
		return nil, domain.Invalid("%q is not a header CoDNA can send: CoDNA sets that one itself, or it is not a header name", name)
	}
	if len(value) > maxHeaderValueBytes || strings.ContainsAny(value, "\r\n") {
		return nil, domain.Invalid("a header's value is one line of at most %d KB", maxHeaderValueBytes>>10)
	}
	return &header{name: name, value: value}, nil
}

// checkWords checks what a connection says about itself to the people and
// agents who use it: a description, and an example payload in JSON.
func checkWords(description, example, kind string) (string, string, error) {
	description, example = strings.TrimSpace(description), strings.TrimSpace(example)
	if len([]rune(description)) > maxDescriptionRunes {
		return "", "", domain.Invalid("a description takes at most %d characters", maxDescriptionRunes)
	}
	if example == "" {
		return description, "", nil
	}
	if len(example) > maxExampleBytes || !json.Valid([]byte(example)) {
		return "", "", domain.Invalid("the example is a payload as JSON, at most %d KB, such as {\"text\": \"…\"}", maxExampleBytes>>10)
	}
	if kind == KindIncoming {
		// An incoming connection's example is what its app sends.
		return description, example, nil
	}
	if IsSource(kind) {
		// A source's example is a read it takes: what a script gives source().
		if !strings.HasPrefix(example, "{") {
			return "", "", domain.Invalid("a source's example is what a script asks it for, as a JSON object, such as {\"path\": \"/v1/stats\"}")
		}
		return description, example, nil
	}
	if _, reason := Body(kind, json.RawMessage(example)); reason != "" {
		return "", "", domain.Invalid("the example will not do for a %s connection: %s", kind, reason)
	}
	return description, example, nil
}

// view is a connection as anyone is told of it, named as management names
// it: the instance's by its name, a person's as owner/name.
func view(r loaded) Connection {
	c := Connection{
		ID: r.ID, Name: r.Name, Kind: r.Kind, Host: r.Host,
		Description: r.Description, Example: r.Example, Enabled: r.Enabled,
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
	if r.HeaderName != nil {
		c.HeaderName = *r.HeaderName
	}
	if r.Signature != nil {
		c.Signature = *r.Signature
	}
	c.Methods = r.Methods
	if c.Methods == nil {
		c.Methods = []string{}
	}
	c.PlainHeaders = map[string]string{}
	_ = json.Unmarshal(r.PlainHeaders, &c.PlainHeaders)
	c.OAuthAppID, c.OAuthScopes = r.OauthAppID, r.OauthScopes
	if r.OauthAccount != nil {
		c.OAuthAccount = *r.OauthAccount
	}
	if r.NeedsSignin != nil {
		c.NeedsSignIn = *r.NeedsSignin
	}
	if r.SignatureHeader != nil {
		c.SignatureHeader = *r.SignatureHeader
	}
	if r.OwnerID != nil {
		p := Person{ID: *r.OwnerID}
		if r.ownerEmail != nil {
			p.Email = *r.ownerEmail
		}
		if r.ownerName != nil {
			p.Name = *r.ownerName
		}
		if r.ownerActive != nil {
			p.Active = *r.ownerActive
		}
		c.Owner = &p
	}
	c.Ref = c.Label()
	return c
}

// Call is how a script posts to a connection, or reads a source, as an agent
// is shown it: from its example when it has one.
func (c Connection) Call() string {
	if c.Kind == KindIncoming {
		return fmt.Sprintf("from: '%s', and the script reads event.request", c.Ref)
	}
	if c.Kind == KindJira {
		read := c.Example
		if read == "" {
			read = "{ jql: 'assignee = currentUser()', fields: ['summary', 'status'], max: 1000 }"
		}
		out := fmt.Sprintf("source('%s', %s), answered as { rows, total, truncated }", c.Ref, read)
		if slices.Contains(c.Methods, http.MethodPost) {
			out += fmt.Sprintf("; actions.call('%s', { transition: { key: 'ABC-123', to: 'In Testing' } }); actions.call('%s', { comment: { key: 'ABC-123', body: '…' } })", c.Ref, c.Ref)
		}
		return out
	}
	if IsSource(c.Kind) {
		request := c.Example
		switch {
		case request != "":
		case c.Kind == KindPostgres:
			request = "{ sql: 'select … where day = $1', params: [day] }"
		default:
			request = "{ path: '/…', query: { … } }"
		}
		read := fmt.Sprintf("source('%s', %s)", c.Ref, request)
		if c.Kind == KindHTTP && len(c.Methods) > 0 {
			// It is called too (docs/adr/0028).
			read += fmt.Sprintf("; actions.call('%s', { method: '%s', path: '/…', body: { … } })", c.Ref, c.Methods[0])
		}
		return read
	}
	payload := c.Example
	if payload == "" {
		if c.Kind == KindTeams {
			payload = `{ text: '…', url: '…' }`
		} else if c.Kind == KindSlack || c.Kind == KindClaudeRoutine {
			payload = `'…'`
		} else {
			payload = `{ … }`
		}
	}
	return fmt.Sprintf("actions.post('%s', %s)", c.Ref, payload)
}
