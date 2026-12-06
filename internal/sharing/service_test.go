package sharing_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/sharing"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
	"github.com/Co-DNA/codna/internal/testdb"
)

var (
	st   *store.Store
	docs *document.Service
	svc  *sharing.Service
)

func TestMain(m *testing.M) {
	s, err := testdb.Open(context.Background(), "sharing")
	if err != nil {
		fmt.Fprintf(os.Stderr, "skipping sharing tests: %v\n", err)
		os.Exit(0)
	}
	st = s
	docs = document.New(s)
	svc = sharing.New(s)
	code := m.Run()
	s.Close()
	os.Exit(code)
}

func ctx() context.Context { return context.Background() }

func reset(t *testing.T) {
	t.Helper()
	if err := testdb.Reset(ctx(), st); err != nil {
		t.Fatalf("reset: %v", err)
	}
}

func newActor(t *testing.T, name string) domain.Actor {
	t.Helper()
	u, err := st.CreateUser(ctx(), sqlcgen.CreateUserParams{
		ID: domain.NewID(), Email: name + "@codna.test", Name: name,
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	return domain.Actor{ID: u.ID, Email: u.Email, Name: name, Kind: domain.KindPerson, GroupIDs: []uuid.UUID{domain.EveryoneGroupID}, Via: domain.AuthSession}
}

func newDoc(t *testing.T, a domain.Actor, title string, tags ...string) document.Document {
	t.Helper()
	d, err := docs.Create(ctx(), a, document.CreateInput{
		Space: domain.SpaceWiki, Title: title, Content: "# " + title + "\n", Tags: tags,
	})
	if err != nil {
		t.Fatalf("create %s: %v", title, err)
	}
	return d
}

// link makes source point at target by editing the source body, which is how a
// real link is created -- the body is the truth about what links to what.
func link(t *testing.T, a domain.Actor, source, target document.Document) {
	t.Helper()
	href := domain.RelativeHref(source.Address, target.Address)
	current, err := docs.Get(ctx(), a, source.ID.String())
	if err != nil {
		t.Fatal(err)
	}
	body := current.Content + fmt.Sprintf("\nSee [%s](%s).\n", target.Title, href)
	if _, err := docs.Update(ctx(), a, source.ID.String(), document.UpdateInput{Content: &body}); err != nil {
		t.Fatalf("link: %v", err)
	}
	// The resolver runs off the outbox; call it directly so the test does not
	// need a worker.
	resolveLinks(t, source.ID)
}

func resolveLinks(t *testing.T, sourceID uuid.UUID) {
	t.Helper()
	row, err := st.GetDocument(ctx(), sourceID)
	if err != nil {
		t.Fatal(err)
	}
	addr := domain.Address{Space: domain.Space(row.Space), Path: row.Path, Slug: row.Slug}
	links := extractInternal(row.Content, addr)
	keep := make([]string, 0, len(links))
	for href, target := range links {
		var targetID *uuid.UUID
		state := sqlcgen.LinkStatePending
		if found, err := st.GetDocumentByAddress(ctx(), sqlcgen.GetDocumentByAddressParams{
			Space: sqlcgen.Space(target.Space), Path: target.Path, Slug: target.Slug,
		}); err == nil {
			targetID, state = &found.ID, sqlcgen.LinkStateResolved
		}
		address := target.String()
		if _, err := st.UpsertLink(ctx(), sqlcgen.UpsertLinkParams{
			ID: domain.NewID(), SourceID: sourceID, TargetID: targetID,
			HrefAsWritten: href, ResolvedAddress: &address,
			OccurrenceCount: 1, State: state,
		}); err != nil {
			t.Fatalf("upsert link: %v", err)
		}
		keep = append(keep, href)
	}
	if _, err := st.DeleteRemovedLinks(ctx(), sqlcgen.DeleteRemovedLinksParams{
		SourceID: sourceID, KeepHrefs: keep,
	}); err != nil {
		t.Fatal(err)
	}
}

func extractInternal(body string, source domain.Address) map[string]domain.Address {
	out := map[string]domain.Address{}
	for _, l := range mdLinks(body) {
		if addr, err := domain.ResolveHref(source, l); err == nil {
			out[l] = addr
		}
	}
	return out
}

// A deliberately dumb extractor: internal/markdown is tested separately, and
// this keeps the sharing tests from depending on its behaviour.
func mdLinks(body string) []string {
	var out []string
	for i := 0; i < len(body); i++ {
		if body[i] != '(' {
			continue
		}
		for j := i + 1; j < len(body); j++ {
			if body[j] == ')' {
				out = append(out, body[i+1:j])
				i = j
				break
			}
		}
	}
	return out
}

func TestPreviewWalksTheLinkGraph(t *testing.T) {
	reset(t)
	author := newActor(t, "author")
	dana := newActor(t, "dana")

	onboarding := newDoc(t, author, "Onboarding")
	laptop := newDoc(t, author, "Laptop Setup")
	vpn := newDoc(t, author, "VPN Access")
	payroll := newDoc(t, author, "Payroll")

	link(t, author, onboarding, laptop)
	link(t, author, onboarding, payroll)
	link(t, author, laptop, vpn)

	preview, err := svc.Preview(ctx(), author, onboarding.ID.String(), dana.Email, domain.PermissionRead)
	if err != nil {
		t.Fatalf("preview: %v", err)
	}

	byTitle := map[string]sharing.Suggestion{}
	for _, s := range preview.Suggestions {
		byTitle[s.Title] = s
	}

	t.Run("suggests what the document links to, and no further", func(t *testing.T) {
		// Onboarding links to laptop-setup and payroll. VPN is one hop beyond
		// laptop-setup, and is deliberately not suggested: following further
		// is what made this degenerate into proposing everything.
		got := map[string]int32{}
		for _, s := range preview.Suggestions {
			got[s.Title] = s.Depth
		}
		want := map[string]int32{"Laptop Setup": 1, "Payroll": 1}
		if len(got) != len(want) {
			t.Fatalf("suggestions = %v, want %v", got, want)
		}
		for title, depth := range want {
			if got[title] != depth {
				t.Errorf("%s at depth %d, want %d", title, got[title], depth)
			}
		}
	})

	t.Run("via explains each suggestion", func(t *testing.T) {
		for _, s := range preview.Suggestions {
			if len(s.Via) != 2 || s.Via[0] != onboarding.ID || s.Via[1] != s.DocumentID {
				t.Errorf("%s: via = %v, want root then target", s.Title, s.Via)
			}
		}
	})

	t.Run("a deeper walk is available on request", func(t *testing.T) {
		deep := sharing.New(st, sharing.WithSuggestionDepth(3))
		result, err := deep.Preview(ctx(), author, onboarding.ID.String(),
			dana.Email, domain.PermissionRead)
		if err != nil {
			t.Fatal(err)
		}
		byTitle := map[string]int32{}
		for _, s := range result.Suggestions {
			byTitle[s.Title] = s.Depth
		}
		if byTitle["VPN Access"] != 2 {
			t.Errorf("depth 3 did not reach VPN Access transitively: %v", byTitle)
		}
	})

	t.Run("nothing is granted by previewing", func(t *testing.T) {
		grants, _ := st.GrantsForDocument(ctx(), onboarding.ID)
		if len(grants) != 0 {
			t.Errorf("preview granted %d rows", len(grants))
		}
	})
}

// Suggestions for a group are measured against the group itself. They used to
// be checked against a user with the group's id, so a page already shared
// with the group, or declined for it, kept coming back.
func TestGroupSuggestionsSkipWhatTheGroupHasOrDeclined(t *testing.T) {
	reset(t)
	author := newActor(t, "author")
	if _, err := st.CreateGroup(ctx(), sqlcgen.CreateGroupParams{
		ID: domain.NewID(), Slug: "ops", Name: "Ops",
	}); err != nil {
		t.Fatal(err)
	}

	runbook := newDoc(t, author, "Runbook")
	shared := newDoc(t, author, "Already Shared")
	declined := newDoc(t, author, "Declined Before")
	fresh := newDoc(t, author, "Fresh Page")
	for _, target := range []document.Document{shared, declined, fresh} {
		link(t, author, runbook, target)
	}

	if _, err := svc.Share(ctx(), author, sharing.ShareRequest{
		DocumentRefs: []string{shared.ID.String()}, Recipient: "group:ops",
	}); err != nil {
		t.Fatal(err)
	}
	if res, err := svc.Share(ctx(), author, sharing.ShareRequest{
		DeclinedRefs: []string{declined.ID.String()}, Recipient: "group:ops",
	}); err != nil || res.Declined != 1 {
		t.Fatalf("decline: %+v, %v", res, err)
	}

	preview, err := svc.Preview(ctx(), author, runbook.ID.String(), "group:ops", domain.PermissionRead)
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	for _, s := range preview.Suggestions {
		titles = append(titles, s.Title)
	}
	if len(titles) != 1 || titles[0] != "Fresh Page" {
		t.Errorf("suggestions for the group = %v, want only the fresh page", titles)
	}
}

func TestShareGrantsAsOneBatch(t *testing.T) {
	reset(t)
	author := newActor(t, "author")
	dana := newActor(t, "dana")

	onboarding := newDoc(t, author, "Onboarding")
	laptop := newDoc(t, author, "Laptop Setup")
	payroll := newDoc(t, author, "Payroll")
	link(t, author, onboarding, laptop)
	link(t, author, onboarding, payroll)

	res, err := svc.Share(ctx(), author, sharing.ShareRequest{
		DocumentRefs: []string{onboarding.ID.String(), laptop.ID.String()},
		DeclinedRefs: []string{payroll.ID.String()},
		Recipient:    dana.Email,
		Permission:   domain.PermissionRead,
	})
	if err != nil {
		t.Fatalf("share: %v", err)
	}

	t.Run("both documents granted under one batch", func(t *testing.T) {
		if len(res.Granted) != 2 {
			t.Fatalf("granted %d, want 2", len(res.Granted))
		}
		if res.BatchID == uuid.Nil {
			t.Error("no batch id")
		}
		for _, d := range []document.Document{onboarding, laptop} {
			grants, _ := st.GrantsForDocument(ctx(), d.ID)
			if len(grants) != 1 || grants[0].PrincipalID != dana.ID {
				t.Errorf("%s grants = %+v", d.Title, grants)
			}
		}
	})

	t.Run("one notification for the batch, not one per document", func(t *testing.T) {
		notes, err := st.ListNotifications(ctx(), sqlcgen.ListNotificationsParams{
			RecipientID: dana.ID, RowLimit: 10,
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(notes) != 1 {
			t.Fatalf("%d notifications, want 1", len(notes))
		}
		var payload struct {
			Count    int    `json:"count"`
			SharedBy string `json:"shared_by"`
		}
		if err := json.Unmarshal(notes[0].Payload, &payload); err != nil {
			t.Fatal(err)
		}
		if payload.Count != 2 || payload.SharedBy != author.Email {
			t.Errorf("payload = %+v", payload)
		}
	})

	t.Run("the sharer is not notified of their own action", func(t *testing.T) {
		notes, _ := st.ListNotifications(ctx(), sqlcgen.ListNotificationsParams{
			RecipientID: author.ID, RowLimit: 10,
		})
		if len(notes) != 0 {
			t.Errorf("author got %d notifications about their own share", len(notes))
		}
	})

	t.Run("a declined suggestion is not proposed again", func(t *testing.T) {
		preview, err := svc.Preview(ctx(), author, onboarding.ID.String(), dana.Email, domain.PermissionRead)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range preview.Suggestions {
			if s.Title == "Payroll" {
				t.Error("a declined suggestion came back")
			}
		}
	})

	t.Run("re-sharing what is already shared is skipped, not duplicated", func(t *testing.T) {
		again, err := svc.Share(ctx(), author, sharing.ShareRequest{
			DocumentRefs: []string{onboarding.ID.String()}, Recipient: dana.Email,
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(again.Granted) != 0 || len(again.Skipped) != 1 {
			t.Errorf("granted %d skipped %d, want 0 and 1", len(again.Granted), len(again.Skipped))
		}
	})
}

func TestShareRespectsPermissions(t *testing.T) {
	reset(t)
	author := newActor(t, "author")
	writer := newActor(t, "writer")
	stranger := newActor(t, "stranger")
	dana := newActor(t, "dana")

	doc := newDoc(t, author, "Secret Plans")
	if _, err := svc.Share(ctx(), author, sharing.ShareRequest{
		DocumentRefs: []string{doc.ID.String()}, Recipient: writer.Email,
		Permission: domain.PermissionWrite,
	}); err != nil {
		t.Fatal(err)
	}

	t.Run("a read grant does not carry the right to share", func(t *testing.T) {
		reader := newActor(t, "reader")
		if _, err := svc.Share(ctx(), author, sharing.ShareRequest{
			DocumentRefs: []string{doc.ID.String()}, Recipient: reader.Email,
		}); err != nil {
			t.Fatal(err)
		}
		_, err := svc.Preview(ctx(), reader, doc.ID.String(), dana.Email, domain.PermissionRead)
		if !errors.Is(err, domain.ErrForbidden) {
			t.Errorf("got %v, want forbidden", err)
		}
	})

	t.Run("someone who cannot see it is told not found, never forbidden", func(t *testing.T) {
		_, err := svc.Preview(ctx(), stranger, doc.ID.String(), dana.Email, domain.PermissionRead)
		if !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("got %v, want not found", err)
		}
		if errors.Is(err, domain.ErrForbidden) {
			t.Error("forbidden confirms the document exists")
		}
	})

	t.Run("documents the sharer cannot share are skipped with a reason", func(t *testing.T) {
		theirs := newDoc(t, stranger, "Theirs")
		res, err := svc.Share(ctx(), author, sharing.ShareRequest{
			DocumentRefs: []string{doc.ID.String(), theirs.ID.String()},
			Recipient:    dana.Email,
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Granted) != 1 {
			t.Errorf("granted %d, want 1", len(res.Granted))
		}
		if len(res.Skipped) != 1 || res.Skipped[0].Reason != "not found" {
			t.Errorf("skipped = %+v, want one not-found", res.Skipped)
		}
	})
}

// Anyone who can edit a page can share it, and the rules that keep its
// provenance hold: an editor takes back only their own shares, a raise does
// not take a grant over, and the creator hears about it (adr/0020).
func TestEditorsShare(t *testing.T) {
	reset(t)
	author := newActor(t, "author")
	editor := newActor(t, "editor")
	other := newActor(t, "other")
	dana := newActor(t, "dana")
	erin := newActor(t, "erin")

	doc := newDoc(t, author, "Runbook")
	share := func(by domain.Actor, to string, p domain.Permission) sharing.ShareResult {
		t.Helper()
		res, err := svc.Share(ctx(), by, sharing.ShareRequest{
			DocumentRefs: []string{doc.ID.String()}, Recipient: to, Permission: p,
		})
		if err != nil {
			t.Fatalf("%s shares with %s: %v", by.Name, to, err)
		}
		return res
	}
	grantedBy := func(p domain.Actor) *uuid.UUID {
		t.Helper()
		grants, err := svc.ListAccess(ctx(), author, doc.ID.String())
		if err != nil {
			t.Fatal(err)
		}
		for _, g := range grants {
			if g.Principal.ID == p.ID {
				return g.GrantedBy
			}
		}
		t.Fatalf("%s has no grant", p.Name)
		return nil
	}
	share(author, editor.Email, domain.PermissionWrite)
	share(author, other.Email, domain.PermissionWrite)

	t.Run("an editor shares", func(t *testing.T) {
		if res := share(editor, dana.Email, domain.PermissionRead); len(res.Granted) != 1 {
			t.Fatalf("granted %d, want 1 (skipped %v)", len(res.Granted), res.Skipped)
		}
		if by := grantedBy(dana); by == nil || *by != editor.ID {
			t.Errorf("dana's grant is %v's, want the editor's", by)
		}
	})

	t.Run("the creator is told, once, and the recipient as always", func(t *testing.T) {
		notes, err := st.ListNotifications(ctx(), sqlcgen.ListNotificationsParams{RecipientID: author.ID, RowLimit: 10})
		if err != nil {
			t.Fatal(err)
		}
		if len(notes) != 1 || notes[0].Type != sharing.NotifyAccessReshared {
			t.Fatalf("author's notifications = %+v, want one %s", notes, sharing.NotifyAccessReshared)
		}
		var payload struct {
			Count      int    `json:"count"`
			SharedBy   string `json:"shared_by"`
			SharedWith string `json:"shared_with"`
			Permission string `json:"permission"`
		}
		if err := json.Unmarshal(notes[0].Payload, &payload); err != nil {
			t.Fatal(err)
		}
		if payload.Count != 1 || payload.SharedBy != editor.Email || payload.SharedWith != dana.Email || payload.Permission != "read" {
			t.Errorf("payload = %+v", payload)
		}
		if notes, _ := st.ListNotifications(ctx(), sqlcgen.ListNotificationsParams{RecipientID: dana.ID, RowLimit: 10}); len(notes) != 1 {
			t.Errorf("dana got %d notifications, want 1", len(notes))
		}
	})

	t.Run("the creator is told of a share with Everyone, which tells nobody else", func(t *testing.T) {
		share(editor, "everyone", domain.PermissionRead)
		notes, _ := st.ListNotifications(ctx(), sqlcgen.ListNotificationsParams{RecipientID: author.ID, RowLimit: 10})
		if len(notes) != 2 {
			t.Fatalf("author has %d notifications, want 2", len(notes))
		}
		var payload struct {
			SharedWith string `json:"shared_with"`
		}
		if err := json.Unmarshal(notes[0].Payload, &payload); err != nil || payload.SharedWith != "group:everyone" {
			t.Errorf("newest payload = %s, want it shared with group:everyone", notes[0].Payload)
		}
	})

	t.Run("the creator is not told of their own shares", func(t *testing.T) {
		share(author, erin.Email, domain.PermissionRead)
		if notes, _ := st.ListNotifications(ctx(), sqlcgen.ListNotificationsParams{RecipientID: author.ID, RowLimit: 10}); len(notes) != 2 {
			t.Errorf("author has %d notifications, want still 2", len(notes))
		}
	})

	t.Run("an editor raising the creator's grant does not make it theirs", func(t *testing.T) {
		share(editor, erin.Email, domain.PermissionWrite)
		if by := grantedBy(erin); by == nil || *by != author.ID {
			t.Errorf("erin's raised grant is %v's, want still the author's", by)
		}
	})

	t.Run("an editor takes back only their own shares", func(t *testing.T) {
		err := svc.Revoke(ctx(), editor, doc.ID.String(), erin.Email)
		if !errors.Is(err, domain.ErrForbidden) {
			t.Errorf("an editor took back the author's share: %v", err)
		}
		if err := svc.Revoke(ctx(), other, doc.ID.String(), dana.Email); !errors.Is(err, domain.ErrForbidden) {
			t.Errorf("an editor took back another editor's share: %v", err)
		}
		if err := svc.Revoke(ctx(), editor, doc.ID.String(), dana.Email); err != nil {
			t.Errorf("an editor could not take back their own share: %v", err)
		}
	})

	t.Run("the access list says which grants the caller may take back", func(t *testing.T) {
		share(editor, dana.Email, domain.PermissionRead)
		mine := map[uuid.UUID]bool{}
		grants, err := svc.ListAccess(ctx(), editor, doc.ID.String())
		if err != nil {
			t.Fatalf("an editor could not list access: %v", err)
		}
		for _, g := range grants {
			mine[g.Principal.ID] = g.CanRevoke
		}
		if !mine[dana.ID] || !mine[domain.EveryoneGroupID] || mine[erin.ID] || mine[other.ID] {
			t.Errorf("editor's can_revoke = %v, want dana and everyone only", mine)
		}
		grants, _ = svc.ListAccess(ctx(), author, doc.ID.String())
		for _, g := range grants {
			if !g.CanRevoke {
				t.Errorf("the creator may not take back %s's grant", g.Principal.Label)
			}
		}
	})

	t.Run("the creator takes back anyone's share", func(t *testing.T) {
		if err := svc.Revoke(ctx(), author, doc.ID.String(), dana.Email); err != nil {
			t.Errorf("the creator could not take back an editor's share: %v", err)
		}
	})

	t.Run("an editor shares through a group's write grant", func(t *testing.T) {
		g, err := st.CreateGroup(ctx(), sqlcgen.CreateGroupParams{ID: domain.NewID(), Slug: "ops", Name: "Ops"})
		if err != nil {
			t.Fatal(err)
		}
		member := newActor(t, "member")
		member.GroupIDs = append(member.GroupIDs, g.ID)
		share(author, "group:ops", domain.PermissionWrite)
		late := newActor(t, "late")
		if res := share(member, late.Email, domain.PermissionRead); len(res.Granted) != 1 {
			t.Errorf("a group editor's share granted %d, want 1 (skipped %v)", len(res.Granted), res.Skipped)
		}
	})
}

// What an editor may share is everywhere what the policy says: suggestions,
// a share by tag, "what have I given them?" and the people a share field
// offers all count the pages they can edit, and never one they only read.
func TestAnEditorsReachFollowsThePolicy(t *testing.T) {
	reset(t)
	author := newActor(t, "author")
	editor := newActor(t, "editor")
	frank := newActor(t, "frank")

	root := newDoc(t, author, "Root", "ops")
	editable := newDoc(t, author, "Editable", "ops")
	readable := newDoc(t, author, "Readable", "ops")
	link(t, author, root, editable)
	link(t, author, root, readable)
	for _, d := range []document.Document{root, editable} {
		if _, err := svc.Share(ctx(), author, sharing.ShareRequest{
			DocumentRefs: []string{d.ID.String()}, Recipient: editor.Email, Permission: domain.PermissionWrite,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.Share(ctx(), author, sharing.ShareRequest{
		DocumentRefs: []string{readable.ID.String()}, Recipient: editor.Email,
	}); err != nil {
		t.Fatal(err)
	}

	t.Run("suggestions are the linked pages the editor can edit", func(t *testing.T) {
		preview, err := svc.Preview(ctx(), editor, root.ID.String(), frank.Email, domain.PermissionRead)
		if err != nil {
			t.Fatal(err)
		}
		var titles []string
		for _, sg := range preview.Suggestions {
			titles = append(titles, sg.Title)
		}
		if len(titles) != 1 || titles[0] != "Editable" {
			t.Errorf("suggestions = %v, want [Editable]", titles)
		}
	})

	t.Run("a share by tag reaches the tagged pages the editor can edit", func(t *testing.T) {
		res, err := svc.ShareByTag(ctx(), editor, []string{"ops"}, frank.Email, domain.PermissionRead)
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Granted) != 2 || len(res.Skipped) != 0 {
			t.Errorf("granted %v, skipped %v; want Root and Editable, nothing skipped", res.Granted, res.Skipped)
		}
	})

	t.Run("what the editor gave frank lists the shares they made", func(t *testing.T) {
		got, err := svc.SharedWith(ctx(), editor, frank.Email, "")
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Documents) != 2 {
			t.Errorf("shared with frank = %+v, want Root and Editable", got.Documents)
		}
		// The author made none of these shares, but owns both pages.
		mine, _ := svc.SharedWith(ctx(), author, frank.Email, "")
		if len(mine.Documents) != 2 {
			t.Errorf("the author sees %d of their pages frank can open, want 2", len(mine.Documents))
		}
	})

	t.Run("a page the editor has since lost leaves what they gave frank", func(t *testing.T) {
		if err := svc.Revoke(ctx(), author, root.ID.String(), editor.Email); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_, _ = svc.Share(ctx(), author, sharing.ShareRequest{
				DocumentRefs: []string{root.ID.String()}, Recipient: editor.Email, Permission: domain.PermissionWrite,
			})
		})
		got, err := svc.SharedWith(ctx(), editor, frank.Email, "")
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Documents) != 1 || got.Documents[0].Document.Title != "Editable" {
			t.Errorf("shared with frank = %+v, want only Editable: the editor can no longer read Root", got.Documents)
		}
	})

	t.Run("the share field offers whoever the editor shared with", func(t *testing.T) {
		rows, err := st.KnownPeople(ctx(), sqlcgen.KnownPeopleParams{UserID: editor.ID, RowLimit: 50})
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, r := range rows {
			found = found || r.ID == frank.ID
		}
		if !found {
			t.Errorf("known people = %+v, want frank among them", rows)
		}
	})
}

func TestShareByTagIsAOneTimeExpansion(t *testing.T) {
	reset(t)
	author := newActor(t, "author")
	ops := newActor(t, "ops")

	newDoc(t, author, "Deploy", "runbook")
	newDoc(t, author, "Rollback", "runbook")
	newDoc(t, author, "Holiday Policy", "hr")

	res, err := svc.ShareByTag(ctx(), author, []string{"runbook"}, ops.Email, domain.PermissionRead)
	if err != nil {
		t.Fatalf("share by tag: %v", err)
	}
	if len(res.Granted) != 2 {
		t.Fatalf("granted %d, want 2", len(res.Granted))
	}

	// A document tagged afterwards is deliberately not included: the set was
	// resolved once. Continuous behaviour is an automation's job.
	later := newDoc(t, author, "Failover", "runbook")
	grants, _ := st.GrantsForDocument(ctx(), later.ID)
	if len(grants) != 0 {
		t.Error("a document tagged after the bulk share was included")
	}
}

// Share-by-tag used to expand to every tagged document and report the ones
// the sharer could not share as skipped, by id: a way to enumerate what
// carries a tag without being able to see any of it.
func TestShareByTagNeverReportsOthersDocuments(t *testing.T) {
	reset(t)
	author := newActor(t, "author")
	other := newActor(t, "other")
	ops := newActor(t, "ops")

	mine := newDoc(t, author, "Deploy", "runbook")
	newDoc(t, other, "Their Runbook", "runbook")

	res, err := svc.ShareByTag(ctx(), author, []string{"runbook"}, ops.Email, domain.PermissionRead)
	if err != nil {
		t.Fatalf("share by tag: %v", err)
	}
	if len(res.Granted) != 1 || res.Granted[0].ID != mine.ID {
		t.Errorf("granted %+v, want only the author's own document", res.Granted)
	}
	if len(res.Skipped) != 0 {
		t.Errorf("skipped %+v: another person's document was reported", res.Skipped)
	}
}

// A decline is honoured only on a document the sharer could have shared.
// Otherwise it answers "does this address exist?" -- a resolved decline
// changed the response -- and writes decisions on other people's documents.
func TestDeclinesCountOnlyTheSharersOwnDocuments(t *testing.T) {
	reset(t)
	author := newActor(t, "author")
	other := newActor(t, "other")
	dana := newActor(t, "dana")
	hidden := newDoc(t, other, "Acquisition 2027")
	mine := newDoc(t, author, "Roadmap")

	for _, ref := range []string{hidden.ID.String(), hidden.Address.String(), "wiki:no-such-page"} {
		res, err := svc.Share(ctx(), author, sharing.ShareRequest{
			DeclinedRefs: []string{ref}, Recipient: dana.Email,
		})
		if err != nil {
			t.Fatalf("decline %s: %v", ref, err)
		}
		if res.Declined != 0 || res.BatchID != uuid.Nil {
			t.Errorf("decline of %s: declined=%d batch=%v, want nothing at all", ref, res.Declined, res.BatchID)
		}
	}
	var decisions int
	if err := st.Pool().QueryRow(ctx(),
		`SELECT count(*) FROM share_suggestion_decisions WHERE document_id = $1`, hidden.ID,
	).Scan(&decisions); err != nil {
		t.Fatal(err)
	}
	if decisions != 0 {
		t.Errorf("%d decisions were written on someone else's document", decisions)
	}

	res, err := svc.Share(ctx(), author, sharing.ShareRequest{
		DeclinedRefs: []string{mine.ID.String()}, Recipient: dana.Email,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Declined != 1 {
		t.Errorf("a decline on the author's own document counted %d, want 1", res.Declined)
	}
}

func TestRevokeAndRecentGrants(t *testing.T) {
	reset(t)
	author := newActor(t, "author")
	dana := newActor(t, "dana")

	kept := newDoc(t, author, "Kept")
	revoked := newDoc(t, author, "Revoked")

	if _, err := svc.Share(ctx(), author, sharing.ShareRequest{
		DocumentRefs: []string{kept.ID.String(), revoked.ID.String()},
		Recipient:    dana.Email,
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.Revoke(ctx(), author, revoked.ID.String(), dana.Email); err != nil {
		t.Fatalf("revoke: %v", err)
	}

	recent, err := svc.RecentGrants(ctx(), dana, time.Now().Add(-time.Hour), 50)
	if err != nil {
		t.Fatalf("recent grants: %v", err)
	}
	if len(recent) != 1 || recent[0].Document.Title != "Kept" {
		t.Errorf("recent = %+v, want only Kept -- revoked access must not be announced", recent)
	}

	t.Run("revoking twice is not an error", func(t *testing.T) {
		if err := svc.Revoke(ctx(), author, revoked.ID.String(), dana.Email); err != nil {
			t.Errorf("second revoke: %v", err)
		}
	})
}

// What a recipient can already open is what reaches them, not only what was
// given to them by name: a page shared with Everyone, and for a person a page
// shared with a group they are in. Found 2026-10-14: a preview for a person
// suggested pages shared with Everyone, which they could already open.
// "What was I given?" names only pages the person may read: a page holding
// a connection's data they may not see is not theirs to read, and its title
// is not theirs to have, though the page itself was shared with them.
func TestRecentGrantsKeepTheConnectionDataRule(t *testing.T) {
	reset(t)
	author := newActor(t, "author")
	dana := newActor(t, "dana")
	conn := domain.NewID()
	if _, err := st.Pool().Exec(ctx(), `INSERT INTO connections (id, name, kind, url_sealed, host, owner_id)
		VALUES ($1, 'warehouse', 'webhook', '\x00', 'warehouse.example.com', $2)`, conn, author.ID); err != nil {
		t.Fatal(err)
	}
	plain := newDoc(t, author, "Plain")
	marked, err := docs.Create(domain.WithMarks(ctx(), domain.Marks{Connections: []uuid.UUID{conn}}), author,
		document.CreateInput{Space: domain.SpaceWiki, Title: "Warehouse figures", Content: "# Figures\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Share(ctx(), author, sharing.ShareRequest{
		DocumentRefs: []string{plain.ID.String(), marked.ID.String()}, Recipient: dana.Email,
	}); err != nil {
		t.Fatal(err)
	}
	recent, err := svc.RecentGrants(ctx(), dana, time.Now().Add(-time.Hour), 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(recent) != 1 || recent[0].Document.Title != "Plain" {
		t.Errorf("recent = %+v, want only Plain", recent)
	}
}

func TestPreviewCountsWhatReachesTheRecipient(t *testing.T) {
	reset(t)
	author := newActor(t, "author")
	dana := newActor(t, "dana")
	ops, err := st.CreateGroup(ctx(), sqlcgen.CreateGroupParams{ID: domain.NewID(), Slug: "ops", Name: "Ops"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AddGroupMember(ctx(), sqlcgen.AddGroupMemberParams{GroupID: ops.ID, UserID: dana.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateGroup(ctx(), sqlcgen.CreateGroupParams{ID: domain.NewID(), Slug: "support", Name: "Support"}); err != nil {
		t.Fatal(err)
	}
	dana.GroupIDs = []uuid.UUID{domain.EveryoneGroupID, ops.ID}

	guide := newDoc(t, author, "Guide")
	everyones := newDoc(t, author, "For Everyone")
	opsOnly := newDoc(t, author, "For Ops")
	supportOnly := newDoc(t, author, "For Support")
	fresh := newDoc(t, author, "Nobody Yet")
	for _, target := range []document.Document{everyones, opsOnly, supportOnly, fresh} {
		link(t, author, guide, target)
	}
	shareWith := func(doc document.Document, recipient string, permission domain.Permission) {
		t.Helper()
		res, err := svc.Share(ctx(), author, sharing.ShareRequest{
			DocumentRefs: []string{doc.ID.String()}, Recipient: recipient, Permission: permission,
		})
		if err != nil || len(res.Granted) != 1 {
			t.Fatalf("share %s with %s: %+v, %v", doc.Title, recipient, res, err)
		}
	}
	shareWith(everyones, "everyone", domain.PermissionRead)
	shareWith(opsOnly, "group:ops", domain.PermissionRead)
	shareWith(supportOnly, "group:support", domain.PermissionRead)

	// The premise: Dana opens both without a grant of their own.
	for _, d := range []document.Document{everyones, opsOnly} {
		if _, err := docs.Get(ctx(), dana, d.ID.String()); err != nil {
			t.Fatalf("dana cannot open %s: %v", d.Title, err)
		}
	}

	suggested := func(recipient string) []string {
		t.Helper()
		preview, err := svc.Preview(ctx(), author, guide.ID.String(), recipient, domain.PermissionRead)
		if err != nil {
			t.Fatal(err)
		}
		var titles []string
		for _, s := range preview.Suggestions {
			titles = append(titles, s.Title)
		}
		slices.Sort(titles)
		return titles
	}
	for _, c := range []struct {
		recipient string
		want      []string
	}{
		// Everyone's page for every recipient; Ops's page for a member of
		// Ops; a group's own page for that group.
		{dana.Email, []string{"For Support", "Nobody Yet"}},
		{"group:support", []string{"For Ops", "Nobody Yet"}},
		{"group:ops", []string{"For Support", "Nobody Yet"}},
	} {
		if got := suggested(c.recipient); !slices.Equal(got, c.want) {
			t.Errorf("suggestions for %s = %v, want %v", c.recipient, got, c.want)
		}
	}

	t.Run("the preview of a page says they can open it, and through what", func(t *testing.T) {
		for _, c := range []struct {
			doc       document.Document
			recipient string
			can       domain.Permission
			through   string
		}{
			{everyones, dana.Email, domain.PermissionRead, "group:everyone"},
			{everyones, "group:support", domain.PermissionRead, "group:everyone"},
			{opsOnly, dana.Email, domain.PermissionRead, "group:ops"},
			// Ops's grant is Ops's: Support sees nothing through it.
			{opsOnly, "group:support", "", ""},
			{supportOnly, "group:support", domain.PermissionRead, ""},
			{fresh, dana.Email, "", ""},
		} {
			preview, err := svc.Preview(ctx(), author, c.doc.ID.String(), c.recipient, domain.PermissionRead)
			if err != nil {
				t.Fatal(err)
			}
			through := ""
			if preview.Through != nil {
				through = preview.Through.Ref()
			}
			if preview.CurrentPermission != c.can || preview.AlreadyHasAccess != (c.can != "") || through != c.through {
				t.Errorf("%s for %s: can %q (already %v) through %q, want %q through %q",
					c.doc.Title, c.recipient, preview.CurrentPermission, preview.AlreadyHasAccess, through, c.can, c.through)
			}
		}
	})

	t.Run("the most any grant gives counts, and their own is named first", func(t *testing.T) {
		shareWith(fresh, "group:ops", domain.PermissionWrite)
		shareWith(fresh, dana.Email, domain.PermissionRead)
		preview, err := svc.Preview(ctx(), author, fresh.ID.String(), dana.Email, domain.PermissionRead)
		if err != nil {
			t.Fatal(err)
		}
		if preview.CurrentPermission != domain.PermissionWrite || preview.Through == nil || preview.Through.Label != "ops" {
			t.Errorf("read by name and write through Ops: can %q through %+v, want write through ops",
				preview.CurrentPermission, preview.Through)
		}
		preview, err = svc.Preview(ctx(), author, opsOnly.ID.String(), "group:ops", domain.PermissionRead)
		if err != nil {
			t.Fatal(err)
		}
		if preview.Through != nil {
			t.Errorf("Ops's own grant reported as through %s", preview.Through.Ref())
		}
	})

	t.Run("a set's preview counts the same", func(t *testing.T) {
		set, err := svc.PreviewMany(ctx(), author, []string{guide.ID.String(), everyones.ID.String(), opsOnly.ID.String()}, nil, dana.Email)
		if err != nil {
			t.Fatal(err)
		}
		open := map[string]bool{}
		for _, d := range set.Documents {
			open[d.Title] = d.AlreadyHasAccess
		}
		if open["Guide"] || !open["For Everyone"] || !open["For Ops"] {
			t.Errorf("already open = %v, want Everyone's and Ops's pages", open)
		}
		alone, err := svc.PreviewMany(ctx(), author, []string{guide.ID.String()}, nil, dana.Email)
		if err != nil {
			t.Fatal(err)
		}
		var titles []string
		for _, s := range alone.Suggestions {
			titles = append(titles, s.Title)
		}
		// "Nobody Yet" is Dana's by now, by name and through Ops.
		if want := []string{"For Support"}; !slices.Equal(titles, want) {
			t.Errorf("set suggestions = %v, want %v", titles, want)
		}
	})

	t.Run("sharing still gives them a grant of their own", func(t *testing.T) {
		// Dana can read Everyone's page, and is shared it by name: when
		// Everyone's grant goes, Dana keeps it.
		if held, err := svc.Holds(ctx(), author, everyones.ID.String(), dana.Email); err != nil || held != "" {
			t.Fatalf("held by name before the share = %q, %v", held, err)
		}
		shareWith(everyones, dana.Email, domain.PermissionRead)
		if err := svc.Revoke(ctx(), author, everyones.ID.String(), "everyone"); err != nil {
			t.Fatal(err)
		}
		if _, err := docs.Get(ctx(), dana, everyones.ID.String()); err != nil {
			t.Errorf("dana lost the page with Everyone's grant: %v", err)
		}
	})
}

func TestGroupSharingNotifiesMembers(t *testing.T) {
	reset(t)
	author := newActor(t, "author")
	a := newActor(t, "member-a")
	b := newActor(t, "member-b")

	group, err := st.CreateGroup(ctx(), sqlcgen.CreateGroupParams{
		ID: domain.NewID(), Slug: "ops", Name: "Ops", CreatedBy: &author.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range []domain.Actor{a, b} {
		if err := st.AddGroupMember(ctx(), sqlcgen.AddGroupMemberParams{
			GroupID: group.ID, UserID: u.ID,
		}); err != nil {
			t.Fatal(err)
		}
	}

	doc := newDoc(t, author, "Runbook")
	res, err := svc.Share(ctx(), author, sharing.ShareRequest{
		DocumentRefs: []string{doc.ID.String()}, Recipient: "group:ops",
	})
	if err != nil {
		t.Fatalf("share to group: %v", err)
	}
	if res.Recipient.Type != domain.PrincipalGroup {
		t.Errorf("recipient type = %s", res.Recipient.Type)
	}

	for _, u := range []domain.Actor{a, b} {
		notes, _ := st.ListNotifications(ctx(), sqlcgen.ListNotificationsParams{
			RecipientID: u.ID, RowLimit: 10,
		})
		if len(notes) != 1 {
			t.Errorf("%s got %d notifications, want 1", u.Name, len(notes))
		}
	}

	t.Run("the grant is stored against the group, not expanded per member", func(t *testing.T) {
		grants, _ := st.GrantsForDocument(ctx(), doc.ID)
		if len(grants) != 1 || grants[0].PrincipalType != sqlcgen.PrincipalTypeGroup {
			t.Errorf("grants = %+v, want one group grant", grants)
		}
	})
}

func TestResolvePrincipal(t *testing.T) {
	reset(t)
	author := newActor(t, "author")
	group, err := st.CreateGroup(ctx(), sqlcgen.CreateGroupParams{
		ID: domain.NewID(), Slug: "ops", Name: "Ops", CreatedBy: &author.ID,
	})
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		ref      string
		wantType domain.PrincipalType
		wantErr  bool
	}{
		{author.Email, domain.PrincipalUser, false},
		{author.ID.String(), domain.PrincipalUser, false},
		{"group:ops", domain.PrincipalGroup, false},
		{"ops", domain.PrincipalGroup, false},
		{group.ID.String(), domain.PrincipalGroup, false},
		{"group:" + group.ID.String(), domain.PrincipalGroup, false},
		{"nobody@codna.test", "", true},
		{"no-such-group", "", true},
		{"", "", true},
	}
	for _, c := range cases {
		got, err := svc.ResolvePrincipal(ctx(), c.ref)
		if c.wantErr {
			if err == nil {
				t.Errorf("ResolvePrincipal(%q) = %+v, want error", c.ref, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("ResolvePrincipal(%q): %v", c.ref, err)
			continue
		}
		if got.Type != c.wantType {
			t.Errorf("ResolvePrincipal(%q) type = %s, want %s", c.ref, got.Type, c.wantType)
		}
	}
}

func keysOf[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// A densely linked knowledge base has hub pages, and a hub makes everything
// reachable in two hops. This is the shape that made depth-3 traversal
// degenerate into suggesting the entire corpus every time -- so it is pinned
// here, against the graph that exposed it.
func TestSuggestionsDoNotDegenerateOnAHub(t *testing.T) {
	reset(t)
	author := newActor(t, "author")
	recipient := newActor(t, "dana")

	// A hub plus spokes, each spoke linking back to the hub: the shape a real
	// wiki takes, and the one the project's own documentation produced.
	hub := newDoc(t, author, "Overview")
	spokes := make([]document.Document, 0, 6)
	for _, name := range []string{"MCP", "Permissions", "Linking", "Search", "Automations", "Decisions"} {
		spoke := newDoc(t, author, name)
		link(t, author, hub, spoke)
		link(t, author, spoke, hub)
		spokes = append(spokes, spoke)
	}

	suggestions := func(from document.Document) []string {
		t.Helper()
		preview, err := svc.Preview(ctx(), author, from.ID.String(), recipient.Email, domain.PermissionRead)
		if err != nil {
			t.Fatalf("preview: %v", err)
		}
		out := make([]string, 0, len(preview.Suggestions))
		for _, s := range preview.Suggestions {
			out = append(out, s.Title)
		}
		return out
	}

	t.Run("a spoke suggests only what it links to", func(t *testing.T) {
		got := suggestions(spokes[0])
		// It links only to the hub. Reaching the other five through the hub
		// would mean sharing one page proposes the whole knowledge base.
		if len(got) != 1 || got[0] != "Overview" {
			t.Errorf("suggestions = %v, want just the hub", got)
		}
	})

	t.Run("the hub suggests everything, which is correct", func(t *testing.T) {
		// A page that genuinely links to all of them should propose all of
		// them. The problem was never breadth; it was breadth without cause.
		if got := suggestions(hub); len(got) != len(spokes) {
			t.Errorf("hub suggested %d, want all %d spokes", len(got), len(spokes))
		}
	})

	t.Run("depth is configurable for callers that want reach", func(t *testing.T) {
		deep := sharing.New(st, sharing.WithSuggestionDepth(3))
		preview, err := deep.Preview(ctx(), author, spokes[0].ID.String(),
			recipient.Email, domain.PermissionRead)
		if err != nil {
			t.Fatal(err)
		}
		if len(preview.Suggestions) <= 1 {
			t.Errorf("depth 3 reached %d documents; the option is not taking effect",
				len(preview.Suggestions))
		}
	})
}

// Sharing as an editor with someone who can only read upgrades them; sharing
// as a reader with an editor leaves them as they are. Before, any existing
// grant made the share a silent no-op, so "can edit" for a reader did nothing.
func TestShareUpgradesButNeverDowngrades(t *testing.T) {
	reset(t)
	author := newActor(t, "author")
	dana := newActor(t, "dana")
	doc := newDoc(t, author, "Runbook", "ops")

	share := func(permission domain.Permission) sharing.ShareResult {
		t.Helper()
		res, err := svc.Share(ctx(), author, sharing.ShareRequest{
			DocumentRefs: []string{doc.ID.String()}, Recipient: dana.Email, Permission: permission,
		})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	permission := func() domain.Permission {
		t.Helper()
		preview, err := svc.Preview(ctx(), author, doc.ID.String(), dana.Email, domain.PermissionRead)
		if err != nil {
			t.Fatal(err)
		}
		return preview.CurrentPermission
	}

	if got := permission(); got != "" {
		t.Fatalf("before any share, current permission = %q, want none", got)
	}
	share(domain.PermissionRead)
	if got := permission(); got != domain.PermissionRead {
		t.Fatalf("after a read share, current permission = %q", got)
	}

	t.Run("a reader shared with as an editor becomes one", func(t *testing.T) {
		res := share(domain.PermissionWrite)
		if len(res.Granted) != 1 {
			t.Fatalf("granted %d, skipped %+v: the upgrade was skipped", len(res.Granted), res.Skipped)
		}
		if got := permission(); got != domain.PermissionWrite {
			t.Errorf("current permission = %q, want write", got)
		}
		dana.GroupIDs = []uuid.UUID{domain.EveryoneGroupID}
		if _, err := docs.Update(ctx(), dana, doc.ID.String(), document.UpdateInput{Title: ptr("Runbook, edited by Dana")}); err != nil {
			t.Errorf("the upgraded reader cannot edit: %v", err)
		}
	})

	t.Run("an editor shared with as a reader stays an editor", func(t *testing.T) {
		res := share(domain.PermissionRead)
		if len(res.Granted) != 0 || len(res.Skipped) != 1 {
			t.Errorf("granted %d skipped %d, want the share skipped", len(res.Granted), len(res.Skipped))
		}
		if got := permission(); got != domain.PermissionWrite {
			t.Errorf("current permission = %q: a share downgraded an editor", got)
		}
	})

	t.Run("sharing by tag never downgrades either", func(t *testing.T) {
		if _, err := svc.ShareByTag(ctx(), author, []string{"ops"}, dana.Email, domain.PermissionRead); err != nil {
			t.Fatal(err)
		}
		if got := permission(); got != domain.PermissionWrite {
			t.Errorf("current permission = %q after a read share by tag", got)
		}
	})

	t.Run("the creator already has everything", func(t *testing.T) {
		preview, err := svc.Preview(ctx(), author, doc.ID.String(), author.Email, domain.PermissionWrite)
		if err != nil {
			t.Fatal(err)
		}
		if preview.CurrentPermission != domain.PermissionWrite {
			t.Errorf("the creator's current permission = %q", preview.CurrentPermission)
		}
	})
}

// An access list names people and groups as people call them, beside the email
// or slug a request names them by.
func TestAccessListsSayWhoByName(t *testing.T) {
	reset(t)
	author := newActor(t, "author")
	dana := newActor(t, "dana")
	if _, err := st.CreateGroup(ctx(), sqlcgen.CreateGroupParams{
		ID: domain.NewID(), Slug: "ops-team", Name: "Ops team", CreatedBy: &author.ID,
	}); err != nil {
		t.Fatal(err)
	}
	doc := newDoc(t, author, "Runbook")
	for _, to := range []string{dana.Email, "group:ops-team"} {
		if _, err := svc.Share(ctx(), author, sharing.ShareRequest{DocumentRefs: []string{doc.ID.String()}, Recipient: to}); err != nil {
			t.Fatal(err)
		}
	}

	grants, err := svc.ListAccess(ctx(), author, doc.ID.String())
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]string{}
	for _, g := range grants {
		names[g.Principal.Label] = g.Principal.Name
	}
	if names[dana.Email] != "dana" || names["group:ops-team"] != "Ops team" {
		t.Errorf("names by label = %v", names)
	}
}

func ptr[T any](v T) *T { return &v }
