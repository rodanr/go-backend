package idempotency

import (
	"bytes"
	"context"
	"maps"
	"slices"
	"sync"
	"time"

	"example.com/go-backend/internal/platform/ids"
)

type memEntry struct {
	reqHash     []byte
	done        bool
	lockedUntil time.Time
	createdAt   time.Time
	record      Record
}

type memKey struct {
	principal ids.ID
	key       string
}

// MemoryStore is an in-process Store for unit tests.
type MemoryStore struct {
	mu      sync.Mutex
	entries map[memKey]*memEntry
}

// NewMemoryStore returns an empty MemoryStore.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{entries: map[memKey]*memEntry{}}
}

// Acquire implements Store.
func (s *MemoryStore) Acquire(_ context.Context, principalID ids.ID, key string, reqHash []byte, leaseUntil, now time.Time) (State, *Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	k := memKey{principal: principalID, key: key}
	e, ok := s.entries[k]
	if !ok {
		s.entries[k] = &memEntry{
			reqHash:     slices.Clone(reqHash),
			lockedUntil: leaseUntil,
			createdAt:   now,
		}
		return StateAcquired, nil, nil
	}
	if !bytes.Equal(e.reqHash, reqHash) {
		return StateMismatch, nil, nil
	}
	if e.done {
		rec := Record{
			Status:  e.record.Status,
			Headers: maps.Clone(e.record.Headers),
			Body:    slices.Clone(e.record.Body),
		}
		return StateCompleted, &rec, nil
	}
	if !now.Before(e.lockedUntil) {
		e.lockedUntil = leaseUntil
		return StateAcquired, nil, nil
	}
	return StateInProgress, nil, nil
}

// Complete implements Store.
func (s *MemoryStore) Complete(_ context.Context, principalID ids.ID, key string, rec Record, _ time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	k := memKey{principal: principalID, key: key}
	if e, ok := s.entries[k]; ok {
		e.done = true
		e.record = Record{
			Status:  rec.Status,
			Headers: maps.Clone(rec.Headers),
			Body:    slices.Clone(rec.Body),
		}
	}
	return nil
}

// Release implements Store.
func (s *MemoryStore) Release(_ context.Context, principalID ids.ID, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.entries, memKey{principal: principalID, key: key})
	return nil
}

// PurgeBefore implements Store.
func (s *MemoryStore) PurgeBefore(_ context.Context, cutoff time.Time, limit int) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	deleted := 0
	for k, e := range s.entries {
		if deleted >= limit {
			break
		}
		if e.createdAt.Before(cutoff) {
			delete(s.entries, k)
			deleted++
		}
	}
	return deleted, nil
}
