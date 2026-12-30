package command_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"regexp"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	identitypg "example.com/go-backend/internal/features/identity/adapters/postgres"
	"example.com/go-backend/internal/features/identity/app/command"
	"example.com/go-backend/internal/features/identity/app/query"
	"example.com/go-backend/internal/features/identity/ports"
	pg "example.com/go-backend/internal/infra/postgres"
	pgratelimit "example.com/go-backend/internal/infra/postgres/ratelimit"
	"example.com/go-backend/internal/infra/river"
	"example.com/go-backend/internal/platform/authctx"
	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/jobs"
	"example.com/go-backend/internal/platform/mail"
	"example.com/go-backend/internal/platform/password"
	"example.com/go-backend/internal/testutil"
)

const goodPassword = "correct horse battery staple"

var start = time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC)

func fastParams() password.Params {
	return password.Params{MemoryKiB: 64, Time: 1, Threads: 1, KeyLen: 32, SaltLen: 16}
}

type countingHasher struct {
	*password.Hasher
	mu                sync.Mutex
	verifies, dummies int
	hashes            int
}

func (c *countingHasher) Hash(ctx context.Context, plain string) (string, error) {
	c.mu.Lock()
	c.hashes++
	c.mu.Unlock()
	return c.Hasher.Hash(ctx, plain)
}

func (c *countingHasher) Verify(ctx context.Context, plain, encoded string) (bool, bool, error) {
	c.mu.Lock()
	c.verifies++
	c.mu.Unlock()
	return c.Hasher.Verify(ctx, plain, encoded)
}

func (c *countingHasher) DummyVerify(ctx context.Context, plain string) {
	c.mu.Lock()
	c.dummies++
	c.mu.Unlock()
	c.Hasher.DummyVerify(ctx, plain)
}

type mailbox struct {
	t    *testing.T
	pool *pgxpool.Pool
}

func (m *mailbox) all() []mail.Message {
	m.t.Helper()
	rows, err := m.pool.Query(context.Background(), `SELECT args FROM river_job WHERE kind = 'mail.send' ORDER BY id`)
	if err != nil {
		m.t.Fatal(err)
	}
	defer rows.Close()
	var out []mail.Message
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			m.t.Fatal(err)
		}
		var args mail.SendArgs
		if err := json.Unmarshal(raw, &args); err != nil {
			m.t.Fatal(err)
		}
		out = append(out, args.Message)
	}
	return out
}

var tokenInText = regexp.MustCompile(`et_[A-Za-z0-9_-]+`)

func (m *mailbox) lastToken(t *testing.T, addr string) string {
	t.Helper()
	return m.lastTokenFor(addr)
}

func (m *mailbox) lastTokenFor(addr string) string {
	m.t.Helper()
	all := m.all()
	for i := len(all) - 1; i >= 0; i-- {
		if all[i].To == addr {
			if tok := tokenInText.FindString(all[i].Text); tok != "" {
				return tok
			}
		}
	}
	m.t.Fatalf("no email with a token was sent to %s: %+v", addr, all)
	return ""
}

// testFacade delegates to the new CQRS command & query handlers so the full
// identity security test suite exercises the exact production handlers.
type testFacade struct {
	cmds    ports.Commands
	queries ports.Queries
}

func newTestFacade(pool *pgxpool.Pool, repo *identitypg.Repository, hasher ports.PasswordHasher, rec *testutil.EventRecorder, jobClient jobs.Enqueuer, clk clock.Clock, cfg ports.Config) *testFacade {
	txMgr := pg.NewTxManager(pool)
	limits := pgratelimit.New(pool, clk)
	mq := mail.NewQueue(jobClient)
	log := slog.New(slog.DiscardHandler)
	return &testFacade{
		cmds: ports.Commands{
			Signup:               command.NewSignupHandler(repo, repo, repo, hasher, limits, txMgr, rec, mq, clk, log, cfg),
			VerifyEmail:          command.NewVerifyEmailHandler(repo, repo, hasher, txMgr, rec, clk),
			Login:                command.NewLoginHandler(repo, repo, hasher, limits, txMgr, rec, clk, cfg),
			Refresh:              command.NewRefreshHandler(repo, clk, log, cfg),
			Logout:               command.NewLogoutHandler(repo, clk),
			LogoutAll:            command.NewLogoutAllHandler(repo, clk),
			RevokeSession:        command.NewRevokeSessionHandler(repo, clk),
			ChangePassword:       command.NewChangePasswordHandler(repo, repo, hasher, txMgr, rec, clk),
			RequestPasswordReset: command.NewRequestPasswordResetHandler(limits, jobClient),
			HandlePasswordReset:  command.NewHandlePasswordResetHandler(repo, repo, txMgr, mq, clk, cfg),
			ConfirmPasswordReset: command.NewConfirmPasswordResetHandler(repo, repo, repo, hasher, txMgr, rec, clk),
			DeleteAccount:        command.NewDeleteAccountHandler(repo, repo, repo, hasher, txMgr, rec, clk),
			AdminCreateInvite:    command.NewAdminCreateInviteHandler(repo, clk, cfg),
			AdminCreateUser:      command.NewAdminCreateUserHandler(repo, hasher, txMgr, rec, clk),
			AdminRevokeSessions:  command.NewAdminRevokeSessionsHandler(repo, repo, clk),
			AdminDeleteAccount:   command.NewAdminDeleteAccountHandler(repo, repo, repo, txMgr, rec, clk),
			Cleanup:              command.NewCleanupHandler(repo, clk, log),
			RecordAudit:          command.NewRecordAuditHandler(repo),
		},
		queries: ports.Queries{
			GetMe:        query.NewGetMeHandler(repo),
			ListSessions: query.NewListSessionsHandler(repo, clk, cfg.MaxSessionAge),
			Authenticate: query.NewAuthenticateHandler(repo, clk, cfg.MaxSessionAge),
		},
	}
}

func (f *testFacade) Signup(ctx context.Context, in ports.SignupCommand) error {
	return f.cmds.Signup.Handle(ctx, in)
}

func (f *testFacade) VerifyEmail(ctx context.Context, in ports.VerifyEmailCommand) error {
	return f.cmds.VerifyEmail.Handle(ctx, in)
}

func (f *testFacade) Login(ctx context.Context, in ports.LoginCommand) (ports.SessionTokens, error) {
	return f.cmds.Login.Handle(ctx, in)
}

func (f *testFacade) Refresh(ctx context.Context, tok string) (ports.SessionTokens, error) {
	return f.cmds.Refresh.Handle(ctx, ports.RefreshSessionCommand{RefreshToken: tok})
}

func (f *testFacade) Logout(ctx context.Context, sid ids.ID) error {
	return f.cmds.Logout.Handle(ctx, ports.LogoutCommand{SessionID: sid})
}

func (f *testFacade) LogoutAll(ctx context.Context, uid ids.ID) error {
	return f.cmds.LogoutAll.Handle(ctx, ports.LogoutAllCommand{UserID: uid})
}

func (f *testFacade) EndSession(ctx context.Context, uid, sid ids.ID) error {
	return f.cmds.RevokeSession.Handle(ctx, ports.RevokeSessionCommand{UserID: uid, SessionID: sid})
}

func (f *testFacade) ChangePassword(ctx context.Context, uid ids.ID, in ports.ChangePasswordCommand) error {
	in.UserID = uid
	return f.cmds.ChangePassword.Handle(ctx, in)
}

func (f *testFacade) RequestPasswordReset(ctx context.Context, email string) error {
	return f.cmds.RequestPasswordReset.Handle(ctx, ports.RequestPasswordResetCommand{Email: email})
}

func (f *testFacade) HandlePasswordReset(ctx context.Context, email string) error {
	return f.cmds.HandlePasswordReset.Handle(ctx, ports.HandlePasswordResetCommand{Email: email})
}

func (f *testFacade) ConfirmPasswordReset(ctx context.Context, in ports.ConfirmPasswordResetCommand) error {
	return f.cmds.ConfirmPasswordReset.Handle(ctx, in)
}

func (f *testFacade) DeleteAccount(ctx context.Context, uid ids.ID, in ports.DeleteAccountCommand) error {
	in.UserID = uid
	return f.cmds.DeleteAccount.Handle(ctx, in)
}

func (f *testFacade) DeleteAccountOf(ctx context.Context, email string) error {
	return f.cmds.AdminDeleteAccount.Handle(ctx, ports.AdminDeleteAccountCommand{Email: email})
}

func (f *testFacade) CreateInvite(ctx context.Context, email string) (string, time.Time, error) {
	r, err := f.cmds.AdminCreateInvite.Handle(ctx, ports.AdminCreateInviteCommand{Email: email})
	return r.Code, r.Expires, err
}

func (f *testFacade) CreateUser(ctx context.Context, email, pw string) (ids.ID, error) {
	return f.cmds.AdminCreateUser.Handle(ctx, ports.AdminCreateUserCommand{Email: email, Password: pw})
}

func (f *testFacade) RevokeSessionsOf(ctx context.Context, email string) error {
	return f.cmds.AdminRevokeSessions.Handle(ctx, ports.AdminRevokeSessionsCommand{Email: email})
}

func (f *testFacade) Me(ctx context.Context, uid ids.ID) (ports.AccountView, error) {
	return f.queries.GetMe.Handle(ctx, ports.GetMeQuery{UserID: uid})
}

func (f *testFacade) Sessions(ctx context.Context, uid, cur ids.ID) ([]ports.SessionView, error) {
	return f.queries.ListSessions.Handle(ctx, ports.ListSessionsQuery{UserID: uid, CurrentSessionID: cur})
}

func (f *testFacade) Authenticate(ctx context.Context, tok string) (authctx.Principal, error) {
	return f.queries.Authenticate.Handle(ctx, ports.AuthenticateQuery{AccessToken: tok})
}

type env struct {
	pool   *pgxpool.Pool
	svc    *testFacade
	repo   *identitypg.Repository
	rec    *testutil.EventRecorder
	clock  *clock.Manual
	mail   *mailbox
	hasher *countingHasher
	jobs   *river.Client
}

func newEnv(t *testing.T, open bool) *env {
	t.Helper()
	pool := testutil.NewDB(t)
	rec := &testutil.EventRecorder{}
	jobClient := river.NewClient()
	repo := identitypg.New(pool)
	clk := clock.NewManual(start)
	hasher := &countingHasher{Hasher: password.NewHasher(fastParams(), 4)}
	cfg := ports.DefaultConfig()
	cfg.OpenSignup = open
	if _, err := river.New(pool, jobClient, jobs.NewRegistry(), river.Config{Log: slog.New(slog.DiscardHandler)}); err != nil {
		t.Fatal(err)
	}
	svc := newTestFacade(pool, repo, hasher, rec, jobClient, clk, cfg)
	return &env{pool: pool, svc: svc, repo: repo, rec: rec, clock: clk, mail: &mailbox{t: t, pool: pool}, hasher: hasher, jobs: jobClient}
}

func (e *env) register(t *testing.T, email string) {
	t.Helper()
	if _, err := e.svc.CreateUser(context.Background(), email, goodPassword); err != nil {
		t.Fatalf("CreateUser(%s): %v", email, err)
	}
}

func (e *env) login(t *testing.T, email, pw string) (ports.SessionTokens, error) {
	t.Helper()
	return e.svc.Login(context.Background(), ports.LoginCommand{Email: email, Password: pw})
}

func (e *env) requestReset(t *testing.T, addr string) {
	t.Helper()
	ctx := context.Background()
	if err := e.svc.RequestPasswordReset(ctx, addr); err != nil {
		t.Fatalf("RequestPasswordReset(%s): %v", addr, err)
	}
	if err := e.svc.HandlePasswordReset(ctx, addr); err != nil {
		t.Fatalf("HandlePasswordReset(%s): %v", addr, err)
	}
}

func (e *env) authenticated(s ports.SessionTokens) bool {
	_, err := e.svc.Authenticate(context.Background(), s.AccessToken)
	return err == nil
}

func (e *env) verify(t *testing.T, tok, pw string) error {
	t.Helper()
	return e.svc.VerifyEmail(context.Background(), ports.VerifyEmailCommand{Token: tok, Password: pw})
}

func mustLogin(t *testing.T, e *env, email string) ports.SessionTokens {
	t.Helper()
	s, err := e.login(t, email, goodPassword)
	if err != nil {
		t.Fatalf("login %s: %v", email, err)
	}
	return s
}

func code(err error) string {
	if err == nil {
		return ""
	}
	if appErr, ok := errors.AsType[*errs.Error](err); ok {
		return appErr.Code
	}
	return "<non-domain error: " + err.Error() + ">"
}

func (e *env) serviceWith(mod func(*ports.Config)) *testFacade {
	cfg := ports.DefaultConfig()
	mod(&cfg)
	return newTestFacade(e.pool, e.repo, e.hasher, e.rec, e.jobs, e.clock, cfg)
}
