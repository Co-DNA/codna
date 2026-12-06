package dashboard

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/markdown"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// Naming a data page from the page itself (docs/adr/0042). A data page is
// named with sources, which only an AI tool or the API sends. A publisher
// looking at their own dashboard is shown the links it was not published to
// draw, with where each leads, and names one with a click: a person's act,
// on a page they are shown, which is what naming is meant to be.

// UnnamedSource is a link under a page's Data heading that a drawing was not
// published to draw, as its publisher is shown it.
type UnnamedSource struct {
	// Name is the link's text: what the drawing would read the page by.
	Name string
	// ID, Title and Address are the page the link leads to now, when the
	// publisher can read it. A link they cannot read has only its name, and
	// cannot be named. The title is on one line and cut short: it is
	// whatever the page's owner called it, and it is shown beside the
	// address to someone deciding whether to trust the link.
	ID      uuid.UUID
	Title   string
	Address string
	// Was is the address of the page the publisher named this name for
	// before, when the link now leads to a different one and they can still
	// read the first; WasNamed says they had named it for another page at
	// all. A name they chose, pointed somewhere else, is the thing to notice.
	Was      string
	WasNamed bool
}

// shownTitle is a page's title as it is shown beside its address: on one
// line, at most 80 characters. A title is free text, newlines and all, and
// one written to look like an address and a sentence of ours would be read
// as them.
func shownTitle(title string) string {
	title = strings.Join(strings.Fields(title), " ")
	if r := []rune(title); len(r) > 80 {
		title = string(r[:80]) + "…"
	}
	return title
}

// Unnamed is, for each drawing the page ref shows that the actor published,
// the links it was not published to draw, by the drawing's file name. A
// drawing with none is not in it, and nothing is said of a drawing someone
// else published: only its publisher names what it draws. Nobody who cannot
// edit the page is told anything.
func (s *Service) Unnamed(ctx context.Context, actor domain.Actor, ref string) (map[string][]UnnamedSource, error) {
	doc, err := s.docs.Get(ctx, actor, ref)
	if err != nil {
		return nil, err
	}
	out := map[string][]UnnamedSource{}
	links := markdown.Sources(doc.Content)
	if len(links) == 0 || !doc.Access.CanWrite {
		return out, nil
	}
	for _, d := range markdown.Drawings(doc.Content) {
		file, err := s.files.FindIn(ctx, actor, doc.ID.String(), d.Href)
		if err != nil || file.DocumentID != doc.ID || !file.IsDrawing() || !shows(doc, file) ||
			file.CreatedBy == nil || *file.CreatedBy != actor.ID {
			continue
		}
		named, err := s.namedBy(ctx, file)
		if err != nil {
			return nil, err
		}
		var list []UnnamedSource
		for i, link := range links {
			if i >= MaxSources {
				break
			}
			target, problem := s.sourcePage(ctx, actor, doc, link)
			if problem != "" {
				list = append(list, UnnamedSource{Name: link.Name})
				continue
			}
			id, was := named[link.Name]
			if was && id == target.ID {
				continue
			}
			u := UnnamedSource{Name: link.Name, ID: target.ID, Title: shownTitle(target.Title), Address: target.Address.String(), WasNamed: was}
			if was {
				if before, err := s.docs.Get(ctx, actor, id.String()); err == nil {
					u.Was = before.Address.String()
				}
			}
			list = append(list, u)
		}
		if len(list) > 0 {
			out[file.Name] = list
		}
	}
	return out, nil
}

// NameSource names one data page for a drawing the page ref shows: the link
// called name, which must lead to the page target, as the actor was shown
// it. The actor must have published the drawing and be able to edit the
// page and read the data page. What they had named already stays named.
//
// target is what they saw the link lead to. A link pointed elsewhere between
// their looking and their click names nothing: they are told to look again.
func (s *Service) NameSource(ctx context.Context, actor domain.Actor, ref, drawing, name string, target uuid.UUID) error {
	doc, err := s.docs.Get(ctx, actor, ref)
	if err != nil {
		return err
	}
	if !doc.Access.CanWrite {
		return fmt.Errorf("cannot name a data page for %s (only someone who can edit the page does): %w", doc.Address, domain.ErrForbidden)
	}
	file, err := s.shown(ctx, actor, doc, drawing)
	if err != nil {
		return err
	}
	if file.CreatedBy == nil || *file.CreatedBy != actor.ID {
		return fmt.Errorf("cannot name a data page for a drawing someone else published (only whoever publishes a drawing names what it draws): %w",
			domain.ErrForbidden)
	}
	if target == uuid.Nil {
		return domain.Invalid("say which page the link %q leads to, as the page showed it", name)
	}
	found := false
	for i, link := range markdown.Sources(doc.Content) {
		if link.Name != name {
			continue
		}
		if i >= MaxSources {
			return domain.Invalid("a dashboard reads at most %d data pages", MaxSources)
		}
		now, problem := s.sourcePage(ctx, actor, doc, link)
		if problem != "" {
			return domain.Invalid("the data page %q cannot be named: %s", name, problem)
		}
		if now.ID != target {
			return domain.Invalid("the link %q leads somewhere else than it did when you looked: look at the page again", name)
		}
		found = true
		break
	}
	if !found {
		return domain.Invalid("%s has no link named %q under its Data heading", doc.Address, name)
	}
	// This one name, and nothing else: what they named before stays as it
	// is, on this drawing and on their others. A click on one link is not
	// the moment to drop a name whose page is in the trash just now.
	if err := s.store.NameDrawingSource(ctx, sqlcgen.NameDrawingSourceParams{
		AttachmentID: file.ID, Name: name, DocumentID: target,
	}); err != nil {
		return fmt.Errorf("name %s for %s: %w", name, file.Name, err)
	}
	return nil
}
