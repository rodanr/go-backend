package service

import (
	"context"
	"encoding/json"

	"example.com/go-backend/internal/identity/domain"

	"example.com/go-backend/internal/platform/events"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/jobs"
)

// RecordAudit appends one row to the auth audit log for a published event. The
// worker's event subscribers call it; delivery is at least once and the insert is
// idempotent on the event id, so redelivery never duplicates a row.
func (s *Service) RecordAudit(ctx context.Context, env events.Envelope, userID ids.ID, details map[string]any) error {
	var raw []byte
	if details != nil {
		var err error
		if raw, err = json.Marshal(details); err != nil {
			return jobs.Cancel(err)
		}
	}
	return s.repo.RecordAudit(ctx, domain.AuditEntry{
		EventID: env.ID, UserID: &userID, EventType: env.Type, OccurredAt: env.OccurredAt, Details: raw,
	})
}
