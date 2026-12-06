package mcpserver_test

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/question"
)

// A question over MCP (docs/adr/0045): an agent asks a person, who finds it in
// pending_decisions but cannot answer it with any tool; once they answer in
// the web pages, the agent reads the answer, and so do the people who answer
// for it.
func TestAnAgentAsksAPersonAndReadsTheAnswerOverMCP(t *testing.T) {
	h := setup(t)
	person := h.connect(t, "sub-dana", "dana@acme.test")
	nino := h.connect(t, "sub-nino", "nino@acme.test")
	newAgent(t, h, "bot", "svc-bot", "dana@acme.test")
	agent := h.connectAgent(t, "svc-bot")

	if out, isErr := call(t, agent, "put_question", map[string]any{
		"to": []string{"agent:bot"}, "text": "x", "answers": []map[string]any{{"label": "Yes"}},
	}); !isErr || !strings.Contains(out, "agents don't answer") {
		t.Errorf("a question to an agent: %v %q", isErr, out)
	}
	var put struct {
		QuestionID string `json:"question_id"`
		Shown      string `json:"shown"`
		URL        string `json:"url"`
	}
	structured(t, agent, "put_question", map[string]any{
		"to": []string{"nino@acme.test"}, "text": "A customer was charged twice. Send this reply?",
		"draft":   "Dear customer, we are sorry.",
		"answers": []map[string]any{{"label": "Send it", "changes": true}, {"label": "Don't send", "comment": true}},
		"data":    map[string]any{"run": "lg-8812"},
	}, &put)
	if put.QuestionID == "" || !strings.HasPrefix(put.Shown, "sha256:") || put.URL != "http://codna.test/questions/"+put.QuestionID {
		t.Fatalf("put_question = %+v", put)
	}

	var waiting struct {
		Questions []struct {
			QuestionID string `json:"question_id"`
			AskedBy    string `json:"asked_by"`
			MayAnswer  bool   `json:"may_answer"`
			Reply      any    `json:"reply"`
		} `json:"questions"`
	}
	structured(t, nino, "pending_decisions", nil, &waiting)
	if len(waiting.Questions) != 1 || waiting.Questions[0].AskedBy != "agent:bot" || !waiting.Questions[0].MayAnswer || waiting.Questions[0].Reply != nil {
		t.Fatalf("nino's pending_decisions = %+v", waiting)
	}
	tools, err := nino.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		if strings.Contains(tool.Name, "answer") {
			t.Errorf("a tool answers questions: %s", tool.Name)
		}
	}

	id := uuid.MustParse(put.QuestionID)
	answerer := actorFor(t, h, "nino@acme.test")
	answerer.Via = domain.AuthSession
	softer := "Dear customer, we are very sorry."
	if _, err := question.New(st).Answer(context.Background(), answerer, id, question.AnswerInput{Answer: "Send it", Draft: &softer}); err != nil {
		t.Fatal(err)
	}

	var got struct {
		Status string `json:"status"`
		Reply  *struct {
			Answer  string                 `json:"answer"`
			By      struct{ Email string } `json:"by"`
			Draft   *string                `json:"draft"`
			Changed bool                   `json:"changed"`
			Shown   string                 `json:"shown"`
			Data    map[string]any         `json:"data"`
		} `json:"reply"`
	}
	structured(t, agent, "get_question", map[string]any{"question_id": put.QuestionID}, &got)
	if got.Status != question.Answered || got.Reply == nil || got.Reply.Answer != "Send it" || got.Reply.By.Email != "nino@acme.test" ||
		got.Reply.Draft == nil || *got.Reply.Draft != softer || !got.Reply.Changed || got.Reply.Shown != put.Shown ||
		got.Reply.Data["run"] != "lg-8812" {
		t.Fatalf("the agent read %+v (%+v)", got, got.Reply)
	}
	// Dana answers for the agent, and reads what came back too.
	got.Reply = nil
	structured(t, person, "get_question", map[string]any{"question_id": put.QuestionID}, &got)
	if got.Reply == nil || got.Reply.Answer != "Send it" {
		t.Errorf("the agent's responsible person read %+v", got)
	}
	if out, isErr := call(t, agent, "withdraw_question", map[string]any{"question_id": put.QuestionID}); !isErr || !strings.Contains(out, "already answered") {
		t.Errorf("withdrawing an answered question: %v %q", isErr, out)
	}
}
