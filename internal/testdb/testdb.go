// Package testdb gives each test package its own Postgres database.
//
// `go test ./...` runs packages in parallel, so sharing one database means
// packages TRUNCATE each other's rows mid-test. The symptoms are baffling --
// deadlocks, foreign-key violations, duplicate keys on users that were just
// created -- and they look like product bugs rather than test-harness bugs.
// One database per package removes the class entirely, and is cheaper than
// serialising the suite with -p 1.
package testdb

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"strings"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	codnadb "github.com/Co-DNA/codna/db"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

const defaultDSN = "postgres://codna:codna@127.0.0.1:5432/codna_test?sslmode=disable"

// ErrUnavailable means no Postgres is reachable, so tests should skip.
//
// It is deliberately distinct from every other error: a refused connection
// means "nothing is running here", but a SQL failure during setup means the
// harness is broken, and a broken harness that skips silently takes a whole
// package of tests with it while still reporting ok.
var ErrUnavailable = errors.New("postgres unavailable")

// Open returns a migrated store backed by a database named for the caller.
// The database is created if missing and reused across runs.
func Open(ctx context.Context, name string) (*store.Store, error) {
	base := os.Getenv("TEST_DATABASE_URL")
	if base == "" {
		base = defaultDSN
	}

	dbName := "codna_test_" + sanitize(name)
	dsn, err := withDatabase(base, dbName)
	if err != nil {
		return nil, err
	}

	if err := ensureDatabase(base, dbName); err != nil {
		return nil, err
	}
	if err := ensureCurrentSchema(dsn); err != nil {
		return nil, fmt.Errorf("prepare %s: %w", dbName, err)
	}
	return store.Open(ctx, dsn)
}

// DSN is the connection string of the database Open(name) uses, for a test
// that needs one of its own: a postgres source reading it, say.
func DSN(name string) (string, error) {
	base := os.Getenv("TEST_DATABASE_URL")
	if base == "" {
		base = defaultDSN
	}
	return withDatabase(base, "codna_test_"+sanitize(name))
}

// ensureCurrentSchema migrates, rebuilding from scratch when the migrations
// have changed since this database was created.
//
// CoDNA is pre-launch and maintains one migration file that is amended in
// place, so goose sees "version 1, already applied" and skips a file whose
// contents are now different. Fingerprinting the migration sources catches
// that and recreates the schema, which keeps the amend-in-place workflow from
// producing test failures that look like product bugs.
//
// This drops data. It is only ever used against codna_test_* databases.
func ensureCurrentSchema(dsn string) error {
	want, err := migrationsFingerprint()
	if err != nil {
		return err
	}

	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return err
	}
	defer db.Close()

	var have string
	err = db.QueryRow(`SELECT fingerprint FROM codna_schema_fingerprint LIMIT 1`).Scan(&have)
	switch {
	case err == nil && have == want:
		return nil // already current
	case err == nil:
		// Changed: rebuild.
	case strings.Contains(err.Error(), "does not exist"):
		// First use, or built before fingerprinting existed.
	default:
		return fmt.Errorf("read schema fingerprint: %w", err)
	}

	if _, err := db.Exec(`DROP SCHEMA public CASCADE; CREATE SCHEMA public`); err != nil {
		return fmt.Errorf("reset schema: %w", err)
	}
	if err := migrate(dsn); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	// Two statements, two calls: a multi-command string combined with a
	// parameter goes through the prepared-statement path, which rejects it.
	if _, err := db.Exec(`CREATE TABLE codna_schema_fingerprint (fingerprint text NOT NULL)`); err != nil {
		return fmt.Errorf("create fingerprint table: %w", err)
	}
	if _, err := db.Exec(`INSERT INTO codna_schema_fingerprint (fingerprint) VALUES ($1)`, want); err != nil {
		return fmt.Errorf("record schema fingerprint: %w", err)
	}
	return nil
}

func migrationsFingerprint() (string, error) {
	h := sha256.New()
	err := fs.WalkDir(codnadb.Migrations, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		content, err := fs.ReadFile(codnadb.Migrations, path)
		if err != nil {
			return err
		}
		h.Write([]byte(path))
		h.Write(content)
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("fingerprint migrations: %w", err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Reset truncates every table, then puts back the rows migration 00002 makes
// and everything assumes: the management principal and the Everyone group.
// Safe because each package owns its database.
func Reset(ctx context.Context, st *store.Store) error {
	if _, err := st.Pool().Exec(ctx, `
		TRUNCATE users, sessions, identities, service_tokens, groups, group_members,
		         documents, document_revisions, document_path_history, document_links,
		         link_suggestions, document_access, access_events, share_suggestion_decisions,
		         automations, automation_runs, events, notifications, ingestions,
		         management_audit, attachments, usage_daily, connections, automation_deliveries,
		         automation_emails, model_keys, model_asks, incoming_requests, oauth_apps, oauth_signins, automation_laters,
		         mcp_clients, teams_organisers, teams_recordings, speech_audio, embedding_uses
		RESTART IDENTITY CASCADE`); err != nil {
		return err
	}
	// What an instance switched on for its automations (adr/0023), who may
	// make connections (adr/0025), how it asks models (adr/0026), and whether
	// reads name people (adr/0033), the chat's budget (adr/0050), and whether search goes by meaning
	// (adr/0064), is kept in settings, beside the instance id, which stays.
	if _, err := st.Pool().Exec(ctx, `DELETE FROM settings WHERE key LIKE 'automations.%' OR key LIKE 'connections.%' OR key LIKE 'model.%' OR key LIKE 'reads.%' OR key LIKE 'chat.%' OR key LIKE 'search.%'`); err != nil {
		return err
	}
	return EnsureBuiltins(ctx, st)
}

// EnsureBuiltins inserts the management principal and the Everyone group if
// they are missing, exactly as migration 00002 does.
func EnsureBuiltins(ctx context.Context, st *store.Store) error {
	if _, err := st.Pool().Exec(ctx, `
		INSERT INTO users (id, email, name, kind)
		VALUES ('00000000-0000-0000-0000-000000000001', '', 'Management', 'management')
		ON CONFLICT DO NOTHING`); err != nil {
		return fmt.Errorf("management principal: %w", err)
	}
	if _, err := st.Pool().Exec(ctx, `
		INSERT INTO groups (id, slug, name, description, kind)
		VALUES ('00000000-0000-0000-0000-000000000002', 'everyone', 'Everyone',
		        'Every person here, including people who join later.', 'everyone')
		ON CONFLICT DO NOTHING`); err != nil {
		return fmt.Errorf("everyone group: %w", err)
	}
	return nil
}

func ensureDatabase(baseDSN, dbName string) error {
	adminDSN, err := withDatabase(baseDSN, "postgres")
	if err != nil {
		return err
	}
	admin, err := sql.Open("pgx", adminDSN)
	if err != nil {
		return err
	}
	defer admin.Close()

	if err := admin.Ping(); err != nil {
		// Nothing is listening: the caller should skip rather than fail.
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}

	var exists bool
	if err := admin.QueryRow(
		`SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)`, dbName,
	).Scan(&exists); err != nil {
		return fmt.Errorf("check for %s: %w", dbName, err)
	}
	if exists {
		return nil
	}

	// CREATE DATABASE takes no parameters, and dbName is built from a
	// sanitised package name rather than any external input.
	if _, err := admin.Exec(`CREATE DATABASE "` + dbName + `"`); err != nil {
		// Another package may have created it between the check and here.
		if strings.Contains(err.Error(), "already exists") {
			return nil
		}
		return fmt.Errorf("create %s: %w", dbName, err)
	}
	return nil
}

func migrate(dsn string) error {
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return err
	}
	defer db.Close()

	goose.SetBaseFS(codnadb.Migrations)
	goose.SetLogger(goose.NopLogger())
	if err := goose.SetDialect("postgres"); err != nil {
		return err
	}
	return goose.Up(db, codnadb.MigrationsDir)
}

func withDatabase(dsn, dbName string) (string, error) {
	u, err := url.Parse(dsn)
	if err != nil {
		return "", fmt.Errorf("parse database url: %w", err)
	}
	u.Path = "/" + dbName
	return u.String(), nil
}

func sanitize(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteRune('_')
		}
	}
	return b.String()
}

// Empty returns the address of a database named for the caller with an empty
// schema and no migrations applied, for tests that drive the migrations
// themselves. It drops whatever the database held.
func Empty(ctx context.Context, name string) (string, error) {
	base := os.Getenv("TEST_DATABASE_URL")
	if base == "" {
		base = defaultDSN
	}
	dbName := "codna_test_" + sanitize(name)
	dsn, err := withDatabase(base, dbName)
	if err != nil {
		return "", err
	}
	if err := ensureDatabase(base, dbName); err != nil {
		return "", err
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return "", err
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, `DROP SCHEMA public CASCADE; CREATE SCHEMA public`); err != nil {
		return "", fmt.Errorf("reset schema: %w", err)
	}
	return dsn, nil
}

// Person makes sure someone with this address has an account, as management
// adds people. A bearer token is linked to an account and makes none
// (internal/auth), so a test adds whoever its tokens are for.
func Person(ctx context.Context, st *store.Store, email, name string) error {
	if _, err := st.GetUserByEmail(ctx, email); !store.IsNotFound(err) {
		return err
	}
	if name == "" {
		name = email
	}
	_, err := st.CreateUser(ctx, sqlcgen.CreateUserParams{ID: domain.NewID(), Email: email, Name: name})
	return err
}
