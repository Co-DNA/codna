package automation_test

import (
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/automation"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/outbox"
	"github.com/Co-DNA/codna/internal/sharing"
)

// An automation triggered by a share is told who received it: that is the
// fact it reacts to ("welcome whoever was given the onboarding page"). The
// event once named nobody, and every script saw recipient as null.
func TestAnAccessTriggeredScriptIsToldItsRecipient(t *testing.T) {
	reset(t)
	dana := newActor(t, "dana")
	newActor(t, "sam")
	doc := newDoc(t, dana, "Onboarding")

	a := register(t, dana, automation.Input{
		Triggers: []string{"access.granted", "access.revoked"},
		Script: `export default function ({ event, recipient, actions }) {
			actions.log(event.type + ' ' + (recipient ? recipient.email : 'nobody'))
		}`,
	})
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	worker := outbox.New(st, []outbox.Consumer{
		automation.NewConsumer(st, docs, runner, authSvc, quiet),
	}, outbox.WithLogger(quiet))
	drain := func() {
		t.Helper()
		for range 10 {
			if n, err := worker.DrainOnce(ctx()); err != nil {
				t.Fatal(err)
			} else if n == 0 {
				return
			}
		}
	}
	drain() // the document's own creation

	if _, err := shares.Share(ctx(), dana, sharing.ShareRequest{
		DocumentRefs: []string{doc.ID.String()}, Recipient: "sam@codna.test",
		Permission: domain.PermissionRead,
	}); err != nil {
		t.Fatalf("share: %v", err)
	}
	if err := shares.Revoke(ctx(), dana, doc.ID.String(), "sam@codna.test"); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	drain()

	runs, err := svc.Runs(ctx(), dana, a.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	var logs []string
	for _, r := range runs {
		logs = append(logs, r.Logs)
	}
	all := strings.Join(logs, "\n")
	for _, want := range []string{"access.granted sam@codna.test", "access.revoked sam@codna.test"} {
		if !strings.Contains(all, want) {
			t.Errorf("no run logged %q; runs logged:\n%s", want, all)
		}
	}
}
