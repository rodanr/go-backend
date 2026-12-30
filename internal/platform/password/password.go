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
	"time"

	"golang.org/x/crypto/argon2"

	"example.com/go-backend/internal/platform/errs"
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
	maxMemoryKiB = 256 << 10 // 256 MiB
	maxTime      = 10
	maxThreads   = 16
)

// ErrBusy means the hashing queue stayed full for longer than the maximum wait.
// It reaches callers wrapped as an errs.KindUnavailable error (HTTP 503).
var ErrBusy = errors.New("password: too many hashes in flight")

// defaultMaxWait is how long a caller queues for a hashing slot before being
// refused: long enough to ride out a burst, far shorter than a request timeout,
// so a flood of logins cannot make every request wait out its full deadline.
const defaultMaxWait = 2 * time.Second

// ErrInvalidHash means the stored hash is not a well-formed argon2id PHC string.
var ErrInvalidHash = errors.New("password: invalid hash format")

// Hasher hashes and verifies passwords with a concurrency cap.
type Hasher struct {
	params  Params
	sem     chan struct{}
	maxWait time.Duration
	// dummy is a valid hash of a throwaway password, made once at construction,
	// that DummyVerify checks against.
	dummy string
}

// Option tunes a Hasher.
type Option func(*Hasher)

// WithMaxWait sets how long a caller may queue for a slot before it is refused.
func WithMaxWait(d time.Duration) Option { return func(h *Hasher) { h.maxWait = d } }

// NewHasher returns a Hasher allowing at most maxConcurrent simultaneous hashes.
func NewHasher(p Params, maxConcurrent int, opts ...Option) *Hasher {
	if maxConcurrent < 1 {
		maxConcurrent = 1
	}
	h := &Hasher{params: p, sem: make(chan struct{}, maxConcurrent), maxWait: defaultMaxWait}
	for _, opt := range opts {
		opt(h)
	}
	// Built here, outside any request and any lock, so the first unknown address
	// does the same single verification as every later one.
	salt := make([]byte, p.SaltLen)
	_, _ = rand.Read(salt) // never fails: crypto/rand aborts the process instead
	h.dummy = encode(p, salt, argon2.IDKey([]byte("dummy-password-for-timing"), salt, p.Time, p.MemoryKiB, p.Threads, p.KeyLen))
	return h
}

// acquire takes a hashing slot, waiting at most maxWait (and never past ctx).
func (h *Hasher) acquire(ctx context.Context) (release func(), err error) {
	select {
	case h.sem <- struct{}{}:
		return func() { <-h.sem }, nil
	default:
	}
	timer := time.NewTimer(h.maxWait)
	defer timer.Stop()
	select {
	case h.sem <- struct{}{}:
		return func() { <-h.sem }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timer.C:
		return nil, errs.Wrap(errs.ErrUnavailable, ErrBusy)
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
	_, _, _ = h.Verify(ctx, plain, h.dummy)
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
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version || parts[2] != fmt.Sprintf("v=%d", version) {
		return Params{}, nil, nil, ErrInvalidHash
	}
	var p Params
	var threads uint32
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &p.MemoryKiB, &p.Time, &threads); err != nil || parts[3] != fmt.Sprintf("m=%d,t=%d,p=%d", p.MemoryKiB, p.Time, threads) {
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
