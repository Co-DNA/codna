// Package question is where work stops for a person's decision
// (docs/adr/0045). An agent, a script or a person's AI tool puts a question
// to people or groups, with the answers they may give. One of them answers it
// once, in CoDNA's web pages, and the answer goes back to whoever asked,
// unchanged. CoDNA records the answer and carries out nothing: the asker
// acts on it.
//
// What a question is about -- an approval, a review, an amount -- is in its
// text and data, where CoDNA does not look. What CoDNA knows is only what it
// must enforce: who may answer, that it is answered once, that the answer
// never changes, and that it is tied to exactly what was shown.
package question

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/connection"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/outbox"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// The states of a question.
const (
	Waiting   = "waiting"
	Answered  = "answered"
	Expired   = "expired"
	Withdrawn = "withdrawn"
)

// EventAnswered is the event an asking script's next step runs on
// (docs/adr/0030): the same automation, given the answer. It is raised when
// the question is answered or expires.
const EventAnswered = "question.answered"

// EventPut and EventReminder are triggers automations subscribe to: a
// question was put, or is a day from due. Each starts the automations whose
// owner may see the question (its asker's side, or someone it waits on), so
// a notice can go out through whatever channel the instance uses, worded as
// its owner likes. CoDNA itself sends nothing outside.
const (
	EventPut      = "question.put"
	EventReminder = "question.reminder"
)

// Notifications: a person who asked is told when their question ends, and
// the people who can answer are reminded once before it is due.
const (
	NotifyEnded    = "question.ended"
	NotifyReminder = "question.reminder"
)

// Limits. Anyone can put text in front of a colleague, and an inbox that
// fills up gets ignored.
const (
	MaxWaiting      = 200
	MaxWaitingTo    = 20
	MaxTo           = 20
	MaxNot          = 50
	MaxAnswers      = 6
	MaxLabelRunes   = 40
	MaxTextBytes    = 64 << 10
	MaxDataBytes    = 16 << 10
	MaxCommentRunes = 4000
	MinDue          = time.Hour
	MaxDue          = 30 * 24 * time.Hour
)

// Service puts questions, answers them and hands answers back.
type Service struct {
	store *store.Store
	now   func() time.Time
	// conns posts an agent's answers (agent.go); nil, an agent reads them
	// over MCP.
	conns     *connection.Service
	publicURL string
}

func New(st *store.Store) *Service {
	return &Service{store: st, now: func() time.Time { return time.Now().UTC() }}
}

// WithClock makes the service tell the time by f, for tests.
func (s *Service) WithClock(f func() time.Time) *Service {
	s.now = f
	return s
}

// Option is one answer a person may give.
type Option struct {
	Label string `json:"label"`
	// Comment means this answer needs a comment. A comment is always
	// possible.
	Comment bool `json:"comment,omitempty"`
	// Changes means this answer carries the draft as the person left it.
	Changes bool `json:"changes,omitempty"`
}

// Input is a question to put.
type Input struct {
	// To is people by email and named groups as group:slug.
	To   []string
	Text string
	// Draft is the thing being approved, such as a letter. Optional.
	Draft   *string
	Answers []Option
	// Not is people who may not answer, by email, even if a group includes
	// them.
	Not  []string
	Due  *time.Time
	Data json.RawMessage
}

// Step is an asking script's next step (docs/adr/0030): its automation,
// what it is handed back, and which step of its chain it will be.
type Step struct {
	Automation uuid.UUID
	Then       json.RawMessage
	Step       int
}

// Person is someone as a question names them.
type Person struct {
	ID    *uuid.UUID
	Name  string
	Email string
	// Agent is the agent's slug, when an agent asked.
	Agent string
}

func (p Person) String() string {
	switch {
	case p.Agent != "":
		return "agent:" + p.Agent
	case p.Name != "":
		return p.Name
	case p.Email != "":
		return p.Email
	case p.ID == nil:
		return "nobody"
	default:
		return "someone no longer here"
	}
}

// Answer is the one answer a question got.
type Answer struct {
	Label   string
	By      Person
	At      time.Time
	Comment string
	// Draft is the draft as the person left it, when their answer carries
	// changes; Changed says whether they changed it.
	Draft   *string
	Changed bool
}

// Question is a question as someone who may see it sees it.
type Question struct {
	ID      uuid.UUID
	AskedBy Person
	// Automation is the automation whose script asked, by name.
	Automation   string
	AutomationID *uuid.UUID
	To           []string
	Text         string
	Draft        *string
	Answers      []Option
	Shown        string
	Due          *time.Time
	// Data is the asker's own context, shown only to the asker's side.
	Data      json.RawMessage
	Status    string
	Answer    *Answer
	EndedBy   Person
	EndedAt   *time.Time
	CreatedAt time.Time
	// Mine says the viewer asked it, or answers for whoever did.
	Mine bool
	// MayAnswer says the viewer may answer it now.
	MayAnswer bool
	// Via is what it was asked through (docs/adr/0033).
	Via string
}

// Who names the asker, and the automation when a script asked:
// "Dana (automation refunds)".
func (q Question) Who() string {
	if q.Automation != "" {
		return q.AskedBy.String() + " (automation " + q.Automation + ")"
	}
	return q.AskedBy.String()
}

// Reply is what goes back to the asker (docs/adr/0045): the answer, who gave
// it and when, the draft as they left it, the hash of what was shown, and the
// asker's own data.
type Reply struct {
	Question string          `json:"question"`
	Status   string          `json:"status"`
	Answer   string          `json:"answer,omitempty"`
	By       *ReplyPerson    `json:"by,omitempty"`
	At       string          `json:"at,omitempty"`
	Comment  string          `json:"comment,omitempty"`
	Draft    *string         `json:"draft,omitempty"`
	Changed  bool            `json:"changed"`
	Shown    string          `json:"shown"`
	Data     json.RawMessage `json:"data,omitempty"`
}

// ReplyPerson is who answered.
type ReplyPerson struct {
	Email string `json:"email"`
	Name  string `json:"name"`
}

// Reply is the question's answer as its asker is handed it.
func (q Question) Reply() Reply {
	r := Reply{Question: q.ID.String(), Status: q.Status, Shown: q.Shown, Data: q.Data}
	if q.EndedAt != nil {
		r.At = q.EndedAt.UTC().Format(time.RFC3339)
	}
	if a := q.Answer; a != nil {
		r.Answer, r.Comment, r.Draft, r.Changed = a.Label, a.Comment, a.Draft, a.Changed
		r.By = &ReplyPerson{Email: a.By.Email, Name: a.By.Name}
		r.At = a.At.UTC().Format(time.RFC3339)
	}
	return r
}

/* ------------------------------------------------------------ putting -- */

// prepared is a question checked and resolved, ready to be put.
type prepared struct {
	to         []string
	recipients []uuid.UUID
	excluded   []uuid.UUID
	text       string
	draft      *string
	answers    []Option
	due        *time.Time
	remind     *time.Time
	data       json.RawMessage
	shown      string
}

// Check says whether actor may put this question, without putting it: how a
// script's question is refused before its run's actions are applied.
func (s *Service) Check(ctx context.Context, actor domain.Actor, in Input) error {
	if err := mayAsk(actor); err != nil {
		return err
	}
	p, err := s.prepare(ctx, in)
	if err != nil {
		return err
	}
	return s.withinLimits(ctx, actor, p)
}

// Put puts a question to people. A script's question names its step, which
// its answer runs.
func (s *Service) Put(ctx context.Context, actor domain.Actor, in Input, step *Step) (Question, error) {
	if err := mayAsk(actor); err != nil {
		return Question{}, err
	}
	p, err := s.prepare(ctx, in)
	if err != nil {
		return Question{}, err
	}
	if err := s.withinLimits(ctx, actor, p); err != nil {
		return Question{}, err
	}
	putTo, err := json.Marshal(p.to)
	if err != nil {
		return Question{}, fmt.Errorf("encode whom it is put to: %w", err)
	}
	answers, err := json.Marshal(p.answers)
	if err != nil {
		return Question{}, fmt.Errorf("encode its answers: %w", err)
	}
	params := sqlcgen.CreateQuestionParams{
		ID: domain.NewID(), AskedBy: &actor.ID, Via: domain.ViaPtr(ctx, actor),
		PutTo: putTo, Excluded: p.excluded, Body: p.text, Draft: p.draft, Answers: answers,
		Shown: p.shown, DueAt: p.due, RemindAt: p.remind, Data: p.data,
	}
	if step != nil {
		params.AutomationID = &step.Automation
		if then := trimmedJSON(step.Then); then != nil {
			params.ThenValue = then
		}
		n := int32(step.Step)
		params.ThenStep = &n
	}
	var row sqlcgen.Question
	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		var err error
		if row, err = q.CreateQuestion(ctx, params); err != nil {
			return err
		}
		if err := q.AddQuestionRecipients(ctx, sqlcgen.AddQuestionRecipientsParams{QuestionID: row.ID, UserIds: p.recipients}); err != nil {
			return err
		}
		// A script's question is as deep as the run that put it, so an
		// automation on question.put that asks again stops at the limit.
		return appendQuestionEvent(ctx, q, EventPut, row.ID, outbox.StampChainDepth(ctx, map[string]any{}))
	})
	if err != nil {
		return Question{}, fmt.Errorf("put the question: %w", err)
	}
	return s.Get(ctx, actor, row.ID)
}

// eventAppender is a transaction's queries, or the store inside one.
type eventAppender interface {
	AppendEvent(context.Context, sqlcgen.AppendEventParams) (sqlcgen.Event, error)
}

// appendQuestionEvent raises a question's event, for the automations on it.
func appendQuestionEvent(ctx context.Context, q eventAppender, kind string, id uuid.UUID, payload map[string]any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = q.AppendEvent(ctx, sqlcgen.AppendEventParams{
		ID: domain.NewID(), EventType: kind, SubjectType: "question", SubjectID: &id, Payload: raw,
	})
	return err
}

// WaitingOn is everyone a question waits on who is still here, by name and
// email: whom a notice goes to. It does not check who may see the question;
// its caller has.
func (s *Service) WaitingOn(ctx context.Context, id uuid.UUID) ([]Person, error) {
	ids, err := s.store.QuestionRecipientIDs(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("load whom it waits on: %w", err)
	}
	people := make([]Person, 0, len(ids))
	for _, uid := range ids {
		u, err := s.store.GetUser(ctx, uid)
		if store.IsNotFound(err) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("load whom it waits on: %w", err)
		}
		if !u.IsActive {
			continue
		}
		uid := uid
		people = append(people, Person{ID: &uid, Name: u.Name, Email: u.Email})
	}
	return people, nil
}

// mayAsk refuses management, which reaches no content, and anyone viewing
// as an agent, which is read only.
func mayAsk(actor domain.Actor) error {
	if actor.IsManagement() {
		return domain.Denied("put a question", domain.Decision{Reason: domain.Reason("management reaches no content, and asks nobody anything")})
	}
	if actor.ViewedBy != uuid.Nil {
		return domain.Denied("put a question", domain.Decision{Reason: domain.Reason("viewing as an agent is read only")})
	}
	return nil
}

// prepare checks a question and resolves whom it reaches.
func (s *Service) prepare(ctx context.Context, in Input) (prepared, error) {
	var p prepared
	p.text = strings.TrimSpace(in.Text)
	if p.text == "" {
		return p, domain.Invalid("a question needs its text: what is being decided")
	}
	if len(p.text) > MaxTextBytes {
		return p, domain.Invalid("its text is %d KB; a question's text is at most %d KB", len(p.text)>>10, MaxTextBytes>>10)
	}
	if in.Draft != nil && strings.TrimSpace(*in.Draft) != "" {
		if len(*in.Draft) > MaxTextBytes {
			return p, domain.Invalid("its draft is %d KB; a draft is at most %d KB", len(*in.Draft)>>10, MaxTextBytes>>10)
		}
		draft := *in.Draft
		p.draft = &draft
	}

	answers, err := checkAnswers(in.Answers, p.draft != nil)
	if err != nil {
		return p, err
	}
	p.answers = answers

	now := s.now()
	if in.Due != nil {
		due := in.Due.UTC()
		switch {
		case due.Before(now.Add(MinDue)):
			return p, domain.Invalid("a question is due at least an hour ahead")
		case due.After(now.Add(MaxDue)):
			return p, domain.Invalid("a question is due at most 30 days ahead")
		}
		p.due = &due
		remind := reminderFor(now, due)
		p.remind = &remind
	}

	if data := trimmedJSON(in.Data); data != nil {
		if len(data) > MaxDataBytes {
			return p, domain.Invalid("its data is %d KB; a question carries at most %d KB", len(data)>>10, MaxDataBytes>>10)
		}
		if !json.Valid(data) {
			return p, domain.Invalid("its data is not JSON")
		}
		p.data = data
	}

	if len(in.To) == 0 {
		return p, domain.Invalid("say whom it is for: people by email, or a group as group:slug")
	}
	if len(in.To) > MaxTo {
		return p, domain.Invalid("a question is put to at most %d people and groups", MaxTo)
	}
	if len(in.Not) > MaxNot {
		return p, domain.Invalid("a question names at most %d people who may not answer", MaxNot)
	}
	excluded := map[uuid.UUID]bool{}
	for _, ref := range in.Not {
		// An address that is nobody's excludes nobody: refusing it would
		// tell the asker which addresses are accounts.
		u, err := s.person(ctx, ref, false)
		if errors.Is(err, errNoPerson) {
			continue
		}
		if err != nil {
			return p, err
		}
		if !excluded[u.ID] {
			excluded[u.ID] = true
			p.excluded = append(p.excluded, u.ID)
		}
	}
	reached := map[uuid.UUID]bool{}
	for _, raw := range in.To {
		ref, members, err := s.reach(ctx, raw)
		if err != nil {
			return p, err
		}
		if !slices.Contains(p.to, ref) {
			p.to = append(p.to, ref)
		}
		for _, id := range members {
			if !excluded[id] && !reached[id] {
				reached[id] = true
				p.recipients = append(p.recipients, id)
			}
		}
	}
	if len(p.recipients) == 0 {
		return p, domain.Invalid("nobody is left to answer it: everyone it reaches may not answer")
	}
	if p.excluded == nil {
		p.excluded = []uuid.UUID{}
	}
	p.shown = shownHash(p.text, p.draft, p.answers)
	return p, nil
}

// checkAnswers checks the answers a question offers.
func checkAnswers(given []Option, hasDraft bool) ([]Option, error) {
	if len(given) == 0 {
		return nil, domain.Invalid("give the answers people may choose, such as \"Approve\" and \"Reject\"")
	}
	if len(given) > MaxAnswers {
		return nil, domain.Invalid("a question offers at most %d answers", MaxAnswers)
	}
	out := make([]Option, 0, len(given))
	seen := map[string]bool{}
	for _, o := range given {
		label := strings.Join(strings.Fields(o.Label), " ")
		if label == "" {
			return nil, domain.Invalid("every answer needs a label")
		}
		if utf8.RuneCountInString(label) > MaxLabelRunes {
			return nil, domain.Invalid("an answer's label is at most %d characters: %q", MaxLabelRunes, label)
		}
		if seen[strings.ToLower(label)] {
			return nil, domain.Invalid("two answers are both %q", label)
		}
		seen[strings.ToLower(label)] = true
		if o.Changes && !hasDraft {
			return nil, domain.Invalid("%q carries changes to the draft, but the question has no draft", label)
		}
		out = append(out, Option{Label: label, Comment: o.Comment, Changes: o.Changes})
	}
	return out, nil
}

// reminderFor is when the people who can answer are reminded: a day before
// it is due, or halfway for a question due within two days.
func reminderFor(now, due time.Time) time.Time {
	left := due.Sub(now)
	if left >= 48*time.Hour {
		return due.Add(-24 * time.Hour)
	}
	return now.Add(left / 2)
}

// reach resolves one entry of To: a person by email, or a named group's
// active members. Never Everyone, and never an agent: agents don't answer.
func (s *Service) reach(ctx context.Context, raw string) (string, []uuid.UUID, error) {
	ref := strings.TrimSpace(raw)
	lower := strings.ToLower(ref)
	switch {
	case ref == "":
		return "", nil, domain.Invalid("an empty name in whom it is for")
	case lower == "everyone" || lower == "group:everyone":
		return "", nil, domain.Invalid("a question is not put to everyone: name the people, or a group")
	case strings.HasPrefix(lower, "agent:"):
		return "", nil, domain.Invalid("%s is an agent, and agents don't answer questions: put it to people", ref)
	case strings.HasPrefix(lower, "group:"):
		slug := strings.TrimSpace(strings.TrimPrefix(lower, "group:"))
		g, err := s.store.GetGroupBySlug(ctx, slug)
		if store.IsNotFound(err) {
			return "", nil, domain.Invalid("no group %q", slug)
		}
		if err != nil {
			return "", nil, fmt.Errorf("find group %s: %w", slug, err)
		}
		if g.ID == domain.EveryoneGroupID {
			return "", nil, domain.Invalid("a question is not put to everyone: name the people, or a group")
		}
		members, err := s.store.GroupMembers(ctx, g.ID)
		if err != nil {
			return "", nil, fmt.Errorf("list group:%s: %w", g.Slug, err)
		}
		var ids []uuid.UUID
		for _, m := range members {
			if m.IsActive {
				ids = append(ids, m.ID)
			}
		}
		if len(ids) == 0 {
			return "", nil, domain.Invalid("group:%s has nobody in it who could answer", g.Slug)
		}
		return "group:" + g.Slug, ids, nil
	case strings.Contains(ref, "@"):
		u, err := s.person(ctx, ref, true)
		if err != nil {
			return "", nil, err
		}
		return strings.ToLower(u.Email), []uuid.UUID{u.ID}, nil
	}
	return "", nil, domain.Invalid("%q is neither a person's email nor a group as group:slug", ref)
}

// person finds a person by email: one who is active, when they are to
// answer.
func (s *Service) person(ctx context.Context, ref string, active bool) (sqlcgen.User, error) {
	email := strings.TrimSpace(ref)
	if !strings.Contains(email, "@") {
		return sqlcgen.User{}, domain.Invalid("%q is not a person's email", ref)
	}
	u, err := s.store.GetUserByEmail(ctx, email)
	if err != nil && !store.IsNotFound(err) {
		return sqlcgen.User{}, fmt.Errorf("find %s: %w", email, err)
	}
	// Nobody's address and a switched-off account's are refused alike: which
	// it is, is not the asker's to learn.
	if err != nil || (active && !u.IsActive) {
		return sqlcgen.User{}, noPerson{domain.Invalid("%s is not someone here who could answer", email)}
	}
	return u, nil
}

// errNoPerson is an address that reaches nobody who could answer; noPerson
// is that, refused as invalid.
var errNoPerson = errors.New("no one to answer")

type noPerson struct{ error }

func (e noPerson) Unwrap() error      { return e.error }
func (noPerson) Is(target error) bool { return target == errNoPerson }

// withinLimits refuses a question its asker has too many waiting for: in
// all, or to one of the people and groups it is put to.
func (s *Service) withinLimits(ctx context.Context, actor domain.Actor, p prepared) error {
	n, err := s.store.WaitingQuestionCount(ctx, &actor.ID)
	if err != nil {
		return fmt.Errorf("count waiting questions: %w", err)
	}
	if n >= MaxWaiting {
		return domain.Conflict("%d of your questions already wait, the most there can be: wait for answers, or withdraw some", n)
	}
	for _, ref := range p.to {
		n, err := s.store.WaitingQuestionCountTo(ctx, sqlcgen.WaitingQuestionCountToParams{AskedBy: &actor.ID, Target: ref})
		if err != nil {
			return fmt.Errorf("count waiting questions: %w", err)
		}
		if n >= MaxWaitingTo {
			return domain.Conflict("%d of your questions already wait on %s, the most there can be: wait for answers, or withdraw one", n, ref)
		}
	}
	return nil
}

// shownHash is a hash of what everyone is shown: the text, the draft and
// the answers, as stored.
func shownHash(text string, draft *string, answers []Option) string {
	raw, _ := json.Marshal(struct {
		Text    string   `json:"text"`
		Draft   *string  `json:"draft"`
		Answers []Option `json:"answers"`
	}{text, draft, answers})
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// compact is stored JSON without the spaces Postgres puts in. The value is
// the one given; jsonb keeps neither its spacing nor its keys' order.
func compact(raw []byte) json.RawMessage {
	var b bytes.Buffer
	if err := json.Compact(&b, raw); err != nil {
		return json.RawMessage(raw)
	}
	return json.RawMessage(b.Bytes())
}

// trimmedJSON is JSON as given, or nil for nothing or null.
func trimmedJSON(raw json.RawMessage) json.RawMessage {
	t := strings.TrimSpace(string(raw))
	if t == "" || t == "null" {
		return nil
	}
	return json.RawMessage(t)
}

/* ------------------------------------------------------------ reading -- */

// Get is one question, for someone who may see it: its asker, whoever
// answers for the asker (the asking automation's owner, an asking agent's
// responsible people), and the people it was put to. For anyone else it does
// not exist.
func (s *Service) Get(ctx context.Context, actor domain.Actor, id uuid.UUID) (Question, error) {
	row, err := s.store.QuestionDetail(ctx, id)
	if store.IsNotFound(err) {
		return Question{}, domain.DeniedRead("question")
	}
	if err != nil {
		return Question{}, fmt.Errorf("load question: %w", err)
	}
	mine := asksFor(actor, row)
	recipient, err := s.store.IsQuestionRecipient(ctx, sqlcgen.IsQuestionRecipientParams{QuestionID: id, UserID: actor.ID})
	if err != nil {
		return Question{}, fmt.Errorf("load question: %w", err)
	}
	if !mine && !recipient {
		return Question{}, domain.DeniedRead("question")
	}
	return s.view(row, mine, recipient)
}

// List is the questions put to this person ("for_me", the default), or the
// ones they asked ("asked"), waiting ones first, newest first. status keeps
// only one state.
func (s *Service) List(ctx context.Context, actor domain.Actor, which, status string, limit int32) ([]Question, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var st *string
	if status = strings.TrimSpace(status); status != "" {
		if !slices.Contains([]string{Waiting, Answered, Expired, Withdrawn}, status) {
			return nil, domain.Invalid("status is waiting, answered, expired or withdrawn, not %q", status)
		}
		st = &status
	}
	var rows []sqlcgen.QuestionDetailRow
	switch strings.TrimSpace(which) {
	case "", "for_me":
		list, err := s.store.QuestionsForRecipient(ctx, sqlcgen.QuestionsForRecipientParams{UserID: actor.ID, Status: st, RowLimit: limit})
		if err != nil {
			return nil, fmt.Errorf("list questions: %w", err)
		}
		for _, r := range list {
			rows = append(rows, sqlcgen.QuestionDetailRow(r))
		}
	case "asked":
		list, err := s.store.QuestionsAskedBy(ctx, sqlcgen.QuestionsAskedByParams{AskedBy: &actor.ID, Status: st, RowLimit: limit})
		if err != nil {
			return nil, fmt.Errorf("list questions: %w", err)
		}
		for _, r := range list {
			rows = append(rows, sqlcgen.QuestionDetailRow(r))
		}
	default:
		return nil, domain.Invalid("which is for_me or asked, not %q", which)
	}
	out := make([]Question, 0, len(rows))
	for _, r := range rows {
		mine := asksFor(actor, r)
		recipient := which != "asked"
		if !recipient {
			ok, err := s.store.IsQuestionRecipient(ctx, sqlcgen.IsQuestionRecipientParams{QuestionID: r.ID, UserID: actor.ID})
			if err != nil {
				return nil, fmt.Errorf("list questions: %w", err)
			}
			recipient = ok
		}
		q, err := s.view(r, mine, recipient)
		if err != nil {
			return nil, err
		}
		out = append(out, q)
	}
	return out, nil
}

// WaitingFor is how many questions wait on this person.
func (s *Service) WaitingFor(ctx context.Context, actor domain.Actor) (int, error) {
	n, err := s.store.WaitingQuestionsFor(ctx, actor.ID)
	if err != nil {
		return 0, fmt.Errorf("count questions: %w", err)
	}
	return int(n), nil
}

// asksFor says the actor asked a question, or answers for whoever did.
func asksFor(actor domain.Actor, row sqlcgen.QuestionDetailRow) bool {
	if row.AskedBy != nil && *row.AskedBy == actor.ID {
		return true
	}
	if row.AutomationOwner != nil && *row.AutomationOwner == actor.ID {
		return true
	}
	return row.AskedBy != nil && row.AskerAgent != "" && slices.Contains(actor.StewardOf, *row.AskedBy)
}

func (s *Service) view(row sqlcgen.QuestionDetailRow, mine, recipient bool) (Question, error) {
	q := Question{
		ID: row.ID, AutomationID: row.AutomationID, Automation: row.AutomationName,
		AskedBy: Person{ID: row.AskedBy, Name: row.AskerName, Email: row.AskerEmail, Agent: row.AskerAgent},
		Text:    row.Body, Draft: row.Draft, Shown: row.Shown, Due: row.DueAt, Status: row.Status,
		EndedAt: row.EndedAt, CreatedAt: row.CreatedAt, Mine: mine,
	}
	if row.Via != nil {
		q.Via = *row.Via
	}
	if err := json.Unmarshal(row.PutTo, &q.To); err != nil {
		return Question{}, fmt.Errorf("read question %s: %w", row.ID, err)
	}
	if err := json.Unmarshal(row.Answers, &q.Answers); err != nil {
		return Question{}, fmt.Errorf("read question %s: %w", row.ID, err)
	}
	if mine && len(row.Data) > 0 {
		q.Data = compact(row.Data)
	}
	ended := Person{ID: row.EndedBy, Name: row.EndedByName, Email: row.EndedByEmail}
	if row.Status == Answered && row.Answer != nil {
		a := &Answer{Label: *row.Answer, By: ended}
		if row.EndedAt != nil {
			a.At = *row.EndedAt
		}
		if row.Comment != nil {
			a.Comment = *row.Comment
		}
		if row.AnswerDraft != nil {
			draft := *row.AnswerDraft
			a.Draft = &draft
			a.Changed = row.Draft == nil || draft != *row.Draft
		}
		q.Answer = a
	} else {
		q.EndedBy = ended
	}
	q.MayAnswer = recipient && row.Status == Waiting && (row.DueAt == nil || row.DueAt.After(s.now()))
	return q, nil
}
