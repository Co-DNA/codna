package dashboard

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/attachment"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/markdown"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// What a drawing's publisher named, and a drawing nobody answers for
// (docs/adr/0042, "Reviewed on 2026-11-11").
//
// A dashboard's page names its data pages with links, and anyone who can
// edit the page can change a link. The drawing is somebody else's code. So
// the links alone would let an editor choose what that code is run on: a
// page they cannot read themselves, which the code may copy into the
// dashboard's own state, or handle carelessly. What the publisher named is
// therefore kept with the drawing, and a link in the page is honoured only
// where it agrees with it.
//
// A name is given in one way: as sources, when publishing. Not by a link
// being in the page, and not by a link being in a description: the page's
// text is read and sent back by AI tools and scripts, and a link someone
// planted in it would be named by whoever sent it back.
//
// And a drawing is run on a page only while whoever published it can read
// that page. One left by someone who has gone, or lost the page, would go on
// being handed the page's numbers and what people change in it, to send
// wherever its author made it send them.

// namedBy is what a drawing's publisher named for it: each name, and the
// data page it meant.
func (s *Service) namedBy(ctx context.Context, file attachment.Attachment) (map[string]uuid.UUID, error) {
	rows, err := s.store.DrawingSources(ctx, file.ID)
	if err != nil {
		return nil, fmt.Errorf("load what %s was published to draw: %w", file.Name, err)
	}
	out := make(map[string]uuid.UUID, len(rows))
	for _, r := range rows {
		out[r.Name] = r.DocumentID
	}
	return out, nil
}

// approval says whether a link of the page, by its name and the page it
// leads to now, is one the publisher is naming in this act.
type approval func(name string, target uuid.UUID) bool

// nameSources keeps, with the drawing file, the data pages its publisher
// names for it: the page's links that approve passes and that the actor can
// read. It replaces what was kept, and takes back what the actor had named
// for their other drawings of the page: a name withdrawn stays withdrawn if
// the page is pointed at an older drawing. It does nothing unless the actor
// is the drawing's publisher: nobody names a data page for someone else's
// code.
func (s *Service) nameSources(ctx context.Context, actor domain.Actor, doc document.Document, file attachment.Attachment, approve approval) error {
	if file.ID == uuid.Nil || file.DocumentID != doc.ID || file.CreatedBy == nil || *file.CreatedBy != actor.ID {
		return nil
	}
	type named struct {
		name string
		id   uuid.UUID
	}
	var keep []named
	for i, link := range markdown.Sources(doc.Content) {
		if i >= MaxSources {
			break
		}
		target, problem := s.sourcePage(ctx, actor, doc, link)
		if problem != "" || !approve(link.Name, target.ID) {
			continue
		}
		keep = append(keep, named{link.Name, target.ID})
	}
	return s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		if err := q.ForgetDrawingSources(ctx, file.ID); err != nil {
			return fmt.Errorf("forget what %s drew: %w", file.Name, err)
		}
		if err := q.ForgetOtherDrawingSources(ctx, sqlcgen.ForgetOtherDrawingSourcesParams{
			DocumentID: doc.ID, CreatedBy: &actor.ID, Keep: file.ID,
		}); err != nil {
			return fmt.Errorf("forget what the older drawings of %s drew: %w", doc.Address, err)
		}
		for _, n := range keep {
			if err := q.NameDrawingSource(ctx, sqlcgen.NameDrawingSourceParams{
				AttachmentID: file.ID, Name: n.name, DocumentID: n.id,
			}); err != nil {
				return fmt.Errorf("name %s for %s: %w", n.name, file.Name, err)
			}
		}
		return nil
	})
}

// unnamed are the names of the data pages a page links to that its drawing
// was not published to draw, as the actor sees them: a link nobody named, or
// one that leads elsewhere than when it was named.
func (s *Service) unnamed(ctx context.Context, actor domain.Actor, doc document.Document, file attachment.Attachment) []string {
	links := markdown.Sources(doc.Content)
	if len(links) == 0 || file.ID == uuid.Nil || file.DocumentID != doc.ID {
		return nil
	}
	named, err := s.namedBy(ctx, file)
	if err != nil {
		return nil
	}
	var out []string
	for _, link := range links {
		target, problem := s.sourcePage(ctx, actor, doc, link)
		if id, ok := named[link.Name]; !ok || problem != "" || id != target.ID {
			out = append(out, link.Name)
		}
	}
	return out
}

// firstShown is the first drawing of its own that a page shows, or a zero
// Attachment when it shows none.
func (s *Service) firstShown(ctx context.Context, actor domain.Actor, doc document.Document) attachment.Attachment {
	for _, d := range markdown.Drawings(doc.Content) {
		found, err := s.files.FindIn(ctx, actor, doc.ID.String(), d.Href)
		if err == nil && found.DocumentID == doc.ID && found.IsDrawing() && shows(doc, found) {
			return found
		}
	}
	return attachment.Attachment{}
}

// heldWhy says why a drawing is not run on its page for anyone, or "" when
// it is: whoever published it must be able to read the page now.
func (s *Service) heldWhy(ctx context.Context, actor domain.Actor, doc document.Document, file attachment.Attachment) (string, error) {
	const why = "whoever published this drawing can no longer read this page"
	publisher, _ := s.publisher(ctx, actor, file)
	if publisher == nil {
		return why, nil
	}
	if publisher.ID == actor.ID {
		return "", nil
	}
	_, err := s.docs.Get(ctx, *publisher, doc.ID.String())
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return why, nil
	case err != nil:
		return "", fmt.Errorf("look up %s for the drawing's publisher: %w", doc.Address, err)
	}
	return "", nil
}

// heldNotice is what is shown in place of a drawing that is not run. It is
// CoDNA's own text, served as a drawing is so it sits where the drawing
// would and is as tall as it needs to be.
const heldNotice = `<p style="margin:0;padding:12px 14px;border:1px solid var(--codna-border);border-radius:8px;color:var(--codna-muted)">` +
	`This dashboard is not drawn: whoever published its drawing can no longer read this page. ` +
	`Anyone who can edit the page can publish the drawing as their own.</p>`

// Held is, for each drawing the page ref shows, why it is not run, by the
// drawing's file name; a drawing that is run is not in it. For the page to
// say so, and to offer publishing it again, to whoever can read it.
func (s *Service) Held(ctx context.Context, actor domain.Actor, ref string) (map[string]string, error) {
	doc, err := s.docs.Get(ctx, actor, ref)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, d := range markdown.Drawings(doc.Content) {
		found, err := s.files.FindIn(ctx, actor, doc.ID.String(), d.Href)
		if err != nil || found.DocumentID != doc.ID || !found.IsDrawing() || !shows(doc, found) {
			continue
		}
		why, err := s.heldWhy(ctx, actor, doc, found)
		if err != nil {
			return nil, err
		}
		if why != "" {
			out[found.Name] = why
		}
	}
	return out, nil
}

// Adopt publishes a drawing the page ref shows again as the actor's own,
// with the same HTML: how a drawing changes hands when whoever published it
// has left or lost the page. name is the drawing's file name; empty means
// the first the page shows. The actor must be able to edit the page.
//
// They take the drawing as it is, and with it only the data pages its
// publisher had named that they can read. A link the page holds that nobody
// named is not named by taking the drawing: it is somebody else's code, and
// the links may be somebody else's too. Published.Unnamed lists them.
//
// A drawing that is the actor's already is left as it is.
func (s *Service) Adopt(ctx context.Context, actor domain.Actor, ref, name string) (Published, error) {
	doc, err := s.docs.Get(ctx, actor, ref)
	if err != nil {
		return Published{}, err
	}
	var file attachment.Attachment
	if name == "" {
		file = s.firstShown(ctx, actor, doc)
		if file.Name == "" {
			return Published{}, domain.Invalid("%s shows no dashboard to publish again", doc.Address)
		}
	} else if file, err = s.shown(ctx, actor, doc, name); err != nil {
		return Published{}, err
	}
	if file.CreatedBy != nil && *file.CreatedBy == actor.ID {
		// Asked by whoever can edit, like any publish: said the same way.
		if !doc.Access.CanWrite {
			return Published{}, fmt.Errorf("cannot publish the drawing of %s (only someone who can edit the page does): %w", doc.Address, domain.ErrForbidden)
		}
		return Published{Document: doc, Drawing: file, Unnamed: s.unnamed(ctx, actor, doc, file)}, nil
	}
	theirs, err := s.namedBy(ctx, file)
	if err != nil {
		return Published{}, err
	}
	rc, err := s.files.Open(ctx, file)
	if err != nil {
		return Published{}, err
	}
	html, err := io.ReadAll(io.LimitReader(rc, attachment.MaxDrawingBytes+1))
	rc.Close()
	if err != nil {
		return Published{}, fmt.Errorf("read %s: %w", file.Path(), err)
	}
	// Whether the actor may edit the page is asked by adding the drawing.
	mine, err := s.files.AddDrawing(ctx, actor, doc.ID.String(), html)
	if err != nil {
		return Published{}, err
	}
	// The page may spell the href in more ways than one (./board.files/x):
	// found by what it resolves to, written as the page writes it.
	content := doc.Content
	for _, d := range markdown.Drawings(doc.Content) {
		if at, err := domain.ResolveFileHref(doc.Address, d.Href); err == nil && at.Page == doc.Address && at.Name == file.Name {
			content = markdown.RepointDrawing(doc.Content, d.Href, mine.Href())
			break
		}
	}
	if mine.ID != file.ID && content == doc.Content {
		return Published{}, domain.Invalid("the line that shows %s in %s could not be pointed at your copy of it", file.Name, doc.Address)
	}
	if content != doc.Content {
		version := doc.Version
		doc, err = s.docs.Update(ctx, actor, doc.ID.String(), document.UpdateInput{
			Content: &content, ChangeSummary: "Published the drawing again as their own", ExpectedVersion: &version,
		})
		if err != nil {
			return Published{}, err
		}
	}
	if err := s.nameSources(ctx, actor, doc, mine, func(name string, target uuid.UUID) bool {
		id, ok := theirs[name]
		return ok && id == target
	}); err != nil {
		return Published{}, err
	}
	carried, err := s.namedBy(ctx, mine)
	if err != nil {
		return Published{}, err
	}
	out := Published{Document: doc, Drawing: mine, Unnamed: s.unnamed(ctx, actor, doc, mine)}
	for name := range carried {
		out.Carried = append(out.Carried, name)
	}
	slices.Sort(out.Carried)
	return out, nil
}
