package auth

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/audit"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// ServiceTokenPrefix marks a service token, so the bearer path can tell one
// from an identity-provider JWT without trying to parse it as either.
const ServiceTokenPrefix = "codna_"

// A token's scope: manage runs the instance, watch only looks at how it is
// doing.
const (
	TokenScopeManage = domain.TokenScopeManage
	TokenScopeWatch  = domain.TokenScopeWatch
)

// ServiceToken is a token as it can be shown: everything but the secret.
type ServiceToken struct {
	ID     uuid.UUID
	Name   string
	Prefix string
	Scope  string
	// Owner is "management" for every token issued since there were no
	// admins: a token acts as no person.
	Owner      string
	ExpiresAt  *time.Time
	LastUsedAt *time.Time
	CreatedAt  time.Time
}

// IssueToken creates a service token and returns the plaintext exactly once.
//
// Only management issues tokens, and every token acts as management: a person
// never holds one, so no token can ever read what a person can. The scope is
// "manage" (or empty), which runs the instance, or "watch", which only reads
// its status and usage. Admin and read tokens acted as a person who could
// read everything, and there is no such person any more. A watch token
// issues nothing: the routes it reaches do not include this one.
func (s *Service) IssueToken(ctx context.Context, actor domain.Actor, name, scope string, ttl time.Duration) (ServiceToken, string, error) {
	if !actor.IsManagement() {
		return ServiceToken{}, "", domain.Denied("issue a service token",
			domain.Decision{Reason: domain.ReasonManagementOnly})
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return ServiceToken{}, "", domain.Invalid("a token needs a name, so it can be told apart and revoked later")
	}
	if len(name) > 100 {
		return ServiceToken{}, "", domain.Invalid("that name is too long")
	}
	if actor.Watching {
		return ServiceToken{}, "", domain.Denied("issue a service token",
			domain.Decision{Reason: domain.ReasonWatchToken})
	}
	switch scope {
	case "":
		scope = TokenScopeManage
	case TokenScopeManage, TokenScopeWatch:
	default:
		return ServiceToken{}, "", domain.Invalid(
			"a token's scope is %q, which runs the instance, or %q, which only reads its status and usage. Admin and read tokens are gone with the admin role",
			TokenScopeManage, TokenScopeWatch)
	}

	raw := make([]byte, 20)
	if _, err := rand.Read(raw); err != nil {
		return ServiceToken{}, "", fmt.Errorf("generate token: %w", err)
	}
	secret := ServiceTokenPrefix + hex.EncodeToString(raw)

	var expires *time.Time
	if ttl > 0 {
		at := s.now().Add(ttl)
		expires = &at
	}

	var row sqlcgen.ServiceToken
	err := s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		var err error
		row, err = q.CreateServiceToken(ctx, sqlcgen.CreateServiceTokenParams{
			ID: domain.NewID(), UserID: domain.ManagementID, Name: name, TokenHash: hashToken(secret),
			// Enough to recognise a token in a list, far too little to use it.
			Prefix: secret[:len(ServiceTokenPrefix)+6], Scope: scope, ExpiresAt: expires,
		})
		if err != nil {
			return err
		}
		return audit.Record(ctx, q, actor, audit.Entry{
			Action:  "token.create",
			Details: map[string]any{"token_id": row.ID, "name": row.Name, "prefix": row.Prefix, "scope": row.Scope},
		})
	})
	if err != nil {
		return ServiceToken{}, "", fmt.Errorf("create token: %w", err)
	}

	return ServiceToken{
		ID: row.ID, Name: row.Name, Prefix: row.Prefix, Scope: row.Scope,
		Owner: string(domain.KindManagement), ExpiresAt: row.ExpiresAt, CreatedAt: row.CreatedAt,
	}, secret, nil
}

// ResolveToken turns a presented service token into management, acting
// through it.
//
// The reasons for refusal are distinguished in the returned error, which the
// middleware logs and never sends to the caller -- so the operator whose
// provisioner just got a 401 can read why, while a probe learns nothing.
func (s *Service) ResolveToken(ctx context.Context, raw string) (domain.Actor, error) {
	if !strings.HasPrefix(raw, ServiceTokenPrefix) {
		return domain.Actor{}, fmt.Errorf("%w: not a service token", ErrUnauthenticated)
	}

	row, err := s.store.GetServiceTokenByHash(ctx, hashToken(raw))
	if err != nil {
		if store.IsNotFound(err) {
			return domain.Actor{}, fmt.Errorf("%w: unknown service token", ErrUnauthenticated)
		}
		return domain.Actor{}, fmt.Errorf("load service token: %w", err)
	}

	now := s.now()
	switch {
	case row.RevokedAt != nil:
		return domain.Actor{}, fmt.Errorf("%w: service token %q was revoked", ErrUnauthenticated, row.Name)
	case row.ExpiresAt != nil && !row.ExpiresAt.After(now):
		return domain.Actor{}, fmt.Errorf("%w: service token %q expired", ErrUnauthenticated, row.Name)
	case row.OwnerKind != string(domain.KindManagement) || (row.Scope != TokenScopeManage && row.Scope != TokenScopeWatch):
		// Issued by an admin, before there was management. The migration
		// revoked these, so reaching here means a row was put back by hand.
		return domain.Actor{}, fmt.Errorf("%w: service token %q predates management tokens; create a new one",
			ErrUnauthenticated, row.Name)
	case !row.IsActive:
		return domain.Actor{}, fmt.Errorf("%w: the principal behind service token %q is deactivated", ErrUnauthenticated, row.Name)
	}

	// Best effort: a failure to record the timestamp must not fail the request.
	_ = s.store.TouchServiceToken(ctx, row.ID)

	if row.Scope == TokenScopeWatch {
		return domain.Watch(row.ID), nil
	}
	return domain.Management(domain.AuthToken, row.ID), nil
}

// ListTokens returns every live token. Management only: tokens are its
// credentials, and there are no per-person tokens.
func (s *Service) ListTokens(ctx context.Context, actor domain.Actor) ([]ServiceToken, error) {
	if !actor.IsManagement() {
		return nil, domain.Denied("list service tokens",
			domain.Decision{Reason: domain.ReasonManagementOnly})
	}
	rows, err := s.store.ListServiceTokens(ctx)
	if err != nil {
		return nil, fmt.Errorf("list tokens: %w", err)
	}
	out := make([]ServiceToken, 0, len(rows))
	for _, r := range rows {
		out = append(out, ServiceToken{
			ID: r.ID, Name: r.Name, Prefix: r.Prefix, Scope: r.Scope,
			Owner: r.OwnerKind, ExpiresAt: r.ExpiresAt, LastUsedAt: r.LastUsedAt,
			CreatedAt: r.CreatedAt,
		})
	}
	return out, nil
}

// RevokeToken ends a token. Revoking one that is already revoked or never
// existed reports not-found: the outcome the caller wanted is the one they have.
func (s *Service) RevokeToken(ctx context.Context, actor domain.Actor, id uuid.UUID) error {
	if !actor.IsManagement() {
		return domain.Denied("revoke a service token",
			domain.Decision{Reason: domain.ReasonManagementOnly})
	}
	return s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		n, err := q.RevokeServiceToken(ctx, id)
		if err != nil {
			return fmt.Errorf("revoke token: %w", err)
		}
		if n == 0 {
			return domain.DeniedRead("token")
		}
		return audit.Record(ctx, q, actor, audit.Entry{
			Action: "token.revoke", Details: map[string]any{"token_id": id},
		})
	})
}
