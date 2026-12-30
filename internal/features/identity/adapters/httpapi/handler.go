// Package httpapi is the inbound HTTP adapter of the identity feature. It maps
// OpenAPI strict-server requests and responses onto app.Application.
// It never imports domain or adapters/postgres.
package httpapi

import "example.com/go-backend/internal/features/identity/app"

// Handler implements the identity operations of api.StrictServerInterface.
type Handler struct {
	app app.Application
}

// New returns a Handler wired to the identity application facade.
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
