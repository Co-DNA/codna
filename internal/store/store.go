// Package store is the database layer: a pgx pool, the sqlc-generated queries,
// and a transaction helper.
//
// The queries themselves are hand-written SQL in db/queries and generated into
// internal/store/sqlcgen. The load-bearing ones -- recursive link traversal,
// FOR UPDATE SKIP LOCKED claims -- are the reason CoDNA uses sqlc rather than
// an ORM: they are easier to write, read, and review as SQL.
package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

type Store struct {
	pool *pgxpool.Pool
	*sqlcgen.Queries
}

// Open connects and verifies the connection, so a misconfigured database URL
// fails at startup rather than on the first request.
func Open(ctx context.Context, databaseURL string) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, fmt.Errorf("parse database url: %w", err)
	}

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("create pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("connect: %w", err)
	}

	return &Store{pool: pool, Queries: sqlcgen.New(ambient{pool})}, nil
}

// ambient is what the generated queries run on: the transaction the context
// carries, when InTx put one there, and otherwise the pool. It is how a
// caller makes several services' writes one transaction without any of them
// knowing -- their reads included, so each sees what the others just wrote.
type ambient struct{ pool *pgxpool.Pool }

type txKey struct{}

func txFrom(ctx context.Context) pgx.Tx {
	tx, _ := ctx.Value(txKey{}).(pgx.Tx)
	return tx
}

func (a ambient) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	if tx := txFrom(ctx); tx != nil {
		return tx.Exec(ctx, sql, args...)
	}
	return a.pool.Exec(ctx, sql, args...)
}

func (a ambient) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	if tx := txFrom(ctx); tx != nil {
		return tx.Query(ctx, sql, args...)
	}
	return a.pool.Query(ctx, sql, args...)
}

func (a ambient) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	if tx := txFrom(ctx); tx != nil {
		return tx.QueryRow(ctx, sql, args...)
	}
	return a.pool.QueryRow(ctx, sql, args...)
}

// InTx runs fn with a transaction on its context, and commits it only if fn
// succeeds. Every query made through this store with that context is part of
// it, and so is every Tx, as a savepoint: a service that recovers from its
// own failure leaves the rest intact. Already inside one, fn simply joins it.
//
// The transaction holds one connection: fn must not hand its context to
// anything running concurrently, or query the pool directly.
func (s *Store) InTx(ctx context.Context, fn func(ctx context.Context) error) error {
	if txFrom(ctx) != nil {
		return fn(ctx)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	return finish(ctx, tx, func() error { return fn(context.WithValue(ctx, txKey{}, tx)) })
}

func (s *Store) Close() { s.pool.Close() }

func (s *Store) Pool() *pgxpool.Pool { return s.pool }

// Tx runs fn inside a transaction, rolling back on error or panic.
//
// This is how the outbox invariant is kept: a change and the event describing
// it are written in one call to Tx, so they commit together or not at all. A
// consumer can therefore never see an event for a change that was rolled back,
// and a change can never exist with no event to drive its indexing.
//
// Inside InTx, it is a savepoint of the transaction the context carries, and
// commits only when that does.
func (s *Store) Tx(ctx context.Context, fn func(*sqlcgen.Queries) error) error {
	var (
		tx  pgx.Tx
		err error
	)
	if outer := txFrom(ctx); outer != nil {
		tx, err = outer.Begin(ctx)
	} else {
		tx, err = s.pool.Begin(ctx)
	}
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	return finish(ctx, tx, func() error { return fn(s.Queries.WithTx(tx)) })
}

// finish runs fn and commits tx if it succeeded, rolling back otherwise --
// on error or panic.
func finish(ctx context.Context, tx pgx.Tx, fn func() error) error {
	committed := false
	defer func() {
		if !committed {
			// Rollback on the background context: if ctx was cancelled, using
			// it here would fail the rollback too and leak the connection
			// until the pool reaps it.
			_ = tx.Rollback(context.WithoutCancel(ctx))
		}
	}()

	if err := fn(); err != nil {
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	committed = true
	return nil
}

// ErrNotFound is returned where a row was expected and none existed. It wraps
// pgx.ErrNoRows so callers need not import pgx to check.
var ErrNotFound = errors.New("not found")

// IsNotFound reports whether err means "no rows". Note that a permission-denied
// read is also surfaced as not-found at the API boundary -- see
// docs/permissions.md -- but that decision belongs to the policy, not here.
func IsNotFound(err error) bool {
	return errors.Is(err, pgx.ErrNoRows) || errors.Is(err, ErrNotFound)
}

// IsUniqueViolation reports a duplicate-key error, which for CoDNA almost
// always means two documents claimed the same address.
func IsUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// ConstraintName returns the violated constraint, so a caller can tell "this
// address is taken" from "this share already exists".
func ConstraintName(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.ConstraintName
	}
	return ""
}
