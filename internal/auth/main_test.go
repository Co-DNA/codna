package auth_test

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/testdb"
)

var st *store.Store

func TestMain(m *testing.M) {
	s, err := testdb.Open(context.Background(), "auth")
	if err != nil {
		fmt.Fprintf(os.Stderr, "skipping database-backed auth tests: %v\n", err)
		// Password tests need no database, so still run them.
		os.Exit(m.Run())
	}
	st = s
	code := m.Run()
	s.Close()
	os.Exit(code)
}

func ctx() context.Context { return context.Background() }

func reset(t *testing.T) {
	t.Helper()
	if st == nil {
		t.Skip("no database")
	}
	if err := testdb.Reset(ctx(), st); err != nil {
		t.Fatalf("reset: %v", err)
	}
}
