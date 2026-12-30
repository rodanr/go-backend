package domain_test

import (
	"strings"
	"testing"
	"time"

	"example.com/go-backend/internal/features/notes/domain"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/ids"
)

var t0 = time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC)

func TestNewNoteValidatesAndRaisesCreatedEvent(t *testing.T) {
	t.Parallel()

	owner := ids.New()
	n, err := domain.NewNote(ids.New(), owner, "  Groceries  ", "milk", t0)
	if err != nil {
		t.Fatalf("NewNote: %v", err)
	}
	if n.Title() != "Groceries" || n.Body() != "milk" || n.Version() != 1 || n.Archived() {
		t.Fatalf("unexpected note state: title=%q body=%q version=%d", n.Title(), n.Body(), n.Version())
	}
	evs := n.PullEvents()
	if len(evs) != 1 {
		t.Fatalf("events = %d, want 1", len(evs))
	}
	if _, ok := evs[0].(domain.NoteCreated); !ok {
		t.Fatalf("event = %T, want NoteCreated", evs[0])
	}
	if len(n.PullEvents()) != 0 {
		t.Fatal("PullEvents must clear recorded events")
	}
}

func TestNewNoteRejectsInvalidInput(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		title, body string
	}{
		{"blank title", "   ", "body"},
		{"title too long", strings.Repeat("a", domain.MaxTitleLength+1), ""},
		{"control char in title", "hi\nthere", ""},
		{"body too long", "ok", strings.Repeat("b", domain.MaxBodyLength+1)},
		{"NUL in body", "ok", "bad\x00body"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if _, err := domain.NewNote(ids.New(), ids.New(), tt.title, tt.body, t0); !errs.Is(err, domain.CodeInvalid) {
				t.Fatalf("err = %v, want %s", err, domain.CodeInvalid)
			}
		})
	}
}

func TestEditEnforcesOwnerVersionAndArchivedRules(t *testing.T) {
	t.Parallel()

	owner, stranger := ids.New(), ids.New()
	n, _ := domain.NewNote(ids.New(), owner, "Initial", "body", t0)

	if err := n.Edit(stranger, "Hacked", "x", t0.Add(time.Minute), 1); !errs.Is(err, errs.CodeNotFound) {
		t.Fatalf("stranger edit err = %v, want not_found", err)
	}
	if err := n.Edit(owner, "Stale", "x", t0.Add(time.Minute), 99); !errs.Is(err, errs.CodeVersionMismatch) {
		t.Fatalf("stale edit err = %v, want version_mismatch", err)
	}
	if err := n.Edit(owner, "Updated", "new body", t0.Add(time.Minute), 1); err != nil {
		t.Fatalf("valid edit err = %v", err)
	}
	if n.Title() != "Updated" || n.Body() != "new body" {
		t.Fatalf("edit did not update fields: %q / %q", n.Title(), n.Body())
	}

	if err := n.Archive(owner, t0.Add(2*time.Minute)); err != nil {
		t.Fatalf("Archive: %v", err)
	}
	if err := n.Edit(owner, "After archive", "x", t0.Add(3*time.Minute), 1); !errs.Is(err, domain.CodeArchived) {
		t.Fatalf("archived edit err = %v, want %s", err, domain.CodeArchived)
	}
	if err := n.Archive(owner, t0.Add(3*time.Minute)); !errs.Is(err, domain.CodeAlreadyArchived) {
		t.Fatalf("double archive err = %v, want %s", err, domain.CodeAlreadyArchived)
	}
}
