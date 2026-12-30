// Package httpapi is the inbound HTTP adapter of the notes feature. It maps
// OpenAPI strict-server requests and responses onto app.Application.
// It never imports domain or adapters/postgres.
package httpapi

import "example.com/go-backend/internal/features/notes/app"

// Handler implements the notes operations of api.StrictServerInterface.
type Handler struct {
	app app.Application
}

// New returns a Handler wired to the notes application facade.
func New(application app.Application) *Handler {
	return &Handler{app: application}
}

func deref[T any](p *T) T {
	if p == nil {
		var zero T
		return zero
	}
	return *p
}
