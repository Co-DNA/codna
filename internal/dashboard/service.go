package dashboard

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/attachment"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/markdown"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

type Service struct {
	store *store.Store
	docs  *document.Service
	files *attachment.Service
	// stateRate bounds how often one person changes one page's state.
	stateRate stateRate
}

func New(st *store.Store, docs *document.Service, files *attachment.Service) *Service {
	return &Service{store: st, docs: docs, files: files}
}

/* ----------------------------------------------------------- publishing -- */

// PublishInput is a dashboard to put on a page: publish_dashboard's and
// POST /api/dashboards' inputs.
type PublishInput struct {
	// Document is the page: an address for a new one, or an existing page's
	// address or id.
	Document string
	Title    string
	// Description, given, writes the page whole: it, the drawing, then the
	// datasets. Left out, only the drawing and the datasets given change.
	Description string
	// HTML is the drawing. Left out, the page keeps the one it shows.
	HTML string
	// Data are the datasets to write, in order; a nil Value takes one out.
	Data []markdown.DatasetChange
	// Sources are the data pages to draw from (docs/adr/0042), by the name
	// the drawing reads each by; an empty Document takes one out.
	Sources []SourceInput
	// Vouched are names the publisher gave already, for the drawing this
	// one is a copy of (docs/adr/0037): a script's write with a drawing.
	// A link of the page by one of these names is named where it leads to
	// the same page, so a script that writes a page a day draws the data
	// pages its owner named once, for the drawing it copies.
	Vouched         map[string]uuid.UUID
	ChangeSummary   string
	ExpectedVersion *int32
}

// SourceInput names a data page for a dashboard to draw from: a page the
// publisher can read, by its address or id.
type SourceInput struct {
	Name     string
	Document string
}

// Published is what publishing made.
type Published struct {
	Document document.Document
	// Drawing is the file the page shows.
	Drawing attachment.Attachment
	Created bool
	// Carried are the data pages that came with a drawing taken from its
	// publisher (Adopt), by name: what they had named and the taker can read.
	Carried []string
	// Unnamed are the data pages the page links to that this drawing was not
	// published to draw, by the names the page gives them: links someone
	// else put there, or that lead elsewhere than when they were named. The
	// drawing is given none of them until its publisher names them.
	Unnamed []string
}

// Publish puts a dashboard on a page, as the actor: a new page, private to
// them until shared, or a new version of one they can edit.
func (s *Service) Publish(ctx context.Context, actor domain.Actor, in PublishInput) (Published, error) {
	if in.HTML != "" {
		if err := attachment.CheckDrawing([]byte(in.HTML)); err != nil {
			return Published{}, err
		}
	}
	// Every dataset is checked before anything is made.
	if _, err := markdown.SetDatasets("", in.Data); err != nil {
		return Published{}, domain.Invalid("%s", err)
	}
	if strings.TrimSpace(in.Document) == "" {
		return Published{}, domain.Invalid("say which page: an address such as output:dashboards/campaigns")
	}
	doc, err := s.docs.Get(ctx, actor, in.Document)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return s.create(ctx, actor, in)
	case err != nil:
		return Published{}, err
	}
	return s.update(ctx, actor, doc, in)
}

func (s *Service) create(ctx context.Context, actor domain.Actor, in PublishInput) (Published, error) {
	addr, err := domain.ParseAddress(in.Document)
	if err != nil {
		return Published{}, domain.Invalid(
			"%q is no page you can see, nor an address for a new one, such as output:dashboards/campaigns", in.Document)
	}
	switch {
	case strings.TrimSpace(in.Title) == "":
		return Published{}, domain.Invalid("a new dashboard needs a title")
	case strings.TrimSpace(in.Description) == "":
		return Published{}, domain.Invalid("a new dashboard needs a description: what it shows, and where its numbers come from")
	case in.HTML == "" && len(in.Data) == 0:
		return Published{}, domain.Invalid("a new dashboard needs its HTML, and a data page its datasets")
	}
	if in.HTML == "" {
		return s.createDataPage(ctx, actor, addr, in)
	}
	// The page's first file is always dashboard.html, so the page can name
	// it before it is there, and be made in one version.
	predicted := domain.FilesDir(domain.Slugify(addr.Slug)) + "/dashboard.html"
	content, err := compose(in.Description, in.Title, predicted, nil, nil, in.Data)
	if err != nil {
		return Published{}, domain.Invalid("%s", err)
	}
	if content, err = s.withSources(ctx, actor, addr, content, in.Sources); err != nil {
		return Published{}, err
	}
	summary := in.ChangeSummary
	if summary == "" {
		summary = "Published a dashboard"
	}
	doc, err := s.docs.Create(ctx, actor, document.CreateInput{
		Space: addr.Space, Path: addr.Path, Slug: addr.Slug, Title: in.Title, Content: content,
		ChangeSummary: summary,
	})
	if err != nil {
		return Published{}, err
	}
	drawing, err := s.files.AddDrawing(ctx, actor, doc.ID.String(), []byte(in.HTML))
	if err != nil {
		return Published{Document: doc, Created: true}, fmt.Errorf("the page %s was made, but its drawing could not be added: %w", doc.Address, err)
	}
	if drawing.Href() != predicted {
		fixed := markdown.SetDrawing(doc.Content, in.Title, drawing.Href())
		if doc, err = s.docs.Update(ctx, actor, doc.ID.String(), document.UpdateInput{Content: &fixed, ChangeSummary: summary}); err != nil {
			return Published{}, err
		}
	}
	// Named in one way, on a new page too: as sources. A description may be
	// text read from another page and sent on, links and all.
	given := map[string]bool{}
	for _, src := range in.Sources {
		if strings.TrimSpace(src.Document) != "" {
			given[src.Name] = true
		}
	}
	written := writtenNames(in.Description)
	if err := s.nameSources(ctx, actor, doc, drawing, func(name string, target uuid.UUID) bool {
		id, vouched := in.Vouched[name]
		return given[name] || (vouched && written[name] && id == target)
	}); err != nil {
		return Published{Document: doc, Drawing: drawing, Created: true}, err
	}
	return Published{Document: doc, Drawing: drawing, Created: true, Unnamed: s.unnamed(ctx, actor, doc, drawing)}, nil
}

// createDataPage makes a page that holds datasets and shows no drawing
// (docs/adr/0042): the data, for dashboards on other pages to draw.
func (s *Service) createDataPage(ctx context.Context, actor domain.Actor, addr domain.Address, in PublishInput) (Published, error) {
	content, err := compose(in.Description, in.Title, "", nil, nil, in.Data)
	if err != nil {
		return Published{}, domain.Invalid("%s", err)
	}
	if len(markdown.Datasets(content)) == 0 {
		return Published{}, domain.Invalid("a new data page needs a dataset that is not null")
	}
	if len(in.Sources) > 0 {
		return Published{}, domain.Invalid("a data page shows no drawing, so it draws from no other page: give sources with a dashboard's HTML")
	}
	summary := in.ChangeSummary
	if summary == "" {
		summary = "Published a data page"
	}
	doc, err := s.docs.Create(ctx, actor, document.CreateInput{
		Space: addr.Space, Path: addr.Path, Slug: addr.Slug, Title: in.Title, Content: content,
		ChangeSummary: summary,
	})
	if err != nil {
		return Published{}, err
	}
	return Published{Document: doc, Created: true}, nil
}

func (s *Service) update(ctx context.Context, actor domain.Actor, doc document.Document, in PublishInput) (Published, error) {
	// Whether the actor may edit the page is asked by adding the drawing and
	// by the update: the same policy, and the same refusal, as any edit.
	title := doc.Title
	if strings.TrimSpace(in.Title) != "" {
		title = in.Title
	}
	// What the actor named for the drawing the page shows now, if that
	// drawing is theirs: it stays named through this publish, where the link
	// still leads to the same page.
	carried := map[string]uuid.UUID{}
	if before := s.firstShown(ctx, actor, doc); before.CreatedBy != nil && *before.CreatedBy == actor.ID {
		var err error
		if carried, err = s.namedBy(ctx, before); err != nil {
			return Published{}, err
		}
	}
	if in.HTML == "" {
		for _, src := range in.Sources {
			if strings.TrimSpace(src.Document) == "" {
				continue
			}
			if before := s.firstShown(ctx, actor, doc); before.Name != "" && (before.CreatedBy == nil || *before.CreatedBy != actor.ID) {
				return Published{}, domain.Invalid(
					"%s shows a drawing someone else published, and only whoever publishes a drawing names what it draws: "+
						"give its HTML to publish it as yours with these sources", doc.Address)
			}
			break
		}
	}
	href := ""
	var drawing attachment.Attachment
	if in.HTML != "" {
		var err error
		if drawing, err = s.files.AddDrawing(ctx, actor, doc.ID.String(), []byte(in.HTML)); err != nil {
			return Published{}, err
		}
		href = drawing.Href()
	}

	var content string
	var err error
	if strings.TrimSpace(in.Description) != "" {
		// A page that shows no drawing is a data page, and stays one.
		if href == "" {
			if drawings := markdown.Drawings(doc.Content); len(drawings) > 0 {
				href = drawings[0].Href
			}
		}
		// An ordinary page is not written over by a description: it would
		// lose its text to a call that meant another page.
		if href == "" && len(markdown.Datasets(doc.Content)) == 0 {
			return Published{}, domain.Invalid(
				"%s is an ordinary page, not a dashboard or a data page: give its HTML to make it a dashboard, or leave the description out to add datasets to it",
				doc.Address)
		}
		content, err = compose(in.Description, title, href, markdown.Datasets(doc.Content), markdown.Sources(doc.Content), in.Data)
	} else {
		content = doc.Content
		if href != "" {
			content = markdown.SetDrawing(content, title, href)
		}
		content, err = markdown.SetDatasets(content, in.Data)
	}
	if err != nil {
		return Published{}, domain.Invalid("%s", err)
	}
	if content, err = s.withSources(ctx, actor, doc.Address, content, in.Sources); err != nil {
		return Published{}, err
	}
	shown := markdown.Drawings(content)
	if len(shown) == 0 && len(markdown.Datasets(content)) == 0 {
		return Published{}, domain.Invalid("%s shows no dashboard and holds no data: give its HTML, or a dataset", doc.Address)
	}
	if len(shown) == 0 && len(in.Sources) > 0 {
		return Published{}, domain.Invalid("%s shows no drawing, so it draws from no other page: give sources with a dashboard's HTML", doc.Address)
	}
	if drawing.Name == "" && len(shown) > 0 {
		// The drawing the page shows, for the answer.
		if found, err := s.files.FindIn(ctx, actor, doc.ID.String(), shown[0].Href); err == nil {
			drawing = found
		}
	}

	summary := in.ChangeSummary
	if summary == "" {
		summary = "Published the dashboard"
		if len(shown) == 0 {
			summary = "Published its data"
		}
	}
	update := document.UpdateInput{Content: &content, ChangeSummary: summary, ExpectedVersion: in.ExpectedVersion}
	if strings.TrimSpace(in.Title) != "" {
		update.Title = &in.Title
	}
	updated, err := s.docs.Update(ctx, actor, doc.ID.String(), update)
	if err != nil {
		return Published{}, err
	}
	// The data pages the actor names for the drawing, if it is theirs: those
	// given as sources in this call, and those they had named already where
	// the link still leads to the same page. Not a link that is merely in
	// the page, or in the description: the page's text is read and sent back
	// by AI tools and scripts, and a link someone planted in it would be
	// named by whoever sent it back.
	now := map[string]bool{}
	for _, src := range in.Sources {
		if strings.TrimSpace(src.Document) != "" {
			now[src.Name] = true
		}
	}
	// What a script vouches for counts for the links its own content holds,
	// not for one that was in the page already and was carried through.
	written := writtenNames(in.Description)
	// The page's own drawing, which is not always the first it shows: a
	// page can link to another page's drawing, which names nothing here.
	own := drawing
	if own.DocumentID != updated.ID {
		own = s.firstShown(ctx, actor, updated)
	}
	if err := s.nameSources(ctx, actor, updated, own, func(name string, target uuid.UUID) bool {
		id, had := carried[name]
		theirs, vouched := in.Vouched[name]
		return now[name] || (had && id == target) || (vouched && written[name] && theirs == target)
	}); err != nil {
		return Published{Document: updated, Drawing: drawing}, err
	}
	return Published{Document: updated, Drawing: drawing, Unnamed: s.unnamed(ctx, actor, updated, own)}, nil
}

// compose writes a dashboard's page whole: its description, its drawing,
// then the datasets kept from the page as they were, with changes written in.
// A description that shows a drawing already, an image of an .html file on a
// line of its own, has it drawn there instead.
func compose(description, title, href string, keep []markdown.Dataset, sources []markdown.Source, changes []markdown.DatasetChange) (string, error) {
	body := strings.TrimSpace(description) + "\n"
	switch {
	case href == "":
		// A data page: its description and its datasets, and no drawing.
	case len(markdown.Drawings(body)) > 0:
		body = markdown.SetDrawing(body, title, href)
	default:
		body = strings.TrimSpace(description) + "\n\n" + markdown.DrawingLine(title, href) + "\n"
	}
	// A dataset the description holds itself is the page's.
	written := map[string]bool{}
	for _, d := range markdown.Datasets(body) {
		written[d.Name] = true
	}
	var blocks []string
	for _, d := range keep {
		if !written[d.Name] {
			blocks = append(blocks, d.Block())
		}
	}
	if len(blocks) > 0 {
		if len(written) == 0 && !markdown.HasDataHeading(body) {
			body += "\n" + markdown.DataHeading + "\n"
		}
		body += "\n" + strings.Join(blocks, "\n")
	}
	out, err := markdown.SetDatasets(body, changes)
	if err != nil {
		return "", err
	}
	// The data pages the page named stay named, as its datasets stay: a
	// description rewritten is not a dashboard that stops drawing.
	named := map[string]bool{}
	for _, s := range markdown.Sources(out) {
		named[s.Name] = true
	}
	var again []markdown.SourceChange
	for _, s := range sources {
		if !named[s.Name] {
			again = append(again, markdown.SourceChange{Name: s.Name, Href: s.Href})
		}
	}
	return markdown.SetSources(out, again)
}

// writtenNames are the names of the data pages a text links to under its
// own Data heading: what a script's content itself asks to draw.
func writtenNames(text string) map[string]bool {
	out := map[string]bool{}
	if strings.TrimSpace(text) == "" {
		return out
	}
	for _, link := range markdown.Sources(text) {
		out[link.Name] = true
	}
	return out
}

// withSources writes the data pages a dashboard at addr draws from into its
// content, each as a link relative to it: a page the actor can read now. A
// name written to a page the actor cannot read would draw nothing, so it is
// refused here, where they can be told.
func (s *Service) withSources(ctx context.Context, actor domain.Actor, addr domain.Address, content string, sources []SourceInput) (string, error) {
	if len(sources) == 0 {
		return content, nil
	}
	changes := make([]markdown.SourceChange, 0, len(sources))
	for _, src := range sources {
		change := markdown.SourceChange{Name: src.Name}
		if strings.TrimSpace(src.Document) != "" {
			target, err := s.docs.Get(ctx, actor, src.Document)
			if errors.Is(err, domain.ErrNotFound) {
				return "", domain.Invalid("there is no page %s that you can read, to draw %s from", src.Document, src.Name)
			}
			if err != nil {
				return "", err
			}
			if target.Address == addr {
				return "", domain.Invalid("%s is the dashboard's own page: its datasets are read by their names", src.Name)
			}
			change.Href = domain.RelativeHref(addr, target.Address)
		}
		changes = append(changes, change)
	}
	out, err := markdown.SetSources(content, changes)
	if err != nil {
		return "", domain.Invalid("%s", err)
	}
	if n := len(markdown.Sources(out)); n > MaxSources {
		return "", domain.Invalid("a dashboard reads at most %d data pages, and this would name %d", MaxSources, n)
	}
	return out, nil
}

// Compose is the page a script's write with a drawing makes (docs/adr/0037),
// as publishing with a description does: the content, the drawing at href,
// then the datasets, those of keep not changed staying as they were.
func Compose(content, title, href string, keep []markdown.Dataset, sources []markdown.Source, changes []markdown.DatasetChange) (string, error) {
	return compose(content, title, href, keep, sources, changes)
}

/* -------------------------------------------------------------- copying -- */

// Copy is a drawing for a script to put on the pages it writes
// (docs/adr/0037): the one a page shows now.
type Copy struct {
	// From is the page it is copied from.
	From domain.Address
	HTML []byte
	// Name is the drawing's file name on that page.
	Name   string
	SHA256 []byte
	// Named is what its publisher, the script's owner, named for it: a
	// page written with the copy draws the same data pages (PublishInput.Vouched).
	Named map[string]uuid.UUID
}

// CopyOf is the drawing the page ref shows now, for actor's script to copy
// onto the pages it writes, if actor can read the page and published that
// drawing themselves. A drawing is code that is handed the data of the page
// it is on: one somebody else wrote is not run on pages its author may not
// be able to read.
func (s *Service) CopyOf(ctx context.Context, actor domain.Actor, ref string) (Copy, error) {
	doc, err := s.docs.Get(ctx, actor, ref)
	if errors.Is(err, domain.ErrNotFound) {
		return Copy{}, domain.Invalid("there is no page %s that %s can read, to copy its drawing from", ref, actor.Email)
	}
	if err != nil {
		return Copy{}, err
	}
	var file attachment.Attachment
	for _, d := range markdown.Drawings(doc.Content) {
		found, err := s.files.FindIn(ctx, actor, doc.ID.String(), d.Href)
		if err == nil && found.DocumentID == doc.ID && found.IsDrawing() && shows(doc, found) {
			file = found
			break
		}
	}
	if file.Name == "" {
		return Copy{}, domain.Invalid("%s shows no dashboard to copy", doc.Address)
	}
	if file.CreatedBy == nil || *file.CreatedBy != actor.ID {
		return Copy{}, domain.Invalid(
			"%s shows a drawing that %s did not publish, and a script copies only its owner's own: publish it as yours first",
			doc.Address, actor.Email)
	}
	rc, err := s.files.Open(ctx, file)
	if err != nil {
		return Copy{}, err
	}
	defer rc.Close()
	html, err := io.ReadAll(io.LimitReader(rc, attachment.MaxDrawingBytes+1))
	if err != nil {
		return Copy{}, fmt.Errorf("read %s: %w", file.Path(), err)
	}
	if err := attachment.CheckDrawing(html); err != nil {
		return Copy{}, err
	}
	named, err := s.namedBy(ctx, file)
	if err != nil {
		return Copy{}, err
	}
	return Copy{From: doc.Address, HTML: html, Name: file.Name, SHA256: file.SHA256, Named: named}, nil
}

// Drawn is the href of the drawing a page shows, when its bytes are the
// copy's: what a write with that copy would leave it showing.
func (s *Service) Drawn(ctx context.Context, actor domain.Actor, doc document.Document, c Copy) string {
	for _, d := range markdown.Drawings(doc.Content) {
		found, err := s.files.FindIn(ctx, actor, doc.ID.String(), d.Href)
		if err == nil && found.DocumentID == doc.ID && shows(doc, found) && bytes.Equal(found.SHA256, c.SHA256) {
			return d.Href
		}
	}
	return ""
}

/* -------------------------------------------------------------- serving -- */

// Served is a drawing as the browser is given it.
type Served struct {
	Body []byte
	// ETag changes with the drawing, the page's version and the theme.
	ETag     string
	Modified time.Time
}

// Serve is the drawing a file path names (wiki/sales/campaigns.files/
// dashboard.html) with its page's data put in, if the actor can read its
// page. Anything else -- no such page, one they cannot read, a file that is
// not a drawing -- is the same not found.
func (s *Service) Serve(ctx context.Context, actor domain.Actor, filePath, theme, origin string) (Served, error) {
	file, err := s.files.Find(ctx, actor, filePath)
	if err != nil {
		return Served{}, err
	}
	if !file.IsDrawing() {
		return Served{}, domain.ErrNotFound
	}
	doc, err := s.docs.Get(ctx, actor, file.DocumentID.String())
	if err != nil {
		return Served{}, err
	}
	// Only the drawing the page shows now. An older one -- by someone who
	// can no longer edit the page, say -- is not run on today's numbers.
	if !shows(doc, file) {
		return Served{}, domain.ErrNotFound
	}
	if theme != "dark" {
		theme = "light"
	}
	// Run only while whoever published it can read the page. Otherwise a
	// notice is served in its place, with nothing of the page in it.
	why, err := s.heldWhy(ctx, actor, doc, file)
	if err != nil {
		return Served{}, err
	}
	if why != "" {
		return Served{
			Body: Drawing([]byte(heldNotice), Page{
				Title: doc.Title, Address: doc.Address.String(), Version: doc.Version, Updated: doc.UpdatedAt, Theme: theme,
			}),
			ETag:     fmt.Sprintf(`"held-%s-%d-%s"`, file.ETag()[:16], doc.Version, theme),
			Modified: doc.UpdatedAt,
		}, nil
	}
	rc, err := s.files.Open(ctx, file)
	if err != nil {
		return Served{}, err
	}
	defer rc.Close()
	raw, err := io.ReadAll(io.LimitReader(rc, attachment.MaxDrawingBytes+1))
	if err != nil {
		return Served{}, fmt.Errorf("read %s: %w", file.Path(), err)
	}
	// What the page keeps (docs/adr/0042), and whether this drawing may
	// change it for this person: they can edit the page, and so can whoever
	// published the drawing.
	state, err := s.stateOf(ctx, doc)
	if err != nil {
		return Served{}, err
	}
	editable := doc.Access.CanWrite && s.publisherMayEdit(ctx, actor, doc, file) == ""
	// The data pages it names, each given only if this person and the
	// drawing's publisher can both read it.
	sources, err := s.sourcesOf(ctx, actor, doc, file)
	if err != nil {
		return Served{}, err
	}
	body := Drawing(raw, Page{
		Title: doc.Title, Address: doc.Address.String(), Version: doc.Version, Updated: doc.UpdatedAt,
		Theme: theme, Datasets: markdown.Datasets(doc.Content), State: state.Keys, Editable: editable,
		Sources: sources, Origin: origin,
	})
	return Served{
		Body: body,
		ETag: fmt.Sprintf(`"%s-%d-%s-%s-%s"`, file.ETag()[:16], doc.Version, theme,
			stateStamp(state.Keys, editable), sourcesStamp(sources)),
		Modified: doc.UpdatedAt,
	}, nil
}

// stateStamp changes whenever what a drawing is given of its page's state
// does: a key set (its time), one taken out (how many there are), or
// whether the drawing may change it.
func stateStamp(keys []Kept, editable bool) string {
	var newest int64
	for _, k := range keys {
		if at := k.ChangedAt.UnixMicro(); at > newest {
			newest = at
		}
	}
	e := 0
	if editable {
		e = 1
	}
	return fmt.Sprintf("%x.%x.%d", newest, len(keys), e)
}

// shows says whether the page's text shows this drawing, by a link to a
// file of its own.
func shows(doc document.Document, file attachment.Attachment) bool {
	if file.DocumentID != doc.ID {
		return false
	}
	for _, d := range markdown.Drawings(doc.Content) {
		ref, err := domain.ResolveFileHref(doc.Address, d.Href)
		if err == nil && ref.Page == doc.Address && ref.Name == file.Name {
			return true
		}
	}
	return false
}

/* ----------------------------------------------------------- refreshing -- */

// Refresher is what keeps a page's numbers current: the automation that
// wrote its newest version an automation wrote.
type Refresher struct {
	Automation string
	// RefreshedAt is the later of that version and the automation's newest
	// run that went through.
	RefreshedAt time.Time
	// Yours says the actor owns the automation. Only then are ID, Kind,
	// Enabled and LastFailure told: an automation is its owner's.
	Yours       bool
	ID          uuid.UUID
	Kind        string
	Enabled     bool
	LastFailure *Failure
}

// Failure is an automation's newest run, when it did not go through.
type Failure struct {
	At    time.Time
	Error string
}

// RefresherOf is what keeps the page ref current, if the actor can read it;
// nil when no automation has written it.
func (s *Service) RefresherOf(ctx context.Context, actor domain.Actor, ref string) (*Refresher, error) {
	doc, err := s.docs.Get(ctx, actor, ref)
	if err != nil {
		return nil, err
	}
	row, err := s.store.PageRefresher(ctx, doc.ID)
	if store.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("find what refreshes %s: %w", doc.Address, err)
	}
	out := &Refresher{Automation: row.Name, RefreshedAt: row.RefreshedAt, Yours: row.OwnerID == actor.ID}
	if !out.Yours {
		return out, nil
	}
	out.ID, out.Kind, out.Enabled = row.AutomationID, string(row.Kind), row.Enabled
	runs, err := s.store.RecentAutomationRuns(ctx, sqlcgen.RecentAutomationRunsParams{AutomationID: row.AutomationID, RowLimit: 1})
	if err != nil {
		return nil, fmt.Errorf("read %s's last run: %w", row.Name, err)
	}
	if len(runs) == 1 && runs[0].Status != sqlcgen.RunStatusOk && runs[0].CreatedAt.After(row.RefreshedAt) {
		f := &Failure{At: runs[0].CreatedAt}
		if runs[0].Error != nil {
			f.Error = *runs[0].Error
		}
		out.LastFailure = f
	}
	return out, nil
}
