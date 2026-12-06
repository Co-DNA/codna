package dashboard

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/attachment"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/markdown"
)

// Data pages (docs/adr/0042): a dashboard names, under its Data heading,
// other pages whose datasets its drawing reads, so the data is one page and
// each person's view of it another.
//
// A drawing is somebody's code, run in front of somebody else, and it can
// send what it is handed outside (docs/adr/0036). So a data page is handed
// over only if the person looking and whoever published the drawing can both
// read it now, and its state is changed only if both can edit it. A drawing
// then gives its publisher nothing they did not have.

const (
	// MaxSources is how many data pages one dashboard reads.
	MaxSources = 8
	// MaxGivenBytes is all a drawing is handed: its page's datasets and
	// state, and those of its data pages.
	MaxGivenBytes = 2 << 20
)

// GivenSource is a data page as a drawing is given it: its datasets and what
// it keeps, or why it is not given.
type GivenSource struct {
	// Name is what the dashboard's page calls it: the text of its link.
	Name string
	// Problem says why the page is not given; then nothing else is set but
	// the name. It says the same of a page that is not there and of one the
	// reader cannot read.
	Problem string

	ID       uuid.UUID
	Title    string
	Address  string
	Version  int32
	Updated  time.Time
	Datasets []markdown.Dataset
	State    []Kept
	// Editable says a change this drawing asks for, for this person, will be
	// taken: both they and its publisher can edit the data page.
	Editable bool
}

// notReadable is all a drawing is told of a data page it is not given,
// whatever the reason: the page is not there, the person looking cannot read
// it, whoever published the drawing cannot, or they did not name it. A drawing is its publisher's
// code, and telling it which would tell them that a page they cannot read
// exists.
const notReadable = "it was not given to this drawing: the person looking and whoever published the drawing must both be able to read it, " +
	"and the publisher must have named it when publishing the drawing"

// sourcesOf are the data pages doc names, as the drawing file is given them
// for actor.
func (s *Service) sourcesOf(ctx context.Context, actor domain.Actor, doc document.Document, file attachment.Attachment) ([]GivenSource, error) {
	links := markdown.Sources(doc.Content)
	if len(links) == 0 {
		return nil, nil
	}
	publisher, _ := s.publisher(ctx, actor, file)
	// What the drawing's publisher named for it. A link someone else put in
	// the page, or pointed elsewhere, names nothing for this drawing.
	named, err := s.namedBy(ctx, file)
	if err != nil {
		return nil, err
	}
	out := make([]GivenSource, 0, len(links))
	for i, link := range links {
		src := GivenSource{Name: link.Name}
		if i >= MaxSources {
			src.Problem = fmt.Sprintf("a dashboard reads at most %d data pages", MaxSources)
			out = append(out, src)
			continue
		}
		target, problem := s.sourcePage(ctx, actor, doc, link)
		if problem != "" {
			src.Problem = problem
			out = append(out, src)
			continue
		}
		// The reader can read it; the drawing's publisher must have named
		// it, and must be able to read it too.
		theirs := target
		switch {
		case named[link.Name] != target.ID:
			src.Problem = notReadable
		case publisher == nil:
			src.Problem = notReadable
		case publisher.ID != actor.ID:
			got, err := s.docs.Get(ctx, *publisher, target.ID.String())
			switch {
			case errors.Is(err, domain.ErrNotFound):
				src.Problem = notReadable
			case err != nil:
				return nil, fmt.Errorf("look up %s for the drawing's publisher: %w", target.Address, err)
			}
			theirs = got
		}
		if src.Problem != "" {
			out = append(out, src)
			continue
		}
		state, err := s.stateOf(ctx, target)
		if err != nil {
			return nil, err
		}
		src.ID, src.Title, src.Address, src.Version = target.ID, target.Title, target.Address.String(), target.Version
		src.Updated = target.UpdatedAt
		src.Datasets, src.State = markdown.Datasets(target.Content), state.Keys
		src.Editable = target.Access.CanWrite && theirs.Access.CanWrite
		out = append(out, src)
	}
	return out, nil
}

// sourcePage is the page a dashboard's link names, if actor can read it, or
// why it is not given.
func (s *Service) sourcePage(ctx context.Context, actor domain.Actor, doc document.Document, link markdown.Source) (document.Document, string) {
	addr, err := domain.ResolveHref(doc.Address, link.Href)
	if err != nil {
		return document.Document{}, notReadable
	}
	if addr == doc.Address {
		return document.Document{}, "this is the dashboard's own page: read its datasets by their names"
	}
	target, err := s.docs.GetAt(ctx, actor, addr)
	if err != nil || target.DeletedAt != nil {
		return document.Document{}, notReadable
	}
	return target, ""
}

// source is the data page doc calls name, for a change to what it keeps
// asked through the drawing file: actor and the drawing's publisher must
// both be able to edit it.
func (s *Service) sourceToChange(ctx context.Context, actor domain.Actor, doc document.Document, file attachment.Attachment, name string) (document.Document, error) {
	// A drawing that is not run changes nothing, in a tab that still has it
	// open either.
	why, err := s.heldWhy(ctx, actor, doc, file)
	if err != nil {
		return document.Document{}, err
	}
	if why != "" {
		return document.Document{}, fmt.Errorf("cannot change what the data page %q keeps (%s): %w", name, why, domain.ErrForbidden)
	}
	for i, link := range markdown.Sources(doc.Content) {
		if link.Name != name || i >= MaxSources {
			continue
		}
		// What is said here reaches the drawing, so it names the data page
		// as the drawing does, never by its address.
		target, problem := s.sourcePage(ctx, actor, doc, link)
		if problem != "" {
			return document.Document{}, domain.Invalid("the data page %q cannot be changed: %s", name, problem)
		}
		named, err := s.namedBy(ctx, file)
		if err != nil {
			return document.Document{}, err
		}
		if named[name] != target.ID {
			return document.Document{}, domain.Invalid("the data page %q cannot be changed: %s", name, notReadable)
		}
		if !target.Access.CanWrite || s.publisherMayEdit(ctx, actor, target, file) != "" {
			return document.Document{}, fmt.Errorf(
				"cannot change what the data page %q keeps (the person looking and whoever published this drawing must both be able to edit it): %w",
				name, domain.ErrForbidden)
		}
		return target, nil
	}
	return document.Document{}, domain.Invalid("%s names no data page %q under its Data heading", doc.Address, name)
}

// SourceStates is what the data pages of the page ref keep, by the names
// the page gives them, as the drawing named is given them for actor: for a
// page to pass on to a drawing that is open when one of them changes.
func (s *Service) SourceStates(ctx context.Context, actor domain.Actor, ref, drawing string) ([]GivenSource, error) {
	doc, err := s.docs.Get(ctx, actor, ref)
	if err != nil {
		return nil, err
	}
	file, err := s.shown(ctx, actor, doc, drawing)
	if err != nil {
		return nil, err
	}
	// A drawing that is not run is told nothing: a tab that had it open
	// before its publisher lost the page still holds the old code.
	why, err := s.heldWhy(ctx, actor, doc, file)
	if err != nil || why != "" {
		return nil, err
	}
	return s.sourcesOf(ctx, actor, doc, file)
}

// SourceIDs are the data pages the page ref names that actor can read: the
// pages whose changes a tab showing ref wants to hear of.
func (s *Service) SourceIDs(ctx context.Context, actor domain.Actor, ref string) ([]uuid.UUID, error) {
	doc, err := s.docs.Get(ctx, actor, ref)
	if errors.Is(err, domain.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []uuid.UUID
	for i, link := range markdown.Sources(doc.Content) {
		if i >= MaxSources {
			break
		}
		if target, problem := s.sourcePage(ctx, actor, doc, link); problem == "" {
			out = append(out, target.ID)
		}
	}
	return out, nil
}

// sourcesStamp changes whenever what a drawing is given of its data pages
// does: which are given, their versions, what they keep, and whether the
// drawing may change that.
func sourcesStamp(sources []GivenSource) string {
	if len(sources) == 0 {
		return "0"
	}
	h := fnv.New64a()
	for _, src := range sources {
		fmt.Fprintf(h, "%s|%s|%s|%d|%s\n", src.Name, src.Problem, src.ID, src.Version, stateStamp(src.State, src.Editable))
	}
	return fmt.Sprintf("%x", h.Sum64())
}
