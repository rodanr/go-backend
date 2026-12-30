package river

import (
	"context"
	"encoding/json"
	"fmt"

	"example.com/go-backend/internal/infra/postgres"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/jobs"
)

// Inspector implements jobs.Inspector over River's river_job table.
// It returns redacted job metadata only and never exposes raw Args payloads.
type Inspector struct {
	db postgres.Querier
}

var _ jobs.Inspector = (*Inspector)(nil)

// NewInspector returns a River-backed jobs.Inspector.
func NewInspector(db postgres.Querier) *Inspector { return &Inspector{db: db} }

// ListDiscarded returns up to limit discarded jobs, newest first, without Args.
func (i *Inspector) ListDiscarded(ctx context.Context, limit int) ([]jobs.DeadLetterItem, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := i.db.Query(ctx, `
		SELECT id, kind, queue, state::text, attempt, max_attempts, COALESCE(to_jsonb(errors), '[]'::jsonb), metadata, created_at, finalized_at
		FROM river_job
		WHERE state = 'discarded'
		ORDER BY finalized_at DESC NULLS LAST, id DESC
		LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("list discarded jobs: %w", err)
	}
	defer rows.Close()

	var out []jobs.DeadLetterItem
	for rows.Next() {
		var (
			item    jobs.DeadLetterItem
			rawErrs []byte
			rawMeta []byte
		)
		if err := rows.Scan(
			&item.ID, &item.Kind, &item.Queue, &item.State, &item.Attempt, &item.MaxAttempts,
			&rawErrs, &rawMeta, &item.CreatedAt, &item.FinalizedAt,
		); err != nil {
			return nil, fmt.Errorf("scan discarded job: %w", err)
		}
		var errEntries []struct {
			Error string `json:"error"`
		}
		if len(rawErrs) > 0 && json.Unmarshal(rawErrs, &errEntries) == nil {
			for _, e := range errEntries {
				item.Errors = append(item.Errors, e.Error)
			}
		}
		var meta struct {
			RequestID string `json:"request_id"`
		}
		if len(rawMeta) > 0 && json.Unmarshal(rawMeta, &meta) == nil {
			item.RequestID = meta.RequestID
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list discarded jobs: %w", err)
	}
	return out, nil
}

// RetryDiscarded transitions a single discarded job back to available.
// Returns errs.ErrNotFound if the job does not exist or is not discarded.
func (i *Inspector) RetryDiscarded(ctx context.Context, jobID int64) error {
	tag, err := i.db.Exec(ctx, `
		UPDATE river_job
		SET state = 'available', scheduled_at = now(), finalized_at = NULL, max_attempts = GREATEST(max_attempts, attempt + 1)
		WHERE id = $1 AND state = 'discarded'`, jobID)
	if err != nil {
		return fmt.Errorf("retry discarded job %d: %w", jobID, err)
	}
	if tag.RowsAffected() == 0 {
		return errs.ErrNotFound
	}
	return nil
}

// Stats returns current job counts by state.
func (i *Inspector) Stats(ctx context.Context) (jobs.QueueStats, error) {
	rows, err := i.db.Query(ctx, `
		SELECT state::text, count(*)
		FROM river_job
		WHERE state IN ('available', 'running', 'retryable', 'scheduled', 'discarded')
		GROUP BY state`)
	if err != nil {
		return jobs.QueueStats{}, fmt.Errorf("query job stats: %w", err)
	}
	defer rows.Close()

	var stats jobs.QueueStats
	for rows.Next() {
		var state string
		var count int64
		if err := rows.Scan(&state, &count); err != nil {
			return jobs.QueueStats{}, fmt.Errorf("scan job stats: %w", err)
		}
		switch state {
		case "available":
			stats.Available = count
		case "running":
			stats.Running = count
		case "retryable":
			stats.Retryable = count
		case "scheduled":
			stats.Scheduled = count
		case "discarded":
			stats.Discarded = count
		}
	}
	if err := rows.Err(); err != nil {
		return jobs.QueueStats{}, fmt.Errorf("query job stats: %w", err)
	}
	return stats, nil
}
