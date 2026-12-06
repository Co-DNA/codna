package document

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/hexops/gotextdiff"
	"github.com/hexops/gotextdiff/myers"
	"github.com/hexops/gotextdiff/span"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/markdown"
)

// EditInput is a change to a page that does not send the page back: a list
// of edits, each naming the exact text it changes or sits beside (see
// markdown.ApplyEdits), and a new title or tags if wanted. All of it is one
// revision, or nothing.
type EditInput struct {
	Edits []markdown.Edit
	Title *string
	Tags  *[]string

	ChangeSummary string
	// ExpectedVersion pins the edit to the version the caller read. Without
	// it the edits are applied to the page as it is when saved -- safe for
	// edits as it is not for a whole new body, because they say what to
	// change rather than what the page should be, and an anchor that no
	// longer matches is refused rather than guessed at.
	ExpectedVersion *int32
	// DryRun applies the edits and reports the result without saving.
	DryRun bool
}

// EditResult is what an edit did, or in a dry run would do.
type EditResult struct {
	// Document is the page after the edit; in a dry run, or when nothing
	// changed, the page as it was.
	Document Document
	// Before and After are the body either side of the edit.
	Before, After string
	// Notes say where an edit matched only once spacing or quote marks were
	// forgiven.
	Notes []string
	// Saved says a revision was written.
	Saved bool
}

// editRetries is how often an unpinned edit is applied again when somebody
// saved in between. Each attempt re-reads, so nobody's change is lost.
const editRetries = 3

// Edit applies an EditInput and saves it as an ordinary revision.
func (s *Service) Edit(ctx context.Context, actor domain.Actor, ref string, in EditInput) (EditResult, error) {
	if len(in.Edits) == 0 && in.Title == nil && in.Tags == nil {
		return EditResult{}, domain.Invalid("nothing to change: give edits, a title, or tags")
	}
	for attempt := 0; ; attempt++ {
		row, acc, err := s.load(ctx, ref)
		if err != nil {
			return EditResult{}, err
		}
		facts := factsFrom(row, acc)
		if !domain.CanRead(actor, facts) {
			return EditResult{}, domain.DeniedRead("document")
		}
		// Asked before the edits are tried, so a dry run by someone who
		// could not save says so rather than previewing an edit they cannot
		// make.
		if d := domain.ExplainWrite(actor, facts); !d.Allowed {
			return EditResult{}, domain.Denied("edit this document", d)
		}
		current := toDocument(row, actor, acc)

		after := current.Content
		var notes []string
		if len(in.Edits) > 0 {
			after, notes, err = markdown.ApplyEdits(current.Content, in.Edits)
			if err != nil {
				return EditResult{}, domain.Invalid("nothing was saved: %s", err)
			}
		}
		result := EditResult{Document: current, Before: current.Content, After: after, Notes: notes}
		if in.DryRun {
			return result, nil
		}

		expected := in.ExpectedVersion
		if expected == nil {
			expected = &current.Version
		}
		update := UpdateInput{
			Title: in.Title, Tags: in.Tags, ChangeSummary: in.ChangeSummary, ExpectedVersion: expected,
		}
		if after != current.Content {
			update.Content = &after
		}
		doc, err := s.Update(ctx, actor, current.ID.String(), update)
		if errors.Is(err, domain.ErrVersionConflict) && in.ExpectedVersion == nil && attempt < editRetries {
			continue
		}
		if err != nil {
			return EditResult{}, err
		}
		result.Document, result.Saved = doc, doc.Version != current.Version
		return result, nil
	}
}

// Revert makes an earlier version's title, tags, frontmatter and body
// current again, as a new revision, so the history keeps both what was undone
// and the undoing. The document stays where it is: moving it back is a move.
func (s *Service) Revert(ctx context.Context, actor domain.Actor, ref string, version int32, summary string) (Document, error) {
	current, err := s.Get(ctx, actor, ref)
	if err != nil {
		return Document{}, err
	}
	if version >= current.Version || version < 1 {
		return Document{}, domain.Invalid("v%d is not an earlier version; the current one is v%d", version, current.Version)
	}
	rev, err := s.Revision(ctx, actor, ref, version)
	if err != nil {
		return Document{}, err
	}
	note := fmt.Sprintf("Restored v%d", version)
	if summary = strings.TrimSpace(summary); summary != "" {
		note += ": " + summary
	}
	title, content, tags, extra := rev.Title, rev.Content, rev.Tags, rev.FrontmatterExtra
	return s.Update(ctx, actor, current.ID.String(), UpdateInput{
		Title: &title, Content: &content, Tags: &tags, FrontmatterExtra: &extra,
		ChangeSummary: note, ExpectedVersion: &current.Version,
	})
}

// restoredNote is the summary Revert gives the version it makes.
var restoredNote = regexp.MustCompile(`^Restored v([0-9]+)(?:: |$)`)

// RestoredFrom is the earlier version a revision says it put back, as
// Revert's summary says it ("Restored v3"), and whether it says so. It is a
// claim, not a proof: a summary is anyone's to write, so a caller that
// relies on it compares the text with that version's.
func RestoredFrom(r RevisionSummary) (int32, bool) {
	m := restoredNote.FindStringSubmatch(r.ChangeSummary)
	if m == nil {
		return 0, false
	}
	n, err := strconv.ParseInt(m[1], 10, 32)
	if err != nil || n < 1 || int32(n) >= r.Version {
		return 0, false
	}
	return int32(n), true
}

// UnifiedDiff renders the change between two bodies, three lines of context
// around each change, for showing what an edit did.
func UnifiedDiff(before, after string) string {
	if before == after {
		return ""
	}
	edits := myers.ComputeEdits(span.URIFromPath("before"), before, after)
	return fmt.Sprint(gotextdiff.ToUnified("before", "after", before, edits))
}
