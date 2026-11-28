// Package service holds the notes use cases: it orchestrates the entity and the
// domain.Repository and decides nothing about business meaning (that belongs to
// the entity in notes/domain). It never imports net/http, SQL or generated code.
package service

import (
	"example.com/go-backend/internal/notes/domain"
	"example.com/go-backend/internal/platform/clock"
)

// Service holds the notes use cases.
type Service struct {
	repo  domain.Repository
	clock clock.Clock
}

// NewService returns a Service.
func NewService(repo domain.Repository, clk clock.Clock) *Service {
	return &Service{repo: repo, clock: clk}
}
