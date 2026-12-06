// Package config loads CoDNA's configuration from the environment.
//
// Environment variables only, no config file: it is the one mechanism that
// works identically across a local shell, a Compose file, a Kubernetes
// ConfigMap, and a systemd unit — the four ways CoDNA is meant to be run.
package config

import (
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Co-DNA/codna/internal/mail"
)

type Config struct {
	Env       string
	LogLevel  string
	Addr      string
	PublicURL string
	// PublicURLAliases are other addresses agents reach /mcp at, such as one
	// the instance had before it moved: each is announced as itself.
	PublicURLAliases []string
	// OrgName is who this instance serves. Shown in the UI and told to MCP
	// clients, so an agent connected to two CoDNA instances can tell them apart.
	OrgName string

	DatabaseURL string

	TypesenseURL    string
	TypesenseAPIKey string
	// SearchCollection names this instance's collection alias in Typesense.
	// Empty means the default. Set it to let several instances share one
	// Typesense server without seeing each other's documents.
	SearchCollection string

	SessionSecret string
	// SessionTTL is how long a sign-in to the web UI lasts.
	SessionTTL time.Duration

	OIDCIssuer        string
	OIDCAudience      string
	OIDCAutoProvision bool
	// OIDCAutoProvisionDomains, when set, are the only email domains
	// auto-provisioning creates people for. Lowercase, each its own domain.
	OIDCAutoProvisionDomains []string
	// OIDCTrustUnverifiedEmail links a first sign-in by an address the
	// provider did not mark verified. Off by default.
	OIDCTrustUnverifiedEmail bool
	OIDCEmailClaim           string
	OIDCNameClaim            string
	// OIDCWebClientID turns on "Continue with SSO" on the login page: the web
	// UI signs people in through the identity provider as this client. A
	// public client with PKCE needs no secret; OIDCWebClientSecret is only for
	// providers that insist on a confidential one.
	OIDCWebClientID     string
	OIDCWebClientSecret string

	// MCPClientID, MCPClientSecretRequired and MCPCallbackPort say how to
	// connect an agent when the identity provider cannot register clients by
	// itself (it has no Dynamic Client Registration, as with Dex or Google):
	// which client to name, whether that client needs a secret -- which CoDNA
	// never holds or shows -- and the loopback port its redirect URIs were
	// registered for. They are advertised on /api/instance, so the web UI can
	// give people a command that works; nothing else reads them.
	MCPClientID             string
	MCPClientSecretRequired bool
	MCPCallbackPort         int

	// RateSignIn, RateOpen and RateCostly are the rate limits, each so many
	// a minute and 0 for none: password sign-ins from one address, requests
	// from one address to the doors with no sign-in of their own, and one
	// person's uploads and model-backed calls.
	RateSignIn int
	RateOpen   int
	RateCostly int
	// TrustedProxies are the proxies in front of CoDNA, by address or range,
	// as CODNA_TRUSTED_PROXIES names them: only they are passed over when
	// X-Forwarded-For is read for a caller's address. None named, every
	// private address is taken for one.
	TrustedProxies []netip.Prefix

	// BootstrapEmail and BootstrapName are the first person `codna bootstrap`
	// creates when none is given on the command line.
	BootstrapEmail string
	BootstrapName  string

	StorageDriver string
	StoragePath   string
	// MaxUploadBytes caps a single ingested file.
	MaxUploadBytes int64
	// MaxImportBytes caps an export archive uploaded for import.
	MaxImportBytes int64
	// MaxRecordingBytes caps a recording, which arrives in pieces.
	MaxRecordingBytes int64

	// TranscribeURL is the transcription service recordings are sent to
	// (docs/transcription.md); empty transcribes nothing. TranscribeToken is
	// the bearer token sent with every call.
	TranscribeURL   string
	TranscribeToken string

	// MeetURL is the meetings service people hold online meetings through
	// (docs/meetings.md); empty offers none. MeetToken is the bearer token
	// sent with every call.
	MeetURL   string
	MeetToken string

	// Teams is the Entra app Teams recordings are fetched with, and whose
	// (docs/adr/0041). Unset, nothing is fetched.
	Teams Teams

	PurgeAfter      time.Duration
	EventRetention  time.Duration
	AutomationLimit AutomationLimits
	// SecretsKey seals what connections keep secret: 32 bytes, as 64 hex
	// characters. Empty, management cannot make a connection. See
	// docs/adr/0023.
	SecretsKey string
	// SourcesPrivate lets a source be at a private address (docs/adr/0025).
	SourcesPrivate bool
	// SMTPURL and MailFrom are where automations' email goes out and whom
	// it is from. Empty, management cannot switch email on.
	SMTPURL  string
	MailFrom string
	// ModelURLs points model providers at a fake, by provider, in
	// development only (docs/adr/0050).
	ModelURLs map[string]string
}

// Teams is what fetching Teams recordings needs.
type Teams struct {
	TenantID     string
	ClientID     string
	ClientSecret string
	// Organisers are the people whose meetings are fetched: email addresses
	// and @domains, lower-cased.
	Organisers []string
	Interval   time.Duration
	// ShareInvited shares each fetched recording, to read, with the people
	// invited to the meeting who have an account here (CODNA_TEAMS_SHARE is
	// "invited"; docs/adr/0066).
	ShareInvited bool
	// Second is another tenant's app and people (CODNA_TEAMS_2_*), for a
	// company whose people sit in two Microsoft tenants.
	Second TeamsTenant
}

// TeamsTenant is one Microsoft tenant's app and the people fetched through it.
type TeamsTenant struct {
	TenantID     string
	ClientID     string
	ClientSecret string
	Organisers   []string
}

func (t TeamsTenant) set() bool { return t.TenantID != "" || t.ClientID != "" || t.ClientSecret != "" }

// Enabled says whether recordings are fetched.
func (t Teams) Enabled() bool {
	return TeamsTenant{TenantID: t.TenantID, ClientID: t.ClientID, ClientSecret: t.ClientSecret}.set()
}

// Tenants is the first tenant, then the second when it is set.
func (t Teams) Tenants() []TeamsTenant {
	out := []TeamsTenant{{TenantID: t.TenantID, ClientID: t.ClientID, ClientSecret: t.ClientSecret, Organisers: t.Organisers}}
	if t.Second.set() {
		out = append(out, t.Second)
	}
	return out
}

// AutomationLimits bound an untrusted user script. See docs/automations.md.
type AutomationLimits struct {
	Timeout     time.Duration
	MemoryBytes int64
	MaxActions  int
	MaxReads    int
}

// Load reads configuration from the environment. Every problem is collected
// and reported together rather than one per run -- an operator bringing up a
// new deployment should learn everything that is missing in one pass.
func Load() (*Config, error) { return load(os.Getenv) }

func load(getenv func(string) string) (*Config, error) {
	r := &reader{getenv: getenv}
	c := &Config{
		Env:              r.text("CODNA_ENV"),
		LogLevel:         r.text("CODNA_LOG_LEVEL"),
		Addr:             r.text("CODNA_ADDR"),
		PublicURL:        r.text("CODNA_PUBLIC_URL"),
		PublicURLAliases: r.origins("CODNA_PUBLIC_URL_ALIASES"),
		OrgName:          r.text("CODNA_ORG_NAME"),

		DatabaseURL: r.secret("DATABASE_URL"),

		TypesenseURL:     r.text("TYPESENSE_URL"),
		TypesenseAPIKey:  r.secret("TYPESENSE_API_KEY"),
		SearchCollection: r.text("CODNA_SEARCH_COLLECTION"),

		SessionSecret: r.secret("CODNA_SESSION_SECRET"),
		SessionTTL:    r.duration("CODNA_SESSION_TTL"),

		// Optional: without an issuer, token authentication is unavailable and
		// there is no MCP endpoint. See docs/adr/0012.
		OIDCIssuer:               r.text("CODNA_OIDC_ISSUER"),
		OIDCAudience:             r.text("CODNA_OIDC_AUDIENCE"),
		OIDCAutoProvision:        r.boolean("CODNA_OIDC_AUTO_PROVISION"),
		OIDCAutoProvisionDomains: r.domains("CODNA_OIDC_AUTO_PROVISION_DOMAINS"),
		OIDCTrustUnverifiedEmail: r.boolean("CODNA_OIDC_TRUST_UNVERIFIED_EMAIL"),
		OIDCEmailClaim:           r.text("CODNA_OIDC_EMAIL_CLAIM"),
		OIDCNameClaim:            r.text("CODNA_OIDC_NAME_CLAIM"),

		OIDCWebClientID:     r.text("CODNA_OIDC_WEB_CLIENT_ID"),
		OIDCWebClientSecret: r.secret("CODNA_OIDC_WEB_CLIENT_SECRET"),

		MCPClientID:             r.text("CODNA_MCP_CLIENT_ID"),
		MCPClientSecretRequired: r.boolean("CODNA_MCP_CLIENT_SECRET_REQUIRED"),
		MCPCallbackPort:         r.number("CODNA_MCP_CALLBACK_PORT"),

		RateSignIn: r.number("CODNA_RATE_SIGN_IN"),
		RateOpen:   r.number("CODNA_RATE_OPEN"),
		RateCostly: r.number("CODNA_RATE_COSTLY"),

		TrustedProxies: r.prefixes("CODNA_TRUSTED_PROXIES"),

		BootstrapEmail: r.text("CODNA_BOOTSTRAP_EMAIL"),
		BootstrapName:  r.text("CODNA_BOOTSTRAP_NAME"),

		StorageDriver:  r.text("CODNA_STORAGE_DRIVER"),
		StoragePath:    r.text("CODNA_STORAGE_PATH"),
		MaxUploadBytes: r.size("CODNA_MAX_UPLOAD"),
		MaxImportBytes: r.size("CODNA_MAX_IMPORT"),

		MaxRecordingBytes: r.size("CODNA_MAX_RECORDING"),
		TranscribeURL:     r.text("CODNA_TRANSCRIBE_URL"),
		TranscribeToken:   r.secret("CODNA_TRANSCRIBE_TOKEN"),
		MeetURL:           r.text("CODNA_MEET_URL"),
		MeetToken:         r.secret("CODNA_MEET_TOKEN"),
		Teams: Teams{
			TenantID:     r.text("CODNA_TEAMS_TENANT_ID"),
			ClientID:     r.text("CODNA_TEAMS_CLIENT_ID"),
			ClientSecret: r.secret("CODNA_TEAMS_CLIENT_SECRET"),
			Organisers:   r.organisers("CODNA_TEAMS_ORGANISERS"),
			Interval:     r.duration("CODNA_TEAMS_INTERVAL"),
			ShareInvited: r.teamsShare("CODNA_TEAMS_SHARE"),
			Second: TeamsTenant{
				TenantID:     r.text("CODNA_TEAMS_2_TENANT_ID"),
				ClientID:     r.text("CODNA_TEAMS_2_CLIENT_ID"),
				ClientSecret: r.secret("CODNA_TEAMS_2_CLIENT_SECRET"),
				Organisers:   r.organisers("CODNA_TEAMS_2_ORGANISERS"),
			},
		},

		PurgeAfter:     r.duration("CODNA_PURGE_AFTER"),
		EventRetention: r.duration("CODNA_EVENT_RETENTION"),
		AutomationLimit: AutomationLimits{
			Timeout:     r.duration("CODNA_AUTOMATION_TIMEOUT"),
			MemoryBytes: r.size("CODNA_AUTOMATION_MEMORY_LIMIT"),
			MaxActions:  r.number("CODNA_AUTOMATION_MAX_ACTIONS"),
			MaxReads:    r.number("CODNA_AUTOMATION_MAX_READS"),
		},
		SecretsKey:     r.secret("CODNA_SECRETS_KEY"),
		ModelURLs:      pairs(r.text("CODNA_MODEL_URLS")),
		SourcesPrivate: r.boolean("CODNA_SOURCES_PRIVATE"),
		SMTPURL:        r.secret("CODNA_SMTP_URL"),
		MailFrom:       r.text("CODNA_MAIL_FROM"),
	}
	if err := r.err(); err != nil {
		return nil, err
	}
	return c, nil
}

// DevelopmentSecrets names the settings that hold a value this repository
// publishes for development: the database password and the search key of
// compose.yaml and .env.example. Fine on a developer's machine, where
// compose.yaml keeps their ports on 127.0.0.1; anywhere else they are
// passwords everybody knows.
func (c *Config) DevelopmentSecrets() []string {
	var found []string
	if u, err := url.Parse(c.DatabaseURL); err == nil && u.User != nil {
		if pw, _ := u.User.Password(); pw == "codna" {
			found = append(found, "DATABASE_URL")
		}
	}
	if c.TypesenseAPIKey == "codna_dev_typesense_key" {
		found = append(found, "TYPESENSE_API_KEY")
	}
	return found
}

// PlaceholderSessionSecret is the value .env.example gives
// CODNA_SESSION_SECRET. It is long enough to pass for a secret and everybody
// can read it, so sessions signed with it can be signed by anyone.
const PlaceholderSessionSecret = "replace_me_with_openssl_rand_hex_32"

// Local says the instance is a developer's own: CODNA_ENV is development and
// CODNA_PUBLIC_URL is this machine. Development alone does not say so: it is
// the default, so it is also what an instance put on a server with no
// CODNA_ENV has.
func (c *Config) Local() bool {
	if c.Env != "development" {
		return false
	}
	u, err := url.Parse(c.PublicURL)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// HTTPS says people reach the instance over https, by CODNA_PUBLIC_URL.
func (c *Config) HTTPS() bool {
	u, err := url.Parse(c.PublicURL)
	return err == nil && strings.EqualFold(u.Scheme, "https")
}

// SecureCookies says cookies are set with the Secure flag: everywhere but in
// development, and in development too where the instance is reached over
// https, since a browser that reached it so can send them back so.
func (c *Config) SecureCookies() bool {
	return c.Env != "development" || c.HTTPS()
}

// RequireServeSecrets checks the values only the server needs, so `codna
// migrate` can run in a Kubernetes init container that was given the database
// URL but deliberately not the session secret.
func (c *Config) RequireServeSecrets() error {
	if strings.TrimSpace(c.SessionSecret) == "" {
		return errors.New("CODNA_SESSION_SECRET is required to serve; generate one with: openssl rand -hex 32")
	}
	if len(c.SessionSecret) < 32 {
		return errors.New("CODNA_SESSION_SECRET must be at least 32 characters")
	}
	if c.SessionSecret == PlaceholderSessionSecret && !c.Local() {
		return errors.New("CODNA_SESSION_SECRET is still the placeholder from .env.example, which anyone can read: " +
			"generate one with: openssl rand -hex 32")
	}
	if c.SessionTTL < MinSessionTTL {
		return fmt.Errorf("CODNA_SESSION_TTL must be at least %s", MinSessionTTL)
	}
	// Domains narrow what auto-provisioning creates; on their own they would
	// read as letting people in, while nobody is made at all.
	if len(c.OIDCAutoProvisionDomains) > 0 && !c.OIDCAutoProvision {
		return errors.New("CODNA_OIDC_AUTO_PROVISION_DOMAINS needs CODNA_OIDC_AUTO_PROVISION=true: it names whom auto-provisioning creates")
	}
	if c.OIDCWebClientID != "" {
		if c.OIDCIssuer == "" {
			return errors.New("CODNA_OIDC_WEB_CLIENT_ID needs CODNA_OIDC_ISSUER: the web client signs in through that provider")
		}
		// The provider sends the browser back to PUBLIC_URL/auth/callback, so
		// it has to be the address people actually use.
		if u, err := url.Parse(c.PublicURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return errors.New("CODNA_PUBLIC_URL must be an absolute http(s) URL when CODNA_OIDC_WEB_CLIENT_ID is set")
		}
	}
	// How to connect an agent is only worth advertising if there is an
	// endpoint to connect to, and it has to be something a client can use.
	if c.MCPClientID != "" && c.OIDCIssuer == "" {
		return errors.New("CODNA_MCP_CLIENT_ID needs CODNA_OIDC_ISSUER: without an identity provider there is no MCP endpoint to connect to")
	}
	if c.MCPClientSecretRequired && c.MCPClientID == "" {
		return errors.New("CODNA_MCP_CLIENT_SECRET_REQUIRED needs CODNA_MCP_CLIENT_ID: it says whether that client needs a secret")
	}
	if c.MCPCallbackPort < 0 || c.MCPCallbackPort > 65535 {
		return errors.New("CODNA_MCP_CALLBACK_PORT must be a port number, 1 to 65535")
	}
	if c.RateSignIn < 0 || c.RateOpen < 0 || c.RateCostly < 0 {
		return errors.New("CODNA_RATE_SIGN_IN, CODNA_RATE_OPEN and CODNA_RATE_COSTLY are requests a minute: 0 for no limit, never negative")
	}
	if c.TranscribeURL != "" {
		if u, err := url.Parse(c.TranscribeURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return errors.New("CODNA_TRANSCRIBE_URL must be an absolute http(s) URL")
		}
		if strings.TrimSpace(c.TranscribeToken) == "" {
			return errors.New("CODNA_TRANSCRIBE_URL needs CODNA_TRANSCRIBE_TOKEN: the service knows the instance by it")
		}
	}
	for prov, u := range c.ModelURLs {
		if pu, err := url.Parse(u); err != nil || (pu.Scheme != "http" && pu.Scheme != "https") || pu.Host == "" || prov == "" {
			return errors.New("CODNA_MODEL_URLS is provider=URL pairs, such as anthropic=http://localhost:8199")
		}
	}
	if len(c.ModelURLs) > 0 && c.Env != "development" {
		return errors.New("CODNA_MODEL_URLS is for tests: set it only with CODNA_ENV=development")
	}
	if c.SecretsKey != "" {
		if key, err := hex.DecodeString(c.SecretsKey); err != nil || len(key) != 32 {
			return errors.New("CODNA_SECRETS_KEY must be 32 bytes as 64 hex characters: `openssl rand -hex 32`")
		}
	}
	if _, err := mail.Parse(c.SMTPURL, c.MailFrom); err != nil {
		return err
	}
	if c.Teams.Second.set() && !c.Teams.Enabled() {
		return errors.New("CODNA_TEAMS_2_* is a second tenant: set CODNA_TEAMS_TENANT_ID and the rest first")
	}
	if c.Teams.Enabled() {
		for i, t := range c.Teams.Tenants() {
			p := "CODNA_TEAMS_"
			if i == 1 {
				p = "CODNA_TEAMS_2_"
			}
			if t.TenantID == "" || t.ClientID == "" || t.ClientSecret == "" {
				return fmt.Errorf("%sTENANT_ID, %sCLIENT_ID and %sCLIENT_SECRET go together: set all three, or none", p, p, p)
			}
			if !uuidRe.MatchString(t.TenantID) {
				return fmt.Errorf("%sTENANT_ID must be the tenant's ID, a GUID: a domain name would let any tenant's tokens in", p)
			}
			if len(t.Organisers) == 0 {
				return fmt.Errorf("%sORGANISERS names nobody: list whose meetings are fetched, by email or @domain", p)
			}
		}
		if t := c.Teams.Second; t.set() {
			if strings.EqualFold(t.TenantID, c.Teams.TenantID) {
				return errors.New("CODNA_TEAMS_2_TENANT_ID is the same tenant as CODNA_TEAMS_TENANT_ID: list everyone in the first")
			}
			if who := teamsOverlap(c.Teams.Organisers, t.Organisers); who != "" {
				return fmt.Errorf("%s is listed for both tenants: a person is fetched from one tenant only", who)
			}
		}
		if c.Teams.Interval < time.Minute {
			return errors.New("CODNA_TEAMS_INTERVAL must be at least 1m")
		}
	}
	if c.MeetURL != "" {
		if u, err := url.Parse(c.MeetURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return errors.New("CODNA_MEET_URL must be an absolute http(s) URL")
		}
		if strings.TrimSpace(c.MeetToken) == "" {
			return errors.New("CODNA_MEET_URL needs CODNA_MEET_TOKEN: the service knows the instance by it")
		}
	}
	return nil
}

// MinSessionTTL is the shortest CODNA_SESSION_TTL taken: anything less would
// end sessions while people are still reading.
const MinSessionTTL = 5 * time.Minute

// MCPEnabled reports whether the MCP endpoint is served: it needs an identity
// provider to verify the tokens agents bring.
func (c *Config) MCPEnabled() bool {
	return c.OIDCIssuer != ""
}

// SSOEnabled reports whether the web UI offers sign-in through the identity
// provider.
func (c *Config) SSOEnabled() bool {
	return c.OIDCIssuer != "" && c.OIDCWebClientID != ""
}

// reader reads settings as Sections describes them: each from its own name or
// a former one, trimmed, and when unset, its default.
type reader struct {
	getenv  func(string) string
	missing []string
	errs    []error
}

func (r *reader) value(name string, kind Kind) string {
	s := setting(name)
	if s.Kind != kind {
		panic(fmt.Sprintf("config: %s is %s, read as %s", name, s.Kind, kind))
	}
	if v := strings.TrimSpace(Value(name, r.getenv)); v != "" {
		return v
	}
	if s.Required == Always {
		r.missing = append(r.missing, name)
	}
	return s.Default
}

func (r *reader) text(name string) string   { return r.value(name, Text) }
func (r *reader) secret(name string) string { return r.value(name, Secret) }

func (r *reader) boolean(name string) bool {
	switch strings.ToLower(r.value(name, Bool)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func (r *reader) number(name string) int {
	raw := r.value(name, Number)
	if raw == "" {
		return 0
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		r.errs = append(r.errs, fmt.Errorf("%s: %w", name, err))
	}
	return n
}

func (r *reader) duration(name string) time.Duration {
	d, err := time.ParseDuration(r.value(name, Duration))
	if err != nil {
		r.errs = append(r.errs, fmt.Errorf("%s: %w", name, err))
	}
	return d
}

// domainRe is one email domain: two or more labels of letters, digits and
// inner dashes.
var domainRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)

// domains reads a comma-separated list of email domains, lowercased. An
// address's domain is compared with these exactly, so "@example.com" or a
// "*." would only ever match nothing: they are refused rather than ignored.
func (r *reader) domains(name string) []string {
	var out []string
	for _, d := range strings.Split(r.text(name), ",") {
		d = strings.ToLower(strings.TrimSpace(d))
		switch {
		case d == "":
		case !domainRe.MatchString(d) || len(d) > 253:
			r.errs = append(r.errs, fmt.Errorf("%s: %q is not an email domain, like example.com", name, d))
		default:
			out = append(out, d)
		}
	}
	return out
}

// origins reads a comma-separated list of absolute http(s) addresses with no
// path, each once, without a trailing slash.
func (r *reader) origins(name string) []string {
	var out []string
	seen := map[string]bool{}
	for _, o := range strings.Split(r.text(name), ",") {
		o = strings.TrimRight(strings.TrimSpace(o), "/")
		if o == "" || seen[strings.ToLower(o)] {
			continue
		}
		u, err := url.Parse(o)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.Path != "" ||
			u.RawQuery != "" || u.User != nil {
			r.errs = append(r.errs, fmt.Errorf("%s: %q is not an address like https://old.example.com", name, o))
			continue
		}
		seen[strings.ToLower(o)] = true
		out = append(out, u.Scheme+"://"+strings.ToLower(u.Host))
	}
	return out
}

// prefixes reads a comma-separated list of addresses and ranges, an address
// standing for itself alone.
func (r *reader) prefixes(name string) []netip.Prefix {
	var out []netip.Prefix
	for _, part := range strings.Split(r.text(name), ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if prefix, err := netip.ParsePrefix(part); err == nil {
			out = append(out, prefix.Masked())
			continue
		}
		addr, err := netip.ParseAddr(part)
		if err != nil {
			r.errs = append(r.errs, fmt.Errorf("%s names addresses or ranges, such as 10.0.0.5 or 10.0.0.0/24: %q is neither", name, part))
			continue
		}
		addr = addr.Unmap()
		out = append(out, netip.PrefixFrom(addr, addr.BitLen()))
	}
	return out
}

// uuidRe is a GUID, as Microsoft writes a tenant ID.
var uuidRe = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// emails reads a comma-separated list of email addresses, lowercased, each
// once.
// teamsOverlap is an entry the two lists share, or an address in one whose
// @domain the other lists; "" when there is none.
func teamsOverlap(a, b []string) string {
	in := func(list []string, e string) bool {
		for _, x := range list {
			if x == e {
				return true
			}
		}
		return false
	}
	for _, pair := range [][2][]string{{a, b}, {b, a}} {
		for _, e := range pair[0] {
			if in(pair[1], e) {
				return e
			}
			if at := strings.LastIndexByte(e, '@'); at > 0 && in(pair[1], e[at:]) {
				return e
			}
		}
	}
	return ""
}

// organisers is a list of email addresses and @domains, lower-cased, each once.
// An @domain stands for every person at that domain with an account here.
func (r *reader) organisers(name string) []string {
	var out []string
	seen := map[string]bool{}
	for _, e := range strings.Split(r.text(name), ",") {
		e = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(e)), "*")
		at := strings.LastIndexByte(e, '@')
		switch {
		case e == "" || seen[e]:
		case at < 0 || !domainRe.MatchString(e[at+1:]) || strings.ContainsAny(e, " ,;<>\"'") || len(e) > 254:
			r.errs = append(r.errs, fmt.Errorf("%s: %q is neither an email address nor an @domain", name, e))
		default:
			seen[e] = true
			out = append(out, e)
		}
	}
	return out
}

// teamsShare says whether fetched recordings are shared with the people
// invited: "invited", or "organiser" for the organiser alone.
func (r *reader) teamsShare(name string) bool {
	switch v := strings.ToLower(strings.TrimSpace(r.text(name))); v {
	case "invited":
		return true
	case "", "organiser", "organizer":
		return false
	default:
		r.errs = append(r.errs, fmt.Errorf("%s: %q is neither organiser nor invited", name, v))
		return false
	}
}

func (r *reader) size(name string) int64 {
	n, err := parseSize(r.value(name, Size))
	if err != nil {
		r.errs = append(r.errs, fmt.Errorf("%s: %w", name, err))
	}
	return n
}

func (r *reader) err() error {
	errs := r.errs
	if len(r.missing) > 0 {
		errs = append([]error{fmt.Errorf("missing required configuration: %s", strings.Join(r.missing, ", "))}, errs...)
	}
	return errors.Join(errs...)
}

// parseSize accepts a plain byte count or a suffix, because "16MiB" is what
// an operator writes and 16777216 is what they mistype.
func parseSize(raw string) (int64, error) {
	// Both spellings, each meaning what it says. The first version accepted
	// only the binary ones, and the example env file shipped with "64MB" --
	// which failed to parse, on the one setting a newcomer is most likely to
	// change.
	multiplier := int64(1)
	for _, s := range []struct {
		suffix string
		mult   int64
	}{
		{"KiB", 1 << 10}, {"MiB", 1 << 20}, {"GiB", 1 << 30},
		{"KB", 1_000}, {"MB", 1_000_000}, {"GB", 1_000_000_000},
	} {
		if strings.HasSuffix(raw, s.suffix) {
			raw, multiplier = strings.TrimSuffix(raw, s.suffix), s.mult
			break
		}
	}
	n, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil {
		return 0, err
	}
	return n * multiplier, nil
}

// pairs reads "a=x,b=y" as a map; an entry without = is kept with an empty
// value, so validation can say what is wrong with it.
func pairs(v string) map[string]string {
	out := map[string]string{}
	for _, p := range strings.Split(v, ",") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		k, val, _ := strings.Cut(p, "=")
		out[strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(val)
	}
	return out
}
