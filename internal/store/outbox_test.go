package store_test

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// The outbox invariant: a change and the event describing it commit together
// or not at all. A consumer can never see an event for a change that was
// rolled back.
func TestOutboxEventCommitsWithItsChange(t *testing.T) {
	reset(t)
	author := newUser(t, "author")

	err := testStore.Tx(ctx(), func(q *sqlcgen.Queries) error {
		doc, err := q.CreateDocument(ctx(), sqlcgen.CreateDocumentParams{
			ID: uuid.New(), Space: sqlcgen.SpaceWiki, Slug: "doomed",
			Title: "x", FrontmatterExtra: []byte(`{}`), Tags: []string{},
			Status: sqlcgen.DocumentStatusActive, ContentHash: []byte{1}, CreatedBy: author.ID,
		})
		if err != nil {
			return err
		}
		if _, err := q.AppendEvent(ctx(), sqlcgen.AppendEventParams{
			ID: uuid.New(), EventType: "document.created", SubjectType: "document",
			DocumentID: &doc.ID, ActorID: &author.ID, Payload: []byte(`{}`),
		}); err != nil {
			return err
		}
		return errTest // roll the whole thing back
	})
	if err == nil {
		t.Fatal("expected failure")
	}

	n, err := testStore.CountUnprocessedEvents(ctx())
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("%d events survived a rolled-back transaction", n)
	}
}

// SKIP LOCKED is what lets several replicas drain the outbox at once. Two
// concurrent claimers must never receive the same event.
func TestConcurrentClaimersNeverOverlap(t *testing.T) {
	reset(t)
	author := newUser(t, "author")

	const total = 60
	for range total {
		if _, err := testStore.AppendEvent(ctx(), sqlcgen.AppendEventParams{
			ID: uuid.New(), EventType: "document.updated", SubjectType: "document",
			ActorID: &author.ID, Payload: []byte(`{}`),
		}); err != nil {
			t.Fatal(err)
		}
	}

	const workers = 6
	var (
		mu      sync.Mutex
		claimed = map[uuid.UUID]int{}
		wg      sync.WaitGroup
	)
	for w := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			workerName := fmt.Sprintf("worker-%d", w)
			for {
				rows, err := testStore.ClaimEvents(ctx(), sqlcgen.ClaimEventsParams{
					MaxAttempts: 5, BatchSize: 7,
					WorkerID: ptr(workerName), Lease: interval(5 * time.Minute),
				})
				if err != nil || len(rows) == 0 {
					return
				}
				mu.Lock()
				for _, r := range rows {
					claimed[r.ID]++
					// Mark processed so the next pass does not re-claim it.
					_ = testStore.MarkEventProcessed(ctx(), r.ID)
				}
				mu.Unlock()
			}
		}()
	}
	wg.Wait()

	if len(claimed) != total {
		t.Errorf("claimed %d distinct events, want %d", len(claimed), total)
	}
	for id, count := range claimed {
		if count > 1 {
			t.Errorf("event %s was claimed %d times; SKIP LOCKED is not doing its job", id, count)
		}
	}
}

// An event that keeps failing must stop being retried but must not be dropped:
// a missing index entry or notification needs to stay visible.
func TestEventsDeadLetterRatherThanDisappear(t *testing.T) {
	reset(t)
	author := newUser(t, "author")

	ev, err := testStore.AppendEvent(ctx(), sqlcgen.AppendEventParams{
		ID: uuid.New(), EventType: "document.created", SubjectType: "document",
		ActorID: &author.ID, Payload: []byte(`{}`),
	})
	if err != nil {
		t.Fatal(err)
	}

	const maxAttempts = 3
	for range maxAttempts {
		rows, err := testStore.ClaimEvents(ctx(), sqlcgen.ClaimEventsParams{
			MaxAttempts: maxAttempts, BatchSize: 10,
			WorkerID: ptr("test"), Lease: interval(5 * time.Minute),
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 1 {
			t.Fatalf("claimed %d events, want 1", len(rows))
		}
		if err := testStore.MarkEventFailed(ctx(), sqlcgen.MarkEventFailedParams{
			ID: ev.ID, LastError: ptr("consumer exploded"),
		}); err != nil {
			t.Fatal(err)
		}
	}

	// Exhausted: no longer claimed.
	rows, err := testStore.ClaimEvents(ctx(), sqlcgen.ClaimEventsParams{
		MaxAttempts: maxAttempts, BatchSize: 10,
		WorkerID: ptr("test"), Lease: interval(5 * time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 0 {
		t.Errorf("claimed %d events past the attempt limit", len(rows))
	}

	// But still present and findable.
	dead, err := testStore.DeadLetteredEvents(ctx(), sqlcgen.DeadLetteredEventsParams{
		MaxAttempts: maxAttempts, RowLimit: 10,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(dead) != 1 || dead[0].ID != ev.ID {
		t.Errorf("dead-lettered events = %+v, want the failed one", dead)
	}
	if dead[0].LastError == nil || *dead[0].LastError != "consumer exploded" {
		t.Error("the failure reason was not retained")
	}
}

// The scheduler claims due automations with SKIP LOCKED so several replicas
// neither double-fire a tick nor drop one.
func TestScheduledAutomationFiresOnce(t *testing.T) {
	reset(t)
	owner := newUser(t, "owner")

	due := time.Now().Add(-time.Minute)
	if _, err := testStore.CreateAutomation(ctx(), sqlcgen.CreateAutomationParams{
		ID: uuid.New(), Name: "weekly sweep", Kind: sqlcgen.AutomationKindSchedule,
		Enabled: true, TriggerEvents: []string{}, Scope: []byte(`{}`),
		Schedule: ptr("0 9 * * 1"), Timezone: "Asia/Tbilisi", NextRunAt: &due,
		Script: "export default function(){}", ScriptHash: []byte{1}, OwnerID: owner.ID,
	}); err != nil {
		t.Fatalf("create automation: %v", err)
	}

	// The claim is a transaction rather than one statement, because the next
	// run time comes from a cron expression and cannot be computed in SQL.
	// Locking and advancing in separate transactions would leave the row due
	// in between, which is exactly what several replicas would find.
	next := time.Now().Add(7 * 24 * time.Hour)
	var (
		mu    sync.Mutex
		wins  int
		wg    sync.WaitGroup
		races = 8
	)
	for range races {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := testStore.Tx(ctx(), func(q *sqlcgen.Queries) error {
				row, err := q.LockDueAutomation(ctx())
				if err != nil {
					return err
				}
				if err := q.AdvanceSchedule(ctx(), sqlcgen.AdvanceScheduleParams{
					ID: row.ID, NextRunAt: &next,
				}); err != nil {
					return err
				}
				mu.Lock()
				wins++
				mu.Unlock()
				return nil
			})
			_ = err
		}()
	}
	wg.Wait()

	if wins != 1 {
		t.Errorf("%d replicas claimed the same tick, want exactly 1", wins)
	}

	n, err := testStore.DueAutomationCount(ctx())
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("automation still due after being claimed (count=%d)", n)
	}
}

// Event-driven automations are matched by trigger and pre-filtered by scope in
// SQL, so the sandbox is never started for an event the script would ignore.
func TestAutomationTriggerMatching(t *testing.T) {
	reset(t)
	owner := newUser(t, "owner")

	create := func(name string, triggers []string, scope string) {
		t.Helper()
		if _, err := testStore.CreateAutomation(ctx(), sqlcgen.CreateAutomationParams{
			ID: uuid.New(), Name: name, Kind: sqlcgen.AutomationKindEvent, Enabled: true,
			TriggerEvents: triggers, Scope: []byte(scope), Timezone: "UTC",
			Script: "export default function(){}", ScriptHash: []byte{1}, OwnerID: owner.ID,
		}); err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
	}

	create("any update", []string{"document.updated"}, `{}`)
	create("wiki only", []string{"document.updated"}, `{"space":"wiki"}`)
	create("ops paths", []string{"document.updated"}, `{"pathPrefix":"ops"}`)
	create("on share", []string{"access.granted"}, `{}`)

	match := func(eventType, space, path string) []string {
		t.Helper()
		rows, err := testStore.MatchingAutomations(ctx(), sqlcgen.MatchingAutomationsParams{
			EventType: eventType, Space: &space, DocPath: &path,
		})
		if err != nil {
			t.Fatalf("match: %v", err)
		}
		return slugsOf(rows, func(a sqlcgen.Automation) string { return a.Name })
	}

	assertSlugs(t, match("document.updated", "wiki", "ops/runbooks"),
		[]string{"any update", "wiki only", "ops paths"})
	assertSlugs(t, match("document.updated", "output", "reports"),
		[]string{"any update"})
	assertSlugs(t, match("access.granted", "wiki", ""),
		[]string{"on share"})
	assertSlugs(t, match("document.deleted", "wiki", ""), []string{})
}

// "What was I given access to recently?" must not announce access that has
// since been revoked. The event log is append-only, so the grant is still in it.
func TestRecentGrantsExcludeRevoked(t *testing.T) {
	reset(t)
	author := newUser(t, "author")
	recipient := newUser(t, "recipient")

	kept := newDoc(t, author.ID, "wiki:kept")
	revoked := newDoc(t, author.ID, "wiki:revoked")
	deleted := newDoc(t, author.ID, "wiki:deleted")

	for _, d := range []sqlcgen.Document{kept, revoked, deleted} {
		grantTo(t, d, sqlcgen.PrincipalTypeUser, recipient.ID, sqlcgen.PermissionRead, author.ID)
	}

	if _, err := testStore.RevokeAccess(ctx(), sqlcgen.RevokeAccessParams{
		DocumentID: revoked.ID, PrincipalType: sqlcgen.PrincipalTypeUser, PrincipalID: recipient.ID,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := testStore.SoftDeleteDocument(ctx(), sqlcgen.SoftDeleteDocumentParams{
		ID: deleted.ID, UpdatedBy: &author.ID, Retention: interval(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}

	rows, err := testStore.RecentGrantsForUser(ctx(), sqlcgen.RecentGrantsForUserParams{
		UserID: recipient.ID, Since: time.Now().Add(-time.Hour), RowLimit: 50,
	})
	if err != nil {
		t.Fatalf("recent grants: %v", err)
	}
	assertSlugs(t, slugsOf(rows, func(r sqlcgen.RecentGrantsForUserRow) string { return r.Slug }),
		[]string{"kept"})
}

// "Shared with you recently" is newest first, and a limit drops the oldest
// grants. Keeping one grant per document sorts by document, and ids are
// time-ordered, so without re-sorting the list ran from the oldest document
// to the newest -- and a limit cut off the newest grants.
func TestRecentGrantsAreNewestFirst(t *testing.T) {
	reset(t)
	author := newUser(t, "author")
	recipient := newUser(t, "recipient")

	// Made in this order, so their ids sort in it too.
	first := newDoc(t, author.ID, "wiki:first")
	second := newDoc(t, author.ID, "wiki:second")
	third := newDoc(t, author.ID, "wiki:third")

	// Shared in another order, and the second twice: a document shared again
	// counts from its latest grant.
	for _, d := range []sqlcgen.Document{second, third, first, second} {
		grantTo(t, d, sqlcgen.PrincipalTypeUser, recipient.ID, sqlcgen.PermissionRead, author.ID)
	}

	recent := func(limit int32) string {
		t.Helper()
		rows, err := testStore.RecentGrantsForUser(ctx(), sqlcgen.RecentGrantsForUserParams{
			UserID: recipient.ID, Since: time.Now().Add(-time.Hour), RowLimit: limit,
		})
		if err != nil {
			t.Fatalf("recent grants: %v", err)
		}
		return fmt.Sprint(slugsOf(rows, func(r sqlcgen.RecentGrantsForUserRow) string { return r.Slug }))
	}
	if got := recent(50); got != "[second first third]" {
		t.Errorf("recent grants = %s, want [second first third]: newest first", got)
	}
	if got := recent(2); got != "[second first]" {
		t.Errorf("two recent grants = %s, want [second first]: the newest two", got)
	}
}

// The lease is what makes a claim durable past the claiming statement, and
// expiring it is what stops a dead worker's events being stranded forever.
func TestClaimLease(t *testing.T) {
	reset(t)
	author := newUser(t, "author")
	if _, err := testStore.AppendEvent(ctx(), sqlcgen.AppendEventParams{
		ID: uuid.New(), EventType: "document.created", SubjectType: "document",
		ActorID: &author.ID, Payload: []byte(`{}`),
	}); err != nil {
		t.Fatal(err)
	}

	claim := func(lease time.Duration) int {
		t.Helper()
		rows, err := testStore.ClaimEvents(ctx(), sqlcgen.ClaimEventsParams{
			MaxAttempts: 10, BatchSize: 10,
			WorkerID: ptr("w"), Lease: interval(lease),
		})
		if err != nil {
			t.Fatal(err)
		}
		return len(rows)
	}

	if n := claim(5 * time.Minute); n != 1 {
		t.Fatalf("first claim got %d events, want 1", n)
	}
	// Still unprocessed, but held: a second worker must not pick it up.
	if n := claim(5 * time.Minute); n != 0 {
		t.Errorf("an in-flight event was re-claimed %d times while leased", n)
	}
	// A negative lease makes every claim look expired, standing in for a
	// worker that died holding it.
	if n := claim(-time.Second); n != 1 {
		t.Errorf("expired lease returned %d events, want 1 -- a dead worker's events must be retried", n)
	}
}
