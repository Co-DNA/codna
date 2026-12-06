package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/audit"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

var (
	// ErrUnauthenticated means no usable credential was presented. It is
	// deliberately indistinguishable between "absent", "expired", "forged" and
	// "belongs to a deactivated user".
	ErrUnauthenticated = errors.New("unauthenticated")
	// ErrOIDCNotConfigured means MCP authentication is unavailable because no
	// identity provider was configured. See docs/adr/0012.
	ErrOIDCNotConfigured = errors.New("no identity provider configured")
	// ErrNoAccount and ErrInactive refine ErrUnauthenticated for a sign-in
	// through the identity provider, so the web UI can tell a person why
	// instead of only that it failed. Both still match ErrUnauthenticated.
	ErrNoAccount = errors.New("no account")
	// ErrNotLinked refines ErrUnauthenticated for a bearer token whose
	// subject no account is linked to, where linking is the web sign-in's.
	ErrNotLinked = errors.New("not linked")
	ErrInactive  = errors.New("account deactivated")
)

type Service struct {
	store      *store.Store
	oidc       *OIDCVerifier
	sessionTTL time.Duration
	now        func() time.Time
	// webSSO is whether people sign in to the web UI through the identity
	// provider. On such an instance a manage token never sets a password: a
	// password it chose is a way to sign in as someone.
	webSSO bool
	// attempts slows down guessing at one account's password.
	attempts *attempts
}

type Option func(*Service)

// WithLoginLimit sets how many failed password sign-ins an account takes
// within window before it refuses more until they age out. Zero turns it off.
func WithLoginLimit(max int, window time.Duration) Option {
	return func(s *Service) { s.attempts = newAttempts(max, window) }
}

func WithSessionTTL(d time.Duration) Option { return func(s *Service) { s.sessionTTL = d } }
func WithClock(now func() time.Time) Option { return func(s *Service) { s.now = now } }
func WithOIDC(v *OIDCVerifier) Option       { return func(s *Service) { s.oidc = v } }
func WithWebSSO(enabled bool) Option        { return func(s *Service) { s.webSSO = enabled } }

func New(st *store.Store, opts ...Option) *Service {
	s := &Service{
		store: st, sessionTTL: DefaultSessionTTL, now: time.Now,
		attempts: newAttempts(10, 15*time.Minute),
	}
	for _, o := range opts {
		o(s)
	}
	return s
}

// dummyHash is verified against when no user matches, so a login attempt costs
// the same whether or not the email exists. Without it, response time answers
// "does this person have an account here?" -- which for a company knowledge
// base is itself information worth having.
var dummyHash, _ = HashPassword("not-a-real-password-placeholder")

// Login checks an email and password and returns the actor.
func (s *Service) Login(ctx context.Context, email, password string) (domain.Actor, error) {
	if err := s.attempts.check(email, s.now()); err != nil {
		return domain.Actor{}, err
	}
	actor, err := s.login(ctx, email, password)
	switch {
	case errors.Is(err, ErrInvalidCredentials):
		s.attempts.failed(email, s.now())
	case err == nil:
		s.attempts.succeeded(email)
	}
	return actor, err
}

func (s *Service) login(ctx context.Context, email, password string) (domain.Actor, error) {
	if len(strings.TrimSpace(email)) > maxEmail {
		// Nobody's address: not looked up, and answered as any wrong one.
		_ = VerifyPassword(password, dummyHash)
		return domain.Actor{}, ErrInvalidCredentials
	}
	user, err := s.store.GetUserByEmail(ctx, email)
	if err != nil {
		if store.IsNotFound(err) {
			_ = VerifyPassword(password, dummyHash)
			return domain.Actor{}, ErrInvalidCredentials
		}
		return domain.Actor{}, fmt.Errorf("load user: %w", err)
	}

	if user.PasswordHash == nil || *user.PasswordHash == "" {
		// An account that authenticates only through an identity provider.
		// Same error as a wrong password, so this does not become a way to
		// enumerate which accounts use SSO.
		_ = VerifyPassword(password, dummyHash)
		return domain.Actor{}, ErrInvalidCredentials
	}
	if err := VerifyPassword(password, *user.PasswordHash); err != nil {
		return domain.Actor{}, ErrInvalidCredentials
	}
	if !user.IsActive {
		return domain.Actor{}, ErrInvalidCredentials
	}

	return s.actorFor(ctx, user, domain.AuthSession)
}

// SetPassword changes a password and logs the user out everywhere.
//
// Revoking sessions is the point: a password change that left existing
// sessions alive would not lock out whoever prompted the change.
func (s *Service) SetPassword(ctx context.Context, userID uuid.UUID, password string) error {
	hash, err := HashPassword(password)
	if err != nil {
		return err
	}
	if err := s.store.SetPasswordHash(ctx, sqlcgen.SetPasswordHashParams{
		ID: userID, PasswordHash: &hash,
	}); err != nil {
		return fmt.Errorf("set password: %w", err)
	}
	return s.RevokeAllSessions(ctx, userID)
}

// CreatePerson adds someone. Management only: the console, a manage token, or
// the codna command on the host.
//
// An empty password makes an account that signs in only through the identity
// provider. A manage token may not give one on an instance with single
// sign-on: an account whose password management chose is one it can sign in
// as, and the identity provider is where people's sign-ins belong there. The
// command line may, because whoever runs it holds the database anyway.
func (s *Service) CreatePerson(ctx context.Context, actor domain.Actor, email, name, password string) (sqlcgen.User, error) {
	if !actor.IsManagement() {
		return sqlcgen.User{}, domain.Denied("add a person",
			domain.Decision{Reason: domain.ReasonManagementOnly})
	}
	email = strings.TrimSpace(email)
	if err := validEmail(email); err != nil {
		return sqlcgen.User{}, err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = email
	}
	if len(name) > 200 {
		return sqlcgen.User{}, domain.Invalid("that name is too long")
	}
	if password != "" && actor.Via != domain.AuthCLI && s.webSSO {
		return sqlcgen.User{}, domain.Invalid(
			"this instance signs people in with single sign-on, so a password is never set here; leave it empty")
	}

	var hash *string
	if password != "" {
		h, err := HashPassword(password)
		if err != nil {
			return sqlcgen.User{}, err
		}
		hash = &h
	}

	var user sqlcgen.User
	err := s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		var err error
		user, err = q.CreateUser(ctx, sqlcgen.CreateUserParams{
			ID: domain.NewID(), Email: email, Name: name, PasswordHash: hash,
		})
		if err != nil {
			return err
		}
		return audit.Record(ctx, q, actor, audit.Entry{
			Action: "user.create", User: &user.ID,
			Details: map[string]any{"email": email, "sso_only": hash == nil},
		})
	})
	if err != nil {
		if store.IsUniqueViolation(err) {
			return sqlcgen.User{}, domain.Conflict("a person with email %s already exists", email)
		}
		return sqlcgen.User{}, fmt.Errorf("create person: %w", err)
	}
	return user, nil
}

// validEmail is deliberately loose: an identity provider decides what an
// address is. This only keeps out what is certainly not one, including the
// empty address the management principal holds.
func validEmail(email string) error {
	at := strings.LastIndex(email, "@")
	if email == "" || at < 1 || at == len(email)-1 || len(email) > 254 || strings.ContainsAny(email, " \t\r\n") {
		return domain.Invalid("%q is not an email address", email)
	}
	return nil
}

// ActorByID resolves a stored user id into the Actor their permissions are
// evaluated as.
//
// Group membership is looked up fresh rather than carried on the stored row,
// so an automation written last month acts with the membership its owner has
// today -- including one they have since lost.
func (s *Service) ActorByID(ctx context.Context, id uuid.UUID) (domain.Actor, error) {
	user, err := s.store.GetUser(ctx, id)
	if err != nil {
		return domain.Actor{}, fmt.Errorf("load user %s: %w", id, err)
	}
	if user.Kind != string(domain.KindPerson) {
		// Management owns nothing and is never acted as.
		return domain.Actor{}, fmt.Errorf("%s is not a person", id)
	}
	if !user.IsActive {
		// A departed colleague's automations stop acting on their behalf. The
		// automation stays registered so its next owner can see it and decide.
		return domain.Actor{}, fmt.Errorf("%s is deactivated", user.Email)
	}
	return s.actorFor(ctx, user, domain.AuthSession)
}

// SetOwnName lets a person say what they are called. Until now a name came
// only from whoever added them or from their identity provider, and with Dex
// logins that was the address or the part before its @ -- "t" as the owner of
// every page someone wrote. A name set here is theirs: signing in never
// replaces it, because only a placeholder is ever replaced.
func (s *Service) SetOwnName(ctx context.Context, actor domain.Actor, name string) (domain.Actor, error) {
	if actor.IsManagement() {
		return domain.Actor{}, domain.Denied("set a name", domain.Decision{Reason: domain.ReasonManagement})
	}
	name = strings.Join(strings.Fields(name), " ")
	if name == "" {
		return domain.Actor{}, domain.Invalid("a name cannot be empty")
	}
	if len([]rune(name)) > 200 {
		return domain.Actor{}, domain.Invalid("that name is too long")
	}
	user, err := s.store.SetOwnName(ctx, sqlcgen.SetOwnNameParams{ID: actor.ID, Name: name})
	if err != nil {
		return domain.Actor{}, fmt.Errorf("set name: %w", err)
	}
	actor.Name = user.Name
	return actor, nil
}

// ActorByEmail is a person to act as from the command line: `codna export
// --as`, `codna ingest --as`. People only, and only someone who can still sign
// in -- a deactivated account is not one anything should act as.
func (s *Service) ActorByEmail(ctx context.Context, email string, via domain.AuthMethod) (domain.Actor, error) {
	user, err := s.store.GetUserByEmail(ctx, email)
	if err != nil {
		if store.IsNotFound(err) {
			return domain.Actor{}, domain.Invalid("no person has the email %s", email)
		}
		return domain.Actor{}, fmt.Errorf("load %s: %w", email, err)
	}
	if !user.IsActive {
		return domain.Actor{}, domain.Invalid("%s is deactivated", email)
	}
	return s.actorFor(ctx, user, via)
}

// HasPassword reports whether a user can sign in with a password at all. An
// account made for single sign-on (`bootstrap --sso-only`, or provisioned on
// first sign-in through the identity provider) has none, and the web UI should
// not offer it a password form it could never use.
func (s *Service) HasPassword(ctx context.Context, userID uuid.UUID) (bool, error) {
	user, err := s.store.GetUser(ctx, userID)
	if err != nil {
		return false, fmt.Errorf("load user: %w", err)
	}
	return user.PasswordHash != nil && *user.PasswordHash != "", nil
}

func (s *Service) actorFor(ctx context.Context, user sqlcgen.User, via domain.AuthMethod) (domain.Actor, error) {
	groups, err := s.store.GroupIDsForUser(ctx, user.ID)
	if err != nil {
		return domain.Actor{}, fmt.Errorf("load groups: %w", err)
	}
	// Like groups, fresh on every request: someone taken off an agent stops
	// standing in for it at once (docs/adr/0021).
	stewardOf, err := s.store.AgentIDsResponsibleFor(ctx, user.ID)
	if err != nil {
		return domain.Actor{}, fmt.Errorf("load the agents they answer for: %w", err)
	}
	return domain.Actor{
		ID: user.ID, Email: user.Email, Name: user.Name,
		Kind: domain.KindPerson, GroupIDs: groups, Via: via, StewardOf: stewardOf,
	}, nil
}

// SetPersonPassword sets someone else's password, signs them out everywhere,
// and tells them. It is how a password instance onboards someone, and how a
// lost password is recovered without a mail system.
//
// Management only, and narrower for a manage token than for the command line:
// a token may not set one on an instance with single sign-on, nor give one to
// an account that has none. Either would let whoever holds the token sign in
// as that person. The check is here as well as at the route, because a service
// that trusted its callers would be one mistake from a password-reset endpoint
// for everybody.
func (s *Service) SetPersonPassword(ctx context.Context, actor domain.Actor, userID uuid.UUID, password string) error {
	if !actor.IsManagement() {
		return domain.Denied("set another person's password",
			domain.Decision{Reason: domain.ReasonManagementOnly})
	}
	user, err := s.store.GetUser(ctx, userID)
	if err != nil || user.Kind != string(domain.KindPerson) {
		if err == nil || store.IsNotFound(err) {
			return domain.DeniedRead("person")
		}
		return fmt.Errorf("load person: %w", err)
	}
	if actor.Via != domain.AuthCLI {
		if s.webSSO {
			return domain.Invalid("this instance signs people in with single sign-on, so passwords are not set here")
		}
		if user.PasswordHash == nil || *user.PasswordHash == "" {
			return domain.Invalid("%s signs in through the identity provider and has no password; management never gives one",
				user.Email)
		}
	}
	// Length is checked by HashPassword, the same place every password is.
	hash, err := HashPassword(password)
	if err != nil {
		return err
	}
	payload, _ := json.Marshal(map[string]any{"by": "management"})
	return s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		if err := q.SetPasswordHash(ctx, sqlcgen.SetPasswordHashParams{
			ID: userID, PasswordHash: &hash,
		}); err != nil {
			return err
		}
		// Signed out everywhere: whoever prompted the reset is locked out.
		if _, err := q.DeleteUserSessions(ctx, userID); err != nil {
			return err
		}
		// And told, so a reset they did not ask for does not go unnoticed.
		if _, err := q.CreateNotification(ctx, sqlcgen.CreateNotificationParams{
			ID: domain.NewID(), RecipientID: userID, Type: NotifyPasswordReset,
			SubjectType: "user", SubjectID: &userID, Payload: payload,
		}); err != nil {
			return err
		}
		return audit.Record(ctx, q, actor, audit.Entry{Action: "user.password_set", User: &userID})
	})
}

// SignOutEverywhere ends every session a person has: for a lost laptop, or an
// account that may be in the wrong hands. Management only.
func (s *Service) SignOutEverywhere(ctx context.Context, actor domain.Actor, userID uuid.UUID) (int64, error) {
	if !actor.IsManagement() {
		return 0, domain.Denied("sign someone out",
			domain.Decision{Reason: domain.ReasonManagementOnly})
	}
	user, err := s.store.GetUser(ctx, userID)
	if err != nil || user.Kind != string(domain.KindPerson) {
		if err == nil || store.IsNotFound(err) {
			return 0, domain.DeniedRead("person")
		}
		return 0, fmt.Errorf("load person: %w", err)
	}
	var ended int64
	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		var err error
		if ended, err = q.DeleteUserSessions(ctx, userID); err != nil {
			return err
		}
		return audit.Record(ctx, q, actor, audit.Entry{
			Action: "user.sign_out", User: &userID, Details: map[string]any{"sessions": ended},
		})
	})
	return ended, err
}

// NotifyPasswordReset tells a person management set their password.
const NotifyPasswordReset = "account.password_reset"
