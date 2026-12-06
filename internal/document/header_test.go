package document_test

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
)

// A --- block at the top of a page's text is its frontmatter (docs/adr/0049).
func TestHeaderBecomesFrontmatter(t *testing.T) {
	reset(t)
	author := newActor(t, "author")

	doc, err := svc.Create(ctx(), author, document.CreateInput{
		Space:   domain.SpaceWiki,
		Content: "---\ntitle: Laptop setup\ntags: [it]\nstatus: draft\nowner: ops\n---\n\n# Laptop setup\n\nSteps.\n",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	t.Run("on create the block is taken off and kept", func(t *testing.T) {
		if doc.Content != "# Laptop setup\n\nSteps.\n" {
			t.Errorf("content = %q", doc.Content)
		}
		if !reflect.DeepEqual(doc.FrontmatterExtra, map[string]any{"owner": "ops"}) {
			t.Errorf("frontmatter = %#v", doc.FrontmatterExtra)
		}
		if doc.Title != "Laptop setup" || doc.Status != domain.StatusDraft || !reflect.DeepEqual(doc.Tags, []string{"it"}) {
			t.Errorf("title %q, status %q, tags %v", doc.Title, doc.Status, doc.Tags)
		}
	})

	t.Run("a block replaces the frontmatter, and names a title not given", func(t *testing.T) {
		got, err := svc.Update(ctx(), author, doc.ID.String(), document.UpdateInput{
			Content: ptr("---\ntitle: Laptop setup (2026)\nreviewed: 2026\n---\nSteps.\n"),
		})
		if err != nil {
			t.Fatal(err)
		}
		if got.Content != "Steps.\n" || got.Title != "Laptop setup (2026)" {
			t.Errorf("content %q, title %q", got.Content, got.Title)
		}
		if !reflect.DeepEqual(got.FrontmatterExtra, map[string]any{"reviewed": float64(2026)}) {
			t.Errorf("frontmatter = %#v", got.FrontmatterExtra)
		}
	})

	t.Run("a title given wins over the block's", func(t *testing.T) {
		got, err := svc.Update(ctx(), author, doc.ID.String(), document.UpdateInput{
			Title: ptr("Laptops"), Content: ptr("---\ntitle: Not this\nreviewed: 2026\n---\nSteps.\n"),
		})
		if err != nil {
			t.Fatal(err)
		}
		if got.Title != "Laptops" {
			t.Errorf("title = %q", got.Title)
		}
	})

	t.Run("text with no block leaves the frontmatter as it was", func(t *testing.T) {
		got, err := svc.Update(ctx(), author, doc.ID.String(), document.UpdateInput{Content: ptr("Steps, revised.\n")})
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got.FrontmatterExtra, map[string]any{"reviewed": float64(2026)}) {
			t.Errorf("frontmatter = %#v", got.FrontmatterExtra)
		}
	})

	t.Run("a block that does not read stays in the text", func(t *testing.T) {
		text := "---\nA sentence under a rule.\n---\nMore.\n"
		got, err := svc.Update(ctx(), author, doc.ID.String(), document.UpdateInput{Content: ptr(text)})
		if err != nil {
			t.Fatal(err)
		}
		if got.Content != text || len(got.FrontmatterExtra) != 1 {
			t.Errorf("content %q, frontmatter %#v", got.Content, got.FrontmatterExtra)
		}
	})

	t.Run("a block and frontmatter given together are both kept, the block's keys first", func(t *testing.T) {
		got, err := svc.Update(ctx(), author, doc.ID.String(), document.UpdateInput{
			Content:          ptr("---\nowner: it\n---\nSteps.\n"),
			FrontmatterExtra: &map[string]any{"owner": "ops", "team": "platform"},
		})
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]any{"owner": "it", "team": "platform"}
		if !reflect.DeepEqual(got.FrontmatterExtra, want) {
			t.Errorf("frontmatter = %#v, want %#v", got.FrontmatterExtra, want)
		}
	})

	// Given as values it is held to the limits its YAML is: written out,
	// each level is indented under the last, so a few kilobytes of nesting
	// cost the server megabytes on every read.
	t.Run("frontmatter given as values nests only so deep, and one map holds only so many keys", func(t *testing.T) {
		deep := map[string]any{"a": 1}
		for i := 0; i < 80; i++ {
			deep = map[string]any{"a": deep}
		}
		wide := map[string]any{}
		for i := 0; i < 1001; i++ {
			wide[fmt.Sprintf("k%d", i)] = i
		}
		for name, extra := range map[string]map[string]any{"deep": deep, "wide": {"keys": wide}} {
			if _, err := svc.Update(ctx(), author, doc.ID.String(), document.UpdateInput{FrontmatterExtra: &extra}); !errors.Is(err, domain.ErrInvalid) {
				t.Errorf("%s on update: %v", name, err)
			}
			if _, err := svc.Create(ctx(), author, document.CreateInput{
				Space: domain.SpaceWiki, Title: "Too " + name, Content: "c", FrontmatterExtra: extra,
			}); !errors.Is(err, domain.ErrInvalid) {
				t.Errorf("%s on create: %v", name, err)
			}
		}
		ok := map[string]any{"list": []any{map[string]any{"a": []any{1, 2}}}, "owner": "ops"}
		if _, err := svc.Create(ctx(), author, document.CreateInput{
			Space: domain.SpaceWiki, Title: "Nested as people nest", Content: "c", FrontmatterExtra: ok,
		}); err != nil {
			t.Errorf("ordinary nesting: %v", err)
		}
	})

	t.Run("a NUL byte in a title or the text is refused as the caller's mistake", func(t *testing.T) {
		for _, in := range []document.CreateInput{
			{Space: domain.SpaceWiki, Title: "Nul\x00title", Content: "c"},
			{Space: domain.SpaceWiki, Title: "Nul text", Content: "a\x00b"},
		} {
			if _, err := svc.Create(ctx(), author, in); !errors.Is(err, domain.ErrInvalid) {
				t.Errorf("create %q: %v", in.Title, err)
			}
		}
		if _, err := svc.Update(ctx(), author, doc.ID.String(), document.UpdateInput{Title: ptr("Nul\x00title")}); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("update: %v", err)
		}
	})

	t.Run("the same frontmatter again is not a new version", func(t *testing.T) {
		before, _ := svc.Get(ctx(), author, doc.ID.String())
		got, err := svc.Update(ctx(), author, doc.ID.String(), document.UpdateInput{
			Content: ptr("---\nteam: platform\nowner: it\n---\nSteps.\n"),
		})
		if err != nil {
			t.Fatal(err)
		}
		if got.Version != before.Version {
			t.Errorf("version moved from %d to %d", before.Version, got.Version)
		}
	})
}

// The editor sends the text with the block put back at its top, and says so:
// then the block is the whole of the frontmatter.
func TestHeaderIsFrontmatterFromTheEditor(t *testing.T) {
	reset(t)
	author := newActor(t, "author")
	doc, err := svc.Create(ctx(), author, document.CreateInput{
		Space: domain.SpaceWiki, Title: "Runbook", Content: "Steps.\n",
		FrontmatterExtra: map[string]any{"owner": "ops"},
	})
	if err != nil {
		t.Fatal(err)
	}

	t.Run("a block that does not read is refused, and nothing is saved", func(t *testing.T) {
		_, err := svc.Update(ctx(), author, doc.ID.String(), document.UpdateInput{
			Content: ptr("---\nowner: [ops\n---\nSteps, revised.\n"), HeaderIsFrontmatter: true,
		})
		if !errors.Is(err, domain.ErrInvalid) || !strings.Contains(err.Error(), "frontmatter at the top") {
			t.Fatalf("got %v, want an invalid-input error about the frontmatter", err)
		}
		current, _ := svc.Get(ctx(), author, doc.ID.String())
		if current.Version != doc.Version {
			t.Error("a refused save wrote a version")
		}
	})

	t.Run("text with no block leaves no frontmatter", func(t *testing.T) {
		got, err := svc.Update(ctx(), author, doc.ID.String(), document.UpdateInput{
			Content: ptr("Steps, revised.\n"), HeaderIsFrontmatter: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(got.FrontmatterExtra) != 0 || got.Content != "Steps, revised.\n" {
			t.Errorf("frontmatter %#v, content %q", got.FrontmatterExtra, got.Content)
		}
	})

	t.Run("undoing a version puts its frontmatter back", func(t *testing.T) {
		got, err := svc.Revert(ctx(), author, doc.ID.String(), 1, "")
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got.FrontmatterExtra, map[string]any{"owner": "ops"}) {
			t.Errorf("frontmatter = %#v", got.FrontmatterExtra)
		}
	})

	t.Run("a version that changed only the frontmatter shows it in its diff", func(t *testing.T) {
		latest, _ := svc.Get(ctx(), author, doc.ID.String())
		got, err := svc.Update(ctx(), author, doc.ID.String(), document.UpdateInput{
			Content: ptr("---\nowner: it\n---\n\n" + latest.Content), HeaderIsFrontmatter: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		diff, err := svc.Diff(ctx(), author, doc.ID.String(), latest.Version, got.Version)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(diff.Unified, "-owner: ops") || !strings.Contains(diff.Unified, "+owner: it") {
			t.Errorf("diff does not show the change:\n%s", diff.Unified)
		}
	})
}

// A few hundred bytes of frontmatter that would unfold to gigabytes are never
// unfolded (internal/markdown/plainyaml.go): the block is not read, so it is
// text where a block may be text, and a refusal where it has to be
// frontmatter.
func TestHeaderThatUnfoldsIsNotRead(t *testing.T) {
	reset(t)
	author := newActor(t, "author")
	var bomb strings.Builder
	bomb.WriteString("a: &a [x, x, x, x, x, x, x, x, x, x]\n")
	for i := 1; i < 9; i++ {
		prev, name := string(rune('a'+i-1)), string(rune('a'+i))
		bomb.WriteString(name + ": &" + name + " [" + strings.TrimSuffix(strings.Repeat("*"+prev+", ", 10), ", ") + "]\n")
	}
	content := "---\n" + bomb.String() + "---\n\nSteps.\n"

	doc, err := svc.Create(ctx(), author, document.CreateInput{Space: domain.SpaceWiki, Title: "Runbook", Content: content})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if doc.Content != content || len(doc.FrontmatterExtra) != 0 {
		t.Errorf("content kept as written: %t, frontmatter %d keys", doc.Content == content, len(doc.FrontmatterExtra))
	}

	_, err = svc.Update(ctx(), author, doc.ID.String(), document.UpdateInput{Content: ptr(content), HeaderIsFrontmatter: true})
	if !errors.Is(err, domain.ErrInvalid) || !strings.Contains(err.Error(), "names a value to use it again on line 2") {
		t.Fatalf("from the editor: got %v, want a refusal that names the line", err)
	}
	current, _ := svc.Get(ctx(), author, doc.ID.String())
	if current.Version != doc.Version {
		t.Error("a refused save wrote a version")
	}
}
