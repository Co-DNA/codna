package mcpserver_test

import (
	"context"
	"strings"
	"testing"
)

// The edits agents make: small, scattered, many to a page. One call, one
// revision, and the diff back, so checking needs no second read.
func TestEditDocumentMakesScatteredChangesInOneCall(t *testing.T) {
	h := setup(t)
	session := h.connect(t, "sub-keeper", "keeper@acme.test")
	actor := actorFor(t, h, "keeper@acme.test")
	doc := createWith(t, h, actor, "people", "Theodor",
		"# Theodor\n\nWorks on the Radium proposals.\n\n## Log\n\n- first\n\n## Notes\n\nQuiet.\n")

	out, isErr := call(t, session, "edit_document", map[string]any{
		"document": doc.Address.String(), "change_summary": "log and notes",
		"edits": []map[string]any{
			{"op": "append", "section": "Log", "text": "- second"},
			{"op": "replace", "old": "Quiet.", "new": "Quiet; prefers email."},
			{"op": "insert_after", "anchor": "Works on the Radium proposals.", "text": "Based in Tbilisi."},
		},
	})
	if isErr {
		t.Fatal(out)
	}
	for _, want := range []string{"Saved wiki:people/theodor as v2 (3 edits)", "```diff", "+- second", "-Quiet.", "+Based in Tbilisi."} {
		if !strings.Contains(out, want) {
			t.Errorf("the answer does not say %q:\n%s", want, out)
		}
	}
	got, _ := h.docs.Get(context.Background(), actor, doc.ID.String())
	if !strings.Contains(got.Content, "- first\n- second\n\n## Notes") || !strings.Contains(got.Content, "proposals.\nBased in Tbilisi.\n") {
		t.Errorf("page after the edit:\n%s", got.Content)
	}

	t.Run("a dry run shows the diff and saves nothing", func(t *testing.T) {
		out, isErr := call(t, session, "edit_document", map[string]any{
			"document": doc.Address.String(), "dry_run": true,
			"edits": []map[string]any{{"op": "delete_section", "section": "Notes"}},
		})
		if isErr || !strings.Contains(out, "Dry run: nothing was saved") || !strings.Contains(out, "-## Notes") {
			t.Errorf("dry run said:\n%s", out)
		}
		if now, _ := h.docs.Get(context.Background(), actor, doc.ID.String()); now.Version != 2 {
			t.Errorf("a dry run saved v%d", now.Version)
		}
	})

	t.Run("a miss names the closest line and saves nothing", func(t *testing.T) {
		out, isErr := call(t, session, "edit_document", map[string]any{
			"document": doc.Address.String(),
			"edits": []map[string]any{
				{"op": "append", "text": "never saved"},
				{"op": "replace", "old": "Quiet, prefers email.", "new": "x"},
			},
		})
		if !isErr || !strings.Contains(out, "edit 2 (replace)") || !strings.Contains(out, "closest line is") {
			t.Errorf("a miss said:\n%s", out)
		}
		if now, _ := h.docs.Get(context.Background(), actor, doc.ID.String()); strings.Contains(now.Content, "never saved") {
			t.Error("the first edit was saved although the second failed")
		}
	})

	t.Run("a stale pinned version shows what changed since", func(t *testing.T) {
		out, isErr := call(t, session, "edit_document", map[string]any{
			"document": doc.Address.String(), "expected_version": 1,
			"edits": []map[string]any{{"op": "append", "text": "late"}},
		})
		if !isErr || !strings.Contains(out, "changed since v1; it is now v2") || !strings.Contains(out, "+- second") {
			t.Errorf("a stale version said:\n%s", out)
		}
	})

	t.Run("an edit gone wrong is undone", func(t *testing.T) {
		out, isErr := call(t, session, "revert_document", map[string]any{
			"document": doc.Address.String(), "version": 1, "change_summary": "too early",
		})
		if isErr || !strings.Contains(out, "Restored wiki:people/theodor to v1 as v3") {
			t.Fatalf("revert said:\n%s", out)
		}
		if now, _ := h.docs.Get(context.Background(), actor, doc.ID.String()); strings.Contains(now.Content, "second") {
			t.Errorf("after the revert:\n%s", now.Content)
		}
	})
}

// A long page is read a section at a time, from its outline, as markdown.
func TestGetDocumentReadsOutlinesAndSections(t *testing.T) {
	h := setup(t)
	session := h.connect(t, "sub-reader", "reader@acme.test")
	actor := actorFor(t, h, "reader@acme.test")
	doc := createWith(t, h, actor, "ref", "Glossary",
		"# Glossary\n\n## Products\n\n- \"MERE\" — mortgages.\n\n## Systems\n\n- Omni.\n")

	outline, _ := call(t, session, "get_document", map[string]any{"document": doc.Address.String(), "outline": true})
	for _, want := range []string{"version: 1\n", "line 1     # Glossary", "line 3     ## Products", "line 7     ## Systems"} {
		if !strings.Contains(outline, want) {
			t.Errorf("outline lacks %q:\n%s", want, outline)
		}
	}
	if strings.Contains(outline, "mortgages") {
		t.Errorf("the outline carried the page:\n%s", outline)
	}

	section, _ := call(t, session, "get_document", map[string]any{"document": doc.Address.String(), "section": "Products"})
	if !strings.Contains(section, "section: Products, from line 3\n\n## Products\n\n- \"MERE\" — mortgages.\n") || strings.Contains(section, "Omni") {
		t.Errorf("section:\n%s", section)
	}

	// The body exactly as stored: quotes and newlines as they are, not
	// escaped, so text quoted from it matches the page.
	whole, _ := call(t, session, "get_document", map[string]any{"document": doc.Address.String()})
	if !strings.HasSuffix(whole, "\n\n# Glossary\n\n## Products\n\n- \"MERE\" — mortgages.\n\n## Systems\n\n- Omni.\n") {
		t.Errorf("whole page:\n%s", whole)
	}
}

// A client that read update_document when it took partial edits still sends
// them; they still work.
func TestUpdateDocumentStillTakesItsOldPartialEdits(t *testing.T) {
	h := setup(t)
	session := h.connect(t, "sub-old", "old@acme.test")
	actor := actorFor(t, h, "old@acme.test")
	doc := createWith(t, h, actor, "people", "Theodor", "# Theodor\n\n## Log\n\n- first\n\n## Notes\n\nQuiet.\n")

	for _, args := range []map[string]any{
		{"section": "Log", "append": "- second"},
		{"find": "Quiet.", "replace_with": "Loud."},
		{"section": "Notes", "section_content": "Loud, and kind."},
	} {
		args["document"] = doc.Address.String()
		if msg, isErr := call(t, session, "update_document", args); isErr {
			t.Fatalf("%v: %s", args, msg)
		}
	}
	got, _ := h.docs.Get(context.Background(), actor, doc.ID.String())
	if !strings.Contains(got.Content, "- first\n- second\n") || !strings.HasSuffix(got.Content, "## Notes\n\nLoud, and kind.\n") {
		t.Errorf("after the old edits:\n%s", got.Content)
	}
}
