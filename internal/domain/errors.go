package domain

import (
	"errors"
	"fmt"
	"strings"
)

// The error vocabulary shared by every surface, so the REST API and the MCP
// server map failures onto status codes and tool errors the same way.
var (
	ErrNotFound = errors.New("not found")
	// ErrForbidden is for actions the actor provably knows about: a read-only
	// grantee attempting a write. A denied *read* reports ErrNotFound instead,
	// because "this exists but you cannot see it" leaks the document's
	// existence and usually its title. See docs/permissions.md.
	ErrForbidden = errors.New("forbidden")
	ErrConflict  = errors.New("conflict")
	// ErrVersionConflict means an optimistic-concurrency check failed: someone
	// else wrote between the caller's read and its write.
	ErrVersionConflict = errors.New("version conflict")
	ErrInvalid         = errors.New("invalid")
)

// DeniedRead converts a permission denial on a read path into a not-found, so
// a caller cannot distinguish "absent" from "hidden".
func DeniedRead(what string) error {
	return fmt.Errorf("%s: %w", what, ErrNotFound)
}

// Denied reports a forbidden action, carrying the policy reason so the failure
// is explicable without re-deriving it.
func Denied(action string, d Decision) error {
	return fmt.Errorf("cannot %s (%s): %w", action, d.Reason, ErrForbidden)
}

func Invalid(format string, args ...any) error {
	return fmt.Errorf("%s: %w", fmt.Sprintf(format, args...), ErrInvalid)
}

func Conflict(format string, args ...any) error {
	return fmt.Errorf("%s: %w", fmt.Sprintf(format, args...), ErrConflict)
}

// Message renders an error for a person, without the sentinel it was wrapped
// with.
//
// The sentinels exist so callers can choose a status code or a run status;
// they are not prose. Left on, every message ends ": invalid" or ": forbidden",
// and one wrapped twice reads ": invalid: invalid". Every surface a person
// reads from -- HTTP responses, MCP tool results, automation run records --
// goes through this, so the fix cannot be applied in one place and missed in
// another.
func Message(err error) string {
	if err == nil {
		return ""
	}
	text := err.Error()
	for {
		trimmed := text
		for _, sentinel := range []error{ErrNotFound, ErrForbidden, ErrConflict, ErrVersionConflict, ErrInvalid} {
			trimmed = strings.TrimSuffix(trimmed, ": "+sentinel.Error())
		}
		if trimmed == text {
			return text
		}
		text = trimmed
	}
}
