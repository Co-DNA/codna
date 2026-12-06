package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
)

// /readyz says which dependency is down, not why: anyone who reaches the
// instance can ask it, and the reason names the database's address and
// account. The reason goes to the log.
func TestReadinessSaysWhatIsDownButNotWhy(t *testing.T) {
	var logged bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logged, nil))
	ready, checks := readyChecks(context.Background(), log, map[string]func(context.Context) error{
		"postgres": func(context.Context) error {
			return errors.New(`failed to connect to user=codna database=codna: 10.0.0.5:5432: connection refused`)
		},
		"typesense": func(context.Context) error { return nil },
	})
	if ready || checks["postgres"] != "unavailable" || checks["typesense"] != "ok" {
		t.Fatalf("ready %v, checks %v", ready, checks)
	}
	if !strings.Contains(logged.String(), "10.0.0.5:5432") {
		t.Errorf("the reason was not logged: %s", logged.String())
	}
}
