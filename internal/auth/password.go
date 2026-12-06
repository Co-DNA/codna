// Package auth turns credentials into a domain.Actor.
//
// Two paths reach the same place: a session cookie from a web login, and an
// OAuth bearer token from the deployment's identity provider. Both resolve to
// the same user, and the permission policy sees no difference between them.
package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"github.com/Co-DNA/codna/internal/domain"
	"runtime"
	"strings"

	"golang.org/x/crypto/argon2"
)

// argon2id parameters.
//
// 64 MiB and one pass is the configuration the RFC 9106 authors recommend for
// memory-constrained environments, and it is a deliberate trade: memory cost
// is what makes GPU cracking expensive, so raising memory beats raising
// iterations. These are encoded into every hash, so changing them here does
// not invalidate existing passwords -- old hashes keep verifying with the
// parameters they were made with.
const (
	argonTime    = 1
	argonMemory  = 64 * 1024 // KiB
	argonKeyLen  = 32
	argonSaltLen = 16
)

var (
	ErrInvalidCredentials = errors.New("invalid credentials")
	errMalformedHash      = errors.New("malformed password hash")
)

// hashing bounds how many argon2id computations run at once. Each holds 64
// MiB while it runs, and nothing else limits how many sign-in attempts arrive
// together: unbounded, a burst of them is a way to run the server out of
// memory -- on a small instance, a handful is enough. The rest wait their turn,
// which at a few dozen milliseconds each is short.
var hashing = make(chan struct{}, 2)

func idKey(password, salt []byte, time, memory uint32, threads uint8, keyLen uint32) []byte {
	hashing <- struct{}{}
	defer func() { <-hashing }()
	return argon2.IDKey(password, salt, time, memory, threads, keyLen)
}

// HashPassword returns a PHC-format argon2id hash.
func HashPassword(password string) (string, error) {
	if len(password) < 12 {
		// A domain error, not a plain one: this reaches the API as a 400 with the
		// message, where a plain error would be a 500 that says nothing.
		return "", domain.Invalid("password must be at least 12 characters")
	}
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("generate salt: %w", err)
	}

	threads := uint8(runtime.NumCPU())
	if threads > 4 {
		threads = 4
	}

	key := idKey([]byte(password), salt, argonTime, argonMemory, threads, argonKeyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMemory, argonTime, threads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key),
	), nil
}

// VerifyPassword checks a password against a stored hash in constant time.
func VerifyPassword(password, encoded string) error {
	params, salt, want, err := decodeHash(encoded)
	if err != nil {
		return err
	}

	got := idKey([]byte(password), salt,
		params.time, params.memory, params.threads, uint32(len(want)))

	// subtle.ConstantTimeCompare, not bytes.Equal: an early-exit comparison
	// leaks how many leading bytes matched, which is enough to recover a hash
	// byte by byte given enough attempts.
	if subtle.ConstantTimeCompare(got, want) != 1 {
		return ErrInvalidCredentials
	}
	return nil
}

type argonParams struct {
	memory  uint32
	time    uint32
	threads uint8
}

func decodeHash(encoded string) (argonParams, []byte, []byte, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return argonParams{}, nil, nil, errMalformedHash
	}

	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil {
		return argonParams{}, nil, nil, errMalformedHash
	}
	if version != argon2.Version {
		return argonParams{}, nil, nil, fmt.Errorf("%w: unsupported version %d", errMalformedHash, version)
	}

	var p argonParams
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &p.memory, &p.time, &p.threads); err != nil {
		return argonParams{}, nil, nil, errMalformedHash
	}

	salt, err := base64.RawStdEncoding.Strict().DecodeString(parts[4])
	if err != nil {
		return argonParams{}, nil, nil, errMalformedHash
	}
	key, err := base64.RawStdEncoding.Strict().DecodeString(parts[5])
	if err != nil {
		return argonParams{}, nil, nil, errMalformedHash
	}

	// Validate before handing anything to argon2. A hash with an empty key
	// yields keyLen=0, which does not return -- so a single corrupted row in
	// the password_hash column would hang that login's goroutine forever
	// rather than failing it. Zero memory or zero threads are similarly
	// pathological. Everything here fails closed.
	if len(salt) == 0 || len(key) == 0 {
		return argonParams{}, nil, nil, fmt.Errorf("%w: empty salt or key", errMalformedHash)
	}
	if p.memory == 0 || p.time == 0 || p.threads == 0 {
		return argonParams{}, nil, nil, fmt.Errorf("%w: zero cost parameter", errMalformedHash)
	}

	return p, salt, key, nil
}
