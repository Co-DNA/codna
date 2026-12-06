package sharing_test

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/outbox"
	"github.com/Co-DNA/codna/internal/sharing"
)

// actors resolves a person the way the auth service does, enough for a
// folder share to act as its owner.
type actors struct{}

func (actors) ActorByID(_ context.Context, id uuid.UUID) (domain.Actor, error) {
	u, err := st.GetUser(ctx(), id)
	if err != nil {
		return domain.Actor{}, err
	}
	return domain.Actor{ID: u.ID, Email: u.Email, Name: u.Name, Kind: domain.KindPerson,
		GroupIDs: []uuid.UUID{domain.EveryoneGroupID}, Via: domain.AuthSession}, nil
}

func docIn(t *testing.T, a domain.Actor, path, title string) document.Document {
	t.Helper()
	d, err := docs.Create(ctx(), a, document.CreateInput{
		Space: domain.SpaceWiki, Path: path, Title: title, Content: "# " + title + "\n",
	})
	if err != nil {
		t.Fatalf("create %s/%s: %v", path, title, err)
	}
	return d
}

func canRead(t *testing.T, a domain.Actor, d document.Document) bool {
	t.Helper()
	_, err := docs.Get(ctx(), a, d.ID.String())
	return err == nil
}

func canWrite(t *testing.T, a domain.Actor, d document.Document) bool {
	t.Helper()
	got, err := docs.Get(ctx(), a, d.ID.String())
	return err == nil && got.Access.CanWrite
}

// arrive runs the folder consumer for a document event, as the outbox would.
func arrive(t *testing.T, kind string, d document.Document) {
	t.Helper()
	ev := outbox.Event{
		ID: domain.NewID(), Type: kind, SubjectType: "document", DocumentID: &d.ID,
		Payload: json.RawMessage(`{}`), CreatedAt: time.Now().UTC(),
	}
	if err := sharing.NewFolderConsumer(st, svc, actors{}).Handle(ctx(), ev); err != nil {
		t.Fatalf("folder consumer: %v", err)
	}
}

func TestAFolderShareCoversWhatIsThereAndWhatComes(t *testing.T) {
	reset(t)
	owner := newActor(t, "owner")
	j := newActor(t, "j")
	other := newActor(t, "other")

	top := docIn(t, owner, "se", "Top")
	deep := docIn(t, owner, "se/proposals", "Offer")
	beside := docIn(t, owner, "se-old", "Archive")
	theirs := docIn(t, other, "se", "Not The Owners")

	res, err := svc.ShareFolder(ctx(), owner, "wiki:se", "j@codna.test", domain.PermissionWrite)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Granted) != 2 || res.Share.Folder.String() != "wiki:se" || res.Share.Permission != domain.PermissionWrite {
		t.Errorf("share folder = %+v", res)
	}
	for _, d := range []document.Document{top, deep} {
		if !canWrite(t, j, d) {
			t.Errorf("j cannot edit %s", d.Address)
		}
	}
	if canRead(t, j, beside) {
		t.Error("se-old was shared: a folder is not a prefix")
	}
	if canRead(t, j, theirs) {
		t.Error("someone else's page in the folder was shared")
	}

	t.Run("a page written there later is shared as it arrives", func(t *testing.T) {
		later := docIn(t, owner, "se/proposals/2027", "Next Year")
		if canRead(t, j, later) {
			t.Fatal("shared before the outbox ran; the test proves nothing")
		}
		arrive(t, "document.created", later)
		if !canWrite(t, j, later) {
			t.Error("a new page in the folder was not shared")
		}
		grants, _ := svc.ListAccess(ctx(), owner, later.ID.String())
		if len(grants) != 1 || grants[0].Reason != sharing.ReasonFolder {
			t.Errorf("grants = %+v; want one made by the folder share", grants)
		}
	})

	t.Run("and so is one moved there", func(t *testing.T) {
		moved := docIn(t, owner, "drafts", "Draft")
		moved, err := docs.Move(ctx(), owner, moved.ID.String(),
			domain.Address{Space: domain.SpaceWiki, Path: "se", Slug: "draft"})
		if err != nil {
			t.Fatal(err)
		}
		arrive(t, "document.moved", moved)
		if !canRead(t, j, moved) {
			t.Error("a page moved into the folder was not shared")
		}
	})

	t.Run("but not someone else's page arriving there", func(t *testing.T) {
		stranger := docIn(t, other, "se", "Stranger")
		arrive(t, "document.created", stranger)
		if canRead(t, j, stranger) {
			t.Error("a folder share reached a page its owner does not own")
		}
	})
}

func TestUnsharingAFolder(t *testing.T) {
	reset(t)
	owner := newActor(t, "owner")
	j := newActor(t, "j")
	byFolder := docIn(t, owner, "se", "By Folder")
	direct := docIn(t, owner, "se", "Direct")
	if _, err := svc.Share(ctx(), owner, sharing.ShareRequest{
		DocumentRefs: []string{direct.ID.String()}, Recipient: "j@codna.test",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ShareFolder(ctx(), owner, "wiki:se", "j@codna.test", domain.PermissionRead); err != nil {
		t.Fatal(err)
	}

	t.Run("stops what comes later and keeps what was shared", func(t *testing.T) {
		if _, err := svc.UnshareFolder(ctx(), owner, "wiki:se", "j@codna.test", false); err != nil {
			t.Fatal(err)
		}
		later := docIn(t, owner, "se", "Later")
		arrive(t, "document.created", later)
		if canRead(t, j, later) {
			t.Error("an unshared folder went on sharing")
		}
		if !canRead(t, j, byFolder) {
			t.Error("what the folder share had shared was taken back without being asked")
		}
	})

	t.Run("takes back only what the folder share gave, when asked", func(t *testing.T) {
		if _, err := svc.ShareFolder(ctx(), owner, "wiki:se", "j@codna.test", domain.PermissionRead); err != nil {
			t.Fatal(err)
		}
		n, err := svc.UnshareFolder(ctx(), owner, "wiki:se", "j@codna.test", true)
		if err != nil {
			t.Fatal(err)
		}
		if n != 2 {
			t.Errorf("took back %d grants, want the 2 the folder made", n)
		}
		if canRead(t, j, byFolder) {
			t.Error("a page the folder share gave is still shared")
		}
		if !canRead(t, j, direct) {
			t.Error("a page shared directly was taken back with the folder")
		}
	})

	t.Run("a folder share that still stands keeps its pages", func(t *testing.T) {
		deep := docIn(t, owner, "se/proposals", "Deep")
		if _, err := svc.ShareFolder(ctx(), owner, "wiki:se", "j@codna.test", domain.PermissionRead); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.ShareFolder(ctx(), owner, "wiki:se/proposals", "j@codna.test", domain.PermissionRead); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.UnshareFolder(ctx(), owner, "wiki:se", "j@codna.test", true); err != nil {
			t.Fatal(err)
		}
		if !canRead(t, j, deep) {
			t.Error("se/proposals is still shared as a folder, but its page was taken back")
		}
		if canRead(t, j, byFolder) {
			t.Error("se's own page is still shared")
		}
	})

	t.Run("a folder that is not shared says so", func(t *testing.T) {
		_, err := svc.UnshareFolder(ctx(), owner, "wiki:nowhere", "j@codna.test", false)
		if !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("err = %v", err)
		}
	})
}

func TestAFolderShareIsRefusedWhereItMeansNothing(t *testing.T) {
	reset(t)
	owner := newActor(t, "owner")
	if _, err := svc.ShareFolder(ctx(), owner, "wiki:se", "owner@codna.test", ""); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("sharing a folder with oneself: %v", err)
	}
	if _, err := svc.ShareFolder(ctx(), owner, "nowhere:se", "everyone", ""); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("a folder in no space: %v", err)
	}
	management := domain.Actor{ID: domain.ManagementID, Kind: domain.KindManagement}
	if _, err := svc.ShareFolder(ctx(), management, "wiki:se", "everyone", ""); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("management sharing a folder: %v", err)
	}
}

func TestFolderSharesAreListedAndReported(t *testing.T) {
	reset(t)
	owner := newActor(t, "owner")
	newActor(t, "j")
	docIn(t, owner, "se", "Offer")
	for _, f := range []string{"wiki:se", "wiki:hr"} {
		if _, err := svc.ShareFolder(ctx(), owner, f, "j@codna.test", ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.ShareFolder(ctx(), owner, "wiki:se", "everyone", ""); err != nil {
		t.Fatal(err)
	}

	shares, err := svc.ListFolderShares(ctx(), owner)
	if err != nil {
		t.Fatal(err)
	}
	var listed []string
	for _, f := range shares {
		listed = append(listed, f.Folder.String()+" "+f.Principal.Ref())
	}
	sort.Strings(listed)
	if got := strings.Join(listed, ", "); got != "wiki:hr j@codna.test, wiki:se group:everyone, wiki:se j@codna.test" {
		t.Errorf("listed %s", got)
	}

	result, err := svc.SharedWith(ctx(), owner, "j@codna.test", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Folders) != 3 {
		t.Errorf("shared_with reports %d folder shares reaching j, want 3 (two to j, one to everyone): %+v",
			len(result.Folders), result.Folders)
	}
}

func TestPreviewingAFolderOrASet(t *testing.T) {
	reset(t)
	owner := newActor(t, "owner")
	newActor(t, "j")
	offer := docIn(t, owner, "se/proposals", "Offer")
	pricing := docIn(t, owner, "se/proposals", "Pricing")
	terms := docIn(t, owner, "legal", "Terms")
	glossary := docIn(t, owner, "legal", "Glossary")
	link(t, owner, offer, terms)
	link(t, owner, pricing, terms)
	link(t, owner, pricing, glossary)
	link(t, owner, offer, pricing) // inside the set: not suggested

	preview, err := svc.PreviewMany(ctx(), owner, nil, []string{"wiki:se"}, "j@codna.test")
	if err != nil {
		t.Fatal(err)
	}
	if len(preview.Documents) != 2 || len(preview.Folders) != 1 {
		t.Fatalf("documents = %+v", preview.Documents)
	}
	if len(preview.Suggestions) != 2 {
		t.Fatalf("suggestions = %+v; want terms and glossary", preview.Suggestions)
	}
	if first := preview.Suggestions[0]; first.ID != terms.ID || len(first.LinkedFrom) != 2 {
		t.Errorf("first suggestion = %+v; want terms, linked from both", first)
	}

	t.Run("a list, with what cannot be shared said", func(t *testing.T) {
		other := newActor(t, "other")
		notTheirs := docIn(t, other, "x", "Not Theirs")
		preview, err := svc.PreviewMany(ctx(), owner,
			[]string{offer.ID.String(), notTheirs.ID.String()}, nil, "j@codna.test")
		if err != nil {
			t.Fatal(err)
		}
		if len(preview.Documents) != 1 || len(preview.Skipped) != 1 {
			t.Errorf("documents %+v, skipped %+v", preview.Documents, preview.Skipped)
		}
	})
}

// "What can Theodor open, and through what?" A page shared with him before
// the folder was made no grant of the folder share's own, and the answer
// left the folder share out.
func TestSharedWithNamesTheFolderSharesBehindEachPage(t *testing.T) {
	reset(t)
	owner := newActor(t, "owner")
	newActor(t, "theo")
	before := docIn(t, owner, "security", "Shared Before")
	if _, err := svc.Share(ctx(), owner, sharing.ShareRequest{
		DocumentRefs: []string{before.ID.String()}, Recipient: "theo@codna.test",
	}); err != nil {
		t.Fatal(err)
	}
	after := docIn(t, owner, "security/runbooks", "Shared By The Folder")
	elsewhere := docIn(t, owner, "hr", "Elsewhere")
	if _, err := svc.Share(ctx(), owner, sharing.ShareRequest{
		DocumentRefs: []string{elsewhere.ID.String()}, Recipient: "theo@codna.test",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ShareFolder(ctx(), owner, "wiki:security", "theo@codna.test", ""); err != nil {
		t.Fatal(err)
	}

	for _, folder := range []string{"wiki:security", "security", "wiki:security/"} {
		res, err := svc.SharedWith(ctx(), owner, "theo@codna.test", folder)
		if err != nil {
			t.Fatalf("%s: %v", folder, err)
		}
		if len(res.Documents) != 2 || len(res.Folders) != 1 {
			t.Fatalf("%s: %d documents, %d folder shares; want 2 and 1", folder, len(res.Documents), len(res.Folders))
		}
		for _, d := range res.Documents {
			var direct, byFolder int
			for _, v := range d.Via {
				switch {
				case v.Folder == "wiki:security" && v.Reason == sharing.ReasonFolder:
					byFolder++
				case v.Folder == "":
					direct++
				}
			}
			switch d.Document.ID {
			case before.ID:
				if direct != 1 || byFolder != 1 {
					t.Errorf("%s: shared before the folder: %+v; want the direct grant and the folder share", folder, d.Via)
				}
			case after.ID:
				if direct != 0 || byFolder != 1 || len(d.Via) != 1 {
					t.Errorf("%s: shared by the folder: %+v; want its grant, naming the folder, once", folder, d.Via)
				}
			}
		}
	}

	if _, err := svc.SharedWith(ctx(), owner, "theo@codna.test", "nowhere:security"); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("a folder in no space: %v, want refused rather than empty", err)
	}
	all, err := svc.SharedWith(ctx(), owner, "theo@codna.test", "")
	if err != nil || len(all.Documents) != 3 {
		t.Errorf("unfiltered: %d documents, %v", len(all.Documents), err)
	}
}
