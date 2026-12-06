package document_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/markdown"
)

const theodor = "# Theodor\n\n## Log\n\n- 2026-10-12 read access\n\n## Notes\n\nPrefers email.\n"

func newPage(t *testing.T, a domain.Actor) document.Document {
	t.Helper()
	doc, err := svc.Create(ctx(), a, document.CreateInput{
		Space: domain.SpaceWiki, Path: "people", Title: "Theodor", Content: theodor,
	})
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

// The shape agents' edits actually have: a few small changes scattered
// through a page, all in one revision.
func TestScatteredEditsAreOneRevision(t *testing.T) {
	reset(t)
	author := newActor(t, "author")
	doc := newPage(t, author)

	title := "Theodor Beridze"
	res, err := svc.Edit(ctx(), author, doc.ID.String(), document.EditInput{
		Edits: []markdown.Edit{
			{Op: "append", Section: "Log", Text: "- 2026-10-14 write access"},
			{Op: "replace", Old: "Prefers email.", New: "Prefers calls."},
			{Op: "replace", Old: "# Theodor\n", New: "# Theodor Beridze\n"},
		},
		Title: &title, ChangeSummary: "upgrade and preferences",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Saved || res.Document.Version != doc.Version+1 || res.Document.Title != title {
		t.Errorf("saved %v as v%d titled %q", res.Saved, res.Document.Version, res.Document.Title)
	}
	for _, want := range []string{"- 2026-10-12 read access\n- 2026-10-14 write access\n\n## Notes", "Prefers calls.", "# Theodor Beridze\n"} {
		if !strings.Contains(res.Document.Content, want) {
			t.Errorf("missing %q:\n%s", want, res.Document.Content)
		}
	}
	diff := document.UnifiedDiff(res.Before, res.After)
	if !strings.Contains(diff, "+- 2026-10-14 write access") || !strings.Contains(diff, "-Prefers email.") {
		t.Errorf("diff:\n%s", diff)
	}
}

func TestADryRunSavesNothing(t *testing.T) {
	reset(t)
	author := newActor(t, "author")
	doc := newPage(t, author)
	res, err := svc.Edit(ctx(), author, doc.ID.String(), document.EditInput{
		Edits:  []markdown.Edit{{Op: "replace", Old: "email", New: "calls"}},
		DryRun: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Saved || !strings.Contains(res.After, "Prefers calls.") {
		t.Errorf("dry run: saved %v, after %q", res.Saved, res.After)
	}
	current, _ := svc.Get(ctx(), author, doc.ID.String())
	if current.Version != doc.Version || current.Content != theodor {
		t.Errorf("a dry run changed the page to v%d", current.Version)
	}

	t.Run("and is refused to someone who could not save", func(t *testing.T) {
		reader := newActor(t, "reader")
		_, err := svc.Edit(ctx(), reader, doc.ID.String(), document.EditInput{
			Edits: []markdown.Edit{{Op: "append", Text: "x"}}, DryRun: true,
		})
		if !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("err = %v, want the page hidden from them", err)
		}
	})
}

func TestAnEditThatCannotApplySavesNothing(t *testing.T) {
	reset(t)
	author := newActor(t, "author")
	doc := newPage(t, author)
	_, err := svc.Edit(ctx(), author, doc.ID.String(), document.EditInput{
		Edits: []markdown.Edit{
			{Op: "append", Section: "Log", Text: "- applied?"},
			{Op: "replace", Old: "Prefers fax.", New: "x"},
		},
	})
	if !errors.Is(err, domain.ErrInvalid) || !strings.Contains(err.Error(), "edit 2 (replace)") {
		t.Fatalf("err = %v", err)
	}
	current, _ := svc.Get(ctx(), author, doc.ID.String())
	if current.Version != doc.Version {
		t.Error("the first edit was saved although the second failed")
	}

	t.Run("a pinned version that moved on", func(t *testing.T) {
		_, err := svc.Edit(ctx(), author, doc.ID.String(), document.EditInput{
			Edits: []markdown.Edit{{Op: "append", Text: "x"}}, ExpectedVersion: ptr(doc.Version - 1),
		})
		if !errors.Is(err, domain.ErrVersionConflict) {
			t.Errorf("err = %v, want a version conflict", err)
		}
	})
	t.Run("nothing at all", func(t *testing.T) {
		if _, err := svc.Edit(ctx(), author, doc.ID.String(), document.EditInput{}); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("err = %v", err)
		}
	})
}

func TestRevertBringsBackAnEarlierVersion(t *testing.T) {
	reset(t)
	author := newActor(t, "author")
	doc := newPage(t, author)
	if _, err := svc.Edit(ctx(), author, doc.ID.String(), document.EditInput{
		Edits: []markdown.Edit{{Op: "replace_section", Section: "Notes", Text: "Gone wrong."}},
	}); err != nil {
		t.Fatal(err)
	}

	back, err := svc.Revert(ctx(), author, doc.ID.String(), doc.Version, "the agent overwrote the notes")
	if err != nil {
		t.Fatal(err)
	}
	if back.Content != theodor || back.Version != doc.Version+2 {
		t.Errorf("reverted to v%d:\n%s", back.Version, back.Content)
	}
	history, _ := svc.History(ctx(), author, doc.ID.String(), 5, 0)
	if history[0].ChangeSummary != "Restored v1: the agent overwrote the notes" {
		t.Errorf("summary = %q", history[0].ChangeSummary)
	}
	if n, ok := document.RestoredFrom(history[0]); !ok || n != 1 {
		t.Errorf("the revert says it restored v%d (%v)", n, ok)
	}
	if n, ok := document.RestoredFrom(history[1]); ok {
		t.Errorf("an edit says it restored v%d", n)
	}
	if _, err := svc.Revert(ctx(), author, doc.ID.String(), back.Version, ""); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("reverting to the current version: %v", err)
	}
}
