package domain

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCutTextCutsBetweenCharacters(t *testing.T) {
	ka := strings.Repeat("ქართული ", 100) // three bytes a letter
	for _, max := range []int{0, 1, 2, 3, 4, 5, 299, 300, 301, len(ka) - 1, len(ka), len(ka) + 1} {
		got := CutText(ka, max)
		if !utf8.ValidString(got) || len(got) > max || !strings.HasPrefix(ka, got) || (max >= len(ka) && got != ka) {
			t.Errorf("CutText(…, %d) = %d bytes, valid %v", max, len(got), utf8.ValidString(got))
		}
		if max >= 3 && len(got) < max-3 {
			t.Errorf("CutText(…, %d) cut too much: %d bytes", max, len(got))
		}
	}
	if CutText("abc", 2) != "ab" {
		t.Error("ASCII is cut where asked")
	}
}
