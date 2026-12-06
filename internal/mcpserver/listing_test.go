package mcpserver_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
)

type listPage struct {
	Documents []struct {
		Address string `json:"address"`
	} `json:"documents"`
	More       bool `json:"more"`
	NextOffset int  `json:"next_offset"`
}

// A listing cut at its page size has to say so: one that quietly stopped at
// 50 read as "this folder holds 50", and a folder could not be shared by
// listing it.
func TestListDocumentsPages(t *testing.T) {
	h := setup(t)
	session := h.connect(t, "sub-pager", "pager@acme.test")
	actor := actorFor(t, h, "pager@acme.test")

	for i := range 5 {
		create(t, h, actor, "se/proposals", fmt.Sprintf("Proposal %d", i))
	}
	create(t, h, actor, "se-old", "Not In The Folder")

	var first listPage
	structured(t, session, "list_documents", map[string]any{"path": "se", "limit": 2}, &first)
	if len(first.Documents) != 2 || !first.More || first.NextOffset != 2 {
		t.Fatalf("first page = %d documents, more %v, next %d; want 2, true, 2",
			len(first.Documents), first.More, first.NextOffset)
	}

	var last listPage
	structured(t, session, "list_documents", map[string]any{"path": "se", "limit": 2, "offset": 4}, &last)
	if len(last.Documents) != 1 || last.More {
		t.Errorf("last page = %d documents, more %v; want 1, false", len(last.Documents), last.More)
	}

	var spaced listPage
	structured(t, session, "list_documents", map[string]any{"path": "wiki:se/proposals"}, &spaced)
	if len(spaced.Documents) != 5 {
		t.Errorf("a folder written as wiki:se/proposals listed %d documents, want 5", len(spaced.Documents))
	}
	if msg, isErr := call(t, session, "list_documents", map[string]any{"path": "nowhere:se"}); !isErr || !strings.Contains(msg, "unknown space") {
		t.Errorf("a folder in no space: %s", msg)
	}

	var all listPage
	structured(t, session, "list_documents", map[string]any{"path": "se"}, &all)
	for _, d := range all.Documents {
		if strings.HasPrefix(d.Address, "wiki:se-old/") {
			t.Errorf("listing se returned %s: a folder is not a string prefix", d.Address)
		}
	}
	if len(all.Documents) != 5 {
		t.Errorf("se holds %d documents, want 5", len(all.Documents))
	}
}

func TestListDocumentsCapsAtTwoHundredAndSaysSo(t *testing.T) {
	h := setup(t)
	session := h.connect(t, "sub-many", "many@acme.test")
	actor := actorFor(t, h, "many@acme.test")
	for i := range 201 {
		create(t, h, actor, "bulk", fmt.Sprintf("Page %03d", i))
	}

	var page listPage
	structured(t, session, "list_documents", map[string]any{"path": "bulk", "limit": 300}, &page)
	if len(page.Documents) != 200 || !page.More || page.NextOffset != 200 {
		t.Errorf("asked for 300, got %d documents, more %v, next %d; want 200, true, 200",
			len(page.Documents), page.More, page.NextOffset)
	}
}

func TestSearchPagesWithinAFolder(t *testing.T) {
	h := setup(t)
	session := h.connect(t, "sub-seeker", "seeker@acme.test")
	actor := actorFor(t, h, "seeker@acme.test")
	for i := range 3 {
		createWith(t, h, actor, "se/proposals", fmt.Sprintf("Zephyrine plan %d", i), "zephyrine rollout notes")
	}
	createWith(t, h, actor, "se-old", "Zephyrine archive", "zephyrine rollout notes")
	h.drain(t)

	type hits struct {
		Hits []struct {
			Address string `json:"address"`
		} `json:"hits"`
		Found    int  `json:"found"`
		More     bool `json:"more"`
		NextPage int  `json:"next_page"`
	}
	var first hits
	structured(t, session, "search", map[string]any{"query": "zephyrine", "path": "se", "limit": 2}, &first)
	if first.Found != 3 || len(first.Hits) != 2 || !first.More || first.NextPage != 2 {
		t.Fatalf("first page: found %d, %d hits, more %v, next %d; want 3, 2, true, 2",
			first.Found, len(first.Hits), first.More, first.NextPage)
	}
	var spaced hits
	structured(t, session, "search", map[string]any{"query": "zephyrine", "path": "wiki:se"}, &spaced)
	if spaced.Found != 3 {
		t.Errorf("a folder written as wiki:se found %d, want 3", spaced.Found)
	}

	var second hits
	structured(t, session, "search", map[string]any{"query": "zephyrine", "path": "se", "limit": 2, "page": 2}, &second)
	if len(second.Hits) != 1 || second.More {
		t.Errorf("second page: %d hits, more %v; want 1, false", len(second.Hits), second.More)
	}
	for _, h := range append(first.Hits, second.Hits...) {
		if !strings.HasPrefix(h.Address, "wiki:se/") {
			t.Errorf("search in se returned %s", h.Address)
		}
	}
}

/* ---------------------------------------------------------------- helpers -- */

// actorFor resolves a person the harness already connected as.
func actorFor(t *testing.T, h *harness, email string) domain.Actor {
	t.Helper()
	u, err := st.GetUserByEmail(context.Background(), email)
	if err != nil {
		t.Fatalf("no user %s: %v", email, err)
	}
	actor, err := h.auth.ActorByID(context.Background(), u.ID)
	if err != nil {
		t.Fatal(err)
	}
	return actor
}

func create(t *testing.T, h *harness, actor domain.Actor, path, title string) document.Document {
	t.Helper()
	return createWith(t, h, actor, path, title, "body of "+title)
}

func createWith(t *testing.T, h *harness, actor domain.Actor, path, title, content string) document.Document {
	t.Helper()
	d, err := h.docs.Create(context.Background(), actor, document.CreateInput{
		Space: domain.SpaceWiki, Path: path, Title: title, Content: content,
	})
	if err != nil {
		t.Fatalf("create %s/%s: %v", path, title, err)
	}
	return d
}
