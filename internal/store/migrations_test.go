package store_test

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/pressly/goose/v3"

	codnadb "github.com/Co-DNA/codna/db"
	"github.com/Co-DNA/codna/internal/testdb"
)

// Migration 00002 is the first to run on a database holding real data, so it
// is tested the way it will run: from 00001, on rows shaped like the instance
// it will meet, up, down, and up again.
//
// The fixture is Medspace's shape -- an admin with no password, a manage token
// that admin issued -- plus what the migration has to cope with: a member with
// a password, read and admin tokens, a group already called "everyone", and
// documents shared with people and groups.
func TestMigration00002RoundTrip(t *testing.T) {
	ctx := context.Background()
	dsn, err := testdb.Empty(ctx, "store_migrations")
	if errors.Is(err, testdb.ErrUnavailable) {
		t.Skip("no database")
	}
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	goose.SetBaseFS(codnadb.Migrations)
	goose.SetLogger(goose.NopLogger())
	if err := goose.SetDialect("postgres"); err != nil {
		t.Fatal(err)
	}
	to := func(version int64) {
		t.Helper()
		current, err := goose.GetDBVersion(db)
		if err != nil {
			t.Fatal(err)
		}
		if version >= current {
			err = goose.UpTo(db, codnadb.MigrationsDir, version)
		} else {
			err = goose.DownTo(db, codnadb.MigrationsDir, version)
		}
		if err != nil {
			t.Fatalf("migrate to %d: %v", version, err)
		}
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	one := func(query string, args ...any) string {
		t.Helper()
		var out sql.NullString
		if err := db.QueryRowContext(ctx, query, args...).Scan(&out); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		return out.String
	}

	const (
		admin    = "0192aaaa-0000-7000-8000-00000000000a"
		member   = "0192aaaa-0000-7000-8000-00000000000b"
		manage   = "0192aaaa-0000-7000-8000-0000000000c1"
		read     = "0192aaaa-0000-7000-8000-0000000000c2"
		adminTok = "0192aaaa-0000-7000-8000-0000000000c3"
		oldGroup = "0192aaaa-0000-7000-8000-0000000000d1"
		doc      = "0192aaaa-0000-7000-8000-0000000000e1"
	)

	to(1)
	exec(`INSERT INTO users (id, email, name, role) VALUES ($1, 't@example.com', 'T', 'admin')`, admin)
	exec(`INSERT INTO users (id, email, name, role, password_hash) VALUES ($1, 'm@example.com', 'M', 'member', 'x')`, member)
	for id, scope := range map[string]string{manage: "manage", read: "read", adminTok: "admin"} {
		exec(`INSERT INTO service_tokens (id, user_id, name, token_hash, prefix, scope)
		      VALUES ($1, $2, $3, $4, 'codna_0000', $3)`, id, admin, scope, "hash-"+scope)
	}
	exec(`INSERT INTO groups (id, slug, name) VALUES ($1, 'everyone', 'Everyone we hired')`, oldGroup)
	exec(`INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)`, oldGroup, member)
	exec(`INSERT INTO documents (id, space, path, slug, title, content, content_hash, created_by)
	      VALUES ($1, 'wiki', '', 'plan', 'Plan', '# Plan', '\x00', $2)`, doc, admin)
	exec(`INSERT INTO document_access (id, document_id, principal_type, principal_id, granted_by)
	      VALUES (gen_random_uuid(), $1, 'group', $2, $3)`, doc, oldGroup, admin)

	t.Run("up", func(t *testing.T) {
		to(2)
		if got := one(`SELECT count(*) FROM users WHERE kind = 'management'`); got != "1" {
			t.Errorf("management rows = %s, want 1", got)
		}
		if got := one(`SELECT email || '|' || role FROM users WHERE id = '00000000-0000-0000-0000-000000000001'`); got != "|admin" {
			t.Errorf("management row = %q, want the empty email and the old binary's admin role", got)
		}
		if got := one(`SELECT kind FROM users WHERE id = $1`, admin); got != "person" {
			t.Errorf("the admin is now %q, want a person", got)
		}
		if got := one(`SELECT role FROM users WHERE id = $1`, admin); got != "admin" {
			t.Errorf("users.role = %q; expand only, the old binary still reads it", got)
		}
		if got := one(`SELECT user_id::text || '|' || (revoked_at IS NULL)::text FROM service_tokens WHERE id = $1`, manage); got != "00000000-0000-0000-0000-000000000001|true" {
			t.Errorf("the manage token = %q, want management's and live", got)
		}
		for _, id := range []string{read, adminTok} {
			if got := one(`SELECT (revoked_at IS NOT NULL)::text FROM service_tokens WHERE id = $1`, id); got != "true" {
				t.Errorf("token %s is still live", id)
			}
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO service_tokens (id, user_id, name, token_hash, prefix, scope)
		      VALUES (gen_random_uuid(), '00000000-0000-0000-0000-000000000001', 'x', 'h', 'p', 'read')`); err == nil {
			t.Error("a live read token was accepted")
		}
		if got := one(`SELECT slug FROM groups WHERE id = $1`, oldGroup); got == "everyone" || got[:9] != "everyone-" {
			t.Errorf("the old group's slug = %q, want it moved aside", got)
		}
		if got := one(`SELECT slug || '|' || kind FROM groups WHERE id = '00000000-0000-0000-0000-000000000002'`); got != "everyone|everyone" {
			t.Errorf("Everyone = %q", got)
		}
		if _, err := db.ExecContext(ctx, `DELETE FROM groups WHERE kind = 'everyone'`); err == nil {
			t.Error("Everyone was deleted")
		}
		if got := one(`SELECT count(*) FROM document_access WHERE principal_id = $1`, oldGroup); got != "1" {
			t.Errorf("the old group's grant = %s rows, want it kept", got)
		}
	})

	t.Run("down", func(t *testing.T) {
		exec(`INSERT INTO document_access (id, document_id, principal_type, principal_id)
		      VALUES (gen_random_uuid(), $1, 'group', '00000000-0000-0000-0000-000000000002')`, doc)
		to(1)
		if got := one(`SELECT user_id::text FROM service_tokens WHERE id = $1`, manage); got != admin {
			t.Errorf("the manage token belongs to %s after Down, want the admin again", got)
		}
		if got := one(`SELECT count(*) FROM users`); got != "2" {
			t.Errorf("users = %s, want the two people and no management", got)
		}
		if got := one(`SELECT count(*) FROM document_access WHERE principal_id = '00000000-0000-0000-0000-000000000002'`); got != "0" {
			t.Errorf("a grant to Everyone outlived it")
		}
		if got := one(`SELECT count(*) FROM information_schema.columns WHERE table_name = 'users' AND column_name = 'kind'`); got != "0" {
			t.Error("users.kind survived Down")
		}
		if got := one(`SELECT conname FROM pg_constraint WHERE conrelid = 'service_tokens'::regclass AND contype = 'c'`); got != "service_tokens_scope_check" {
			t.Errorf("scope check = %q after Down", got)
		}
	})

	t.Run("up again", func(t *testing.T) {
		to(2)
		if got := one(`SELECT user_id::text FROM service_tokens WHERE id = $1`, manage); got != "00000000-0000-0000-0000-000000000001" {
			t.Errorf("the manage token belongs to %s after the second Up", got)
		}
	})
}

// Every migration's Down runs, and its Up runs again after it. Checked on an
// empty database, so a new migration is covered the day it is written; the
// data-shaped round trips are tested on their own above.
func TestEveryMigrationGoesDownAndUpAgain(t *testing.T) {
	ctx := context.Background()
	dsn, err := testdb.Empty(ctx, "store_migrations_all")
	if errors.Is(err, testdb.ErrUnavailable) {
		t.Skip("no database")
	}
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	goose.SetBaseFS(codnadb.Migrations)
	goose.SetLogger(goose.NopLogger())
	if err := goose.SetDialect("postgres"); err != nil {
		t.Fatal(err)
	}

	if err := goose.Up(db, codnadb.MigrationsDir); err != nil {
		t.Fatalf("up: %v", err)
	}
	latest, err := goose.GetDBVersion(db)
	if err != nil {
		t.Fatal(err)
	}
	for v := latest; v > 1; v-- {
		if err := goose.DownTo(db, codnadb.MigrationsDir, v-1); err != nil {
			t.Fatalf("down from %d: %v", v, err)
		}
		if err := goose.UpTo(db, codnadb.MigrationsDir, v); err != nil {
			t.Fatalf("up to %d again: %v", v, err)
		}
		if err := goose.DownTo(db, codnadb.MigrationsDir, v-1); err != nil {
			t.Fatalf("down from %d the second time: %v", v, err)
		}
	}
	if err := goose.Up(db, codnadb.MigrationsDir); err != nil {
		t.Fatalf("up from 1: %v", err)
	}
}

// Migration 00004's Down refuses while anything is quarantined: dropping the
// column would put a held document back into circulation, re-sharable, with
// the record of why gone.
func TestTheQuarantineMigrationWillNotGoDownOverAHeldDocument(t *testing.T) {
	ctx := context.Background()
	dsn, err := testdb.Empty(ctx, "store_migrations_quarantine")
	if errors.Is(err, testdb.ErrUnavailable) {
		t.Skip("no database")
	}
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	goose.SetBaseFS(codnadb.Migrations)
	goose.SetLogger(goose.NopLogger())
	if err := goose.SetDialect("postgres"); err != nil {
		t.Fatal(err)
	}
	if err := goose.UpTo(db, codnadb.MigrationsDir, 4); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO users (id, email, name) VALUES ('0192aaaa-0000-7000-8000-00000000000a', 'o@x.test', 'O')`,
		`INSERT INTO documents (id, space, slug, title, content_hash, created_by, quarantined_at)
		 VALUES ('0192aaaa-0000-7000-8000-0000000000e1', 'wiki', 'held', 'Held', '\x00',
		         '0192aaaa-0000-7000-8000-00000000000a', now())`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if err := goose.DownTo(db, codnadb.MigrationsDir, 3); err == nil {
		t.Fatal("00004 went down over a quarantined document")
	}
	if _, err := db.ExecContext(ctx, `UPDATE documents SET quarantined_at = NULL`); err != nil {
		t.Fatal(err)
	}
	if err := goose.DownTo(db, codnadb.MigrationsDir, 3); err != nil {
		t.Fatalf("00004 down once nothing is held: %v", err)
	}
}

// Migration 00008 adds folder shares and lets a grant say it was made by one.
// Its Down rewrites rows -- those grants become direct ones, keeping the
// access without the rule behind it -- so it gets its own round trip.
func TestMigration00008RoundTrip(t *testing.T) {
	ctx := context.Background()
	dsn, err := testdb.Empty(ctx, "store_migrations_8")
	if errors.Is(err, testdb.ErrUnavailable) {
		t.Skip("no database")
	}
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	goose.SetBaseFS(codnadb.Migrations)
	goose.SetLogger(goose.NopLogger())
	if err := goose.SetDialect("postgres"); err != nil {
		t.Fatal(err)
	}
	migrate := func(up bool, version int64) {
		t.Helper()
		var err error
		if up {
			err = goose.UpTo(db, codnadb.MigrationsDir, version)
		} else {
			err = goose.DownTo(db, codnadb.MigrationsDir, version)
		}
		if err != nil {
			t.Fatalf("migrate to %d: %v", version, err)
		}
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	one := func(query string, args ...any) string {
		t.Helper()
		var out sql.NullString
		if err := db.QueryRowContext(ctx, query, args...).Scan(&out); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		return out.String
	}

	const (
		owner = "0192bbbb-0000-7000-8000-00000000000a"
		j     = "0192bbbb-0000-7000-8000-00000000000b"
		doc   = "0192bbbb-0000-7000-8000-0000000000e1"
	)
	migrate(true, 7)
	exec(`INSERT INTO users (id, email, name) VALUES ($1, 'owner@example.com', 'Owner'), ($2, 'j@example.com', 'J')`, owner, j)
	exec(`INSERT INTO documents (id, space, path, slug, title, content, content_hash, created_by)
	      VALUES ($1, 'wiki', 'se', 'offer', 'Offer', '# Offer', '\x00', $2)`, doc, owner)

	migrate(true, 8)
	exec(`INSERT INTO folder_shares (id, owner_id, space, path, principal_type, principal_id, permission)
	      VALUES (gen_random_uuid(), $1, 'wiki', 'se', 'user', $2, 'write')`, owner, j)
	exec(`INSERT INTO document_access (id, document_id, principal_type, principal_id, permission, grant_reason)
	      VALUES (gen_random_uuid(), $1, 'user', $2, 'write', 'folder')`, doc, j)

	migrate(false, 7)
	if got := one(`SELECT grant_reason || ' ' || permission FROM document_access WHERE document_id = $1`, doc); got != "direct write" {
		t.Errorf("after Down the grant is %q, want the same access as a direct grant", got)
	}
	if got := one(`SELECT to_regclass('folder_shares')::text`); got != "" {
		t.Errorf("folder_shares survived Down: %q", got)
	}

	migrate(true, 8)
	exec(`INSERT INTO document_access (id, document_id, principal_type, principal_id, grant_reason)
	      VALUES (gen_random_uuid(), $1, 'group', '00000000-0000-0000-0000-000000000002', 'folder')`, doc)
}

// Migration 00009 is the first to take something away: users.role and its
// type. Its Down brings the column back with everyone a member and management
// the admin 00002 made it, so it gets its own round trip.
func TestMigration00009RoundTrip(t *testing.T) {
	ctx := context.Background()
	dsn, err := testdb.Empty(ctx, "store_migrations_9")
	if errors.Is(err, testdb.ErrUnavailable) {
		t.Skip("no database")
	}
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	goose.SetBaseFS(codnadb.Migrations)
	goose.SetLogger(goose.NopLogger())
	if err := goose.SetDialect("postgres"); err != nil {
		t.Fatal(err)
	}
	migrate := func(up bool, version int64) {
		t.Helper()
		var err error
		if up {
			err = goose.UpTo(db, codnadb.MigrationsDir, version)
		} else {
			err = goose.DownTo(db, codnadb.MigrationsDir, version)
		}
		if err != nil {
			t.Fatalf("migrate to %d: %v", version, err)
		}
	}
	one := func(query string, args ...any) string {
		t.Helper()
		var out sql.NullString
		if err := db.QueryRowContext(ctx, query, args...).Scan(&out); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		return out.String
	}

	const person = "0192cccc-0000-7000-8000-00000000000a"
	migrate(true, 8)
	if _, err := db.ExecContext(ctx, `INSERT INTO users (id, email, name, role) VALUES ($1, 'p@example.com', 'P', 'admin')`, person); err != nil {
		t.Fatal(err)
	}

	migrate(true, 9)
	if got := one(`SELECT count(*) FROM information_schema.columns WHERE table_name = 'users' AND column_name = 'role'`); got != "0" {
		t.Errorf("users.role survived Up")
	}
	if got := one(`SELECT to_regtype('user_role')::text`); got != "" {
		t.Errorf("user_role survived Up: %q", got)
	}

	migrate(false, 8)
	if got := one(`SELECT role FROM users WHERE id = $1`, person); got != "member" {
		t.Errorf("after Down a person is %q, want member", got)
	}
	if got := one(`SELECT role FROM users WHERE kind = 'management'`); got != "admin" {
		t.Errorf("after Down management is %q, want the admin 00002 made it", got)
	}
	migrate(true, 9)
}

// Migration 00011 counts the sign-ins the sessions table still remembers --
// people's, never management's -- and says when counting began; Down takes
// all of it away again.
func TestMigration00011RoundTrip(t *testing.T) {
	ctx := context.Background()
	dsn, err := testdb.Empty(ctx, "store_migrations_11")
	if errors.Is(err, testdb.ErrUnavailable) {
		t.Skip("no database")
	}
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	goose.SetBaseFS(codnadb.Migrations)
	goose.SetLogger(goose.NopLogger())
	if err := goose.SetDialect("postgres"); err != nil {
		t.Fatal(err)
	}
	migrate := func(up bool, version int64) {
		t.Helper()
		var err error
		if up {
			err = goose.UpTo(db, codnadb.MigrationsDir, version)
		} else {
			err = goose.DownTo(db, codnadb.MigrationsDir, version)
		}
		if err != nil {
			t.Fatalf("migrate to %d: %v", version, err)
		}
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	one := func(query string, args ...any) string {
		t.Helper()
		var out sql.NullString
		if err := db.QueryRowContext(ctx, query, args...).Scan(&out); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		return out.String
	}

	const (
		ana = "0192cccc-0000-7000-8000-00000000000a"
		ben = "0192cccc-0000-7000-8000-00000000000b"
	)
	migrate(true, 10)
	exec(`INSERT INTO users (id, email, name) VALUES ($1, 'ana@example.com', 'Ana'), ($2, 'ben@example.com', 'Ben')`, ana, ben)
	exec(`INSERT INTO sessions (id, user_id, expires_at, created_at) VALUES
	        ('a1', $1, now() + interval '14 days', '2026-10-14 08:00Z'),
	        ('a2', $1, now() + interval '14 days', '2026-10-14 17:30Z'),
	        ('a3', $1, now() + interval '14 days', '2026-10-12 09:00Z'),
	        ('b1', $2, now() + interval '14 days', '2026-10-13 23:59Z')`, ana, ben)

	migrate(true, 11)
	got := one(`SELECT string_agg(u.name || ' ' || d.day || ' ' || d.count || ' ' || to_char(d.last_at AT TIME ZONE 'UTC', 'HH24:MI'), ', ' ORDER BY u.name, d.day)
	            FROM usage_daily d JOIN users u ON u.id = d.user_id WHERE d.activity = 'sign_in'`)
	if want := "Ana 2026-10-12 1 09:00, Ana 2026-10-14 2 17:30, Ben 2026-10-13 1 23:59"; got != want {
		t.Errorf("sign-ins counted from the sessions:\n got %s\nwant %s", got, want)
	}
	if since := one(`SELECT value FROM settings WHERE key = 'usage_counted_since'`); since == "" {
		t.Error("the migration does not say when counting began")
	}

	migrate(false, 10)
	if got := one(`SELECT to_regclass('usage_daily')::text`); got != "" {
		t.Errorf("usage_daily survived Down: %q", got)
	}
	if got := one(`SELECT count(*)::text FROM settings WHERE key = 'usage_counted_since'`); got != "0" {
		t.Error("when counting began survived Down")
	}
	migrate(true, 11)
}
