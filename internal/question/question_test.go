package question_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/auth"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/question"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
	"github.com/Co-DNA/codna/internal/testdb"
)

// Questions put to people (docs/adr/0045): answered once, by someone the
// question reached, in the web pages, and handed back unchanged.

var (
	st      *store.Store
	authSvc *auth.Service
	svc     *question.Service
)

func TestMain(m *testing.M) {
	s, err := testdb.Open(context.Background(), "question")
	if err != nil {
		fmt.Fprintf(os.Stderr, "skipping question tests: %v\n", err)
		os.Exit(m.Run())
	}
	st = s
	authSvc = auth.New(s)
	svc = question.New(s)
	code := m.Run()
	s.Close()
	os.Exit(code)
}

func ctx() context.Context { return context.Background() }

func reset(t *testing.T) {
	t.Helper()
	if st == nil {
		t.Skip("postgres unavailable")
	}
	if err := testdb.Reset(ctx(), st); err != nil {
		t.Fatalf("reset: %v", err)
	}
}

// person adds someone as management does, signed in to the web pages.
func person(t *testing.T, name string) domain.Actor {
	t.Helper()
	u, err := authSvc.CreatePerson(ctx(), domain.Management(domain.AuthCLI, uuid.Nil),
		name+"@codna.test", name, "a-sufficiently-long-password")
	if err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
	a, err := authSvc.ActorByID(ctx(), u.ID)
	if err != nil {
		t.Fatalf("load %s: %v", name, err)
	}
	a.Via = domain.AuthSession
	return a
}

// throughTool is the same person, through their AI tool.
func throughTool(a domain.Actor) domain.Actor {
	a.Via = domain.AuthOIDC
	return a
}

func group(t *testing.T, slug string, members ...domain.Actor) {
	t.Helper()
	g, err := st.CreateGroup(ctx(), sqlcgen.CreateGroupParams{ID: domain.NewID(), Slug: slug, Name: slug})
	if err != nil {
		t.Fatalf("create group %s: %v", slug, err)
	}
	for _, m := range members {
		if err := st.AddGroupMember(ctx(), sqlcgen.AddGroupMemberParams{GroupID: g.ID, UserID: m.ID}); err != nil {
			t.Fatalf("add %s to %s: %v", m.Email, slug, err)
		}
	}
}

func letter() *string {
	d := "Dear customer, we are sorry for the double charge."
	return &d
}

func approval(to ...string) question.Input {
	return question.Input{
		To:    to,
		Text:  "A customer was charged twice on 3 November. Send this reply?",
		Draft: letter(),
		Answers: []question.Option{
			{Label: "Send it", Changes: true},
			{Label: "Don't send", Comment: true},
		},
		Data: json.RawMessage(`{"run":"lg-8812"}`),
	}
}

func put(t *testing.T, asker domain.Actor, in question.Input) question.Question {
	t.Helper()
	q, err := svc.Put(ctx(), throughTool(asker), in, nil)
	if err != nil {
		t.Fatalf("put: %v", err)
	}
	return q
}

func TestAGroupQuestionReachesItsMembersButNotThoseItExcludes(t *testing.T) {
	reset(t)
	dana, nino, giorgi, levan := person(t, "dana"), person(t, "nino"), person(t, "giorgi"), person(t, "levan")
	group(t, "support-leads", nino, giorgi, levan)

	in := approval("group:support-leads")
	in.Not = []string{levan.Email}
	q := put(t, dana, in)
	if q.Status != question.Waiting || !q.Mine || q.MayAnswer || !strings.HasPrefix(q.Shown, "sha256:") {
		t.Fatalf("put = %+v", q)
	}
	if len(q.To) != 1 || q.To[0] != "group:support-leads" {
		t.Errorf("to = %v", q.To)
	}
	for _, who := range []domain.Actor{nino, giorgi} {
		mine, err := svc.List(ctx(), who, "for_me", "", 10)
		if err != nil || len(mine) != 1 || !mine[0].MayAnswer {
			t.Errorf("%s's questions = %+v, %v", who.Name, mine, err)
		}
		if mine[0].Data != nil {
			t.Errorf("%s was shown the asker's data: %s", who.Name, mine[0].Data)
		}
		if n, _ := svc.WaitingFor(ctx(), who); n != 1 {
			t.Errorf("%s has %d waiting", who.Name, n)
		}
	}
	if mine, _ := svc.List(ctx(), levan, "for_me", "", 10); len(mine) != 0 {
		t.Errorf("the excluded person got it: %+v", mine)
	}
	if _, err := svc.Get(ctx(), levan, q.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("the excluded person could read it: %v", err)
	}
	asked, err := svc.List(ctx(), dana, "asked", "", 10)
	if err != nil || len(asked) != 1 || string(asked[0].Data) != `{"run":"lg-8812"}` {
		t.Errorf("dana asked = %+v, %v", asked, err)
	}
}

func TestOnlyThePersonAnswersInTheWebPagesAndTheFirstAnswerCounts(t *testing.T) {
	reset(t)
	dana, nino, giorgi := person(t, "dana"), person(t, "nino"), person(t, "giorgi")
	group(t, "support-leads", nino, giorgi)
	q := put(t, dana, approval("group:support-leads"))

	if _, err := svc.Answer(ctx(), throughTool(nino), q.ID, question.AnswerInput{Answer: "Send it"}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("an AI tool answered: %v", err)
	}
	if _, err := svc.Answer(ctx(), dana, q.ID, question.AnswerInput{Answer: "Send it"}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("the asker answered their own question: %v", err)
	}
	if _, err := svc.Answer(ctx(), nino, q.ID, question.AnswerInput{Answer: "Maybe"}); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("an answer it doesn't offer: %v", err)
	}
	if _, err := svc.Answer(ctx(), nino, q.ID, question.AnswerInput{Answer: "Don't send"}); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("an answer that needs a comment went without: %v", err)
	}

	got, err := svc.Answer(ctx(), nino, q.ID, question.AnswerInput{Answer: "send it"})
	if err != nil {
		t.Fatalf("answer: %v", err)
	}
	if got.Status != question.Answered || got.Answer == nil || got.Answer.Label != "Send it" || got.Answer.By.Email != nino.Email || got.Answer.Changed {
		t.Fatalf("answered = %+v (%+v)", got, got.Answer)
	}
	_, err = svc.Answer(ctx(), giorgi, q.ID, question.AnswerInput{Answer: "Don't send", Comment: "Too late"})
	if !errors.Is(err, domain.ErrConflict) || !strings.Contains(err.Error(), "nino") {
		t.Fatalf("a second answer = %v", err)
	}

	// The asker sees what goes back, and is told.
	mine, err := svc.Get(ctx(), dana, q.ID)
	if err != nil {
		t.Fatal(err)
	}
	r := mine.Reply()
	if r.Status != question.Answered || r.Answer != "Send it" || r.By == nil || r.By.Email != nino.Email ||
		r.Draft == nil || *r.Draft != *letter() || r.Changed || r.Shown != q.Shown || string(r.Data) != `{"run":"lg-8812"}` {
		t.Errorf("reply = %+v", r)
	}
	n, err := st.ListNotifications(ctx(), sqlcgen.ListNotificationsParams{RecipientID: dana.ID, RowLimit: 10})
	if err != nil || len(n) != 1 || n[0].Type != question.NotifyEnded {
		t.Errorf("dana was told %+v, %v", n, err)
	}
	if n, _ := svc.WaitingFor(ctx(), giorgi); n != 0 {
		t.Errorf("it still waits on giorgi: %d", n)
	}
}

func TestAnAnswerCarriesTheDraftAsThePersonLeftIt(t *testing.T) {
	reset(t)
	dana, nino := person(t, "dana"), person(t, "nino")
	q := put(t, dana, approval(nino.Email))

	softer := "Dear customer, we are very sorry, and have refunded you."
	if _, err := svc.Answer(ctx(), nino, q.ID, question.AnswerInput{Answer: "Don't send", Comment: "No", Draft: &softer}); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("an answer without changes changed the draft: %v", err)
	}
	got, err := svc.Answer(ctx(), nino, q.ID, question.AnswerInput{Answer: "Send it", Draft: &softer, Comment: "Softened it."})
	if err != nil {
		t.Fatal(err)
	}
	if got.Answer.Draft == nil || *got.Answer.Draft != softer || !got.Answer.Changed || got.Answer.Comment != "Softened it." {
		t.Fatalf("answer = %+v", got.Answer)
	}
	if got.Draft == nil || *got.Draft != *letter() {
		t.Errorf("the draft as asked was lost: %v", got.Draft)
	}
}

func TestAQuestionIsCheckedBeforeItIsPut(t *testing.T) {
	reset(t)
	dana, nino := person(t, "dana"), person(t, "nino")
	group(t, "solo", nino)
	soon := time.Now().Add(10 * time.Minute)
	late := time.Now().Add(40 * 24 * time.Hour)
	cases := map[string]func(*question.Input){
		"no text":              func(in *question.Input) { in.Text = "  " },
		"nobody":               func(in *question.Input) { in.To = nil },
		"everyone":             func(in *question.Input) { in.To = []string{"everyone"} },
		"an agent":             func(in *question.Input) { in.To = []string{"agent:support-bot"} },
		"a stranger":           func(in *question.Input) { in.To = []string{"who@nowhere.test"} },
		"no such group":        func(in *question.Input) { in.To = []string{"group:nope"} },
		"no answers":           func(in *question.Input) { in.Answers = nil },
		"seven answers":        func(in *question.Input) { in.Answers = make([]question.Option, 7) },
		"the same answer":      func(in *question.Input) { in.Answers = []question.Option{{Label: "Yes"}, {Label: "yes"}} },
		"changes and no draft": func(in *question.Input) { in.Draft = nil },
		"due too soon":         func(in *question.Input) { in.Due = &soon },
		"due too late":         func(in *question.Input) { in.Due = &late },
		"data not JSON":        func(in *question.Input) { in.Data = json.RawMessage(`{nope`) },
		"nobody left":          func(in *question.Input) { in.To = []string{"group:solo"}; in.Not = []string{nino.Email} },
	}
	for name, change := range cases {
		in := approval(nino.Email)
		change(&in)
		if _, err := svc.Put(ctx(), dana, in, nil); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := svc.Put(ctx(), domain.Management(domain.AuthCLI, uuid.Nil), approval(nino.Email), nil); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("management asked: %v", err)
	}
}

// A question put to an address refuses nobody's and a switched-off
// account's in the same words, and an address in its "not" list that is
// nobody's excludes nobody: asking is not a way to learn which addresses are
// accounts, or which are switched off.
func TestAQuestionSaysNothingOfWhoIsBehindAnAddress(t *testing.T) {
	reset(t)
	dana, nino, gone := person(t, "dana"), person(t, "nino"), person(t, "gone")
	if _, err := st.SetUserActive(ctx(), sqlcgen.SetUserActiveParams{ID: gone.ID, IsActive: false}); err != nil {
		t.Fatal(err)
	}
	answer := func(addr string) string {
		t.Helper()
		_, err := svc.Put(ctx(), dana, approval(addr), nil)
		if !errors.Is(err, domain.ErrInvalid) {
			t.Fatalf("a question to %s: %v", addr, err)
		}
		return strings.ReplaceAll(err.Error(), addr, "ADDRESS")
	}
	if nobody, off := answer("nobody@codna.test"), answer(gone.Email); nobody != off {
		t.Errorf("the answers differ:\n  no account:   %s\n  switched off: %s", nobody, off)
	}
	in := approval(nino.Email)
	in.Not = []string{"nobody@codna.test"}
	if _, err := svc.Put(ctx(), dana, in, nil); err != nil {
		t.Errorf("a \"not\" naming nobody's address: %v", err)
	}
}

func TestAQuestionIsSeenByItsAskerAndThoseItReachedOnly(t *testing.T) {
	reset(t)
	dana, nino, sam := person(t, "dana"), person(t, "nino"), person(t, "sam")
	q := put(t, dana, approval(nino.Email))
	if _, err := svc.Get(ctx(), sam, q.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("a stranger read it: %v", err)
	}
	if _, err := svc.Withdraw(ctx(), nino, q.ID); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("the person asked withdrew it: %v", err)
	}
	if _, err := svc.Withdraw(ctx(), sam, q.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("a stranger withdrew it: %v", err)
	}
	got, err := svc.Withdraw(ctx(), dana, q.ID)
	if err != nil || got.Status != question.Withdrawn {
		t.Fatalf("withdraw = %+v, %v", got, err)
	}
	if _, err := svc.Answer(ctx(), nino, q.ID, question.AnswerInput{Answer: "Send it"}); !errors.Is(err, domain.ErrConflict) {
		t.Errorf("a withdrawn question was answered: %v", err)
	}
}

func TestAnAskerHasAtMostTwentyWaitingOnOnePerson(t *testing.T) {
	reset(t)
	dana, nino := person(t, "dana"), person(t, "nino")
	for range question.MaxWaitingTo {
		put(t, dana, approval(nino.Email))
	}
	if _, err := svc.Put(ctx(), dana, approval(nino.Email), nil); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("a 21st question to nino: %v", err)
	}
	if err := svc.Check(ctx(), dana, approval(nino.Email)); !errors.Is(err, domain.ErrConflict) {
		t.Errorf("check said the 21st may go: %v", err)
	}
}

func TestADueQuestionIsRemindedOnceThenExpires(t *testing.T) {
	reset(t)
	dana, nino := person(t, "dana"), person(t, "nino")
	in := approval(nino.Email)
	due := time.Now().Add(3 * 24 * time.Hour)
	in.Due = &due
	q := put(t, dana, in)

	if _, err := st.Pool().Exec(ctx(), `UPDATE questions SET remind_at = now() - interval '1 minute' WHERE id = $1`, q.ID); err != nil {
		t.Fatal(err)
	}
	if expired, reminded, err := svc.Sweep(ctx()); err != nil || expired != 0 || reminded != 1 {
		t.Fatalf("first sweep: %d expired, %d reminded, %v", expired, reminded, err)
	}
	if _, reminded, _ := svc.Sweep(ctx()); reminded != 0 {
		t.Errorf("reminded twice")
	}
	told, _ := st.ListNotifications(ctx(), sqlcgen.ListNotificationsParams{RecipientID: nino.ID, RowLimit: 10})
	if len(told) != 1 || told[0].Type != question.NotifyReminder {
		t.Errorf("nino was told %+v", told)
	}

	if _, err := st.Pool().Exec(ctx(), `UPDATE questions SET due_at = now() - interval '1 minute' WHERE id = $1`, q.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Answer(ctx(), nino, q.ID, question.AnswerInput{Answer: "Send it"}); !errors.Is(err, domain.ErrConflict) {
		t.Errorf("answered after it was due: %v", err)
	}
	if expired, _, err := svc.Sweep(ctx()); err != nil || expired != 1 {
		t.Fatalf("second sweep: %d expired, %v", expired, err)
	}
	got, _ := svc.Get(ctx(), dana, q.ID)
	if got.Status != question.Expired || got.Reply().Status != question.Expired {
		t.Errorf("after expiry = %+v", got)
	}
	n, _ := st.ListNotifications(ctx(), sqlcgen.ListNotificationsParams{RecipientID: dana.ID, RowLimit: 10})
	if len(n) != 1 || n[0].Type != question.NotifyEnded {
		t.Errorf("dana was told %+v", n)
	}
}

func TestWhatWasAskedAndWhatWasAnsweredNeverChange(t *testing.T) {
	reset(t)
	dana, nino := person(t, "dana"), person(t, "nino")
	q := put(t, dana, approval(nino.Email))
	if _, err := st.Pool().Exec(ctx(), `UPDATE questions SET body = 'Something else' WHERE id = $1`, q.ID); err == nil {
		t.Errorf("the text of a waiting question changed")
	}
	if _, err := svc.Answer(ctx(), nino, q.ID, question.AnswerInput{Answer: "Send it"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Pool().Exec(ctx(), `UPDATE questions SET answer = 'Don''t send' WHERE id = $1`, q.ID); err == nil {
		t.Errorf("an answer changed")
	}
	if _, err := st.Pool().Exec(ctx(), `UPDATE questions SET status = 'waiting' WHERE id = $1`, q.ID); err == nil {
		t.Errorf("an answered question waits again")
	}
}

func TestSomeoneLeavingIsTakenOffWhatWaits(t *testing.T) {
	reset(t)
	dana, nino, giorgi := person(t, "dana"), person(t, "nino"), person(t, "giorgi")
	group(t, "pair", nino, giorgi)
	toPair := put(t, dana, approval("group:pair"))
	toNino := put(t, dana, approval(nino.Email))
	fromNino := put(t, nino, approval(giorgi.Email))

	if err := question.Leaving(ctx(), st.Queries, nino.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := svc.Get(ctx(), giorgi, fromNino.ID); got.Status != question.Withdrawn {
		t.Errorf("what nino asked = %s", got.Status)
	}
	if got, _ := svc.Get(ctx(), giorgi, toPair.ID); got.Status != question.Waiting || !got.MayAnswer {
		t.Errorf("the pair's question = %+v", got)
	}
	// Nobody is left on nino's own: it expires at the next sweep, and dana
	// hears so.
	if expired, _, err := svc.Sweep(ctx()); err != nil || expired != 1 {
		t.Fatalf("sweep: %d, %v", expired, err)
	}
	if got, _ := svc.Get(ctx(), dana, toNino.ID); got.Status != question.Expired {
		t.Errorf("nino's question = %s", got.Status)
	}
}
