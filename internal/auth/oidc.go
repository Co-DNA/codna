package auth

import (
	"context"
	"crypto/subtle"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// OIDCConfig configures token verification. CoDNA validates tokens and issues
// none of its own; see docs/adr/0012.
type OIDCConfig struct {
	Issuer   string
	Audience string
	// AutoProvision creates a CoDNA user the first time an unknown subject
	// signs in to the web app through the provider, instead of requiring
	// the account to exist. A bearer token never creates anyone: see
	// arrival.
	AutoProvision bool
	// WebSignIn says people sign in to the web app through this provider
	// (CODNA_OIDC_WEB_CLIENT_ID is set). Then that sign-in is the only place
	// a person is first linked to their identity there, and a bearer token
	// is taken only from an identity linked already.
	WebSignIn bool
	// AutoProvisionDomains, when set, narrows AutoProvision to addresses at
	// these domains (lowercase, compared exactly). Linking someone to an
	// account that exists is not affected.
	AutoProvisionDomains []string
	EmailClaim           string
	NameClaim            string
	// TrustUnverifiedEmail lets a first sign-in link to an account by an
	// address the provider does not say it has verified. Off, the address
	// must come with email_verified: true. Only for a provider that never
	// sends the claim and whose addresses are all its own to give out.
	TrustUnverifiedEmail bool
}

// OIDCVerifier validates bearer tokens against an identity provider.
type OIDCVerifier struct {
	cfg OIDCConfig

	// Discovery is deferred rather than done at construction: an identity
	// provider that is slow to start, or briefly unreachable, should not stop
	// CoDNA from booting and serving the web UI.
	mu       sync.Mutex
	provider *oidc.Provider
	verifier *oidc.IDTokenVerifier
	lastTry  time.Time
	lastErr  error
}

func NewOIDCVerifier(cfg OIDCConfig) *OIDCVerifier {
	if cfg.EmailClaim == "" {
		cfg.EmailClaim = "email"
	}
	if cfg.NameClaim == "" {
		cfg.NameClaim = "name"
	}
	return &OIDCVerifier{cfg: cfg}
}

func (v *OIDCVerifier) Issuer() string { return v.cfg.Issuer }

// Claims is what CoDNA reads from a verified token.
type Claims struct {
	Issuer  string
	Subject string
	Email   string
	// EmailVerified is the provider saying the address belongs to whoever
	// signed in. Only then may a first sign-in be linked to an account by it.
	EmailVerified bool
	Name          string
	// Expiry is carried through so callers can enforce it themselves. The MCP
	// SDK's bearer middleware requires it and rejects a token without one --
	// a credential with no expiry is not one a resource server should accept.
	Expiry time.Time
	// ClientID is the OAuth client the token was issued to (azp, or RFC
	// 9068's client_id): for an MCP token, the connection a person made from
	// one AI tool, which is how CoDNA tells their tools apart (adr/0033).
	ClientID string
}

// Verify checks a raw bearer token and returns its claims.
func (v *OIDCVerifier) Verify(ctx context.Context, raw string) (Claims, error) {
	_, verifier, err := v.discover(ctx)
	if err != nil {
		return Claims{}, err
	}
	claims, _, err := v.verify(ctx, verifier, raw)
	return claims, err
}

// verifyForClient checks an ID token issued to clientID rather than to the
// MCP audience -- the web UI's own client, at the end of its sign-in. It
// shares the provider's keys with Verify and also returns the token's nonce,
// which only the caller can check.
func (v *OIDCVerifier) verifyForClient(ctx context.Context, raw, clientID string) (Claims, string, error) {
	provider, _, err := v.discover(ctx)
	if err != nil {
		return Claims{}, "", err
	}
	return v.verify(ctx, provider.Verifier(&oidc.Config{ClientID: clientID}), raw)
}

func (v *OIDCVerifier) verify(ctx context.Context, verifier *oidc.IDTokenVerifier, raw string) (Claims, string, error) {
	token, err := verifier.Verify(ctx, raw)
	if err != nil {
		return Claims{}, "", fmt.Errorf("%w: %v", ErrUnauthenticated, err)
	}

	var all map[string]any
	if err := token.Claims(&all); err != nil {
		return Claims{}, "", fmt.Errorf("%w: unreadable claims", ErrUnauthenticated)
	}

	return Claims{
		Issuer:        token.Issuer,
		Subject:       token.Subject,
		Email:         strings.ToLower(stringClaim(all, v.cfg.EmailClaim)),
		EmailVerified: boolClaim(all, "email_verified"),
		Name:          stringClaim(all, v.cfg.NameClaim),
		Expiry:        token.Expiry,
		ClientID:      firstClaim(all, "azp", "client_id"),
	}, token.Nonce, nil
}

// firstClaim is the first of the named string claims the token has.
func firstClaim(all map[string]any, names ...string) string {
	for _, n := range names {
		if v := stringClaim(all, n); v != "" {
			return v
		}
	}
	return ""
}

// boolClaim reads a boolean claim, which some providers send as a string.
func boolClaim(all map[string]any, name string) bool {
	switch v := all[name].(type) {
	case bool:
		return v
	case string:
		return strings.EqualFold(v, "true")
	}
	return false
}

// Endpoint returns the provider's authorization and token endpoints, which
// the web UI's sign-in sends the browser to and redeems a code at.
func (v *OIDCVerifier) Endpoint(ctx context.Context) (oauth2.Endpoint, error) {
	provider, _, err := v.discover(ctx)
	if err != nil {
		return oauth2.Endpoint{}, err
	}
	return provider.Endpoint(), nil
}

// discoveryTimeout is the longest one fetch of the provider's metadata may
// take.
const discoveryTimeout = 10 * time.Second

// discover fetches provider metadata, retrying at most once every 30s so a
// down identity provider does not turn every request into a discovery attempt.
func (v *OIDCVerifier) discover(ctx context.Context) (*oidc.Provider, *oidc.IDTokenVerifier, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	if v.provider != nil {
		return v.provider, v.verifier, nil
	}
	if time.Since(v.lastTry) < 30*time.Second && v.lastErr != nil {
		return nil, nil, v.lastErr
	}
	v.lastTry = time.Now()

	// The answer is kept for every caller after this one, and a failure holds
	// discovery back for all of them, so it is not cut short when the caller
	// that happened to ask first goes away; it has a time of its own instead.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), discoveryTimeout)
	defer cancel()
	provider, err := oidc.NewProvider(ctx, v.cfg.Issuer)
	if err != nil {
		v.lastErr = fmt.Errorf("discover identity provider %s: %w", v.cfg.Issuer, err)
		return nil, nil, v.lastErr
	}

	v.provider = provider
	v.verifier = provider.Verifier(&oidc.Config{ClientID: v.cfg.Audience})
	v.lastErr = nil
	return v.provider, v.verifier, nil
}

func stringClaim(claims map[string]any, key string) string {
	if v, ok := claims[key].(string); ok {
		return v
	}
	return ""
}

// ResolveBearer turns an OAuth bearer token into an actor.
func (s *Service) ResolveBearer(ctx context.Context, raw string) (domain.Actor, error) {
	actor, _, err := s.ResolveBearerClaims(ctx, raw)
	return actor, err
}

// ResolveBearerClaims additionally returns the verified claims, for callers
// that need the token's expiry -- the MCP bearer middleware among them.
func (s *Service) ResolveBearerClaims(ctx context.Context, raw string) (domain.Actor, Claims, error) {
	if s.oidc == nil {
		return domain.Actor{}, Claims{}, ErrOIDCNotConfigured
	}
	claims, err := s.oidc.Verify(ctx, raw)
	if err != nil {
		return domain.Actor{}, Claims{}, err
	}
	// A token for the API or /mcp is not proof a person signed in: where
	// AI tools register themselves, anyone can register a client whose own
	// service account is given such a token, with claims the client has a
	// say in. So it makes nobody, and links nobody where the web sign-in
	// can.
	how := arriveLinked
	if s.oidc.cfg.WebSignIn {
		how = arriveKnown
	}
	actor, err := s.actorForClaims(ctx, claims, how)
	return actor, claims, err
}

// SignInWithIDToken finishes the web UI's sign-in through the identity
// provider. The ID token must be addressed to the web client and carry the
// nonce this browser was given at the start, which only a person signing in
// through the web client gets. So this is where a person is first linked to
// their identity at the provider, and where auto-provisioning makes one; a
// bearer token does neither (see arrival).
func (s *Service) SignInWithIDToken(ctx context.Context, rawIDToken, clientID, nonce string) (domain.Actor, error) {
	if s.oidc == nil {
		return domain.Actor{}, ErrOIDCNotConfigured
	}
	claims, tokenNonce, err := s.oidc.verifyForClient(ctx, rawIDToken, clientID)
	if err != nil {
		return domain.Actor{}, err
	}
	if nonce == "" || subtle.ConstantTimeCompare([]byte(tokenNonce), []byte(nonce)) != 1 {
		return domain.Actor{}, fmt.Errorf("%w: the ID token's nonce is not the one this sign-in started with", ErrUnauthenticated)
	}
	actor, err := s.actorForClaims(ctx, claims, arriveMade)
	if err == nil && actor.IsAgent() {
		// A service account has no browser flow, but say no here too: an
		// agent connects over MCP and signs in to nothing.
		return domain.Actor{}, fmt.Errorf("%w: an agent cannot sign in to the web app", ErrUnauthenticated)
	}
	return actor, err
}

// agentActor is an agent as a caller: in no group, Everyone included, so it
// reaches only what was shared with it by name (adr/0021).
func agentActor(u sqlcgen.User) domain.Actor {
	return domain.Actor{ID: u.ID, Email: u.Email, Name: u.Name, Kind: domain.KindAgent, Via: domain.AuthOIDC}
}

// OIDCEndpoint is the provider's authorization and token endpoints.
func (s *Service) OIDCEndpoint(ctx context.Context) (oauth2.Endpoint, error) {
	if s.oidc == nil {
		return oauth2.Endpoint{}, ErrOIDCNotConfigured
	}
	return s.oidc.Endpoint(ctx)
}

// arrival is what a verified token may do when its subject is not linked to
// anyone here yet.
type arrival int

const (
	// arriveKnown: nothing. A bearer token, where the web app signs in
	// through the provider: the person signs in there once first.
	arriveKnown arrival = iota
	// arriveLinked: be linked to the account that has its verified address,
	// which must exist already. A bearer token, where the web app does not
	// sign in through the provider, so nowhere else could link it.
	arriveLinked
	// arriveMade: be linked, or made a person where auto-provisioning says
	// so. The web sign-in.
	arriveMade
)

// actorForClaims maps a verified token onto a CoDNA user.
//
// Resolution order matters. The (issuer, subject) pair is checked first
// because it is the only stable identifier: IdP email addresses are mutable
// and get reassigned, so matching on email alone would eventually hand a new
// hire every document belonging to whoever previously held their address.
// Email is used only to attach a subject to an existing account the first
// time, and the address is recorded for audit rather than for matching.
func (s *Service) actorForClaims(ctx context.Context, c Claims, how arrival) (domain.Actor, error) {
	if c.Subject == "" {
		return domain.Actor{}, fmt.Errorf("%w: token has no subject claim", ErrUnauthenticated)
	}

	user, err := s.store.GetUserByIdentity(ctx, sqlcgen.GetUserByIdentityParams{
		Issuer: c.Issuer, Subject: c.Subject,
	})
	if err == nil {
		if !user.IsActive {
			return domain.Actor{}, fmt.Errorf("%w: %w", ErrUnauthenticated, ErrInactive)
		}
		_ = s.store.TouchIdentity(ctx, sqlcgen.TouchIdentityParams{
			Issuer: c.Issuer, Subject: c.Subject,
		})
		return s.actorFor(ctx, s.adoptName(ctx, user, c), domain.AuthOIDC)
	}
	if !store.IsNotFound(err) {
		return domain.Actor{}, fmt.Errorf("resolve identity: %w", err)
	}

	// An agent's service account (docs/adr/0021). Its identity was linked when
	// the agent was made; nothing below links or provisions one.
	agent, err := s.store.GetAgentByIdentity(ctx, sqlcgen.GetAgentByIdentityParams{
		Issuer: c.Issuer, Subject: c.Subject,
	})
	if err == nil {
		if !agent.IsActive {
			return domain.Actor{}, fmt.Errorf("%w: %w", ErrUnauthenticated, ErrInactive)
		}
		_ = s.store.TouchIdentity(ctx, sqlcgen.TouchIdentityParams{
			Issuer: c.Issuer, Subject: c.Subject,
		})
		return agentActor(agent), nil
	}
	if !store.IsNotFound(err) {
		return domain.Actor{}, fmt.Errorf("resolve agent: %w", err)
	}

	// First time this subject has been seen.
	if how == arriveKnown {
		return domain.Actor{}, fmt.Errorf(
			"%w: %w: this sign-in is not linked to an account here yet. Sign in to CoDNA in a browser once, then connect again",
			ErrUnauthenticated, ErrNotLinked)
	}
	if c.Email == "" {
		return domain.Actor{}, fmt.Errorf(
			"%w: unknown subject and no email claim to link it by", ErrUnauthenticated)
	}
	// An address the provider has not verified is only what someone typed:
	// linking by it would let anyone who can make an account there claim
	// whichever account here has that address.
	if !c.EmailVerified && !s.oidc.cfg.TrustUnverifiedEmail {
		return domain.Actor{}, fmt.Errorf(
			"%w: the identity provider does not say %s is verified, so it is linked to no account",
			ErrUnauthenticated, c.Email)
	}

	user, err = s.store.GetUserByEmail(ctx, c.Email)
	switch {
	case err == nil:
		// An existing account. Attaching this subject to it is only safe if
		// the account has never been linked at this issuer.
		//
		// If it has, something is wrong: the same person cannot have two
		// subjects at one provider, so this is a different person presenting a
		// reassigned address. Linking would hand them every document the
		// previous holder owned -- which is the whole reason identities are
		// keyed on subject rather than email. Refuse, and let management look.
		linked, checkErr := s.store.HasIdentityAtIssuer(ctx, sqlcgen.HasIdentityAtIssuerParams{
			UserID: user.ID, Issuer: c.Issuer,
		})
		if checkErr != nil {
			return domain.Actor{}, fmt.Errorf("check existing identity: %w", checkErr)
		}
		if linked {
			return domain.Actor{}, fmt.Errorf(
				"%w: %s is already linked to a different subject at %s; "+
					"the address may have been reassigned",
				ErrUnauthenticated, c.Email, c.Issuer)
		}
	case store.IsNotFound(err) && how != arriveMade:
		// A token makes nobody, whatever auto-provisioning says, and is not
		// told whom it would make.
		return domain.Actor{}, fmt.Errorf(
			"%w: %w for %s. An account is made by whoever runs this CoDNA, or by signing in to it in a browser where it takes new people",
			ErrUnauthenticated, ErrNoAccount, c.Email)
	case store.IsNotFound(err) && s.oidc.cfg.AutoProvision && !s.oidc.provisions(c.Email):
		return domain.Actor{}, fmt.Errorf(
			"%w: %w for %s, and auto-provisioning creates people only at %s",
			ErrUnauthenticated, ErrNoAccount, c.Email, strings.Join(s.oidc.cfg.AutoProvisionDomains, ", "))
	case store.IsNotFound(err) && s.oidc.cfg.AutoProvision:
		name := c.Name
		if name == "" {
			name = c.Email
		}
		user, err = s.store.CreateUser(ctx, sqlcgen.CreateUserParams{
			ID: domain.NewID(), Email: c.Email, Name: name,
		})
		if err != nil {
			return domain.Actor{}, fmt.Errorf("provision user: %w", err)
		}
	case store.IsNotFound(err):
		return domain.Actor{}, fmt.Errorf(
			"%w: %w for %s and auto-provisioning is off", ErrUnauthenticated, ErrNoAccount, c.Email)
	default:
		return domain.Actor{}, fmt.Errorf("resolve user: %w", err)
	}

	if !user.IsActive {
		return domain.Actor{}, fmt.Errorf("%w: %w", ErrUnauthenticated, ErrInactive)
	}

	email := c.Email
	if _, err := s.store.LinkIdentity(ctx, sqlcgen.LinkIdentityParams{
		ID: domain.NewID(), UserID: user.ID,
		Issuer: c.Issuer, Subject: c.Subject, EmailAtLink: &email,
	}); err != nil {
		return domain.Actor{}, fmt.Errorf("link identity: %w", err)
	}
	return s.actorFor(ctx, s.adoptName(ctx, user, c), domain.AuthOIDC)
}

// provisions reports whether auto-provisioning may create someone with this
// address: anyone, unless domains are named, and then only an address whose
// domain is one of them. Subdomains do not count: a provider that can sign in
// someone at eng.example.com is not thereby vouching for example.com, nor the
// other way round.
func (v *OIDCVerifier) provisions(email string) bool {
	if len(v.cfg.AutoProvisionDomains) == 0 {
		return true
	}
	at := strings.LastIndexByte(email, '@')
	if at < 0 {
		return false
	}
	return slices.Contains(v.cfg.AutoProvisionDomains, strings.ToLower(email[at+1:]))
}

// adoptName gives a person the name their identity provider has for them,
// when all CoDNA has is the placeholder: someone added by address alone is
// named by that address, and stayed so, which is what whoami and every
// "shared by" then showed. A name somebody chose is left alone.
//
// Best effort: failing to take a name is no reason to refuse a sign-in.
func (s *Service) adoptName(ctx context.Context, user sqlcgen.User, c Claims) sqlcgen.User {
	name := strings.TrimSpace(c.Name)
	local, _, _ := strings.Cut(user.Email, "@")
	placeholder := user.Name == user.Email || user.Name == local
	// A name that is only the address, or the part before its @, is not a
	// name: Dex sends the username it was given, which hosting makes from
	// the address, and taking it turned "dana@example.com" into "dana".
	if !placeholder || name == "" || len(name) > 200 ||
		strings.EqualFold(name, user.Email) || strings.EqualFold(name, local) {
		return user
	}
	renamed, err := s.store.AdoptUserName(ctx, sqlcgen.AdoptUserNameParams{ID: user.ID, Name: name})
	if err != nil {
		return user
	}
	return renamed
}
