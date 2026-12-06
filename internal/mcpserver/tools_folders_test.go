package mcpserver_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Co-DNA/codna/internal/domain"
)

// "Share se/ with j, write", once, instead of every page and an automation
// per folder and person.
func TestAFolderIsSharedFromNowOn(t *testing.T) {
	h := setup(t)
	session := h.connect(t, "sub-owner", "owner@acme.test")
	h.connect(t, "sub-j", "j@acme.test")
	h.connect(t, "sub-t", "theodor@acme.test")
	owner := actorFor(t, h, "owner@acme.test")
	j := actorFor(t, h, "j@acme.test")
	offer := createWith(t, h, owner, "se/proposals", "Offer", "See the [terms](../../legal/terms.md).")
	createWith(t, h, owner, "legal", "Terms", "terms")
	h.drain(t)

	var preview struct {
		Folder    string `json:"folder"`
		Documents []struct {
			Address string `json:"address"`
		} `json:"documents"`
		Suggestions []struct {
			Address    string   `json:"address"`
			LinkedFrom []string `json:"linked_from"`
		} `json:"suggestions"`
	}
	structured(t, session, "preview_share", map[string]any{"folder": "wiki:se", "recipient": "j@acme.test"}, &preview)
	if preview.Folder != "wiki:se" || len(preview.Documents) != 1 ||
		len(preview.Suggestions) != 1 || preview.Suggestions[0].Address != "wiki:legal/terms" {
		t.Fatalf("folder preview = %+v", preview)
	}

	var shared struct {
		Shares []struct {
			Folder  string `json:"folder"`
			Grantee string `json:"grantee"`
		} `json:"folder_shares"`
		Granted []string `json:"granted"`
	}
	structured(t, session, "share_folder", map[string]any{
		"folder": "wiki:se, wiki:hr", "recipient": "j@acme.test, theodor@acme.test", "permission": "write",
	}, &shared)
	if len(shared.Shares) != 4 || len(shared.Granted) != 1 || shared.Granted[0] != offer.Address.String() {
		t.Fatalf("share_folder = %+v", shared)
	}

	msg, isErr := call(t, session, "create_document", map[string]any{
		"space": "wiki", "path": "se/proposals", "title": "Next Offer", "content": "next",
	})
	if isErr {
		t.Fatal(msg)
	}
	h.drain(t)
	next, err := h.docs.Get(context.Background(), j, "wiki:se/proposals/next-offer")
	if err != nil || !next.Access.CanWrite {
		t.Fatalf("j cannot edit a page written into the shared folder: %+v, %v", next.Access, err)
	}

	listed, _ := call(t, session, "list_folder_shares", map[string]any{})
	for _, want := range []string{"wiki:se", "wiki:hr", "j@acme.test", "theodor@acme.test"} {
		if !strings.Contains(listed, want) {
			t.Errorf("list_folder_shares does not mention %s:\n%s", want, listed)
		}
	}

	if msg, isErr := call(t, session, "unshare_folder", map[string]any{
		"folder": "wiki:se", "recipient": "j@acme.test", "revoke_existing": true,
	}); isErr || !strings.Contains(msg, "2 document(s)") {
		t.Errorf("unshare_folder said: %s", msg)
	}
	if _, err := h.docs.Get(context.Background(), j, offer.ID.String()); err == nil {
		t.Error("j can still open a page the folder share gave")
	}
}

// A large folder's preview was 96 KB: every page, and every suggestion with
// every page linking to it. It is counts for the whole set and short lists,
// the pages the share would add and the most linked-to suggestions first.
func TestAPreviewOfFoldersIsShortAndCountsEverything(t *testing.T) {
	h := setup(t)
	session := h.connect(t, "sub-owner", "owner@acme.test")
	h.connect(t, "sub-j", "j@acme.test")
	owner := actorFor(t, h, "owner@acme.test")

	createWith(t, h, owner, "common", "Glossary", "terms")
	for i := range 60 {
		createWith(t, h, owner, "notes", fmt.Sprintf("Note %02d", i), "own note")
		page := createWith(t, h, owner, "big", fmt.Sprintf("Page %02d", i),
			fmt.Sprintf("See the [glossary](../common/glossary.md) and [my note](../notes/note-%02d.md).", i))
		if i < 10 {
			share(t, h, owner, page.ID.String(), "j@acme.test", domain.PermissionRead)
		}
	}
	createWith(t, h, owner, "small", "Extra One", "x")
	createWith(t, h, owner, "small", "Extra Two", "x")
	h.drain(t)

	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "preview_share", Arguments: map[string]any{
		"folder": "wiki:big, wiki:small", "recipient": "j@acme.test",
	}})
	if err != nil || res.IsError {
		t.Fatalf("preview: %v %+v", err, res)
	}
	raw, _ := json.Marshal(res.StructuredContent)
	if len(raw) > 20_000 {
		t.Errorf("the preview is %d bytes", len(raw))
	}
	var out struct {
		Folder           string `json:"folder"`
		AlreadyHasAccess bool   `json:"already_has_access"`
		Documents        []struct {
			Address string `json:"address"`
		} `json:"documents"`
		DocumentsTotal       int `json:"documents_total"`
		DocumentsAlreadyOpen int `json:"documents_already_open"`
		DocumentsMore        int `json:"documents_more"`
		SuggestionsTotal     int `json:"suggestions_total"`
		Suggestions          []struct {
			Address         string   `json:"address"`
			LinkedFrom      []string `json:"linked_from"`
			LinkedFromCount int      `json:"linked_from_count"`
		} `json:"suggestions"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	if out.Folder != "wiki:big, wiki:small" || out.DocumentsTotal != 62 || out.DocumentsAlreadyOpen != 10 ||
		len(out.Documents) != 25 || out.DocumentsMore != 27 {
		t.Errorf("folders %q: total %d, already open %d, listed %d, more %d; want 62, 10, 25, 27",
			out.Folder, out.DocumentsTotal, out.DocumentsAlreadyOpen, len(out.Documents), out.DocumentsMore)
	}
	if out.SuggestionsTotal != 61 || len(out.Suggestions) != 25 {
		t.Errorf("suggestions: %d listed of %d; want 25 of 61", len(out.Suggestions), out.SuggestionsTotal)
	}
	if first := out.Suggestions[0]; first.Address != "wiki:common/glossary" || first.LinkedFromCount != 60 || len(first.LinkedFrom) != 3 {
		t.Errorf("first suggestion = %+v; want the glossary, linked from all 60, three named", first)
	}
	if out.AlreadyHasAccess {
		t.Error("already_has_access says every page is open to them; 52 are not")
	}

	t.Run("already_has_access means every page in the set", func(t *testing.T) {
		var small struct {
			AlreadyHasAccess bool       `json:"already_has_access"`
			Documents        []struct{} `json:"documents"`
		}
		structured(t, session, "share_folder", map[string]any{"folder": "wiki:small", "recipient": "j@acme.test"}, &struct{}{})
		structured(t, session, "preview_share", map[string]any{"folder": "wiki:small", "recipient": "j@acme.test"}, &small)
		if !small.AlreadyHasAccess || len(small.Documents) != 0 {
			t.Errorf("after sharing the folder: %+v", small)
		}
	})
}
