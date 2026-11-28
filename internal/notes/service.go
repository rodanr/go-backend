// Package notes is the notes feature: the Note entity and its rules (note.go),
// the error codes, the Repository interface the use cases need from storage,
// and the Service with one file per use case. Business code lives here and does
// no I/O of its own: it imports no net/http, SQL or generated code, and an
// entity file imports only the standard library, platform/errs, platform/ids and
// notes/events. Plumbing is in notes/postgres (storage) and notes/httpapi (HTTP).
package notes

import (
	"example.com/go-backend/internal/platform/clock"
)

// Service holds the notes use cases.
type Service struct {
	repo  Repository
	clock clock.Clock
}

// NewService returns a Service.
func NewService(repo Repository, clk clock.Clock) *Service {
	return &Service{repo: repo, clock: clk}
}
