package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// SessionCookieName is the cookie the web UI carries over plain HTTP, in
// local development.
const SessionCookieName = "codna_session"

// SecureSessionCookieName is its name over HTTPS. The __Host- prefix makes the
// browser refuse the cookie unless it is Secure, for exactly this host, with
// no Domain: where instances share a parent domain (a.example.com,
// b.example.com), a page on one cannot set or overwrite another's session.
const SecureSessionCookieName = "__Host-codna_session"

// CookieName is the session cookie's name over HTTPS (secure) or plain HTTP,
// where browsers refuse a __Host- cookie.
func CookieName(secure bool) string {
	if secure {
		return SecureSessionCookieName
	}
	return SessionCookieName
}

// DefaultSessionTTL is how long a login lasts.
const DefaultSessionTTL = 14 * 24 * time.Hour

// CreateSession issues a session token and returns it once.
//
// What goes in the database is the token's SHA-256, never the token, so a
// leaked database yields no usable sessions while the lookup stays a single
// indexed read. SHA-256 rather than argon2 is correct here: the token is 32
// random bytes, so there is no low-entropy secret to slow an attacker over.
func (s *Service) CreateSession(ctx context.Context, userID uuid.UUID, userAgent string) (string, time.Time, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", time.Time{}, fmt.Errorf("generate session token: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	expires := s.now().Add(s.sessionTTL)

	var agent *string
	if userAgent != "" {
		trimmed := truncate(userAgent, 400)
		agent = &trimmed
	}

	if _, err := s.store.CreateSession(ctx, sqlcgen.CreateSessionParams{
		ID: hashToken(token), UserID: userID, ExpiresAt: expires, UserAgent: agent,
	}); err != nil {
		return "", time.Time{}, fmt.Errorf("create session: %w", err)
	}
	return token, expires, nil
}

// ResolveSession turns a session token into an actor.
func (s *Service) ResolveSession(ctx context.Context, token string) (domain.Actor, error) {
	if token == "" {
		return domain.Actor{}, ErrUnauthenticated
	}

	row, err := s.store.GetSession(ctx, hashToken(token))
	if err != nil {
		if store.IsNotFound(err) {
			// Expired, forged and revoked are deliberately indistinguishable.
			return domain.Actor{}, ErrUnauthenticated
		}
		return domain.Actor{}, fmt.Errorf("load session: %w", err)
	}
	if !row.IsActive {
		return domain.Actor{}, ErrUnauthenticated
	}
	// The TTL in force now caps every session, not only the ones made under
	// it: expires_at was stamped with the TTL of the day, so lowering
	// CODNA_SESSION_TTL, as an instance does when its company provider takes
	// over sign-in, would otherwise leave older sessions their full term.
	if !s.now().Before(row.CreatedAt.Add(s.sessionTTL)) {
		return domain.Actor{}, ErrUnauthenticated
	}

	groups, err := s.store.GroupIDsForUser(ctx, row.UserID)
	if err != nil {
		return domain.Actor{}, fmt.Errorf("load groups: %w", err)
	}
	stewardOf, err := s.store.AgentIDsResponsibleFor(ctx, row.UserID)
	if err != nil {
		return domain.Actor{}, fmt.Errorf("load the agents they answer for: %w", err)
	}
	return domain.Actor{
		ID: row.UserID, Email: row.Email, Name: row.Name,
		Kind: domain.KindPerson, GroupIDs: groups, Via: domain.AuthSession,
		StewardOf: stewardOf,
	}, nil
}

func (s *Service) RevokeSession(ctx context.Context, token string) error {
	if token == "" {
		return nil
	}
	return s.store.DeleteSession(ctx, hashToken(token))
}

// RevokeAllSessions logs a user out everywhere: used on password change and on
// deactivation, because a password change that left old sessions alive would
// not actually lock anyone out.
func (s *Service) RevokeAllSessions(ctx context.Context, userID uuid.UUID) error {
	_, err := s.store.DeleteUserSessions(ctx, userID)
	return err
}

// PurgeExpiredSessions is run periodically; expired sessions are already
// unusable, this only reclaims rows.
func (s *Service) PurgeExpiredSessions(ctx context.Context) (int64, error) {
	return s.store.DeleteExpiredSessions(ctx)
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max]
}
