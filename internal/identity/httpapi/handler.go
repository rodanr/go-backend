// Package httpapi is the HTTP layer of the identity feature: it implements the
// generated strict-server methods by mapping requests to use-case inputs and
// results to responses. No rules, no SQL; failures are returned and
// platform/httpx turns them into problem responses.
package httpapi

import (
	"example.com/go-backend/internal/identity/service"
)

// Handler implements the identity operations of api.StrictServerInterface.
type Handler struct {
	svc *service.Service
}

// New returns a Handler.
func New(svc *service.Service) *Handler { return &Handler{svc: svc} }

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}
