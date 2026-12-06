package config

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Co-DNA/codna/internal/ingest"
)

func TestSizesAcceptBothSpellings(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want int64
	}{
		{"64MiB", 64 << 20},
		{"64MB", 64_000_000},
		{"1GiB", 1 << 30},
		{"2GB", 2_000_000_000},
		{"512KiB", 512 << 10},
		{"512KB", 512_000},
		{"4096", 4096},
		{"8 MiB", 8 << 20},
	} {
		got, err := parseSize(tc.raw)
		if err != nil {
			t.Errorf("%q: %v", tc.raw, err)
			continue
		}
		if got != tc.want {
			t.Errorf("%q = %d, want %d", tc.raw, got, tc.want)
		}
	}
}

func TestSizesRejectNonsense(t *testing.T) {
	for _, raw := range []string{"lots", "64 megs", "MB", "1.5GB"} {
		if _, err := parseSize(raw); err == nil {
			t.Errorf("%q was accepted", raw)
		}
	}
}

// Every default in Sections is one Load can read, and applies when the
// environment says nothing: the defaults the reference shows are the ones in
// force.
func TestDefaultsApplyWhenUnset(t *testing.T) {
	c, err := load(func(name string) string {
		return map[string]string{"DATABASE_URL": "postgres://x", "TYPESENSE_API_KEY": "x"}[name]
	})
	if err != nil {
		t.Fatal(err)
	}
	if c.Env != "development" || c.Addr != ":8080" || c.OIDCAudience != "codna-mcp" {
		t.Errorf("text defaults: %q %q %q", c.Env, c.Addr, c.OIDCAudience)
	}
	if c.OIDCAutoProvision || c.MCPCallbackPort != 0 || c.AutomationLimit.MaxActions != 50 {
		t.Errorf("other defaults: %v %d %d", c.OIDCAutoProvision, c.MCPCallbackPort, c.AutomationLimit.MaxActions)
	}
	if c.PurgeAfter != 720*time.Hour || c.AutomationLimit.Timeout != 500*time.Millisecond {
		t.Errorf("durations: %v %v", c.PurgeAfter, c.AutomationLimit.Timeout)
	}
	// Ingestion falls back to its own cap; the setting's default has to be
	// the same one.
	if c.MaxUploadBytes != ingest.DefaultMaxBytes || c.AutomationLimit.MemoryBytes != 16<<20 {
		t.Errorf("sizes: %d %d", c.MaxUploadBytes, c.AutomationLimit.MemoryBytes)
	}
}

// Everything wrong is said at once: both missing values and a value that
// does not parse.
func TestLoadReportsEveryProblem(t *testing.T) {
	_, err := load(func(name string) string {
		return map[string]string{"CODNA_PURGE_AFTER": "a month"}[name]
	})
	if err == nil {
		t.Fatal("loaded without a database or a search key")
	}
	for _, want := range []string{"DATABASE_URL", "TYPESENSE_API_KEY", "CODNA_PURGE_AFTER"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%q does not mention %s", err, want)
		}
	}
}

// A setting renamed keeps working under its old name, and the new one wins
// when both are set.
func TestFormerNamesAreStillRead(t *testing.T) {
	env := map[string]string{"DATABASE_URL": "x", "TYPESENSE_API_KEY": "x", "CODNA_ADMIN_EMAIL": "old@acme.test"}
	getenv := func(name string) string { return env[name] }
	if c, _ := load(getenv); c.BootstrapEmail != "old@acme.test" {
		t.Errorf("read %q from the former name", c.BootstrapEmail)
	}
	env["CODNA_BOOTSTRAP_EMAIL"] = "new@acme.test"
	if c, _ := load(getenv); c.BootstrapEmail != "new@acme.test" {
		t.Errorf("read %q with both set", c.BootstrapEmail)
	}
}

// How to connect an agent is advertised only when it can work: an MCP client
// with no identity provider, a secret flag with no client, or a port that is
// not one are refused at startup, where an operator sees them, rather than
// shown to people as a command that fails.
func TestConnectingAnAgentIsConfiguredSoundly(t *testing.T) {
	base := func() *Config {
		return &Config{SessionSecret: "a-session-secret-of-thirty-two-characters", PublicURL: "https://kb.example",
			SessionTTL: 336 * time.Hour}
	}
	for _, tc := range []struct {
		name string
		edit func(*Config)
		ok   bool
	}{
		{"nothing set", func(*Config) {}, true},
		{"an endpoint with a client", func(c *Config) {
			c.OIDCIssuer, c.MCPClientID, c.MCPCallbackPort = "https://id.example", "kb-mcp", 33418
		}, true},
		{"a client that needs a secret", func(c *Config) {
			c.OIDCIssuer, c.MCPClientID, c.MCPClientSecretRequired = "https://id.example", "kb-mcp", true
		}, true},
		{"a fixed port with self-registering clients", func(c *Config) {
			c.OIDCIssuer, c.MCPCallbackPort = "https://id.example", 33418
		}, true},
		{"a client and no identity provider", func(c *Config) { c.MCPClientID = "kb-mcp" }, false},
		{"a secret flag and no client", func(c *Config) {
			c.OIDCIssuer, c.MCPClientSecretRequired = "https://id.example", true
		}, false},
		{"a port out of range", func(c *Config) {
			c.OIDCIssuer, c.MCPCallbackPort = "https://id.example", 70000
		}, false},
		{"a negative port", func(c *Config) {
			c.OIDCIssuer, c.MCPCallbackPort = "https://id.example", -1
		}, false},
	} {
		c := base()
		tc.edit(c)
		if err := c.RequireServeSecrets(); (err == nil) != tc.ok {
			t.Errorf("%s: err = %v, want ok = %v", tc.name, err, tc.ok)
		}
	}
}

func TestConnectingAnAgentIsReadFromTheEnvironment(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://x")
	t.Setenv("TYPESENSE_API_KEY", "x")
	t.Setenv("CODNA_MCP_CLIENT_ID", " kb-mcp ")
	t.Setenv("CODNA_MCP_CLIENT_SECRET_REQUIRED", "true")
	t.Setenv("CODNA_MCP_CALLBACK_PORT", "33418")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.MCPClientID != "kb-mcp" || !c.MCPClientSecretRequired || c.MCPCallbackPort != 33418 {
		t.Errorf("read %q, %v, %d", c.MCPClientID, c.MCPClientSecretRequired, c.MCPCallbackPort)
	}

	t.Setenv("CODNA_MCP_CALLBACK_PORT", "not-a-port")
	if _, err := Load(); err == nil {
		t.Error("a port that is not a number was accepted")
	}
}

// Auto-provisioning narrowed to some domains: the list is read lowercase and
// checked, it means nothing without auto-provisioning, which is said at
// startup rather than quietly doing nothing, and a session lasts at least a
// few minutes.
func TestSignInSettingsAreReadAndChecked(t *testing.T) {
	env := func(extra map[string]string) func(string) string {
		base := map[string]string{
			"DATABASE_URL": "postgres://x", "TYPESENSE_API_KEY": "k",
			"CODNA_SESSION_SECRET": "a-session-secret-of-thirty-two-characters",
		}
		for k, v := range extra {
			base[k] = v
		}
		return func(k string) string { return base[k] }
	}

	c, err := load(env(map[string]string{
		"CODNA_OIDC_AUTO_PROVISION":         "true",
		"CODNA_OIDC_AUTO_PROVISION_DOMAINS": " Example.com, example.org ,",
		"CODNA_SESSION_TTL":                 "12h",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"example.com", "example.org"}; !slices.Equal(c.OIDCAutoProvisionDomains, want) {
		t.Errorf("domains = %q, want %q", c.OIDCAutoProvisionDomains, want)
	}
	if c.SessionTTL != 12*time.Hour {
		t.Errorf("session TTL = %s", c.SessionTTL)
	}
	if err := c.RequireServeSecrets(); err != nil {
		t.Errorf("serve: %v", err)
	}

	unset, err := load(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if unset.SessionTTL != 336*time.Hour || unset.OIDCAutoProvisionDomains != nil {
		t.Errorf("unset: ttl %s, domains %q", unset.SessionTTL, unset.OIDCAutoProvisionDomains)
	}

	for _, bad := range []string{"@example.com", "*.example.com", "example", "https://example.com", "exa mple.com", "-x.example.com"} {
		if _, err := load(env(map[string]string{
			"CODNA_OIDC_AUTO_PROVISION": "true", "CODNA_OIDC_AUTO_PROVISION_DOMAINS": bad,
		})); err == nil {
			t.Errorf("domain %q was taken", bad)
		}
	}

	for name, extra := range map[string]map[string]string{
		"domains without auto-provisioning": {"CODNA_OIDC_AUTO_PROVISION_DOMAINS": "example.com"},
		"a session of a minute":             {"CODNA_SESSION_TTL": "1m"},
		"a session of nothing":              {"CODNA_SESSION_TTL": "0"},
	} {
		c, err := load(env(extra))
		if err != nil {
			t.Fatalf("%s: load: %v", name, err)
		}
		if err := c.RequireServeSecrets(); err == nil {
			t.Errorf("%s: serve did not refuse it", name)
		}
	}
}

// A meetings service is named with the token it knows the instance by, or not
// at all: one without the other is refused at startup.
func TestMeetingsAreConfiguredSoundly(t *testing.T) {
	for _, tc := range []struct {
		name       string
		url, token string
		ok         bool
	}{
		{"nothing set", "", "", true},
		{"a service and its token", "http://meet.internal:8096", "meet_abc", true},
		{"a service with no token", "http://meet.internal:8096", "", false},
		{"not a URL", "meet.internal", "meet_abc", false},
	} {
		c := &Config{SessionSecret: "a-session-secret-of-thirty-two-characters", SessionTTL: 336 * time.Hour,
			MeetURL: tc.url, MeetToken: tc.token}
		if err := c.RequireServeSecrets(); (err == nil) != tc.ok {
			t.Errorf("%s: err = %v, want ok = %v", tc.name, err, tc.ok)
		}
	}
}

// Fetching Teams recordings needs the whole app and someone to fetch for, or
// nothing: a part of it is refused at startup rather than fetching nothing.
func TestTeamsIsConfiguredSoundly(t *testing.T) {
	const tenant = "8be88dcf-79d1-44b2-a8de-76f72cc4f859"
	whole := Teams{TenantID: tenant, ClientID: "app", ClientSecret: "s", Organisers: []string{"dana@bank.test"}, Interval: 5 * time.Minute}
	sister := TeamsTenant{TenantID: "fe74fd08-d133-46af-b17a-0a8819b11f40", ClientID: "app2", ClientSecret: "s2",
		Organisers: []string{"@sister.test"}}
	for _, tc := range []struct {
		name  string
		teams func(Teams) Teams
		ok    bool
	}{
		{"nothing set", func(Teams) Teams { return Teams{Interval: 5 * time.Minute} }, true},
		{"the whole app and someone", func(t Teams) Teams { return t }, true},
		{"no secret", func(t Teams) Teams { t.ClientSecret = ""; return t }, false},
		{"a domain for a tenant", func(t Teams) Teams { t.TenantID = "bank.onmicrosoft.com"; return t }, false},
		{"nobody to fetch for", func(t Teams) Teams { t.Organisers = nil; return t }, false},
		{"too often", func(t Teams) Teams { t.Interval = 10 * time.Second; return t }, false},
		{"a second tenant", func(t Teams) Teams { t.Second = sister; return t }, true},
		{"a second tenant alone", func(Teams) Teams {
			return Teams{Interval: 5 * time.Minute, Second: sister}
		}, false},
		{"the same tenant twice", func(t Teams) Teams { s := sister; s.TenantID = tenant; t.Second = s; return t }, false},
		{"a second tenant without a secret", func(t Teams) Teams { s := sister; s.ClientSecret = ""; t.Second = s; return t }, false},
		{"a second tenant with nobody", func(t Teams) Teams { s := sister; s.Organisers = nil; t.Second = s; return t }, false},
		{"someone on both lists", func(t Teams) Teams {
			s := sister
			s.Organisers = []string{"@sister.test", "dana@bank.test"}
			t.Second = s
			return t
		}, false},
		{"an address under the other's domain", func(t Teams) Teams {
			t.Organisers = []string{"@bank.test"}
			s := sister
			s.Organisers = []string{"nino@bank.test"}
			t.Second = s
			return t
		}, false},
	} {
		c := &Config{SessionSecret: "a-session-secret-of-thirty-two-characters", SessionTTL: 336 * time.Hour,
			Teams: tc.teams(whole)}
		if err := c.RequireServeSecrets(); (err == nil) != tc.ok {
			t.Errorf("%s: err = %v, want ok = %v", tc.name, err, tc.ok)
		}
	}
}

func TestTeamsOrganisersAreReadAsAddresses(t *testing.T) {
	env := map[string]string{"DATABASE_URL": "postgres://x", "TYPESENSE_API_KEY": "k",
		"CODNA_TEAMS_ORGANISERS": " Dana@Bank.test, nino@bank.test ,dana@bank.test,"}
	c, err := load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(c.Teams.Organisers, " "); got != "dana@bank.test nino@bank.test" {
		t.Errorf("organisers %q", got)
	}
	env["CODNA_TEAMS_ORGANISERS"] = "dana@bank.test, not an address"
	if _, err := load(func(k string) string { return env[k] }); err == nil {
		t.Error("a list with something that is not an address was taken")
	}
	env["CODNA_TEAMS_ORGANISERS"] = "@Bank.test, *@branch.test, nino@other.test"
	c, err = load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatalf("@domains: %v", err)
	}
	if got := strings.Join(c.Teams.Organisers, " "); got != "@bank.test @branch.test nino@other.test" {
		t.Errorf("organisers with domains %q", got)
	}
	for _, bad := range []string{"bank.test", "@", "@not a domain"} {
		env["CODNA_TEAMS_ORGANISERS"] = bad
		if _, err := load(func(k string) string { return env[k] }); err == nil {
			t.Errorf("%q was taken as an organiser", bad)
		}
	}
}

// Fetched Teams recordings stay the organiser's alone unless the instance
// says to share them with the people invited (docs/adr/0066).
func TestTeamsRecordingsAreSharedOnlyWhenAsked(t *testing.T) {
	env := map[string]string{"DATABASE_URL": "postgres://x", "TYPESENSE_API_KEY": "k"}
	for value, want := range map[string]bool{"": false, "organiser": false, " Invited ": true} {
		env["CODNA_TEAMS_SHARE"] = value
		c, err := load(func(k string) string { return env[k] })
		if err != nil {
			t.Fatalf("%q: %v", value, err)
		}
		if c.Teams.ShareInvited != want {
			t.Errorf("%q shares with the invited: %v, want %v", value, c.Teams.ShareInvited, want)
		}
	}
	env["CODNA_TEAMS_SHARE"] = "everyone"
	if _, err := load(func(k string) string { return env[k] }); err == nil {
		t.Error("a value that is neither organiser nor invited was taken")
	}
}

func TestPublicURLAliasesAreAddresses(t *testing.T) {
	env := map[string]string{"DATABASE_URL": "postgres://x", "TYPESENSE_API_KEY": "k",
		"CODNA_PUBLIC_URL_ALIASES": " https://Old.Example.com/ , https://old.example.com,http://b.test"}
	c, err := load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(c.PublicURLAliases, " "); got != "https://old.example.com http://b.test" {
		t.Errorf("aliases %q", got)
	}
	for _, bad := range []string{"old.example.com", "https://old.example.com/mcp", "ftp://x.test"} {
		env["CODNA_PUBLIC_URL_ALIASES"] = bad
		if _, err := load(func(k string) string { return env[k] }); err == nil {
			t.Errorf("%q was taken as an alias", bad)
		}
	}
}

// The proxies in front are named by address or range; an address stands for
// itself alone.
func TestTrustedProxiesAreAddressesOrRanges(t *testing.T) {
	env := map[string]string{"DATABASE_URL": "postgres://x", "TYPESENSE_API_KEY": "k",
		"CODNA_TRUSTED_PROXIES": " 10.0.0.5, 10.0.1.9/24 ,::ffff:10.0.0.6,2001:db8::1"}
	c, err := load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range c.TrustedProxies {
		got = append(got, p.String())
	}
	if strings.Join(got, " ") != "10.0.0.5/32 10.0.1.0/24 10.0.0.6/32 2001:db8::1/128" {
		t.Errorf("proxies %v", got)
	}
	for _, bad := range []string{"lb01", "10.0.0.5:80", "10.0.0.0/33"} {
		env["CODNA_TRUSTED_PROXIES"] = bad
		if _, err := load(func(k string) string { return env[k] }); err == nil {
			t.Errorf("%q was taken as a proxy", bad)
		}
	}
	delete(env, "CODNA_TRUSTED_PROXIES")
	if c, err := load(func(k string) string { return env[k] }); err != nil || len(c.TrustedProxies) != 0 {
		t.Errorf("none named: %v, %v", c.TrustedProxies, err)
	}
}

// compose.yaml and .env.example print a database password and a search key
// for development. The server names them when it finds them, so it can warn
// an instance that took them somewhere else.
// Development is the default, so it does not say an instance is a
// developer's own: its address does. What is allowed only there is refused
// elsewhere, and cookies are Secure wherever the instance is reached by https.
func TestADevelopersOwnInstanceIsKnownByItsAddress(t *testing.T) {
	for _, tc := range []struct {
		env, url             string
		local, https, secure bool
	}{
		{"development", "http://localhost:8080", true, false, false},
		{"development", "http://127.0.0.1:8080", true, false, false},
		{"development", "http://[::1]:8080", true, false, false},
		{"development", "http://codna.localhost:8080", true, false, false},
		{"development", "https://localhost:8443", true, true, true},
		{"development", "https://kb.acme.example", false, true, true},
		{"development", "http://10.0.0.5:8080", false, false, false},
		{"development", "http://localhost.acme.example", false, false, false},
		{"production", "http://localhost:8080", false, false, true},
		{"production", "https://kb.acme.example", false, true, true},
		{"development", "://", false, false, false},
	} {
		c := &Config{Env: tc.env, PublicURL: tc.url}
		if c.Local() != tc.local || c.HTTPS() != tc.https || c.SecureCookies() != tc.secure {
			t.Errorf("%s at %s: local %v, https %v, secure cookies %v; want %v, %v, %v",
				tc.env, tc.url, c.Local(), c.HTTPS(), c.SecureCookies(), tc.local, tc.https, tc.secure)
		}
	}
}

// The session secret .env.example shows is long enough to pass the length
// check and is published, so it serves only a developer's own machine.
func TestThePlaceholderSessionSecretServesOnlyADevelopersMachine(t *testing.T) {
	for _, tc := range []struct {
		env, url, secret string
		refused          bool
	}{
		{"development", "http://localhost:8080", PlaceholderSessionSecret, false},
		{"development", "https://kb.acme.example", PlaceholderSessionSecret, true},
		{"development", "http://10.0.0.5:8080", PlaceholderSessionSecret, true},
		{"production", "http://localhost:8080", PlaceholderSessionSecret, true},
		{"production", "https://kb.acme.example", PlaceholderSessionSecret, true},
		{"production", "https://kb.acme.example", "0f1e2d3c4b5a69788796a5b4c3d2e1f00f1e2d3c4b5a69788796a5b4c3d2e1f0", false},
	} {
		c := &Config{Env: tc.env, PublicURL: tc.url, SessionSecret: tc.secret, SessionTTL: MinSessionTTL}
		err := c.RequireServeSecrets()
		if refused := err != nil && strings.Contains(err.Error(), "placeholder"); refused != tc.refused {
			t.Errorf("%s at %s: refused %v (%v), want %v", tc.env, tc.url, refused, err, tc.refused)
		}
	}
}

func TestDevelopmentSecretsAreNamed(t *testing.T) {
	for _, tc := range []struct {
		db, key string
		want    []string
	}{
		{"postgres://codna:codna@localhost:5432/codna?sslmode=disable", "codna_dev_typesense_key", []string{"DATABASE_URL", "TYPESENSE_API_KEY"}},
		{"postgres://codna:9f2c1e0b77@db.internal:5432/codna", "codna_dev_typesense_key", []string{"TYPESENSE_API_KEY"}},
		{"postgres://codna:codna@postgres:5432/codna", "k3y-of-its-own", []string{"DATABASE_URL"}},
		{"postgres://codna:9f2c1e0b77@db.internal:5432/codna", "k3y-of-its-own", nil},
		// A URL with no password, or one that does not parse, names nothing.
		{"postgres://codna@/codna?host=/var/run/postgresql", "k3y-of-its-own", nil},
		{"://", "k3y-of-its-own", nil},
	} {
		c := &Config{DatabaseURL: tc.db, TypesenseAPIKey: tc.key}
		got := c.DevelopmentSecrets()
		if strings.Join(got, ",") != strings.Join(tc.want, ",") {
			t.Errorf("%s / %s: got %v, want %v", tc.db, tc.key, got, tc.want)
		}
	}
}
