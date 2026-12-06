package indexer_test

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/attachment"
	"github.com/Co-DNA/codna/internal/auth"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/indexer"
	"github.com/Co-DNA/codna/internal/storage"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/testdb"
)

var st *store.Store

func TestMain(m *testing.M) {
	s, err := testdb.Open(context.Background(), "indexer")
	if err != nil {
		fmt.Fprintf(os.Stderr, "skipping indexer tests: %v\n", err)
		os.Exit(0)
	}
	st = s
	code := m.Run()
	s.Close()
	os.Exit(code)
}

// A page's images are found by their captions and its files by their names;
// the bytes are never read (docs/adr/0015).
func TestAPageIsFoundByItsCaptionsAndFileNames(t *testing.T) {
	ctx := context.Background()
	if err := testdb.Reset(ctx, st); err != nil {
		t.Fatal(err)
	}
	authSvc := auth.New(st)
	u, err := authSvc.CreatePerson(ctx, domain.Management(domain.AuthCLI, uuid.Nil), "dana@codna.test", "Dana", "a-sufficiently-long-password")
	if err != nil {
		t.Fatal(err)
	}
	dana, err := authSvc.ActorByID(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	docs := document.New(st)
	doc, err := docs.Create(ctx, dana, document.CreateInput{
		Space: domain.SpaceWiki, Title: "Deploy",
		Content: "![The rollback switch](deploy.files/switch.png)\n\nFlip it.\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	blobs, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := attachment.New(st, blobs, docs).Upload(ctx, dana, doc.ID.String(), "Vendor Contract 2026.pdf",
		bytes.NewReader([]byte("%PDF-1.4\nsecret words inside\n%%EOF\n"))); err != nil {
		t.Fatal(err)
	}

	row, err := st.GetDocument(ctx, doc.ID)
	if err != nil {
		t.Fatal(err)
	}
	built, err := indexer.New(st, nil).Build(ctx, row)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Flip it.", "The rollback switch", "vendor contract 2026 pdf"} {
		if !strings.Contains(built.Content, want) {
			t.Errorf("indexed content %q lacks %q", built.Content, want)
		}
	}
	if strings.Contains(built.Content, "secret words") {
		t.Error("a file's bytes were indexed")
	}
	if strings.Contains(built.Excerpt, "rollback switch") {
		t.Errorf("the excerpt opens with the caption: %q", built.Excerpt)
	}
}
