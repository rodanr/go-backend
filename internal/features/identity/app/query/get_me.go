// Package query holds the read-only use cases of the identity feature. Queries
// project directly to read DTOs through narrow outbound read ports and never
// hydrate PasswordHash or import app/command.
package query

import (
	"context"

	"example.com/go-backend/internal/features/identity/ports"
)

// GetMeHandler returns the caller's AccountView without ever loading credentials.
type GetMeHandler struct {
	reader ports.AccountReader
}

// NewGetMeHandler returns a GetMeHandler.
func NewGetMeHandler(reader ports.AccountReader) *GetMeHandler { return &GetMeHandler{reader: reader} }

// Handle implements cqrs.QueryHandler[ports.GetMeQuery, ports.AccountView].
func (h *GetMeHandler) Handle(ctx context.Context, q ports.GetMeQuery) (ports.AccountView, error) {
	return h.reader.GetAccount(ctx, q.UserID)
}
