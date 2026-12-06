package suggest_test

import (
	"crypto/sha256"
	"encoding/json"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// rawParams writes a raw document directly. document.Service refuses to
// create in raw -- nobody hand-writes evidence -- so a test needing one goes
// underneath it, as ingestion does.
func rawParams(owner domain.Actor) sqlcgen.CreateDocumentParams {
	content := "# Vendor Contract\n"
	sum := sha256.Sum256([]byte(content))
	return sqlcgen.CreateDocumentParams{
		ID: domain.NewID(), Space: sqlcgen.SpaceRaw, Path: "2026/09", Slug: "vendor-contract",
		Title: "Vendor Contract", Content: content, FrontmatterExtra: json.RawMessage(`{}`),
		Tags: []string{}, Status: sqlcgen.DocumentStatusActive, ContentHash: sum[:],
		CreatedBy: owner.ID,
	}
}
