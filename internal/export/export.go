// Package export writes a knowledge base out as a directory of markdown.
//
// An export is not a backup format. It is the answer to "what happens if we
// stop using CoDNA?", and the answer has to be a tree of files that are useful
// on their own: relative links resolve, frontmatter round-trips, and the thing
// opens in Obsidian or browses on GitHub without CoDNA in the picture.
package export

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/goccy/go-yaml"
	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/check"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/markdown"
	"github.com/Co-DNA/codna/internal/storage"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/version"
)

// ManifestName is the file describing what an export contains.
//
// It states the scope explicitly, because an export that silently omitted
// documents the actor could not read would be mistaken for a complete backup
// -- and the moment that matters is the moment nobody can check.
const ManifestName = "codna-manifest.json"

// HistoryDir is where revision snapshots go, under a leading underscore so it
// sorts away from the knowledge itself and reads as machinery.
const HistoryDir = "_codna/history"

type Options struct {
	// Spaces limits the export. Empty means every space.
	Spaces []domain.Space
	// WithHistory writes every revision, not only the current one.
	WithHistory bool
	// IncludeDeleted writes tombstoned documents too.
	IncludeDeleted bool
	// WithOriginals copies ingested source files next to their conversions.
	WithOriginals bool
	// All exports every document, whoever can read it: a backup or a move,
	// made on the host with `codna export --all`. Only management acting
	// through the command line may ask; anyone else exports what they can
	// read.
	All bool
}

type Result struct {
	Documents int
	Revisions int
	Originals int
	// Files counts pages' images and PDFs, written beside their pages.
	Files int
	Root  string
}

type Exporter struct {
	store *store.Store
	docs  *document.Service
	blobs storage.Store
	now   func() time.Time
	// checks says where each wiki page stands, for its checked: key
	// (docs/adr/0056).
	checks *check.Service
}

func New(st *store.Store, docs *document.Service, blobs storage.Store) *Exporter {
	return &Exporter{st, docs, blobs, func() time.Time { return time.Now().UTC() }, check.New(st, docs)}
}

// Manifest describes an export.
type Manifest struct {
	CodnaVersion string         `json:"codna_version"`
	ExportedAt   time.Time      `json:"exported_at"`
	ExportedBy   string         `json:"exported_by"`
	Scope        ManifestScope  `json:"scope"`
	Counts       ManifestCounts `json:"counts"`
	Documents    []ManifestDoc  `json:"documents"`
}

type ManifestScope struct {
	Spaces []string `json:"spaces"`
	// Complete is true only for `codna export --all` of every space. A
	// person's export is their slice, and saying so here is the difference
	// between an archive and a misunderstanding.
	Complete       bool `json:"complete"`
	IncludeDeleted bool `json:"include_deleted"`
	WithHistory    bool `json:"with_history"`
}

type ManifestCounts struct {
	Documents int `json:"documents"`
	Revisions int `json:"revisions"`
	Originals int `json:"originals"`
	Files     int `json:"files"`
}

type ManifestDoc struct {
	ID      uuid.UUID `json:"id"`
	Address string    `json:"address"`
	File    string    `json:"file"`
	Version int32     `json:"version"`
	Deleted bool      `json:"deleted,omitempty"`
	// Files are the page's images and PDFs, in <slug>.files/ beside it.
	Files []string `json:"files,omitempty"`
}

// Export writes everything the actor can read into root.
func (e *Exporter) Export(ctx context.Context, actor domain.Actor, root string, opts Options) (Result, error) {
	if err := os.MkdirAll(root, 0o750); err != nil {
		return Result{}, fmt.Errorf("create export directory: %w", err)
	}

	spaces := opts.Spaces
	if len(spaces) == 0 {
		spaces = []domain.Space{domain.SpaceRaw, domain.SpaceWiki, domain.SpaceOutput}
	}

	exportedBy := actor.Email
	if opts.All {
		exportedBy = "management, with codna export --all"
	}
	manifest := Manifest{
		CodnaVersion: version.Version,
		ExportedAt:   e.now(),
		ExportedBy:   exportedBy,
		Scope: ManifestScope{
			Complete:       opts.All && len(opts.Spaces) == 0,
			IncludeDeleted: opts.IncludeDeleted,
			WithHistory:    opts.WithHistory,
		},
	}
	for _, s := range spaces {
		manifest.Scope.Spaces = append(manifest.Scope.Spaces, string(s))
	}

	var result Result
	result.Root = root

	for _, space := range spaces {
		docs, err := e.documentsIn(ctx, actor, space, opts)
		if err != nil {
			return result, err
		}
		// Each wiki page's check, read for the whole space at once
		// (docs/adr/0056): a query a page would slow a large export.
		var checks map[uuid.UUID]check.Check
		if space == domain.SpaceWiki {
			ids := make([]uuid.UUID, 0, len(docs))
			for _, d := range docs {
				ids = append(ids, d.ID)
			}
			if checks, err = e.checks.OfMany(ctx, ids); err != nil {
				return result, fmt.Errorf("read the checks: %w", err)
			}
		}

		for _, doc := range docs {
			// The host's --all reads everything by design; a person's export
			// holds only what the policy lets them read, or restore.
			if !opts.All && !document.Exportable(doc) {
				continue
			}
			file, err := e.writeDocument(ctx, root, doc, exportedCheck(checks[doc.ID]))
			if err != nil {
				return result, err
			}
			files, err := e.writeFiles(ctx, root, doc)
			if err != nil {
				return result, err
			}
			result.Documents++
			result.Files += len(files)
			manifest.Documents = append(manifest.Documents, ManifestDoc{
				ID: doc.ID, Address: doc.Address.String(), File: file,
				Version: doc.Version, Deleted: doc.DeletedAt != nil, Files: files,
			})

			if opts.WithHistory {
				n, err := e.writeHistory(ctx, actor, root, doc, opts.All)
				if err != nil {
					return result, err
				}
				result.Revisions += n
			}
			if opts.WithOriginals && doc.Address.Space == domain.SpaceRaw {
				written, err := e.writeOriginal(ctx, root, doc)
				if err != nil {
					return result, err
				}
				if written {
					result.Originals++
				}
			}
		}
	}

	manifest.Counts = ManifestCounts{
		Documents: result.Documents, Revisions: result.Revisions, Originals: result.Originals,
		Files: result.Files,
	}
	if err := writeJSON(filepath.Join(root, ManifestName), manifest); err != nil {
		return result, err
	}
	return result, nil
}

// documentsIn pages through a space as the actor, so an export contains
// exactly what that person can read and nothing else.
func (e *Exporter) documentsIn(ctx context.Context, actor domain.Actor, space domain.Space, opts Options) ([]document.Document, error) {
	var out []document.Document
	const page = 200

	if opts.All {
		after := uuid.Nil
		for {
			batch, err := e.docs.AllInSpace(ctx, actor, space, opts.IncludeDeleted, after, page)
			if err != nil {
				return nil, err
			}
			out = append(out, batch...)
			if len(batch) < page {
				break
			}
			after = batch[len(batch)-1].ID
		}
	} else {
		for offset := int32(0); ; offset += page {
			batch, err := e.docs.List(ctx, actor, document.ListFilter{
				Space: &space, Limit: page, Offset: offset, IncludeDeleted: opts.IncludeDeleted,
			})
			if err != nil {
				return nil, fmt.Errorf("list %s: %w", space, err)
			}
			out = append(out, batch...)
			if len(batch) < page {
				break
			}
		}
	}

	sort.Slice(out, func(i, j int) bool {
		return out[i].Address.String() < out[j].Address.String()
	})
	return out, nil
}

// writeDocument writes one document as space/path/slug.md and returns the
// relative path it landed at.
func (e *Exporter) writeDocument(ctx context.Context, root string, doc document.Document, checked yaml.MapSlice) (string, error) {
	// Loaded again with content: List omits bodies, and an export of titles
	// would be a catalogue rather than a knowledge base.
	full := doc
	if full.Content == "" {
		loaded, err := e.store.GetDocument(ctx, doc.ID)
		if err != nil {
			return "", fmt.Errorf("load %s: %w", doc.Address, err)
		}
		full.Content = loaded.Content
		var extra map[string]any
		if err := json.Unmarshal(loaded.FrontmatterExtra, &extra); err == nil {
			full.FrontmatterExtra = extra
		}
	}

	rel := relPath(doc.Address)
	target := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
		return "", err
	}

	serialized, err := compose(full, checked)
	if err != nil {
		return "", fmt.Errorf("serialize %s: %w", doc.Address, err)
	}
	if err := os.WriteFile(target, []byte(serialized), 0o640); err != nil {
		return "", fmt.Errorf("write %s: %w", rel, err)
	}
	return rel, nil
}

func (e *Exporter) writeHistory(ctx context.Context, actor domain.Actor, root string, doc document.Document, all bool) (int, error) {
	// A document with thousands of revisions is unusual but possible, and an
	// export that silently stopped at the first page would be worse than one
	// that took longer.
	var (
		revisions []document.RevisionSummary
		err       error
	)
	if all {
		revisions, err = e.docs.AllRevisions(ctx, actor, doc.ID, 10000)
	} else {
		revisions, err = e.docs.HistoryForExport(ctx, actor, doc.ID, 10000)
	}
	if err != nil {
		return 0, fmt.Errorf("history for %s: %w", doc.Address, err)
	}

	dir := filepath.Join(root, filepath.FromSlash(HistoryDir), doc.ID.String())
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return 0, err
	}

	written := 0
	for _, rev := range revisions {
		var body document.Revision
		if all {
			body, err = e.docs.RevisionOf(ctx, actor, doc.ID, rev.Version)
		} else {
			body, err = e.docs.RevisionForExport(ctx, actor, doc.ID, rev.Version)
		}
		if err != nil {
			return written, fmt.Errorf("revision %d of %s: %w", rev.Version, doc.Address, err)
		}

		// Diffs are not exported: they derive from the snapshots, and `git
		// diff` on the exported tree beats anything CoDNA would pre-render.
		name := fmt.Sprintf("%04d-%s.md", rev.Version, rev.ChangeKind)
		content, err := composeRevision(doc, body)
		if err != nil {
			return written, err
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o640); err != nil {
			return written, err
		}
		written++
	}
	return written, nil
}

// writeFiles writes a page's images and PDFs into <slug>.files/ beside it,
// where the page's own links to them point (docs/adr/0015), and returns their
// paths in the tree. Every file the page holds goes, whether or not this
// version shows it: an older one may, and the export carries the files a
// restore would need. A file whose bytes are missing from storage is left
// out rather than failing the export; the manifest lists what was written.
func (e *Exporter) writeFiles(ctx context.Context, root string, doc document.Document) ([]string, error) {
	if e.blobs == nil {
		return nil, nil
	}
	rows, err := e.store.AttachmentsForDocument(ctx, doc.ID)
	if err != nil {
		return nil, fmt.Errorf("files of %s: %w", doc.Address, err)
	}
	var written []string
	for _, row := range rows {
		rel := domain.FileRef{Page: doc.Address, Name: row.Name}.Path()
		ok, err := e.copyBlob(ctx, row.StorageKey, filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			return written, fmt.Errorf("write %s: %w", rel, err)
		}
		if ok {
			written = append(written, rel)
		}
	}
	return written, nil
}

// copyBlob writes a stored object to a file, and says whether there was one.
func (e *Exporter) copyBlob(ctx context.Context, key, target string) (bool, error) {
	reader, err := e.blobs.Get(ctx, key)
	if err != nil {
		return false, nil
	}
	defer reader.Close()
	if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
		return false, err
	}
	f, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o640)
	if err != nil {
		return false, err
	}
	defer f.Close()
	if _, err := io.Copy(f, reader); err != nil {
		return false, err
	}
	return true, nil
}

// writeOriginal copies an ingested source file next to its conversion, so the
// evidence survives the export and not only what CoDNA made of it.
func (e *Exporter) writeOriginal(ctx context.Context, root string, doc document.Document) (bool, error) {
	if e.blobs == nil {
		return false, nil
	}
	row, err := e.store.GetDocument(ctx, doc.ID)
	if err != nil || row.SourceIngestionID == nil {
		return false, nil
	}
	ingestion, err := e.store.GetIngestion(ctx, *row.SourceIngestionID)
	if err != nil || ingestion.StorageKey == nil {
		return false, nil
	}

	reader, err := e.blobs.Get(ctx, *ingestion.StorageKey)
	if err != nil {
		// A missing blob is worth neither failing the export nor hiding: the
		// markdown is still written, and the manifest still counts the
		// document. Reported by the count of originals being lower.
		return false, nil
	}
	defer reader.Close()

	// Beside the markdown, under the original filename, so the pair is
	// obvious to anyone reading the directory.
	name := filepath.Base(ingestion.Filename)
	if name == "" || name == "." || name == string(filepath.Separator) {
		name = doc.Address.Slug + filepath.Ext(ingestion.Filename)
	}

	// Except when the original *is* markdown -- pasted text, or an uploaded
	// .md file. Copying it beside its own passthrough conversion writes two
	// near-identical files, and `codna import` would then read the copy back
	// as a second document. The exported markdown already is the original.
	if isMarkdown(name) {
		return false, nil
	}
	target := filepath.Join(root, filepath.FromSlash(path.Dir(relPath(doc.Address))), name)
	if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
		return false, err
	}

	f, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o640)
	if err != nil {
		return false, err
	}
	defer f.Close()
	if _, err := io.Copy(f, reader); err != nil {
		return false, err
	}
	return true, nil
}

// relPath is the file an address exports to. This mirrors how links are
// written, which is the reason the whole tree works when opened elsewhere.
func isMarkdown(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".md", ".markdown":
		return true
	}
	return false
}

func relPath(a domain.Address) string {
	parts := []string{string(a.Space)}
	if a.Path != "" {
		parts = append(parts, strings.Split(a.Path, "/")...)
	}
	parts = append(parts, a.Slug+".md")
	return strings.Join(parts, "/")
}

func compose(doc document.Document, checked yaml.MapSlice) (string, error) {
	fm := markdown.Frontmatter{
		ID: doc.ID.String(), Title: doc.Title, Space: string(doc.Address.Space),
		Path: doc.Address.Path, Slug: doc.Address.Slug, Tags: doc.Tags,
		Status: string(doc.Status), Version: int(doc.Version),
		Created: doc.CreatedAt, Updated: doc.UpdatedAt, Checked: checked,
	}
	if len(doc.FrontmatterExtra) > 0 {
		fm.Extra = doc.FrontmatterExtra
	}
	return markdown.Compose(fm, doc.Content)
}

// exportedCheck is a wiki page's check as its file's checked: key says it
// (docs/adr/0056): where it stands, who checked it, when, until when and at
// which version, and who marked it outdated and why. Nothing for an
// unchecked page.
func exportedCheck(c check.Check) yaml.MapSlice {
	if c.State == check.Unchecked || c.State == "" {
		return nil
	}
	who := func(p check.Person) string {
		if p.Email != "" {
			return p.Email
		}
		return p.String()
	}
	out := yaml.MapSlice{{Key: "state", Value: string(c.State)}}
	if b := c.Base; b != nil {
		out = append(out,
			yaml.MapItem{Key: "by", Value: who(b.By)},
			yaml.MapItem{Key: "at", Value: b.At.UTC().Format(time.RFC3339)})
		if b.Until != nil {
			// In the checker's zone, so the day reads as the one they gave.
			out = append(out, yaml.MapItem{Key: "until", Value: b.UntilInZone().Format(time.RFC3339)})
		}
		out = append(out, yaml.MapItem{Key: "version", Value: int(b.Version)})
	}
	if f := c.Flag; f != nil {
		out = append(out,
			yaml.MapItem{Key: "outdated_by", Value: who(f.By)},
			yaml.MapItem{Key: "outdated_at", Value: f.At.UTC().Format(time.RFC3339)},
			yaml.MapItem{Key: "reason", Value: f.Reason})
	}
	return out
}

func composeRevision(doc document.Document, rev document.Revision) (string, error) {
	fm := markdown.Frontmatter{
		ID: doc.ID.String(), Title: rev.Title, Space: string(rev.Address.Space),
		Path: rev.Address.Path, Slug: rev.Address.Slug, Tags: rev.Tags,
		Version: int(rev.Version), Updated: rev.CreatedAt,
		Extra: map[string]any{
			"change_kind": rev.ChangeKind,
		},
	}
	if rev.ChangeSummary != "" {
		fm.Extra["change_summary"] = rev.ChangeSummary
	}
	return markdown.Compose(fm, rev.Content)
}

func writeJSON(path string, v any) error {
	encoded, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(encoded, '\n'), 0o640)
}
