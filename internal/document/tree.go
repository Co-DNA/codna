package document

import (
	"context"
	"fmt"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// Folder is a subfolder as the tree reports it. Folders are not stored: they
// are what the paths of visible documents imply, so a folder that holds
// nothing the actor may see does not exist for them.
type Folder struct {
	Name string
	// Path is the folder's full path within the space, "codna/adr".
	Path      string
	Documents int64
	// HasFolders says whether there is anything to expand beneath.
	HasFolders bool
}

// Tree is one level of a space: the subfolders of a folder and the documents
// directly in it.
type Tree struct {
	Space     domain.Space
	Path      string
	Folders   []Folder
	Documents []Document
}

// treeDocumentLimit bounds the documents listed directly in one folder. A
// folder with more is a browse page, not a sidebar.
const treeDocumentLimit = 200

// Tree lists one level of a space for an actor. One level per call: a large
// knowledge base is walked as it is opened, never loaded whole.
func (s *Service) Tree(ctx context.Context, actor domain.Actor, space domain.Space, path string) (Tree, error) {
	if !space.Valid() {
		return Tree{}, domain.Invalid("unknown space %q", space)
	}
	path = domain.NormalizePath(path)

	rows, err := s.store.FolderChildren(ctx, sqlcgen.FolderChildrenParams{
		Space: sqlcgen.Space(space), Parent: path,
		ActorID: actor.ID, GroupIds: actor.GroupIDs,
	})
	if err != nil {
		return Tree{}, fmt.Errorf("list folders: %w", err)
	}
	folders := make([]Folder, 0, len(rows))
	for _, r := range rows {
		full := r.Name
		if path != "" {
			full = path + "/" + r.Name
		}
		folders = append(folders, Folder{Name: r.Name, Path: full, Documents: r.Documents, HasFolders: r.HasFolders})
	}

	docs, err := s.List(ctx, actor, ListFilter{
		Space: &space, PathPrefix: path, PathExact: true, Sort: SortTitle, Limit: treeDocumentLimit,
	})
	if err != nil {
		return Tree{}, err
	}
	return Tree{Space: space, Path: path, Folders: folders, Documents: docs}, nil
}

// FolderPath is a folder as the whole-space list reports it: where it is, and
// how many documents the actor may read in it and beneath, as the tree counts.
type FolderPath struct {
	Path      string
	Documents int64
}

// folderLimit bounds the folders listed for one space. Past it, the folders
// that sort last are left out, silently -- since a parent sorts before what
// is beneath it, never one without its parent -- and a person can still type
// a folder by hand.
const folderLimit = 5000

// Folders lists every folder in a space the actor can see into, parents
// included, each followed by the folders beneath it. The tree's folders and
// counts, all levels at once, for choosing where a document goes.
func (s *Service) Folders(ctx context.Context, actor domain.Actor, space domain.Space) ([]FolderPath, error) {
	if !space.Valid() {
		return nil, domain.Invalid("unknown space %q", space)
	}
	rows, err := s.store.AllFolders(ctx, sqlcgen.AllFoldersParams{
		Space: sqlcgen.Space(space), ActorID: actor.ID, GroupIds: actor.GroupIDs,
		RowLimit: folderLimit,
	})
	if err != nil {
		return nil, fmt.Errorf("list all folders: %w", err)
	}
	folders := make([]FolderPath, 0, len(rows))
	for _, r := range rows {
		folders = append(folders, FolderPath{Path: r.Path, Documents: r.Documents})
	}
	return folders, nil
}
