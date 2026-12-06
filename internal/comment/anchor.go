package comment

import (
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// Keeping a comment on its text (docs/adr/0048). The page's text never holds
// a marker: a thread names its passage by the passage itself (the quote) and a
// little of the text either side of it (prefix and suffix), as edit_document
// names what it changes. Finding it again in a newer version is looking for
// the quote; when it occurs more than once, the occurrence whose surroundings
// match best wins, and among equals the one nearest where it last was. When
// the quote is gone, the thread is detached: CoDNA does not guess where the
// text went.

// contextBytes is how much text either side of a quote is kept.
const contextBytes = 64

// locate finds quote in text, or reports false. hint is where it last was, a
// byte offset, or -1 when not known.
func locate(text, quote, prefix, suffix string, hint int) (int, bool) {
	if quote == "" {
		return 0, false
	}
	best, bestScore, bestDist := -1, -1, 0
	for from := 0; from <= len(text); {
		i := strings.Index(text[from:], quote)
		if i < 0 {
			break
		}
		at := from + i
		score := commonSuffix(text[:at], prefix) + commonPrefix(text[at+len(quote):], suffix)
		dist := 0
		if hint >= 0 {
			dist = at - hint
			if dist < 0 {
				dist = -dist
			}
		}
		if score > bestScore || (score == bestScore && dist < bestDist) {
			best, bestScore, bestDist = at, score, dist
		}
		// Overlapping occurrences count too ("aa" in "aaa").
		_, size := utf8.DecodeRuneInString(text[at:])
		from = at + max(size, 1)
	}
	return best, best >= 0
}

// occurrences counts where quote appears in text, overlaps included.
func occurrences(text, quote string) int {
	n := 0
	for from := 0; from <= len(text); {
		i := strings.Index(text[from:], quote)
		if i < 0 {
			break
		}
		n++
		_, size := utf8.DecodeRuneInString(text[from+i:])
		from += i + max(size, 1)
	}
	return n
}

// surroundings is the text either side of [at, at+n) a thread keeps, cut at
// rune boundaries.
func surroundings(text string, at, n int) (prefix, suffix string) {
	start := max(at-contextBytes, 0)
	for start < at && !utf8.RuneStart(text[start]) {
		start++
	}
	end := min(at+n+contextBytes, len(text))
	for end > at+n && end < len(text) && !utf8.RuneStart(text[end]) {
		end--
	}
	return text[start:at], text[at+n : end]
}

func commonSuffix(a, b string) int {
	n := 0
	for n < len(a) && n < len(b) && a[len(a)-1-n] == b[len(b)-1-n] {
		n++
	}
	return n
}

func commonPrefix(a, b string) int {
	n := 0
	for n < len(a) && n < len(b) && a[n] == b[n] {
		n++
	}
	return n
}

// utf16At turns a byte offset into text into the offset the web's editor and
// browser count in: UTF-16 code units.
func utf16At(text string, at int) int {
	n := 0
	for _, r := range text[:min(at, len(text))] {
		n += utf16.RuneLen(r)
	}
	return n
}

// byteAt turns a UTF-16 offset into text into a byte offset, or -1 when it
// is past the end or falls inside a character.
func byteAt(text string, units int) int {
	n := 0
	for i, r := range text {
		if n == units {
			return i
		}
		if n > units {
			return -1
		}
		n += utf16.RuneLen(r)
	}
	if n == units {
		return len(text)
	}
	return -1
}
