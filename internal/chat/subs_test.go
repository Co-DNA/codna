package chat_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/chat"
	"github.com/Co-DNA/codna/internal/domain"
)

// Sub-sessions (docs/adr/0070, phase 3): a conversation starts others that
// work side by side, and goes on with their reports.

// lastResult is the text of the last tool result in a call the provider
// was sent, and the id of the call it answers: "" when the last message is
// the person's text.
func lastResult(sent string) (id, text string) {
	var body struct {
		Messages []struct {
			Role    string `json:"role"`
			Content any    `json:"content"`
		} `json:"messages"`
	}
	_ = json.Unmarshal([]byte(sent), &body)
	if len(body.Messages) == 0 {
		return "", ""
	}
	blocks, _ := body.Messages[len(body.Messages)-1].Content.([]any)
	for i := len(blocks) - 1; i >= 0; i-- {
		b, _ := blocks[i].(map[string]any)
		if b["type"] == "tool_result" {
			id, _ = b["tool_use_id"].(string)
			switch c := b["content"].(type) {
			case string:
				text = c
			case []any:
				for _, x := range c {
					if m, ok := x.(map[string]any); ok {
						t, _ := m["text"].(string)
						text += t
					}
				}
			}
			return id, text
		}
	}
	return "", ""
}

// conv waits until one of Ana's conversations is in state, and answers it.
func (h *harness) conv(t *testing.T, id uuid.UUID, state string) chat.Conversation {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		c, err := h.chat.Closed(ctx(), h.ana, id)
		if err != nil {
			t.Fatal(err)
		}
		if c.State == state {
			return c
		}
		if time.Now().After(deadline) {
			t.Fatalf("conversation is %s (%s), not %s", c.State, c.StateReason, state)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func lastText(c chat.Conversation) string {
	for i := len(c.Items) - 1; i >= 0; i-- {
		if c.Items[i].Text != "" {
			return c.Items[i].Text
		}
	}
	return ""
}

// The plan's own test: two pages checked side by side, one sub-session
// each, then summarised from their reports. The person says yes to the
// first sub-session only; the one in write mode changes a page without
// asking.
func TestAConversationRunsSubSessionsSideBySideAndSummarisesTheirReports(t *testing.T) {
	h := setup(t)
	if err := h.chat.SetDefaultBudget(ctx(), mgmt, 500); err != nil {
		t.Fatal(err)
	}
	var summarySent string
	h.prov.pick = func(sent string) []string {
		id, text := lastResult(sent)
		switch {
		case strings.Contains(sent, "sub-session called check-a"):
			return says("Page A matches the policy.")
		case strings.Contains(sent, "sub-session called check-b"):
			if id == "" {
				return callsTool("c1", "create_document", `{"title":"B fixes","space":"output"}`, 100)
			}
			return says("Page B was off; I wrote B fixes.")
		}
		switch id {
		case "":
			return callsTool("s1", "start_session", `{"brief":"Check page A against the policy.","name":"check-a","mode":"read"}`, 100)
		case "s1":
			return callsTool("s2", "start_session", `{"brief":"Check page B against the policy and write what to fix.","name":"check-b"}`, 100)
		case "s2":
			return callsTool("w1", "wait_sessions", `{}`, 100)
		case "w1":
			summarySent = text
			return says("Both checked: A is fine, B needed fixes.")
		}
		return nil
	}

	var ev events
	if err := h.chat.Send(ctx(), h.ana, "Check pages A and B against the policy, one sub-session each, then summarise.", "", nil, ev.emit); err != nil {
		t.Fatal(err)
	}
	// The first start asks.
	if ev.last().Type != chat.EventWaiting {
		t.Fatalf("the first sub-session did not ask: %s", ev.kinds())
	}
	s, err := h.chat.State(ctx(), h.ana)
	if err != nil {
		t.Fatal(err)
	}
	parent := s.Conversation.ID
	if tl := s.Conversation.Items[len(s.Conversation.Items)-1].Tools[0]; tl.Name != "start_session" || !tl.Asks || !strings.Contains(tl.Sentence, "Start a sub-session, only reading") {
		t.Fatalf("what was asked: %+v", tl)
	}

	ev = nil
	if err := h.chat.DecideIn(ctx(), h.ana, parent, []chat.Decision{{ID: "s1", Do: true}}, ev.emit); err != nil {
		t.Fatal(err)
	}
	if ev.last().Type != chat.EventHeld {
		t.Fatalf("the conversation did not wait for its sub-sessions: %s", ev.kinds())
	}

	c := h.conv(t, parent, chat.StateIdle)
	if got := lastText(c); got != "Both checked: A is fine, B needed fixes." {
		t.Errorf("summary: %q", got)
	}
	if !strings.Contains(summarySent, "Page A matches the policy.") || !strings.Contains(summarySent, "Page B was off") {
		t.Errorf("the wait was not answered with both reports: %q", summarySent)
	}
	if len(c.Subs) != 2 {
		t.Fatalf("sub-sessions: %+v", c.Subs)
	}
	for _, sub := range c.Subs {
		if sub.State != chat.StateDone || sub.Report == nil || sub.Report.CostMicros <= 0 {
			t.Errorf("%s: %+v", sub.Name, sub)
		}
	}
	if c.Subs[0].Mode != chat.ModeRead || c.Subs[1].Mode != chat.ModeWrite {
		t.Errorf("modes: %s, %s", c.Subs[0].Mode, c.Subs[1].Mode)
	}
	// Write mode changed a page without asking.
	if got := h.tools.list(); len(got) != 1 || got[0] != "create:B fixes" {
		t.Errorf("tools run: %v", got)
	}

	// The list shows them under their conversation, and a child is opened
	// as a conversation of its own.
	s, err = h.chat.State(ctx(), h.ana)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Open) != 1 || len(s.Open[0].Subs) != 2 {
		t.Fatalf("open: %+v", s.Open)
	}
	child, err := h.chat.Closed(ctx(), h.ana, s.Open[0].Subs[1].ID)
	if err != nil {
		t.Fatal(err)
	}
	if child.Parent == nil || *child.Parent != parent || child.Name != "check-b" || child.Report == nil {
		t.Errorf("child: %+v", child)
	}

	// Closing the conversation closes its sub-sessions.
	if err := h.chat.Close(ctx(), h.ana, parent); err != nil {
		t.Fatal(err)
	}
	if s, err = h.chat.State(ctx(), h.ana); err != nil || len(s.Open) != 0 {
		t.Fatalf("after closing: %+v %v", s.Open, err)
	}
	if child, _ = h.chat.Closed(ctx(), h.ana, child.ID); child.ClosedAt == nil {
		t.Error("the sub-session stayed open")
	}
}

// A sub-session's mode decides what it may change: read refuses, write
// still asks before sending outside CoDNA, and a sub-session starts none of
// its own.
func TestASubSessionChangesOnlyWhatItsModeAllows(t *testing.T) {
	h := setup(t)
	if err := h.chat.SetDefaultBudget(ctx(), mgmt, 500); err != nil {
		t.Fatal(err)
	}
	var readSent, writeSent string
	h.prov.pick = func(sent string) []string {
		id, text := lastResult(sent)
		switch {
		case strings.Contains(sent, "sub-session called reader"):
			if id == "" {
				readSent = sent
				return callsTool("r1", "create_document", `{"title":"Nope","space":"output"}`, 100)
			}
			return says("Refused: " + text)
		case strings.Contains(sent, "sub-session called writer"):
			if id == "" {
				writeSent = sent
				return callsTool("x1", "send_to_connection", `{"connection":"slack","payload":"hi"}`, 100)
			}
			return says("Sent.")
		}
		switch id {
		case "":
			return callsTool("s1", "start_session", `{"brief":"Read only.","name":"reader","mode":"read"}`, 100)
		case "s1":
			return callsTool("s2", "start_session", `{"brief":"Tell Slack.","name":"writer"}`, 100)
		case "s2":
			return callsTool("w1", "wait_sessions", `{"names":["reader"]}`, 100)
		case "w1":
			return says("Done.")
		}
		return nil
	}
	var ev events
	if err := h.chat.Send(ctx(), h.ana, "Go.", "", nil, ev.emit); err != nil {
		t.Fatal(err)
	}
	s, _ := h.chat.State(ctx(), h.ana)
	parent := s.Conversation.ID
	if err := h.chat.DecideIn(ctx(), h.ana, parent, []chat.Decision{{ID: "s1", Do: true}}, ev.emit); err != nil {
		t.Fatal(err)
	}
	c := h.conv(t, parent, chat.StateIdle)
	var reader, writer chat.Sub
	for _, sub := range c.Subs {
		switch sub.Name {
		case "reader":
			reader = sub
		case "writer":
			writer = sub
		}
	}
	if reader.Report == nil || !strings.Contains(reader.Report.Answer, "only reads") {
		t.Errorf("reader: %+v", reader)
	}
	// The writer waits on Ana to send outside, as any conversation would.
	w := h.conv(t, writer.ID, chat.StateWaiting)
	if tl := w.Items[len(w.Items)-1].Tools[0]; tl.Name != "send_to_connection" || !tl.Asks {
		t.Errorf("writer asked: %+v", tl)
	}
	if got := h.tools.list(); len(got) != 0 {
		t.Errorf("tools run: %v", got)
	}
	// Neither is offered sub-sessions of its own, nor memory.
	for _, sent := range []string{readSent, writeSent} {
		if strings.Contains(sent, `"start_session"`) {
			t.Error("a sub-session was offered start_session")
		}
	}
	// Ana decides in the sub-session itself; it then reports.
	if err := h.chat.DecideIn(ctx(), h.ana, writer.ID, []chat.Decision{{ID: "x1", Do: true}}, (&events{}).emit); err != nil {
		t.Fatal(err)
	}
	if got := h.conv(t, writer.ID, chat.StateDone); got.Report == nil || got.Report.Answer != "Sent." {
		t.Errorf("writer report: %+v", got.Report)
	}
}

// Stop on a conversation that waits for its sub-sessions stops them, and
// the conversation with them.
func TestStopStopsAConversationsSubSessions(t *testing.T) {
	h := setup(t)
	if err := h.chat.SetDefaultBudget(ctx(), mgmt, 500); err != nil {
		t.Fatal(err)
	}
	hold, asked := make(chan struct{}), make(chan struct{}, 1)
	defer close(hold)
	h.prov.pick = func(sent string) []string {
		id, _ := lastResult(sent)
		if strings.Contains(sent, "sub-session called slow") {
			asked <- struct{}{}
			<-hold
			return says("Never finished.")
		}
		switch id {
		case "":
			return callsTool("s1", "start_session", `{"brief":"Take your time.","name":"slow"}`, 100)
		case "s1":
			return callsTool("w1", "wait_sessions", `{}`, 100)
		}
		return nil
	}
	if err := h.chat.Send(ctx(), h.ana, "Go.", "", nil, (&events{}).emit); err != nil {
		t.Fatal(err)
	}
	s, _ := h.chat.State(ctx(), h.ana)
	parent := s.Conversation.ID
	if err := h.chat.DecideIn(ctx(), h.ana, parent, []chat.Decision{{ID: "s1", Do: true}}, (&events{}).emit); err != nil {
		t.Fatal(err)
	}
	<-asked
	c := h.conv(t, parent, chat.StateWaitingSessions)
	if len(c.Subs) != 1 || c.Subs[0].State != chat.StateWorking {
		t.Fatalf("subs: %+v", c.Subs)
	}
	// Waiting for a sub-session is not something Ana decides on.
	if err := h.chat.DecideIn(ctx(), h.ana, parent, []chat.Decision{{ID: "w1", Do: true}}, (&events{}).emit); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("deciding on a wait: %v", err)
	}
	if err := h.chat.Stop(ctx(), h.ana, parent); err != nil {
		t.Fatal(err)
	}
	c = h.conv(t, parent, chat.StateStopped)
	sub := h.conv(t, c.Subs[0].ID, chat.StateStopped)
	if sub.Report == nil || sub.Report.State != chat.StateStopped {
		t.Errorf("the stopped sub-session's report: %+v", sub.Report)
	}
	// Once stopped, it closes, and the conversation goes on when Ana writes.
	if err := h.chat.Close(ctx(), h.ana, parent); err != nil {
		t.Fatal(err)
	}
}

// Activity (docs/adr/0070): the list of conversations says what each waits
// on the person for, so it can be answered without opening it; a person
// starts a sub-session of their own, which runs while its conversation
// waits, and its end stays new until they look.
func TestActivityListsWhatWaitsAndAPersonStartsASubSession(t *testing.T) {
	h := setup(t)
	if err := h.chat.SetDefaultBudget(ctx(), mgmt, 500); err != nil {
		t.Fatal(err)
	}
	h.prov.pick = func(sent string) []string {
		if strings.Contains(sent, "sub-session called look-c") {
			return says("Page C reads well.")
		}
		if id, _ := lastResult(sent); id == "" {
			return callsTool("x1", "create_document", `{"title":"Notes","space":"output"}`, 100)
		}
		return says("Made it.")
	}
	var ev events
	if err := h.chat.Send(ctx(), h.ana, "Make me a notes page.", "", nil, ev.emit); err != nil {
		t.Fatal(err)
	}
	s, err := h.chat.State(ctx(), h.ana)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Open) != 1 || s.Open[0].State != chat.StateWaiting || len(s.Open[0].Asking) != 1 || s.Open[0].Asking[0].ID != "x1" ||
		s.Open[0].Asking[0].Tool != "create_document" || s.Open[0].Asking[0].Sentence == "" {
		t.Fatalf("the list does not say what waits: %+v", s.Open)
	}
	parent := s.Open[0].ID

	sub, err := h.chat.StartSub(ctx(), h.ana, parent, chat.Start{Brief: "Look over page C.", Name: "look-c", Mode: chat.ModeRead})
	if err != nil {
		t.Fatal(err)
	}
	if sub.Name != "look-c" || sub.Mode != chat.ModeRead {
		t.Fatalf("started: %+v", sub)
	}
	h.conv(t, sub.ID, chat.StateDone)
	s, err = h.chat.State(ctx(), h.ana)
	if err != nil {
		t.Fatal(err)
	}
	got := s.Open[0].Subs
	if len(got) != 1 || !got[0].Unseen || got[0].Report == nil || got[0].Report.Answer != "Page C reads well." {
		t.Fatalf("the finished sub-session: %+v", got)
	}
	// Its conversation still waits on the person, untouched.
	if s.Open[0].State != chat.StateWaiting {
		t.Fatalf("the conversation is %s", s.Open[0].State)
	}
	if err := h.chat.Seen(ctx(), h.ana, sub.ID); err != nil {
		t.Fatal(err)
	}
	if s, _ = h.chat.State(ctx(), h.ana); s.Open[0].Subs[0].Unseen {
		t.Fatal("seen, it is still new")
	}

	// A sub-session starts none of its own; nobody else's conversation either.
	if _, err := h.chat.StartSub(ctx(), h.ana, sub.ID, chat.Start{Brief: "More."}); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("a sub-session's own: %v", err)
	}
	if _, err := h.chat.StartSub(ctx(), person(t, "ben"), parent, chat.Start{Brief: "Mine."}); err == nil {
		t.Fatal("someone else started one in Ana's conversation")
	}
	if _, err := h.chat.StartSub(ctx(), h.ana, parent, chat.Start{Brief: "  "}); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("an empty brief: %v", err)
	}
}

func TestAnAIToolStartsSessionsAndWaitsForTheirReports(t *testing.T) {
	h := setup(t)
	if err := h.chat.SetDefaultBudget(ctx(), mgmt, 500); err != nil {
		t.Fatal(err)
	}
	h.prov.pick = func(sent string) []string {
		if strings.Contains(sent, "sub-session called check-a") {
			return says("Page A is current.")
		}
		return says("Page B is out of date.")
	}
	sub, err := h.chat.RemoteStart(ctx(), h.ana, "client-1", "Claude Code", chat.Start{Brief: "Check page A.", Name: "check-a"})
	if err != nil {
		t.Fatal(err)
	}
	if sub.Name != "check-a" || sub.Mode != chat.ModeWrite {
		t.Fatalf("started: %+v", sub)
	}
	if _, err := h.chat.RemoteStart(ctx(), h.ana, "client-1", "Claude Code", chat.Start{Brief: "Check page B.", Name: "check-b", Mode: chat.ModeRead}); err != nil {
		t.Fatal(err)
	}
	ended, still, err := h.chat.RemoteWait(ctx(), h.ana, "client-1", nil, false, 20*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if len(ended) != 2 || len(still) != 0 {
		t.Fatalf("ended %d, still %d", len(ended), len(still))
	}
	if r := h.chat.ReportOf(ended[0]); !strings.Contains(r, "Page A is current.") {
		t.Fatalf("report: %s", r)
	}

	// The person sees them in their chat, under one conversation for the tool.
	s, err := h.chat.State(ctx(), h.ana)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Open) != 1 || s.Open[0].Title != "Sessions from Claude Code" || len(s.Open[0].Subs) != 2 {
		t.Fatalf("the person's chat: %+v", s.Open)
	}

	// Another tool has sessions of its own; another person sees none of these.
	if all, _ := h.chat.RemoteSessions(ctx(), h.ana, "client-2"); len(all) != 0 {
		t.Fatalf("another tool sees %d", len(all))
	}
	if all, _ := h.chat.RemoteSessions(ctx(), person(t, "ben"), "client-1"); len(all) != 0 {
		t.Fatalf("Ben sees %d", len(all))
	}
	if _, err := h.chat.RemoteNamed(ctx(), h.ana, "client-1", "nope"); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("an unknown name: %v", err)
	}

	// More than a conversation's sub-sessions: the oldest seen are closed to make room.
	for i := range chat.MaxSubSessions {
		if _, err := h.chat.RemoteStart(ctx(), h.ana, "client-1", "Claude Code", chat.Start{Brief: fmt.Sprintf("Check page %d.", i)}); err != nil {
			t.Fatalf("start %d: %v", i, err)
		}
		if _, _, err := h.chat.RemoteWait(ctx(), h.ana, "client-1", nil, false, 20*time.Second); err != nil {
			t.Fatal(err)
		}
	}
	if all, _ := h.chat.RemoteSessions(ctx(), h.ana, "client-1"); len(all) != chat.MaxSubSessions {
		t.Fatalf("%d open", len(all))
	}
}

func TestForkCopiesAConversationUpToItsLastWholeTurn(t *testing.T) {
	h := setup(t)
	if err := h.chat.SetDefaultBudget(ctx(), mgmt, 500); err != nil {
		t.Fatal(err)
	}
	h.prov.pick = func(sent string) []string {
		if strings.Contains(sent, "make a page") {
			if id, _ := lastResult(sent); id == "" {
				return callsTool("x1", "create_document", `{"title":"Notes","space":"output"}`, 100)
			}
		}
		return says("Leave is 24 days.")
	}
	var ev events
	if err := h.chat.Send(ctx(), h.ana, "How much leave do I get?", "", nil, ev.emit); err != nil {
		t.Fatal(err)
	}
	if err := h.chat.Send(ctx(), h.ana, "Now make a page of it.", "", nil, ev.emit); err != nil {
		t.Fatal(err)
	}
	s, err := h.chat.State(ctx(), h.ana)
	if err != nil {
		t.Fatal(err)
	}
	src := s.Open[0]
	if src.State != chat.StateWaiting {
		t.Fatalf("the conversation is %s", src.State)
	}
	fork, err := h.chat.Fork(ctx(), h.ana, src.ID)
	if err != nil {
		t.Fatal(err)
	}
	if fork.ID == src.ID || !strings.HasSuffix(fork.Title, "(fork)") || fork.State != chat.StateIdle {
		t.Fatalf("the fork: %+v", fork)
	}
	// The first question and its answer; not the turn that waits.
	if len(fork.Items) != 2 || !strings.Contains(fork.Items[1].Text, "24 days") {
		t.Fatalf("the fork holds %d items: %+v", len(fork.Items), fork.Items)
	}
	// The original still waits; both are open.
	if s, _ = h.chat.State(ctx(), h.ana); len(s.Open) != 2 {
		t.Fatalf("%d open", len(s.Open))
	}
	// It goes on by itself.
	if err := h.chat.SendTo(ctx(), h.ana, chat.Into{Conversation: fork.ID}, "And sick days?", "", nil, ev.emit); err != nil {
		t.Fatal(err)
	}
	if _, err := h.chat.Fork(ctx(), person(t, "ben"), src.ID); err == nil {
		t.Fatal("Ben forked Ana's conversation")
	}
}
