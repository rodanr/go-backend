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
	"example.com/go-backend/internal/platform/mail"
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

// message is an email the service queued.
type message struct{ To, Subject, Text string }

// mailbox reads the emails the service queued. They are real mail.send jobs in
// river_job, written in the same transaction as the token they carry, so the
// tests see exactly what a worker would deliver; nothing is faked.
type mailbox struct {
	t    *testing.T
	pool *pgxpool.Pool
}

func (m *mailbox) all() []message {
	m.t.Helper()
	rows, err := m.pool.Query(context.Background(), `
		SELECT args->'message'->>'to', args->'message'->>'subject', args->'message'->>'text'
		FROM river_job WHERE kind = 'mail.send' ORDER BY id`)
	if err != nil {
		m.t.Fatalf("read queued mail: %v", err)
	}
	defer rows.Close()
	var out []message
	for rows.Next() {
		var msg message
		if err := rows.Scan(&msg.To, &msg.Subject, &msg.Text); err != nil {
			m.t.Fatalf("read queued mail: %v", err)
		}
		out = append(out, msg)
	}
	if err := rows.Err(); err != nil {
		m.t.Fatalf("read queued mail: %v", err)
	}
	return out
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
	jobClient := jobs.NewClient()
	repo := postgres.New(pool, rec, mail.NewQueue(jobClient))
	clk := clock.NewManual(start)
	hasher := &countingHasher{Hasher: password.NewHasher(fastParams(), 4)}
	cfg := service.DefaultConfig()
	cfg.OpenSignup = open
	if _, err := jobs.New(pool, jobClient, jobs.NewRegistry(), jobs.Config{Log: slog.New(slog.DiscardHandler)}); err != nil {
		t.Fatal(err)
	}
	svc := service.NewService(repo, hasher, ratelimit.NewPostgres(pool, clk), jobClient, clk, slog.New(slog.DiscardHandler), cfg)
	return &env{pool: pool, svc: svc, repo: repo, rec: rec, clock: clk, mail: &mailbox{t: t, pool: pool}, hasher: hasher, jobs: jobClient}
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
	return service.NewService(e.repo, e.hasher, ratelimit.NewPostgres(e.pool, e.clock), e.jobs, e.clock, slog.New(slog.DiscardHandler), cfg)
}
