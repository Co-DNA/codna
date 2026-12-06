package secrets_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/secrets"
)

const key = "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f"

func TestASealedValueOpensWithItsKeyAlone(t *testing.T) {
	box, err := secrets.New(key)
	if err != nil {
		t.Fatal(err)
	}
	plain := []byte("https://hooks.slack.com/services/T0/B0/secret")
	sealed, err := box.Seal(plain)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("hooks.slack.com")) {
		t.Fatal("the sealed value carries the plaintext")
	}
	again, _ := box.Seal(plain)
	if bytes.Equal(sealed, again) {
		t.Error("sealing twice gave the same bytes: the nonce is not fresh")
	}
	opened, err := box.Open(sealed)
	if err != nil || !bytes.Equal(opened, plain) {
		t.Fatalf("open = %q, %v", opened, err)
	}

	other, _ := secrets.New(strings.Repeat("ab", 32))
	if _, err := other.Open(sealed); err == nil || !strings.Contains(err.Error(), "CODNA_SECRETS_KEY") {
		t.Errorf("opened under another key: %v", err)
	}
	sealed[len(sealed)-1] ^= 1
	if _, err := box.Open(sealed); err == nil {
		t.Error("a changed value opened")
	}
}

func TestWithoutAKeyNothingIsSealed(t *testing.T) {
	box, err := secrets.New("")
	if err != nil || box != nil {
		t.Fatalf("New(\"\") = %v, %v; want no box and no error", box, err)
	}
	if _, err := box.Seal([]byte("x")); !errors.Is(err, secrets.ErrNoKey) {
		t.Errorf("seal without a key = %v", err)
	}
	if _, err := secrets.New("not hex"); err == nil {
		t.Error("a key that is not hex was taken")
	}
}
