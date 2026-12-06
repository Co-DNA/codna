package auth

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// ErrTooManyAttempts refuses a sign-in to an account that has failed too
// often lately, without looking at the password.
var ErrTooManyAttempts = errors.New("too many failed sign-ins")

// TooManyAttempts says how long until the account takes attempts again.
type TooManyAttempts struct{ RetryAfter time.Duration }

func (e *TooManyAttempts) Error() string {
	return fmt.Sprintf("too many failed sign-ins for this account; try again in %s", e.RetryAfter.Round(time.Second))
}

func (e *TooManyAttempts) Is(target error) bool { return target == ErrTooManyAttempts }

// attempts counts failed password sign-ins per account. After max of them
// within window the account takes no more until the oldest has aged out, and
// the password is not even checked: that is what someone guessing needs.
//
// Keyed by account, not by address: behind a proxy every request comes from
// the proxy, and a limit per address would lock out everyone at once. The
// price is that a stranger can hold one account's password sign-in shut for a
// while; single sign-on, and sessions already open, are untouched.
//
// Kept in memory, so each replica counts on its own.
type attempts struct {
	mu       sync.Mutex
	max      int
	window   time.Duration
	failures map[string][]time.Time
}

func newAttempts(max int, window time.Duration) *attempts {
	return &attempts{max: max, window: window, failures: map[string][]time.Time{}}
}

// maxEmail is the longest address there is (RFC 5321: 64 + @ + 255). A
// longer one is nobody's, and is counted under one key for them all: the
// sign-in form is open to anyone, and megabytes of "email" kept as a key for
// the whole window, request after request, would fill the memory.
const maxEmail = 320

// maxTracked bounds the addresses counted at once. Past it, some are
// forgotten early: a flood of made-up addresses costs a few accounts a few
// more tries, not the process its memory.
const maxTracked = 50000

func (a *attempts) key(email string) string {
	email = strings.TrimSpace(email)
	if len(email) > maxEmail {
		return "\x00too-long"
	}
	return strings.ToLower(email)
}

// check refuses an account that has used up its attempts.
func (a *attempts) check(email string, now time.Time) error {
	if a == nil || a.max <= 0 {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	recent := a.recent(a.key(email), now)
	if len(recent) < a.max {
		return nil
	}
	return &TooManyAttempts{RetryAfter: recent[0].Add(a.window).Sub(now)}
}

func (a *attempts) failed(email string, now time.Time) {
	if a == nil || a.max <= 0 {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	key := a.key(email)
	a.failures[key] = append(a.recent(key, now), now)
	// Every address ever tried would otherwise stay in memory.
	if len(a.failures) > 10000 {
		for k := range a.failures {
			if len(a.recent(k, now)) == 0 {
				delete(a.failures, k)
			}
		}
	}
	if len(a.failures) > maxTracked {
		drop := len(a.failures) - maxTracked*9/10
		for k := range a.failures {
			if drop == 0 {
				break
			}
			if k != key {
				delete(a.failures, k)
				drop--
			}
		}
	}
}

func (a *attempts) succeeded(email string) {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.failures, a.key(email))
}

// recent is the account's failures still inside the window, oldest first.
// The caller holds the lock.
func (a *attempts) recent(key string, now time.Time) []time.Time {
	list := a.failures[key]
	i := 0
	for i < len(list) && now.Sub(list[i]) >= a.window {
		i++
	}
	if i == len(list) {
		delete(a.failures, key)
		return nil
	}
	list = list[i:]
	a.failures[key] = list
	return list
}
