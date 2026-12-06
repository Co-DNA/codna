package question

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/audit"
	"github.com/Co-DNA/codna/internal/connection"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// An agent account's answers (docs/adr/0045, step 3). When a question an
// agent asked is answered or expires, CoDNA posts what went back to the one
// connection set on the agent, by its responsible people or by management.
// The post is a signal: the record is CoDNA's, and an agent about to do
// something weighty reads it back with get_question first. An agent with no
// connection set reads its answers over MCP.

// AgentQuestionsShown is how many of an agent's questions its page lists.
const AgentQuestionsShown = 50

// WithConnections lets the answers to an agent's questions be posted, each
// with a link to the question at publicURL.
func (s *Service) WithConnections(c *connection.Service, publicURL string) *Service {
	s.conns, s.publicURL = c, strings.TrimRight(publicURL, "/")
	return s
}

// AgentAnswers is where an agent's answers go, and the questions it asked.
type AgentAnswers struct {
	AgentID uuid.UUID
	Slug    string
	Name    string
	// Connection is where its answers are posted; nil, its answers are read
	// over MCP.
	Connection   *connection.Connection
	SetBy        Person
	ByManagement bool
	SetAt        *time.Time
	// Stopped is why an answer would not be posted now, when it would not.
	Stopped string
	// Choices are what the viewer may set.
	Choices []connection.Connection
	// Questions are what it asked, for its responsible people; nil for
	// management, who see no questions.
	Questions []AgentQuestion
}

// AgentQuestion is one question an agent asked, as its page lists it.
type AgentQuestion struct {
	ID       uuid.UUID
	Text     string
	To       []string
	Status   string
	Answer   *string
	EndedBy  Person
	AskedAt  time.Time
	EndedAt  *time.Time
	Delivery *AnswerDelivery
}

// AnswerDelivery is how an answer's post went.
type AnswerDelivery struct {
	Status     string
	Connection string
	Attempts   int
	Error      string
	At         *time.Time
}

// AgentAnswers answers where an agent's answers go: for its responsible
// people with the questions it asked, for management without them.
func (s *Service) AgentAnswers(ctx context.Context, actor domain.Actor, ref string) (AgentAnswers, error) {
	row, err := s.agentFor(ctx, actor, ref)
	if err != nil {
		return AgentAnswers{}, err
	}
	out := AgentAnswers{AgentID: row.UserID, Slug: row.Slug, Name: row.Name, Choices: []connection.Connection{}}
	if s.conns != nil {
		if out.Choices, err = s.conns.ForAnswers(ctx, actor); err != nil {
			return AgentAnswers{}, err
		}
	}
	set, err := s.store.GetAgentAnswers(ctx, row.UserID)
	switch {
	case store.IsNotFound(err):
	case err != nil:
		return AgentAnswers{}, fmt.Errorf("read where its answers go: %w", err)
	default:
		out.SetBy = Person{ID: set.SetBy, Name: set.SetByName, Email: set.SetByEmail}
		out.ByManagement, out.SetAt = set.ByManagement, &set.SetAt
		if s.conns != nil {
			if c, err := s.conns.Named(ctx, set.ConnectionID); err == nil {
				out.Connection = &c
			}
			out.Stopped = s.stopped(ctx, s.store.Queries, row.UserID, set)
		}
	}
	if actor.IsManagement() {
		return out, nil
	}
	rows, err := s.store.AgentAskedQuestions(ctx, sqlcgen.AgentAskedQuestionsParams{AskedBy: &row.UserID, RowLimit: AgentQuestionsShown})
	if err != nil {
		return AgentAnswers{}, fmt.Errorf("read the agent's questions: %w", err)
	}
	out.Questions = make([]AgentQuestion, 0, len(rows))
	for _, r := range rows {
		q := AgentQuestion{
			ID: r.ID, Text: excerpt(r.Body), Status: r.Status, Answer: r.Answer,
			EndedBy: Person{Name: r.EndedByName, Email: r.EndedByEmail}, AskedAt: r.CreatedAt, EndedAt: r.EndedAt,
		}
		_ = json.Unmarshal(r.PutTo, &q.To)
		if r.DeliveryStatus != nil {
			d := &AnswerDelivery{Status: *r.DeliveryStatus, At: r.DeliveryFinishedAt}
			if r.DeliveryConnection != nil {
				d.Connection = *r.DeliveryConnection
			}
			if r.DeliveryAttempts != nil {
				d.Attempts = int(*r.DeliveryAttempts)
			}
			if r.DeliveryError != nil {
				d.Error = *r.DeliveryError
			}
			q.Delivery = d
		}
		out.Questions = append(out.Questions, q)
	}
	return out, nil
}

// SetAgentAnswers sets the connection an agent's answers are posted to, or
// with an empty ref, stops posting them. A responsible person lends one of
// the connections they may use; management, one of the instance's.
func (s *Service) SetAgentAnswers(ctx context.Context, actor domain.Actor, ref, conn string) (AgentAnswers, error) {
	row, err := s.agentFor(ctx, actor, ref)
	if err != nil {
		return AgentAnswers{}, err
	}
	conn = strings.TrimSpace(conn)
	var chosen connection.Connection
	if conn != "" {
		if s.conns == nil {
			return AgentAnswers{}, domain.Invalid("this server has no connections")
		}
		if chosen, err = s.conns.ForAnswer(ctx, actor, conn); err != nil {
			return AgentAnswers{}, err
		}
	}
	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		details := map[string]any{"agent": row.Slug, "connection": nil}
		if conn == "" {
			if err := q.ClearAgentAnswers(ctx, row.UserID); err != nil {
				return err
			}
		} else {
			p := sqlcgen.SetAgentAnswersParams{AgentID: row.UserID, ConnectionID: chosen.ID, ByManagement: actor.IsManagement()}
			if !actor.IsManagement() {
				p.SetBy = &actor.ID
			}
			if err := q.SetAgentAnswers(ctx, p); err != nil {
				return err
			}
			details["connection"] = chosen.ID
		}
		return audit.Record(ctx, q, actor, audit.Entry{Action: "agent.answers", User: &row.UserID, Details: details})
	})
	if err != nil {
		return AgentAnswers{}, fmt.Errorf("set where the agent's answers go: %w", err)
	}
	return s.AgentAnswers(ctx, actor, row.UserID.String())
}

// agentFor is the agent ref names, for one of its responsible people or
// management; for anyone else there is no such agent.
func (s *Service) agentFor(ctx context.Context, actor domain.Actor, ref string) (sqlcgen.GetAgentRow, error) {
	ref = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(ref), "agent:"))
	params := sqlcgen.GetAgentParams{Slug: &ref}
	if id, err := uuid.Parse(ref); err == nil {
		params = sqlcgen.GetAgentParams{ID: &id}
	}
	row, err := s.store.GetAgent(ctx, params)
	if store.IsNotFound(err) {
		return row, domain.DeniedRead("agent")
	}
	if err != nil {
		return row, fmt.Errorf("load agent: %w", err)
	}
	if actor.IsManagement() {
		return row, nil
	}
	if actor.Kind != domain.KindPerson {
		return row, domain.DeniedRead("agent")
	}
	ok, err := s.store.IsAgentResponsible(ctx, sqlcgen.IsAgentResponsibleParams{AgentID: row.UserID, UserID: actor.ID})
	if err != nil {
		return row, fmt.Errorf("check who answers for it: %w", err)
	}
	if !ok {
		return row, domain.DeniedRead("agent")
	}
	return row, nil
}

// stopped says why an answer would not be posted to the agent's connection
// now, or "": whoever set it must still answer for the agent and be able to
// use it, or for management, it must still be the instance's.
func (s *Service) stopped(ctx context.Context, q *sqlcgen.Queries, agentID uuid.UUID, set sqlcgen.GetAgentAnswersRow) string {
	var setBy *uuid.UUID
	if !set.ByManagement {
		if set.SetBy == nil {
			return "whoever set it has left"
		}
		u, err := q.GetUser(ctx, *set.SetBy)
		if err != nil || !u.IsActive {
			return "whoever set it has left"
		}
		ok, err := q.IsAgentResponsible(ctx, sqlcgen.IsAgentResponsibleParams{AgentID: agentID, UserID: *set.SetBy})
		if err != nil {
			return "could not check who answers for it"
		}
		if !ok {
			return "whoever set it no longer answers for the agent"
		}
		setBy = set.SetBy
	}
	_, reason := s.conns.MayPostAnswer(ctx, setBy, set.ConnectionID)
	return reason
}

// answerPost is what an agent's connection is sent: what goes back to any
// asker (Reply), and which event it is, which agent asked, and where the
// question is.
type answerPost struct {
	Type  string `json:"type"`
	Agent string `json:"agent"`
	URL   string `json:"url,omitempty"`
	Reply
}

// postToAgent records the post of an ended question's answer to the
// asking agent's connection, in the transaction that ended it, and the
// event that carries it out. An agent with no connection set gets none. One
// that may no longer be posted is recorded failed, with why, so its page
// says so.
func (s *Service) postToAgent(ctx context.Context, q *sqlcgen.Queries, row sqlcgen.Question, agentID uuid.UUID) error {
	if s.conns == nil {
		return nil
	}
	set, err := q.GetAgentAnswers(ctx, agentID)
	if store.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read where the agent's answers go: %w", err)
	}
	detail, err := q.QuestionDetail(ctx, row.ID)
	if err != nil {
		return fmt.Errorf("read the question: %w", err)
	}
	ended, err := s.view(detail, true, false)
	if err != nil {
		return err
	}
	post := answerPost{Type: EventAnswered, Agent: detail.AskerAgent, Reply: ended.Reply()}
	if s.publicURL != "" {
		post.URL = s.publicURL + "/questions/" + row.ID.String()
	}
	raw, err := json.Marshal(post)
	if err != nil {
		return err
	}

	conn, err := s.conns.Named(ctx, set.ConnectionID)
	if err != nil {
		return nil // removed: the row cascades away with it
	}
	status, body, why := connection.StatusQueued, json.RawMessage(raw), s.stopped(ctx, q, agentID, set)
	if why == "" {
		var refused string
		if body, refused = connection.Body(conn.Kind, raw); refused != "" {
			why, body = refused, raw
		}
	}
	var lastError *string
	if why != "" {
		status, lastError = connection.StatusFailed, &why
	}
	id := domain.NewID()
	connID := set.ConnectionID
	if err := q.CreateQuestionDelivery(ctx, sqlcgen.CreateQuestionDeliveryParams{
		ID: id, QuestionID: row.ID, AgentID: agentID, ConnectionID: &connID, Connection: conn.Label(),
		Payload: body, Status: status, LastError: lastError,
	}); err != nil {
		return fmt.Errorf("record the answer's post: %w", err)
	}
	if status != connection.StatusQueued {
		return nil
	}
	_, err = q.AppendEvent(ctx, sqlcgen.AppendEventParams{
		ID: domain.NewID(), EventType: connection.EventQuestionDelivery, SubjectType: "question_delivery",
		SubjectID: &id, Payload: json.RawMessage(`{}`),
	})
	return err
}
