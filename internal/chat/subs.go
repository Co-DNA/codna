package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/model"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// Sub-sessions (docs/adr/0070, phase 3). A conversation the person started
// can start sub-sessions: conversations of their own, each with a brief, a
// mode and a cap, that run at once and side by side. When one ends it leaves
// a report, and a conversation that waits for its sub-sessions goes on with
// their reports, not their transcripts. A sub-session starts none of its
// own.

// Limits on sub-sessions.
const (
	// MaxSubSessions is how many sub-sessions one conversation may start.
	MaxSubSessions = 6
	// MaxSubsWorking is how many of a person's sub-sessions may work at
	// once, besides their own MaxAnswering conversations.
	MaxSubsWorking = 4
	// MaxSubToolCalls is how many tools one answer of a sub-session may
	// call: background work reads more than a conversation does.
	MaxSubToolCalls = 60
	// reportChars is how much of a sub-session's last answer its report
	// keeps.
	reportChars = 4_000
	// defaultSubCap is what a sub-session may spend when its start names no
	// cap: one dollar, in micro-dollars.
	defaultSubCap = 1_000_000
)

// The modes a sub-session runs in: what it may change without asking.
const (
	// ModeWrite changes pages as its person, without asking; sharing,
	// deleting, running automations and sending outside CoDNA still ask.
	ModeWrite = "write"
	// ModeAsk asks before every change, as a conversation does.
	ModeAsk = "ask"
	// ModeSuggest only suggests, comments, asks questions and gives
	// feedback.
	ModeSuggest = "suggest"
	// ModeRead changes nothing.
	ModeRead = "read"
)

// alwaysAsks are the tools that wait for the person even in write mode:
// what a revert cannot undo, or what acts later or outside.
func alwaysAsks(tool string) bool {
	if strings.HasPrefix(tool, "share_") || strings.HasPrefix(tool, "unshare_") || strings.HasPrefix(tool, "delete_") {
		return true
	}
	switch tool {
	case "send_to_connection", "run_automation", "create_automation", "update_automation", "set_automation_enabled",
		"decide_proposal", "decide_edit_suggestion", "decide_link_suggestion", "withdraw_question", "ask_agent":
		return true
	}
	return false
}

// suggests are the changes a sub-session in suggest mode may make.
var suggests = map[string]bool{
	"suggest_edit": true, "comment": true, "put_question": true, "page_feedback": true, "report_gap": true, "check_document": true,
}

// subTools are the tools a conversation has for its sub-sessions.
var subTools = map[string]bool{
	"start_session": true, "list_sessions": true, "wait_sessions": true, "read_report": true, "send_to_session": true, "stop_session": true,
}

func subSpecs() []model.ToolSpec {
	return []model.ToolSpec{
		{Name: "start_session", Description: "Start a sub-session: another conversation that works on a brief by itself, at once, while you go on. Use it to do several independent pieces of work side by side (one page each, one question each), then wait_sessions for their reports. It has CoDNA's tools, reads what this person can read, and does not see this conversation: put everything it needs in the brief. The person says yes before the first one starts.",
			Schema: json.RawMessage(`{"type":"object","properties":{` +
				`"brief":{"type":"string","description":"The task, written as a prompt for someone starting cold: what to do, which pages, what to report back"},` +
				`"name":{"type":"string","description":"A short name such as pricing-audit, to point at it later"},` +
				`"pages":{"type":"array","items":{"type":"string"},"description":"Addresses of pages it should start from"},` +
				`"mode":{"type":"string","enum":["write","ask","suggest","read"],"description":"What it may change without asking: write (pages; sharing, deleting and sending outside still ask; the default), ask (asks before every change), suggest (suggestions and comments only), read (nothing)"},` +
				`"model":{"type":"string","description":"The model it uses; this conversation's when left out"},` +
				`"cap_cents":{"type":"integer","description":"The most it may spend, in US cents; 100 when left out"}},"required":["brief"]}`)},
		{Name: "list_sessions", Description: "List this conversation's sub-sessions and where each stands: working, waiting on the person, done, failed or stopped.",
			Schema: json.RawMessage(`{"type":"object","properties":{}}`)},
		{Name: "wait_sessions", Description: "Wait for sub-sessions to end, then go on with their reports. Names, or none for all of them; any: true goes on as soon as one ends. While you wait nothing is written to the person.",
			Schema: json.RawMessage(`{"type":"object","properties":{"names":{"type":"array","items":{"type":"string"}},"any":{"type":"boolean"}}}`)},
		{Name: "read_report", Description: "Read the report a sub-session left when it ended: its last answer, the pages it read and changed, and what it cost.",
			Schema: json.RawMessage(`{"type":"object","properties":{"name":{"type":"string"}},"required":["name"]}`)},
		{Name: "send_to_session", Description: "Write to one of this conversation's sub-sessions, as a new message to it: more to do, or an answer. It works on it at once.",
			Schema: json.RawMessage(`{"type":"object","properties":{"name":{"type":"string"},"text":{"type":"string"}},"required":["name","text"]}`)},
		{Name: "stop_session", Description: "Stop a sub-session that is working, or all of them.",
			Schema: json.RawMessage(`{"type":"object","properties":{"name":{"type":"string","description":"Its name; all when left out"}}}`)},
	}
}

// heldText answers a wait the person wrote through.
const heldText = "The person wrote a new message instead of waiting. The sub-sessions go on: list_sessions and read_report say how they stand."

// sessionWait is a wait_sessions call that waits: the sub-sessions it waits
// for, and whether one ending is enough.
type sessionWait struct {
	IDs []uuid.UUID `json:"ids"`
	Any bool        `json:"any,omitempty"`
}

// Report is what a sub-session left when it ended.
type Report struct {
	State  string    `json:"state"`
	Reason string    `json:"reason,omitempty"`
	Answer string    `json:"answer"`
	Pages  []PageRef `json:"pages,omitempty"`
	// Changed is the addresses of the pages among Pages it changed.
	Changed    []string `json:"changed,omitempty"`
	CostMicros int64    `json:"cost_micros"`
}

// subCall answers a conversation's call of one of subTools, or asks the
// person (start_session, until they said yes once), or waits (wait_sessions).
func (s *Service) subCall(ctx context.Context, actor domain.Actor, row sqlcgen.ChatConversation, ref string, call model.Block, w *waiting, ask func(), emit func(Event)) (held bool) {
	result := func(text string, isErr bool) {
		w.Results[call.ID] = model.Block{Type: model.BlockToolResult, ID: call.ID, Name: call.Name, Text: text, IsError: isErr}
	}
	var in struct {
		Name  string   `json:"name"`
		Names []string `json:"names"`
		Any   bool     `json:"any"`
		Text  string   `json:"text"`
	}
	_ = json.Unmarshal(call.Input, &in)
	switch call.Name {
	case "start_session":
		if !row.SpawnOk {
			ask()
			return false
		}
		w.Results[call.ID] = s.spawn(ctx, actor, row, ref, call, emit)
	case "wait_sessions":
		subs, err := s.store.SubSessions(ctx, &row.ID)
		if err != nil {
			result("The sub-sessions could not be read: "+err.Error(), true)
			return false
		}
		var ids []uuid.UUID
		for _, c := range subs {
			if len(in.Names) == 0 || slices.Contains(in.Names, c.Name) {
				ids = append(ids, c.ID)
			}
		}
		if len(ids) == 0 {
			result("There is no sub-session to wait for.", true)
			return false
		}
		if w.Sessions == nil {
			w.Sessions = map[string]sessionWait{}
		}
		w.Sessions[call.ID] = sessionWait{IDs: ids, Any: in.Any}
		view := ToolView{ID: call.ID, Name: call.Name, Sentence: Describe(call.Name, call.Input), State: ToolRunning}
		emit(Event{Type: EventTool, Tool: &view})
		return true
	case "list_sessions":
		subs, err := s.store.SubSessions(ctx, &row.ID)
		if err != nil {
			result("The sub-sessions could not be read: "+err.Error(), true)
			return false
		}
		if len(subs) == 0 {
			result("This conversation has no sub-sessions.", false)
			return false
		}
		var b strings.Builder
		for _, c := range subs {
			state, reason := s.stateOf(c)
			fmt.Fprintf(&b, "- %s (%s mode): %s", c.Name, c.Mode, state)
			if reason != "" {
				fmt.Fprintf(&b, ", %s", reason)
			}
			b.WriteString("\n")
		}
		result(b.String(), false)
	case "read_report":
		c, err := s.subNamed(ctx, row, in.Name)
		if err != nil {
			result(err.Error(), true)
			return false
		}
		result(s.reportText(c), false)
	case "send_to_session":
		c, err := s.subNamed(ctx, row, in.Name)
		if err != nil {
			result(err.Error(), true)
			return false
		}
		if _, err := s.StartSendTo(context.WithoutCancel(ctx), actor, Into{Conversation: c.ID}, in.Text, "", nil); err != nil {
			result("Not sent: "+domain.Message(err), true)
			return false
		}
		result(fmt.Sprintf("Sent to %s; it is working on it.", c.Name), false)
	case "stop_session":
		subs, err := s.store.SubSessions(ctx, &row.ID)
		if err != nil {
			result("The sub-sessions could not be read: "+err.Error(), true)
			return false
		}
		var stopped []string
		for _, c := range subs {
			if in.Name != "" && c.Name != in.Name {
				continue
			}
			if state, _ := s.stateOf(c); state == StateWorking {
				_ = s.Stop(context.WithoutCancel(ctx), actor, c.ID)
				stopped = append(stopped, c.Name)
			}
		}
		if len(stopped) == 0 {
			result("Nothing was working to stop.", false)
		} else {
			result("Stopped "+joinAnd(stopped)+".", false)
		}
	}
	return false
}

// subNamed is the conversation's sub-session called name.
func (s *Service) subNamed(ctx context.Context, row sqlcgen.ChatConversation, name string) (sqlcgen.ChatConversation, error) {
	subs, err := s.store.SubSessions(ctx, &row.ID)
	if err != nil {
		return sqlcgen.ChatConversation{}, fmt.Errorf("the sub-sessions could not be read: %w", err)
	}
	var names []string
	for _, c := range subs {
		if c.Name == name {
			return c, nil
		}
		names = append(names, c.Name)
	}
	if len(names) == 0 {
		return sqlcgen.ChatConversation{}, fmt.Errorf("this conversation has no sub-sessions")
	}
	return sqlcgen.ChatConversation{}, fmt.Errorf("there is no sub-session called %q; there are %s", name, joinAnd(names))
}

var notName = regexp.MustCompile(`[^a-z0-9]+`)

// subName is a short name for a sub-session, from the one given or its
// brief's first words, unique among its siblings.
func subName(given, brief string, taken []string) string {
	base := strings.Trim(notName.ReplaceAllString(strings.ToLower(given), "-"), "-")
	if base == "" {
		words := strings.Fields(strings.ToLower(brief))
		if len(words) > 3 {
			words = words[:3]
		}
		base = strings.Trim(notName.ReplaceAllString(strings.Join(words, " "), "-"), "-")
	}
	if base == "" {
		base = "session"
	}
	if len(base) > 40 {
		base = strings.Trim(base[:40], "-")
	}
	name := base
	for i := 2; slices.Contains(taken, name); i++ {
		name = fmt.Sprintf("%s-%d", base, i)
	}
	return name
}

// spawn starts a sub-session of row, as start_session asked, and answers the
// model.
func (s *Service) spawn(ctx context.Context, actor domain.Actor, row sqlcgen.ChatConversation, ref string, call model.Block, emit func(Event)) model.Block {
	out := model.Block{Type: model.BlockToolResult, ID: call.ID, Name: call.Name}
	view := ToolView{ID: call.ID, Name: call.Name, Sentence: Describe(call.Name, call.Input), State: ToolRunning}
	running := view
	emit(Event{Type: EventTool, Tool: &running})
	fail := func(text string) model.Block {
		out.Text, out.IsError = text, true
		view.State = ToolRefused
		emit(Event{Type: EventTool, Tool: &view})
		return out
	}
	var in struct {
		Brief    string   `json:"brief"`
		Name     string   `json:"name"`
		Pages    []string `json:"pages"`
		Mode     string   `json:"mode"`
		Model    string   `json:"model"`
		CapCents *int64   `json:"cap_cents"`
	}
	_ = json.Unmarshal(call.Input, &in)
	in.Brief = strings.TrimSpace(in.Brief)
	if in.Brief == "" {
		return fail("Not started: a sub-session needs a brief.")
	}
	if len([]rune(in.Brief)) > MaxMessage {
		return fail(fmt.Sprintf("Not started: a brief is at most %d characters.", MaxMessage))
	}
	mode := in.Mode
	if mode == "" {
		mode = ModeWrite
	}
	if !slices.Contains([]string{ModeWrite, ModeAsk, ModeSuggest, ModeRead}, mode) {
		return fail("Not started: mode is write, ask, suggest or read.")
	}
	capMicros := int64(defaultSubCap)
	if in.CapCents != nil {
		if *in.CapCents <= 0 {
			return fail("Not started: cap_cents is more than 0.")
		}
		capMicros = *in.CapCents * 10_000
	}
	subRef := ref
	if in.Model != "" {
		subRef = in.Model
	}
	subRef, price, err := s.ready(ctx, actor, subRef)
	if err != nil {
		return fail("Not started: " + domain.Message(err))
	}
	brief := in.Brief
	if len(in.Pages) > 0 {
		brief += "\n\nPages to start from: " + strings.Join(in.Pages, ", ")
	}

	var child sqlcgen.ChatConversation
	var refused string
	err = s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		if err := q.LockChatOwner(ctx, actor.ID.String()); err != nil {
			return err
		}
		subs, err := q.SubSessions(ctx, &row.ID)
		if err != nil {
			return err
		}
		if open := slices.DeleteFunc(slices.Clone(subs), func(c sqlcgen.ChatConversation) bool { return c.ClosedAt != nil }); len(open) >= MaxSubSessions {
			refused = fmt.Sprintf("Not started: a conversation starts at most %d sub-sessions.", MaxSubSessions)
			return nil
		}
		n, err := q.CountSubSessionsWorking(ctx, sqlcgen.CountSubSessionsWorkingParams{OwnerID: actor.ID})
		if err != nil {
			return err
		}
		if n >= MaxSubsWorking {
			refused = fmt.Sprintf("Not started: %d sub-sessions are working already. Wait for one with wait_sessions (any: true), then start this one.", MaxSubsWorking)
			return nil
		}
		taken := make([]string, 0, len(subs))
		for _, c := range subs {
			taken = append(taken, c.Name)
		}
		parent := row.ID
		child, err = q.CreateSubSession(ctx, sqlcgen.CreateSubSessionParams{ID: uuid.Must(uuid.NewV7()), OwnerID: actor.ID, ParentID: &parent,
			Name: subName(in.Name, in.Brief, taken), Title: domain.CutText(oneLine(in.Brief), 80), Mode: mode, CapMicros: capMicros})
		if err != nil {
			return err
		}
		if _, err := addMessage(ctx, q, child.ID, "user", "", []model.Block{{Type: model.BlockText, Text: brief}}, nil); err != nil {
			return err
		}
		_, err = q.ClaimChatRun(ctx, sqlcgen.ClaimChatRunParams{ID: child.ID, Holder: s.answers.holder, LeaseSeconds: int32(leaseFor.Seconds())})
		return err
	})
	if err != nil {
		return fail("Not started: " + err.Error())
	}
	if refused != "" {
		return fail(refused)
	}
	base, _ := s.store.LastChatMessageSeq(context.WithoutCancel(ctx), child.ID)
	s.launch(actor, child.ID, true, base, func(ctx context.Context, emit func(Event)) error {
		id := child.ID
		emit(Event{Type: EventStarted, Conversation: &id})
		return s.run(ctx, actor, child.ID, subRef, price, 0, emit)
	})
	out.Text = fmt.Sprintf("Started the sub-session %s (%s mode, up to $%.2f). It works by itself; wait_sessions waits for its report.", child.Name, mode, float64(capMicros)/1e6)
	view.State = ToolDone
	emit(Event{Type: EventTool, Tool: &view})
	return out
}

// ended is what follows an answer's end: a sub-session that ended leaves
// its report and may let its parent go on; a conversation that began to
// wait for its sub-sessions may find them ended already.
func (s *Service) ended(actor domain.Actor, conv uuid.UUID, state string) {
	ctx := context.Background()
	row, err := s.store.GetChatConversation(ctx, sqlcgen.GetChatConversationParams{ID: conv, OwnerID: actor.ID})
	if err != nil {
		return
	}
	if state == StateWaitingSessions {
		s.resume(actor, conv)
	}
	if row.ParentID == nil || !over(state) {
		return
	}
	s.resume(actor, *row.ParentID)
}

// over says a sub-session in this state has ended: it reports.
func over(state string) bool {
	return state == StateDone || state == StateFailed || state == StateStopped || state == StateIdle
}

// report keeps what a sub-session that ends in state leaves for its parent.
func (s *Service) report(ctx context.Context, conv uuid.UUID, state, reason string) (Report, error) {
	msgs, err := s.messages(ctx, conv)
	if err != nil {
		return Report{}, err
	}
	r := Report{State: state, Reason: reason, Answer: lastText(plain(msgs))}
	if runes := []rune(r.Answer); len(runes) > reportChars {
		r.Answer = string(runes[:reportChars]) + "…"
	}
	seen := map[string]bool{}
	for _, m := range msgs {
		for _, blk := range m.Blocks {
			if blk.Type != model.BlockToolResult || len(blk.Keep) == 0 {
				continue
			}
			var k kept
			if json.Unmarshal(blk.Keep, &k) != nil || k.Page == nil {
				continue
			}
			if !seen[k.Page.Address] {
				seen[k.Page.Address] = true
				r.Pages = append(r.Pages, *k.Page)
			}
			if k.Changed && !slices.Contains(r.Changed, k.Page.Address) {
				r.Changed = append(r.Changed, k.Page.Address)
			}
		}
	}
	if r.CostMicros, err = s.store.ChatSpentIn(ctx, &conv); err != nil {
		return r, err
	}
	raw, _ := json.Marshal(r)
	return r, s.store.SetChatReport(ctx, sqlcgen.SetChatReportParams{ID: conv, Report: raw})
}

// EventSessionEnded is the outbox event a sub-session that ends appends
// (docs/adr/0070, phase 4): its person's automations hear it, with its
// report, and may act on what it found.
const EventSessionEnded = "session.ended"

// tellEnded tells the person's automations a sub-session ended, with its
// report.
func (s *Service) tellEnded(ctx context.Context, actor domain.Actor, conv uuid.UUID, r Report) {
	row, err := s.store.GetChatConversation(ctx, sqlcgen.GetChatConversationParams{ID: conv, OwnerID: actor.ID})
	if err != nil {
		return
	}
	session := map[string]any{
		"id": row.ID.String(), "name": row.Name, "title": row.Title, "mode": row.Mode,
		"state": r.State, "reason": r.Reason, "answer": r.Answer, "changed": nonNil(r.Changed), "costMicros": r.CostMicros,
	}
	var pages []map[string]any
	for _, p := range r.Pages {
		pages = append(pages, map[string]any{"address": p.Address, "title": p.Title})
	}
	session["pages"] = nonNil(pages)
	if row.ParentID != nil {
		if parent, err := s.store.GetChatConversation(ctx, sqlcgen.GetChatConversationParams{ID: *row.ParentID, OwnerID: actor.ID}); err == nil {
			session["conversation"] = parent.Title
			if strings.HasPrefix(parent.Origin, "mcp:") {
				session["from"] = strings.TrimPrefix(parent.Title, "Sessions from ")
			}
		}
	}
	payload, err := json.Marshal(map[string]any{"session": session})
	if err != nil {
		return
	}
	owner := actor.ID
	if _, err := s.store.AppendEvent(ctx, sqlcgen.AppendEventParams{
		ID: domain.NewID(), EventType: EventSessionEnded, SubjectType: "chat_session", SubjectID: &row.ID, ActorID: &owner, Payload: payload,
	}); err != nil {
		s.log.Error("could not tell automations a session ended", "conversation", conv, "error", err)
	}
}

func nonNil[T any](v []T) []T {
	if v == nil {
		return []T{}
	}
	return v
}

// reportText is a sub-session's report as its parent's model reads it.
func (s *Service) reportText(row sqlcgen.ChatConversation) string {
	state, reason := s.stateOf(row)
	var r Report
	if len(row.Report) == 0 || json.Unmarshal(row.Report, &r) != nil || !over(state) {
		if reason != "" {
			return fmt.Sprintf("%s: %s, %s; no report yet.", row.Name, state, reason)
		}
		return fmt.Sprintf("%s: %s; no report yet.", row.Name, state)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "## %s: %s", row.Name, r.State)
	if r.Reason != "" {
		fmt.Fprintf(&b, " (%s)", r.Reason)
	}
	fmt.Fprintf(&b, ", cost $%.2f\n\n", float64(r.CostMicros)/1e6)
	if r.Answer != "" {
		b.WriteString(r.Answer + "\n")
	}
	if len(r.Changed) > 0 {
		b.WriteString("\nChanged: " + strings.Join(r.Changed, ", ") + "\n")
	}
	var read []string
	for _, p := range r.Pages {
		if !slices.Contains(r.Changed, p.Address) {
			read = append(read, p.Address)
		}
	}
	if len(read) > 0 {
		b.WriteString("Read: " + strings.Join(read, ", ") + "\n")
	}
	return b.String()
}

// resume lets a conversation that waits for its sub-sessions go on, once
// those it waits for have ended: their reports answer its wait, and it runs
// again. Several sub-sessions ending at once resume it once.
func (s *Service) resume(actor domain.Actor, conv uuid.UUID) {
	ctx := context.Background()
	var (
		w   *waiting
		row sqlcgen.ChatConversation
	)
	err := s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		var err error
		row, err = q.LockChatConversation(ctx, conv)
		if err != nil {
			return err
		}
		if row.OwnerID != actor.ID || row.State != StateWaitingSessions || row.ClosedAt != nil {
			return nil
		}
		w = readWaiting(row.Waiting)
		if w == nil {
			return nil
		}
		changed := false
		for callID, sw := range w.Sessions {
			if _, done := w.Results[callID]; done {
				continue
			}
			var ended, still []sqlcgen.ChatConversation
			for _, id := range sw.IDs {
				c, err := q.GetChatConversation(ctx, sqlcgen.GetChatConversationParams{ID: id, OwnerID: actor.ID})
				if store.IsNotFound(err) {
					continue
				}
				if err != nil {
					return err
				}
				if state, _ := s.stateOf(c); over(state) {
					ended = append(ended, c)
				} else {
					still = append(still, c)
				}
			}
			if len(still) > 0 && (!sw.Any || len(ended) == 0) {
				continue
			}
			var b strings.Builder
			for _, c := range ended {
				b.WriteString(s.reportText(c) + "\n")
			}
			if len(still) > 0 {
				var names []string
				for _, c := range still {
					names = append(names, c.Name)
				}
				b.WriteString("Still working: " + joinAnd(names) + ".\n")
			}
			var call model.Block
			for _, c := range w.Calls {
				if c.ID == callID {
					call = c
				}
			}
			w.Results[callID] = model.Block{Type: model.BlockToolResult, ID: callID, Name: call.Name, Text: strings.TrimSpace(b.String())}
			changed = true
		}
		if !changed {
			w = nil
			return nil
		}
		raw, _ := json.Marshal(w)
		if err := q.SetChatConversationWaiting(ctx, sqlcgen.SetChatConversationWaitingParams{ID: conv, Waiting: raw}); err != nil {
			return err
		}
		if len(w.Results) < len(w.Calls) {
			w = nil
			return nil
		}
		row, err = q.ResumeChatRun(ctx, sqlcgen.ResumeChatRunParams{ID: conv, Holder: s.answers.holder, LeaseSeconds: int32(leaseFor.Seconds())})
		if store.IsNotFound(err) {
			w = nil
			return nil
		}
		return err
	})
	if err != nil {
		s.log.Error("could not resume a conversation after its sub-sessions", "conversation", conv, "error", err)
		return
	}
	if w == nil {
		return
	}
	base, _ := s.store.LastChatMessageSeq(ctx, conv)
	s.launch(actor, conv, row.ParentID != nil, base, func(ctx context.Context, emit func(Event)) error {
		id := conv
		emit(Event{Type: EventStarted, Conversation: &id})
		// The waits that held it are over.
		for _, call := range w.Calls {
			if _, waited := w.Sessions[call.ID]; waited {
				emit(Event{Type: EventTool, Tool: &ToolView{ID: call.ID, Name: call.Name, Sentence: Describe(call.Name, call.Input), State: ToolDone}})
			}
		}
		if err := s.finishWaiting(context.WithoutCancel(ctx), conv, w, ""); err != nil {
			return err
		}
		ref, price, err := s.ready(ctx, actor, w.Model)
		if err != nil {
			return err
		}
		return s.run(ctx, actor, conv, ref, price, w.Count, emit)
	})
}

// subMode is what a sub-session does with a call that changes something,
// by its mode: run it, ask the person, or refuse it.
func subMode(mode, tool string) (run, ask bool, refusal string) {
	switch mode {
	case ModeWrite:
		if alwaysAsks(tool) {
			return false, true, ""
		}
		return true, false, ""
	case ModeSuggest:
		if suggests[tool] {
			return true, false, ""
		}
		return false, false, "Not run: this sub-session may only suggest, comment, ask a question or give feedback. Suggest the change with suggest_edit instead, or say in your answer what should change."
	case ModeRead:
		return false, false, "Not run: this sub-session only reads. Say in your answer what should change."
	}
	return false, true, ""
}

// onlySessions says every call a turn still waits on is a wait for
// sub-sessions: nothing waits on the person.
func (w *waiting) onlySessions() bool {
	for _, call := range w.Calls {
		if _, done := w.Results[call.ID]; done {
			continue
		}
		if _, held := w.Sessions[call.ID]; !held {
			return false
		}
	}
	return len(w.Sessions) > 0
}

// subFrame is what a sub-session is told besides what any conversation is:
// that it works alone on a brief, in its mode, and what its answer is for.
func subFrame(row sqlcgen.ChatConversation) string {
	var mode string
	switch row.Mode {
	case ModeWrite:
		mode = "You change pages as your person without asking them first, and each change is reported. Sharing, deleting, running automations and sending anything outside CoDNA still wait for their yes."
	case ModeSuggest:
		mode = "You do not change pages: suggest changes with suggest_edit, comment, ask questions with put_question, and give page_feedback."
	case ModeRead:
		mode = "You only read. Say what should change in your answer."
	default:
		mode = "Every change you make waits for your person's yes."
	}
	return "\n\nYou are a sub-session called " + row.Name + ": another conversation started you to work on the brief in the first message, by yourself and at the same time as others. " +
		"Nobody reads along while you work. " + mode + " " +
		"Your last answer is your report: it is all the conversation that started you will read, so end with what you found or did, the pages, and anything left open, briefly."
}

// stoppedText answers a wait for sub-sessions that the person stopped.
const stoppedText = "The person stopped this conversation and its sub-sessions while it waited for them."

// stopSubs stops a conversation's sub-sessions that are working.
func (s *Service) stopSubs(ctx context.Context, actor domain.Actor, conv uuid.UUID) {
	subs, err := s.store.SubSessions(ctx, &conv)
	if err != nil {
		return
	}
	for _, c := range subs {
		if c.OwnerID != actor.ID {
			continue
		}
		if state, _ := s.stateOf(c); state != StateWorking {
			continue
		}
		if a := s.running(c.ID); a != nil {
			a.cancel(errStopped)
			continue
		}
		_, _ = s.store.RequestChatStop(ctx, sqlcgen.RequestChatStopParams{ID: c.ID, OwnerID: actor.ID})
	}
}

// stopWait ends a conversation's wait for its sub-sessions: the wait is
// answered that the person stopped it, and the conversation is stopped.
func (s *Service) stopWait(ctx context.Context, actor domain.Actor, row sqlcgen.ChatConversation) error {
	err := s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		row, err := q.LockChatConversation(ctx, row.ID)
		if err != nil {
			return err
		}
		// Its sub-sessions may have let it go on meanwhile.
		if row.State != StateWaitingSessions {
			return nil
		}
		if w := readWaiting(row.Waiting); w != nil {
			if err := finishWaitingIn(ctx, q, row.ID, w, stoppedText); err != nil {
				return err
			}
		}
		_, err = q.StopChatWait(ctx, sqlcgen.StopChatWaitParams{ID: row.ID, OwnerID: actor.ID, Reason: errStopped.Error()})
		return err
	})
	if err != nil {
		return fmt.Errorf("stop the conversation: %w", err)
	}
	return nil
}

// subsBusy says one of a conversation's sub-sessions is working or waits on
// its person.
func (s *Service) subsBusy(ctx context.Context, conv uuid.UUID) (bool, error) {
	subs, err := s.store.SubSessions(ctx, &conv)
	if err != nil {
		return false, fmt.Errorf("read the sub-sessions: %w", err)
	}
	for _, c := range subs {
		if c.ClosedAt != nil {
			continue
		}
		if state, _ := s.stateOf(c); state == StateWorking || state == StateWaiting {
			return true, nil
		}
	}
	return false, nil
}

// Sub is a sub-session as its person sees it in a list.
type Sub struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Title       string    `json:"title"`
	Mode        string    `json:"mode"`
	State       string    `json:"state"`
	StateReason string    `json:"state_reason,omitempty"`
	Unseen      bool      `json:"unseen,omitempty"`
	Report      *Report   `json:"report,omitempty"`
	Asking      []Asked   `json:"asking,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func (s *Service) sub(c sqlcgen.ChatConversation) Sub {
	state, reason := s.stateOf(c)
	out := Sub{ID: c.ID, Name: c.Name, Title: c.Title, Mode: c.Mode, State: state, StateReason: reason, Unseen: unseen(c, state), Asking: asking(c, state), CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt}
	if len(c.Report) > 0 {
		var r Report
		if json.Unmarshal(c.Report, &r) == nil {
			out.Report = &r
		}
	}
	return out
}

// Start is a sub-session the person starts themselves, from /spawn
// (docs/adr/0070): it runs at once, and the conversation it belongs to stays
// free. Being the person's own act, it asks nothing first.
type Start struct {
	Brief string `json:"brief"`
	// Name is what commands call it by; one is made from the brief when
	// it is left out.
	Name  string `json:"name"`
	Mode  string `json:"mode"`
	Model string `json:"model"`
	// CapCents is what it may spend, in cents; the default is a dollar.
	CapCents *int64 `json:"cap_cents,omitempty"`
	// Pages are addresses it starts from.
	Pages []string `json:"pages,omitempty"`
}

// StartSub starts a sub-session of one of the person's open conversations.
func (s *Service) StartSub(ctx context.Context, actor domain.Actor, parent uuid.UUID, in Start) (Sub, error) {
	if err := person(actor); err != nil {
		return Sub{}, err
	}
	row, err := s.owned(ctx, actor, parent)
	if err != nil {
		return Sub{}, err
	}
	if row.ParentID != nil {
		return Sub{}, domain.Invalid("a sub-session starts none of its own: start it from the conversation above it")
	}
	if row.ClosedAt != nil {
		return Sub{}, domain.Invalid("that conversation is closed")
	}
	if err := s.roomIn(ctx, row); err != nil {
		return Sub{}, err
	}
	input, err := json.Marshal(map[string]any{"brief": in.Brief, "name": in.Name, "mode": in.Mode, "cap_cents": in.CapCents, "pages": in.Pages})
	if err != nil {
		return Sub{}, err
	}
	call := model.Block{Type: model.BlockToolUse, ID: "person-" + uuid.NewString(), Name: "start_session", Input: input}
	got := s.spawn(ctx, actor, row, in.Model, call, func(Event) {})
	if got.IsError {
		return Sub{}, domain.Invalid("%s", strings.TrimPrefix(got.Text, "Not started: "))
	}
	subs, err := s.store.SubSessions(ctx, &row.ID)
	if err != nil || len(subs) == 0 {
		return Sub{}, fmt.Errorf("read the sub-session: %w", err)
	}
	return s.sub(subs[len(subs)-1]), nil
}
