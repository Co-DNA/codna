package sharing

import (
	"context"
	"fmt"
	"sort"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// Previewing many documents at once: a list, or a folder. Sharing 64 pages
// meant 64 previews before one share, and the same dependency came back in
// most of them. One preview of the set answers it once.

// previewManyLimit bounds one preview. A folder bigger than this is previewed
// in part, and says so.
const previewManyLimit = 500

// PreviewedDocument is one document of the set being shared.
type PreviewedDocument struct {
	Target
	AlreadyHasAccess  bool
	CurrentPermission domain.Permission
}

// SetSuggestion is a document outside the set that documents in it link to.
type SetSuggestion struct {
	Target
	// LinkedFrom are the documents of the set that link to it, which is the
	// reason to suggest it.
	LinkedFrom []Target
}

// SetPreview is what to show before sharing a set of documents.
type SetPreview struct {
	Recipient   Principal
	Documents   []PreviewedDocument
	Suggestions []SetSuggestion
	// Skipped are documents asked about that the actor cannot share.
	Skipped []SkippedShare
	// Folders are set when the set is folders: a standing share of them
	// would also share what is put there later.
	Folders []Folder
	// Truncated says the set was bigger than one preview covers.
	Truncated bool
}

// PreviewMany previews sharing a set of documents -- refs, or every document
// of the actor's in the folders -- with one recipient, without granting
// anything.
func (s *Service) PreviewMany(ctx context.Context, actor domain.Actor, refs, folderRefs []string, recipientRef string) (SetPreview, error) {
	recipient, err := s.ResolvePrincipal(ctx, recipientRef)
	if err != nil {
		return SetPreview{}, err
	}
	if err := s.checkAgentRecipient(ctx, actor, recipient, domain.PermissionRead); err != nil {
		return SetPreview{}, err
	}
	groups, err := s.reach(ctx, recipient)
	if err != nil {
		return SetPreview{}, err
	}
	out := SetPreview{Recipient: recipient}

	type member struct {
		row   sqlcgen.Document
		facts domain.DocumentFacts
	}
	var set []member
	switch {
	case len(folderRefs) > 0 && len(refs) > 0:
		return SetPreview{}, domain.Invalid("preview documents or folders, not both")
	case len(folderRefs) > 0:
		// Several folders, as share_folder takes them: one set, so a page
		// in two of them is one page, and a link from one to another is not
		// a suggestion.
		for _, ref := range folderRefs {
			folder, err := ParseFolder(ref)
			if err != nil {
				return SetPreview{}, err
			}
			out.Folders = append(out.Folders, folder)
			rows, err := s.store.OwnedDocumentsInFolder(ctx, sqlcgen.OwnedDocumentsInFolderParams{
				OwnerID: actor.ID, Space: sqlcgen.Space(folder.Space), Folder: folder.Path,
			})
			if err != nil {
				return SetPreview{}, fmt.Errorf("list %s: %w", folder, err)
			}
			for _, r := range rows {
				refs = append(refs, r.ID.String())
			}
		}
	case len(refs) == 0:
		return SetPreview{}, domain.Invalid("no documents to preview")
	}
	if len(refs) > previewManyLimit {
		refs, out.Truncated = refs[:previewManyLimit], true
	}

	inSet := map[uuid.UUID]bool{}
	for _, ref := range refs {
		row, facts, err := s.loadForShare(ctx, actor, ref)
		if err != nil {
			out.Skipped = append(out.Skipped, SkippedShare{Ref: ref, Reason: shortReason(err)})
			continue
		}
		if inSet[row.ID] {
			continue
		}
		inSet[row.ID] = true
		set = append(set, member{row: row, facts: facts})
		can := canAlready(facts, recipient, groups)
		out.Documents = append(out.Documents, PreviewedDocument{
			Target: targetOf(row), AlreadyHasAccess: can.permission != "",
			CurrentPermission: can.permission,
		})
	}

	suggested := map[uuid.UUID]*SetSuggestion{}
	for _, m := range set {
		found, err := s.suggest(ctx, actor, m.row.ID, recipient, groups)
		if err != nil {
			return SetPreview{}, err
		}
		for _, sg := range found {
			if inSet[sg.DocumentID] {
				continue
			}
			entry, ok := suggested[sg.DocumentID]
			if !ok {
				entry = &SetSuggestion{Target: Target{ID: sg.DocumentID, Address: sg.Address, Title: sg.Title}}
				suggested[sg.DocumentID] = entry
			}
			entry.LinkedFrom = append(entry.LinkedFrom, targetOf(m.row))
		}
	}
	for _, sg := range suggested {
		out.Suggestions = append(out.Suggestions, *sg)
	}
	// Most linked-to first: a page half the set depends on is the one most
	// likely needed.
	sort.Slice(out.Suggestions, func(i, j int) bool {
		a, b := out.Suggestions[i], out.Suggestions[j]
		if len(a.LinkedFrom) != len(b.LinkedFrom) {
			return len(a.LinkedFrom) > len(b.LinkedFrom)
		}
		return a.Address.String() < b.Address.String()
	})
	return out, nil
}
