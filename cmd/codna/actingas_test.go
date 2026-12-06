package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Co-DNA/codna/internal/testdb"
)

// A command on the host that acts as a person, exporting what they read,
// importing or ingesting as them, is on the management audit each time,
// naming the person, as `export --all` is: whoever runs it can act as
// anyone, and that should not go unrecorded.
func TestActingAsAPersonIsAudited(t *testing.T) {
	ctx := context.Background()
	st, err := testdb.Open(ctx, "cmd_codna")
	if errors.Is(err, testdb.ErrUnavailable) {
		t.Skip("postgres unavailable")
	}
	if err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	defer st.Close()
	if err := testdb.Reset(ctx, st); err != nil {
		t.Fatalf("reset: %v", err)
	}
	if err := testdb.Person(ctx, st, "dana@codna.test", "Dana"); err != nil {
		t.Fatal(err)
	}
	dsn, err := testdb.DSN("cmd_codna")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("DATABASE_URL", dsn)
	t.Setenv("CODNA_STORAGE_PATH", t.TempDir())
	// The configuration asks for a search key; these commands never search.
	if os.Getenv("TYPESENSE_API_KEY") == "" {
		t.Setenv("TYPESENSE_API_KEY", "unused-by-these-commands")
	}

	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "handbook.txt"), []byte("the handbook\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ingestDir(ctx, []string{"--as", "dana@codna.test", src}); err != nil {
		t.Fatalf("ingest: %v", err)
	}
	tree := filepath.Join(t.TempDir(), "tree")
	if err := os.MkdirAll(filepath.Join(tree, "wiki"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tree, "wiki", "leave.md"), []byte("# Leave\n\nTwenty days.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := importTree(ctx, []string{"--as", "dana@codna.test", "--dry-run", tree}); err != nil {
		t.Fatalf("import, dry run: %v", err)
	}
	if err := importTree(ctx, []string{"--as", "dana@codna.test", tree}); err != nil {
		t.Fatalf("import: %v", err)
	}
	if err := exportTree(ctx, []string{"--as", "dana@codna.test", "--out", filepath.Join(t.TempDir(), "out")}); err != nil {
		t.Fatalf("export: %v", err)
	}

	rows, err := st.Pool().Query(ctx, `SELECT a.action, a.via, u.email, a.details FROM management_audit a
		JOIN users u ON u.id = a.target_user_id ORDER BY a.created_at`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var action, via, email string
		var details []byte
		if err := rows.Scan(&action, &via, &email, &details); err != nil {
			t.Fatal(err)
		}
		var d map[string]any
		_ = json.Unmarshal(details, &d)
		if via != "cli" || email != "dana@codna.test" {
			t.Errorf("%s recorded via %s for %s", action, via, email)
		}
		switch action {
		case "ingest.as":
			if d["ingested"] != float64(1) {
				t.Errorf("ingest.as details: %v", d)
			}
		case "import.as":
			if d["created"] != float64(1) {
				t.Errorf("import.as details: %v", d)
			}
		case "export.as":
			if d["documents"] != float64(2) {
				t.Errorf("export.as details: %v", d)
			}
		}
		got = append(got, action)
	}
	want := []string{"ingest.as", "import.as", "export.as"}
	if len(got) != len(want) {
		t.Fatalf("audited %v, want %v (a dry run records nothing)", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("audited %v, want %v", got, want)
			break
		}
	}
}
