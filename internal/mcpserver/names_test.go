package mcpserver_test

import (
	"context"
	"testing"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
	"github.com/Co-DNA/codna/internal/testidp"
)

// Someone added by address alone is named by it until their identity
// provider says otherwise; a name somebody chose is kept.
func TestANameComesFromTheIdentityProvider(t *testing.T) {
	h := setup(t)
	ctx := context.Background()
	if _, err := st.CreateUser(ctx, sqlcgen.CreateUserParams{
		ID: domain.NewID(), Email: "t@acme.test", Name: "t@acme.test",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateUser(ctx, sqlcgen.CreateUserParams{
		ID: domain.NewID(), Email: "j@acme.test", Name: "Jo",
	}); err != nil {
		t.Fatal(err)
	}

	whoami := func(subject, email, name string) string {
		session := h.connectWithToken(t, h.idp.Mint(t, testidp.TokenOpts{
			Subject: subject, Email: email, Name: name, Audience: "codna-mcp",
		}))
		var who struct {
			Name string `json:"name"`
		}
		structured(t, session, "whoami", map[string]any{}, &who)
		return who.Name
	}

	if got := whoami("sub-t", "t@acme.test", "Taylor Reed"); got != "Taylor Reed" {
		t.Errorf("a placeholder name stayed %q", got)
	}
	if got := whoami("sub-j", "j@acme.test", "Jo Something Else"); got != "Jo" {
		t.Errorf("a chosen name became %q", got)
	}

	// Dex sends the username hosting gave it, the part of the address
	// before its @. That is not a name, and a real one replaces it.
	if _, err := st.CreateUser(ctx, sqlcgen.CreateUserParams{
		ID: domain.NewID(), Email: "k@acme.test", Name: "k@acme.test",
	}); err != nil {
		t.Fatal(err)
	}
	if got := whoami("sub-k", "k@acme.test", "k"); got != "k@acme.test" {
		t.Errorf("a Dex username became the name %q", got)
	}
	if _, err := st.Pool().Exec(ctx, `UPDATE users SET name = 'k' WHERE email = 'k@acme.test'`); err != nil {
		t.Fatal(err)
	}
	if got := whoami("sub-k", "k@acme.test", "Kit"); got != "Kit" {
		t.Errorf("a name taken from a username was not replaced by a real one: %q", got)
	}
}
