// Package app holds the use cases of the notes module: one file and one Service
// method per use case. It orchestrates (load, call the domain, save) and decides
// nothing about business meaning: rules live in the domain package.
package app

import (
	notespg "example.com/go-backend/internal/notes/postgres"
	"example.com/go-backend/internal/platform/clock"
)

// Service is the notes application service.
type Service struct {
	store *notespg.Store
	clock clock.Clock
}

// NewService returns a Service. The Store is concrete on purpose: tests run
// against real Postgres, so an interface here would only add indirection.
func NewService(store *notespg.Store, clk clock.Clock) *Service {
	return &Service{store: store, clock: clk}
}
