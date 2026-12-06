package api_test

import (
	"net/http"
	"testing"

	"github.com/Co-DNA/codna/internal/domain"
)

// createDoc makes a document at an address and returns its id.
func createDoc(t *testing.T, c *client, address, content string, tags ...string) string {
	t.Helper()
	addr, err := domain.ParseAddress(address)
	if err != nil {
		t.Fatal(err)
	}
	if tags == nil {
		tags = []string{}
	}
	status, body := c.do("POST", "/api/documents", map[string]any{
		"space": string(addr.Space), "path": addr.Path, "slug": addr.Slug,
		"title": addr.Slug, "content": content, "tags": tags,
	})
	if status != http.StatusCreated {
		t.Fatalf("create %s: %d %v", address, status, body)
	}
	return docID(body)
}

func names(rows []any, key string) []string {
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.(map[string]any)[key].(string))
	}
	return out
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// The tree is one level at a time, folders are what visible documents imply,
// and a folder holding nothing you can see is not there for you.
func TestDocumentTree(t *testing.T) {
	setup(t)
	admin := personClient(t, "owner@codna.test", "Owner")
	createDoc(t, admin, "wiki:codna/overview", "# Overview\n\nWhat Codna is.\n")
	createDoc(t, admin, "wiki:codna/adr/0001-x", "# ADR 1\n")
	createDoc(t, admin, "wiki:codna-old/legacy", "# Legacy\n")
	createDoc(t, admin, "wiki:readme", "# Readme\n\nStart here.\n")

	status, body := admin.do("GET", "/api/documents/tree?space=wiki", nil)
	if status != http.StatusOK {
		t.Fatalf("root: %d %v", status, body)
	}
	folders := body["folders"].([]any)
	if got := names(folders, "name"); !equalStrings(got, []string{"codna", "codna-old"}) {
		t.Errorf("root folders = %v", got)
	}
	codna := folders[0].(map[string]any)
	if codna["path"] != "codna" || codna["documents"].(float64) != 2 || codna["has_folders"] != true {
		t.Errorf("codna folder = %v", codna)
	}
	old := folders[1].(map[string]any)
	if old["documents"].(float64) != 1 || old["has_folders"] != false {
		t.Errorf("codna-old folder = %v", old)
	}
	docs := body["documents"].([]any)
	if got := names(docs, "slug"); !equalStrings(got, []string{"readme"}) {
		t.Errorf("root documents = %v", got)
	}
	row := docs[0].(map[string]any)
	if _, has := row["content"]; has {
		t.Error("a tree row carries the full content")
	}
	if row["excerpt"] != "Start here." {
		t.Errorf("excerpt = %q", row["excerpt"])
	}

	status, body = admin.do("GET", "/api/documents/tree?space=wiki&path=codna", nil)
	if status != http.StatusOK {
		t.Fatalf("codna: %d %v", status, body)
	}
	if got := names(body["folders"].([]any), "path"); !equalStrings(got, []string{"codna/adr"}) {
		t.Errorf("codna folders = %v", got)
	}
	if got := names(body["documents"].([]any), "slug"); !equalStrings(got, []string{"overview"}) {
		t.Errorf("codna documents = %v", got)
	}

	t.Run("a stranger sees an empty space", func(t *testing.T) {
		makeUser(t, "dana@codna.test", "Dana", testPassword)
		dana := newClient(t)
		dana.login("dana@codna.test", testPassword)
		status, body := dana.do("GET", "/api/documents/tree?space=wiki", nil)
		if status != http.StatusOK || len(body["folders"].([]any)) != 0 || len(body["documents"].([]any)) != 0 {
			t.Errorf("stranger: %d %v", status, body)
		}
	})
	t.Run("the space is required", func(t *testing.T) {
		if status, body := admin.do("GET", "/api/documents/tree", nil); status != http.StatusBadRequest || errCode(body) != "invalid" {
			t.Errorf("no space: %d %v", status, body)
		}
		if status, _ := admin.do("GET", "/api/documents/tree?space=attic", nil); status != http.StatusBadRequest {
			t.Errorf("bad space: %d", status)
		}
	})
}

// folders asks for every folder of a space and returns their paths in the
// order given, and each one's count.
func folders(t *testing.T, c *client, space string) ([]string, map[string]float64) {
	t.Helper()
	status, body := c.do("GET", "/api/folders?space="+space, nil)
	if status != http.StatusOK {
		t.Fatalf("folders in %s: %d %v", space, status, body)
	}
	if body["space"] != space {
		t.Errorf("space = %v, want %s", body["space"], space)
	}
	rows := body["folders"].([]any)
	counts := map[string]float64{}
	for _, r := range rows {
		f := r.(map[string]any)
		if len(f) != 2 {
			t.Errorf("a folder carries more than its path and count: %v", f)
		}
		counts[f["path"].(string)] = f["documents"].(float64)
	}
	return names(rows, "path"), counts
}

// treeCounts walks the whole tree of a space, a level at a time as the
// sidebar does, and returns each folder's count as the tree gives it.
func treeCounts(t *testing.T, c *client, space string) map[string]float64 {
	t.Helper()
	counts := map[string]float64{}
	var walk func(path string)
	walk = func(path string) {
		status, body := c.do("GET", "/api/documents/tree?space="+space+"&path="+path, nil)
		if status != http.StatusOK {
			t.Fatalf("tree %s:%s: %d %v", space, path, status, body)
		}
		for _, r := range body["folders"].([]any) {
			f := r.(map[string]any)
			counts[f["path"].(string)] = f["documents"].(float64)
			walk(f["path"].(string))
		}
	}
	walk("")
	return counts
}

// The folders of a space are the tree's folders, every level at once: what a
// visible document implies, its parents included, counted as the tree counts
// them -- and a folder holding nothing a person can read is not there for them.
func TestFolders(t *testing.T) {
	setup(t)
	owner := personClient(t, "owner@codna.test", "Owner")
	createDoc(t, owner, "wiki:codna/overview", "# Overview\n")
	adr := createDoc(t, owner, "wiki:codna/adr/0001-x", "# ADR 1\n")
	createDoc(t, owner, "wiki:codna/adr/0002-y", "# ADR 2\n")
	legacy := createDoc(t, owner, "wiki:codna-old/legacy", "# Legacy\n")
	createDoc(t, owner, "wiki:a/b/c/deep", "# Deep\n")
	createDoc(t, owner, "wiki:readme", "# Readme\n")
	createDoc(t, owner, "output:reports/q3", "# Q3\n")
	// Drafts and archived documents are in the tree's counts, so in these.
	for _, s := range []string{"draft", "archived"} {
		if status, body := owner.do("POST", "/api/documents", map[string]any{
			"space": "wiki", "path": "codna", "slug": s, "title": s, "content": "# " + s + "\n", "status": s,
		}); status != http.StatusCreated {
			t.Fatalf("create %s: %d %v", s, status, body)
		}
	}
	dana := personClient(t, "dana@codna.test", "Dana")

	// matchesTree checks that every folder the tree shows a person is listed,
	// with the tree's count, and nothing else is.
	matchesTree := func(t *testing.T, c *client, who string) {
		t.Helper()
		_, got := folders(t, c, "wiki")
		want := treeCounts(t, c, "wiki")
		if len(got) != len(want) {
			t.Errorf("%s: folders %v, the tree %v", who, got, want)
		}
		for path, n := range want {
			if got[path] != n {
				t.Errorf("%s: %s holds %v, the tree says %v", who, path, got[path], n)
			}
		}
	}

	t.Run("every folder, its parents too, each straight after its parent", func(t *testing.T) {
		paths, counts := folders(t, owner, "wiki")
		want := []string{"a", "a/b", "a/b/c", "codna", "codna/adr", "codna-old"}
		if !equalStrings(paths, want) {
			t.Errorf("paths = %v, want %v", paths, want)
		}
		for path, n := range map[string]float64{
			"a": 1, "a/b": 1, "a/b/c": 1, "codna": 5, "codna/adr": 2, "codna-old": 1,
		} {
			if counts[path] != n {
				t.Errorf("%s holds %v, want %v", path, counts[path], n)
			}
		}
		matchesTree(t, owner, "owner")

		paths, _ = folders(t, owner, "output")
		if !equalStrings(paths, []string{"reports"}) {
			t.Errorf("output = %v", paths)
		}
	})

	t.Run("nothing a reader cannot see into", func(t *testing.T) {
		if paths, _ := folders(t, dana, "wiki"); len(paths) != 0 {
			t.Errorf("a stranger sees %v", paths)
		}
		// One document shared shows its folders, counting only what she reads.
		share(t, owner, adr, "dana@codna.test")
		paths, counts := folders(t, dana, "wiki")
		if !equalStrings(paths, []string{"codna", "codna/adr"}) || counts["codna"] != 1 || counts["codna/adr"] != 1 {
			t.Errorf("after one share: %v %v", paths, counts)
		}
		matchesTree(t, dana, "dana")
		// And through a group as through a name.
		share(t, owner, legacy, "everyone")
		paths, _ = folders(t, dana, "wiki")
		if !equalStrings(paths, []string{"codna", "codna/adr", "codna-old"}) {
			t.Errorf("after a share with everyone: %v", paths)
		}
		matchesTree(t, dana, "dana")
	})

	t.Run("a deleted document counts for nothing", func(t *testing.T) {
		for _, id := range []string{adr, legacy} {
			if status, _ := owner.do("DELETE", "/api/documents/"+id, nil); status != http.StatusNoContent {
				t.Fatalf("delete: %d", status)
			}
		}
		paths, counts := folders(t, owner, "wiki")
		if !equalStrings(paths, []string{"a", "a/b", "a/b/c", "codna", "codna/adr"}) {
			t.Errorf("paths = %v; codna-old held only what was deleted", paths)
		}
		if counts["codna"] != 4 || counts["codna/adr"] != 1 {
			t.Errorf("counts = %v", counts)
		}
		matchesTree(t, owner, "owner")
		if paths, _ := folders(t, dana, "wiki"); len(paths) != 0 {
			t.Errorf("dana still sees %v; both her documents are gone", paths)
		}
	})

	t.Run("the space is required", func(t *testing.T) {
		if status, body := owner.do("GET", "/api/folders", nil); status != http.StatusBadRequest || errCode(body) != "invalid" {
			t.Errorf("no space: %d %v", status, body)
		}
		if status, body := owner.do("GET", "/api/folders?space=attic", nil); status != http.StatusBadRequest || errCode(body) != "invalid" {
			t.Errorf("bad space: %d %v", status, body)
		}
	})
}

// A path names a folder, not a string prefix; sorting is by what was asked.
func TestListDocumentsFolderBoundaryAndSort(t *testing.T) {
	setup(t)
	admin := personClient(t, "owner@codna.test", "Owner")
	createDoc(t, admin, "wiki:eng/b-second", "# B\n")
	createDoc(t, admin, "wiki:eng/a-first", "# A\n")
	createDoc(t, admin, "wiki:eng-old/legacy", "# Legacy\n")

	status, body := admin.do("GET", "/api/documents?path=eng", nil)
	if status != http.StatusOK {
		t.Fatalf("list: %d %v", status, body)
	}
	if got := names(body["documents"].([]any), "slug"); !equalStrings(got, []string{"a-first", "b-second"}) {
		t.Errorf("path=eng (newest first) = %v; eng-old must not be included", got)
	}
	_, body = admin.do("GET", "/api/documents?path=eng&sort=title", nil)
	if got := names(body["documents"].([]any), "slug"); !equalStrings(got, []string{"a-first", "b-second"}) {
		t.Errorf("sort=title = %v", got)
	}
	// Titles here equal slugs, so title order differs from creation order only
	// when it does; make the difference visible with the reverse case.
	createDoc(t, admin, "wiki:eng/c-newest", "# C\n")
	_, body = admin.do("GET", "/api/documents?path=eng", nil)
	if got := names(body["documents"].([]any), "slug"); got[0] != "c-newest" {
		t.Errorf("default order is newest first, got %v", got)
	}
	_, body = admin.do("GET", "/api/documents?path=eng&sort=title", nil)
	if got := names(body["documents"].([]any), "slug"); !equalStrings(got, []string{"a-first", "b-second", "c-newest"}) {
		t.Errorf("sort=title = %v", got)
	}
	if status, body := admin.do("GET", "/api/documents?sort=bogus", nil); status != http.StatusBadRequest || errCode(body) != "invalid" {
		t.Errorf("bad sort: %d %v", status, body)
	}
}

// exact lists what is directly in a folder, for its own page, which shows
// its subfolders apart; without it, a folder means everything beneath.
func TestListDocumentsDirectlyInAFolder(t *testing.T) {
	setup(t)
	admin := personClient(t, "owner@codna.test", "Owner")
	createDoc(t, admin, "wiki:eng/handbook", "# Handbook\n")
	createDoc(t, admin, "wiki:eng/runbooks/deploys", "# Deploys\n")
	createDoc(t, admin, "wiki:welcome", "# Welcome\n")

	_, body := admin.do("GET", "/api/documents?space=wiki&path=eng&sort=title", nil)
	if got := names(body["documents"].([]any), "slug"); !equalStrings(got, []string{"deploys", "handbook"}) {
		t.Errorf("path=eng = %v; everything beneath", got)
	}
	_, body = admin.do("GET", "/api/documents?space=wiki&path=eng&exact=1", nil)
	if got := names(body["documents"].([]any), "slug"); !equalStrings(got, []string{"handbook"}) {
		t.Errorf("path=eng&exact=1 = %v; only what is directly in eng", got)
	}
	// The top of a space is a folder too.
	_, body = admin.do("GET", "/api/documents?space=wiki&exact=1", nil)
	if got := names(body["documents"].([]any), "slug"); !equalStrings(got, []string{"welcome"}) {
		t.Errorf("exact=1 at the top of wiki = %v", got)
	}
}
