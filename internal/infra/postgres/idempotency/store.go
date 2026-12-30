// Package idempotency implements platform/idempotency.Store over PostgreSQL's
// idempotency_keys table with crash-recovery leases and hourly retention purge.
package idempotency

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"example.com/go-backend/internal/infra/postgres"
	"example.com/go-backend/internal/platform/clock"
	platidemp "example.com/go-backend/internal/platform/idempotency"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/jobs"
)

const (
	purgeBatch      = 1000
	maxPurgeBatches = 100_000
)

// Store implements platform/idempotency.Store backed by idempotency_keys.
type Store struct {
	db postgres.Querier
}

var _ platidemp.Store = (*Store)(nil)

// New returns a Postgres-backed idempotency.Store.
func New(db postgres.Querier) *Store { return &Store{db: db} }

// Acquire implements platform/idempotency.Store atomically with crash-lease recovery.
func (s *Store) Acquire(ctx context.Context, principalID ids.ID, key string, reqHash []byte, leaseUntil, now time.Time) (platidemp.State, *platidemp.Record, error) {
	tag, err := s.db.Exec(ctx, `
		INSERT INTO idempotency_keys (principal_id, key, request_hash, status, locked_until, created_at)
		VALUES ($1, $2, $3, 'in_progress', $4, $5)
		ON CONFLICT (principal_id, key) DO NOTHING`,
		principalID, key, reqHash, leaseUntil, now)
	if err != nil {
		return 0, nil, fmt.Errorf("acquire idempotency key: %w", err)
	}
	if tag.RowsAffected() == 1 {
		return platidemp.StateAcquired, nil, nil
	}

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
		return platidemp.StateAcquired, nil, nil
	}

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
		return s.Acquire(ctx, principalID, key, reqHash, leaseUntil, now)
	}
	if err != nil {
		return 0, nil, fmt.Errorf("inspect idempotency key: %w", err)
	}
	if !bytes.Equal(storedHash, reqHash) {
		return platidemp.StateMismatch, nil, nil
	}
	if status == "done" && respStatus != nil {
		hdrs := map[string]string{}
		if len(respHdrs) > 0 {
			_ = json.Unmarshal(respHdrs, &hdrs)
		}
		return platidemp.StateCompleted, &platidemp.Record{
			Status:  *respStatus,
			Headers: hdrs,
			Body:    respBody,
		}, nil
	}
	return platidemp.StateInProgress, nil, nil
}

// Complete implements platform/idempotency.Store.
func (s *Store) Complete(ctx context.Context, principalID ids.ID, key string, rec platidemp.Record, _ time.Time) error {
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

// Release implements platform/idempotency.Store.
func (s *Store) Release(ctx context.Context, principalID ids.ID, key string) error {
	if _, err := s.db.Exec(ctx, `DELETE FROM idempotency_keys WHERE principal_id = $1 AND key = $2 AND status = 'in_progress'`, principalID, key); err != nil {
		return fmt.Errorf("release idempotency key: %w", err)
	}
	return nil
}

// PurgeBefore implements platform/idempotency.Store.
func (s *Store) PurgeBefore(ctx context.Context, cutoff time.Time, limit int) (int, error) {
	tag, err := s.db.Exec(ctx, `
		DELETE FROM idempotency_keys WHERE (principal_id, key) IN (
			SELECT principal_id, key FROM idempotency_keys WHERE created_at < $1 LIMIT $2)`,
		cutoff, limit)
	if err != nil {
		return 0, fmt.Errorf("purge idempotency keys: %w", err)
	}
	return int(tag.RowsAffected()), nil
}

// PurgeArgs is the periodic housekeeping job deleting keys older than 24h.
type PurgeArgs struct{}

// Kind implements jobs.Args.
func (PurgeArgs) Kind() string { return "idempotency.purge" }

type purgeWorker struct {
	store platidemp.Store
	clock clock.Clock
}

func (w purgeWorker) Work(ctx context.Context, _ PurgeArgs) error {
	cutoff := w.clock.Now().Add(-24 * time.Hour)
	for range maxPurgeBatches {
		n, err := w.store.PurgeBefore(ctx, cutoff, purgeBatch)
		if err != nil {
			return err
		}
		if n < purgeBatch {
			return nil
		}
	}
	return nil
}

// RegisterJobs registers the hourly purge of expired idempotency keys.
func RegisterJobs(jr *jobs.Registry, store platidemp.Store, clk clock.Clock) {
	jobs.Register[PurgeArgs](jr, purgeWorker{store: store, clock: clk})
	jobs.RegisterPeriodic(jr, time.Hour, func() PurgeArgs { return PurgeArgs{} })
}
