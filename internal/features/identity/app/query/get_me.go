// Package query holds the read-only use cases of the identity feature. Each
// file colocates its query struct, read DTO, narrow read-model interface, and
// handler implementation without hydrating PasswordHash or importing app/command.
package query

import (
	"context"
	"time"

	"example.com/go-backend/internal/platform/cqrs"
	"example.com/go-backend/internal/platform/ids"
)

// AccountView is the read model of a user (never carries PasswordHash).
type AccountView struct {
	ID            ids.ID
	Email         string
	EmailVerified bool
	CreatedAt     time.Time
}

// GetMe fetches the caller's AccountView.
type GetMe struct {
	UserID ids.ID
}

// GetMeHandler is the decorated handler contract for GetMe.
type GetMeHandler = cqrs.QueryHandler[GetMe, AccountView]

// AccountReader reads AccountView directly without loading PasswordHash.
type AccountReader interface {
	GetAccount(ctx context.Context, userID ids.ID) (AccountView, error)
}

type getMeHandler struct {
	reader AccountReader
}

// NewGetMeHandler returns a GetMeHandler.
func NewGetMeHandler(reader AccountReader) GetMeHandler { return &getMeHandler{reader: reader} }

func (h *getMeHandler) Handle(ctx context.Context, q GetMe) (AccountView, error) {
	return h.reader.GetAccount(ctx, q.UserID)
}
