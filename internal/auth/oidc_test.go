package auth_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Co-DNA/codna/internal/auth"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/testidp"
)

func newAuthService(t *testing.T, idp *testidp.IdP, autoProvision bool) *auth.Service {
	t.Helper()
	return auth.New(st, auth.WithOIDC(auth.NewOIDCVerifier(auth.OIDCConfig{
		Issuer: idp.Issuer(), Audience: "codna-mcp", AutoProvision: autoProvision,
	})))
}

// webSignIn signs someone in to the web app through the provider: an ID token
// for the web client, with the nonce the sign-in started with.
func webSignIn(t *testing.T, svc *auth.Service, idp *testidp.IdP, subject, email, name string) (domain.Actor, error) {
	t.Helper()
	return svc.SignInWithIDToken(ctx(), idp.Mint(t, testidp.TokenOpts{
		Subject: subject, Email: email, Name: name, Audience: "codna-web", Nonce: "n-" + subject,
	}), "codna-web", "n-"+subject)
}

func TestBearerTokenValidation(t *testing.T) {
	reset(t)
	idp := testidp.New(t)
	svc := newAuthService(t, idp, true)
	person(t, svc, "dana@acme.test", "Dana", "a-long-enough-password")

	t.Run("a valid token resolves to an actor", func(t *testing.T) {
		token := idp.Mint(t, testidp.TokenOpts{
			Subject: "sub-valid", Email: "dana@acme.test", Name: "Dana",
			Audience: "codna-mcp",
		})
		actor, err := svc.ResolveBearer(ctx(), token)
		if err != nil {
			t.Fatalf("resolve: %v", err)
		}
		if actor.Email != "dana@acme.test" || actor.Via != domain.AuthOIDC {
			t.Errorf("actor = %+v", actor)
		}
	})

	rejected := []struct {
		name string
		opts testidp.TokenOpts
	}{
		{"expired", testidp.TokenOpts{
			Subject: "s", Email: "a@acme.test", Audience: "codna-mcp",
			Expires: time.Now().Add(-time.Minute),
		}},
		{"wrong audience", testidp.TokenOpts{
			Subject: "s", Email: "a@acme.test", Audience: "some-other-service",
		}},
		{"wrong issuer", testidp.TokenOpts{
			Subject: "s", Email: "a@acme.test", Audience: "codna-mcp",
			Issuer: "https://evil.example.com",
		}},
		{"no subject", testidp.TokenOpts{
			Email: "a@acme.test", Audience: "codna-mcp",
		}},
	}
	for _, c := range rejected {
		t.Run(c.name+" is rejected", func(t *testing.T) {
			_, err := svc.ResolveBearer(ctx(), idp.Mint(t, c.opts))
			if !errors.Is(err, auth.ErrUnauthenticated) {
				t.Errorf("got %v, want unauthenticated", err)
			}
		})
	}

	t.Run("a token signed by an unpublished key is rejected", func(t *testing.T) {
		other, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			t.Fatal(err)
		}
		token := idp.Mint(t, testidp.TokenOpts{
			Subject: "s", Email: "a@acme.test", Audience: "codna-mcp", SignWith: other,
		})
		if _, err := svc.ResolveBearer(ctx(), token); !errors.Is(err, auth.ErrUnauthenticated) {
			t.Errorf("got %v, want unauthenticated", err)
		}
	})

	t.Run("garbage is rejected", func(t *testing.T) {
		for _, bad := range []string{"", "not.a.token", "Bearer something"} {
			if _, err := svc.ResolveBearer(ctx(), bad); err == nil {
				t.Errorf("%q was accepted", bad)
			}
		}
	})
}

func TestIdentityLinking(t *testing.T) {
	reset(t)
	idp := testidp.New(t)
	svc := newAuthService(t, idp, false)

	existing := person(t, svc, "dana@acme.test", "Dana", "a-long-enough-password")

	t.Run("an unknown subject links to an existing account by email", func(t *testing.T) {
		actor, err := svc.ResolveBearer(ctx(), idp.Mint(t, testidp.TokenOpts{
			Subject: "sub-dana", Email: "dana@acme.test", Audience: "codna-mcp",
		}))
		if err != nil {
			t.Fatalf("resolve: %v", err)
		}
		if actor.ID != existing.ID {
			t.Errorf("linked to a different user: %s vs %s", actor.ID, existing.ID)
		}
	})

	t.Run("the link is by subject, so an email change keeps the same account", func(t *testing.T) {
		// Dana marries and her IdP address changes. The subject is unchanged,
		// so she must remain the same CoDNA user with the same documents.
		actor, err := svc.ResolveBearer(ctx(), idp.Mint(t, testidp.TokenOpts{
			Subject: "sub-dana", Email: "dana.newname@acme.test", Audience: "codna-mcp",
		}))
		if err != nil {
			t.Fatalf("resolve: %v", err)
		}
		if actor.ID != existing.ID {
			t.Errorf("an email change created a new account: %s vs %s", actor.ID, existing.ID)
		}
	})

	// The case ADR 0012 exists to prevent.
	t.Run("a reassigned email does not inherit the previous holder's account", func(t *testing.T) {
		// Dana leaves. Months later a new hire is given dana@acme.test, and
		// the IdP issues them a different subject. They must NOT become Dana.
		actor, err := svc.ResolveBearer(ctx(), idp.Mint(t, testidp.TokenOpts{
			Subject: "sub-newhire", Email: "dana@acme.test", Audience: "codna-mcp",
		}))
		if err == nil && actor.ID == existing.ID {
			t.Fatal("a new hire inherited the previous holder's account and all their documents")
		}
		if err == nil {
			t.Fatalf("expected rejection, got actor %s", actor.ID)
		}
		if !errors.Is(err, auth.ErrUnauthenticated) {
			t.Errorf("got %v, want unauthenticated", err)
		}
	})

	t.Run("an unknown email is refused when auto-provisioning is off", func(t *testing.T) {
		_, err := svc.ResolveBearer(ctx(), idp.Mint(t, testidp.TokenOpts{
			Subject: "sub-stranger", Email: "stranger@acme.test", Audience: "codna-mcp",
		}))
		if !errors.Is(err, auth.ErrUnauthenticated) {
			t.Errorf("got %v, want unauthenticated", err)
		}
	})
}

// Auto-provisioning makes a person at their first sign-in to the web app,
// and nowhere else.
func TestAutoProvision(t *testing.T) {
	reset(t)
	idp := testidp.New(t)
	svc := newAuthService(t, idp, true)

	actor, err := webSignIn(t, svc, idp, "sub-new", "newcomer@acme.test", "Newcomer")
	if err != nil {
		t.Fatalf("sign in: %v", err)
	}
	if actor.Email != "newcomer@acme.test" || actor.Name != "Newcomer" {
		t.Errorf("actor = %+v", actor)
	}

	t.Run("provisioned people are people, never management", func(t *testing.T) {
		if actor.IsManagement() || actor.ID == domain.ManagementID {
			t.Errorf("actor = %+v; signing in must never become management", actor)
		}
	})

	t.Run("a token for the same subject, to an AI tool, is the same account", func(t *testing.T) {
		again, err := svc.ResolveBearer(ctx(), idp.Mint(t, testidp.TokenOpts{
			Subject: "sub-new", Email: "newcomer@acme.test", Audience: "codna-mcp",
		}))
		if err != nil {
			t.Fatal(err)
		}
		if again.ID != actor.ID {
			t.Errorf("a second login created a second account")
		}
	})

	t.Run("a deactivated user is refused", func(t *testing.T) {
		if _, err := st.Pool().Exec(ctx(),
			`UPDATE users SET is_active = false WHERE id = $1`, actor.ID); err != nil {
			t.Fatal(err)
		}
		_, err := svc.ResolveBearer(ctx(), idp.Mint(t, testidp.TokenOpts{
			Subject: "sub-new", Email: "newcomer@acme.test", Audience: "codna-mcp",
		}))
		if !errors.Is(err, auth.ErrUnauthenticated) {
			t.Errorf("got %v, want unauthenticated -- offboarding must take effect", err)
		}
	})
}

// With domains named, a first sign-in creates someone only at one of them:
// the provider may sign in people the organisation never meant to let in
// (a contractor, a personal account), and those still need an invitation.
func TestAutoProvisionOnlyAtTheNamedDomains(t *testing.T) {
	reset(t)
	idp := testidp.New(t)
	svc := auth.New(st, auth.WithOIDC(auth.NewOIDCVerifier(auth.OIDCConfig{
		Issuer: idp.Issuer(), Audience: "codna-mcp", AutoProvision: true,
		AutoProvisionDomains: []string{"acme.test", "acme-labs.test"},
	})))
	signIn := func(subject, email string) (domain.Actor, error) {
		return webSignIn(t, svc, idp, subject, email, "Someone")
	}

	for _, email := range []string{"newcomer@acme.test", "lab@acme-labs.test", "Shouting@ACME.test"} {
		if _, err := signIn("sub-"+email, email); err != nil {
			t.Errorf("%s, at a named domain: %v", email, err)
		}
	}
	for _, email := range []string{"stranger@elsewhere.test", "sub@eng.acme.test", "trick@acme.test.evil.test"} {
		_, err := signIn("sub-"+email, email)
		if !errors.Is(err, auth.ErrNoAccount) || !errors.Is(err, auth.ErrUnauthenticated) {
			t.Errorf("%s, at another domain: got %v, want no account", email, err)
		}
	}

	t.Run("someone with an account elsewhere is still linked", func(t *testing.T) {
		existing := person(t, svc, "guest@elsewhere.test", "Guest", "a-long-enough-password")
		actor, err := signIn("sub-guest", "guest@elsewhere.test")
		if err != nil || actor.ID != existing.ID {
			t.Fatalf("got %+v, %v; an invited person at another domain must still get in", actor, err)
		}
	})

	t.Run("without auto-provisioning the domains create nobody", func(t *testing.T) {
		off := auth.New(st, auth.WithOIDC(auth.NewOIDCVerifier(auth.OIDCConfig{
			Issuer: idp.Issuer(), Audience: "codna-mcp", AutoProvisionDomains: []string{"acme.test"},
		})))
		_, err := webSignIn(t, off, idp, "sub-off", "another@acme.test", "")
		if !errors.Is(err, auth.ErrNoAccount) {
			t.Errorf("got %v, want no account", err)
		}
	})
}

// A token for the API or /mcp is not proof that a person signed in. Where AI
// tools register themselves at the provider, anyone can register a client
// whose own service account is given such a token, with an address the client
// had a say in: so a token makes nobody, whatever auto-provisioning allows,
// and is not told whom it would make.
func TestABearerTokenMakesNobody(t *testing.T) {
	reset(t)
	idp := testidp.New(t)
	for _, domains := range [][]string{nil, {"acme.test"}} {
		svc := auth.New(st, auth.WithOIDC(auth.NewOIDCVerifier(auth.OIDCConfig{
			Issuer: idp.Issuer(), Audience: "codna-mcp", AutoProvision: true, AutoProvisionDomains: domains,
		})))
		_, err := svc.ResolveBearer(ctx(), idp.Mint(t, testidp.TokenOpts{
			Subject: "svc-account", Email: "service-account-eve@acme.test", Audience: "codna-mcp",
		}))
		if !errors.Is(err, auth.ErrNoAccount) || !errors.Is(err, auth.ErrUnauthenticated) {
			t.Fatalf("domains %v: got %v, want no account", domains, err)
		}
		if strings.Contains(err.Error(), "acme.test,") || strings.Contains(err.Error(), "only at") {
			t.Errorf("the refusal says whom auto-provisioning takes: %v", err)
		}
		if _, err := st.GetUserByEmail(ctx(), "service-account-eve@acme.test"); err == nil {
			t.Fatal("a bearer token made a person")
		}
	}
}

// Where people sign in to the web app through the provider, that sign-in is
// the one place an account is first linked to its identity there. A token
// whose subject is not linked yet is refused, and says what to do; after the
// person has signed in once, it is theirs.
func TestWithWebSignInABearerTokenLinksNobody(t *testing.T) {
	reset(t)
	idp := testidp.New(t)
	svc := auth.New(st, auth.WithOIDC(auth.NewOIDCVerifier(auth.OIDCConfig{
		Issuer: idp.Issuer(), Audience: "codna-mcp", AutoProvision: true, WebSignIn: true,
	})))
	dana := person(t, svc, "dana@acme.test", "Dana", "a-long-enough-password")
	token := func(subject, email string) string {
		return idp.Mint(t, testidp.TokenOpts{Subject: subject, Email: email, Audience: "codna-mcp"})
	}

	// Her address, verified, on a token whose subject nobody here has seen:
	// before the fix this was linked to her account.
	_, err := svc.ResolveBearer(ctx(), token("sub-someone", "dana@acme.test"))
	if !errors.Is(err, auth.ErrNotLinked) || !errors.Is(err, auth.ErrUnauthenticated) {
		t.Fatalf("an unlinked token: got %v, want not linked", err)
	}
	if !strings.Contains(err.Error(), "Sign in to CoDNA in a browser once") {
		t.Errorf("the refusal does not say what to do: %v", err)
	}
	if _, err := svc.ResolveBearer(ctx(), token("sub-new", "newcomer@acme.test")); !errors.Is(err, auth.ErrNotLinked) {
		t.Errorf("a newcomer's token: got %v, want not linked", err)
	}
	if _, err := st.GetUserByEmail(ctx(), "newcomer@acme.test"); err == nil {
		t.Fatal("a bearer token made a person")
	}

	// She signs in to the web app once; then her AI tool's token is hers.
	signed, err := webSignIn(t, svc, idp, "sub-dana", "dana@acme.test", "Dana")
	if err != nil || signed.ID != dana.ID {
		t.Fatalf("web sign-in: %+v, %v", signed, err)
	}
	actor, err := svc.ResolveBearer(ctx(), token("sub-dana", "dana@acme.test"))
	if err != nil || actor.ID != dana.ID {
		t.Fatalf("her token after signing in: %+v, %v", actor, err)
	}
	// And the other subject with her address is still nobody.
	if _, err := svc.ResolveBearer(ctx(), token("sub-someone", "dana@acme.test")); !errors.Is(err, auth.ErrNotLinked) {
		t.Errorf("another subject with her address: got %v, want not linked", err)
	}
}

// An address the provider has not verified is only what someone typed into
// it. Linking a first sign-in by one would let anybody who can make an account
// at the provider claim whichever account here has that address -- so it
// links to nothing, and creates nothing.
func TestAnUnverifiedAddressLinksToNoAccount(t *testing.T) {
	reset(t)
	idp := testidp.New(t)
	existing := person(t, newAuthService(t, idp, true), "dana@acme.test", "Dana", "a-long-enough-password")

	for _, autoProvision := range []bool{false, true} {
		svc := newAuthService(t, idp, autoProvision)
		for _, email := range []string{"dana@acme.test", "nobody-yet@acme.test"} {
			_, err := svc.ResolveBearer(ctx(), idp.Mint(t, testidp.TokenOpts{
				Subject: "sub-unverified-" + email, Email: email, Audience: "codna-mcp", EmailUnverified: true,
			}))
			if !errors.Is(err, auth.ErrUnauthenticated) {
				t.Errorf("auto-provision %v, %s unverified: got %v, want unauthenticated", autoProvision, email, err)
			}
		}
	}

	t.Run("verified, the same address links", func(t *testing.T) {
		actor, err := newAuthService(t, idp, false).ResolveBearer(ctx(), idp.Mint(t, testidp.TokenOpts{
			Subject: "sub-dana-verified", Email: "dana@acme.test", Audience: "codna-mcp",
		}))
		if err != nil || actor.ID != existing.ID {
			t.Fatalf("got %+v, %v", actor, err)
		}
	})

	t.Run("a provider that never says can be trusted by choice", func(t *testing.T) {
		svc := auth.New(st, auth.WithOIDC(auth.NewOIDCVerifier(auth.OIDCConfig{
			Issuer: idp.Issuer(), Audience: "codna-mcp", TrustUnverifiedEmail: true,
		})))
		person(t, svc, "sam@acme.test", "Sam", "a-long-enough-password")
		if _, err := svc.ResolveBearer(ctx(), idp.Mint(t, testidp.TokenOpts{
			Subject: "sub-sam", Email: "sam@acme.test", Audience: "codna-mcp", EmailUnverified: true,
		})); err != nil {
			t.Errorf("with TrustUnverifiedEmail: %v", err)
		}
	})

	t.Run("an identity already linked is not asked again", func(t *testing.T) {
		// Linking is the only moment the address matters; after it, the
		// subject is the key, whatever the provider says of the address.
		if _, err := newAuthService(t, idp, false).ResolveBearer(ctx(), idp.Mint(t, testidp.TokenOpts{
			Subject: "sub-dana-verified", Email: "dana@acme.test", Audience: "codna-mcp", EmailUnverified: true,
		})); err != nil {
			t.Errorf("a linked identity was refused: %v", err)
		}
	})
}

func TestNoIdPConfigured(t *testing.T) {
	reset(t)
	svc := auth.New(st) // no OIDC
	_, err := svc.ResolveBearer(ctx(), "anything")
	if !errors.Is(err, auth.ErrOIDCNotConfigured) {
		t.Errorf("got %v, want ErrOIDCNotConfigured", err)
	}
}

func TestSignInWithIDTokenWantsTheWebClientAndTheNonce(t *testing.T) {
	reset(t)
	idp := testidp.New(t)
	svc := newAuthService(t, idp, true)

	web := idp.Mint(t, testidp.TokenOpts{
		Subject: "sub-web", Email: "ines@acme.test", Audience: "codna-web", Nonce: "n-1",
	})
	if _, err := svc.SignInWithIDToken(ctx(), web, "codna-web", "n-1"); err != nil {
		t.Fatalf("a web ID token with its nonce: %v", err)
	}

	// The same token presented with another nonce, or none, is a replay.
	for _, nonce := range []string{"n-2", ""} {
		if _, err := svc.SignInWithIDToken(ctx(), web, "codna-web", nonce); !errors.Is(err, auth.ErrUnauthenticated) {
			t.Errorf("nonce %q: err = %v", nonce, err)
		}
	}

	// A token minted for MCP clients must not sign anyone in to the web UI,
	// and a web ID token is no bearer token for /mcp.
	mcp := idp.Mint(t, testidp.TokenOpts{
		Subject: "sub-web", Email: "ines@acme.test", Audience: "codna-mcp", Nonce: "n-1",
	})
	if _, err := svc.SignInWithIDToken(ctx(), mcp, "codna-web", "n-1"); !errors.Is(err, auth.ErrUnauthenticated) {
		t.Errorf("an MCP-audience token signed in to the web: %v", err)
	}
	if _, err := svc.ResolveBearer(ctx(), web); !errors.Is(err, auth.ErrUnauthenticated) {
		t.Errorf("a web ID token was accepted as an MCP bearer token: %v", err)
	}
}

func TestSignInReasonsStillCountAsUnauthenticated(t *testing.T) {
	reset(t)
	idp := testidp.New(t)
	svc := newAuthService(t, idp, false)

	token := idp.Mint(t, testidp.TokenOpts{Subject: "nobody", Email: "nobody@acme.test", Audience: "codna-mcp"})
	_, err := svc.ResolveBearer(ctx(), token)
	if !errors.Is(err, auth.ErrNoAccount) || !errors.Is(err, auth.ErrUnauthenticated) {
		t.Errorf("no account: err = %v; want both ErrNoAccount and ErrUnauthenticated", err)
	}
}

// Finding the provider's endpoints is done once for every caller, and a
// failure holds it back for all of them for a while. A caller that goes away
// while it is under way does not cut it short, so it cannot leave sign-in
// unavailable for everyone else.
func TestDiscoveryOutlivesTheCallerThatStartedIt(t *testing.T) {
	idp := testidp.New(t)
	v := auth.NewOIDCVerifier(auth.OIDCConfig{Issuer: idp.Issuer(), Audience: "codna-mcp"})
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := v.Endpoint(gone); err != nil {
		t.Errorf("discovery for a caller that went away: %v", err)
	}
	if _, err := v.Endpoint(context.Background()); err != nil {
		t.Errorf("discovery for the next caller: %v", err)
	}
}
