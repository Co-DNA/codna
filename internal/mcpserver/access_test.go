package mcpserver_test

import (
	"context"
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/sharing"
)

type ownerOut struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

// "CoDNA said not_owner" has to be followable by whose page it is.
func TestADocumentSaysWhoOwnsIt(t *testing.T) {
	h := setup(t)
	ownerSession := h.connect(t, "sub-owner", "owner@acme.test")
	editorSession := h.connect(t, "sub-editor", "editor@acme.test")
	owner := actorFor(t, h, "owner@acme.test")
	doc := create(t, h, owner, "medspace", "Test")
	share(t, h, owner, doc.ID.String(), "editor@acme.test", domain.PermissionWrite)

	got, _ := call(t, editorSession, "get_document", map[string]any{"document": doc.Address.String()})
	if !strings.Contains(got, "\nowner: owner@acme.test <owner@acme.test>\n") {
		t.Errorf("get_document does not say whose it is:\n%s", got)
	}

	var listed struct {
		Documents []struct {
			Owner   *ownerOut `json:"owner"`
			Created string    `json:"created_at"`
		} `json:"documents"`
	}
	structured(t, editorSession, "list_documents", map[string]any{"path": "medspace"}, &listed)
	if len(listed.Documents) != 1 || listed.Documents[0].Owner == nil ||
		listed.Documents[0].Owner.Email != "owner@acme.test" || listed.Documents[0].Created == "" {
		t.Errorf("list_documents owners = %+v", listed.Documents)
	}

	t.Run("an edit is credited in the history", func(t *testing.T) {
		call(t, editorSession, "update_document", map[string]any{
			"document": doc.Address.String(), "content": "edited", "change_summary": "tidy",
		})
		var history struct {
			Revisions []struct {
				Kind   string    `json:"change_kind"`
				Author *ownerOut `json:"author"`
			} `json:"revisions"`
		}
		structured(t, ownerSession, "document_history", map[string]any{"document": doc.Address.String()}, &history)
		if len(history.Revisions) != 2 {
			t.Fatalf("%d revisions, want 2", len(history.Revisions))
		}
		if a := history.Revisions[0].Author; a == nil || a.Email != "editor@acme.test" {
			t.Errorf("the edit is credited to %+v", a)
		}
		if a := history.Revisions[1].Author; a == nil || a.Email != "owner@acme.test" {
			t.Errorf("the creation is credited to %+v", a)
		}
	})

	t.Run("a refused delete names who can delete it", func(t *testing.T) {
		msg, isErr := call(t, editorSession, "delete_document", map[string]any{"document": doc.Address.String()})
		if !isErr || !strings.Contains(msg, "not_owner") || !strings.Contains(msg, "owner@acme.test") {
			t.Errorf("delete by an editor said: %s", msg)
		}
	})
}

func TestTheOwnerListsWhoCanSeeADocument(t *testing.T) {
	h := setup(t)
	ownerSession := h.connect(t, "sub-owner", "owner@acme.test")
	readerSession := h.connect(t, "sub-reader", "reader@acme.test")
	owner := actorFor(t, h, "owner@acme.test")
	doc := create(t, h, owner, "se", "Offer")
	share(t, h, owner, doc.ID.String(), "reader@acme.test", domain.PermissionRead)
	share(t, h, owner, doc.ID.String(), "group:everyone", domain.PermissionRead)

	var out struct {
		Owner  *ownerOut `json:"owner"`
		Grants []struct {
			Grantee    string `json:"grantee"`
			Permission string `json:"permission"`
			Reason     string `json:"reason"`
		} `json:"grants"`
	}
	structured(t, ownerSession, "list_access", map[string]any{"document": doc.Address.String()}, &out)
	grantees := map[string]string{}
	for _, g := range out.Grants {
		grantees[g.Grantee] = g.Permission
	}
	if grantees["reader@acme.test"] != "read" || grantees["group:everyone"] != "read" || len(grantees) != 2 {
		t.Errorf("grants = %+v", out.Grants)
	}
	if out.Owner == nil || out.Owner.Email != "owner@acme.test" {
		t.Errorf("owner = %+v", out.Owner)
	}

	msg, isErr := call(t, readerSession, "list_access", map[string]any{"document": doc.Address.String()})
	if !isErr || !strings.Contains(msg, "owner@acme.test") {
		t.Errorf("a reader listing access was told: %s", msg)
	}
}

func TestSharedWithListsWhatOnePersonWasGiven(t *testing.T) {
	h := setup(t)
	ownerSession := h.connect(t, "sub-owner", "owner@acme.test")
	h.connect(t, "sub-theo", "theo@acme.test")
	h.connect(t, "sub-other", "other@acme.test")
	owner := actorFor(t, h, "owner@acme.test")
	other := actorFor(t, h, "other@acme.test")

	direct := create(t, h, owner, "se/proposals", "Direct")
	everyone := create(t, h, owner, "se/proposals", "For Everyone")
	both := create(t, h, owner, "se", "Both Ways")
	create(t, h, owner, "se", "Not Shared")
	elsewhere := create(t, h, owner, "hr", "Elsewhere")
	notMine := create(t, h, other, "se", "Not Mine")

	share(t, h, owner, direct.ID.String(), "theo@acme.test", domain.PermissionRead)
	share(t, h, owner, everyone.ID.String(), "group:everyone", domain.PermissionRead)
	share(t, h, owner, both.ID.String(), "theo@acme.test", domain.PermissionWrite)
	share(t, h, owner, both.ID.String(), "group:everyone", domain.PermissionRead)
	share(t, h, owner, elsewhere.ID.String(), "theo@acme.test", domain.PermissionRead)
	share(t, h, other, notMine.ID.String(), "theo@acme.test", domain.PermissionRead)

	type doc struct {
		Address    string `json:"address"`
		Permission string `json:"permission"`
		Via        []struct {
			Grantee string `json:"grantee"`
		} `json:"via"`
	}
	var out struct {
		Person    string `json:"person"`
		Documents []doc  `json:"documents"`
	}
	structured(t, ownerSession, "shared_with", map[string]any{"person": "theo@acme.test", "folder": "se"}, &out)

	got := map[string]doc{}
	for _, d := range out.Documents {
		got[d.Address] = d
	}
	if len(got) != 3 {
		t.Fatalf("theo was given %d documents in se, want 3: %+v", len(got), out.Documents)
	}
	if d := got[direct.Address.String()]; d.Permission != "read" || len(d.Via) != 1 || d.Via[0].Grantee != "theo@acme.test" {
		t.Errorf("direct = %+v", d)
	}
	if d := got[everyone.Address.String()]; len(d.Via) != 1 || d.Via[0].Grantee != "group:everyone" {
		t.Errorf("for everyone = %+v", d)
	}
	if d := got[both.Address.String()]; d.Permission != "write" || len(d.Via) != 2 {
		t.Errorf("both ways = %+v; want write, through two grants", d)
	}
	if _, listed := got[notMine.Address.String()]; listed {
		t.Error("someone else's share was listed")
	}
}

func share(t *testing.T, h *harness, actor domain.Actor, ref, recipient string, permission domain.Permission) {
	t.Helper()
	res, err := h.sharing.Share(context.Background(), actor, sharing.ShareRequest{
		DocumentRefs: []string{ref}, Recipient: recipient, Permission: permission,
	})
	if err != nil || len(res.Granted) != 1 {
		t.Fatalf("share %s with %s: %+v, %v", ref, recipient, res, err)
	}
}
