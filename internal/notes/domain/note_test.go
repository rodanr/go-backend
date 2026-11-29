package domain_test

import (
	"strings"
	"testing"
	"time"

	"example.com/go-backend/internal/notes/domain"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/ids"
)

var (
	t0    = time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC)
	t1    = t0.Add(time.Hour)
	owner = ids.New()
	other = ids.New()
)

func newNote(t *testing.T) *domain.Note {
	t.Helper()
	n, err := domain.NewNote(ids.New(), owner, "Groceries", "milk", t0)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	return n
}

func TestCreateValidates(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		title     string
		body      string
		wantField string
	}{
		{"valid", "Groceries", "milk", ""},
		{"title is trimmed", "  Groceries  ", "", ""},
		{"empty title", "   ", "x", "title"},
		{"title too long", strings.Repeat("a", domain.MaxTitleLength+1), "", "title"},
		{"title at the limit", strings.Repeat("a", domain.MaxTitleLength), "", ""},
		{"body too long", "ok", strings.Repeat("b", domain.MaxBodyLength+1), "body"},
		{"counts runes not bytes", strings.Repeat("é", domain.MaxTitleLength), "", ""},
		// Postgres cannot store NUL: it must be refused here, not become a 500.
		{"NUL in the title", "a\x00b", "", "title"},
		{"NUL in the body", "ok", "a\x00b", "body"},
		{"other control characters in the body", "ok", "bell\x07", "body"},
		{"line breaks and tabs in the body are fine", "ok", "line one\r\n\tline two", ""},
		{"a line break in the title", "two\nlines", "", "title"},
		{"invalid UTF-8 in the body", "ok", "bad \xff bytes", "body"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := domain.NewNote(ids.New(), owner, tt.title, tt.body, t0)
			if tt.wantField == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			e, ok := errs.As(err)
			if !ok || e.Code != domain.CodeInvalid || len(e.Fields) == 0 || e.Fields[0].Field != tt.wantField {
				t.Fatalf("err = %v, want invalid with field %q", err, tt.wantField)
			}
		})
	}
}

func TestNewStartsAtVersionOne(t *testing.T) {
	t.Parallel()
	n := newNote(t)

	if n.Version != 1 || !n.CreatedAt.Equal(t0) || !n.UpdatedAt.Equal(t0) || n.Archived() {
		t.Fatalf("note = %+v", n)
	}
}

func TestEdit(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		prepare  func(n *domain.Note)
		actor    ids.ID
		ifVer    int
		wantCode string
	}{
		{"owner edits", nil, owner, 1, ""},
		{"owner edits with the current version", nil, owner, 1, ""},
		{"stale version is rejected", nil, owner, 7, errs.CodeVersionMismatch},
		{"a missing version (0) never matches", nil, owner, 0, errs.CodeVersionMismatch},
		{"someone else sees not found", nil, other, 1, errs.CodeNotFound},
		{"someone else with a stale version still sees not found", nil, other, 7, errs.CodeNotFound},
		{"archived notes are read-only", func(n *domain.Note) { _ = n.Archive(owner, t0) }, owner, 1, domain.CodeArchived},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			n := newNote(t)
			if tt.prepare != nil {
				tt.prepare(n)
			}
			err := n.Edit(tt.actor, "New title", "new body", t1, tt.ifVer)

			if tt.wantCode == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if n.Title != "New title" || n.Body != "new body" || !n.UpdatedAt.Equal(t1) {
					t.Fatalf("note = %+v", n)
				}
				return
			}
			if !errs.Is(err, tt.wantCode) {
				t.Fatalf("err = %v, want code %s", err, tt.wantCode)
			}
			if n.Title != "Groceries" {
				t.Fatal("a rejected edit must not change the note")
			}
		})
	}
}

func TestEditValidatesLikeCreate(t *testing.T) {
	t.Parallel()
	n := newNote(t)
	if err := n.Edit(owner, "  ", "", t1, 1); !errs.Is(err, domain.CodeInvalid) {
		t.Fatalf("err = %v", err)
	}
}

func TestArchive(t *testing.T) {
	t.Parallel()

	n := newNote(t)

	if err := n.Archive(other, t1); !errs.Is(err, errs.CodeNotFound) {
		t.Fatalf("a stranger must see not found, got %v", err)
	}
	if err := n.Archive(owner, t1); err != nil {
		t.Fatal(err)
	}
	if !n.Archived() || n.ArchivedAt == nil || !n.ArchivedAt.Equal(t1) || !n.UpdatedAt.Equal(t1) {
		t.Fatalf("note = %+v", n)
	}
	if err := n.Archive(owner, t1); !errs.Is(err, domain.CodeAlreadyArchived) {
		t.Fatalf("archiving twice: %v", err)
	}
}
