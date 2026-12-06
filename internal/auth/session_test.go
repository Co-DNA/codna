package auth_test

import (
	"errors"
	"testing"
	"time"

	"github.com/Co-DNA/codna/internal/auth"
	"github.com/Co-DNA/codna/internal/domain"
)

func TestLoginAndSessions(t *testing.T) {
	reset(t)
	svc := auth.New(st)

	const password = "a-sufficiently-long-password"
	created := person(t, svc, "dana@acme.test", "Dana", password)

	t.Run("login returns the actor", func(t *testing.T) {
		actor, err := svc.Login(ctx(), "dana@acme.test", password)
		if err != nil {
			t.Fatalf("login: %v", err)
		}
		if actor.ID != created.ID || actor.Via != domain.AuthSession {
			t.Errorf("actor = %+v", actor)
		}
	})

	t.Run("email matching is case-insensitive", func(t *testing.T) {
		if _, err := svc.Login(ctx(), "DANA@ACME.TEST", password); err != nil {
			t.Errorf("login with different case: %v", err)
		}
	})

	t.Run("a wrong password is rejected", func(t *testing.T) {
		if _, err := svc.Login(ctx(), "dana@acme.test", "wrong-password-here"); !errors.Is(err, auth.ErrInvalidCredentials) {
			t.Errorf("got %v, want invalid credentials", err)
		}
	})

	t.Run("an unknown email gives the same error as a wrong password", func(t *testing.T) {
		// Distinguishable errors would answer "does this person have an
		// account here?", which for a company knowledge base is itself
		// information worth having.
		_, unknown := svc.Login(ctx(), "nobody@acme.test", password)
		_, wrong := svc.Login(ctx(), "dana@acme.test", "wrong-password-here")
		if !errors.Is(unknown, auth.ErrInvalidCredentials) || !errors.Is(wrong, auth.ErrInvalidCredentials) {
			t.Errorf("unknown=%v wrong=%v; both should be invalid credentials", unknown, wrong)
		}
	})

	var token string
	t.Run("a session resolves back to the same actor", func(t *testing.T) {
		var (
			expires time.Time
			err     error
		)
		token, expires, err = svc.CreateSession(ctx(), created.ID, "test-agent/1.0")
		if err != nil {
			t.Fatalf("create session: %v", err)
		}
		if token == "" || !expires.After(time.Now()) {
			t.Fatalf("token=%q expires=%v", token, expires)
		}

		actor, err := svc.ResolveSession(ctx(), token)
		if err != nil {
			t.Fatalf("resolve: %v", err)
		}
		if actor.ID != created.ID {
			t.Errorf("resolved to %s, want %s", actor.ID, created.ID)
		}
	})

	t.Run("the raw token is never stored", func(t *testing.T) {
		var count int
		if err := st.Pool().QueryRow(ctx(),
			`SELECT count(*) FROM sessions WHERE id = $1`, token).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 0 {
			t.Error("the session token itself is in the database; a dump would hand over live sessions")
		}
	})

	t.Run("revoking ends the session", func(t *testing.T) {
		if err := svc.RevokeSession(ctx(), token); err != nil {
			t.Fatalf("revoke: %v", err)
		}
		if _, err := svc.ResolveSession(ctx(), token); !errors.Is(err, auth.ErrUnauthenticated) {
			t.Errorf("got %v, want unauthenticated", err)
		}
	})

	t.Run("forged and absent tokens are both unauthenticated", func(t *testing.T) {
		for _, bad := range []string{"", "not-a-real-token", token} {
			if _, err := svc.ResolveSession(ctx(), bad); !errors.Is(err, auth.ErrUnauthenticated) {
				t.Errorf("%q: got %v, want unauthenticated", bad, err)
			}
		}
	})
}

// Changing a password must log the user out everywhere, or it does not lock
// out whoever prompted the change.
func TestPasswordChangeRevokesSessions(t *testing.T) {
	reset(t)
	svc := auth.New(st)

	actor := person(t, svc, "dana@acme.test", "Dana", "original-password-1")
	a, _, err := svc.CreateSession(ctx(), actor.ID, "laptop")
	if err != nil {
		t.Fatal(err)
	}
	b, _, err := svc.CreateSession(ctx(), actor.ID, "phone")
	if err != nil {
		t.Fatal(err)
	}

	if err := svc.SetPassword(ctx(), actor.ID, "a-brand-new-password"); err != nil {
		t.Fatalf("set password: %v", err)
	}

	for name, token := range map[string]string{"laptop": a, "phone": b} {
		if _, err := svc.ResolveSession(ctx(), token); !errors.Is(err, auth.ErrUnauthenticated) {
			t.Errorf("%s session survived a password change", name)
		}
	}

	if _, err := svc.Login(ctx(), "dana@acme.test", "a-brand-new-password"); err != nil {
		t.Errorf("new password does not work: %v", err)
	}
	if _, err := svc.Login(ctx(), "dana@acme.test", "original-password-1"); err == nil {
		t.Error("the old password still works")
	}
}

func TestSSOOnlyAccountsCannotPasswordLogin(t *testing.T) {
	reset(t)
	svc := auth.New(st)

	// An account with no password, as auto-provisioning creates.
	actor := person(t, svc, "sso@acme.test", "SSO User", "")
	if actor.ID == (domain.Actor{}).ID {
		t.Fatal("no user created")
	}

	// Any password must fail, with the same error as a wrong one so this does
	// not become a way to enumerate which accounts use SSO.
	if _, err := svc.Login(ctx(), "sso@acme.test", "anything-at-all-here"); !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Errorf("got %v, want invalid credentials", err)
	}
}

// CODNA_SESSION_TTL is how long a web sign-in lasts: an instance whose people
// leave by losing their account at the provider shortens it, so a session
// made before they left runs out soon after.
func TestASessionLastsAsLongAsConfigured(t *testing.T) {
	reset(t)
	short := auth.New(st, auth.WithSessionTTL(12*time.Hour))
	dana := person(t, short, "dana@acme.test", "Dana", "a-sufficiently-long-password")

	before := time.Now()
	token, expires, err := short.CreateSession(ctx(), dana.ID, "test-agent/1.0")
	if err != nil {
		t.Fatal(err)
	}
	if got := expires.Sub(before); got < 12*time.Hour-time.Minute || got > 12*time.Hour+time.Minute {
		t.Errorf("the session lasts %s, want 12h", got)
	}
	if _, err := short.ResolveSession(ctx(), token); err != nil {
		t.Errorf("a fresh session: %v", err)
	}

	_, expires, err = auth.New(st).CreateSession(ctx(), dana.ID, "test-agent/1.0")
	if err != nil {
		t.Fatal(err)
	}
	if got := expires.Sub(before); got < auth.DefaultSessionTTL-time.Minute {
		t.Errorf("unset, a session lasts %s, want %s", got, auth.DefaultSessionTTL)
	}
}

// Shortening CODNA_SESSION_TTL, as an instance does when its company provider
// takes over sign-in, ends the sessions made under the longer one too: a
// session stamped to last two weeks must not outlive the new limit.
func TestAShorterSessionTTLEndsOlderSessions(t *testing.T) {
	reset(t)
	long := auth.New(st)
	dana := person(t, long, "dana@acme.test", "Dana", "a-sufficiently-long-password")

	session := func(agent string, age time.Duration) string {
		t.Helper()
		token, _, err := long.CreateSession(ctx(), dana.ID, agent)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.Pool().Exec(ctx(),
			`UPDATE sessions SET created_at = now() - make_interval(secs => $1) WHERE user_agent = $2`,
			age.Seconds(), agent); err != nil {
			t.Fatal(err)
		}
		return token
	}
	older := session("signed in yesterday", 13*time.Hour)
	recent := session("signed in this morning", 11*time.Hour)

	short := auth.New(st, auth.WithSessionTTL(12*time.Hour))
	if _, err := short.ResolveSession(ctx(), older); !errors.Is(err, auth.ErrUnauthenticated) {
		t.Errorf("a two-week session made 13h ago, under a 12h TTL: got %v, want unauthenticated", err)
	}
	if _, err := short.ResolveSession(ctx(), recent); err != nil {
		t.Errorf("a session made 11h ago, under a 12h TTL: %v", err)
	}
	// It is the TTL that ends it, not anything done to the session.
	if _, err := long.ResolveSession(ctx(), older); err != nil {
		t.Errorf("the same session under the two-week TTL: %v", err)
	}

	// Lengthening the TTL again does not lengthen a session made under the
	// shorter one: expires_at still holds it.
	stamped, _, err := auth.New(st, auth.WithSessionTTL(12*time.Hour),
		auth.WithClock(func() time.Time { return time.Now().Add(-13 * time.Hour) }),
	).CreateSession(ctx(), dana.ID, "signed in under 12h")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := long.ResolveSession(ctx(), stamped); !errors.Is(err, auth.ErrUnauthenticated) {
		t.Errorf("a 12h session from 13h ago, under a two-week TTL: got %v, want unauthenticated", err)
	}
}
