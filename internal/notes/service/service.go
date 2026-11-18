// Package service holds the notes use cases: it orchestrates the entity and the
// notes.Repository and decides nothing about business meaning (that belongs to
// the entity). It never imports net/http, SQL or generated code.
package service

import (
	"example.com/go-backend/internal/notes"
	"example.com/go-backend/internal/platform/clock"
)

// Service holds the notes use cases.
type Service struct {
	repo  notes.Repository
	clock clock.Clock
}

// New returns a Service.
func New(repo notes.Repository, clk clock.Clock) *Service {
	return &Service{repo: repo, clock: clk}
}
