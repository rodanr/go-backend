package command

import (
	"context"
	"encoding/json"
	"time"

	"example.com/go-backend/internal/features/identity/domain"
	"example.com/go-backend/internal/platform/cqrs"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/jobs"
)

// RecordAudit appends one idempotent auth audit log row.
type RecordAudit struct {
	EventID    ids.ID
	UserID     ids.ID
	EventType  string
	OccurredAt time.Time
	Details    map[string]any
}

// RecordAuditHandler is the decorated handler contract for RecordAudit.
type RecordAuditHandler = cqrs.CommandHandler[RecordAudit]

// AuditRecorder appends idempotent audit entries.
type AuditRecorder interface {
	RecordAudit(ctx context.Context, e domain.AuditEntry) error
}

type recordAuditHandler struct {
	audit AuditRecorder
}

// NewRecordAuditHandler returns a RecordAuditHandler.
func NewRecordAuditHandler(audit AuditRecorder) RecordAuditHandler {
	return &recordAuditHandler{audit: audit}
}

func (h *recordAuditHandler) Handle(ctx context.Context, cmd RecordAudit) error {
	var raw []byte
	if cmd.Details != nil {
		var err error
		if raw, err = json.Marshal(cmd.Details); err != nil {
			return jobs.Cancel(err)
		}
	}
	uid := cmd.UserID
	return h.audit.RecordAudit(ctx, domain.AuditEntry{
		EventID:    cmd.EventID,
		UserID:     &uid,
		EventType:  cmd.EventType,
		OccurredAt: cmd.OccurredAt,
		Details:    raw,
	})
}
