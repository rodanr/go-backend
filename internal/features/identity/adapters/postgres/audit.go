package postgres

import (
	"context"
	"fmt"

	"example.com/go-backend/internal/features/identity/domain"
	identitydb "example.com/go-backend/internal/gen/db/identity"
	"example.com/go-backend/internal/platform/ids"
)

// RecordAudit appends an idempotent audit entry.
func (r *Repository) RecordAudit(ctx context.Context, e domain.AuditEntry) error {
	details := e.Details
	if len(details) == 0 {
		details = []byte("{}")
	}
	err := r.queries(ctx).InsertAuditEntry(ctx, identitydb.InsertAuditEntryParams{
		ID: ids.New(), EventID: e.EventID, UserID: e.UserID, EventType: e.EventType,
		OccurredAt: e.OccurredAt, Details: details,
	})
	if err != nil {
		return fmt.Errorf("record audit entry: %w", err)
	}
	return nil
}

const (
	cleanupBatch    = 1000
	cleanupMaxLoops = 100_000
)

// Cleanup deletes expired tokens, invites, revoked sessions and old audit rows in batches.
func (r *Repository) Cleanup(ctx context.Context, c domain.CleanupCutoffs) (domain.CleanupResult, error) {
	q := r.queries(ctx)
	var res domain.CleanupResult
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
		{"audit entries", &res.AuditEntries, func() (int64, error) { return q.PurgeAuditLog(ctx, cleanupBatch) }},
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
