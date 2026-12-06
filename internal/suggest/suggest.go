// Package suggest is where an agent proposes and a person decides: a link to
// add (here), or a change to a page's text (edits.go, docs/adr/0024). Either
// way, accepting is an ordinary edit of the page, with a revision and an
// author; nothing changes until someone who can edit the page says yes.
//
// For a link, accepting edits the source document so the edge follows from
// its text like every other link.
// CoDNA never creates an edge on its own. The document body is always the
// truth about what links to what -- so an export carries every relationship,
// and there is no hidden graph disagreeing with what a reader sees. Accepting
// a suggestion is therefore an edit, with a revision and an author, not a row
// written behind the document's back. See docs/linking.md#suggested-links.
package suggest

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/markdown"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

type Service struct {
	store *store.Store
	docs  *document.Service
}

func New(st *store.Store, docs *document.Service) *Service {
	return &Service{store: st, docs: docs}
}

// Ref is a document as a suggestion names it.
type Ref struct {
	ID      uuid.UUID
	Address domain.Address
	Title   string
}

// Candidate is a document worth linking from a source, with why.
type Candidate struct {
	Ref
	Tags        []string
	SharedTags  int
	CoCitations int
	Score       float32
}

// Suggestion is a proposed link awaiting, or past, a decision.
type Suggestion struct {
	ID        uuid.UUID
	Source    Ref
	Target    Ref
	Rationale string
	Status    string
	CreatedAt time.Time
}

// Candidates proposes documents to link from source, by shared tags and
// co-citation. It changes nothing: this is what an agent reads before deciding
// what to propose.
func (s *Service) Candidates(ctx context.Context, actor domain.Actor, sourceRef string, limit int32) ([]Candidate, error) {
	source, err := s.docs.Get(ctx, actor, sourceRef)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 50 {
		limit = 10
	}

	rows, err := s.store.RelatedCandidates(ctx, sqlcgen.RelatedCandidatesParams{
		SourceID: source.ID, ActorID: actor.ID,
		GroupIds: actor.GroupIDs, RowLimit: limit,
	})
	if err != nil {
		return nil, fmt.Errorf("find related documents: %w", err)
	}

	out := make([]Candidate, 0, len(rows))
	for _, r := range rows {
		out = append(out, Candidate{
			Ref: Ref{
				ID: r.ID, Title: r.Title,
				Address: domain.Address{Space: domain.Space(r.Space), Path: r.Path, Slug: r.Slug},
			},
			Tags: r.Tags, SharedTags: int(r.SharedTags), CoCitations: int(r.CoCitations), Score: r.Score,
		})
	}
	return out, nil
}

// Propose records a suggested link from source to target.
//
// Proposing needs only read access to both ends: an agent can notice that two
// documents belong together without being able to edit either. Deciding is
// what needs write access, and that happens later, by a person.
func (s *Service) Propose(ctx context.Context, actor domain.Actor, sourceRef, targetRef, rationale string) (Suggestion, error) {
	source, err := s.docs.Get(ctx, actor, sourceRef)
	if err != nil {
		return Suggestion{}, err
	}
	target, err := s.docs.Get(ctx, actor, targetRef)
	if err != nil {
		return Suggestion{}, err
	}
	if source.ID == target.ID {
		return Suggestion{}, domain.Invalid("a document cannot be linked to itself")
	}
	if source.Address.Space == domain.SpaceRaw {
		// Accepting edits the source, and raw is never edited. A suggestion
		// that can only ever be rejected is noise in someone's inbox.
		return Suggestion{}, domain.Invalid(
			"%s is in raw, which is never edited, so a link from it could never be accepted. "+
				"Link from the wiki page that uses it instead", source.Address)
	}

	rationale = strings.TrimSpace(rationale)
	var rationalePtr *string
	if rationale != "" {
		rationalePtr = &rationale
	}

	row, err := s.store.CreateLinkSuggestion(ctx, sqlcgen.CreateLinkSuggestionParams{
		ID: domain.NewID(), SourceID: source.ID, TargetID: target.ID,
		Reason: "agent_proposed", Rationale: rationalePtr, SuggestedBy: &actor.ID,
	})
	if store.IsNotFound(err) {
		// The pair exists. Report its state rather than failing: a rejected
		// suggestion stays rejected, and saying so is how an agent learns to
		// stop proposing it.
		existing, lookupErr := s.findPair(ctx, source.ID, target.ID)
		if lookupErr != nil {
			return Suggestion{}, lookupErr
		}
		return Suggestion{}, domain.Conflict(
			"this link was already proposed and is %s", existing.Status)
	}
	if err != nil {
		return Suggestion{}, fmt.Errorf("record suggestion: %w", err)
	}

	return Suggestion{
		ID: row.ID, Rationale: rationale, Status: string(row.Status), CreatedAt: row.CreatedAt,
		Source: Ref{ID: source.ID, Address: source.Address, Title: source.Title},
		Target: Ref{ID: target.ID, Address: target.Address, Title: target.Title},
	}, nil
}

// Pending lists the suggestions awaiting this person's decision: those on
// documents they can edit, to documents they can read.
func (s *Service) Pending(ctx context.Context, actor domain.Actor, limit int32) ([]Suggestion, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.store.SuggestionsAwaitingDecision(ctx, sqlcgen.SuggestionsAwaitingDecisionParams{
		ActorID: actor.ID, GroupIds: actor.GroupIDs, RowLimit: limit,
	})
	if err != nil {
		return nil, fmt.Errorf("list suggestions: %w", err)
	}

	out := make([]Suggestion, 0, len(rows))
	for _, r := range rows {
		sg := Suggestion{
			ID: r.ID, Status: string(r.Status), CreatedAt: r.CreatedAt,
			Source: Ref{ID: r.SourceID, Title: r.SourceTitle, Address: domain.Address{
				Space: domain.Space(r.SourceSpace), Path: r.SourcePath, Slug: r.SourceSlug}},
			Target: Ref{ID: r.TargetID, Title: r.TargetTitle, Address: domain.Address{
				Space: domain.Space(r.TargetSpace), Path: r.TargetPath, Slug: r.TargetSlug}},
		}
		if r.Rationale != nil {
			sg.Rationale = *r.Rationale
		}
		out = append(out, sg)
	}
	return out, nil
}

// Accept puts the link into the source document and records the decision.
//
// The link is appended under a "Related" heading rather than woven into the
// prose. CoDNA does not know which sentence the link belongs in, and guessing
// would put words in the author's mouth; a list at the end is honest about
// being an addition, and the author can move it.
func (s *Service) Accept(ctx context.Context, actor domain.Actor, id uuid.UUID) (Suggestion, error) {
	sg, source, target, err := s.decidable(ctx, actor, id)
	if err != nil {
		return Suggestion{}, err
	}

	href := domain.RelativeHref(source.Address, target.Address)

	// Skipped when the document already links to the target -- because the
	// author added it by hand meanwhile, or because a retry follows an edit
	// that landed before the decision was recorded. Compared by where links
	// *resolve*, not by how they are spelled: "rollback.md" and
	// "./rollback.md" are the same link, and a string comparison once wrote
	// the second beside the first.
	if !linksTo(source, target.Address) {
		body := addRelated(source.Content, target.Title, href)
		summary := "linked to " + target.Title
		if sg.Rationale != nil && *sg.Rationale != "" {
			summary += " — " + *sg.Rationale
		}
		version := source.Version
		if _, err := s.docs.Update(ctx, actor, source.ID.String(), document.UpdateInput{
			Content: &body, ChangeSummary: summary, ExpectedVersion: &version,
		}); err != nil {
			return Suggestion{}, err
		}
	}

	return s.record(ctx, actor, sg, source, target, sqlcgen.DecisionStatusAccepted)
}

// Reject records that this link is not wanted. It is never proposed again:
// the unique pair on link_suggestions makes the rejection durable, which is
// what keeps suggestions worth reading.
func (s *Service) Reject(ctx context.Context, actor domain.Actor, id uuid.UUID) (Suggestion, error) {
	sg, source, target, err := s.decidable(ctx, actor, id)
	if err != nil {
		return Suggestion{}, err
	}
	return s.record(ctx, actor, sg, source, target, sqlcgen.DecisionStatusRejected)
}

// decidable loads a suggestion and checks the actor may decide it: they can
// edit the source, and read the target.
func (s *Service) decidable(ctx context.Context, actor domain.Actor, id uuid.UUID) (
	sqlcgen.LinkSuggestion, document.Document, document.Document, error,
) {
	var none document.Document
	sg, err := s.store.GetLinkSuggestion(ctx, id)
	if store.IsNotFound(err) {
		return sg, none, none, domain.DeniedRead("suggestion")
	}
	if err != nil {
		return sg, none, none, fmt.Errorf("load suggestion: %w", err)
	}

	source, err := s.docs.Get(ctx, actor, sg.SourceID.String())
	if err != nil {
		// A suggestion on a document the actor cannot see does not exist, as
		// far as they are concerned.
		return sg, none, none, domain.DeniedRead("suggestion")
	}
	target, err := s.docs.Get(ctx, actor, sg.TargetID.String())
	if err != nil {
		return sg, none, none, domain.DeniedRead("suggestion")
	}
	if !source.Access.CanWrite {
		return sg, none, none, domain.Denied("decide on this link",
			domain.Decision{Reason: domain.Reason("deciding means editing " + source.Address.String())})
	}
	if sg.Status != sqlcgen.DecisionStatusPending {
		return sg, none, none, domain.Conflict("this suggestion was already %s", sg.Status)
	}
	return sg, source, target, nil
}

func (s *Service) record(
	ctx context.Context, actor domain.Actor, sg sqlcgen.LinkSuggestion,
	source, target document.Document, status sqlcgen.DecisionStatus,
) (Suggestion, error) {
	row, err := s.store.DecideLinkSuggestion(ctx, sqlcgen.DecideLinkSuggestionParams{
		ID: sg.ID, Status: status, DecidedBy: &actor.ID,
	})
	if err != nil {
		return Suggestion{}, fmt.Errorf("record decision: %w", err)
	}
	out := Suggestion{
		ID: row.ID, Status: string(row.Status), CreatedAt: row.CreatedAt,
		Source: Ref{ID: source.ID, Address: source.Address, Title: source.Title},
		Target: Ref{ID: target.ID, Address: target.Address, Title: target.Title},
	}
	if row.Rationale != nil {
		out.Rationale = *row.Rationale
	}
	return out, nil
}

func (s *Service) findPair(ctx context.Context, source, target uuid.UUID) (sqlcgen.LinkSuggestion, error) {
	row, err := s.store.LinkSuggestionForPair(ctx, sqlcgen.LinkSuggestionForPairParams{
		SourceID: source, TargetID: target,
	})
	if err != nil {
		return row, fmt.Errorf("load existing suggestion: %w", err)
	}
	return row, nil
}

// linksTo reports whether a document already links to an address, in its
// body or its frontmatter.
func linksTo(doc document.Document, target domain.Address) bool {
	for _, link := range markdown.InternalLinks(markdown.ExtractPageLinks(doc.Address, doc.Content, doc.FrontmatterExtra)) {
		if link.Target == target {
			return true
		}
	}
	return false
}

// addRelated appends a link to the document's Related section, creating the
// section if there is none.
func addRelated(body, title, href string) string {
	item := fmt.Sprintf("- [%s](%s)", escapeLinkText(title), href)
	lines := strings.Split(strings.TrimRight(body, "\n"), "\n")

	heading := -1
	for i, line := range lines {
		if strings.EqualFold(strings.TrimSpace(line), "## Related") {
			heading = i
		}
	}
	if heading < 0 {
		return strings.TrimRight(body, "\n") + "\n\n## Related\n\n" + item + "\n"
	}

	// The section ends at the next heading of any level, or at the end.
	end := len(lines)
	for i := heading + 1; i < len(lines); i++ {
		if strings.HasPrefix(strings.TrimSpace(lines[i]), "#") {
			end = i
			break
		}
	}
	// Insert after the section's last non-blank line, so the new item joins
	// the existing list instead of starting a second one after a blank line.
	at := end
	for at > heading+1 && strings.TrimSpace(lines[at-1]) == "" {
		at--
	}
	if at == heading+1 {
		// An empty section: keep a blank line under the heading.
		out := append([]string{}, lines[:heading+1]...)
		out = append(out, "", item)
		out = append(out, lines[heading+1:]...)
		return strings.Join(out, "\n") + "\n"
	}
	out := append([]string{}, lines[:at]...)
	out = append(out, item)
	out = append(out, lines[at:]...)
	return strings.Join(out, "\n") + "\n"
}

// escapeLinkText keeps a title's brackets from ending the link text early.
func escapeLinkText(s string) string {
	return strings.NewReplacer("[", `\[`, "]", `\]`).Replace(s)
}
