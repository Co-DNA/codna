package live_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/live"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
	"github.com/Co-DNA/codna/internal/testdb"
)

// The hub against real Postgres: the triggers in migration 00007 say what
// changed, and the hub has to wake exactly the people it was for. A page
// woken for nothing costs a refresh; a page not woken shows a share late, or
// -- worse -- someone else's page is woken, which is what these guard.

var st *store.Store

func TestMain(m *testing.M) {
	s, err := testdb.Open(context.Background(), "live")
	if err != nil {
		fmt.Fprintf(os.Stderr, "skipping live tests: %v\n", err)
		os.Exit(0)
	}
	st = s
	code := m.Run()
	s.Close()
	os.Exit(code)
}

func ctx() context.Context { return context.Background() }

// start resets the database and runs a hub until the test ends, returning it
// once it is listening: a signal sent before then is not heard by anyone.
func start(t *testing.T) *live.Hub {
	t.Helper()
	if err := testdb.Reset(ctx(), st); err != nil {
		t.Fatalf("reset: %v", err)
	}
	hub := live.New(st, live.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	runCtx, stop := context.WithCancel(ctx())
	go hub.Run(runCtx)
	t.Cleanup(func() {
		stop()
		<-hub.Done()
	})
	select {
	case <-hub.Listening():
	case <-time.After(5 * time.Second):
		t.Fatal("the hub never started listening")
	}
	return hub
}

func person(t *testing.T, name string) domain.Actor {
	t.Helper()
	u, err := st.CreateUser(ctx(), sqlcgen.CreateUserParams{
		ID: domain.NewID(), Email: name + "@codna.test", Name: name,
	})
	if err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
	return domain.Actor{ID: u.ID, Email: u.Email, Name: name, GroupIDs: []uuid.UUID{domain.EveryoneGroupID}}
}

func page(t *testing.T, owner domain.Actor, title string) document.Document {
	t.Helper()
	d, err := document.New(st).Create(ctx(), owner, document.CreateInput{
		Space: domain.SpaceWiki, Title: title, Content: "# " + title + "\n",
	})
	if err != nil {
		t.Fatalf("create %s: %v", title, err)
	}
	return d
}

func grant(t *testing.T, q *sqlcgen.Queries, doc uuid.UUID, kind sqlcgen.PrincipalType, to uuid.UUID, perm sqlcgen.Permission) {
	t.Helper()
	if _, err := q.GrantAccess(ctx(), sqlcgen.GrantAccessParams{
		ID: domain.NewID(), DocumentID: doc, PrincipalType: kind, PrincipalID: to,
		Permission: perm, GrantReason: "direct",
	}); err != nil {
		t.Fatalf("grant: %v", err)
	}
}

func notify(t *testing.T, to uuid.UUID) sqlcgen.Notification {
	t.Helper()
	n, err := st.CreateNotification(ctx(), sqlcgen.CreateNotificationParams{
		ID: domain.NewID(), RecipientID: to, Type: "test.sentinel", SubjectType: "test",
		Payload: json.RawMessage(`{}`),
	})
	if err != nil {
		t.Fatalf("notify: %v", err)
	}
	return n
}

// hears waits for a subscription to be told something, and checks what. A
// wake-up with nothing to take is the hub's, not news, and is passed over.
func hears(t *testing.T, sub *live.Subscription, who string, want ...string) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case <-sub.Changed():
		case <-deadline:
			t.Fatalf("%s heard nothing, want %v", who, want)
		}
		got := sub.Take()
		if len(got) == 0 {
			continue
		}
		if !slices.Equal(got, want) {
			t.Fatalf("%s heard %v, want %v", who, got, want)
		}
		return
	}
}

// hearsOnlyThe proves a subscription was not told about what came before: a
// notification of its own is raised, and the first thing it hears must be
// that alone. Signals arrive in the order their transactions committed, so
// anything meant for it earlier would be heard first, or with it.
func hearsOnlyThe(t *testing.T, sub *live.Subscription, who string, id uuid.UUID) {
	t.Helper()
	notify(t, id)
	hears(t, sub, who, live.Inbox)
}

// quiet waits until a subscription has heard whatever was said before, and
// forgets it: a notification of its own is raised, and everything up to and
// with it is passed over. A creator subscribing just after making pages may
// or may not hear them yet; afterwards, it has.
func quiet(t *testing.T, sub *live.Subscription, id uuid.UUID) {
	t.Helper()
	notify(t, id)
	deadline := time.After(5 * time.Second)
	for {
		select {
		case <-sub.Changed():
		case <-deadline:
			t.Fatal("never heard its own notification")
		}
		if slices.Contains(sub.Take(), live.Inbox) {
			return
		}
	}
}

func TestAGrantReachesItsPersonAndNobodyElse(t *testing.T) {
	hub := start(t)
	owner, dana, ana := person(t, "owner"), person(t, "dana"), person(t, "ana")
	doc := page(t, owner, "Runbook")
	toDana, toAna := hub.Subscribe(dana.ID), hub.Subscribe(ana.ID)
	defer toDana.Close()
	defer toAna.Close()

	grant(t, st.Queries, doc.ID, sqlcgen.PrincipalTypeUser, dana.ID, sqlcgen.PermissionRead)
	hears(t, toDana, "dana", live.Access)
	hearsOnlyThe(t, toAna, "ana", ana.ID)

	t.Run("and so does taking it away", func(t *testing.T) {
		if _, err := st.RevokeAccess(ctx(), sqlcgen.RevokeAccessParams{
			DocumentID: doc.ID, PrincipalType: sqlcgen.PrincipalTypeUser, PrincipalID: dana.ID,
		}); err != nil {
			t.Fatal(err)
		}
		hears(t, toDana, "dana", live.Access)
		hearsOnlyThe(t, toAna, "ana", ana.ID)
	})
}

func TestAGroupGrantReachesItsMembers(t *testing.T) {
	hub := start(t)
	owner, dana, ana := person(t, "owner"), person(t, "dana"), person(t, "ana")
	group, err := st.CreateGroup(ctx(), sqlcgen.CreateGroupParams{ID: domain.NewID(), Slug: "ops", Name: "Ops"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AddGroupMember(ctx(), sqlcgen.AddGroupMemberParams{GroupID: group.ID, UserID: dana.ID}); err != nil {
		t.Fatal(err)
	}
	doc := page(t, owner, "Runbook")
	toDana, toAna := hub.Subscribe(dana.ID), hub.Subscribe(ana.ID)
	defer toDana.Close()
	defer toAna.Close()

	grant(t, st.Queries, doc.ID, sqlcgen.PrincipalTypeGroup, group.ID, sqlcgen.PermissionRead)
	hears(t, toDana, "dana, in the group", live.Access)
	hearsOnlyThe(t, toAna, "ana, outside it", ana.ID)
}

// Everyone has no member rows -- every person is in it -- so a grant to it
// has to reach every open page without looking anybody up.
func TestAnEveryoneGrantReachesEveryone(t *testing.T) {
	hub := start(t)
	owner, dana, ana := person(t, "owner"), person(t, "dana"), person(t, "ana")
	doc := page(t, owner, "Handbook")
	toDana, toAna := hub.Subscribe(dana.ID), hub.Subscribe(ana.ID)
	defer toDana.Close()
	defer toAna.Close()

	grant(t, st.Queries, doc.ID, sqlcgen.PrincipalTypeGroup, domain.EveryoneGroupID, sqlcgen.PermissionRead)
	hears(t, toDana, "dana", live.Access)
	hears(t, toAna, "ana", live.Access)
}

func TestANotificationReachesItsRecipient(t *testing.T) {
	hub := start(t)
	dana, ana := person(t, "dana"), person(t, "ana")
	toDana, toAna := hub.Subscribe(dana.ID), hub.Subscribe(ana.ID)
	defer toDana.Close()
	defer toAna.Close()

	n := notify(t, dana.ID)
	hears(t, toDana, "dana", live.Inbox)
	hearsOnlyThe(t, toAna, "ana", ana.ID)

	// Read in one tab, the badge in the others goes down too.
	if err := st.MarkNotificationRead(ctx(), sqlcgen.MarkNotificationReadParams{ID: n.ID, RecipientID: dana.ID}); err != nil {
		t.Fatal(err)
	}
	hears(t, toDana, "dana, after reading it", live.Inbox)

	t.Run("every tab of the recipient's hears it", func(t *testing.T) {
		second := hub.Subscribe(dana.ID)
		defer second.Close()
		toDana.Take()
		notify(t, dana.ID)
		hears(t, toDana, "dana's first tab", live.Inbox)
		hears(t, second, "dana's second tab", live.Inbox)
	})
}

// A chat answer's state reaches its person (docs/adr/0070): starting,
// ending, waiting on them; a write that leaves the state alone says nothing.
func TestAChatAnswersStateReachesItsPerson(t *testing.T) {
	hub := start(t)
	dana, ana := person(t, "dana"), person(t, "ana")
	toDana, toAna := hub.Subscribe(dana.ID), hub.Subscribe(ana.ID)
	defer toDana.Close()
	defer toAna.Close()

	conv, err := st.CreateChatConversation(ctx(), sqlcgen.CreateChatConversationParams{ID: domain.NewID(), OwnerID: dana.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ClaimChatRun(ctx(), sqlcgen.ClaimChatRunParams{ID: conv.ID, Holder: "test", LeaseSeconds: 30}); err != nil {
		t.Fatal(err)
	}
	hears(t, toDana, "dana, as it starts", live.Chat)
	if _, err := st.RenewChatRun(ctx(), sqlcgen.RenewChatRunParams{ID: conv.ID, Holder: "test", LeaseSeconds: 30}); err != nil {
		t.Fatal(err)
	}
	if err := st.FinishChatRun(ctx(), sqlcgen.FinishChatRunParams{ID: conv.ID, Holder: "test", State: "waiting"}); err != nil {
		t.Fatal(err)
	}
	// Waiting on her is heard too.
	hears(t, toDana, "dana, as it waits on her", live.Chat)
	hearsOnlyThe(t, toAna, "ana", ana.ID)
}

// A proposed link raises no notification, and is decided by whoever can edit
// the page it is proposed into: its creator, and anyone it is shared with for
// writing -- not someone who can only read it.
func TestALinkProposedReachesWhoeverDecides(t *testing.T) {
	hub := start(t)
	owner, editor, reader := person(t, "owner"), person(t, "editor"), person(t, "reader")
	source, target := page(t, owner, "Source"), page(t, owner, "Target")
	toOwner, toEditor, toReader := hub.Subscribe(owner.ID), hub.Subscribe(editor.ID), hub.Subscribe(reader.ID)
	defer toOwner.Close()
	defer toEditor.Close()
	defer toReader.Close()
	quiet(t, toOwner, owner.ID) // the two pages made just now
	grant(t, st.Queries, source.ID, sqlcgen.PrincipalTypeUser, editor.ID, sqlcgen.PermissionWrite)
	grant(t, st.Queries, source.ID, sqlcgen.PrincipalTypeUser, reader.ID, sqlcgen.PermissionRead)
	hears(t, toEditor, "the editor, shared with", live.Access)
	hears(t, toReader, "the reader, shared with", live.Access)

	if _, err := st.CreateLinkSuggestion(ctx(), sqlcgen.CreateLinkSuggestionParams{
		ID: domain.NewID(), SourceID: source.ID, TargetID: target.ID, Reason: "agent_proposed",
	}); err != nil {
		t.Fatal(err)
	}
	hears(t, toOwner, "the owner", live.Inbox)
	hears(t, toEditor, "the editor", live.Inbox)
	hearsOnlyThe(t, toReader, "the reader", reader.ID)
}

// A bulk share is heard once, not once per document: Postgres drops a
// notification identical to one already sent in the same transaction, and
// the hub folds whatever arrives before a stream looks into one wake-up. A
// page told twenty times would refresh twenty times.
func TestABulkShareIsHeardOnce(t *testing.T) {
	hub := start(t)
	owner, dana := person(t, "owner"), person(t, "dana")
	var docs []uuid.UUID
	for i := range 20 {
		docs = append(docs, page(t, owner, fmt.Sprintf("Page %d", i)).ID)
	}
	toDana := hub.Subscribe(dana.ID)
	defer toDana.Close()

	if err := st.Tx(ctx(), func(q *sqlcgen.Queries) error {
		for _, id := range docs {
			grant(t, q, id, sqlcgen.PrincipalTypeUser, dana.ID, sqlcgen.PermissionRead)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	hears(t, toDana, "dana", live.Access)
	time.Sleep(500 * time.Millisecond)
	if again := toDana.Take(); len(again) != 0 {
		t.Errorf("dana heard again: %v", again)
	}
}

// Losing the connection loses whatever was said while nobody listened, so
// listening again tells everyone to look again -- and listening goes on.
func TestTheHubListensAgainAfterLosingItsConnection(t *testing.T) {
	hub := start(t)
	owner, dana := person(t, "owner"), person(t, "dana")
	doc := page(t, owner, "Runbook")
	toDana := hub.Subscribe(dana.ID)
	defer toDana.Close()

	var killed int
	if err := st.Pool().QueryRow(ctx(), `
		SELECT count(pg_terminate_backend(pid)) FROM pg_stat_activity
		 WHERE datname = current_database() AND query = 'LISTEN `+live.Channel+`'`).Scan(&killed); err != nil {
		t.Fatal(err)
	}
	if killed != 1 {
		t.Fatalf("terminated %d listeners, want 1", killed)
	}
	hears(t, toDana, "dana, once the hub is back", live.Access, live.Inbox, live.Chat)

	grant(t, st.Queries, doc.ID, sqlcgen.PrincipalTypeUser, dana.ID, sqlcgen.PermissionRead)
	hears(t, toDana, "dana, after", live.Access)
}

func TestAClosedSubscriptionIsForgotten(t *testing.T) {
	hub := start(t)
	dana := person(t, "dana")
	sub := hub.Subscribe(dana.ID)
	if n := hub.Subscribers(); n != 1 {
		t.Fatalf("subscribers = %d, want 1", n)
	}
	sub.Close()
	sub.Close()
	if n := hub.Subscribers(); n != 0 {
		t.Errorf("subscribers after close = %d, want 0", n)
	}
}

// A page made, moved, deleted or restored changes the lists that show it --
// the sidebar tree, Home, a folder -- so its creator's open tabs hear it, and
// so do those of whoever it is shared with; nobody else's. A page an agent or
// an automation makes shows up in a tab already open, not at the next reload.
func TestANewPageReachesItsCreator(t *testing.T) {
	hub := start(t)
	owner, dana, ana := person(t, "owner"), person(t, "dana"), person(t, "ana")
	toOwner, toDana, toAna := hub.Subscribe(owner.ID), hub.Subscribe(dana.ID), hub.Subscribe(ana.ID)
	defer toOwner.Close()
	defer toDana.Close()
	defer toAna.Close()

	doc := page(t, owner, "Runbook")
	hears(t, toOwner, "the owner", live.Access)
	hearsOnlyThe(t, toDana, "dana, not shared with", dana.ID)
	hearsOnlyThe(t, toAna, "ana", ana.ID)

	grant(t, st.Queries, doc.ID, sqlcgen.PrincipalTypeUser, dana.ID, sqlcgen.PermissionRead)
	hears(t, toDana, "dana, shared with", live.Access)
	docs := document.New(st)

	t.Run("and so does moving it, for whoever it is shared with too", func(t *testing.T) {
		if _, err := docs.Move(ctx(), owner, doc.ID.String(), domain.Address{
			Space: domain.SpaceWiki, Path: "ops", Slug: "runbook",
		}); err != nil {
			t.Fatalf("move: %v", err)
		}
		hears(t, toOwner, "the owner", live.Access)
		hears(t, toDana, "dana", live.Access)
		hearsOnlyThe(t, toAna, "ana", ana.ID)
	})

	t.Run("and deleting it, and restoring it", func(t *testing.T) {
		if err := docs.Delete(ctx(), owner, doc.ID.String()); err != nil {
			t.Fatal(err)
		}
		hears(t, toOwner, "the owner, as it goes", live.Access)
		hears(t, toDana, "dana, as it goes", live.Access)
		if _, err := docs.Restore(ctx(), owner, doc.ID.String()); err != nil {
			t.Fatal(err)
		}
		hears(t, toOwner, "the owner, as it comes back", live.Access)
		hears(t, toDana, "dana, as it comes back", live.Access)
	})

	// A save that leaves the title, the address and the tags as they were
	// changes nothing a list shows; the page itself hears it, if it is open.
	// Telling everyone it is shared with -- Everyone, for a handbook --
	// would refresh every open tab in the company at every save.
	t.Run("but not a save that changes nothing a list shows", func(t *testing.T) {
		content := "# Runbook\n\nStep one.\n"
		if _, err := docs.Update(ctx(), owner, doc.ID.String(), document.UpdateInput{Content: &content}); err != nil {
			t.Fatalf("update: %v", err)
		}
		hearsOnlyThe(t, toOwner, "the owner", owner.ID)
		hearsOnlyThe(t, toDana, "dana", dana.ID)
	})

	t.Run("while a new title is shown, and so heard", func(t *testing.T) {
		title := "Runbook for nights"
		if _, err := docs.Update(ctx(), owner, doc.ID.String(), document.UpdateInput{Title: &title}); err != nil {
			t.Fatalf("update: %v", err)
		}
		hears(t, toOwner, "the owner", live.Access)
		hears(t, toDana, "dana", live.Access)
		hearsOnlyThe(t, toAna, "ana", ana.ID)
	})
}

// What a page keeps of what people change in its dashboard (docs/adr/0042)
// is no version of the page: a key set, changed or taken out reaches the
// streams watching the page as "state", and no others.
func TestAChangeToWhatAPageKeepsReachesThoseWatchingIt(t *testing.T) {
	hub := start(t)
	owner, dana, ana := person(t, "owner"), person(t, "dana"), person(t, "ana")
	doc, other := page(t, owner, "Tasks"), page(t, owner, "Elsewhere")
	toDana, toAna := hub.Subscribe(dana.ID), hub.Subscribe(ana.ID)
	defer toDana.Close()
	defer toAna.Close()
	toDana.Watch(doc.ID)
	toAna.Watch(other.ID)

	for _, step := range []struct{ name, sql string }{
		{"set", `INSERT INTO document_state (document_id, key, value, changed_by) VALUES ($1, 'done.1', 'true', $2)`},
		{"changed", `UPDATE document_state SET value = 'false' WHERE document_id = $1 AND $2::uuid IS NOT NULL`},
		{"taken out", `DELETE FROM document_state WHERE document_id = $1 AND $2::uuid IS NOT NULL`},
	} {
		if _, err := st.Pool().Exec(ctx(), step.sql, doc.ID, owner.ID); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		hears(t, toDana, "dana, watching, when a key is "+step.name, live.State)
	}
	hearsOnlyThe(t, toAna, "ana, watching another page", ana.ID)
}

// A tab showing a dashboard hears of the data pages it draws from
// (docs/adr/0042): a new version of one as "sources", what one keeps as
// "source-state". A tab watching the data page itself hears the same
// changes as its own, and a tab watching neither hears nothing.
func TestADashboardsTabHearsOfItsDataPages(t *testing.T) {
	hub := start(t)
	owner, dana, sam, ana := person(t, "owner"), person(t, "dana"), person(t, "sam"), person(t, "ana")
	view, issues, other := page(t, owner, "View"), page(t, owner, "Issues"), page(t, owner, "Elsewhere")
	docs := document.New(st)
	toDana, toSam, toAna := hub.Subscribe(dana.ID), hub.Subscribe(sam.ID), hub.Subscribe(ana.ID)
	defer toDana.Close()
	defer toSam.Close()
	defer toAna.Close()
	toDana.Watch(view.ID)
	toDana.WatchWith([]uuid.UUID{issues.ID})
	toSam.Watch(issues.ID)
	toAna.Watch(other.ID)

	content := "# Issues\n\nOne more.\n"
	if _, err := docs.Update(ctx(), owner, issues.ID.String(), document.UpdateInput{Content: &content}); err != nil {
		t.Fatal(err)
	}
	hears(t, toDana, "dana, whose dashboard draws from it", live.Sources)
	hears(t, toSam, "sam, watching the data page itself", live.Document)

	if _, err := st.Pool().Exec(ctx(),
		`INSERT INTO document_state (document_id, key, value, changed_by) VALUES ($1, 'done.1', 'true', $2)`, issues.ID, owner.ID); err != nil {
		t.Fatal(err)
	}
	hears(t, toDana, "dana, when it keeps something new", live.SourceState)
	hears(t, toSam, "sam", live.State)
	hearsOnlyThe(t, toAna, "ana, watching another page", ana.ID)

	// Watching another page ends it: its data pages are no longer hers to hear of.
	toDana.Watch(other.ID)
	content = "# Issues\n\nAnd another.\n"
	if _, err := docs.Update(ctx(), owner, issues.ID.String(), document.UpdateInput{Content: &content}); err != nil {
		t.Fatal(err)
	}
	hears(t, toSam, "sam, again", live.Document)
	hearsOnlyThe(t, toDana, "dana, who moved on", dana.ID)
}

// A new version of a page reaches the streams watching it, and no others:
// not someone else's stream, and not one that has moved on to another page.
func TestANewVersionReachesThoseWatchingIt(t *testing.T) {
	hub := start(t)
	owner, dana, ana := person(t, "owner"), person(t, "dana"), person(t, "ana")
	doc, other := page(t, owner, "Runbook"), page(t, owner, "Elsewhere")
	docs := document.New(st)
	toDana, toAna := hub.Subscribe(dana.ID), hub.Subscribe(ana.ID)
	defer toDana.Close()
	defer toAna.Close()
	toDana.Watch(doc.ID)
	toAna.Watch(other.ID)

	edit := func(content string) {
		t.Helper()
		if _, err := docs.Update(ctx(), owner, doc.ID.String(), document.UpdateInput{Content: &content}); err != nil {
			t.Fatalf("update: %v", err)
		}
	}
	edit("# Runbook\n\nStep one.\n")
	hears(t, toDana, "dana, watching it", live.Document)
	hearsOnlyThe(t, toAna, "ana, watching another", ana.ID)

	t.Run("and its deletion", func(t *testing.T) {
		if err := docs.Delete(ctx(), owner, doc.ID.String()); err != nil {
			t.Fatal(err)
		}
		hears(t, toDana, "dana", live.Document)
	})

	t.Run("but not once the stream watches something else", func(t *testing.T) {
		if _, err := docs.Restore(ctx(), owner, doc.ID.String()); err != nil {
			t.Fatal(err)
		}
		hears(t, toDana, "dana, as it comes back", live.Document)
		toDana.Watch(other.ID)
		edit("# Runbook\n\nStep two.\n")
		hearsOnlyThe(t, toDana, "dana, moved on", dana.ID)
		toDana.Watch(uuid.Nil)
		if got := toDana.Watching(); got != uuid.Nil {
			t.Errorf("watching %v after Watch(uuid.Nil)", got)
		}
	})
}

// Listening again after a lost connection, a stream watching a page looks it
// up again too; one watching nothing hears nothing of documents.
func TestAWatcherLooksAgainAfterTheHubReconnects(t *testing.T) {
	hub := start(t)
	owner, dana := person(t, "owner"), person(t, "dana")
	doc := page(t, owner, "Runbook")
	watching, not := hub.Subscribe(dana.ID), hub.Subscribe(dana.ID)
	defer watching.Close()
	defer not.Close()
	watching.Watch(doc.ID)

	if _, err := st.Pool().Exec(ctx(), `
		SELECT pg_terminate_backend(pid) FROM pg_stat_activity
		 WHERE datname = current_database() AND query = 'LISTEN `+live.Channel+`'`); err != nil {
		t.Fatal(err)
	}
	hears(t, watching, "the watching tab", live.Access, live.Inbox, live.Document, live.State, live.Comments, live.Chat)
	hears(t, not, "the other tab", live.Access, live.Inbox, live.Chat)
}

// A thread opened on a page reaches the streams watching it, and no other
// (docs/adr/0048).
func TestACommentReachesTheStreamsWatchingItsPage(t *testing.T) {
	hub := start(t)
	owner, dana := person(t, "owner"), person(t, "dana")
	doc := page(t, owner, "Runbook")
	watching, not := hub.Subscribe(dana.ID), hub.Subscribe(dana.ID)
	defer watching.Close()
	defer not.Close()
	watching.Watch(doc.ID)
	// One notification, heard by both, passes over what came before.
	quiet(t, watching, dana.ID)
	for !slices.Contains(not.Take(), live.Inbox) {
		select {
		case <-not.Changed():
		case <-time.After(5 * time.Second):
			t.Fatal("the other tab never heard the notification")
		}
	}

	if _, err := st.Pool().Exec(ctx(), `
		INSERT INTO comment_threads (id, document_id, base_version, anchor_version, opened_by)
		VALUES (gen_random_uuid(), $1, 1, 1, $2)`, doc.ID, owner.ID); err != nil {
		t.Fatal(err)
	}
	hears(t, watching, "the watching tab", live.Comments)
	hearsOnlyThe(t, not, "the other tab", dana.ID)
}
