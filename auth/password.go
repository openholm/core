// Package auth holds users, passwords, sessions, one-time links and sign-in throttling.
package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"sync"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

// Errors returned by the package; callers match them with errors.Is.
var (
	ErrBadCredentials = errors.New("auth: bad credentials")
	ErrEmailTaken     = errors.New("auth: email already in use")
	ErrWeakPassword   = errors.New("must be at least 12 characters and at most 1024 bytes")
	ErrLastOwner      = errors.New("auth: the last enabled owner cannot be changed")
	ErrNoSession      = errors.New("auth: no session")
	ErrTokenInvalid   = errors.New("auth: link is invalid, used or expired")
	ErrNotFound       = errors.New("auth: not found")
)

const (
	minPasswordRunes = 12
	maxPasswordBytes = 1024

	argonMemory  = 19456 // KiB
	argonTime    = 2
	argonThreads = 1
	argonSalt    = 16
	argonKey     = 32
)

// maxParallelHashes bounds argon2id runs at once: each takes argonMemory KiB, and the
// container is small, so a burst of sign-ins must queue instead of exhausting memory.
const maxParallelHashes = 4

var hashSlots = make(chan struct{}, maxParallelHashes)

// limited runs f once a hashing slot is free.
func limited(f func()) {
	hashSlots <- struct{}{}
	defer func() { <-hashSlots }()
	f()
}

// NormalizeEmail trims and lowercases an email address.
func NormalizeEmail(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// CheckPasswordRules returns ErrWeakPassword for a password under 12 characters or over 1024 bytes.
func CheckPasswordRules(pw string) error {
	if len(pw) > maxPasswordBytes || utf8.RuneCountInString(pw) < minPasswordRunes {
		return ErrWeakPassword
	}
	return nil
}

// HashPassword returns the argon2id hash of pw as a PHC string.
func HashPassword(pw string) (string, error) {
	salt := make([]byte, argonSalt)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	var key []byte
	limited(func() { key = argon2.IDKey([]byte(pw), salt, argonTime, argonMemory, argonThreads, argonKey) })
	b64 := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMemory, argonTime, argonThreads, b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

// VerifyPassword reports whether pw matches hash; any malformed hash does not match.
func VerifyPassword(hash, pw string) bool {
	parts := strings.Split(hash, "$")
	// "", "argon2id", "v=19", "m=..,t=..,p=..", salt, key
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false
	}
	var version int
	if n, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || n != 1 || version != argon2.Version {
		return false
	}
	var m, t uint32
	var p uint8
	if n, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil || n != 3 {
		return false
	}
	// Our own hashes only; refuse parameters that would let a bad row stall the server.
	if m == 0 || t == 0 || p == 0 || m > 4*argonMemory || t > 16 || p > 16 {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(want) == 0 {
		return false
	}
	var got []byte
	limited(func() { got = argon2.IDKey([]byte(pw), salt, t, m, p, uint32(len(want))) })
	return subtle.ConstantTimeCompare(got, want) == 1
}

var (
	dummyOnce sync.Once
	dummyHash string
)

// burnHash spends the time of one verification, for sign-in attempts on unknown accounts.
func burnHash(pw string) {
	dummyOnce.Do(func() { dummyHash, _ = HashPassword("dummy password for timing") })
	VerifyPassword(dummyHash, pw)
}
