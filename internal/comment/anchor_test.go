package comment

import "testing"

func TestLocatePrefersMatchingSurroundingsThenNearness(t *testing.T) {
	text := "alpha beta. gamma beta. delta beta."
	// Surroundings say the middle one.
	if at, ok := locate(text, "beta", "gamma ", ". delta", -1); !ok || at != 18 {
		t.Fatalf("got %d %v", at, ok)
	}
	// None given: nearest the hint.
	if at, _ := locate(text, "beta", "", "", 30); at != 30 {
		t.Fatalf("got %d", at)
	}
	if _, ok := locate(text, "omega", "", "", -1); ok {
		t.Fatal("found what is not there")
	}
	if n := occurrences("aaa", "aa"); n != 2 {
		t.Fatalf("overlaps: %d", n)
	}
}

func TestOffsetsInUTF16(t *testing.T) {
	text := "გამარჯობა 😀 hello"
	at := len("გამარჯობა 😀 ")
	u := utf16At(text, at)
	if u != 13 { // 9 Georgian letters, a space, a surrogate pair, a space
		t.Fatalf("utf16 at %d", u)
	}
	if b := byteAt(text, u); b != at {
		t.Fatalf("back to bytes: %d, want %d", b, at)
	}
	if b := byteAt(text, 11); b != -1 { // inside the pair
		t.Fatalf("inside a character: %d", b)
	}
	p, s := surroundings(text, at, 5)
	if p != "გამარჯობა 😀 " || s != "" {
		t.Fatalf("surroundings %q %q", p, s)
	}
}
