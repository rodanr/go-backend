package domain

import "example.com/go-backend/internal/platform/errs"

// Error codes are stable API: clients may switch on them. Never rename one.
const (
	CodeInvalid         = "notes.invalid"
	CodeArchived        = "notes.archived"
	CodeAlreadyArchived = "notes.already_archived"
)

// Domain errors. The shared errs.ErrNotFound and errs.ErrVersionMismatch are
// used where the meaning is generic.
var (
	// ErrInvalid wraps field problems found while validating input.
	ErrInvalid = errs.New(errs.KindInvalid, CodeInvalid, "the note is not valid")
	// ErrArchived is returned when editing an archived note.
	ErrArchived = errs.New(errs.KindConflict, CodeArchived, "archived notes cannot be edited")
	// ErrAlreadyArchived is returned when archiving an archived note.
	ErrAlreadyArchived = errs.New(errs.KindConflict, CodeAlreadyArchived, "the note is already archived")
)
