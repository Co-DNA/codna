package question

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/outbox"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// AnswerInput is a person's answer.
type AnswerInput struct {
	// Answer is the label of one of the question's answers.
	Answer  string
	Comment string
	// Draft is the draft as the person left it, for an answer that carries
	// changes. Nil keeps the draft as it was asked.
	Draft *string
}

// Answer records a person's answer: once, by someone the question reached,
// signed in to CoDNA's web pages. An AI tool can tell its person a question
// waits, but never answers for them: the point of asking a person is that
// the person decides. From a group, the first answer counts.
func (s *Service) Answer(ctx context.Context, actor domain.Actor, id uuid.UUID, in AnswerInput) (Question, error) {
	if actor.Via != domain.AuthSession {
		return Question{}, domain.Denied("answer a question", domain.Decision{Reason: domain.Reason(
			"a question is answered by the person, in CoDNA's web pages, never through their tools")})
	}
	row, err := s.store.QuestionDetail(ctx, id)
	if store.IsNotFound(err) {
		return Question{}, domain.DeniedRead("question")
	}
	if err != nil {
		return Question{}, fmt.Errorf("load question: %w", err)
	}
	recipient, err := s.store.IsQuestionRecipient(ctx, sqlcgen.IsQuestionRecipientParams{QuestionID: id, UserID: actor.ID})
	if err != nil {
		return Question{}, fmt.Errorf("load question: %w", err)
	}
	if !recipient {
		if asksFor(actor, row) {
			return Question{}, domain.Denied("answer this question", domain.Decision{Reason: domain.Reason("it was not put to you")})
		}
		return Question{}, domain.DeniedRead("question")
	}
	if row.Status != Waiting {
		return Question{}, domain.Conflict("%s", s.ended(row))
	}
	if row.DueAt != nil && !row.DueAt.After(s.now()) {
		return Question{}, domain.Conflict("it was due at %s, and is no longer answered", row.DueAt.UTC().Format(time.RFC3339))
	}

	var options []Option
	if err := json.Unmarshal(row.Answers, &options); err != nil {
		return Question{}, fmt.Errorf("read question %s: %w", id, err)
	}
	opt, ok := pick(options, in.Answer)
	if !ok {
		labels := make([]string, 0, len(options))
		for _, o := range options {
			labels = append(labels, fmt.Sprintf("%q", o.Label))
		}
		return Question{}, domain.Invalid("the answer is one of %s", strings.Join(labels, ", "))
	}
	comment := strings.TrimSpace(in.Comment)
	if opt.Comment && comment == "" {
		return Question{}, domain.Invalid("%q needs a comment: say why", opt.Label)
	}
	if utf8.RuneCountInString(comment) > MaxCommentRunes {
		return Question{}, domain.Invalid("a comment is at most %d characters", MaxCommentRunes)
	}
	var draft *string
	switch {
	case opt.Changes && in.Draft != nil:
		if len(*in.Draft) > MaxTextBytes {
			return Question{}, domain.Invalid("the draft is %d KB; a draft is at most %d KB", len(*in.Draft)>>10, MaxTextBytes>>10)
		}
		d := *in.Draft
		draft = &d
	case opt.Changes:
		draft = row.Draft
	case in.Draft != nil && (row.Draft == nil || *in.Draft != *row.Draft):
		return Question{}, domain.Invalid("%q does not carry changes to the draft", opt.Label)
	}
	var why *string
	if comment != "" {
		why = &comment
	}

	err = s.store.InTx(ctx, func(ctx context.Context) error {
		ended, err := s.store.AnswerQuestion(ctx, sqlcgen.AnswerQuestionParams{
			ID: id, Answer: &opt.Label, Comment: why, AnswerDraft: draft, EndedBy: &actor.ID,
		})
		if err != nil {
			return err
		}
		return s.afterEnd(ctx, s.store.Queries, ended, &actor)
	})
	if store.IsNotFound(err) {
		// Answered, withdrawn or expired a moment ago.
		if now, err := s.store.QuestionDetail(ctx, id); err == nil {
			return Question{}, domain.Conflict("%s", s.ended(now))
		}
		return Question{}, domain.Conflict("this question ended a moment ago")
	}
	if err != nil {
		return Question{}, fmt.Errorf("record the answer: %w", err)
	}
	return s.Get(ctx, actor, id)
}

// pick finds the answer a person chose, by its label.
func pick(options []Option, label string) (Option, bool) {
	label = strings.Join(strings.Fields(label), " ")
	for _, o := range options {
		if o.Label == label {
			return o, true
		}
	}
	for _, o := range options {
		if strings.EqualFold(o.Label, label) {
			return o, true
		}
	}
	return Option{}, false
}

// ended says how a question that no longer waits ended.
func (s *Service) ended(row sqlcgen.QuestionDetailRow) string {
	by := Person{ID: row.EndedBy, Name: row.EndedByName, Email: row.EndedByEmail}
	at := ""
	if row.EndedAt != nil {
		at = " at " + row.EndedAt.UTC().Format(time.RFC3339)
	}
	switch row.Status {
	case Answered:
		answer := ""
		if row.Answer != nil {
			answer = *row.Answer
		}
		return fmt.Sprintf("this question was already answered %q by %s%s", answer, by, at)
	case Withdrawn:
		return "this question was withdrawn" + at
	case Expired:
		return "this question expired" + at
	}
	return "this question no longer waits"
}

// Withdraw takes back a question that still waits. Its asker may, and the
// owner of the automation whose script asked; nobody else.
func (s *Service) Withdraw(ctx context.Context, actor domain.Actor, id uuid.UUID) (Question, error) {
	row, err := s.store.QuestionDetail(ctx, id)
	if store.IsNotFound(err) {
		return Question{}, domain.DeniedRead("question")
	}
	if err != nil {
		return Question{}, fmt.Errorf("load question: %w", err)
	}
	asker := (row.AskedBy != nil && *row.AskedBy == actor.ID) ||
		(row.AutomationOwner != nil && *row.AutomationOwner == actor.ID)
	if !asker {
		if _, err := s.Get(ctx, actor, id); err != nil {
			return Question{}, err
		}
		return Question{}, domain.Denied("withdraw this question", domain.Decision{Reason: domain.Reason("only whoever asked it may")})
	}
	if _, err := s.store.WithdrawQuestion(ctx, sqlcgen.WithdrawQuestionParams{ID: id, EndedBy: &actor.ID}); store.IsNotFound(err) {
		return Question{}, domain.Conflict("%s", s.ended(row))
	} else if err != nil {
		return Question{}, fmt.Errorf("withdraw the question: %w", err)
	}
	return s.Get(ctx, actor, id)
}

// afterEnd hands an answered or expired question back, in the transaction
// that ended it: an asking script's next step is an event its consumer runs,
// and a person who asked is told. An agent's answer is posted to the
// connection set on it, if one is (agent.go); else it reads it over MCP.
// Nobody is told of their own answer.
func (s *Service) afterEnd(ctx context.Context, q *sqlcgen.Queries, row sqlcgen.Question, by *domain.Actor) error {
	if row.AutomationID != nil {
		// A person's answer is new input, as a change a person makes is: the
		// step stands at depth 0, and its chain is bounded by its steps.
		payload, err := json.Marshal(map[string]any{"status": row.Status, outbox.ChainDepthKey: 0})
		if err != nil {
			return err
		}
		_, err = q.AppendEvent(ctx, sqlcgen.AppendEventParams{
			ID: domain.NewID(), EventType: EventAnswered, SubjectType: "question", SubjectID: &row.ID, Payload: payload,
		})
		return err
	}
	if row.AskedBy == nil || (by != nil && by.ID == *row.AskedBy) {
		return nil
	}
	asker, err := q.GetUser(ctx, *row.AskedBy)
	if err != nil {
		return nil
	}
	if asker.Kind == string(domain.KindAgent) {
		return s.postToAgent(ctx, q, row, asker.ID)
	}
	if asker.Kind != string(domain.KindPerson) {
		return nil
	}
	payload := map[string]any{
		"question_id": row.ID.String(),
		"status":      row.Status,
		"text":        excerpt(row.Body),
	}
	if row.Answer != nil {
		payload["answer"] = *row.Answer
	}
	if row.Comment != nil {
		payload["comment"] = *row.Comment
	}
	if by != nil {
		payload["answered_by_name"] = by.Name
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = q.CreateNotification(ctx, sqlcgen.CreateNotificationParams{
		ID: domain.NewID(), RecipientID: asker.ID, Type: NotifyEnded,
		SubjectType: "question", SubjectID: &row.ID, Payload: raw,
	})
	return err
}

// excerpt is the start of a question's text, for a notification.
func excerpt(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if r := []rune(text); len(r) > 200 {
		return string(r[:200]) + "…"
	}
	return text
}

/* ------------------------------------------------------------- sweeping -- */

// Sweep expires the questions whose time ran out, handing each back as an
// answer would be, and reminds the people who can answer the ones coming
// due. Each is claimed first, so several processes sweep at once without
// doing anything twice. It returns how many it expired and reminded.
func (s *Service) Sweep(ctx context.Context) (expired, reminded int, err error) {
	for expired < 100 {
		if ctx.Err() != nil {
			return expired, reminded, ctx.Err()
		}
		var found bool
		err := s.store.InTx(ctx, func(ctx context.Context) error {
			row, err := s.store.ExpireDueQuestion(ctx)
			if store.IsNotFound(err) {
				return nil
			}
			if err != nil {
				return err
			}
			found = true
			return s.afterEnd(ctx, s.store.Queries, row, nil)
		})
		if err != nil {
			return expired, reminded, fmt.Errorf("expire a question: %w", err)
		}
		if !found {
			break
		}
		expired++
	}
	for reminded < 100 {
		if ctx.Err() != nil {
			return expired, reminded, ctx.Err()
		}
		var found bool
		err := s.store.InTx(ctx, func(ctx context.Context) error {
			row, err := s.store.ClaimQuestionReminder(ctx)
			if store.IsNotFound(err) {
				return nil
			}
			if err != nil {
				return err
			}
			found = true
			return s.remind(ctx, row)
		})
		if err != nil {
			return expired, reminded, fmt.Errorf("remind of a question: %w", err)
		}
		if !found {
			break
		}
		reminded++
	}
	return expired, reminded, nil
}

// remind tells each person a question waits on that it is coming due.
func (s *Service) remind(ctx context.Context, row sqlcgen.Question) error {
	people, err := s.store.QuestionRecipientIDs(ctx, row.ID)
	if err != nil {
		return err
	}
	payload := map[string]any{"question_id": row.ID.String(), "text": excerpt(row.Body)}
	if row.DueAt != nil {
		payload["due_at"] = row.DueAt.UTC().Format(time.RFC3339)
	}
	if row.AskedBy != nil {
		if u, err := s.store.GetUser(ctx, *row.AskedBy); err == nil {
			payload["asked_by_name"] = u.Name
		}
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	for _, id := range people {
		if _, err := s.store.CreateNotification(ctx, sqlcgen.CreateNotificationParams{
			ID: domain.NewID(), RecipientID: id, Type: NotifyReminder,
			SubjectType: "question", SubjectID: &row.ID, Payload: raw,
		}); err != nil {
			return err
		}
	}
	// In the sweeper's transaction, with the claim: reminded once, heard once.
	return appendQuestionEvent(ctx, s.store, EventReminder, row.ID, map[string]any{})
}

// RunSweeper sweeps every tick until ctx ends.
func (s *Service) RunSweeper(ctx context.Context, tick time.Duration, log *slog.Logger) error {
	if log == nil {
		log = slog.Default()
	}
	if tick <= 0 {
		tick = 30 * time.Second
	}
	ticker := time.NewTicker(tick)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			expired, reminded, err := s.Sweep(ctx)
			if err != nil && ctx.Err() == nil {
				log.Error("question sweep failed", "error", err)
			}
			if expired > 0 || reminded > 0 {
				log.Info("questions swept", "expired", expired, "reminded", reminded)
			}
		}
	}
}

/* ------------------------------------------------------- people leaving -- */

// Leaving takes someone who is leaving off what waits: what they asked is
// withdrawn, they are taken off what waits on them, and a question nobody
// is left to answer comes due now, so the sweep expires it and its asker
// hears so. Run in the transaction that deactivates them.
func Leaving(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID) error {
	if err := q.WithdrawQuestionsAskedBy(ctx, &id); err != nil {
		return fmt.Errorf("withdraw their questions: %w", err)
	}
	if err := q.RemoveWaitingQuestionRecipient(ctx, id); err != nil {
		return fmt.Errorf("take them off questions: %w", err)
	}
	if err := q.DueQuestionsWithNobodyLeft(ctx); err != nil {
		return fmt.Errorf("end questions nobody can answer: %w", err)
	}
	return nil
}
