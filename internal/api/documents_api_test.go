package api_test

import (
	"net/http"
	"strings"
	"testing"
)

// Deleting hides a document from every read; listing tombstones is how the
// people who could restore one find it. The set that sees the listing is the
// set that may restore, so it leaks nothing.
func TestDeletedDocumentsAreListedForRestore(t *testing.T) {
	setup(t)
	author := makeUser(t, "author@codna.test", "Author", testPassword)
	_ = author
	makeUser(t, "dana@codna.test", "Dana", testPassword)
	makeUser(t, "eve@codna.test", "Eve", testPassword)
	ac := newClient(t)
	ac.login("author@codna.test", testPassword)
	dana := newClient(t)
	dana.login("dana@codna.test", testPassword)
	eve := newClient(t)
	eve.login("eve@codna.test", testPassword)

	id := createDoc(t, ac, "wiki:notes/plan", "# Plan\n\nSecret plan.\n")
	if status, body := ac.do("POST", "/api/share", map[string]any{"documents": []string{id}, "recipient": "dana@codna.test"}); status != http.StatusOK {
		t.Fatalf("share: %d %v", status, body)
	}
	if status, _ := ac.do("DELETE", "/api/documents/"+id, nil); status != http.StatusNoContent {
		t.Fatalf("delete: %d", status)
	}

	list := func(c *client, q string) []any {
		t.Helper()
		status, body := c.do("GET", "/api/documents"+q, nil)
		if status != http.StatusOK {
			t.Fatalf("list %s: %d %v", q, status, body)
		}
		return body["documents"].([]any)
	}
	if rows := list(ac, ""); len(rows) != 0 {
		t.Errorf("a deleted document is in the ordinary list: %v", rows)
	}
	rows := list(ac, "?deleted=true")
	if len(rows) != 1 {
		t.Fatalf("author's restore list = %v", rows)
	}
	row := rows[0].(map[string]any)
	if row["deleted_at"] == nil || row["excerpt"] != nil || row["content"] != nil {
		t.Errorf("tombstone row = %v; want deleted_at set and no text", row)
	}
	access := row["access"].(map[string]any)
	if access["can_restore"] != true || access["can_read"] != false {
		t.Errorf("tombstone access = %v", access)
	}
	if got := list(dana, "?deleted=true"); len(got) != 1 {
		t.Errorf("the grantee's restore list = %v; she could restore it", got)
	}
	if got := list(eve, "?deleted=true"); len(got) != 0 {
		t.Errorf("a stranger's restore list = %v", got)
	}

	if status, body := dana.do("POST", "/api/documents/"+id+"/restore", nil); status != http.StatusOK {
		t.Fatalf("restore by the grantee: %d %v", status, body)
	}
	if got := list(ac, "?deleted=true"); len(got) != 0 {
		t.Errorf("restored document still listed as deleted: %v", got)
	}
	if got := list(ac, ""); len(got) != 1 {
		t.Errorf("restored document missing from the list: %v", got)
	}
}

func TestListRowsCarryExcerptAndCanMove(t *testing.T) {
	setup(t)
	author := makeUser(t, "author@codna.test", "Author", testPassword)
	_ = author
	makeUser(t, "dana@codna.test", "Dana", testPassword)
	ac := newClient(t)
	ac.login("author@codna.test", testPassword)
	dana := newClient(t)
	dana.login("dana@codna.test", testPassword)

	long := strings.Repeat("A sentence that goes on and on to make the body longer than an excerpt. ", 8)
	id := createDoc(t, ac, "wiki:notes/long", "# Long\n\n"+long+"\n\nSecond paragraph.\n")
	if status, body := ac.do("POST", "/api/share", map[string]any{"documents": []string{id}, "recipient": "dana@codna.test"}); status != http.StatusOK {
		t.Fatalf("share: %d %v", status, body)
	}

	_, body := ac.do("GET", "/api/documents", nil)
	row := body["documents"].([]any)[0].(map[string]any)
	excerpt, _ := row["excerpt"].(string)
	if excerpt == "" || strings.Contains(excerpt, "\n") || len([]rune(excerpt)) > 161 || !strings.HasSuffix(excerpt, "…") {
		t.Errorf("excerpt = %q", excerpt)
	}
	if _, has := row["content"]; has {
		t.Error("a list row carries the content")
	}
	if row["access"].(map[string]any)["can_move"] != true {
		t.Error("the creator cannot move")
	}
	_, body = dana.do("GET", "/api/documents", nil)
	if body["documents"].([]any)[0].(map[string]any)["access"].(map[string]any)["can_move"] != false {
		t.Error("a read-only grantee can move")
	}

	t.Run("a single document names its creator and revisions their author", func(t *testing.T) {
		_, body := dana.do("GET", "/api/documents/"+id, nil)
		doc := body["document"].(map[string]any)
		creator, _ := doc["creator"].(map[string]any)
		if creator == nil || creator["email"] != "author@codna.test" || creator["name"] != "Author" {
			t.Errorf("creator = %v", doc["creator"])
		}
		if _, has := doc["excerpt"]; has {
			t.Error("a single document carries an excerpt as well as its content")
		}
		_, body = dana.do("GET", "/api/documents/"+id+"/history", nil)
		rev := body["revisions"].([]any)[0].(map[string]any)
		author, _ := rev["author"].(map[string]any)
		if author == nil || author["email"] != "author@codna.test" {
			t.Errorf("revision author = %v", rev["author"])
		}
		_, body = dana.do("GET", "/api/documents/"+id+"/revisions/1", nil)
		if a, _ := body["revision"].(map[string]any)["author"].(map[string]any); a == nil || a["name"] != "Author" {
			t.Errorf("single revision author = %v", body["revision"])
		}
	})
}

// A version asked for by number carries its text even when the text is
// empty, so a client restoring it can tell "this version was empty" from a
// history row, which carries no text at all (restoring one of those as if it
// were empty would blank the page).
func TestARevisionCarriesItsTextEvenWhenEmpty(t *testing.T) {
	setup(t)
	ac := personClient(t, "author@codna.test", "Author")
	id := createDoc(t, ac, "wiki:notes/blank", "# Blank\n\nSome text.\n")
	if status, body := ac.do("PATCH", "/api/documents/"+id, map[string]any{"content": "", "expected_version": 1}); status != http.StatusOK {
		t.Fatalf("empty it: %d %v", status, body)
	}

	_, body := ac.do("GET", "/api/documents/"+id+"/history", nil)
	for _, r := range body["revisions"].([]any) {
		if _, has := r.(map[string]any)["content"]; has {
			t.Errorf("a history row carries content: %v", r)
		}
	}
	_, body = ac.do("GET", "/api/documents/"+id+"/revisions/2", nil)
	if content, has := body["revision"].(map[string]any)["content"]; !has || content != "" {
		t.Errorf("the empty version's content = %v (present %v); want \"\"", content, has)
	}
	_, body = ac.do("GET", "/api/documents/"+id+"/revisions/1", nil)
	if content := body["revision"].(map[string]any)["content"]; content != "# Blank\n\nSome text.\n" {
		t.Errorf("v1's content = %q", content)
	}
}

func TestListFiltersByStatus(t *testing.T) {
	setup(t)
	admin := personClient(t, "owner@codna.test", "Owner")
	createDoc(t, admin, "wiki:notes/live", "# Live\n")
	status, body := admin.do("POST", "/api/documents", map[string]any{
		"space": "wiki", "path": "notes", "slug": "draft", "title": "Draft", "content": "# Draft\n", "status": "draft",
	})
	if status != http.StatusCreated {
		t.Fatalf("create draft: %d %v", status, body)
	}
	_, body = admin.do("GET", "/api/documents?status=draft", nil)
	if got := names(body["documents"].([]any), "slug"); !equalStrings(got, []string{"draft"}) {
		t.Errorf("status=draft = %v", got)
	}
	_, body = admin.do("GET", "/api/documents", nil)
	if got := len(body["documents"].([]any)); got != 2 {
		t.Errorf("unfiltered = %d rows, want both", got)
	}
}

// How widely a document is shared is said to whoever may share it -- the
// people who may already ask whom it is shared with -- on a page, a list row
// and a tree row alike, and to nobody else.
func TestOnlyASharerSeesHowWidelyADocumentIsShared(t *testing.T) {
	setup(t)
	owner := personClient(t, "owner@codna.test", "Owner")
	dana := personClient(t, "dana@codna.test", "Dana")
	erin := personClient(t, "erin@codna.test", "Erin")

	id := createDoc(t, owner, "wiki:notes/plan", "# Plan\n")
	createDoc(t, owner, "wiki:notes/solo", "# Solo\n")

	sharing := func(c *client) map[string]any {
		t.Helper()
		status, body := c.do("GET", "/api/documents/"+id, nil)
		if status != http.StatusOK {
			t.Fatalf("get: %d %v", status, body)
		}
		s, _ := body["document"].(map[string]any)["sharing"].(map[string]any)
		return s
	}
	share := func(recipient, permission string) {
		t.Helper()
		if status, body := owner.do("POST", "/api/share", map[string]any{
			"documents": []string{id}, "recipient": recipient, "permission": permission,
		}); status != http.StatusOK {
			t.Fatalf("share with %s: %d %v", recipient, status, body)
		}
	}

	if s := sharing(owner); s == nil || s["grants"] != float64(0) || s["everyone"] != false {
		t.Errorf("an unshared document's sharing = %v, want 0 grants: only you", s)
	}
	share("dana@codna.test", "read")
	if s := sharing(owner); s["grants"] != float64(1) || s["everyone"] != false {
		t.Errorf("after one share, sharing = %v", s)
	}
	// A reader may not share, so is not told. An editor may (adr/0020), and
	// needs to know how widely it is shared before widening it further.
	share("erin@codna.test", "write")
	_, body := dana.do("GET", "/api/documents/"+id, nil)
	if s, has := body["document"].(map[string]any)["sharing"]; has {
		t.Errorf("a reader, who may not share, sees sharing = %v", s)
	}
	if s := sharing(erin); s == nil || s["grants"] != float64(2) {
		t.Errorf("an editor, who may share, sees sharing = %v, want 2 grants", s)
	}
	share("everyone", "read")
	if s := sharing(owner); s["grants"] != float64(3) || s["everyone"] != true {
		t.Errorf("after sharing with Everyone, sharing = %v, want 3 grants and everyone", s)
	}

	rowsOf := func(c *client, path string) map[string]map[string]any {
		t.Helper()
		status, body := c.do("GET", path, nil)
		if status != http.StatusOK {
			t.Fatalf("%s: %d %v", path, status, body)
		}
		out := map[string]map[string]any{}
		for _, r := range body["documents"].([]any) {
			row := r.(map[string]any)
			out[row["slug"].(string)] = row
		}
		return out
	}
	for _, path := range []string{"/api/documents", "/api/documents/tree?space=wiki&path=notes"} {
		rows := rowsOf(owner, path)
		if s, _ := rows["plan"]["sharing"].(map[string]any); s == nil || s["grants"] != float64(3) || s["everyone"] != true {
			t.Errorf("%s: the shared row's sharing = %v", path, rows["plan"]["sharing"])
		}
		if s, _ := rows["solo"]["sharing"].(map[string]any); s == nil || s["grants"] != float64(0) || s["everyone"] != false {
			t.Errorf("%s: the unshared row's sharing = %v", path, rows["solo"]["sharing"])
		}
		if s, has := rowsOf(dana, path)["plan"]["sharing"]; has {
			t.Errorf("%s: a reader's row carries sharing = %v", path, s)
		}
		if s, _ := rowsOf(erin, path)["plan"]["sharing"].(map[string]any); s == nil || s["grants"] != float64(3) {
			t.Errorf("%s: an editor's row carries sharing = %v, want 3 grants", path, s)
		}
	}
}

// The editor puts a page's frontmatter at the top of its text and sends it
// back there (docs/adr/0049): frontmatter_text is the block, and
// frontmatter_in_content says the block sent is the whole of it.
func TestTheEditorWritesFrontmatterAtTheTop(t *testing.T) {
	setup(t)
	ac := personClient(t, "author@codna.test", "Author")
	id := createDoc(t, ac, "wiki:notes/runbook", "# Runbook\n\nSteps.\n")

	save := func(content string, version int) (int, map[string]any) {
		t.Helper()
		return ac.do("PATCH", "/api/documents/"+id, map[string]any{
			"content": content, "expected_version": version, "frontmatter_in_content": true,
		})
	}

	status, body := save("---\nowner: ops\n---\n\n# Runbook\n\nSteps.\n", 1)
	if status != http.StatusOK {
		t.Fatalf("save: %d %v", status, body)
	}
	doc := body["document"].(map[string]any)
	if doc["content"] != "# Runbook\n\nSteps.\n" || doc["frontmatter_text"] != "---\nowner: ops\n---\n\n" {
		t.Errorf("content %q, frontmatter_text %q", doc["content"], doc["frontmatter_text"])
	}
	if fm := doc["frontmatter"].(map[string]any); fm["owner"] != "ops" {
		t.Errorf("frontmatter = %v", fm)
	}

	t.Run("a block that does not read is refused with the line it is on", func(t *testing.T) {
		status, body := save("---\nowner: [ops\n---\n\nSteps.\n", 2)
		if status != http.StatusBadRequest {
			t.Fatalf("status %d, want 400: %v", status, body)
		}
		e, _ := body["error"].(map[string]any)
		if msg, _ := e["message"].(string); !strings.Contains(msg, "frontmatter at the top") || !strings.Contains(msg, "on line 2:") {
			t.Errorf("message = %v", body)
		}
	})

	t.Run("a version gives its own block", func(t *testing.T) {
		_, body := ac.do("GET", "/api/documents/"+id+"/revisions/2", nil)
		if got := body["revision"].(map[string]any)["frontmatter_text"]; got != "---\nowner: ops\n---\n\n" {
			t.Errorf("v2's frontmatter_text = %q", got)
		}
	})

	t.Run("taking the block out takes the frontmatter away", func(t *testing.T) {
		status, body := save("# Runbook\n\nSteps.\n", 2)
		if status != http.StatusOK {
			t.Fatalf("save: %d %v", status, body)
		}
		doc := body["document"].(map[string]any)
		if _, has := doc["frontmatter_text"]; has {
			t.Errorf("frontmatter_text = %q, want none", doc["frontmatter_text"])
		}
	})
}
