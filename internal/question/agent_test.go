package question_test

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Co-DNA/codna/internal/connection"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/outbox"
	"github.com/Co-DNA/codna/internal/people"
	"github.com/Co-DNA/codna/internal/question"
	"github.com/Co-DNA/codna/internal/secrets"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// An agent account's answers are posted to the connection its responsible
// people, or management, set on it (docs/adr/0045, step 3).

type hook struct {
	mu     sync.Mutex
	bodies []string
}

func (h *hook) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	b, _ := io.ReadAll(r.Body)
	h.bodies = append(h.bodies, string(b))
	w.WriteHeader(http.StatusAccepted)
}

// claimed takes the outbox's waiting events of one type.
func claimed(t *testing.T, eventType string) []outbox.Event {
	t.Helper()
	rows, err := st.ClaimEvents(ctx(), sqlcgen.ClaimEventsParams{
		MaxAttempts: 10, BatchSize: 50, WorkerID: ptrTo("test"),
		Lease: pgtype.Interval{Microseconds: time.Minute.Microseconds(), Valid: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	var out []outbox.Event
	for _, e := range rows {
		if e.EventType == eventType {
			out = append(out, outbox.Event{ID: e.ID, Type: e.EventType, SubjectID: e.SubjectID, Attempts: e.Attempts})
		}
	}
	return out
}

func ptrTo[T any](v T) *T { return &v }

func TestAnAgentsAnswersArePostedToTheConnectionSetOnIt(t *testing.T) {
	reset(t)
	mgmt := domain.Management(domain.AuthCLI, domain.NewID())
	box, err := secrets.New("000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f")
	if err != nil {
		t.Fatal(err)
	}
	conns := connection.New(st, box)
	answers := question.New(st).WithConnections(conns, "https://acme.codna.test/")
	if _, err := conns.SetCapability(ctx(), mgmt, connection.CapConnections, true); err != nil {
		t.Fatal(err)
	}
	h := &hook{}
	server := httptest.NewServer(h)
	defer server.Close()
	// Made straight in the store: Create refuses a destination on this
	// machine, which is the only one a test has.
	sealed, _ := box.Seal([]byte(server.URL + "/answers"))
	if _, err := st.CreateConnection(ctx(), sqlcgen.CreateConnectionParams{
		ID: domain.NewID(), Name: "agent-hook", Kind: connection.KindWebhook, UrlSealed: sealed, Host: "127.0.0.1", Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := conns.Create(ctx(), mgmt, connection.Input{Name: "ops", Kind: connection.KindSlack, URL: "https://hooks.slack.com/services/T/B/x"}); err != nil {
		t.Fatal(err)
	}

	levan, ben, nino := person(t, "levan"), person(t, "ben"), person(t, "nino")
	ppl := people.New(st, people.WithAgentIssuer("https://id.codna.test"))
	agent, err := ppl.CreateAgent(ctx(), mgmt, people.AgentInput{
		Slug: "refund-bot", Name: "Refund bot", Subject: "refund-bot-sub", Responsible: []string{"levan@codna.test"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// As its token makes it (auth.ResolveBearer): itself, in no group.
	bot := domain.Actor{ID: agent.ID, Name: agent.Name, Kind: domain.KindAgent, Via: domain.AuthOIDC}

	// Only its responsible people and management set it, and only to a
	// webhook or a Claude routine they may use.
	if _, err := answers.AgentAnswers(ctx(), ben, "refund-bot"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("someone not responsible read it: %v", err)
	}
	if _, err := answers.SetAgentAnswers(ctx(), levan, "refund-bot", "ops"); !errors.Is(err, domain.ErrInvalid) || !strings.Contains(err.Error(), "slack") {
		t.Errorf("a Slack connection was taken: %v", err)
	}
	set, err := answers.SetAgentAnswers(ctx(), levan, "agent:refund-bot", "agent-hook")
	if err != nil {
		t.Fatal(err)
	}
	if set.Connection == nil || set.Connection.Label() != "agent-hook" || set.SetBy.Email != "levan@codna.test" || set.Stopped != "" ||
		len(set.Choices) != 1 || set.Choices[0].Name != "agent-hook" || set.Questions == nil {
		t.Fatalf("set = %+v", set)
	}

	// It asks; Nino answers in the web pages; the answer is posted.
	q, err := answers.Put(ctx(), bot, approval("nino@codna.test"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(claimed(t, connection.EventQuestionDelivery)) != 0 {
		t.Fatal("a post was queued before an answer")
	}
	if _, err := answers.Answer(ctx(), nino, q.ID, question.AnswerInput{Answer: "Send it"}); err != nil {
		t.Fatal(err)
	}
	events := claimed(t, connection.EventQuestionDelivery)
	if len(events) != 1 {
		t.Fatalf("%d posts queued", len(events))
	}
	d := connection.NewDeliverer(st, conns, connection.WithPrivateAddresses())
	if err := d.Handle(ctx(), events[0]); err != nil {
		t.Fatal(err)
	}
	if err := d.Handle(ctx(), events[0]); err != nil || len(h.bodies) != 1 {
		t.Fatalf("handled twice, posted %d times: %v", len(h.bodies), err)
	}
	var got struct {
		Type     string `json:"type"`
		Agent    string `json:"agent"`
		URL      string `json:"url"`
		Question string `json:"question"`
		Status   string `json:"status"`
		Answer   string `json:"answer"`
		By       struct{ Email string }
		Data     struct{ Run string } `json:"data"`
	}
	if err := json.Unmarshal([]byte(h.bodies[0]), &got); err != nil {
		t.Fatal(err)
	}
	if got.Type != "question.answered" || got.Agent != "refund-bot" || got.Question != q.ID.String() || got.Status != question.Answered ||
		got.Answer != "Send it" || got.By.Email != "nino@codna.test" || got.URL != "https://acme.codna.test/questions/"+q.ID.String() ||
		got.Data.Run != "lg-8812" {
		t.Errorf("posted %s", h.bodies[0])
	}

	// Its page lists the question, and how the post went; management sees
	// where answers go, and no questions.
	page, err := answers.AgentAnswers(ctx(), levan, "refund-bot")
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Questions) != 1 || page.Questions[0].Delivery == nil || page.Questions[0].Delivery.Status != connection.StatusDelivered ||
		page.Questions[0].Delivery.Connection != "agent-hook" || *page.Questions[0].Answer != "Send it" {
		t.Errorf("page = %+v", page.Questions)
	}
	seen, err := answers.AgentAnswers(ctx(), mgmt, "refund-bot")
	if err != nil || seen.Questions != nil || seen.Connection == nil {
		t.Errorf("management saw %+v, %v", seen, err)
	}

	// An answer queued while Levan answers for it waits in the outbox. If he
	// no longer does by the time it goes out, it does not go: the outbox
	// asks again, and the page says why.
	qLate, err := answers.Put(ctx(), bot, approval("nino@codna.test"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := answers.Answer(ctx(), nino, qLate.ID, question.AnswerInput{Answer: "Send it"}); err != nil {
		t.Fatal(err)
	}
	late := claimed(t, connection.EventQuestionDelivery)
	if len(late) != 1 {
		t.Fatalf("%d posts queued", len(late))
	}
	if _, err := ppl.SetAgentResponsible(ctx(), mgmt, "refund-bot", []string{"ben@codna.test"}); err != nil {
		t.Fatal(err)
	}
	if err := d.Handle(ctx(), late[0]); err != nil {
		t.Fatal(err)
	}
	if len(h.bodies) != 1 {
		t.Errorf("posted through a connection its lender no longer lends: %v", h.bodies[1:])
	}
	page, _ = answers.AgentAnswers(ctx(), ben, "refund-bot")
	if len(page.Questions) != 2 || page.Questions[0].ID != qLate.ID || page.Questions[0].Delivery == nil ||
		page.Questions[0].Delivery.Status != connection.StatusFailed || !strings.Contains(page.Questions[0].Delivery.Error, "not sent: whoever set it no longer answers for") {
		t.Errorf("the late answer: %+v", page.Questions[0].Delivery)
	}

	// Once Levan no longer answers for it, the connection he lent stops:
	// the next answer is recorded as not posted, and why.
	if _, err := ppl.SetAgentResponsible(ctx(), mgmt, "refund-bot", []string{"ben@codna.test"}); err != nil {
		t.Fatal(err)
	}
	page, _ = answers.AgentAnswers(ctx(), ben, "refund-bot")
	if !strings.Contains(page.Stopped, "no longer answers for") {
		t.Errorf("stopped = %q", page.Stopped)
	}
	q2, err := answers.Put(ctx(), bot, approval("nino@codna.test"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := answers.Answer(ctx(), nino, q2.ID, question.AnswerInput{Answer: "Don't send", Comment: "Not yet"}); err != nil {
		t.Fatal(err)
	}
	if n := len(claimed(t, connection.EventQuestionDelivery)); n != 0 {
		t.Errorf("%d posts queued through a connection nobody lends", n)
	}
	page, _ = answers.AgentAnswers(ctx(), ben, "refund-bot")
	if len(page.Questions) != 3 || page.Questions[0].ID != q2.ID || page.Questions[0].Delivery == nil ||
		page.Questions[0].Delivery.Status != connection.StatusFailed || !strings.Contains(page.Questions[0].Delivery.Error, "no longer answers for") {
		t.Errorf("after Levan left it: %+v", page.Questions[0])
	}

	// Management sets one of the instance's; taken away, the agent reads its
	// answers over MCP and nothing is posted.
	if set, err = answers.SetAgentAnswers(ctx(), mgmt, "refund-bot", "agent-hook"); err != nil || !set.ByManagement || set.Stopped != "" {
		t.Fatalf("management set %+v, %v", set, err)
	}
	// One queued before they are taken away is not sent after.
	qTaken, _ := answers.Put(ctx(), bot, approval("nino@codna.test"), nil)
	if _, err := answers.Answer(ctx(), nino, qTaken.ID, question.AnswerInput{Answer: "Send it"}); err != nil {
		t.Fatal(err)
	}
	taken := claimed(t, connection.EventQuestionDelivery)
	if len(taken) != 1 {
		t.Fatalf("%d posts queued", len(taken))
	}
	if set, err = answers.SetAgentAnswers(ctx(), ben, "refund-bot", ""); err != nil || set.Connection != nil {
		t.Fatalf("taken away: %+v, %v", set, err)
	}
	if err := d.Handle(ctx(), taken[0]); err != nil {
		t.Fatal(err)
	}
	if len(h.bodies) != 1 {
		t.Errorf("posted after the agent's answers were taken away: %v", h.bodies[1:])
	}
	page, _ = answers.AgentAnswers(ctx(), ben, "refund-bot")
	if page.Questions[0].ID != qTaken.ID || page.Questions[0].Delivery == nil || page.Questions[0].Delivery.Status != connection.StatusFailed ||
		!strings.Contains(page.Questions[0].Delivery.Error, "no longer go to a connection") {
		t.Errorf("the answer queued before they were taken away: %+v", page.Questions[0].Delivery)
	}
	q3, _ := answers.Put(ctx(), bot, approval("nino@codna.test"), nil)
	if _, err := answers.Answer(ctx(), nino, q3.ID, question.AnswerInput{Answer: "Send it"}); err != nil {
		t.Fatal(err)
	}
	page, _ = answers.AgentAnswers(ctx(), ben, "refund-bot")
	if page.Questions[0].ID != q3.ID || page.Questions[0].Delivery != nil {
		t.Errorf("with no connection: %+v", page.Questions[0])
	}
}
