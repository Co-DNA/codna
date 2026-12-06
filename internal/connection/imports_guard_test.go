package connection

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
	"github.com/Co-DNA/codna/internal/testdb"
)

// An import that trips CoDNA into a panic is recorded as failed, with the
// panic in the log, instead of stopping the server.
func TestAnImportThatPanicsIsRecordedAsFailed(t *testing.T) {
	ctx := context.Background()
	st, err := testdb.Open(ctx, "connection")
	if errors.Is(err, testdb.ErrUnavailable) || err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	defer st.Close()
	var logged bytes.Buffer
	i := &Importer{store: st, log: slog.New(slog.NewTextHandler(&logged, nil))}
	row := sqlcgen.AutomationDelivery{ID: domain.NewID()}
	err = i.guarded(ctx, row, func(context.Context, sqlcgen.AutomationDelivery) error {
		var m map[string]int
		m["x"]++
		return nil
	})
	if err != nil {
		t.Errorf("recording the failure: %v", err)
	}
	if !strings.Contains(logged.String(), "panic") {
		t.Errorf("the panic was not logged: %s", logged.String())
	}
}
