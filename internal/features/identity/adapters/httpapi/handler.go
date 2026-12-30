// Package httpapi is the inbound HTTP adapter of the identity feature. It maps
// OpenAPI strict-server requests and responses onto inbound command and query
// ports. It never imports domain, app, or adapters/postgres.
package httpapi

import "example.com/go-backend/internal/features/identity/ports"

// Handler implements the identity operations of api.StrictServerInterface.
type Handler struct {
	cmds    ports.Commands
	queries ports.Queries
}

// New returns a Handler wired to identity inbound command and query ports.
func New(cmds ports.Commands, queries ports.Queries) *Handler {
	return &Handler{cmds: cmds, queries: queries}
}

func deref[T any](p *T) T {
	if p == nil {
		var zero T
		return zero
	}
	return *p
}
