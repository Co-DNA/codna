package domain

import "unicode/utf8"

// CutText answers s cut to at most max bytes, at a character's start: a
// Georgian letter is three bytes, and a cut through one leaves text Postgres
// refuses to store ("invalid byte sequence for encoding UTF8") and JSON shows
// as "�". A run's log was refused so on 2026-11-05.
func CutText(s string, max int) string {
	if len(s) <= max {
		return s
	}
	if max <= 0 {
		return ""
	}
	for max > 0 && !utf8.RuneStart(s[max]) {
		max--
	}
	return s[:max]
}
