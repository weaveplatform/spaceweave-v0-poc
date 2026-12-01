// Package password hashes and checks passwords with Argon2id, stored in the
// PHC string format ($argon2id$v=19$m=…,t=…,p=…$salt$hash) so the cost can
// be raised later without invalidating existing hashes.
package password

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"

	"golang.org/x/crypto/argon2"
)

// Cost is Argon2id's work factor.
type Cost struct {
	MemoryKiB uint32
	Passes    uint32
	Threads   uint8
}

// Default is RFC 9106's second recommended option (64 MiB, 3 passes) with
// 4 lanes: about 50 ms on a server core, slow enough that a stolen hash
// costs real money to guess at, fast enough for sign-in.
var Default = Cost{MemoryKiB: 64 * 1024, Passes: 3, Threads: 4}

// Cheap is for tests only.
var Cheap = Cost{MemoryKiB: 64, Passes: 1, Threads: 1}

// ErrFormat is a stored hash this package can't read.
var ErrFormat = errors.New("password: unrecognised hash")

const (
	saltLen = 16
	keyLen  = 32
)

// Hasher hashes with a cost and a source of randomness.
type Hasher struct {
	Cost   Cost
	Random io.Reader
}

// New is a hasher at cost, salted from crypto/rand.
func New(cost Cost) *Hasher { return &Hasher{Cost: cost, Random: rand.Reader} }

// Hash is password's PHC string with a fresh salt.
func (h *Hasher) Hash(password string) (string, error) {
	salt := make([]byte, saltLen)
	if _, err := io.ReadFull(h.Random, salt); err != nil {
		return "", fmt.Errorf("password: salt: %w", err)
	}
	c := h.Cost
	key := argon2.IDKey([]byte(password), salt, c.Passes, c.MemoryKiB, c.Threads, keyLen)
	b64 := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, c.MemoryKiB, c.Passes, c.Threads, b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

// Verify reports whether password matches hash, at the cost hash was made
// with. An empty hash (a person without a password) is checked against a
// dummy at this hasher's cost, so it takes as long as a real one: how long
// sign-in takes mustn't tell anyone which addresses have accounts.
func (h *Hasher) Verify(hash, password string) (bool, error) {
	if hash == "" {
		_, err := h.Hash(password)
		return false, err
	}
	parts := strings.Split(hash, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, ErrFormat
	}
	var version int
	var c Cost
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return false, ErrFormat
	}
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &c.MemoryKiB, &c.Passes, &c.Threads); err != nil ||
		c.MemoryKiB == 0 || c.Passes == 0 || c.Threads == 0 || c.MemoryKiB > 1<<21 || c.Passes > 16 {
		return false, ErrFormat
	}
	b64 := base64.RawStdEncoding
	salt, err := b64.DecodeString(parts[4])
	if err != nil {
		return false, ErrFormat
	}
	want, err := b64.DecodeString(parts[5])
	if err != nil || len(want) == 0 {
		return false, ErrFormat
	}
	got := argon2.IDKey([]byte(password), salt, c.Passes, c.MemoryKiB, c.Threads, uint32(len(want))) //nolint:gosec // decoded from at most a few dozen bytes
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}
