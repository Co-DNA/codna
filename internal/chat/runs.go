package chat

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/store/sqlcgen"
)

// An answer runs on the server, not inside the request that asked for it
// (docs/adr/0070). The request that sends a message, or decides on a change,
// starts the answer and follows it; closing it, or losing the network, stops
// only the following. A window that comes back follows the answer again from
// the event it last had, and Stop is a call of its own.
//
// The process running an answer holds a lease on its conversation in
// Postgres, renewed while it works, so two servers never answer the same
// conversation at once and an answer cut short by a restart is found and
// marked failed. What it streams is kept in memory, in this process, until
// it ends: the conversation itself is in chat_messages, and a window that
// opens mid-answer reads the conversation up to where the answer began, then
// the answer's events from the first.

// Limits on an answer that runs on the server.
const (
	// MaxAnswerTime is how long one answer may run, tools included.
	MaxAnswerTime = 15 * time.Minute
	// leaseFor is how long a lease lasts unless renewed; renewEvery is how
	// often the process running the answer renews it.
	leaseFor   = 30 * time.Second
	renewEvery = 10 * time.Second
	// maxEvents is how many events one answer keeps for a window to follow
	// it from the start; past it, text is joined onto the text before.
	maxEvents = 20_000
	// MaxAnswering is how many of a person's conversations may answer at
	// once (docs/adr/0070, phase 2).
	MaxAnswering = 3
	// MaxOpen is how many open conversations a person keeps; opening one
	// more closes the one that moved least recently and is not answering or
	// waiting on them. Closed, it is still there to read.
	MaxOpen = 20
)

// The states a conversation is in (db/migrations/00072_chat_runs.sql).
const (
	StateIdle    = "idle"
	StateWorking = "working"
	StateWaiting = "waiting"
	StateFailed  = "failed"
	StateStopped = "stopped"
	// StateDone is a sub-session that finished its brief and left its
	// report; StateWaitingSessions a conversation that waits for its
	// sub-sessions (db/migrations/00074_chat_sub_sessions.sql).
	StateDone            = "done"
	StateWaitingSessions = "waiting_sessions"
)

// Why an answer stopped before its end, as the person is told.
var (
	errStopped  = errors.New("Stopped.")
	errShutdown = errors.New("CoDNA restarted while it answered. Send your message again.")
	errTooLong  = fmt.Errorf("The answer took longer than %d minutes, so it was stopped.", int(MaxAnswerTime/time.Minute))
	errLostRun  = errors.New("Another CoDNA server took this conversation over.")
)

// lostReason is what an answer whose process went without finishing it
// says.
const lostReason = "CoDNA stopped while it answered. Send your message again."

// answer is an answer running in this process: its events, for whoever
// follows it.
type answer struct {
	conv  uuid.UUID
	owner uuid.UUID
	// base is the seq of the conversation's last message before the answer
	// began: what is kept after it, the answer wrote.
	base   int32
	cancel context.CancelCauseFunc

	mu     sync.Mutex
	events []Event // the event numbered n is events[n-1]
	wake   chan struct{}
	ended  bool
}

func (a *answer) emit(ev Event) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.ended {
		return
	}
	if n := len(a.events); n >= maxEvents && ev.Type == EventText && a.events[n-1].Type == EventText {
		// A follower that has the event already misses the rest of this
		// text until it reads the conversation again; one that has not gets
		// it whole.
		a.events[n-1].Text += ev.Text
	} else {
		ev.Seq = len(a.events) + 1
		a.events = append(a.events, ev)
	}
	close(a.wake)
	a.wake = make(chan struct{})
}

func (a *answer) end() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.ended = true
	close(a.wake)
}

// since is the events after the one numbered after, whether the answer has
// ended, and what to wait on for more.
func (a *answer) since(after int) ([]Event, bool, <-chan struct{}) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []Event
	if after < 0 {
		after = 0
	}
	if after < len(a.events) {
		out = append(out, a.events[after:]...)
	}
	return out, a.ended, a.wake
}

func (a *answer) seq() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.events)
}

// answers is what this process runs, and the context they run under.
type answers struct {
	holder string

	mu      sync.Mutex
	root    context.Context
	byConv  map[uuid.UUID]*answer
	running sync.WaitGroup
}

func newAnswers() *answers {
	host, _ := os.Hostname()
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return &answers{
		holder: fmt.Sprintf("%s/%d/%s", host, os.Getpid(), hex.EncodeToString(b)),
		root:   context.Background(),
		byConv: map[uuid.UUID]*answer{},
	}
}

// RunAnswers is the life of the answers this process runs: until ctx ends,
// when every answer still running stops and says CoDNA restarted. Meanwhile
// it marks failed every answer whose process went without finishing it, at
// once and every minute. Without it answers run until they end.
func (s *Service) RunAnswers(ctx context.Context) error {
	root, cancel := context.WithCancelCause(context.Background())
	defer cancel(errShutdown)
	s.answers.mu.Lock()
	s.answers.root = root
	s.answers.mu.Unlock()

	sweep := func() {
		n, err := s.store.FailLostChatRuns(context.WithoutCancel(ctx), lostReason)
		if err != nil && ctx.Err() == nil {
			s.log.Warn("could not mark lost chat answers", "error", err)
		}
		if n > 0 {
			s.log.Info("chat answers lost by a stopped process marked failed", "count", n)
		}
	}
	sweep()
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			cancel(errShutdown)
			waited := make(chan struct{})
			go func() { s.answers.running.Wait(); close(waited) }()
			select {
			case <-waited:
			case <-time.After(5 * time.Second):
			}
			return nil
		case <-t.C:
			sweep()
		}
	}
}

// running is the answer this process runs in a conversation, or nil.
func (s *Service) running(conv uuid.UUID) *answer {
	s.answers.mu.Lock()
	defer s.answers.mu.Unlock()
	return s.answers.byConv[conv]
}

// claim takes a conversation for an answer, or says one is already running
// in it, or that its person has MaxAnswering answering already (or, for a
// sub-session, MaxSubsWorking working).
func (s *Service) claim(ctx context.Context, owner, conv uuid.UUID, sub bool) error {
	busy, most := false, MaxAnswering
	err := s.store.Tx(ctx, func(q *sqlcgen.Queries) error {
		if err := q.LockChatOwner(ctx, owner.String()); err != nil {
			return err
		}
		var (
			n   int32
			err error
		)
		if sub {
			most = MaxSubsWorking
			n, err = q.CountSubSessionsWorking(ctx, sqlcgen.CountSubSessionsWorkingParams{OwnerID: owner, Besides: conv})
		} else {
			n, err = q.CountChatsAnswering(ctx, sqlcgen.CountChatsAnsweringParams{OwnerID: owner, Besides: conv})
		}
		if err != nil {
			return err
		}
		if n >= int32(most) {
			busy = true
			return nil
		}
		_, err = q.ClaimChatRun(ctx, sqlcgen.ClaimChatRunParams{ID: conv, Holder: s.answers.holder, LeaseSeconds: int32(leaseFor / time.Second)})
		return err
	})
	if busy && sub {
		return domain.Conflict("%d of your sub-sessions are working already; wait for one, or stop it first", most)
	}
	if busy {
		return domain.Conflict("%d of your conversations are answering already; wait for one, or stop it first", most)
	}
	if store.IsNotFound(err) {
		return domain.Conflict("this conversation is still answering; wait for it, or stop it first")
	}
	if err != nil {
		return fmt.Errorf("start the answer: %w", err)
	}
	return nil
}

// release gives a conversation back without running an answer in it: what
// was to start it failed first.
func (s *Service) release(conv uuid.UUID, state string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.store.FinishChatRun(ctx, sqlcgen.FinishChatRunParams{ID: conv, Holder: s.answers.holder, State: state}); err != nil {
		s.log.Error("could not give a chat conversation back", "conversation", conv, "error", err)
	}
}

// launch runs body as the answer in a conversation already claimed, as
// actor, on a context of its own: the request that started it may go. base
// is the seq of the conversation's last message before the answer. A
// sub-session (sub) that answers is done; what follows an answer's end is
// in ended.
func (s *Service) launch(actor domain.Actor, conv uuid.UUID, sub bool, base int32, body func(ctx context.Context, emit func(Event)) error) *answer {
	owner := actor.ID
	s.answers.mu.Lock()
	root := s.answers.root
	ctx, cancel := context.WithCancelCause(root)
	a := &answer{conv: conv, owner: owner, base: base, cancel: cancel, wake: make(chan struct{})}
	s.answers.byConv[conv] = a
	s.answers.running.Add(1)
	s.answers.mu.Unlock()

	go func() {
		defer s.answers.running.Done()
		defer cancel(nil)
		runCtx, stopTimer := context.WithTimeoutCause(ctx, MaxAnswerTime, errTooLong)
		defer stopTimer()
		renewed := make(chan struct{})
		go s.keepLease(runCtx, a, renewed)

		var last Event
		err := body(runCtx, func(ev Event) {
			if ev.Type != EventText && ev.Type != EventTool && ev.Type != EventConfirm {
				last = ev
			}
			a.emit(ev)
		})
		stopTimer()
		<-renewed

		state, reason := StateIdle, ""
		switch {
		case err != nil:
			message := "Something went wrong while it answered."
			if errors.Is(err, domain.ErrForbidden) || errors.Is(err, domain.ErrInvalid) || errors.Is(err, domain.ErrConflict) {
				message = domain.Message(err)
			} else {
				s.log.Error("a chat answer failed", "conversation", conv, "error", err)
			}
			state, reason = StateFailed, message
			a.emit(Event{Type: EventFailed, Reason: message})
		case last.Type == EventWaiting || last.Type == EventDevice:
			state = StateWaiting
		case last.Type == EventHeld:
			state = StateWaitingSessions
		case last.Type == EventStopped:
			state, reason = StateStopped, last.Reason
		case last.Type == EventFailed:
			state, reason = StateFailed, last.Reason
		}
		if sub && state == StateIdle {
			state = StateDone
		}
		fctx, fcancel := context.WithTimeout(context.Background(), 5*time.Second)
		if sub && over(state) {
			// Its report is kept before it is seen to end.
			r, err := s.report(fctx, conv, state, reason)
			if err != nil {
				s.log.Error("could not keep a sub-session's report", "conversation", conv, "error", err)
			} else {
				s.tellEnded(fctx, actor, conv, r)
			}
		}
		if err := s.store.FinishChatRun(fctx, sqlcgen.FinishChatRunParams{ID: conv, Holder: s.answers.holder, State: state, Reason: reason}); err != nil {
			s.log.Error("could not finish a chat answer", "conversation", conv, "error", err)
		}
		fcancel()
		s.answers.mu.Lock()
		if s.answers.byConv[conv] == a {
			delete(s.answers.byConv, conv)
		}
		s.answers.mu.Unlock()
		a.end()
		s.ended(actor, conv, state)
	}()
	return a
}

// keepLease renews the answer's lease until ctx ends, stopping the answer
// when Stop was pressed at another process or the lease went elsewhere.
func (s *Service) keepLease(ctx context.Context, a *answer, done chan<- struct{}) {
	defer close(done)
	t := time.NewTicker(renewEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		stop, err := s.store.RenewChatRun(rctx, sqlcgen.RenewChatRunParams{ID: a.conv, Holder: s.answers.holder, LeaseSeconds: int32(leaseFor / time.Second)})
		cancel()
		switch {
		case store.IsNotFound(err):
			a.cancel(errLostRun)
			return
		case err != nil:
			if ctx.Err() == nil {
				s.log.Warn("could not renew a chat answer's lease", "conversation", a.conv, "error", err)
			}
		case stop:
			a.cancel(errStopped)
			return
		}
	}
}

// follow gives emit the answer's events after the one numbered after, as
// they come, until the answer ends or ctx does.
func (s *Service) follow(ctx context.Context, a *answer, after int, emit func(Event)) error {
	s.answers.mu.Lock()
	root := s.answers.root
	s.answers.mu.Unlock()
	for {
		events, ended, wake := a.since(after)
		for _, ev := range events {
			emit(ev)
			after = ev.Seq
		}
		if ended {
			return nil
		}
		select {
		case <-wake:
		case <-ctx.Done():
			return nil
		case <-root.Done():
			return nil
		}
	}
}

// Follow gives emit what the answer running in one of the person's
// conversations does, from the event after the one numbered after, until it
// ends or ctx does. Nothing, when no answer runs there in this process: the
// conversation as kept says how the last one ended.
func (s *Service) Follow(ctx context.Context, actor domain.Actor, conv uuid.UUID, after int, emit func(Event)) error {
	if err := person(actor); err != nil {
		return err
	}
	a := s.running(conv)
	if a == nil || a.owner != actor.ID {
		if _, err := s.owned(ctx, actor, conv); err != nil {
			return err
		}
		return nil
	}
	return s.follow(ctx, a, after, emit)
}

// owned is one of the person's conversations, or a refusal as if there were
// none.
func (s *Service) owned(ctx context.Context, actor domain.Actor, conv uuid.UUID) (sqlcgen.ChatConversation, error) {
	row, err := s.store.GetChatConversation(ctx, sqlcgen.GetChatConversationParams{ID: conv, OwnerID: actor.ID})
	if store.IsNotFound(err) {
		return row, domain.DeniedRead("conversation")
	}
	if err != nil {
		return row, fmt.Errorf("read a conversation: %w", err)
	}
	return row, nil
}

// Stop stops the answer running in one of the person's conversations: at
// once when this process runs it, otherwise when the process that does next
// renews its lease. Nothing to stop is not a mistake.
func (s *Service) Stop(ctx context.Context, actor domain.Actor, conv uuid.UUID) error {
	if err := person(actor); err != nil {
		return err
	}
	// Its sub-sessions stop with it (docs/adr/0070).
	s.stopSubs(ctx, actor, conv)
	if a := s.running(conv); a != nil && a.owner == actor.ID {
		a.cancel(errStopped)
		return nil
	}
	row, err := s.owned(ctx, actor, conv)
	if err != nil {
		return err
	}
	if row.State == StateWaitingSessions {
		return s.stopWait(ctx, actor, row)
	}
	if _, err := s.store.RequestChatStop(ctx, sqlcgen.RequestChatStopParams{ID: conv, OwnerID: actor.ID}); err != nil {
		return fmt.Errorf("stop the answer: %w", err)
	}
	return nil
}

// Seen marks one of the person's conversations as looked at now: a failed
// or stopped answer is no longer new.
func (s *Service) Seen(ctx context.Context, actor domain.Actor, conv uuid.UUID) error {
	if err := person(actor); err != nil {
		return err
	}
	n, err := s.store.SeeChatConversation(ctx, sqlcgen.SeeChatConversationParams{ID: conv, OwnerID: actor.ID})
	if err != nil {
		return fmt.Errorf("mark the conversation seen: %w", err)
	}
	if n == 0 {
		return domain.DeniedRead("conversation")
	}
	return nil
}

// stateOf is the state a conversation is in, as its person is told: an
// answer whose lease ran out is not still working, whatever the row says,
// until the sweep marks it.
func (s *Service) stateOf(row sqlcgen.ChatConversation) (string, string) {
	if row.State == StateWorking && (row.LeaseUntil == nil || row.LeaseUntil.Before(s.now())) {
		return StateFailed, lostReason
	}
	return row.State, row.StateReason
}

// stopReason is why an answer's context ended, as the person is told.
func stopReason(ctx context.Context) string {
	if cause := context.Cause(ctx); cause != nil && !errors.Is(cause, context.Canceled) && !errors.Is(cause, context.DeadlineExceeded) {
		return cause.Error()
	}
	return errStopped.Error()
}
