package postgres

import (
	"context"
	"fmt"
	"time"

	"example.com/go-backend/internal/platform/webhook"
)

// WebhookStore implements webhook.Store backed by the webhook_events table.
type WebhookStore struct {
	db Querier
}

var _ webhook.Store = (*WebhookStore)(nil)

// NewWebhookStore returns a Postgres-backed webhook.Store.
func NewWebhookStore(db Querier) *WebhookStore { return &WebhookStore{db: db} }

// RecordOnce implements webhook.Store, joining an active ctx tx when present.
func (s *WebhookStore) RecordOnce(ctx context.Context, provider, eventID, eventType string) (bool, error) {
	q := QuerierFromContext(ctx, s.db)
	tag, err := q.Exec(ctx, `
		INSERT INTO webhook_events (provider, event_id, event_type)
		VALUES ($1, $2, $3)
		ON CONFLICT (provider, event_id) DO NOTHING`, provider, eventID, eventType)
	if err != nil {
		return false, fmt.Errorf("record webhook event: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

// MarkProcessed implements webhook.Store.
func (s *WebhookStore) MarkProcessed(ctx context.Context, provider, eventID string) error {
	q := QuerierFromContext(ctx, s.db)
	_, err := q.Exec(ctx, `UPDATE webhook_events SET processed_at = now() WHERE provider = $1 AND event_id = $2`, provider, eventID)
	if err != nil {
		return fmt.Errorf("mark webhook event processed: %w", err)
	}
	return nil
}

// PurgeBefore implements webhook.Store.
func (s *WebhookStore) PurgeBefore(ctx context.Context, retention time.Duration, limit int) (int, error) {
	q := QuerierFromContext(ctx, s.db)
	tag, err := q.Exec(ctx, `
		DELETE FROM webhook_events WHERE (provider, event_id) IN (
			SELECT provider, event_id FROM webhook_events WHERE received_at < now() - make_interval(secs => $1) LIMIT $2)`,
		retention.Seconds(), limit)
	if err != nil {
		return 0, fmt.Errorf("purge webhook events: %w", err)
	}
	return int(tag.RowsAffected()), nil
}
