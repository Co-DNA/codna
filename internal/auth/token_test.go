package auth_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/auth"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// management is the principal tokens are issued by and act as, here through
// the command line.
var management = domain.Management(domain.AuthCLI, uuid.Nil)

// person adds someone the way management does and returns them as they would
// sign in.
func person(t *testing.T, svc *auth.Service, email, name, password string) domain.Actor {
	t.Helper()
	u, err := svc.CreatePerson(ctx(), management, email, name, password)
	if err != nil {
		t.Fatalf("create %s: %v", email, err)
	}
	a, err := svc.ActorByID(ctx(), u.ID)
	if err != nil {
		t.Fatalf("load %s: %v", email, err)
	}
	return a
}

// A token acts as management -- never as a person, whoever was signed in to
// the console that asked for it.
func TestATokenActsAsManagement(t *testing.T) {
	reset(t)
	svc := auth.New(st)

	token, secret, err := svc.IssueToken(ctx(), management, "console", "", 0)
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	if !strings.HasPrefix(secret, auth.ServiceTokenPrefix) {
		t.Errorf("secret %q lacks the prefix the bearer path routes on", secret)
	}
	if !strings.HasPrefix(secret, token.Prefix) || len(token.Prefix) >= len(secret)/2 {
		t.Errorf("prefix %q should identify the token without revealing it", token.Prefix)
	}
	if token.Scope != auth.TokenScopeManage || token.Owner != "management" {
		t.Errorf("token = %+v, want a manage token owned by management", token)
	}

	actor, err := svc.ResolveToken(ctx(), secret)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if !actor.IsManagement() || actor.ID != domain.ManagementID || actor.TokenID != token.ID {
		t.Errorf("token resolved to %+v, want management acting through it", actor)
	}
	if actor.Via != domain.AuthToken {
		t.Errorf("via = %q", actor.Via)
	}
	if len(actor.AclKeys()) != 0 {
		t.Errorf("a token carries acl keys %v; it must reach no content", actor.AclKeys())
	}

	// Recorded as used, so a list can show which tokens are live.
	list, err := svc.ListTokens(ctx(), management)
	if err != nil || len(list) != 1 {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if list[0].LastUsedAt == nil {
		t.Error("last_used_at was not recorded on use")
	}
}

// Every way a token stops being valid must end in the same refusal.
func TestTokensStopWorking(t *testing.T) {
	t.Run("when revoked", func(t *testing.T) {
		reset(t)
		svc := auth.New(st)
		token, secret, _ := svc.IssueToken(ctx(), management, "x", "", 0)

		if err := svc.RevokeToken(ctx(), management, token.ID); err != nil {
			t.Fatalf("revoke: %v", err)
		}
		if _, err := svc.ResolveToken(ctx(), secret); !errors.Is(err, auth.ErrUnauthenticated) {
			t.Errorf("a revoked token resolved: %v", err)
		}
		// Revoking again reports not-found: the outcome wanted is the one held.
		if err := svc.RevokeToken(ctx(), management, token.ID); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("second revoke: %v", err)
		}
		if list, _ := svc.ListTokens(ctx(), management); len(list) != 0 {
			t.Errorf("a revoked token is still listed: %+v", list)
		}
	})

	t.Run("when expired", func(t *testing.T) {
		reset(t)
		now := time.Date(2026, 9, 24, 12, 0, 0, 0, time.UTC)
		svc := auth.New(st, auth.WithClock(func() time.Time { return now }))
		_, secret, _ := svc.IssueToken(ctx(), management, "x", "", time.Hour)

		if _, err := svc.ResolveToken(ctx(), secret); err != nil {
			t.Fatalf("a fresh token was refused: %v", err)
		}
		now = now.Add(2 * time.Hour)
		if _, err := svc.ResolveToken(ctx(), secret); !errors.Is(err, auth.ErrUnauthenticated) {
			t.Errorf("an expired token resolved: %v", err)
		}
	})

	// A token issued by an admin before there was management acted as that
	// admin, who could read everything. The migration revokes them; one put
	// back by hand is still refused, by its owner.
	t.Run("when an admin issued it", func(t *testing.T) {
		reset(t)
		svc := auth.New(st)
		former := person(t, svc, "admin@codna.test", "Admin", "a-sufficiently-long-password")
		_, secret, _ := svc.IssueToken(ctx(), management, "x", "", 0)
		if _, err := st.Pool().Exec(ctx(),
			`UPDATE service_tokens SET user_id = $1`, former.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.ResolveToken(ctx(), secret); !errors.Is(err, auth.ErrUnauthenticated) {
			t.Errorf("a person's token resolved: %v", err)
		}
	})

	t.Run("when management is deactivated", func(t *testing.T) {
		reset(t)
		svc := auth.New(st)
		_, secret, _ := svc.IssueToken(ctx(), management, "x", "", 0)
		if _, err := st.SetUserActive(ctx(), sqlcgen.SetUserActiveParams{ID: domain.ManagementID, IsActive: false}); err != nil {
			t.Fatalf("deactivate: %v", err)
		}
		if _, err := svc.ResolveToken(ctx(), secret); !errors.Is(err, auth.ErrUnauthenticated) {
			t.Errorf("a token resolved for a deactivated principal: %v", err)
		}
	})

	t.Run("when forged", func(t *testing.T) {
		reset(t)
		svc := auth.New(st)
		for _, raw := range []string{
			"",
			"codna_",
			"codna_" + strings.Repeat("0", 40),
			"not-a-token",
		} {
			if _, err := svc.ResolveToken(ctx(), raw); !errors.Is(err, auth.ErrUnauthenticated) {
				t.Errorf("%q: err = %v, want ErrUnauthenticated", raw, err)
			}
		}
	})
}

// No person issues, lists or revokes tokens: not the first person, not anyone.
func TestOnlyManagementHandlesTokens(t *testing.T) {
	reset(t)
	svc := auth.New(st)
	dana := person(t, svc, "dana@codna.test", "Dana", "a-sufficiently-long-password")
	token, _, err := svc.IssueToken(ctx(), management, "console", "", 0)
	if err != nil {
		t.Fatal(err)
	}

	if _, _, err := svc.IssueToken(ctx(), dana, "x", "", 0); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("a person issued a token: %v", err)
	}
	if _, err := svc.ListTokens(ctx(), dana); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("a person listed tokens: %v", err)
	}
	if err := svc.RevokeToken(ctx(), dana, token.ID); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("a person revoked a token: %v", err)
	}
}

func TestTokenIssuanceValidatesItsInput(t *testing.T) {
	reset(t)
	svc := auth.New(st)

	if _, _, err := svc.IssueToken(ctx(), management, "   ", "", 0); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("nameless token: %v", err)
	}
	// There is one scope. Admin and read went with the admin role.
	for _, scope := range []string{"admin", "read", "root"} {
		if _, _, err := svc.IssueToken(ctx(), management, "x", scope, 0); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("scope %q: %v", scope, err)
		}
	}
	if _, _, err := svc.IssueToken(ctx(), management, "x", auth.TokenScopeManage, 0); err != nil {
		t.Errorf("scope manage: %v", err)
	}
}

// Issuing and revoking are recorded, against the token that did it.
func TestTokenChangesAreAudited(t *testing.T) {
	reset(t)
	svc := auth.New(st)
	_, secret, err := svc.IssueToken(ctx(), management, "console", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	console, err := svc.ResolveToken(ctx(), secret)
	if err != nil {
		t.Fatal(err)
	}
	peer, _, err := svc.IssueToken(ctx(), console, "peer", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.RevokeToken(ctx(), console, peer.ID); err != nil {
		t.Fatal(err)
	}

	rows, err := st.Pool().Query(ctx(),
		`SELECT action, via, coalesce(token_id::text, '') FROM management_audit ORDER BY created_at`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var action, via, tokenID string
		if err := rows.Scan(&action, &via, &tokenID); err != nil {
			t.Fatal(err)
		}
		got = append(got, action+" via "+via+" "+map[bool]string{true: "with its token", false: ""}[tokenID == console.TokenID.String()])
	}
	want := []string{
		"token.create via cli ",
		"token.create via token with its token",
		"token.revoke via token with its token",
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("audit = %q, want %q", got, want)
	}
}
