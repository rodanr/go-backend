package command_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"example.com/go-backend/internal/features/notes/app/command"
	"example.com/go-backend/internal/features/notes/domain"
	"example.com/go-backend/internal/features/notes/ports"
	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/tx"
	"example.com/go-backend/internal/testutil"
)

type memNoteWriter struct {
	notes map[ids.ID]*domain.Note
}

func newMemNoteWriter() *memNoteWriter { return &memNoteWriter{notes: map[ids.ID]*domain.Note{}} }

func (m *memNoteWriter) Create(_ context.Context, n *domain.Note) error {
	m.notes[n.ID()] = cloneNote(n, n.Version())
	return nil
}

func (m *memNoteWriter) GetForUpdate(_ context.Context, id ids.ID) (*domain.Note, error) {
	n, ok := m.notes[id]
	if !ok {
		return nil, errs.ErrNotFound
	}
	return cloneNote(n, n.Version()), nil
}

func (m *memNoteWriter) Save(_ context.Context, n *domain.Note) (*domain.Note, error) {
	saved := cloneNote(n, n.Version()+1)
	m.notes[n.ID()] = saved
	return cloneNote(saved, saved.Version()), nil
}

func cloneNote(n *domain.Note, version int) *domain.Note {
	return domain.RehydrateNote(domain.NoteSnapshot{
		ID: n.ID(), OwnerID: n.OwnerID(), Title: n.Title(), Body: n.Body(),
		ArchivedAt: n.ArchivedAt(), CreatedAt: n.CreatedAt(), UpdatedAt: n.UpdatedAt(),
		Version: version,
	})
}

func TestCreateUpdateArchiveCommandsWithoutDocker(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	clk := clock.NewManual(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC))
	store := newMemNoteWriter()
	rec := &testutil.EventRecorder{}
	owner := ids.New()

	create := command.NewCreateHandler(store, tx.Noop{}, rec, clk)
	update := command.NewUpdateHandler(store, tx.Noop{}, rec, clk)
	archive := command.NewArchiveHandler(store, tx.Noop{}, rec, clk)

	created, err := create.Handle(ctx, ports.CreateNoteCommand{OwnerID: owner, Title: "First", Body: "hello"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if created.Version != 1 || created.Title != "First" {
		t.Fatalf("created = %+v", created)
	}

	clk.Advance(time.Minute)
	updated, err := update.Handle(ctx, ports.UpdateNoteCommand{
		ActorID: owner, NoteID: created.ID, Title: "Edited", Body: "world", IfVersion: 1,
	})
	if err != nil || updated.Version != 2 || updated.Title != "Edited" {
		t.Fatalf("Update = (%+v, %v)", updated, err)
	}

	if err := archive.Handle(ctx, ports.ArchiveNoteCommand{ActorID: owner, NoteID: created.ID}); err != nil {
		t.Fatalf("Archive: %v", err)
	}
	if types := rec.Types(); len(types) != 2 || types[0] != "notes.note_created" || types[1] != "notes.note_archived" {
		t.Fatalf("events = %v", types)
	}

	// Publish failure propagates out of the command.
	rec.FailWith(errors.New("outbox down"))
	if _, err := create.Handle(ctx, ports.CreateNoteCommand{OwnerID: owner, Title: "Fail"}); err == nil {
		t.Fatal("expected publish error")
	}
}

type fakeDeleter struct {
	remaining int
	calls     int
}

func (f *fakeDeleter) DeleteByOwner(_ context.Context, _ ids.ID, limit int) (int, error) {
	f.calls++
	n := min(f.remaining, limit)
	f.remaining -= n
	return n, nil
}

func TestEraseOwnerLoopsUntilExhausted(t *testing.T) {
	t.Parallel()

	d := &fakeDeleter{remaining: 1200}
	h := command.NewEraseOwnerHandler(d)
	if err := h.Handle(context.Background(), ports.EraseOwnerNotesCommand{OwnerID: ids.New()}); err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if d.remaining != 0 || d.calls != 3 {
		t.Fatalf("remaining=%d calls=%d, want 0 and 3", d.remaining, d.calls)
	}
}

func TestEventsCarryNoUserContent(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	clk := clock.NewManual(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC))
	store := newMemNoteWriter()
	rec := &testutil.EventRecorder{}
	owner := ids.New()

	create := command.NewCreateHandler(store, tx.Noop{}, rec, clk)
	archive := command.NewArchiveHandler(store, tx.Noop{}, rec, clk)

	n, err := create.Handle(ctx, ports.CreateNoteCommand{OwnerID: owner, Title: "secret-title-xyz", Body: "secret-body-xyz"})
	if err != nil {
		t.Fatal(err)
	}
	if err := archive.Handle(ctx, ports.ArchiveNoteCommand{ActorID: owner, NoteID: n.ID}); err != nil {
		t.Fatal(err)
	}
	for _, payload := range rec.Payloads() {
		if strings.Contains(payload, "secret-title-xyz") || strings.Contains(payload, "secret-body-xyz") {
			t.Fatalf("event payload leaked user content: %s", payload)
		}
	}
}
