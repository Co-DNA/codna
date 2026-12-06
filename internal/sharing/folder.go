package sharing

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// Standing folder shares (docs/adr/0014). "Share se/ with dana@example.com, write"
// covers the owner's documents in se/ and beneath it now, and the ones they
// put there later. It is a rule about the owner's own documents: one that
// reached every page its owner could edit would grant on other people's pages
// as they arrive (adr/0020). A page somebody else keeps in the same folder is
// theirs, or its editors', to share by hand.
//
// The rule grants nothing itself. Every document it reaches gets an ordinary
// grant, with reason "folder", made through Share -- so the checks, the
// events, the index and the notification are the ones every share has, and
// taking one document's grant away works as it always did.

// ReasonFolder is the grant_reason of a grant a folder share made.
const ReasonFolder = "folder"

// folderBatch bounds how many documents one Share call grants at once when a
// folder share reaches what is already there.
const folderBatch = 500

// Folder is a folder in one space: the documents at Path and beneath it.
// Path "" is the whole space.
type Folder struct {
	Space domain.Space
	Path  string
}

func (f Folder) String() string { return string(f.Space) + ":" + f.Path }

// Contains reports whether a document at addr is in the folder or beneath it.
func (f Folder) Contains(addr domain.Address) bool {
	return addr.Space == f.Space &&
		(f.Path == "" || addr.Path == f.Path || strings.HasPrefix(addr.Path, f.Path+"/"))
}

// ParseFolder reads "wiki:se/proposals", or "wiki:" for a whole space. A
// folder written without its space is in wiki, where shared knowledge lives.
func ParseFolder(ref string) (Folder, error) {
	ref = strings.TrimSpace(ref)
	space, path, found := strings.Cut(ref, ":")
	if !found {
		space, path = string(domain.SpaceWiki), ref
	}
	f := Folder{Space: domain.Space(strings.TrimSpace(space)), Path: domain.NormalizePath(path)}
	if !f.Space.Valid() {
		return Folder{}, domain.Invalid("unknown space %q: write a folder as wiki:se/proposals", space)
	}
	return f, nil
}

// FolderShare is one standing folder share.
type FolderShare struct {
	ID         uuid.UUID
	Folder     Folder
	Principal  Principal
	Permission domain.Permission
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// FolderShareResult is what sharing a folder did, there and then.
type FolderShareResult struct {
	Share FolderShare
	// Granted and Skipped are the documents already in the folder: what was
	// shared now, and what was not and why.
	Granted []Target
	Skipped []SkippedShare
}

// ShareFolder makes a standing folder share and applies it to what is
// already in the folder. Sharing the same folder with the same principal
// again changes its permission; a grant is never lowered by it, as no share
// lowers one -- taking access away is what unsharing is for.
func (s *Service) ShareFolder(ctx context.Context, actor domain.Actor, folderRef, recipientRef string, permission domain.Permission) (FolderShareResult, error) {
	if actor.IsManagement() {
		return FolderShareResult{}, domain.Denied("share a folder", domain.Decision{Reason: domain.ReasonManagement})
	}
	if actor.IsAgent() {
		return FolderShareResult{}, domain.Denied("share a folder", domain.Decision{Reason: domain.ReasonAgent})
	}
	if actor.Unattended {
		return FolderShareResult{}, domain.Denied("share a folder", domain.Decision{Reason: domain.ReasonUnattended})
	}
	folder, err := ParseFolder(folderRef)
	if err != nil {
		return FolderShareResult{}, err
	}
	recipient, err := s.ResolvePrincipal(ctx, recipientRef)
	if err != nil {
		return FolderShareResult{}, err
	}
	if recipient.Type == domain.PrincipalUser && recipient.ID == actor.ID {
		return FolderShareResult{}, domain.Invalid("that is you: your documents are yours to open already")
	}
	if permission == "" {
		permission = domain.PermissionRead
	}
	if !permission.Valid() {
		return FolderShareResult{}, domain.Invalid("unknown permission %q", permission)
	}
	if err := s.checkAgentRecipient(ctx, actor, recipient, permission); err != nil {
		return FolderShareResult{}, err
	}

	row, err := s.store.UpsertFolderShare(ctx, sqlcgen.UpsertFolderShareParams{
		ID: domain.NewID(), OwnerID: actor.ID, Space: sqlcgen.Space(folder.Space), Path: folder.Path,
		PrincipalType: toSqlcPrincipal(recipient.Type), PrincipalID: recipient.ID,
		Permission: sqlcgen.Permission(permission),
	})
	if err != nil {
		return FolderShareResult{}, fmt.Errorf("save folder share: %w", err)
	}
	share := FolderShare{
		ID: row.ID, Folder: folder, Principal: recipient, Permission: permission,
		CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}

	granted, skipped, err := s.applyToFolder(ctx, actor, share)
	if err != nil {
		return FolderShareResult{}, err
	}
	return FolderShareResult{Share: share, Granted: granted, Skipped: skipped}, nil
}

// applyToFolder shares what is in a folder share's folder now.
func (s *Service) applyToFolder(ctx context.Context, actor domain.Actor, share FolderShare) ([]Target, []SkippedShare, error) {
	docs, err := s.store.OwnedDocumentsInFolder(ctx, sqlcgen.OwnedDocumentsInFolderParams{
		OwnerID: actor.ID, Space: sqlcgen.Space(share.Folder.Space), Folder: share.Folder.Path,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("list the folder: %w", err)
	}
	var (
		granted []Target
		skipped []SkippedShare
	)
	for start := 0; start < len(docs); start += folderBatch {
		end := min(start+folderBatch, len(docs))
		refs := make([]string, 0, end-start)
		for _, d := range docs[start:end] {
			refs = append(refs, d.ID.String())
		}
		res, err := s.Share(ctx, actor, ShareRequest{
			DocumentRefs: refs, Recipient: share.Principal.ID.String(),
			Permission: share.Permission, Reason: ReasonFolder,
		})
		if err != nil {
			return nil, nil, err
		}
		granted = append(granted, res.Granted...)
		skipped = append(skipped, res.Skipped...)
	}
	return granted, skipped, nil
}

// UnshareFolder ends a folder share: nothing put in the folder from now on
// is shared by it. With revokeExisting, the grants folder shares made to that
// principal in the folder go too; a page shared with them directly stays
// shared. Returns how many grants were taken back.
func (s *Service) UnshareFolder(ctx context.Context, actor domain.Actor, folderRef, principalRef string, revokeExisting bool) (int, error) {
	folder, err := ParseFolder(folderRef)
	if err != nil {
		return 0, err
	}
	principal, err := s.ResolvePrincipal(ctx, principalRef)
	if err != nil {
		return 0, err
	}
	n, err := s.store.DeleteFolderShare(ctx, sqlcgen.DeleteFolderShareParams{
		OwnerID: actor.ID, Space: sqlcgen.Space(folder.Space), Path: folder.Path,
		PrincipalType: toSqlcPrincipal(principal.Type), PrincipalID: principal.ID,
	})
	if err != nil {
		return 0, fmt.Errorf("remove folder share: %w", err)
	}
	if n == 0 {
		return 0, domain.Invalid("%s is not shared with %s as a folder; list_folder_shares says what is", folder, principal.Ref())
	}
	if !revokeExisting {
		return 0, nil
	}

	ids, err := s.store.FolderGrantsInFolder(ctx, sqlcgen.FolderGrantsInFolderParams{
		OwnerID: actor.ID, Space: sqlcgen.Space(folder.Space), Folder: folder.Path,
		PrincipalType: toSqlcPrincipal(principal.Type), PrincipalID: principal.ID,
	})
	if err != nil {
		return 0, fmt.Errorf("find the folder's grants: %w", err)
	}
	for _, id := range ids {
		if err := s.Revoke(ctx, actor, id.String(), principal.ID.String()); err != nil {
			return 0, err
		}
	}

	// A folder share above or below this one, to the same principal, still
	// stands: what it covers is shared again rather than left behind.
	rest, err := s.ListFolderShares(ctx, actor)
	if err != nil {
		return 0, err
	}
	for _, other := range rest {
		if other.Principal.Type == principal.Type && other.Principal.ID == principal.ID &&
			other.Folder.Space == folder.Space && (folder.Contains(domain.Address{Space: other.Folder.Space, Path: other.Folder.Path}) ||
			other.Folder.Contains(domain.Address{Space: folder.Space, Path: folder.Path})) {
			if _, _, err := s.applyToFolder(ctx, actor, other); err != nil {
				return 0, err
			}
		}
	}
	return len(ids), nil
}

// ListFolderShares lists the actor's folder shares.
func (s *Service) ListFolderShares(ctx context.Context, actor domain.Actor) ([]FolderShare, error) {
	rows, err := s.store.FolderSharesByOwner(ctx, actor.ID)
	if err != nil {
		return nil, fmt.Errorf("list folder shares: %w", err)
	}
	out := make([]FolderShare, 0, len(rows))
	for _, r := range rows {
		p := Principal{Type: domain.PrincipalType(r.PrincipalType), ID: r.PrincipalID}
		switch {
		case r.PrincipalEmail != nil:
			p.Label = *r.PrincipalEmail
			if r.PrincipalName != nil {
				p.Name = *r.PrincipalName
			}
		case r.GroupSlug != nil:
			p.Label = *r.GroupSlug
			if r.GroupName != nil {
				p.Name = *r.GroupName
			}
		}
		out = append(out, FolderShare{
			ID: r.ID, Folder: Folder{Space: domain.Space(r.Space), Path: r.Path},
			Principal: p, Permission: domain.Permission(r.Permission),
			CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
		})
	}
	return out, nil
}

// ApplyFolderShares shares one document as the folder shares it falls under
// say: called when its owner puts it in a folder, by making it there or
// moving it there. owner is the document's creator, as an actor.
func (s *Service) ApplyFolderShares(ctx context.Context, owner domain.Actor, docID uuid.UUID, addr domain.Address) error {
	covering, err := s.store.FolderSharesCovering(ctx, sqlcgen.FolderSharesCoveringParams{
		OwnerID: owner.ID, Space: sqlcgen.Space(addr.Space), DocPath: addr.Path,
	})
	if err != nil {
		return fmt.Errorf("find folder shares: %w", err)
	}
	for _, f := range covering {
		_, err := s.Share(ctx, owner, ShareRequest{
			DocumentRefs: []string{docID.String()}, Recipient: f.PrincipalID.String(),
			Permission: domain.Permission(f.Permission), Reason: ReasonFolder,
		})
		// A folder share its owner may no longer make -- with an agent they
		// stopped answering for (adr/0021) -- rests rather than fails: retrying
		// would never succeed, and the page's other shares should not wait.
		if errors.Is(err, domain.ErrForbidden) || errors.Is(err, domain.ErrInvalid) {
			continue
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// folderSharesTo is the actor's folder shares that reach a principal, made to
// them or to a group they are in; shared_with reports them beside the grants.
func (s *Service) folderSharesTo(ctx context.Context, actor domain.Actor, p Principal, groups []uuid.UUID) ([]FolderShare, error) {
	rows, err := s.store.FolderSharesTo(ctx, sqlcgen.FolderSharesToParams{
		OwnerID: actor.ID, PrincipalType: toSqlcPrincipal(p.Type), PrincipalID: p.ID, GroupIds: groups,
	})
	if err != nil {
		return nil, fmt.Errorf("folder shares to %s: %w", p.Ref(), err)
	}
	out := make([]FolderShare, 0, len(rows))
	for _, r := range rows {
		grantee := p
		if r.PrincipalType == sqlcgen.PrincipalTypeGroup && r.PrincipalID != p.ID {
			grantee = Principal{Type: domain.PrincipalGroup, ID: r.PrincipalID}
			if r.GroupSlug != nil {
				grantee.Label = *r.GroupSlug
			}
		}
		out = append(out, FolderShare{
			ID: r.ID, Folder: Folder{Space: domain.Space(r.Space), Path: r.Path},
			Principal: grantee, Permission: domain.Permission(r.Permission),
			CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
		})
	}
	return out, nil
}
