package command_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"example.com/go-backend/internal/features/identity/app/command"
	"example.com/go-backend/internal/features/identity/domain"
	"example.com/go-backend/internal/features/identity/ports"
	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/ratelimit"
	"example.com/go-backend/internal/platform/tx"
	"example.com/go-backend/internal/testutil"
)

type memUsers struct {
	byID    map[ids.ID]*domain.User
	byEmail map[domain.Email]ids.ID
}

func newMemUsers() *memUsers {
	return &memUsers{byID: map[ids.ID]*domain.User{}, byEmail: map[domain.Email]ids.ID{}}
}

func (m *memUsers) Create(_ context.Context, u *domain.User) error {
	if _, exists := m.byEmail[u.Email()]; exists {
		return domain.ErrEmailTaken
	}
	c := cloneUser(u, u.Version())
	m.byID[u.ID()] = c
	m.byEmail[u.Email()] = u.ID()
	return nil
}

func (m *memUsers) GetByIDForUpdate(_ context.Context, id ids.ID) (*domain.User, error) {
	u, ok := m.byID[id]
	if !ok {
		return nil, errs.ErrNotFound
	}
	return cloneUser(u, u.Version()), nil
}

func (m *memUsers) FindByID(ctx context.Context, id ids.ID) (*domain.User, error) {
	return m.GetByIDForUpdate(ctx, id)
}

func (m *memUsers) FindByEmail(_ context.Context, email domain.Email) (*domain.User, error) {
	id, ok := m.byEmail[email]
	if !ok {
		return nil, errs.ErrNotFound
	}
	return cloneUser(m.byID[id], m.byID[id].Version()), nil
}

func (m *memUsers) Save(_ context.Context, u *domain.User) (*domain.User, error) {
	saved := cloneUser(u, u.Version()+1)
	m.byID[u.ID()] = saved
	return cloneUser(saved, saved.Version()), nil
}

func cloneUser(u *domain.User, version int) *domain.User {
	return domain.RehydrateUser(domain.UserSnapshot{
		ID: u.ID(), Email: u.Email(), PasswordHash: u.PasswordHash(),
		EmailVerifiedAt: u.EmailVerifiedAt(), FailedLogins: u.FailedLogins(),
		LockedUntil: u.LockedUntil(), DeletedAt: u.DeletedAt(),
		CreatedAt: u.CreatedAt(), UpdatedAt: u.UpdatedAt(), Version: version,
	})
}

type fakeHasher struct {
	dummyCalls int
}

func (f *fakeHasher) Hash(_ context.Context, plain string) (string, error) { return "h:" + plain, nil }

func (f *fakeHasher) Verify(_ context.Context, plain, encoded string) (bool, bool, error) {
	return encoded == "h:"+plain, false, nil
}
func (f *fakeHasher) DummyVerify(_ context.Context, _ string) { f.dummyCalls++ }

type memSessions struct{ started int }

func (m *memSessions) StartSession(context.Context, ids.ID, ids.ID, ports.Tokens, time.Time) error {
	m.started++
	return nil
}

func (m *memSessions) RotateRefresh(context.Context, []byte, ports.Tokens, time.Time, time.Time) (ports.RotateResult, error) {
	return ports.RotateResult{Outcome: ports.Invalid}, nil
}

func (m *memSessions) RevokeSession(context.Context, ids.ID, time.Time) error { return nil }

func (m *memSessions) RevokeAllSessions(context.Context, ids.ID, time.Time) error { return nil }

func (m *memSessions) RevokeUserSession(context.Context, ids.ID, ids.ID, time.Time) error { return nil }

func TestLoginAndAdminCreateUserWithoutDocker(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	clk := clock.NewManual(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC))
	users := newMemUsers()
	sessions := &memSessions{}
	hasher := &fakeHasher{}
	rec := &testutil.EventRecorder{}
	limits := ratelimit.NewMemory(clk)
	cfg := ports.DefaultConfig()

	createAdmin := command.NewAdminCreateUserHandler(users, hasher, tx.Noop{}, rec, clk)
	login := command.NewLoginHandler(users, sessions, hasher, limits, tx.Noop{}, rec, clk, cfg)

	if _, err := createAdmin.Handle(ctx, ports.AdminCreateUserCommand{Email: "alice@example.com", Password: "correct horse battery staple"}); err != nil {
		t.Fatalf("AdminCreateUser: %v", err)
	}

	// Unknown user burns DummyVerify and returns ErrInvalidCredentials.
	if _, err := login.Handle(ctx, ports.LoginCommand{Email: "nobody@example.com", Password: "wrong"}); !errs.Is(err, domain.CodeInvalidCredentials) {
		t.Fatalf("unknown login err = %v", err)
	}
	if hasher.dummyCalls != 1 {
		t.Fatalf("dummyCalls = %d, want 1", hasher.dummyCalls)
	}

	// Valid login succeeds and emits LoginSucceeded without personal data.
	toks, err := login.Handle(ctx, ports.LoginCommand{Email: "alice@example.com", Password: "correct horse battery staple"})
	if err != nil || toks.AccessToken == "" || sessions.started != 1 {
		t.Fatalf("login = (%+v, %v), started=%d", toks, err, sessions.started)
	}
	for _, payload := range rec.Payloads() {
		if strings.Contains(payload, "alice@example.com") {
			t.Fatalf("event payload leaked email: %s", payload)
		}
	}
}
