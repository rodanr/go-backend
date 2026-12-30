package postgres

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/idempotency"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/jobs"
)

// IdempotencyStore implements idempotency.Store backed by idempotency_keys.
type IdempotencyStore struct {
	db Querier
}

var _ idempotency.Store = (*IdempotencyStore)(nil)

// NewIdempotencyStore returns a Postgres-backed idempotency.Store.
func NewIdempotencyStore(db Querier) *IdempotencyStore { return &IdempotencyStore{db: db} }

// Acquire implements idempotency.Store atomically with crash-lease recovery.
func (s *IdempotencyStore) Acquire(ctx context.Context, principalID ids.ID, key string, reqHash []byte, leaseUntil, now time.Time) (idempotency.State, *idempotency.Record, error) {
	// Fast path: try to insert a fresh in_progress claim.
	tag, err := s.db.Exec(ctx, `
		INSERT INTO idempotency_keys (principal_id, key, request_hash, status, locked_until, created_at)
		VALUES ($1, $2, $3, 'in_progress', $4, $5)
		ON CONFLICT (principal_id, key) DO NOTHING`,
		principalID, key, reqHash, leaseUntil, now)
	if err != nil {
		return 0, nil, fmt.Errorf("acquire idempotency key: %w", err)
	}
	if tag.RowsAffected() == 1 {
		return idempotency.StateAcquired, nil, nil
	}

	// Reclaim an expired in_progress lease if the payload hash matches.
	reclaim, err := s.db.Exec(ctx, `
		UPDATE idempotency_keys
		SET locked_until = $4
		WHERE principal_id = $1 AND key = $2 AND request_hash = $3
		  AND status = 'in_progress' AND locked_until <= $5`,
		principalID, key, reqHash, leaseUntil, now)
	if err != nil {
		return 0, nil, fmt.Errorf("reclaim idempotency key: %w", err)
	}
	if reclaim.RowsAffected() == 1 {
		return idempotency.StateAcquired, nil, nil
	}

	// Inspect the existing row to distinguish Completed, Mismatch, or active InProgress.
	var (
		storedHash []byte
		status     string
		respStatus *int
		respHdrs   []byte
		respBody   []byte
	)
	err = s.db.QueryRow(ctx, `
		SELECT request_hash, status, response_status, response_headers, response_body
		FROM idempotency_keys
		WHERE principal_id = $1 AND key = $2`, principalID, key).Scan(&storedHash, &status, &respStatus, &respHdrs, &respBody)
	if errors.Is(err, pgx.ErrNoRows) {
		// Row was released concurrently between conflict and read; retry once.
		return s.Acquire(ctx, principalID, key, reqHash, leaseUntil, now)
	}
	if err != nil {
		return 0, nil, fmt.Errorf("inspect idempotency key: %w", err)
	}
	if !bytes.Equal(storedHash, reqHash) {
		return idempotency.StateMismatch, nil, nil
	}
	if status == "done" && respStatus != nil {
		hdrs := map[string]string{}
		if len(respHdrs) > 0 {
			_ = json.Unmarshal(respHdrs, &hdrs)
		}
		return idempotency.StateCompleted, &idempotency.Record{
			Status:  *respStatus,
			Headers: hdrs,
			Body:    respBody,
		}, nil
	}
	return idempotency.StateInProgress, nil, nil
}

// Complete implements idempotency.Store.
func (s *IdempotencyStore) Complete(ctx context.Context, principalID ids.ID, key string, rec idempotency.Record, _ time.Time) error {
	hdrJSON, err := json.Marshal(rec.Headers)
	if err != nil {
		return fmt.Errorf("marshal idempotency headers: %w", err)
	}
	if _, err := s.db.Exec(ctx, `
		UPDATE idempotency_keys
		SET status = 'done', response_status = $3, response_headers = $4, response_body = $5
		WHERE principal_id = $1 AND key = $2`,
		principalID, key, rec.Status, hdrJSON, rec.Body); err != nil {
		return fmt.Errorf("complete idempotency key: %w", err)
	}
	return nil
}

// Release implements idempotency.Store.
func (s *IdempotencyStore) Release(ctx context.Context, principalID ids.ID, key string) error {
	if _, err := s.db.Exec(ctx, `DELETE FROM idempotency_keys WHERE principal_id = $1 AND key = $2 AND status = 'in_progress'`, principalID, key); err != nil {
		return fmt.Errorf("release idempotency key: %w", err)
	}
	return nil
}

// PurgeBefore implements idempotency.Store.
func (s *IdempotencyStore) PurgeBefore(ctx context.Context, cutoff time.Time, limit int) (int, error) {
	tag, err := s.db.Exec(ctx, `
		DELETE FROM idempotency_keys WHERE (principal_id, key) IN (
			SELECT principal_id, key FROM idempotency_keys WHERE created_at < $1 LIMIT $2)`,
		cutoff, limit)
	if err != nil {
		return 0, fmt.Errorf("purge idempotency keys: %w", err)
	}
	return int(tag.RowsAffected()), nil
}

// IdempotencyPurgeArgs is the periodic housekeeping job deleting keys older than 24h.
type IdempotencyPurgeArgs struct{}

// Kind implements jobs.Args.
func (IdempotencyPurgeArgs) Kind() string { return "idempotency.purge" }

type idempotencyPurgeWorker struct {
	store idempotency.Store
	clock clock.Clock
}

func (w idempotencyPurgeWorker) Work(ctx context.Context, _ IdempotencyPurgeArgs) error {
	cutoff := w.clock.Now().Add(-24 * time.Hour)
	for range rateLimitMaxPurgeBatches {
		n, err := w.store.PurgeBefore(ctx, cutoff, rateLimitPurgeBatch)
		if err != nil {
			return err
		}
		if n < rateLimitPurgeBatch {
			return nil
		}
	}
	return nil
}

// RegisterIdempotencyJobs registers the hourly purge of expired idempotency keys.
func RegisterIdempotencyJobs(jr *jobs.Registry, store idempotency.Store, clk clock.Clock) {
	jobs.Register[IdempotencyPurgeArgs](jr, idempotencyPurgeWorker{store: store, clock: clk})
	jobs.RegisterPeriodic(jr, time.Hour, func() IdempotencyPurgeArgs { return IdempotencyPurgeArgs{} })
}
