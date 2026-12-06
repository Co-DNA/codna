package speech

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func runes(s string) int { return utf8.RuneCountInString(s) }

// Pieces are cut at paragraphs, then sentences; short ones run together;
// none is over the limit; and nothing is lost but the spaces between.
func TestPieces(t *testing.T) {
	para := strings.Repeat("The board met on Tuesday and made three decisions. ", 10) // 510
	text := "Minutes.\n\n" + strings.TrimSpace(para) + "\n\n" + strings.TrimSpace(para) + "\n\nThat was all."
	pieces := Pieces(text, 3000)
	if len(pieces) < 2 {
		t.Fatalf("one piece for %d characters", runes(text))
	}
	if runes(pieces[0]) > FirstPieceCharacters {
		t.Fatalf("first piece is %d characters", runes(pieces[0]))
	}
	for i, p := range pieces {
		if runes(p) > PieceCharacters {
			t.Fatalf("piece %d is %d characters", i, runes(p))
		}
		if !strings.HasSuffix(p, ".") {
			t.Fatalf("piece %d does not end a sentence: %q", i, p[len(p)-20:])
		}
	}
	if got, want := squash(strings.Join(pieces, " ")), squash(text); got != want {
		t.Fatalf("words lost:\n%s\n%s", got, want)
	}
	if !strings.HasPrefix(pieces[0], "Minutes.\n\nThe board") {
		t.Fatalf("a short heading runs into what follows: %q", pieces[0][:30])
	}
}

// The service's limit, when lower than ours, is the one kept.
func TestPiecesUnderTheServicesLimit(t *testing.T) {
	text := strings.Repeat("One sentence here. ", 100)
	for _, p := range Pieces(text, 100) {
		if runes(p) > 100 {
			t.Fatalf("%d characters over a limit of 100", runes(p))
		}
	}
}

// Georgian ends sentences with the same marks, and is counted in
// characters, not bytes.
func TestPiecesGeorgian(t *testing.T) {
	sentence := "შეხვედრაზე სამი გადაწყვეტილება მიიღეს! "
	text := strings.Repeat(sentence, 60)
	pieces := Pieces(text, 3000)
	if len(pieces) < 2 {
		t.Fatalf("%d pieces", len(pieces))
	}
	for i, p := range pieces {
		if runes(p) > PieceCharacters || !strings.HasSuffix(p, "!") {
			t.Fatalf("piece %d: %d characters, ends %q", i, runes(p), string([]rune(p)[runes(p)-3:]))
		}
	}
	if Language(text) != "ka" || Language("Hello, გამარჯობა world and more words") != "" {
		t.Fatal("language")
	}
}

// A sentence with no marks is cut at its words, and a run with no spaces
// anywhere.
func TestPiecesOfOneLongSentence(t *testing.T) {
	text := strings.Repeat("word ", 1000)
	pieces := Pieces(text, 3000)
	for i, p := range pieces {
		if runes(p) > PieceCharacters || strings.HasPrefix(p, " ") || strings.HasSuffix(p, " ") ||
			strings.Contains(p, "wor ") {
			t.Fatalf("piece %d cut badly: %d characters", i, runes(p))
		}
	}
	if squash(strings.Join(pieces, " ")) != squash(text) {
		t.Fatal("words lost")
	}

	blob := strings.Repeat("x", 5000)
	pieces = Pieces(blob, 3000)
	if strings.Join(pieces, "") != blob {
		t.Fatal("a run with no spaces lost characters")
	}
	for _, p := range pieces {
		if runes(p) > PieceCharacters {
			t.Fatalf("%d characters", runes(p))
		}
	}
}

func TestPiecesOfNothing(t *testing.T) {
	if got := Pieces(" \n\n ", 3000); len(got) != 0 {
		t.Fatalf("%q", got)
	}
}

func TestPageText(t *testing.T) {
	got := PageText("Onboarding", "# Onboarding\n\nWelcome.\n\n```sh\nmake\n```\n")
	if got != "Onboarding.\n\nWelcome." {
		t.Fatalf("%q", got)
	}
	if got := PageText("Why?", "Because."); got != "Why?\n\nBecause." {
		t.Fatalf("%q", got)
	}
	if got := PageText("Empty", ""); got != "Empty." {
		t.Fatalf("%q", got)
	}
}

func squash(s string) string { return strings.Join(strings.Fields(s), " ") }
