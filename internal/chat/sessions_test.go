package chat_test

import (
	"errors"
	"fmt"
	"sort"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/chat"
	"github.com/Co-DNA/codna/internal/domain"
)

// A person keeps several open conversations, each answering on its own
// (docs/adr/0070, phase 2).

// allSettled waits until none of the person's open conversations is
// answering, and answers their state.
func (h *harness) allSettled(t *testing.T) chat.State {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		s, err := h.chat.State(ctx(), h.ana)
		if err != nil {
			t.Fatal(err)
		}
		working := 0
		for _, c := range s.Open {
			if c.State == chat.StateWorking {
				working++
			}
		}
		if working == 0 {
			return s
		}
		if time.Now().After(deadline) {
			t.Fatalf("still working: %+v", s.Open)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestAPersonKeepsSeveralConversationsAnsweringAtOnce(t *testing.T) {
	h, release := held(t)
	h.prov.scripts = [][]string{says("One."), says("Two."), says("Three.")}

	first, err := h.chat.StartSend(ctx(), h.ana, "First?", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	h.begun(t)
	var started []uuid.UUID
	started = append(started, first.Conversation)
	for _, q := range []string{"Second?", "Third?"} {
		s, err := h.chat.StartSendTo(ctx(), h.ana, chat.Into{New: true}, q, "", nil)
		if err != nil {
			t.Fatalf("%s while another answers: %v", q, err)
		}
		h.begun(t)
		started = append(started, s.Conversation)
	}
	if started[0] == started[1] || started[1] == started[2] {
		t.Fatalf("new conversations were not new: %v", started)
	}

	// A fourth waits until one of them is done, and leaves no conversation
	// behind.
	if _, err := h.chat.StartSendTo(ctx(), h.ana, chat.Into{New: true}, "Fourth?", "", nil); !errors.Is(err, domain.ErrConflict) {
		t.Errorf("a fourth answer at once: %v", err)
	}
	// So does a second message in one that answers.
	if _, err := h.chat.StartSendTo(ctx(), h.ana, chat.Into{Conversation: started[0]}, "More?", "", nil); !errors.Is(err, domain.ErrConflict) {
		t.Errorf("a second message in an answering conversation: %v", err)
	}
	s, err := h.chat.State(ctx(), h.ana)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Open) != chat.MaxAnswering {
		t.Fatalf("open = %+v", s.Open)
	}
	for _, c := range s.Open {
		if c.State != chat.StateWorking {
			t.Errorf("%s is %q while it answers", c.Title, c.State)
		}
	}
	// The latest first, the full one among them.
	if s.Open[0].ID != started[2] || s.Conversation == nil || s.Conversation.ID != started[2] {
		t.Errorf("latest = %v, conversation %v; want %v", s.Open[0].ID, s.Conversation, started[2])
	}

	release()
	s = h.allSettled(t)
	var answers []string
	for _, id := range started {
		c, err := h.chat.Closed(ctx(), h.ana, id)
		if err != nil {
			t.Fatal(err)
		}
		if len(c.Items) != 2 || c.State != chat.StateIdle {
			t.Fatalf("%s: state %q items %+v", c.Title, c.State, c.Items)
		}
		answers = append(answers, c.Items[1].Text)
	}
	sort.Strings(answers)
	if fmt.Sprint(answers) != "[One. Three. Two.]" {
		t.Errorf("each answered once in its own conversation: %v", answers)
	}

	// Closing one leaves the others open; it is there to read.
	if err := h.chat.Close(ctx(), h.ana, started[1]); err != nil {
		t.Fatal(err)
	}
	s, err = h.chat.State(ctx(), h.ana)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Open) != 2 || len(s.Closed) != 1 || s.Closed[0].ID != started[1] {
		t.Errorf("after closing one: open %+v closed %+v", s.Open, s.Closed)
	}
	// A message to a closed one is refused, and to someone else's is not
	// found.
	if _, err := h.chat.StartSendTo(ctx(), h.ana, chat.Into{Conversation: started[1]}, "Again?", "", nil); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("to a closed conversation: %v", err)
	}
	ben := person(t, "ben")
	if _, err := h.chat.StartSendTo(ctx(), ben, chat.Into{Conversation: started[0]}, "Hi?", "", nil); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("to someone else's conversation: %v", err)
	}
	if err := h.chat.Close(ctx(), ben, started[0]); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("closing someone else's conversation: %v", err)
	}
}

func TestAMessageGoesToTheConversationItNames(t *testing.T) {
	h := setup(t)
	if err := h.chat.SetDefaultBudget(ctx(), mgmt, 500); err != nil {
		t.Fatal(err)
	}
	h.prov.scripts = [][]string{says("A."), says("B."), says("A again."), says("Latest.")}
	var ev events
	if err := h.chat.Send(ctx(), h.ana, "In A?", "", nil, ev.emit); err != nil {
		t.Fatal(err)
	}
	if err := h.chat.SendTo(ctx(), h.ana, chat.Into{New: true}, "In B?", "", nil, ev.emit); err != nil {
		t.Fatal(err)
	}
	s, err := h.chat.State(ctx(), h.ana)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Open) != 2 {
		t.Fatalf("open = %+v", s.Open)
	}
	b, a := s.Open[0].ID, s.Open[1].ID
	if err := h.chat.SendTo(ctx(), h.ana, chat.Into{Conversation: a}, "Back in A?", "", nil, ev.emit); err != nil {
		t.Fatal(err)
	}
	ca, _ := h.chat.Closed(ctx(), h.ana, a)
	cb, _ := h.chat.Closed(ctx(), h.ana, b)
	if len(ca.Items) != 4 || ca.Items[3].Text != "A again." || len(cb.Items) != 2 {
		t.Errorf("A = %+v\nB = %+v", ca.Items, cb.Items)
	}
	// The model was given only the conversation it answered in.
	if msgs := h.prov.lastMessages(); len(msgs) != 3 {
		t.Errorf("model was sent %d messages for A", len(msgs))
	}
	// With none named, a message goes to the one that moved last: A now.
	if err := h.chat.Send(ctx(), h.ana, "Which?", "", nil, ev.emit); err != nil {
		t.Fatal(err)
	}
	if ca, _ = h.chat.Closed(ctx(), h.ana, a); len(ca.Items) != 6 {
		t.Errorf("a message with none named went elsewhere: A has %d items", len(ca.Items))
	}
}

func TestOpeningOneTooManyClosesTheOneLeftLongest(t *testing.T) {
	h := setup(t)
	if err := h.chat.SetDefaultBudget(ctx(), mgmt, 5000); err != nil {
		t.Fatal(err)
	}
	for i := 0; i <= chat.MaxOpen; i++ {
		h.prov.scripts = append(h.prov.scripts, says("Fine."))
	}
	var ev events
	var first uuid.UUID
	for i := 0; i <= chat.MaxOpen; i++ {
		if err := h.chat.SendTo(ctx(), h.ana, chat.Into{New: true}, fmt.Sprintf("Number %d?", i), "", nil, ev.emit); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			s, _ := h.chat.State(ctx(), h.ana)
			first = s.Open[0].ID
		}
	}
	s, err := h.chat.State(ctx(), h.ana)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Open) != chat.MaxOpen || len(s.Closed) != 1 || s.Closed[0].ID != first {
		t.Errorf("open %d, closed %+v; want the first closed", len(s.Open), s.Closed)
	}
}
