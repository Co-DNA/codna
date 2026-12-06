package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/question"
)

// Questions put to people (docs/adr/0045). An AI tool or an agent asks
// people a question with the answers they may give; one of them answers it in
// CoDNA's web pages, and the answer comes back here. No tool answers: the
// point of asking a person is that the person decides.

type questionOptionIn struct {
	Label   string `json:"label" jsonschema:"What the person picks, at most 40 characters, such as Approve"`
	Comment bool   `json:"comment,omitempty" jsonschema:"This answer needs a comment saying why"`
	Changes bool   `json:"changes,omitempty" jsonschema:"This answer carries the draft as the person left it, corrected or not. Needs a draft"`
}

type putQuestionIn struct {
	To      []string           `json:"to" jsonschema:"Who may answer: people by email, and named groups as group:slug. Not everyone, and not agents. At most 20"`
	Text    string             `json:"text" jsonschema:"Markdown: what is being decided, with links to the pages it rests on. Asking shares nothing: each person opens a link with their own access"`
	Draft   string             `json:"draft,omitempty" jsonschema:"Markdown: the thing being approved, such as a letter. An answer with changes may correct it"`
	Answers []questionOptionIn `json:"answers" jsonschema:"One to six answers people may give"`
	Not     []string           `json:"not,omitempty" jsonschema:"People by email who may not answer, even in a group it is put to: four eyes, such as whoever started the work"`
	Due     string             `json:"due,omitempty" jsonschema:"When it expires unanswered, RFC 3339, from an hour to 30 days ahead. Its people are reminded once before"`
	Data    any                `json:"data,omitempty" jsonschema:"Any JSON, at most 16 KB, handed back with the answer and shown to nobody: your own context, such as a run id"`
}

type questionOut struct {
	QuestionID string    `json:"question_id"`
	Status     string    `json:"status" jsonschema:"waiting, answered, expired or withdrawn"`
	AskedBy    string    `json:"asked_by"`
	To         []string  `json:"to"`
	Text       string    `json:"text"`
	Draft      *string   `json:"draft,omitempty"`
	Answers    []string  `json:"answers" jsonschema:"The answers it offers"`
	Due        string    `json:"due,omitempty"`
	MayAnswer  bool      `json:"may_answer" jsonschema:"It waits on the person you act for. They answer in CoDNA's web pages, at url"`
	URL        string    `json:"url,omitempty"`
	Reply      *replyOut `json:"reply,omitempty" jsonschema:"For a question you asked: the answer, who gave it and when, the comment, the draft as they left it, the hash of what was shown, and your data"`
}

// replyOut is what went back to the asker (question.Reply), with the data
// decoded: a tool's output holds JSON values, not raw bytes.
type replyOut struct {
	Question string                `json:"question"`
	Status   string                `json:"status" jsonschema:"answered or expired; waiting or withdrawn while there is none"`
	Answer   string                `json:"answer,omitempty"`
	By       *question.ReplyPerson `json:"by,omitempty"`
	At       string                `json:"at,omitempty"`
	Comment  string                `json:"comment,omitempty"`
	Draft    *string               `json:"draft,omitempty" jsonschema:"The draft as the person left it, for an answer that carries changes"`
	Changed  bool                  `json:"changed" jsonschema:"They corrected the draft"`
	Shown    string                `json:"shown" jsonschema:"The hash of the text, draft and answers they were shown"`
	Data     any                   `json:"data,omitempty" jsonschema:"Your data, as you gave it"`
}

type putQuestionOut struct {
	QuestionID string `json:"question_id" jsonschema:"Pass to get_question for the answer, or withdraw_question to take it back"`
	Shown      string `json:"shown" jsonschema:"A hash of the text, draft and answers as stored; the answer carries it too"`
	URL        string `json:"url,omitempty" jsonschema:"Where its people answer"`
}

func (s *Server) addPutQuestion() {
	addTool(s, &mcp.Tool{
		Name:  "put_question",
		Title: "Ask people a question, with the answers they may give",
		Description: "Put a question to people, when work must stop for a person's decision: approve a " +
			"letter before it is sent, check fields pulled from a form, confirm before acting. Say whom " +
			"it is for (emails, or group:slug), what is being decided (text, with links to the pages " +
			"it rests on), the answers they may give (one to six; an answer can need a comment, or " +
			"carry the draft as they corrected it), and optionally a draft, people who may not answer, " +
			"a due time and data handed back to you. It waits in their CoDNA inbox. One of them answers " +
			"it once, in CoDNA's web pages: from a group, the first answer counts. No tool answers for " +
			"anyone. The answer is recorded and never changes; CoDNA carries out nothing, so you act " +
			"on it. Read it with get_question; the answer carries the hash of what was shown, so check " +
			"it against what you asked before doing anything weighty. To change a question, withdraw " +
			"it and ask again. At most 200 waiting from you, and 20 on any one person or group.",
		Annotations: &mcp.ToolAnnotations{IdempotentHint: false},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in putQuestionIn) (*mcp.CallToolResult, putQuestionOut, error) {
		actor, err := actorFrom(req)
		if err != nil {
			res, _ := toolError("%v", err)
			return res, putQuestionOut{}, nil
		}
		ask := question.Input{To: in.To, Text: in.Text, Not: in.Not}
		if in.Draft != "" {
			ask.Draft = &in.Draft
		}
		for _, o := range in.Answers {
			ask.Answers = append(ask.Answers, question.Option{Label: o.Label, Comment: o.Comment, Changes: o.Changes})
		}
		if due := strings.TrimSpace(in.Due); due != "" {
			at, err := time.Parse(time.RFC3339, due)
			if err != nil {
				res, _ := toolError("due is a time in RFC 3339, such as 2026-11-13T17:00:00Z, not %q", in.Due)
				return res, putQuestionOut{}, nil
			}
			ask.Due = &at
		}
		if in.Data != nil {
			raw, err := json.Marshal(in.Data)
			if err != nil {
				res, _ := toolError("data is not JSON: %v", err)
				return res, putQuestionOut{}, nil
			}
			ask.Data = raw
		}
		q, err := s.cfg.Questions.Put(ctx, actor, ask, nil)
		if err != nil {
			res, _ := toolError("%s", describeQuestionError("put the question", err))
			return res, putQuestionOut{}, nil
		}
		out := putQuestionOut{QuestionID: q.ID.String(), Shown: q.Shown, URL: s.questionURL(q.ID)}
		msg := fmt.Sprintf("Put the question to %s. It waits for one of them to answer in CoDNA's web pages. "+
			"Question %s; get_question has the answer once there is one.", strings.Join(q.To, ", "), q.ID)
		if q.Due != nil {
			msg += " It expires unanswered at " + q.Due.UTC().Format(time.RFC3339) + "."
		}
		return &mcp.CallToolResult{Content: text("%s", msg)}, out, nil
	})
}

type listQuestionsIn struct {
	Which  string `json:"which,omitempty" jsonschema:"for_me (the default): questions put to the person you act for. asked: the ones you asked, and their automations asked"`
	Status string `json:"status,omitempty" jsonschema:"Only waiting, answered, expired or withdrawn"`
	Limit  int    `json:"limit,omitempty" jsonschema:"At most this many, waiting ones first, newest first; default 50"`
}

type listQuestionsOut struct {
	Questions []questionOut `json:"questions"`
}

func (s *Server) addListQuestions() {
	addTool(s, &mcp.Tool{
		Name:  "list_questions",
		Title: "Questions put to me, or that I asked",
		Description: "List questions (put_question). By default, the ones put to the person you act for, " +
			"waiting ones first: tell them what waits, and where to answer it. They answer in CoDNA's " +
			"web pages; no tool answers for them. With which=asked, the ones you asked, with each " +
			"answer once there is one.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in listQuestionsIn) (*mcp.CallToolResult, listQuestionsOut, error) {
		actor, err := actorFrom(req)
		if err != nil {
			res, _ := toolError("%v", err)
			return res, listQuestionsOut{}, nil
		}
		list, err := s.cfg.Questions.List(ctx, actor, in.Which, in.Status, int32(in.Limit))
		if err != nil {
			res, _ := toolError("%s", describeQuestionError("list questions", err))
			return res, listQuestionsOut{}, nil
		}
		out := listQuestionsOut{Questions: make([]questionOut, 0, len(list))}
		lines := make([]string, 0, len(list))
		for _, q := range list {
			out.Questions = append(out.Questions, s.viewQuestion(q))
			lines = append(lines, "  "+questionLine(q))
		}
		if len(lines) == 0 {
			return &mcp.CallToolResult{Content: text("No questions.")}, out, nil
		}
		return &mcp.CallToolResult{Content: text("%d question(s):\n%s", len(lines), strings.Join(lines, "\n"))}, out, nil
	})
}

type questionIDIn struct {
	QuestionID string `json:"question_id" jsonschema:"From put_question or list_questions"`
}

func (s *Server) addGetQuestion() {
	addTool(s, &mcp.Tool{
		Name:  "get_question",
		Title: "A question, with its answer",
		Description: "Read one question: what was asked, whom it was put to, and how it stands. For a " +
			"question you asked, reply holds what came back: the answer, who gave it and when, the " +
			"comment, the draft as they left it (with changed saying whether they corrected it), the " +
			"hash of what was shown, and your data. Read it again before acting on an answer: CoDNA's " +
			"record is the answer, whatever else told you of it.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in questionIDIn) (*mcp.CallToolResult, questionOut, error) {
		actor, err := actorFrom(req)
		if err != nil {
			res, _ := toolError("%v", err)
			return res, questionOut{}, nil
		}
		id, err := uuid.Parse(strings.TrimSpace(in.QuestionID))
		if err != nil {
			res, _ := toolError("%q is not a question id. list_questions has them.", in.QuestionID)
			return res, questionOut{}, nil
		}
		q, err := s.cfg.Questions.Get(ctx, actor, id)
		if err != nil {
			res, _ := toolError("%s", describeQuestionError("read the question", err))
			return res, questionOut{}, nil
		}
		return &mcp.CallToolResult{Content: text("%s", questionText(q))}, s.viewQuestion(q), nil
	})
}

func (s *Server) addWithdrawQuestion() {
	addTool(s, &mcp.Tool{
		Name:  "withdraw_question",
		Title: "Take back a question I asked",
		Description: "Withdraw a question you asked that still waits: it leaves every inbox, and nobody can " +
			"answer it. A question never changes once put, so withdrawing and asking again is how one " +
			"is corrected. Only whoever asked may.",
		Annotations: &mcp.ToolAnnotations{IdempotentHint: true},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in questionIDIn) (*mcp.CallToolResult, questionOut, error) {
		actor, err := actorFrom(req)
		if err != nil {
			res, _ := toolError("%v", err)
			return res, questionOut{}, nil
		}
		id, err := uuid.Parse(strings.TrimSpace(in.QuestionID))
		if err != nil {
			res, _ := toolError("%q is not a question id. list_questions has them.", in.QuestionID)
			return res, questionOut{}, nil
		}
		q, err := s.cfg.Questions.Withdraw(ctx, actor, id)
		if err != nil {
			res, _ := toolError("%s", describeQuestionError("withdraw the question", err))
			return res, questionOut{}, nil
		}
		return &mcp.CallToolResult{Content: text("Withdrawn: nobody can answer it now.")}, s.viewQuestion(q), nil
	})
}

func (s *Server) viewQuestion(q question.Question) questionOut {
	out := questionOut{
		QuestionID: q.ID.String(), Status: q.Status, AskedBy: q.Who(), To: q.To, Text: q.Text, Draft: q.Draft,
		MayAnswer: q.MayAnswer, URL: s.questionURL(q.ID),
	}
	for _, o := range q.Answers {
		out.Answers = append(out.Answers, o.Label)
	}
	if q.Due != nil {
		out.Due = q.Due.UTC().Format(time.RFC3339)
	}
	if q.Mine {
		r := q.Reply()
		out.Reply = &replyOut{
			Question: r.Question, Status: r.Status, Answer: r.Answer, By: r.By, At: r.At, Comment: r.Comment,
			Draft: r.Draft, Changed: r.Changed, Shown: r.Shown,
		}
		if len(r.Data) > 0 {
			_ = json.Unmarshal(r.Data, &out.Reply.Data)
		}
	}
	return out
}

// questionLine is one question in a list.
func questionLine(q question.Question) string {
	line := fmt.Sprintf("%s from %s: %s [%s]", q.ID, q.Who(), oneLine(q.Text), q.Status)
	switch {
	case q.Answer != nil:
		line += fmt.Sprintf(": %q by %s", q.Answer.Label, q.Answer.By)
	case q.MayAnswer:
		line += " -- waits on you"
	}
	return line
}

// questionText is one question, as a model reads it.
func questionText(q question.Question) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Question %s from %s, put to %s: %s.\n\n%s", q.ID, q.Who(), strings.Join(q.To, ", "), q.Status, q.Text)
	if q.Draft != nil {
		fmt.Fprintf(&b, "\n\nDraft:\n%s", *q.Draft)
	}
	labels := make([]string, 0, len(q.Answers))
	for _, o := range q.Answers {
		labels = append(labels, fmt.Sprintf("%q", o.Label))
	}
	fmt.Fprintf(&b, "\n\nAnswers: %s.", strings.Join(labels, ", "))
	if a := q.Answer; a != nil {
		fmt.Fprintf(&b, "\n\nAnswered %q by %s at %s.", a.Label, a.By, a.At.UTC().Format(time.RFC3339))
		if a.Comment != "" {
			fmt.Fprintf(&b, " Comment: %s", a.Comment)
		}
		if a.Changed {
			b.WriteString(" They changed the draft; reply.draft has it as they left it.")
		}
	}
	if q.MayAnswer {
		b.WriteString("\n\nIt waits on the person you act for, who answers in CoDNA's web pages.")
	}
	return b.String()
}

// describeQuestionError is describeError, for a question rather than a page.
func describeQuestionError(action string, err error) string {
	if errors.Is(err, domain.ErrNotFound) {
		return fmt.Sprintf("Could not %s: no such question, or it is not yours to see. list_questions has the ones you can.", action)
	}
	return describeError(action, err)
}

// questionURL is where a question is answered in the web UI, or "" without
// a public URL.
func (s *Server) questionURL(id uuid.UUID) string {
	if s.cfg.PublicURL == "" {
		return ""
	}
	return strings.TrimRight(s.cfg.PublicURL, "/") + "/questions/" + id.String()
}
