package postgres

import (
	"context"
	"fmt"
	"time"

	identitydb "example.com/go-backend/internal/gen/db/identity"
	"example.com/go-backend/internal/platform/ids"
)

// AuditEntry is one row of the auth audit log.
type AuditEntry struct {
	EventID    ids.ID
	UserID     *ids.ID
	EventType  string
	OccurredAt time.Time
	Details    []byte // JSON object
}

// RecordAudit appends an entry. It is idempotent on EventID, so redelivered
// events do not duplicate rows.
func (s *Store) RecordAudit(ctx context.Context, e AuditEntry) error {
	details := e.Details
	if len(details) == 0 {
		details = []byte("{}")
	}
	err := s.queries().InsertAuditEntry(ctx, identitydb.InsertAuditEntryParams{
		ID: ids.New(), EventID: e.EventID, UserID: e.UserID, EventType: e.EventType,
		OccurredAt: e.OccurredAt, Details: details,
	})
	if err != nil {
		return fmt.Errorf("record audit entry: %w", err)
	}
	return nil
}

// ListAudit returns a user's most recent audit entries, newest first.
func (s *Store) ListAudit(ctx context.Context, userID ids.ID, limit int) ([]AuditEntry, error) {
	rows, err := s.queries().ListAuditEntries(ctx, &userID, int32(limit)) //nolint:gosec // callers pass small limits
	if err != nil {
		return nil, fmt.Errorf("list audit entries: %w", err)
	}
	out := make([]AuditEntry, len(rows))
	for i, r := range rows {
		out[i] = AuditEntry{EventID: r.EventID, UserID: r.UserID, EventType: r.EventType, OccurredAt: r.OccurredAt, Details: r.Details}
	}
	return out, nil
}

// CleanupResult counts what a Cleanup run deleted.
type CleanupResult struct {
	AccessTokens, RefreshTokens, EmailTokens, Invites, Sessions, AuditEntries int64
}

// CleanupCutoffs say how old a row must be before it is deleted.
type CleanupCutoffs struct {
	Tokens  time.Time // expired tokens and invites older than this
	Session time.Time // sessions revoked before this
	Audit   time.Time // audit entries older than this
}

const (
	cleanupBatch    = 1000
	cleanupMaxLoops = 100
)

// Cleanup deletes expired tokens and invites, long-revoked sessions and old audit
// entries in small batches, so it never holds long locks or a huge transaction.
func (s *Store) Cleanup(ctx context.Context, c CleanupCutoffs) (CleanupResult, error) {
	q := s.queries()
	var res CleanupResult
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
