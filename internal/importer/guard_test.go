package importer

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// An import whose archive trips a parser into a panic fails, with the panic
// in the log, instead of stopping the server.
func TestAnImportThatPanicsFailsAndTheServerGoesOn(t *testing.T) {
	var logged bytes.Buffer
	err := guarded(slog.New(slog.NewTextHandler(&logged, nil)), uuid.New(), func() error {
		var m map[string]int
		m["x"]++ // a nil map write, as a parser might do on a malformed file
		return nil
	})
	if err == nil {
		t.Fatal("a panicking import did not fail")
	}
	if !strings.Contains(problem(err), "internal error") {
		t.Errorf("the import says %q", problem(err))
	}
	if !strings.Contains(logged.String(), "panic") {
		t.Errorf("the panic was not logged: %s", logged.String())
	}
}
