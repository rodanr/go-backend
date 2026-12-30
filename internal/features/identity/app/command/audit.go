package command

import (
	"context"
	"encoding/json"

	"example.com/go-backend/internal/features/identity/ports"
	"example.com/go-backend/internal/platform/jobs"
)

// RecordAuditHandler appends one idempotent auth audit log row.
type RecordAuditHandler struct {
	audit ports.AuditRecorder
}

// NewRecordAuditHandler returns a RecordAuditHandler.
func NewRecordAuditHandler(audit ports.AuditRecorder) *RecordAuditHandler {
	return &RecordAuditHandler{audit: audit}
}

// Handle implements cqrs.CommandHandler[ports.RecordAuditCommand].
func (h *RecordAuditHandler) Handle(ctx context.Context, cmd ports.RecordAuditCommand) error {
	var raw []byte
	if cmd.Details != nil {
		var err error
		if raw, err = json.Marshal(cmd.Details); err != nil {
			return jobs.Cancel(err)
		}
	}
	uid := cmd.UserID
	return h.audit.RecordAudit(ctx, ports.AuditEntry{
		EventID:    cmd.EventID,
		UserID:     &uid,
		EventType:  cmd.EventType,
		OccurredAt: cmd.OccurredAt,
		Details:    raw,
	})
}
