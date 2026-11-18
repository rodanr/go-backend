// Package password hashes and verifies passwords with argon2id.
//
// Hashing is deliberately expensive in memory, so it is the easiest way to
// exhaust a small server. Hasher therefore caps concurrent hashing: extra
// callers wait (bounded by their request context) instead of multiplying memory
// use. Hashes are stored in the standard PHC string format, so parameters can
// change over time and old hashes are upgraded on the next successful login.
package password

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"sync"

	"golang.org/x/crypto/argon2"
)

// Params are the argon2id cost settings.
type Params struct {
	MemoryKiB uint32
	Time      uint32
	Threads   uint8
	KeyLen    uint32
	SaltLen   uint32
}

// Default follows the OWASP password storage guidance (argon2id, 19 MiB, t=2,
// p=1), which suits small hosts: about 30 ms per hash.
func Default() Params {
	return Params{MemoryKiB: 19 * 1024, Time: 2, Threads: 1, KeyLen: 32, SaltLen: 16}
}

// Bounds applied to parameters read from a stored hash, so a corrupted or
// hostile row cannot make verification allocate gigabytes.
const (
	maxMemoryKiB = 1 << 20 // 1 GiB
	maxTime      = 10
	maxThreads   = 16
)

// ErrInvalidHash means the stored hash is not a well-formed argon2id PHC string.
var ErrInvalidHash = errors.New("password: invalid hash format")

// Hasher hashes and verifies passwords with a concurrency cap.
type Hasher struct {
	params Params
	sem    chan struct{}

	dummyMu sync.Mutex
	dummy   string
}

// NewHasher returns a Hasher allowing at most maxConcurrent simultaneous hashes.
func NewHasher(p Params, maxConcurrent int) *Hasher {
	if maxConcurrent < 1 {
		maxConcurrent = 1
	}
	return &Hasher{params: p, sem: make(chan struct{}, maxConcurrent)}
}

func (h *Hasher) acquire(ctx context.Context) (release func(), err error) {
	select {
	case h.sem <- struct{}{}:
		return func() { <-h.sem }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Hash returns the PHC-encoded argon2id hash of plain with a fresh random salt.
func (h *Hasher) Hash(ctx context.Context, plain string) (string, error) {
	release, err := h.acquire(ctx)
	if err != nil {
		return "", err
	}
	defer release()

	salt := make([]byte, h.params.SaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("generate salt: %w", err)
	}
	key := argon2.IDKey([]byte(plain), salt, h.params.Time, h.params.MemoryKiB, h.params.Threads, h.params.KeyLen)
	return encode(h.params, salt, key), nil
}

// Verify reports whether plain matches encoded, in constant time. needsRehash is
// true when the stored hash uses weaker parameters than the current ones.
func (h *Hasher) Verify(ctx context.Context, plain, encoded string) (ok, needsRehash bool, err error) {
	p, salt, want, err := decode(encoded)
	if err != nil {
		return false, false, err
	}
	release, err := h.acquire(ctx)
	if err != nil {
		return false, false, err
	}
	defer release()

	got := argon2.IDKey([]byte(plain), salt, p.Time, p.MemoryKiB, p.Threads, uint32(len(want))) //nolint:gosec // len(want) is bounded by decode
	if subtle.ConstantTimeCompare(got, want) != 1 {
		return false, false, nil
	}
	return true, weaker(p, h.params), nil
}

// DummyVerify spends the same time as a real verification and always fails. Call
// it when the account does not exist so response timing does not reveal which
// emails are registered.
func (h *Hasher) DummyVerify(ctx context.Context, plain string) {
	dummy, err := h.dummyHash(ctx)
	if err != nil {
		return // the next call retries; a failed attempt must never disable the defence for good
	}
	_, _, _ = h.Verify(ctx, plain, dummy)
}

func (h *Hasher) dummyHash(ctx context.Context) (string, error) {
	h.dummyMu.Lock()
	defer h.dummyMu.Unlock()
	if h.dummy != "" {
		return h.dummy, nil
	}
	d, err := h.Hash(context.WithoutCancel(ctx), "dummy-password-for-timing")
	if err != nil {
		return "", err
	}
	h.dummy = d
	return d, nil
}

func weaker(stored, current Params) bool {
	return stored.MemoryKiB < current.MemoryKiB || stored.Time < current.Time || stored.Threads < current.Threads
}

func encode(p Params, salt, key []byte) string {
	b64 := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, p.MemoryKiB, p.Time, p.Threads, b64.EncodeToString(salt), b64.EncodeToString(key))
}

func decode(encoded string) (Params, []byte, []byte, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" {
		return Params{}, nil, nil, ErrInvalidHash
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return Params{}, nil, nil, ErrInvalidHash
	}
	var p Params
	var threads uint32
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &p.MemoryKiB, &p.Time, &threads); err != nil {
		return Params{}, nil, nil, ErrInvalidHash
	}
	if p.MemoryKiB == 0 || p.MemoryKiB > maxMemoryKiB || p.Time == 0 || p.Time > maxTime || threads == 0 || threads > maxThreads {
		return Params{}, nil, nil, ErrInvalidHash
	}
	p.Threads = uint8(threads) // bounded above (maxThreads)

	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) < 8 {
		return Params{}, nil, nil, ErrInvalidHash
	}
	key, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(key) < 16 || len(key) > 64 {
		return Params{}, nil, nil, ErrInvalidHash
	}
	return p, salt, key, nil
}
