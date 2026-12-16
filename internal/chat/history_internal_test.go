package chat

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/model"
)

func say(role, text string) stored {
	return stored{Message: model.Message{Role: role, Blocks: []model.Block{{Type: model.BlockText, Text: text}}}}
}

func use(id, name, input string) stored {
	return stored{Message: model.Message{Role: "assistant", Blocks: []model.Block{{Type: model.BlockToolUse, ID: id, Name: name, Input: json.RawMessage(input)}}}}
}

func result(id, text string) stored {
	return stored{Message: model.Message{Role: "user", Blocks: []model.Block{{Type: model.BlockToolResult, ID: id, Text: text}}}}
}

// What tools answered before the person's latest message is sent cut to
// its start, the same way on every call; the turn in progress, short
// answers and the messages kept are left as they were.
func TestEarlierTurnsAreSentCut(t *testing.T) {
	page := "Read wiki:hr/leave\n\n" + strings.Repeat("Leave is booked in the HR system. ", 300)
	saved := `{"title":"Notes","content":"` + strings.Repeat("a", 5000) + `","space":"output"}`
	msgs := []stored{
		say("user", "What does the leave policy say?"),
		use("t1", "get_document", `{"document":"wiki:hr/leave"}`),
		result("t1", page),
		use("t2", "search", `{"query":"leave"}`),
		result("t2", "3 matches"),
		use("t3", "create_document", saved),
		result("t3", "Created output:notes"),
		say("assistant", "It is booked in the HR system."),
		say("user", "And sick leave?"),
		use("t4", "get_document", `{"document":"wiki:hr/sick"}`),
		result("t4", page),
		// The person deciding on a change goes on with the same turn.
		result("t5", page),
	}
	got := trimmed(msgs)
	first := got[2].Blocks[0].Text
	if !strings.HasPrefix(first, page[:OldResultChars]) || len([]rune(first)) > OldResultChars+200 ||
		!strings.Contains(first, "Only the first 2000 of 10220 characters") {
		t.Errorf("an earlier turn's page read was sent as %d characters: %q", len(first), first[len(first)-200:])
	}
	if got[4].Blocks[0].Text != "3 matches" || string(got[1].Blocks[0].Input) != `{"document":"wiki:hr/leave"}` {
		t.Errorf("short blocks changed: %+v %+v", got[4].Blocks[0], got[1].Blocks[0])
	}
	var in map[string]string
	if err := json.Unmarshal(got[5].Blocks[0].Input, &in); err != nil {
		t.Fatalf("a cut call's input is no longer JSON: %v", err)
	}
	if in["title"] != "Notes" || in["space"] != "output" || !strings.HasPrefix(in["content"], strings.Repeat("a", OldResultChars)+"… [3000 more characters") {
		t.Errorf("a saved page's call was sent as %v", in)
	}
	if got[10].Blocks[0].Text != page || got[11].Blocks[0].Text != page {
		t.Error("the turn in progress was cut")
	}
	if msgs[2].Blocks[0].Text != page || !strings.Contains(string(msgs[5].Blocks[0].Input), strings.Repeat("a", 5000)) {
		t.Error("the messages kept were changed")
	}
	again := trimmed(msgs)
	a, _ := json.Marshal(plain(got))
	b, _ := json.Marshal(plain(again))
	if string(a) != string(b) {
		t.Error("the same conversation is cut differently on another call, so the provider's cache misses")
	}
	if one := msgs[:8]; len(trimmed(one)) != 8 || trimmed(one)[2].Blocks[0].Text != page {
		t.Error("a conversation of one turn was cut")
	}
}

// A turn closed by the person's next message is the only one newly cut:
// the conversation before it is sent as it was on the call before.
func TestOnlyTheTurnJustClosedIsNewlyCut(t *testing.T) {
	page := strings.Repeat("x", 5000)
	turn := func(n string) []stored {
		return []stored{say("user", "q"+n), use(n, "get_document", `{}`), result(n, page), say("assistant", "a"+n)}
	}
	two := append(turn("1"), turn("2")...)
	three := append(append([]stored{}, two...), turn("3")...)
	before, _ := json.Marshal(plain(trimmed(append(two, say("user", "q3")))))
	after, _ := json.Marshal(plain(trimmed(three)[:9]))
	if string(before) != string(after) {
		t.Error("what was sent before the third turn changed when it ended")
	}
}
