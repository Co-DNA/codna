package domain

import (
	"errors"
	"fmt"
	"testing"
)

func TestMessageDropsSentinels(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{Invalid("no user %q", "x@y"), `no user "x@y"`},
		// Wrapped twice, which is what a per-file upload failure used to show.
		{Invalid("%v", Invalid("not a PDF")), "not a PDF"},
		{fmt.Errorf("share: %w", Invalid("unknown principal")), "share: unknown principal"},
		{Denied("share", Decision{Reason: "read only"}), "cannot share (read only)"},
		{errors.New("plain"), "plain"},
		{nil, ""},
	} {
		if got := Message(tc.err); got != tc.want {
			t.Errorf("Message(%v) = %q, want %q", tc.err, got, tc.want)
		}
	}
}
