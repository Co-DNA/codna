package suggest

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/markdown"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// Suggested changes to a page (docs/adr/0024). A suggestion is a set of edits
// in edit_document's shape, with a reason, kept until someone who can edit the
// page accepts or rejects it. Anyone who can read a page may suggest, editors
// included: a routine runs as the person who made it, and suggesting is how it
// leaves the decision to a person. Accepting applies the edits to the page as
// it is then, as one ordinary revision by whoever accepted. The edits name the
// text they change, so they apply to a page that moved on since, and are
// refused, not guessed at, when their text has gone.

// The states of a suggested change.
const (
	EditPending   = "pending"
	EditAccepted  = "accepted"
	EditRejected  = "rejected"
	EditWithdrawn = "withdrawn"
)

// NotifyEditDecided tells a suggester their suggestion was accepted or
// rejected.
const NotifyEditDecided = "suggestion.decided"

// Limits on what waits. An agent can suggest faster than anyone reads, and an
// inbox that fills up gets ignored.
const (
	MaxWaitingOnPage = 20
	MaxWaiting       = 200
	maxReasonRunes   = 2000
	// summaryReasonRunes is how much of the reason an accepted change's
	// history line carries; the suggestion keeps all of it.
	summaryReasonRunes = 300
)

// EditSuggestion is a suggested change to a page, waiting or decided.
type EditSuggestion struct {
	ID          uuid.UUID
	Document    Ref
	BaseVersion int32
	Edits       []markdown.Edit
	// Title and Tags are a new title or tags, nil when the suggestion leaves
	// them.
	Title *string
	Tags  *[]string
	// Reason is why, in the suggester's words.
	Reason string
	// Diff is what the edits made of the page at BaseVersion: what the
	// suggester saw.
	Diff        string
	SuggestedBy Suggester
	Status      string
	// DecidedBy is who accepted or rejected it, while they are still here.
	DecidedBy *uuid.UUID
	DecidedAt *time.Time
	// DecisionReason is why it was rejected, when the person said.
	DecisionReason string
	// AcceptedVersion is the version accepting made.
	AcceptedVersion *int32
	// Via is what the suggester suggested it through (docs/adr/0033):
	// "mcp:Claude" for their Claude; "" when that was not recorded.
	Via       string
	CreatedAt time.Time
	// CurrentVersion is the page's version now. When it is past BaseVersion,
	// accepting applies the edits to the newer page.
	CurrentVersion int32
	// Problem says why a waiting suggestion no longer applies to the page as
	// it is now; empty when it does, or when that was not asked.
	Problem string
}

// Suggester is who suggested a change.
type Suggester struct {
	ID    *uuid.UUID
	Name  string
	Email string
	// Agent is the agent's slug, when an agent suggested it.
	Agent string
}

// String names the suggester as a reviewer reads it: a person by name, an
// agent as agent:slug.
func (p Suggester) String() string {
	switch {
	case p.Agent != "":
		return "agent:" + p.Agent
	case p.Name != "":
		return p.Name
	case p.Email != "":
		return p.Email
	default:
		return "someone no longer here"
	}
}

// SuggestEditInput is a change to suggest.
type SuggestEditInput struct {
	Edits  []markdown.Edit
	Title  *string
	Tags   *[]string
	Reason string
}

// SuggestEdit records a suggested change to a page. It needs only read
// access: deciding is what needs write. The edits are tried on the page as it
// is now first, so one that does not apply is refused at once rather than
// waiting to fail.
func (s *Service) SuggestEdit(ctx context.Context, actor domain.Actor, ref string, in SuggestEditInput) (EditSuggestion, error) {
	doc, err := s.docs.Get(ctx, actor, ref)
	if err != nil {
		return EditSuggestion{}, err
	}
	if doc.Address.Space == domain.SpaceRaw {
		return EditSuggestion{}, domain.Invalid(
			"%s is in raw, which is never edited, so a change to it could never be accepted", doc.Address)
	}
	reason := strings.TrimSpace(in.Reason)
	if reason == "" {
		return EditSuggestion{}, domain.Invalid("say why: a suggestion needs a reason, which its reviewer reads first")
	}
	if utf8.RuneCountInString(reason) > maxReasonRunes {
		return EditSuggestion{}, domain.Invalid("a reason takes at most %d characters", maxReasonRunes)
	}
	if len(in.Edits) == 0 && in.Title == nil && in.Tags == nil {
		return EditSuggestion{}, domain.Invalid("nothing to suggest: give edits, a title, or tags")
	}
	if in.Title != nil {
		title := strings.TrimSpace(*in.Title)
		if title == "" {
			return EditSuggestion{}, domain.Invalid("a title cannot be empty")
		}
		if title == doc.Title {
			in.Title = nil
		} else {
			in.Title = &title
		}
	}
	if in.Tags != nil && sameTags(*in.Tags, doc.Tags) {
		in.Tags = nil
	}

	after := doc.Content
	if len(in.Edits) > 0 {
		after, _, err = markdown.ApplyEdits(doc.Content, in.Edits)
		if err != nil {
			return EditSuggestion{}, domain.Invalid("it does not apply to %s as it is now (v%d): %s", doc.Address, doc.Version, err)
		}
	}
	if after == doc.Content && in.Title == nil && in.Tags == nil {
		return EditSuggestion{}, domain.Invalid("it changes nothing: %s already reads that way", doc.Address)
	}

	counts, err := s.store.PendingEditSuggestionCounts(ctx, sqlcgen.PendingEditSuggestionCountsParams{
		DocumentID: doc.ID, SuggestedBy: &actor.ID,
	})
	if err != nil {
		return EditSuggestion{}, fmt.Errorf("count waiting suggestions: %w", err)
	}
	if counts.OnPage >= MaxWaitingOnPage {
		return EditSuggestion{}, domain.Conflict(
			"%d of your suggestions already wait on %s, the most there can be: wait for its editors, or withdraw one",
			counts.OnPage, doc.Address)
	}
	if counts.InAll >= MaxWaiting {
		return EditSuggestion{}, domain.Conflict(
			"%d of your suggestions already wait, the most there can be: wait for them to be decided, or withdraw some",
			counts.InAll)
	}

	edits, err := json.Marshal(nonNilEdits(in.Edits))
	if err != nil {
		return EditSuggestion{}, fmt.Errorf("encode edits: %w", err)
	}
	hash, err := changeHash(in)
	if err != nil {
		return EditSuggestion{}, err
	}
	diff := document.UnifiedDiff(doc.Content, after)
	var tags []string
	if in.Tags != nil {
		tags = *in.Tags
	}
	row, err := s.store.CreateEditSuggestion(ctx, sqlcgen.CreateEditSuggestionParams{
		ID: domain.NewID(), DocumentID: doc.ID, BaseVersion: doc.Version, Edits: edits,
		Title: in.Title, Tags: tags, Reason: reason, Diff: diff, EditsHash: hash, SuggestedBy: &actor.ID,
		// Which tool suggested it (docs/adr/0033): the accepted version
		// names it, as the margin does.
		Via: domain.ViaPtr(ctx, actor),
	})
	if store.IsNotFound(err) {
		// The same change was suggested before. A rejection stays rejected,
		// and saying so is how an agent learns to stop; a withdrawn one may
		// be suggested again.
		row, err = s.sameChange(ctx, actor, doc, hash, reason, diff)
	}
	if err != nil {
		return EditSuggestion{}, err
	}
	out, err := editView(row, Ref{ID: doc.ID, Address: doc.Address, Title: doc.Title}, self(actor))
	if err != nil {
		return EditSuggestion{}, err
	}
	out.CurrentVersion = doc.Version
	return out, nil
}

// sameChange answers a change suggested before: refused while it waits or
// once it was decided, waiting again if it was withdrawn.
func (s *Service) sameChange(ctx context.Context, actor domain.Actor, doc document.Document, hash []byte, reason, diff string) (sqlcgen.EditSuggestion, error) {
	existing, err := s.store.EditSuggestionForChange(ctx, sqlcgen.EditSuggestionForChangeParams{
		DocumentID: doc.ID, EditsHash: hash,
	})
	if err != nil {
		return existing, fmt.Errorf("load the earlier suggestion: %w", err)
	}
	switch existing.Status {
	case EditPending:
		return existing, domain.Conflict("this change to %s already waits for its editors (suggestion %s)", doc.Address, existing.ID)
	case EditRejected:
		msg := fmt.Sprintf("this change to %s was suggested before and rejected", doc.Address)
		if existing.DecisionReason != nil && *existing.DecisionReason != "" {
			msg += ": " + *existing.DecisionReason
		}
		return existing, domain.Conflict("%s", msg)
	case EditAccepted:
		return existing, domain.Conflict("this change to %s was suggested before and accepted", doc.Address)
	}
	row, err := s.store.ReviveEditSuggestion(ctx, sqlcgen.ReviveEditSuggestionParams{
		ID: existing.ID, BaseVersion: doc.Version, Reason: reason, Diff: diff, SuggestedBy: &actor.ID,
	})
	if store.IsNotFound(err) {
		return row, domain.Conflict("this change to %s was decided a moment ago; read it again", doc.Address)
	}
	if err != nil {
		return row, fmt.Errorf("suggest it again: %w", err)
	}
	return row, nil
}

// PendingEdits lists the suggested changes waiting on this person: those on
// pages they can edit. Each says whether it still applies to its page.
func (s *Service) PendingEdits(ctx context.Context, actor domain.Actor, limit int32) ([]EditSuggestion, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.store.EditSuggestionsAwaitingDecision(ctx, sqlcgen.EditSuggestionsAwaitingDecisionParams{
		ActorID: actor.ID, GroupIds: actor.GroupIDs, RowLimit: limit,
	})
	if err != nil {
		return nil, fmt.Errorf("list suggested changes: %w", err)
	}
	out := make([]EditSuggestion, 0, len(rows))
	for _, r := range rows {
		sg, err := listed(r)
		if err != nil {
			return nil, err
		}
		// The query is the inbox's cheap filter; the page's own rules
		// (quarantine, status) are asked here, as deciding asks them.
		doc, err := s.docs.Get(ctx, actor, sg.Document.ID.String())
		if err != nil || !doc.Access.CanWrite {
			continue
		}
		sg.Problem = stillApplies(sg, doc)
		out = append(out, sg)
	}
	return out, nil
}

// EditsFor lists a page's suggested changes, waiting ones first: all of them
// for someone who can edit it, and only their own for anyone else, who cannot
// see what others suggested.
func (s *Service) EditsFor(ctx context.Context, actor domain.Actor, ref string, limit int32) ([]EditSuggestion, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	doc, err := s.docs.Get(ctx, actor, ref)
	if err != nil {
		return nil, err
	}
	params := sqlcgen.EditSuggestionsForDocumentParams{DocumentID: doc.ID, RowLimit: limit}
	if !doc.Access.CanWrite {
		params.SuggestedBy = &actor.ID
	}
	rows, err := s.store.EditSuggestionsForDocument(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("list suggested changes: %w", err)
	}
	out := make([]EditSuggestion, 0, len(rows))
	for _, r := range rows {
		sg, err := listed(sqlcgen.EditSuggestionsAwaitingDecisionRow(r))
		if err != nil {
			return nil, err
		}
		if sg.Status == EditPending {
			sg.Problem = stillApplies(sg, doc)
		}
		out = append(out, sg)
	}
	return out, nil
}

// Accepted is the suggestions accepted into a page, by the version each made:
// what history shows as an AI's versions. Anyone who can read the page sees
// them, as they see its history: the version's summary already names the
// suggester and the reason (acceptedSummary), and its diff is the change.
// The most recent 200 suggestions of the page are looked at.
func (s *Service) Accepted(ctx context.Context, actor domain.Actor, ref string) (map[int32]EditSuggestion, error) {
	doc, err := s.docs.Get(ctx, actor, ref)
	if err != nil {
		return nil, err
	}
	rows, err := s.store.EditSuggestionsForDocument(ctx, sqlcgen.EditSuggestionsForDocumentParams{
		DocumentID: doc.ID, RowLimit: 200,
	})
	if err != nil {
		return nil, fmt.Errorf("list accepted changes: %w", err)
	}
	out := map[int32]EditSuggestion{}
	for _, r := range rows {
		if r.Status != EditAccepted || r.AcceptedVersion == nil {
			continue
		}
		sg, err := listed(sqlcgen.EditSuggestionsAwaitingDecisionRow(r))
		if err != nil {
			return nil, err
		}
		out[*r.AcceptedVersion] = sg
	}
	return out, nil
}

// MyEdits lists what this person or agent suggested, newest first, with how
// each went: how a routine's next run learns what was taken. A suggestion on
// a page they can no longer read is left out.
func (s *Service) MyEdits(ctx context.Context, actor domain.Actor, limit int32) ([]EditSuggestion, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.store.EditSuggestionsBySuggester(ctx, sqlcgen.EditSuggestionsBySuggesterParams{
		SuggestedBy: &actor.ID, RowLimit: limit,
	})
	if err != nil {
		return nil, fmt.Errorf("list your suggestions: %w", err)
	}
	// Only pages they can still read: a suggestion on one since lost would
	// name it as it is now, its title and address.
	ids := make([]uuid.UUID, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.DocumentID)
	}
	readable, err := s.store.Readable(ctx, actor, ids)
	if err != nil {
		return nil, err
	}
	out := make([]EditSuggestion, 0, len(rows))
	for _, r := range rows {
		if !readable[r.DocumentID] {
			continue
		}
		sg, err := listed(sqlcgen.EditSuggestionsAwaitingDecisionRow(r))
		if err != nil {
			return nil, err
		}
		out = append(out, sg)
	}
	return out, nil
}

// AcceptEdit applies a suggested change to its page as it is now, as one
// revision by whoever accepted, whose summary names the suggester and the
// reason. The decision is claimed first, so two people accepting at once
// apply it once.
func (s *Service) AcceptEdit(ctx context.Context, actor domain.Actor, id uuid.UUID) (EditSuggestion, document.Document, error) {
	sg, doc, err := s.decidableEdit(ctx, actor, id)
	if err != nil {
		return EditSuggestion{}, document.Document{}, err
	}
	if problem := stillApplies(sg, doc); problem != "" {
		return EditSuggestion{}, document.Document{}, domain.Invalid("it no longer applies to %s (v%d): %s", doc.Address, doc.Version, problem)
	}

	if _, err := s.store.DecideEditSuggestion(ctx, sqlcgen.DecideEditSuggestionParams{
		ID: id, Status: EditAccepted, DecidedBy: &actor.ID,
	}); store.IsNotFound(err) {
		return EditSuggestion{}, document.Document{}, domain.Conflict("this suggestion was decided a moment ago")
	} else if err != nil {
		return EditSuggestion{}, document.Document{}, fmt.Errorf("record the decision: %w", err)
	}

	// The version is the acceptor's, made through the suggestion (adr/0033).
	res, err := s.docs.Edit(domain.WithVia(ctx, domain.ViaSuggestion), actor, doc.ID.String(), document.EditInput{
		Edits: sg.Edits, Title: sg.Title, Tags: sg.Tags, ChangeSummary: acceptedSummary(sg),
	})
	if err != nil {
		// Nothing was saved: the suggestion waits again rather than say it
		// was taken.
		if reopenErr := s.store.ReopenEditSuggestion(ctx, id); reopenErr != nil {
			err = errors.Join(err, fmt.Errorf("reopen the suggestion: %w", reopenErr))
		}
		if errors.Is(err, domain.ErrInvalid) {
			return EditSuggestion{}, document.Document{}, domain.Invalid("it no longer applies to %s: %s", doc.Address, err)
		}
		return EditSuggestion{}, document.Document{}, err
	}

	var decided sqlcgen.EditSuggestion
	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		var err error
		version := res.Document.Version
		if decided, err = q.SetEditSuggestionAccepted(ctx, sqlcgen.SetEditSuggestionAcceptedParams{
			ID: id, Version: &version,
		}); err != nil {
			return err
		}
		return tellSuggester(ctx, q, actor, decided, sg)
	})
	if err != nil {
		return EditSuggestion{}, document.Document{}, fmt.Errorf("record the accepted version: %w", err)
	}
	out, err := editView(decided, sg.Document, sg.SuggestedBy)
	if err != nil {
		return EditSuggestion{}, document.Document{}, err
	}
	out.CurrentVersion = res.Document.Version
	return out, res.Document, nil
}

// RejectEdit turns a suggested change down, with a reason the suggester can
// read. The same change suggested again is refused.
func (s *Service) RejectEdit(ctx context.Context, actor domain.Actor, id uuid.UUID, reason string) (EditSuggestion, error) {
	sg, doc, err := s.decidableEdit(ctx, actor, id)
	if err != nil {
		return EditSuggestion{}, err
	}
	reason = strings.TrimSpace(reason)
	if utf8.RuneCountInString(reason) > maxReasonRunes {
		return EditSuggestion{}, domain.Invalid("a reason takes at most %d characters", maxReasonRunes)
	}
	var why *string
	if reason != "" {
		why = &reason
	}
	var decided sqlcgen.EditSuggestion
	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		var err error
		decided, err = q.DecideEditSuggestion(ctx, sqlcgen.DecideEditSuggestionParams{
			ID: id, Status: EditRejected, DecidedBy: &actor.ID, DecisionReason: why,
		})
		if err != nil {
			return err
		}
		return tellSuggester(ctx, q, actor, decided, sg)
	})
	if store.IsNotFound(err) {
		return EditSuggestion{}, domain.Conflict("this suggestion was decided a moment ago")
	}
	if err != nil {
		return EditSuggestion{}, fmt.Errorf("record the decision: %w", err)
	}
	out, err := editView(decided, sg.Document, sg.SuggestedBy)
	if err != nil {
		return EditSuggestion{}, err
	}
	out.CurrentVersion = doc.Version
	return out, nil
}

// WithdrawEdit takes back a suggestion of one's own that still waits.
// Nobody else may: withdrawing is not a decision about it.
func (s *Service) WithdrawEdit(ctx context.Context, actor domain.Actor, id uuid.UUID) (EditSuggestion, error) {
	row, err := s.store.GetEditSuggestion(ctx, id)
	if store.IsNotFound(err) || (err == nil && (row.SuggestedBy == nil || *row.SuggestedBy != actor.ID)) {
		return EditSuggestion{}, domain.DeniedRead("suggestion")
	}
	if err != nil {
		return EditSuggestion{}, fmt.Errorf("load suggestion: %w", err)
	}
	doc, err := s.docs.Get(ctx, actor, row.DocumentID.String())
	if err != nil {
		return EditSuggestion{}, domain.DeniedRead("suggestion")
	}
	decided, err := s.store.DecideEditSuggestion(ctx, sqlcgen.DecideEditSuggestionParams{
		ID: id, Status: EditWithdrawn, DecidedBy: &actor.ID,
	})
	if store.IsNotFound(err) {
		return EditSuggestion{}, domain.Conflict("this suggestion was already %s", row.Status)
	}
	if err != nil {
		return EditSuggestion{}, fmt.Errorf("withdraw it: %w", err)
	}
	out, err := editView(decided, Ref{ID: doc.ID, Address: doc.Address, Title: doc.Title}, self(actor))
	if err != nil {
		return EditSuggestion{}, err
	}
	out.CurrentVersion = doc.Version
	return out, nil
}

// decidableEdit loads a suggestion, with its suggester, and checks the actor
// may decide it: it waits, and they can edit its page. One on a page they
// cannot see does not exist, as far as they are concerned.
func (s *Service) decidableEdit(ctx context.Context, actor domain.Actor, id uuid.UUID) (EditSuggestion, document.Document, error) {
	row, err := s.store.EditSuggestionDetail(ctx, id)
	if store.IsNotFound(err) {
		return EditSuggestion{}, document.Document{}, domain.DeniedRead("suggestion")
	}
	if err != nil {
		return EditSuggestion{}, document.Document{}, fmt.Errorf("load suggestion: %w", err)
	}
	doc, err := s.docs.Get(ctx, actor, row.DocumentID.String())
	if err != nil {
		return EditSuggestion{}, document.Document{}, domain.DeniedRead("suggestion")
	}
	if !doc.Access.CanWrite {
		return EditSuggestion{}, doc, domain.Denied("decide on this suggestion",
			domain.Decision{Reason: domain.Reason("deciding means editing " + doc.Address.String())})
	}
	if row.Status != EditPending {
		return EditSuggestion{}, doc, domain.Conflict("this suggestion was already %s", row.Status)
	}
	sg, err := listed(sqlcgen.EditSuggestionsAwaitingDecisionRow(row))
	if err != nil {
		return EditSuggestion{}, doc, err
	}
	sg.Document = Ref{ID: doc.ID, Address: doc.Address, Title: doc.Title}
	sg.CurrentVersion = doc.Version
	return sg, doc, nil
}

// tellSuggester raises a notification for the person who suggested a change,
// once it is decided. An agent reads how its suggestions went with
// list_suggestions instead, and nobody is told of their own decision.
func tellSuggester(ctx context.Context, q *sqlcgen.Queries, actor domain.Actor, row sqlcgen.EditSuggestion, sg EditSuggestion) error {
	if row.SuggestedBy == nil || *row.SuggestedBy == actor.ID || sg.SuggestedBy.Agent != "" {
		return nil
	}
	payload := map[string]any{
		"suggestion_id": row.ID.String(),
		"status":        row.Status,
		"document": map[string]any{
			"id": sg.Document.ID.String(), "address": sg.Document.Address.String(), "title": sg.Document.Title,
		},
		"decided_by_name": actor.Name,
		"reason":          row.Reason,
	}
	if row.DecisionReason != nil {
		payload["decision_reason"] = *row.DecisionReason
	}
	if row.AcceptedVersion != nil {
		payload["version"] = *row.AcceptedVersion
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = q.CreateNotification(ctx, sqlcgen.CreateNotificationParams{
		ID: domain.NewID(), RecipientID: *row.SuggestedBy, Type: NotifyEditDecided,
		SubjectType: "edit_suggestion", SubjectID: &row.ID, Payload: raw,
	})
	return err
}

// stillApplies says why a suggestion's edits no longer apply to the page as
// it is, or "" when they do.
func stillApplies(sg EditSuggestion, doc document.Document) string {
	if len(sg.Edits) == 0 {
		return ""
	}
	if _, _, err := markdown.ApplyEdits(doc.Content, sg.Edits); err != nil {
		return err.Error()
	}
	return ""
}

// Who names who suggested it, and the automation when a script did
// (docs/adr/0035): "Dana (automation campaign-numbers)".
func (sg EditSuggestion) Who() string {
	if a := domain.AutomationOf(sg.Via); a != "" {
		return sg.SuggestedBy.String() + " (automation " + a + ")"
	}
	return sg.SuggestedBy.String()
}

// acceptedSummary is the history line of an accepted change: who suggested
// it, and why.
func acceptedSummary(sg EditSuggestion) string {
	reason := strings.Join(strings.Fields(sg.Reason), " ")
	if r := []rune(reason); len(r) > summaryReasonRunes {
		reason = string(r[:summaryReasonRunes]) + "…"
	}
	return fmt.Sprintf("Suggested by %s: %s", sg.Who(), reason)
}

// listed turns a listing row into a suggestion.
func listed(r sqlcgen.EditSuggestionsAwaitingDecisionRow) (EditSuggestion, error) {
	row := sqlcgen.EditSuggestion{
		ID: r.ID, DocumentID: r.DocumentID, BaseVersion: r.BaseVersion, Edits: r.Edits,
		Title: r.Title, Tags: r.Tags, Reason: r.Reason, Diff: r.Diff, EditsHash: r.EditsHash,
		SuggestedBy: r.SuggestedBy, Status: r.Status, DecidedBy: r.DecidedBy, DecidedAt: r.DecidedAt,
		DecisionReason: r.DecisionReason, AcceptedVersion: r.AcceptedVersion, CreatedAt: r.CreatedAt,
		Via: r.Via,
	}
	sg, err := editView(row,
		Ref{ID: r.DocumentID, Title: r.DocumentTitle, Address: domain.Address{
			Space: domain.Space(r.DocumentSpace), Path: r.DocumentPath, Slug: r.DocumentSlug}},
		Suggester{ID: r.SuggestedBy, Name: r.SuggesterName, Email: r.SuggesterEmail, Agent: r.SuggesterAgent})
	if err != nil {
		return EditSuggestion{}, err
	}
	sg.CurrentVersion = r.DocumentVersion
	return sg, nil
}

func editView(row sqlcgen.EditSuggestion, doc Ref, by Suggester) (EditSuggestion, error) {
	var edits []markdown.Edit
	if err := json.Unmarshal(row.Edits, &edits); err != nil {
		return EditSuggestion{}, fmt.Errorf("read suggestion %s: %w", row.ID, err)
	}
	out := EditSuggestion{
		ID: row.ID, Document: doc, BaseVersion: row.BaseVersion, Edits: edits, Title: row.Title,
		Reason: row.Reason, Diff: row.Diff, SuggestedBy: by, Status: row.Status,
		DecidedBy: row.DecidedBy, DecidedAt: row.DecidedAt,
		AcceptedVersion: row.AcceptedVersion, CreatedAt: row.CreatedAt,
	}
	if row.Via != nil {
		out.Via = *row.Via
	}
	if row.Tags != nil {
		tags := row.Tags
		out.Tags = &tags
	}
	if row.DecisionReason != nil {
		out.DecisionReason = *row.DecisionReason
	}
	return out, nil
}

// changeHash identifies a change to a page: the same edits, title and tags
// are the same suggestion, whoever makes it and however it is worded.
func changeHash(in SuggestEditInput) ([]byte, error) {
	raw, err := json.Marshal(struct {
		Edits []markdown.Edit `json:"edits"`
		Title *string         `json:"title"`
		Tags  *[]string       `json:"tags"`
	}{nonNilEdits(in.Edits), in.Title, in.Tags})
	if err != nil {
		return nil, fmt.Errorf("hash the change: %w", err)
	}
	sum := sha256.Sum256(raw)
	return sum[:], nil
}

func nonNilEdits(edits []markdown.Edit) []markdown.Edit {
	if edits == nil {
		return []markdown.Edit{}
	}
	return edits
}

func sameTags(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	seen := make(map[string]bool, len(a))
	for _, t := range a {
		seen[t] = true
	}
	for _, t := range b {
		if !seen[t] {
			return false
		}
	}
	return true
}

// self is the actor as the suggester of what they just did. An agent's slug
// is not on its actor; it is read with the suggestion when one is listed.
func self(actor domain.Actor) Suggester {
	return Suggester{ID: &actor.ID, Name: actor.Name, Email: actor.Email}
}
