package export

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/attachment"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/markdown"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// Importer reads an exported tree back in.
//
// The same code path serves migrating in from Obsidian or a docs repository,
// because the shape is the same: a directory where the first path segment
// names a space and frontmatter carries whatever the source knew.
type Importer struct {
	docs *document.Service
	st   *store.Store
	// files puts back each page's <slug>.files/; nil leaves them.
	files *attachment.Service
}

type ImporterOption func(*Importer)

// WithFiles reads each page's images and PDFs back in from the <slug>.files/
// folder beside it (docs/adr/0015).
func WithFiles(files *attachment.Service) ImporterOption {
	return func(i *Importer) { i.files = files }
}

func NewImporter(st *store.Store, docs *document.Service, opts ...ImporterOption) *Importer {
	i := &Importer{docs: docs, st: st}
	for _, o := range opts {
		o(i)
	}
	return i
}

type ImportOptions struct {
	// DryRun reports what would happen and writes nothing.
	DryRun bool
	// DefaultSpace is used for files whose first path segment is not a space.
	// Empty means such files are skipped and reported.
	DefaultSpace domain.Space
}

type ImportResult struct {
	Created []string
	Updated []string
	// Unchanged are documents already present that import deliberately left
	// alone -- raw, which is immutable. Reported separately from Skipped so
	// re-importing your own export does not read as a page of errors.
	Unchanged []string
	// Files are the pages' images and PDFs added from their <slug>.files/,
	// as paths in the tree. A file the page already held, byte for byte, is
	// not listed: re-importing an export adds nothing.
	Files   []string
	Skipped []SkippedFile
}

type SkippedFile struct {
	Path   string
	Reason string
}

// Import walks a tree and creates or updates documents from it.
//
// Link extraction happens as a consequence of each write, through the outbox,
// which is why documents are written in address order: a forward reference
// resolves on its own once its target exists, and sorting makes that the
// common case rather than the exception.
func (i *Importer) Import(ctx context.Context, actor domain.Actor, root string, opts ImportOptions) (ImportResult, error) {
	var result ImportResult

	files, err := markdownFiles(root)
	if err != nil {
		return result, err
	}
	if len(files) == 0 {
		return result, domain.Invalid("no markdown files under %s", root)
	}

	for _, file := range files {
		rel, err := filepath.Rel(root, file)
		if err != nil {
			rel = file
		}
		rel = filepath.ToSlash(rel)

		// Revision snapshots are output, not input: importing them would
		// create one document per historical version.
		if strings.HasPrefix(rel, HistoryDir+"/") || strings.HasPrefix(rel, "_codna/") {
			continue
		}

		raw, err := os.ReadFile(file)
		if err != nil {
			result.Skipped = append(result.Skipped, SkippedFile{rel, err.Error()})
			continue
		}

		parsed, err := parseFile(rel, string(raw), opts.DefaultSpace)
		if err != nil {
			result.Skipped = append(result.Skipped, SkippedFile{rel, err.Error()})
			continue
		}

		action, docID, err := i.apply(ctx, actor, parsed, opts.DryRun)
		if err != nil {
			result.Skipped = append(result.Skipped, SkippedFile{rel, err.Error()})
			continue
		}
		i.importFiles(ctx, actor, root, rel, docID, opts.DryRun, &result)
		switch action {
		case "created":
			result.Created = append(result.Created, parsed.Address.String())
		case "updated":
			result.Updated = append(result.Updated, parsed.Address.String())
		case "unchanged":
			result.Unchanged = append(result.Unchanged, parsed.Address.String())
		}
	}
	return result, nil
}

type parsedFile struct {
	Address domain.Address
	ID      uuid.UUID
	HasID   bool
	Title   string
	Content string
	Tags    []string
	Status  domain.DocumentStatus
	Extra   map[string]any
}

// parseFile turns one file into a document.
//
// Missing frontmatter is fine and common -- an Obsidian vault has none. Title
// falls back to the first heading and then to the filename; the address comes
// from where the file sits.
func parseFile(rel, content string, defaultSpace domain.Space) (parsedFile, error) {
	doc, err := markdown.Parse(content)
	if err != nil {
		return parsedFile{}, fmt.Errorf("parse frontmatter: %w", err)
	}

	out := parsedFile{
		Content: doc.Body,
		Tags:    doc.Frontmatter.Tags,
		Extra:   doc.Frontmatter.Extra,
		Status:  domain.StatusActive,
	}

	// An id present and known makes this an update rather than a duplicate,
	// which is what makes a round trip a round trip.
	if doc.Frontmatter.ID != "" {
		if id, err := uuid.Parse(doc.Frontmatter.ID); err == nil {
			out.ID, out.HasID = id, true
		}
	}
	if s := domain.DocumentStatus(doc.Frontmatter.Status); s.Valid() {
		out.Status = s
	}

	address, err := addressFor(rel, doc.Frontmatter, defaultSpace)
	if err != nil {
		return parsedFile{}, err
	}
	out.Address = address

	out.Title = doc.Frontmatter.Title
	if out.Title == "" {
		out.Title = markdown.InferTitle(doc.Body, address.Slug)
	}
	return out, nil
}

// addressFor prefers the file's location over its frontmatter.
//
// A file that has been moved on disk since it was exported should land where it
// now sits: the tree is the thing a person edited, and frontmatter that
// disagrees with it is stale rather than authoritative.
func addressFor(rel string, fm markdown.Frontmatter, defaultSpace domain.Space) (domain.Address, error) {
	segments := strings.Split(strings.TrimSuffix(rel, filepath.Ext(rel)), "/")
	if len(segments) == 0 {
		return domain.Address{}, fmt.Errorf("empty path")
	}

	space := domain.Space(segments[0])
	if space.Valid() && len(segments) > 1 {
		return domain.Address{
			Space: space,
			Path:  strings.Join(segments[1:len(segments)-1], "/"),
			Slug:  segments[len(segments)-1],
		}, nil
	}

	// Not an exported tree: fall back to the frontmatter, then to the default.
	if s := domain.Space(fm.Space); s.Valid() {
		path := fm.Path
		slug := fm.Slug
		if slug == "" {
			slug = segments[len(segments)-1]
		}
		return domain.Address{Space: s, Path: path, Slug: slug}, nil
	}
	if defaultSpace.Valid() {
		return domain.Address{
			Space: defaultSpace,
			Path:  strings.Join(segments[:len(segments)-1], "/"),
			Slug:  segments[len(segments)-1],
		}, nil
	}
	return domain.Address{}, fmt.Errorf(
		"cannot tell which space this belongs to: its path does not start with raw, wiki or " +
			"output, and it has no space in its frontmatter. Pass --space to choose one.")
}

func (i *Importer) apply(ctx context.Context, actor domain.Actor, f parsedFile, dryRun bool) (string, uuid.UUID, error) {
	existing, err := i.find(ctx, actor, f)
	if err != nil {
		return "", uuid.Nil, err
	}
	var existingID uuid.UUID
	if existing != nil {
		existingID = existing.ID
	}

	// Raw is evidence and does not change. A raw document already present is
	// left exactly as it is -- re-importing an export must not rewrite the
	// record of what was received -- and one that is absent is restored,
	// which is the case that matters when rebuilding a deployment from a
	// directory of files.
	if f.Address.Space == domain.SpaceRaw {
		if existing != nil {
			return "unchanged", existingID, nil
		}
		if dryRun {
			return "created", uuid.Nil, nil
		}
		id, err := i.restoreRaw(ctx, actor, f)
		return "created", id, err
	}

	if existing != nil {
		if dryRun {
			return "updated", existingID, nil
		}
		_, err := i.docs.Update(ctx, actor, existing.ID.String(), document.UpdateInput{
			Title: &f.Title, Content: &f.Content, Tags: &f.Tags,
			FrontmatterExtra: &f.Extra, ChangeSummary: "imported",
		})
		if err != nil {
			return "", uuid.Nil, err
		}
		return "updated", existingID, nil
	}

	if dryRun {
		return "created", uuid.Nil, nil
	}
	created, err := i.docs.Create(ctx, actor, document.CreateInput{
		Space: f.Address.Space, Path: f.Address.Path, Slug: f.Address.Slug,
		Title: f.Title, Content: f.Content, Tags: f.Tags,
		Status: f.Status, FrontmatterExtra: f.Extra,
	})
	if err != nil {
		return "", uuid.Nil, err
	}
	return "created", created.ID, nil
}

// importFiles reads the <slug>.files/ folder beside an imported page back
// into it: what an export wrote there, or what an Obsidian vault keeps in the
// same shape. A file the page already holds with the same bytes is left
// alone; one it holds with other bytes is reported, since files do not
// change. A dry run lists what it would add.
func (i *Importer) importFiles(ctx context.Context, actor domain.Actor, root, rel string, docID uuid.UUID, dryRun bool, result *ImportResult) {
	if i.files == nil {
		return
	}
	dirRel := strings.TrimSuffix(rel, filepath.Ext(rel)) + domain.FilesSuffix
	entries, err := os.ReadDir(filepath.Join(root, filepath.FromSlash(dirRel)))
	if err != nil {
		return // no files beside it
	}
	for _, entry := range entries {
		if !entry.Type().IsRegular() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		fileRel := dirRel + "/" + entry.Name()
		if dryRun || docID == uuid.Nil {
			if dryRun {
				result.Files = append(result.Files, fileRel)
			}
			continue
		}
		f, err := os.Open(filepath.Join(root, filepath.FromSlash(fileRel)))
		if err != nil {
			result.Skipped = append(result.Skipped, SkippedFile{fileRel, err.Error()})
			continue
		}
		_, outcome, err := i.files.Import(ctx, actor, docID, entry.Name(), f)
		f.Close()
		switch {
		case err != nil:
			result.Skipped = append(result.Skipped, SkippedFile{fileRel, domain.Message(err)})
		case outcome == attachment.Added:
			result.Files = append(result.Files, fileRel)
		}
	}
}

// find locates the document this file corresponds to, by id first and by
// address second.
//
// Id first, because a document that was renamed in CoDNA since the export
// should be updated rather than duplicated at its old address.
func (i *Importer) find(ctx context.Context, actor domain.Actor, f parsedFile) (*document.Document, error) {
	if f.HasID {
		doc, err := i.docs.Get(ctx, actor, f.ID.String())
		if err == nil {
			return &doc, nil
		}
		// An unknown id means a document from another deployment, or one
		// deleted since. Either way this becomes a create.
	}
	doc, err := i.docs.Get(ctx, actor, f.Address.String())
	if err != nil {
		return nil, nil
	}
	return &doc, nil
}

func markdownFiles(root string) ([]string, error) {
	info, err := os.Stat(root)
	if err != nil {
		return nil, domain.Invalid("cannot read %s: %v", root, err)
	}
	if !info.IsDir() {
		return []string{root}, nil
	}

	var out []string
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name := d.Name(); strings.HasPrefix(name, ".") && p != root {
				return filepath.SkipDir
			}
			return nil
		}
		// A hidden file is not a page: macOS writes a ._name beside every
		// file it copies to a foreign disk or into a tar, and it is binary.
		// Nor is a link: it can point anywhere on the host, and what it
		// points at would be read in as a page.
		if strings.EqualFold(filepath.Ext(p), ".md") && !strings.HasPrefix(d.Name(), ".") && d.Type().IsRegular() {
			out = append(out, p)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	// Sorted so a document's parents land before its children, which makes a
	// forward reference the exception rather than the rule.
	sort.Strings(out)
	return out, nil
}

// restoreRaw recreates a raw document from an exported file.
//
// Written directly rather than through document.Service, which refuses to
// create in raw. That refusal is right -- nobody hand-writes evidence -- and
// this is the second path allowed past it, alongside ingestion. The two are
// the only ones, and both exist because raw has to come from somewhere.
//
// No ingestion row is created: the original bytes are not here, and inventing
// an ingestion that never happened would be worse than recording none.
func (i *Importer) restoreRaw(ctx context.Context, actor domain.Actor, f parsedFile) (uuid.UUID, error) {
	extra := json.RawMessage(`{}`)
	if len(f.Extra) > 0 {
		encoded, err := json.Marshal(f.Extra)
		if err != nil {
			return uuid.Nil, err
		}
		extra = encoded
	}

	sum := sha256.Sum256([]byte(f.Content))
	tags := f.Tags
	if tags == nil {
		tags = []string{}
	}

	var id uuid.UUID
	err := i.st.Tx(ctx, func(q *sqlcgen.Queries) error {
		created, err := q.CreateDocument(ctx, sqlcgen.CreateDocumentParams{
			ID: domain.NewID(), Space: sqlcgen.SpaceRaw,
			Path: f.Address.Path, Slug: f.Address.Slug, Title: f.Title,
			Content: f.Content, FrontmatterExtra: extra, Tags: tags,
			Status: sqlcgen.DocumentStatus(f.Status), ContentHash: sum[:],
			CreatedBy: actor.ID,
		})
		if err != nil {
			return err
		}
		id = created.ID

		rev, err := q.CreateRevision(ctx, sqlcgen.CreateRevisionParams{
			ID: domain.NewID(), DocumentID: created.ID, Version: created.Version,
			Title: f.Title, Path: f.Address.Path, Slug: f.Address.Slug,
			Content: f.Content, Tags: tags, FrontmatterExtra: extra,
			ChangeKind: "create", AuthorID: &actor.ID,
			ChangeSummary: strPtr("restored from an export"), Via: strPtr(domain.ViaImport),
		})
		if err != nil {
			return err
		}

		payload, err := json.Marshal(map[string]any{
			"space": string(sqlcgen.SpaceRaw), "restored": true,
		})
		if err != nil {
			return err
		}
		_, err = q.AppendEvent(ctx, sqlcgen.AppendEventParams{
			ID: domain.NewID(), EventType: "document.created", SubjectType: "document",
			SubjectID: &created.ID, DocumentID: &created.ID, ActorID: &actor.ID,
			RevisionID: &rev.ID, Payload: payload,
		})
		return err
	})
	return id, err
}

func strPtr(s string) *string { return &s }
