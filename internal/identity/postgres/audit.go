package postgres

import (
	"context"
	"fmt"

	identitydb "example.com/go-backend/internal/gen/db/identity"
	"example.com/go-backend/internal/identity/domain"
	"example.com/go-backend/internal/platform/ids"
)

// RecordAudit appends an entry. It is idempotent on EventID, so redelivered
// events do not duplicate rows.
func (r *Repository) RecordAudit(ctx context.Context, e domain.AuditEntry) error {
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

const (
	cleanupBatch    = 1000
	cleanupMaxLoops = 100_000 // batches per step per run: in practice until nothing is left
)

// Cleanup deletes expired tokens and invites, long-revoked sessions and old audit
// entries in small batches, so it never holds long locks or a huge transaction.
func (r *Repository) Cleanup(ctx context.Context, c domain.CleanupCutoffs) (domain.CleanupResult, error) {
	q := r.queries()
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
		// Retention of the audit log is fixed inside the database function: the
		// runtime role may not delete audit rows itself.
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
