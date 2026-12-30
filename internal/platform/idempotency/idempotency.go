// Package idempotency defines the technology-agnostic port and key validation
// for idempotent write requests (Idempotency-Key header).
//
// Keys are scoped by (principal_id, key) so one caller cannot probe or collide
// with another caller's retries. In-progress claims carry a lease (leaseUntil)
// so a process crash cannot leave a key permanently stuck in 409 Conflict.
package idempotency

import (
	"context"
	"crypto/sha256"
	"time"

	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/ids"
)

// MaxKeyLength is the maximum accepted Idempotency-Key length.
const MaxKeyLength = 128

// MaxResponseBytes caps the cached response body size so a large response cannot
// bloat memory or the idempotency store.
const MaxResponseBytes = 1 << 20 // 1 MiB

// CodeInvalidKey is the stable error code for a malformed Idempotency-Key header.
const CodeInvalidKey = "idempotency_key_invalid"

// CodeKeyMismatch is returned when a key is reused with a different request payload.
const CodeKeyMismatch = "idempotency_key_mismatch"

// CodeInProgress is returned when an identical key is currently being processed.
const CodeInProgress = "idempotency_key_in_progress"

// State is the outcome of attempting to acquire an idempotency key.
type State int

// Acquisition outcomes.
const (
	StateAcquired State = iota
	StateCompleted
	StateInProgress
	StateMismatch
)

// Record is the stored response replayed on a matching retry.
type Record struct {
	Status  int
	Headers map[string]string
	Body    []byte
}

// Store persists idempotency keys and cached responses.
type Store interface {
	// Acquire atomically claims (principalID, key) for reqHash until leaseUntil.
	// If an existing in_progress lease has expired (locked_until <= now), Acquire
	// reclaims it for the new attempt (if reqHash matches) or returns StateMismatch.
	Acquire(ctx context.Context, principalID ids.ID, key string, reqHash []byte, leaseUntil, now time.Time) (State, *Record, error)
	// Complete stores the finished response for (principalID, key).
	Complete(ctx context.Context, principalID ids.ID, key string, rec Record, now time.Time) error
	// Release removes an in-progress claim (for example after a 5xx failure so
	// the client may retry safely).
	Release(ctx context.Context, principalID ids.ID, key string) error
	// PurgeBefore deletes up to limit records created before cutoff.
	PurgeBefore(ctx context.Context, cutoff time.Time, limit int) (int, error)
}

// ParseKey validates an untrusted Idempotency-Key header value: 1..128 visible
// ASCII characters (0x21..0x7E), no whitespace or control characters.
func ParseKey(raw string) (string, error) {
	if len(raw) == 0 || len(raw) > MaxKeyLength {
		return "", errs.Invalid(CodeInvalidKey, "Idempotency-Key must be between 1 and 128 visible ASCII characters")
	}
	for i := range len(raw) {
		b := raw[i]
		if b < 0x21 || b > 0x7e {
			return "", errs.Invalid(CodeInvalidKey, "Idempotency-Key must contain only visible ASCII characters")
		}
	}
	return raw, nil
}

// HashRequest computes a stable digest over method, path and body so reusing a
// key with a different request is detected unambiguously.
func HashRequest(method, path string, body []byte) []byte {
	h := sha256.New()
	_, _ = h.Write([]byte(method))
	_, _ = h.Write([]byte{'\n'})
	_, _ = h.Write([]byte(path))
	_, _ = h.Write([]byte{'\n'})
	_, _ = h.Write(body)
	return h.Sum(nil)
}
