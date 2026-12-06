package auth_test

import (
	"errors"
	"testing"

	"github.com/Co-DNA/codna/internal/auth"
	"github.com/Co-DNA/codna/internal/domain"
)

// tokenActor is management acting through a real token, as a console does.
func tokenActor(t *testing.T, svc *auth.Service) domain.Actor {
	t.Helper()
	_, secret, err := svc.IssueToken(ctx(), management, "console", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	a, err := svc.ResolveToken(ctx(), secret)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// Only management adds people. A person, the first one included, does not.
func TestOnlyManagementAddsPeople(t *testing.T) {
	reset(t)
	svc := auth.New(st)
	token := tokenActor(t, svc)
	dana := person(t, svc, "dana@codna.test", "Dana", "a-sufficiently-long-password")

	if _, err := svc.CreatePerson(ctx(), dana, "sam@codna.test", "Sam", ""); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("a person added someone: %v", err)
	}
	if _, err := svc.CreatePerson(ctx(), token, "sam@codna.test", "Sam", ""); err != nil {
		t.Errorf("management could not add someone: %v", err)
	}
	// Nothing creates a second management, or a person without an address.
	for _, email := range []string{"", "no-at-sign", "@codna.test", "sam@"} {
		if _, err := svc.CreatePerson(ctx(), token, email, "X", ""); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("email %q: %v", email, err)
		}
	}
}

// With single sign-on on the web, a token never chooses a password: one it
// chose would be a way to sign in as that person. The command line may.
func TestNoPasswordsFromATokenWithSingleSignOn(t *testing.T) {
	reset(t)
	sso := auth.New(st, auth.WithWebSSO(true))
	token := tokenActor(t, sso)

	if _, err := sso.CreatePerson(ctx(), token, "sam@codna.test", "Sam", "a-sufficiently-long-password"); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("a token created a password account on an SSO instance: %v", err)
	}
	sam, err := sso.CreatePerson(ctx(), token, "sam@codna.test", "Sam", "")
	if err != nil {
		t.Fatalf("an SSO-only person: %v", err)
	}
	if err := sso.SetPersonPassword(ctx(), token, sam.ID, "a-sufficiently-long-password"); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("a token set a password on an SSO instance: %v", err)
	}
	if err := sso.SetPersonPassword(ctx(), management, sam.ID, "a-sufficiently-long-password"); err != nil {
		t.Errorf("the command line could not set a password: %v", err)
	}
}

// Without single sign-on a token may reset a password -- but never give one to
// an account that has none, and never quietly.
func TestAPasswordResetSignsThePersonOutAndTellsThem(t *testing.T) {
	reset(t)
	svc := auth.New(st)
	token := tokenActor(t, svc)
	dana := person(t, svc, "dana@codna.test", "Dana", "original-password-1")
	sso := person(t, svc, "sso@codna.test", "SSO", "")

	if _, _, err := svc.CreateSession(ctx(), dana.ID, "laptop"); err != nil {
		t.Fatal(err)
	}
	if err := svc.SetPersonPassword(ctx(), dana, dana.ID, "a-new-password-12"); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("a person reset a password through management's door: %v", err)
	}
	if err := svc.SetPersonPassword(ctx(), token, sso.ID, "a-new-password-12"); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("a token gave an SSO-only account a password: %v", err)
	}
	if err := svc.SetPersonPassword(ctx(), token, domain.ManagementID, "a-new-password-12"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("management's own row took a password: %v", err)
	}

	if err := svc.SetPersonPassword(ctx(), token, dana.ID, "a-new-password-12"); err != nil {
		t.Fatalf("reset: %v", err)
	}
	if _, err := svc.Login(ctx(), "dana@codna.test", "a-new-password-12"); err != nil {
		t.Errorf("the new password does not work: %v", err)
	}
	var sessions, told, audited int
	q := func(sql string, dst *int) {
		t.Helper()
		if err := st.Pool().QueryRow(ctx(), sql, dana.ID).Scan(dst); err != nil {
			t.Fatal(err)
		}
	}
	q(`SELECT count(*) FROM sessions WHERE user_id = $1`, &sessions)
	q(`SELECT count(*) FROM notifications WHERE recipient_id = $1 AND type = 'account.password_reset'`, &told)
	q(`SELECT count(*) FROM management_audit WHERE target_user_id = $1 AND action = 'user.password_set'`, &audited)
	if sessions != 0 || told != 1 || audited != 1 {
		t.Errorf("sessions=%d notifications=%d audit=%d; want signed out, told once, recorded once",
			sessions, told, audited)
	}
}

// Management is never someone to act as, and never someone signing in.
func TestManagementIsNeverAPerson(t *testing.T) {
	reset(t)
	svc := auth.New(st)
	if _, err := svc.ActorByID(ctx(), domain.ManagementID); err == nil {
		t.Error("ActorByID returned management")
	}
	if _, err := svc.ActorByEmail(ctx(), "", domain.AuthCLI); err == nil {
		t.Error("ActorByEmail found management by its empty address")
	}
	if _, err := svc.Login(ctx(), "", "anything-at-all-here"); !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Errorf("signing in as management: %v", err)
	}
}
