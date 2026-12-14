package chat_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Co-DNA/codna/internal/chat"
	"github.com/Co-DNA/codna/internal/domain"
)

// An answer runs on the server, not in the request that asked for it
// (docs/adr/0070).

// held is a harness whose model holds its next answer, mid-sentence, until
// released.
func held(t *testing.T) (*harness, func()) {
	t.Helper()
	h := setup(t)
	if err := h.chat.SetDefaultBudget(ctx(), mgmt, 500); err != nil {
		t.Fatal(err)
	}
	gate := make(chan struct{})
	h.prov.mu.Lock()
	h.prov.gate, h.prov.begun = gate, make(chan struct{}, 4)
	h.prov.mu.Unlock()
	var once bool
	release := func() {
		if !once {
			once = true
			close(gate)
		}
	}
	t.Cleanup(release)
	return h, release
}

// begun waits until the model is answering.
func (h *harness) begun(t *testing.T) {
	t.Helper()
	select {
	case <-h.prov.begun:
	case <-time.After(10 * time.Second):
		t.Fatal("the model was never asked")
	}
}

// settled waits until the conversation is no longer working, and answers its
// state.
func (h *harness) settled(t *testing.T) chat.State {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		s, err := h.chat.State(ctx(), h.ana)
		if err != nil {
			t.Fatal(err)
		}
		if s.Conversation != nil && s.Conversation.State != chat.StateWorking {
			return s
		}
		if time.Now().After(deadline) {
			t.Fatalf("still working: %+v", s.Conversation)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestAnAnswerGoesOnWhenTheWindowCloses(t *testing.T) {
	h, release := held(t)
	h.prov.scripts = [][]string{says("Twenty-five days a year.")}

	follow, closeWindow := context.WithCancel(ctx())
	done := make(chan error, 1)
	var ev events
	go func() { done <- h.chat.Send(follow, h.ana, "How much leave?", "", nil, ev.emit) }()
	h.begun(t)

	// The window closes mid-answer: the following ends, the answer does not.
	closeWindow()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	s, err := h.chat.State(ctx(), h.ana)
	if err != nil {
		t.Fatal(err)
	}
	c := s.Conversation
	if c.State != chat.StateWorking || !s.Busy || c.Running == nil {
		t.Fatalf("while it answers: state %q busy %v running %+v", c.State, s.Busy, c.Running)
	}
	// What the answer has written so far comes from following it: the
	// conversation ends at the person's message.
	if len(c.Items) != 1 || c.Items[0].Role != "user" {
		t.Errorf("items while answering = %+v", c.Items)
	}
	// A second message waits for the first, from any window.
	if _, err := h.chat.StartSend(ctx(), h.ana, "And sick days?", "", nil); !errors.Is(err, domain.ErrConflict) {
		t.Errorf("a second message while answering: %v", err)
	}

	release()
	s = h.settled(t)
	c = s.Conversation
	if c.State != chat.StateIdle || s.Busy || c.Running != nil {
		t.Errorf("after: state %q busy %v running %+v", c.State, s.Busy, c.Running)
	}
	if len(c.Items) != 2 || c.Items[1].Text != "Twenty-five days a year." {
		t.Errorf("items after = %+v", c.Items)
	}
}

func TestAWindowFollowsAnAnswerFromWhereItWas(t *testing.T) {
	h, release := held(t)
	h.prov.scripts = [][]string{
		callsTool("toolu_1", "search", `{"query":"leave"}`, 100),
		says("Twenty-five days."),
	}
	started, err := h.chat.StartSend(ctx(), h.ana, "How much leave?", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	h.begun(t) // the first call, which asks for the search
	release()  // every later call goes straight through
	h.settled(t)

	// The answer has ended, and nothing follows it any more.
	var after events
	if err := h.chat.Follow(ctx(), h.ana, started.Conversation, 0, after.emit); err != nil {
		t.Fatal(err)
	}
	if len(after) != 0 {
		t.Errorf("following an ended answer: %s", after.kinds())
	}
	// Someone else's conversation is not there to follow.
	bo := person(t, "bo")
	if err := h.chat.Follow(ctx(), bo, started.Conversation, 0, after.emit); !errors.Is(err, domain.ErrForbidden) && !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("following another's conversation: %v", err)
	}
}

func TestEveryEventOfAnAnswerIsNumberedAndCanBeFollowedAgain(t *testing.T) {
	h, release := held(t)
	h.prov.scripts = [][]string{says("Twenty-five days.")}
	started, err := h.chat.StartSend(ctx(), h.ana, "How much leave?", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	h.begun(t)

	// A window follows from the start and gets the first event: which
	// conversation it runs in.
	var first []chat.Event
	followCtx, stopFollowing := context.WithCancel(ctx())
	got := make(chan struct{}, 8)
	go func() {
		_ = h.chat.Follow(followCtx, h.ana, started.Conversation, 0, func(ev chat.Event) { first = append(first, ev); got <- struct{}{} })
	}()
	<-got
	stopFollowing()
	if first[0].Type != chat.EventStarted || first[0].Seq != 1 || first[0].Conversation == nil || *first[0].Conversation != started.Conversation {
		t.Fatalf("first event = %+v", first[0])
	}

	// Another follows from after it, and gets the rest, numbered on.
	release()
	var rest []chat.Event
	if err := h.chat.Follow(ctx(), h.ana, started.Conversation, 1, func(ev chat.Event) { rest = append(rest, ev) }); err != nil {
		t.Fatal(err)
	}
	if len(rest) < 2 || rest[0].Seq != 2 || rest[len(rest)-1].Type != chat.EventDone {
		t.Fatalf("rest = %+v", rest)
	}
	for i, ev := range rest {
		if ev.Seq != i+2 {
			t.Errorf("event %d numbered %d", i, ev.Seq)
		}
	}
}

func TestStopStopsAnAnswerAndItStaysMarkedUntilSeen(t *testing.T) {
	h, _ := held(t)
	h.prov.scripts = [][]string{says("Twenty-five days a year.")}
	var ev events
	done := make(chan error, 1)
	go func() { done <- h.chat.Send(ctx(), h.ana, "How much leave?", "", nil, ev.emit) }()
	h.begun(t)

	s, _ := h.chat.State(ctx(), h.ana)
	conv := s.Conversation.ID
	bo := person(t, "bo")
	if err := h.chat.Stop(ctx(), bo, conv); !errors.Is(err, domain.ErrForbidden) && !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("another person stops it: %v", err)
	}
	if err := h.chat.Stop(ctx(), h.ana, conv); err != nil {
		t.Fatal(err)
	}
	// The window following it hears that it stopped, and why.
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if last := ev[len(ev)-1]; last.Type != chat.EventStopped || last.Reason != "Stopped." {
		t.Errorf("last event = %+v", last)
	}
	s = h.settled(t)
	c := s.Conversation
	if c.State != chat.StateStopped || c.StateReason != "Stopped." || !c.Unseen {
		t.Errorf("stopped: %q %q unseen %v", c.State, c.StateReason, c.Unseen)
	}
	// What it had written by then is kept.
	if items := c.Items; len(items) != 2 || items[1].Role != "assistant" || items[1].Text == "" {
		t.Errorf("items after the stop = %+v", items)
	}
	if err := h.chat.Seen(ctx(), h.ana, conv); err != nil {
		t.Fatal(err)
	}
	s, _ = h.chat.State(ctx(), h.ana)
	if s.Conversation.Unseen {
		t.Error("still unseen once seen")
	}
	// Stopped, the conversation takes the next message.
	h.prov.mu.Lock()
	h.prov.gate = nil
	h.prov.scripts = [][]string{says("Twenty-five.")}
	h.prov.mu.Unlock()
	var again events
	if err := h.chat.Send(ctx(), h.ana, "How much leave, then?", "", nil, again.emit); err != nil {
		t.Fatal(err)
	}
	if again.kinds() != "text done" {
		t.Errorf("after a stop: %s", again.kinds())
	}
}

func TestAnAnswerAServerLostIsFailedAndTheConversationGoesOn(t *testing.T) {
	h := setup(t)
	if err := h.chat.SetDefaultBudget(ctx(), mgmt, 500); err != nil {
		t.Fatal(err)
	}
	h.prov.scripts = [][]string{says("Hello.")}
	var ev events
	if err := h.chat.Send(ctx(), h.ana, "Hello", "", nil, ev.emit); err != nil {
		t.Fatal(err)
	}
	s, _ := h.chat.State(ctx(), h.ana)
	conv := s.Conversation.ID
	// Another server took it and went away mid-answer: its lease ran out.
	if _, err := st.Pool().Exec(ctx(), `UPDATE chat_conversations SET state = 'working', lease_holder = 'gone', lease_until = now() - interval '1 minute' WHERE id = $1`, conv); err != nil {
		t.Fatal(err)
	}
	s, _ = h.chat.State(ctx(), h.ana)
	if c := s.Conversation; c.State != chat.StateFailed || c.StateReason == "" || s.Busy {
		t.Errorf("a lost answer reads as %q %q busy %v", c.State, c.StateReason, s.Busy)
	}
	// The sweep marks it so; it runs as the process starts.
	sweep, stopSweep := context.WithCancel(ctx())
	swept := make(chan error, 1)
	go func() { swept <- h.chat.RunAnswers(sweep) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var state string
		if err := st.Pool().QueryRow(ctx(), `SELECT state FROM chat_conversations WHERE id = $1`, conv).Scan(&state); err != nil {
			t.Fatal(err)
		}
		if state == chat.StateFailed {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("not swept: %s", state)
		}
		time.Sleep(20 * time.Millisecond)
	}
	// And the conversation takes the next message.
	h.prov.scripts = [][]string{says("Hello again.")}
	var again events
	if err := h.chat.Send(ctx(), h.ana, "Hello?", "", nil, again.emit); err != nil {
		t.Fatal(err)
	}
	if again.kinds() != "text done" {
		t.Errorf("after a lost answer: %s", again.kinds())
	}
	stopSweep()
	if err := <-swept; err != nil {
		t.Fatal(err)
	}
}

func TestAnAnswerRunningAsTheServerStopsSaysSo(t *testing.T) {
	h, _ := held(t)
	life, shutdown := context.WithCancel(ctx())
	stopped := make(chan error, 1)
	go func() { stopped <- h.chat.RunAnswers(life) }()
	time.Sleep(50 * time.Millisecond) // RunAnswers takes over the answers' context

	h.prov.scripts = [][]string{says("Twenty-five days a year.")}
	var ev events
	done := make(chan error, 1)
	go func() { done <- h.chat.Send(ctx(), h.ana, "How much leave?", "", nil, ev.emit) }()
	h.begun(t)
	shutdown()
	if err := <-stopped; err != nil {
		t.Fatal(err)
	}
	<-done
	s := h.settled(t)
	if c := s.Conversation; c.State != chat.StateStopped || c.StateReason == "" || c.StateReason == "Stopped." {
		t.Errorf("an answer cut by a restart reads as %q %q", c.State, c.StateReason)
	}
}
