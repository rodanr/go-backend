package service_test

import (
	"context"
	"log/slog"
	"regexp"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/go-backend/internal/identity/postgres"
	"example.com/go-backend/internal/identity/service"
	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/jobs"
	"example.com/go-backend/internal/platform/password"
	"example.com/go-backend/internal/platform/ratelimit"
	"example.com/go-backend/internal/testutil"
)

const goodPassword = "correct horse battery staple"

var start = time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC)

// fastParams keep tests quick; production uses password.Default().
func fastParams() password.Params {
	return password.Params{MemoryKiB: 64, Time: 1, Threads: 1, KeyLen: 32, SaltLen: 16}
}

// countingHasher wraps the real hasher and counts calls, so tests can prove the
// unknown-account path does the same hashing work as the real one.
type countingHasher struct {
	*password.Hasher
	mu                        sync.Mutex
	hashes, verifies, dummies int
}

func (c *countingHasher) Hash(ctx context.Context, p string) (string, error) {
	c.mu.Lock()
	c.hashes++
	c.mu.Unlock()
	return c.Hasher.Hash(ctx, p)
}

func (c *countingHasher) Verify(ctx context.Context, p, enc string) (bool, bool, error) {
	c.mu.Lock()
	c.verifies++
	c.mu.Unlock()
	return c.Hasher.Verify(ctx, p, enc)
}

func (c *countingHasher) DummyVerify(ctx context.Context, p string) {
	c.mu.Lock()
	c.dummies++
	c.mu.Unlock()
	c.Hasher.DummyVerify(ctx, p)
}

// mailbox is a fake Mailer: email is a third-party boundary.
type mailbox struct {
	mu   sync.Mutex
	sent []service.Message
	fail error
}

func (m *mailbox) Send(_ context.Context, msg service.Message) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail != nil {
		return m.fail
	}
	m.sent = append(m.sent, msg)
	return nil
}

func (m *mailbox) all() []service.Message {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]service.Message(nil), m.sent...)
}

var tokenInText = regexp.MustCompile(`et_[A-Za-z0-9_-]{43}`)

// lastToken extracts the email token from the most recent message to addr.
func (m *mailbox) lastToken(t *testing.T, addr string) string {
	t.Helper()
	all := m.all()
	for i := len(all) - 1; i >= 0; i-- {
		if all[i].To == addr {
			if tok := tokenInText.FindString(all[i].Text); tok != "" {
				return tok
			}
		}
	}
	t.Fatalf("no email with a token was sent to %s: %+v", addr, all)
	return ""
}

type env struct {
	pool   *pgxpool.Pool
	svc    *service.Service
	repo   *postgres.Repository
	rec    *testutil.EventRecorder
	clock  *clock.Manual
	mail   *mailbox
	hasher *countingHasher
	jobs   *jobs.Client
}

func newEnv(t *testing.T, open bool) *env {
	t.Helper()
	pool := testutil.NewDB(t)
	rec := &testutil.EventRecorder{}
	repo := postgres.New(pool, rec)
	clk := clock.NewManual(start)
	mail := &mailbox{}
	hasher := &countingHasher{Hasher: password.NewHasher(fastParams(), 4)}
	cfg := service.DefaultConfig()
	cfg.OpenSignup = open
	jobClient := jobs.NewClient()
	if _, err := jobs.New(pool, jobClient, jobs.NewRegistry(), jobs.Config{Log: slog.New(slog.DiscardHandler)}); err != nil {
		t.Fatal(err)
	}
	svc := service.NewService(repo, hasher, mail, ratelimit.NewPostgres(pool, clk), jobClient, clk, slog.New(slog.DiscardHandler), cfg)
	return &env{pool: pool, svc: svc, repo: repo, rec: rec, clock: clk, mail: mail, hasher: hasher, jobs: jobClient}
}

// register creates a verified, ready-to-use account through the admin path.
func (e *env) register(t *testing.T, email string) {
	t.Helper()
	if _, err := e.svc.CreateUser(context.Background(), email, goodPassword); err != nil {
		t.Fatalf("CreateUser(%s): %v", email, err)
	}
}

func (e *env) login(t *testing.T, email, pw string) (service.Session, error) {
	t.Helper()
	return e.svc.Login(context.Background(), service.LoginInput{Email: email, Password: pw})
}

func mustLogin(t *testing.T, e *env, email string) service.Session {
	t.Helper()
	s, err := e.login(t, email, goodPassword)
	if err != nil {
		t.Fatalf("login %s: %v", email, err)
	}
	return s
}

func (e *env) authenticated(sess service.Session) bool {
	_, err := e.svc.Authenticate(context.Background(), sess.AccessToken)
	return err == nil
}

// verify confirms an address with the signup password, as the client would.
func (e *env) verify(t *testing.T, token, pw string) error {
	t.Helper()
	return e.svc.VerifyEmail(context.Background(), service.VerifyEmailInput{Token: token, Password: pw})
}

// requestReset accepts a reset request and runs the job it enqueued, standing in
// for the worker (the end-to-end tests run the real worker).
func (e *env) requestReset(t *testing.T, email string) {
	t.Helper()
	ctx := context.Background()
	if err := e.svc.RequestPasswordReset(ctx, email); err != nil {
		t.Fatalf("request reset for %s: %v", email, err)
	}
	if err := e.svc.HandlePasswordReset(ctx, email); err != nil {
		t.Fatalf("handle reset for %s: %v", email, err)
	}
}

func code(err error) string {
	if e, ok := errs.As(err); ok {
		return e.Code
	}
	if err == nil {
		return "<nil>"
	}
	return "<non-domain error: " + err.Error() + ">"
}

// ------------------------------------------------------------------ signup

// serviceWith builds a second Service over the same database and collaborators
// with a changed configuration (a deployment whose signup mode changed, say).
func (e *env) serviceWith(mod func(*service.Config)) *service.Service {
	cfg := service.DefaultConfig()
	mod(&cfg)
	return service.NewService(e.repo, e.hasher, e.mail, ratelimit.NewPostgres(e.pool, e.clock), e.jobs, e.clock, slog.New(slog.DiscardHandler), cfg)
}
