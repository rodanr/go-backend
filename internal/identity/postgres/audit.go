package postgres

import (
	"context"
	"fmt"

	identitydb "example.com/go-backend/internal/gen/db/identity"
	"example.com/go-backend/internal/identity"
	"example.com/go-backend/internal/platform/ids"
)

// RecordAudit appends an entry. It is idempotent on EventID, so redelivered
// events do not duplicate rows.
func (r *Repository) RecordAudit(ctx context.Context, e identity.AuditEntry) error {
	details := e.Details
	if len(details) == 0 {
		details = []byte("{}")
	}
	err := r.queries().InsertAuditEntry(ctx, identitydb.InsertAuditEntryParams{
		ID: ids.New(), EventID: e.EventID, UserID: e.UserID, EventType: e.EventType,
		OccurredAt: e.OccurredAt, Details: details,
	})
	if err != nil {
		return fmt.Errorf("record audit entry: %w", err)
	}
	return nil
}

// ListAudit returns a user's most recent audit entries, newest first.
func (r *Repository) ListAudit(ctx context.Context, userID ids.ID, limit int) ([]identity.AuditEntry, error) {
	rows, err := r.queries().ListAuditEntries(ctx, &userID, int32(limit)) //nolint:gosec // callers pass small limits
	if err != nil {
		return nil, fmt.Errorf("list audit entries: %w", err)
	}
	out := make([]identity.AuditEntry, len(rows))
	for i, row := range rows {
		out[i] = identity.AuditEntry{EventID: row.EventID, UserID: row.UserID, EventType: row.EventType, OccurredAt: row.OccurredAt, Details: row.Details}
	}
	return out, nil
}

const (
	cleanupBatch    = 1000
	cleanupMaxLoops = 100
)

// Cleanup deletes expired tokens and invites, long-revoked sessions and old audit
// entries in small batches, so it never holds long locks or a huge transaction.
func (r *Repository) Cleanup(ctx context.Context, c identity.CleanupCutoffs) (identity.CleanupResult, error) {
	q := r.queries()
	var res identity.CleanupResult
	steps := []struct {
		name string
		into *int64
		run  func() (int64, error)
	}{
		{"access tokens", &res.AccessTokens, func() (int64, error) { return q.DeleteExpiredAccessTokens(ctx, c.Tokens, cleanupBatch) }},
		{"refresh tokens", &res.RefreshTokens, func() (int64, error) { return q.DeleteExpiredRefreshTokens(ctx, c.Tokens, cleanupBatch) }},
		{"email tokens", &res.EmailTokens, func() (int64, error) { return q.DeleteExpiredEmailTokens(ctx, c.Tokens, cleanupBatch) }},
		{"invites", &res.Invites, func() (int64, error) { return q.DeleteExpiredInvites(ctx, c.Tokens, cleanupBatch) }},
		{"revoked sessions", &res.Sessions, func() (int64, error) { return q.DeleteRevokedSessions(ctx, &c.Session, cleanupBatch) }},
		{"audit entries", &res.AuditEntries, func() (int64, error) { return q.DeleteOldAuditEntries(ctx, c.Audit, cleanupBatch) }},
	}
	for _, step := range steps {
		for range cleanupMaxLoops {
			n, err := step.run()
			if err != nil {
				return res, fmt.Errorf("delete expired %s: %w", step.name, err)
			}
			*step.into += n
			if n < cleanupBatch {
				break
			}
		}
	}
	return res, nil
}
