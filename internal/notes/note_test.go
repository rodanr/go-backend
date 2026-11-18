package notes_test

import (
	"strings"
	"testing"
	"time"

	"example.com/go-backend/internal/notes"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/ids"
)

var (
	t0    = time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC)
	t1    = t0.Add(time.Hour)
	owner = ids.New()
	other = ids.New()
)

func newNote(t *testing.T) *notes.Note {
	t.Helper()
	n, err := notes.Create(ids.New(), owner, "Groceries", "milk", t0)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	return n
}

func intp(v int) *int { return &v }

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
		{"title too long", strings.Repeat("a", notes.MaxTitleLength+1), "", "title"},
		{"title at the limit", strings.Repeat("a", notes.MaxTitleLength), "", ""},
		{"body too long", "ok", strings.Repeat("b", notes.MaxBodyLength+1), "body"},
		{"counts runes not bytes", strings.Repeat("é", notes.MaxTitleLength), "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := notes.Create(ids.New(), owner, tt.title, tt.body, t0)
			if tt.wantField == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			e, ok := errs.As(err)
			if !ok || e.Code != notes.CodeInvalid || len(e.Fields) == 0 || e.Fields[0].Field != tt.wantField {
				t.Fatalf("err = %v, want invalid with field %q", err, tt.wantField)
			}
		})
	}
}

func TestCreateRecordsEventAndStartsAtVersionOne(t *testing.T) {
	t.Parallel()
	n := newNote(t)

	if n.State().Version != 1 || !n.State().CreatedAt.Equal(t0) {
		t.Fatalf("state = %+v", n.State())
	}
	evs := n.PullEvents()
	if len(evs) != 1 {
		t.Fatalf("events = %v", evs)
	}
	if created, ok := evs[0].(notes.NoteCreated); !ok || created.OwnerID != owner {
		t.Fatalf("event = %#v", evs[0])
	}
	if len(n.PullEvents()) != 0 {
		t.Fatal("PullEvents must clear the recorded events")
	}
}

func TestEdit(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		prepare  func(n *notes.Note)
		actor    ids.ID
		ifVer    *int
		wantCode string
	}{
		{"owner edits", nil, owner, nil, ""},
		{"owner edits with the current version", nil, owner, intp(1), ""},
		{"stale version is rejected", nil, owner, intp(7), errs.CodeVersionMismatch},
		{"someone else sees not found", nil, other, nil, errs.CodeNotFound},
		{"someone else with a stale version still sees not found", nil, other, intp(7), errs.CodeNotFound},
		{"archived notes are read-only", func(n *notes.Note) { _ = n.Archive(owner, t0) }, owner, nil, notes.CodeArchived},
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
				if s := n.State(); s.Title != "New title" || s.Body != "new body" || !s.UpdatedAt.Equal(t1) {
					t.Fatalf("state = %+v", s)
				}
				return
			}
			if !errs.Is(err, tt.wantCode) {
				t.Fatalf("err = %v, want code %s", err, tt.wantCode)
			}
			if n.State().Title != "Groceries" {
				t.Fatal("a rejected edit must not change the note")
			}
		})
	}
}

func TestEditValidatesLikeCreate(t *testing.T) {
	t.Parallel()
	n := newNote(t)
	if err := n.Edit(owner, "  ", "", t1, nil); !errs.Is(err, notes.CodeInvalid) {
		t.Fatalf("err = %v", err)
	}
}

func TestArchive(t *testing.T) {
	t.Parallel()

	n := newNote(t)
	n.PullEvents() // discard the creation event

	if err := n.Archive(other, t1); !errs.Is(err, errs.CodeNotFound) {
		t.Fatalf("a stranger must see not found, got %v", err)
	}
	if err := n.Archive(owner, t1); err != nil {
		t.Fatal(err)
	}
	v := n.View()
	if !v.Archived || v.ArchivedAt == nil || !v.ArchivedAt.Equal(t1) {
		t.Fatalf("view = %+v", v)
	}
	if evs := n.PullEvents(); len(evs) != 1 {
		t.Fatalf("events = %v", evs)
	} else if _, ok := evs[0].(notes.NoteArchived); !ok {
		t.Fatalf("event = %#v", evs[0])
	}
	if err := n.Archive(owner, t1); !errs.Is(err, notes.CodeAlreadyArchived) {
		t.Fatalf("archiving twice: %v", err)
	}
}

func TestRehydrateDoesNotValidateAndRoundTrips(t *testing.T) {
	t.Parallel()

	// Old rows may predate a rule (an empty title); loading them must not fail.
	s := notes.State{ID: ids.New(), OwnerID: owner, Title: "", Body: "legacy", CreatedAt: t0, UpdatedAt: t0, Version: 3}
	n := notes.Rehydrate(s)

	if got := n.State(); got != s {
		t.Fatalf("round trip changed state: %+v != %+v", got, s)
	}
	if len(n.PullEvents()) != 0 {
		t.Fatal("rehydrating must not record events")
	}
}
