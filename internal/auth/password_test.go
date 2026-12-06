package auth_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Co-DNA/codna/internal/auth"
)

func TestPasswordHashing(t *testing.T) {
	const password = "correct horse battery staple"

	hash, err := auth.HashPassword(password)
	if err != nil {
		t.Fatalf("hash: %v", err)
	}

	t.Run("verifies the right password", func(t *testing.T) {
		if err := auth.VerifyPassword(password, hash); err != nil {
			t.Errorf("verify: %v", err)
		}
	})

	t.Run("rejects the wrong one", func(t *testing.T) {
		if err := auth.VerifyPassword("wrong password entirely", hash); !errors.Is(err, auth.ErrInvalidCredentials) {
			t.Errorf("got %v, want invalid credentials", err)
		}
	})

	t.Run("salts, so identical passwords hash differently", func(t *testing.T) {
		other, err := auth.HashPassword(password)
		if err != nil {
			t.Fatal(err)
		}
		if other == hash {
			t.Error("two hashes of the same password are identical; the salt is not working")
		}
		// Both must still verify.
		if err := auth.VerifyPassword(password, other); err != nil {
			t.Errorf("second hash does not verify: %v", err)
		}
	})

	t.Run("encodes its parameters, so they can be changed later", func(t *testing.T) {
		// A hash that did not carry its own parameters would be unverifiable
		// after the cost settings changed.
		if !strings.HasPrefix(hash, "$argon2id$v=19$m=65536,t=1,p=") {
			t.Errorf("hash = %q, want PHC format with parameters", hash)
		}
	})

	t.Run("short passwords are refused", func(t *testing.T) {
		if _, err := auth.HashPassword("short"); err == nil {
			t.Error("accepted a 5-character password")
		}
	})
}

func TestVerifyRejectsMalformedHashes(t *testing.T) {
	// A corrupted or truncated hash column must fail closed, never open.
	for _, bad := range []string{
		"", "notahash", "$argon2id$", "$argon2id$v=19$m=65536,t=1,p=4$$",
		"$argon2i$v=19$m=65536,t=1,p=4$c2FsdA$aGFzaA",
		"$argon2id$v=99$m=65536,t=1,p=4$c2FsdA$aGFzaA",
		"$argon2id$v=19$m=65536,t=1,p=4$!!!$aGFzaA",
	} {
		if err := auth.VerifyPassword("anything", bad); err == nil {
			t.Errorf("malformed hash %q verified successfully", bad)
		}
	}
}

// A hash with an empty key makes argon2 run with keyLen=0, which never
// returns. One corrupted row in password_hash would otherwise hang that
// login's goroutine forever instead of failing it -- a denial of service
// reachable from a database that is merely damaged, not compromised.
func TestVerifyDoesNotHangOnDegenerateParameters(t *testing.T) {
	degenerate := []string{
		"$argon2id$v=19$m=65536,t=1,p=4$$",             // empty salt and key
		"$argon2id$v=19$m=65536,t=1,p=4$c2FsdA$",       // empty key
		"$argon2id$v=19$m=65536,t=1,p=4$$aGFzaA",       // empty salt
		"$argon2id$v=19$m=0,t=1,p=4$c2FsdA$aGFzaA",     // zero memory
		"$argon2id$v=19$m=65536,t=0,p=4$c2FsdA$aGFzaA", // zero iterations
		"$argon2id$v=19$m=65536,t=1,p=0$c2FsdA$aGFzaA", // zero threads
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		for _, bad := range degenerate {
			if err := auth.VerifyPassword("anything", bad); err == nil {
				t.Errorf("degenerate hash %q verified successfully", bad)
			}
		}
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("VerifyPassword did not return; a malformed hash can hang a request")
	}
}
