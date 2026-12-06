package auth

import (
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestAnAccountRefusesSignInsOnceItHasFailedTooOften(t *testing.T) {
	a := newAttempts(3, 10*time.Minute)
	start := time.Date(2026, 10, 11, 9, 0, 0, 0, time.UTC)

	for i := range 3 {
		if err := a.check("Dana@Codna.test", start); err != nil {
			t.Fatalf("attempt %d refused: %v", i+1, err)
		}
		a.failed("dana@codna.test", start.Add(time.Duration(i)*time.Minute))
	}

	err := a.check(" dana@codna.test", start.Add(3*time.Minute))
	var wait *TooManyAttempts
	if !errors.As(err, &wait) || !errors.Is(err, ErrTooManyAttempts) {
		t.Fatalf("the fourth attempt was let through: %v", err)
	}
	if wait.RetryAfter != 7*time.Minute {
		t.Errorf("retry after %v, want 7m: when the first failure ages out", wait.RetryAfter)
	}
	if err := a.check("sam@codna.test", start.Add(3*time.Minute)); err != nil {
		t.Errorf("another account was refused: %v", err)
	}
	if err := a.check("dana@codna.test", start.Add(10*time.Minute)); err != nil {
		t.Errorf("still refused once the first failure aged out: %v", err)
	}
}

func TestASuccessfulSignInClearsTheCount(t *testing.T) {
	a := newAttempts(3, 10*time.Minute)
	now := time.Now()
	a.failed("dana@codna.test", now)
	a.failed("dana@codna.test", now)
	a.succeeded("dana@codna.test")
	a.failed("dana@codna.test", now)
	a.failed("dana@codna.test", now)
	if err := a.check("dana@codna.test", now); err != nil {
		t.Errorf("failures before a success still counted: %v", err)
	}
}

// The sign-in form is open to anyone, so what it is sent is not kept as it
// comes: an address too long to be one is counted under one key for them all,
// and the addresses counted at once are bounded.
func TestWhatIsCountedIsBounded(t *testing.T) {
	now := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	a := newAttempts(5, 15*time.Minute)
	for i := 0; i < 20; i++ {
		a.failed(strings.Repeat("x", 1<<20)+strconv.Itoa(i)+"@example.com", now)
	}
	if len(a.failures) != 1 {
		t.Fatalf("megabyte addresses are kept under %d keys, want 1", len(a.failures))
	}
	for k := range a.failures {
		if len(k) > maxEmail {
			t.Errorf("a key of %d bytes is kept", len(k))
		}
	}

	for i := 0; i < maxTracked+500; i++ {
		a.failed("someone"+strconv.Itoa(i)+"@example.com", now)
	}
	if len(a.failures) > maxTracked {
		t.Errorf("%d addresses are counted at once, want at most %d", len(a.failures), maxTracked)
	}
	// The one being counted now is never the one forgotten.
	a.failed("dana@example.com", now)
	if len(a.failures[a.key("dana@example.com")]) != 1 {
		t.Error("the address just counted was forgotten")
	}
}
