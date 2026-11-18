// Package ids creates and parses identifiers.
//
// Identifiers are UUIDv7: time-ordered, so they index well and sort roughly by
// creation time. They are generated in Go, not by the database, because an
// aggregate (and the events it records) needs its identity before it is stored.
package ids

import "uuid"

// ID is the identifier type used by every aggregate. It is the standard
// library UUID, which pgx and sqlc handle natively as a 16-byte array.
type ID = uuid.UUID

// New returns a new time-ordered identifier.
func New() ID { return uuid.NewV7() }

// Parse parses the canonical textual form of an identifier.
func Parse(s string) (ID, error) { return uuid.Parse(s) }

// Nil is the zero identifier; it never identifies a real record.
func Nil() ID { return uuid.Nil() }
