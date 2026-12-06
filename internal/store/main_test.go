package store_test

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/testdb"
)

// Integration tests run against a real Postgres. The behaviour worth testing
// here -- recursive CTEs, partial unique indexes, SKIP LOCKED, array
// containment -- has no meaningful in-memory equivalent, so mocking the
// database would only test the mock.
//
//	make up
//	go test ./internal/store/
//
// Each test package gets its own database (see internal/testdb), because
// `go test ./...` runs packages in parallel and they would otherwise truncate
// each other's rows. Without a reachable Postgres these tests skip.

var testStore *store.Store

func TestMain(m *testing.M) {
	st, err := testdb.Open(context.Background(), "store")
	if err != nil {
		fmt.Fprintf(os.Stderr, "skipping store tests: %v\n", err)
		os.Exit(0)
	}
	testStore = st
	code := m.Run()
	st.Close()
	os.Exit(code)
}

func reset(t *testing.T) {
	t.Helper()
	if err := testdb.Reset(context.Background(), testStore); err != nil {
		t.Fatalf("reset: %v", err)
	}
}
