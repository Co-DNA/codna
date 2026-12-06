package api_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/testidp"
)

// A question over the API the web uses (adr/0045): put by a person, it
// waits in its answerer's inbox and is answered from the web pages, where
// the person is signed in. The same person's token cannot answer it: an
// answer is the person's own click, never their tools'.
func TestAQuestionIsAnsweredOnlyFromTheWebPages(t *testing.T) {
	setup(t)
	dana := personClient(t, "dana@acme.test", "Dana")
	nino := personClient(t, "nino@acme.test", "Nino")

	status, body := dana.do("POST", "/api/questions", map[string]any{
		"to": []string{"nino@acme.test"}, "text": "Send this reply?", "draft": "Dear customer",
		"answers": []map[string]any{{"label": "Send it", "changes": true}, {"label": "Don't send", "comment": true}},
		"data":    map[string]any{"ticket": 4471},
	})
	if status != http.StatusCreated {
		t.Fatalf("put = %d (%v)", status, body)
	}
	q := body["question"].(map[string]any)
	id := q["id"].(string)
	if q["status"] != "waiting" || q["mine"] != true || q["reply"] == nil {
		t.Errorf("put = %v", q)
	}

	_, counts := nino.do("GET", "/api/me/inbox-counts", nil)
	if counts["questions"] != float64(1) {
		t.Errorf("nino's inbox counts = %v", counts)
	}
	_, mine := nino.do("GET", "/api/me/questions", nil)
	list := mine["questions"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["may_answer"] != true || list[0].(map[string]any)["reply"] != nil {
		t.Fatalf("nino's questions = %v", mine)
	}

	tool := newClient(t)
	tool.auth = idp.Mint(t, testidp.TokenOpts{Subject: "sub-nino", Email: "nino@acme.test", Name: "Nino", Audience: "codna-mcp"})
	if status, body := tool.do("POST", "/api/questions/"+id+"/answer", map[string]any{"answer": "Send it"}); status != http.StatusForbidden ||
		!strings.Contains(errMessage(body), "/mcp") {
		t.Fatalf("answered with a token = %d (%v)", status, body)
	}
	if status, body := dana.do("POST", "/api/questions/"+id+"/answer", map[string]any{"answer": "Send it"}); status != http.StatusForbidden {
		t.Fatalf("the asker answered = %d (%v)", status, body)
	}
	if status, body := nino.do("POST", "/api/questions/"+id+"/answer", map[string]any{"answer": "Don't send"}); status != http.StatusBadRequest &&
		status != http.StatusUnprocessableEntity {
		t.Fatalf("no comment = %d (%v)", status, body)
	}
	status, body = nino.do("POST", "/api/questions/"+id+"/answer", map[string]any{"answer": "Send it", "draft": "Dear Ms Beridze"})
	if status != http.StatusOK {
		t.Fatalf("answer = %d (%v)", status, body)
	}
	if status, _ := nino.do("POST", "/api/questions/"+id+"/answer", map[string]any{"answer": "Send it"}); status != http.StatusConflict {
		t.Errorf("a second answer = %d", status)
	}

	_, got := dana.do("GET", "/api/questions/"+id, nil)
	reply := got["question"].(map[string]any)["reply"].(map[string]any)
	if reply["answer"] != "Send it" || reply["draft"] != "Dear Ms Beridze" || reply["changed"] != true ||
		reply["data"].(map[string]any)["ticket"] != float64(4471) {
		t.Errorf("dana reads %v", reply)
	}
	stranger := personClient(t, "sam@acme.test", "Sam")
	if status, _ := stranger.do("GET", "/api/questions/"+id, nil); status != http.StatusNotFound {
		t.Errorf("a stranger read it: %d", status)
	}
}
