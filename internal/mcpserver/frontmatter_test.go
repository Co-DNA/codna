package mcpserver_test

import (
	"strings"
	"testing"
)

// An AI tool reads a page's frontmatter in get_document's header, and sets it
// with frontmatter or a --- block at the top of content (docs/adr/0049).
func TestFrontmatterOverMCP(t *testing.T) {
	h := setup(t)
	session := h.connect(t, "sub-author", "author@acme.test")

	created, isErr := call(t, session, "create_document", map[string]any{
		"space": "wiki", "path": "ops", "title": "Deploy runbook",
		"content": "---\nowner: ops\ntags: [runbook]\n---\n\n# Deploy runbook\n\nRolling restart.\n",
	})
	if isErr {
		t.Fatalf("create: %s", created)
	}
	if !strings.Contains(created, "is its frontmatter now") {
		t.Errorf("the result does not say what became of the block: %s", created)
	}
	const address = "wiki:ops/deploy-runbook"

	t.Run("get_document says it in the header, apart from the text", func(t *testing.T) {
		out, isErr := call(t, session, "get_document", map[string]any{"document": address})
		if isErr {
			t.Fatal(out)
		}
		header, body, _ := strings.Cut(out, "\n\n")
		if !strings.HasSuffix(header, "tags: runbook\nfrontmatter:\n  owner: ops") {
			t.Errorf("header does not hold the frontmatter:\n%s", out)
		}
		if strings.Contains(body, "owner: ops") || !strings.HasPrefix(body, "# Deploy runbook") {
			t.Errorf("text = %q", body)
		}
	})

	t.Run("frontmatter replaces it, with or without the --- lines", func(t *testing.T) {
		for _, given := range []string{"owner: platform\nreviewed: 2026\n", "---\nowner: platform\nreviewed: 2026\n---\n"} {
			out, isErr := call(t, session, "update_document", map[string]any{"document": address, "frontmatter": given})
			if isErr {
				t.Fatal(out)
			}
			read, _ := call(t, session, "get_document", map[string]any{"document": address})
			if !strings.Contains(read, "frontmatter:\n  owner: platform\n  reviewed: 2026\n") {
				t.Errorf("after %q the header reads:\n%s", given, read)
			}
		}
	})

	t.Run("YAML that does not read is refused", func(t *testing.T) {
		out, isErr := call(t, session, "update_document", map[string]any{"document": address, "frontmatter": "owner: [platform"})
		if !isErr || !strings.Contains(out, "frontmatter is not valid YAML") {
			t.Errorf("got %t: %s", isErr, out)
		}
	})

	t.Run("a block in content that does not read is kept as text, and said", func(t *testing.T) {
		out, isErr := call(t, session, "update_document", map[string]any{
			"document": address, "content": "---\nA sentence under a rule.\n---\nMore.\n",
		})
		if isErr {
			t.Fatal(out)
		}
		if !strings.Contains(out, "kept as text") {
			t.Errorf("the result does not warn: %s", out)
		}
	})

	t.Run("{} removes it", func(t *testing.T) {
		if out, isErr := call(t, session, "update_document", map[string]any{"document": address, "frontmatter": "{}"}); isErr {
			t.Fatal(out)
		}
		read, _ := call(t, session, "get_document", map[string]any{"document": address})
		if strings.Contains(read, "frontmatter:") {
			t.Errorf("still there:\n%s", read)
		}
	})
}
