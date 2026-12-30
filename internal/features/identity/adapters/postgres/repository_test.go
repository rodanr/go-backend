package postgres_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/go-backend/internal/features/identity/adapters/postgres"
	"example.com/go-backend/internal/features/identity/domain"
	"example.com/go-backend/internal/features/identity/ports"
	pg "example.com/go-backend/internal/infra/postgres"
	"example.com/go-backend/internal/infra/river"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/jobs"
	"example.com/go-backend/internal/platform/mail"
	"example.com/go-backend/internal/platform/token"
	"example.com/go-backend/internal/platform/tx"
	"example.com/go-backend/internal/testutil"
)

var now = time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC)

func newStore(t *testing.T) (*postgres.Repository, *pg.TxManager, *pgxpool.Pool) {
	t.Helper()
	pool := testutil.NewDB(t)
	return postgres.New(pool), pg.NewTxManager(pool), pool
}

func mustUser(t *testing.T, s *postgres.Repository, email string, verified bool) *domain.User {
	t.Helper()
	em, err := domain.ParseEmail(email)
	if err != nil {
		t.Fatal(err)
	}
	u := domain.NewUser(ids.New(), em, "argon2id-hash", verified, now)
	if err := s.Create(context.Background(), u); err != nil {
		t.Fatalf("Create(%s): %v", email, err)
	}
	return u
}

type issuedPair struct {
	access, refresh string
	tokens          ports.Tokens
}

func issue(t *testing.T, accessTTL, refreshTTL time.Duration) issuedPair {
	t.Helper()
	a, ah, err := token.New(domain.TokenPrefixAccess)
	if err != nil {
		t.Fatal(err)
	}
	r, rh, err := token.New(domain.TokenPrefixRefresh)
	if err != nil {
		t.Fatal(err)
	}
	return issuedPair{
		access: a, refresh: r,
		tokens: ports.Tokens{
			AccessHash: ah, AccessExpires: now.Add(accessTTL),
			RefreshHash: rh, RefreshExpires: now.Add(refreshTTL),
		},
	}
}

func TestCreateAndFind(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	u := mustUser(t, s, "alice@example.com", false)

	got, err := s.FindByEmail(context.Background(), u.Email())
	if err != nil || got.ID() != u.ID() || got.Verified() {
		t.Fatalf("FindByEmail = (%v, %v)", got, err)
	}
	acct, err := s.GetAccount(context.Background(), u.ID())
	if err != nil || acct.ID != u.ID() || acct.Email != "alice@example.com" || acct.EmailVerified {
		t.Fatalf("GetAccount = (%+v, %v)", acct, err)
	}
}

func TestDuplicateEmailIsReportedAsEmailTaken(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	u := mustUser(t, s, "alice@example.com", true)
	dup := domain.NewUser(ids.New(), u.Email(), "other", true, now)
	if err := s.Create(context.Background(), dup); !errs.Is(err, domain.CodeEmailTaken) {
		t.Fatalf("err = %v, want ErrEmailTaken", err)
	}
}

func TestSessionLifecycleAndImmediateRevocation(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	ctx := context.Background()
	u := mustUser(t, s, "alice@example.com", true)
	sid := ids.New()
	pair := issue(t, time.Hour, 24*time.Hour)
	if err := s.StartSession(ctx, u.ID(), sid, pair.tokens, now); err != nil {
		t.Fatal(err)
	}
	gotU, gotS, err := s.Authenticate(ctx, token.Hash(pair.access), now.Add(time.Minute), now.Add(-time.Hour))
	if err != nil || gotU != u.ID() || gotS != sid {
		t.Fatalf("Authenticate = (%v, %v, %v)", gotU, gotS, err)
	}
	if err := s.RevokeSession(ctx, sid, now.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Authenticate(ctx, token.Hash(pair.access), now.Add(2*time.Minute), now.Add(-time.Hour)); !errs.Is(err, errs.CodeUnauthenticated) {
		t.Fatalf("revoked session still authenticated: %v", err)
	}
}

func TestEmailTokensAreSingleUseAndPurposeBound(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	ctx := context.Background()
	u := mustUser(t, s, "alice@example.com", false)
	_, h, _ := token.New(domain.TokenPrefixEmail)
	if err := s.CreateEmailToken(ctx, u.ID(), ports.PurposeVerifyEmail, h, now.Add(time.Hour), now); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ConsumeEmailToken(ctx, h, ports.PurposeResetPassword, now.Add(time.Minute)); !errs.Is(err, domain.CodeInvalidToken) {
		t.Fatalf("wrong purpose accepted: %v", err)
	}
	got, err := s.ConsumeEmailToken(ctx, h, ports.PurposeVerifyEmail, now.Add(time.Minute))
	if err != nil || got != u.ID() {
		t.Fatalf("ConsumeEmailToken = (%v, %v)", got, err)
	}
	if _, err := s.ConsumeEmailToken(ctx, h, ports.PurposeVerifyEmail, now.Add(2*time.Minute)); !errs.Is(err, domain.CodeInvalidToken) {
		t.Fatalf("reused token accepted: %v", err)
	}
}

func TestInviteIsBoundToItsEmailAndSingleUse(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	ctx := context.Background()
	alice, _ := domain.ParseEmail("alice@example.com")
	bob, _ := domain.ParseEmail("bob@example.com")
	_, h, _ := token.New(domain.TokenPrefixInvite)
	if err := s.CreateInvite(ctx, alice, h, now.Add(time.Hour), now); err != nil {
		t.Fatal(err)
	}
	if err := s.ConsumeInvite(ctx, h, bob, now.Add(time.Minute)); !errs.Is(err, domain.CodeInvalidInvite) {
		t.Fatalf("wrong email accepted: %v", err)
	}
	if err := s.ConsumeInvite(ctx, h, alice, now.Add(time.Minute)); err != nil {
		t.Fatalf("ConsumeInvite: %v", err)
	}
	if err := s.ConsumeInvite(ctx, h, alice, now.Add(2*time.Minute)); !errs.Is(err, domain.CodeInvalidInvite) {
		t.Fatalf("reused invite accepted: %v", err)
	}
}

func TestEmailUniquenessIsEnforcedByTheDatabaseForRacingSignups(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	em, _ := domain.ParseEmail("race@example.com")

	const n = 10
	var wg sync.WaitGroup
	results := make(chan error, n)
	for range n {
		wg.Go(func() {
			results <- s.Create(context.Background(), domain.NewUser(ids.New(), em, "h", true, now))
		})
	}
	wg.Wait()
	close(results)

	wins, taken := 0, 0
	for err := range results {
		switch {
		case err == nil:
			wins++
		case errs.Is(err, domain.CodeEmailTaken):
			taken++
		default:
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if wins != 1 || taken != n-1 {
		t.Fatalf("wins=%d taken=%d, want 1 and %d", wins, taken, n-1)
	}
}

func TestFailedLoginCountersSurviveConcurrentAttempts(t *testing.T) {
	t.Parallel()
	s, txMgr, _ := newStore(t)
	u := mustUser(t, s, "bob@example.com", true)

	const n = 15
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			if err := txMgr.WithinTx(context.Background(), func(txCtx context.Context) error {
				locked, err := s.GetByIDForUpdate(txCtx, u.ID())
				if err != nil {
					return err
				}
				locked.RecordFailedLogin(now)
				_, err = s.Save(txCtx, locked)
				return err
			}); err != nil {
				t.Errorf("concurrent update: %v", err)
			}
		})
	}
	wg.Wait()

	got, _ := s.FindByID(context.Background(), u.ID())
	if got.FailedLogins() != n {
		t.Fatalf("failed_logins = %d, want %d", got.FailedLogins(), n)
	}
}

func TestReusingARefreshTokenRevokesTheWholeSession(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	ctx := context.Background()
	u := mustUser(t, s, "alice@example.com", true)
	first := issue(t, time.Hour, 24*time.Hour)
	if err := s.StartSession(ctx, u.ID(), ids.New(), first.tokens, now); err != nil {
		t.Fatal(err)
	}
	second := issue(t, time.Hour, 24*time.Hour)
	res, err := s.RotateRefresh(ctx, token.Hash(first.refresh), second.tokens, now.Add(time.Minute), now.Add(-time.Hour))
	if err != nil || res.Outcome != ports.Rotated {
		t.Fatalf("first rotate = (%+v, %v)", res, err)
	}
	replay, err := s.RotateRefresh(ctx, token.Hash(first.refresh), issue(t, time.Hour, 24*time.Hour).tokens, now.Add(2*time.Minute), now.Add(-time.Hour))
	if err != nil || replay.Outcome != ports.Reused {
		t.Fatalf("replay = (%+v, %v), want Reused", replay, err)
	}
	if _, _, err := s.Authenticate(ctx, token.Hash(second.access), now.Add(2*time.Minute), now.Add(-time.Hour)); !errs.Is(err, errs.CodeUnauthenticated) {
		t.Fatalf("revoked session's access token still worked: %v", err)
	}
}

func TestOnlyOneOfConcurrentRefreshesWins(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	ctx := context.Background()
	u := mustUser(t, s, "alice@example.com", true)
	first := issue(t, time.Hour, 24*time.Hour)
	if err := s.StartSession(ctx, u.ID(), ids.New(), first.tokens, now); err != nil {
		t.Fatal(err)
	}

	const n = 10
	var wg sync.WaitGroup
	outcomes := make(chan ports.RotateOutcome, n)
	for range n {
		wg.Go(func() {
			res, err := s.RotateRefresh(ctx, token.Hash(first.refresh), issue(t, time.Hour, 24*time.Hour).tokens, now.Add(time.Minute), now.Add(-time.Hour))
			if err != nil {
				t.Errorf("rotate: %v", err)
				return
			}
			outcomes <- res.Outcome
		})
	}
	wg.Wait()
	close(outcomes)

	rotated := 0
	for o := range outcomes {
		if o == ports.Rotated {
			rotated++
		}
	}
	if rotated != 1 {
		t.Fatalf("rotated = %d, want 1", rotated)
	}
}

func TestConcurrentTokenRequestsLeaveExactlyOneWorkingLink(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	ctx := context.Background()
	u := mustUser(t, s, "alice@example.com", false)

	const n = 10
	hashes := make([][]byte, n)
	var wg sync.WaitGroup
	for i := range n {
		_, h, _ := token.New(domain.TokenPrefixEmail)
		hashes[i] = h
		wg.Go(func() {
			if err := s.CreateEmailToken(ctx, u.ID(), ports.PurposeVerifyEmail, h, now.Add(time.Hour), now); err != nil {
				t.Errorf("CreateEmailToken: %v", err)
			}
		})
	}
	wg.Wait()

	valid := 0
	for _, h := range hashes {
		if _, err := s.PeekEmailToken(ctx, h, ports.PurposeVerifyEmail, now.Add(time.Minute)); err == nil {
			valid++
		}
	}
	if valid != 1 {
		t.Fatalf("%d valid links after concurrent issuance, want 1", valid)
	}
}

func TestAuditLogIsAppendOnlyForTheRuntimeRole(t *testing.T) {
	t.Parallel()
	s, _, pool := newStore(t)
	ctx := context.Background()
	u := mustUser(t, s, "alice@example.com", true)
	uid := u.ID()
	if err := s.RecordAudit(ctx, ports.AuditEntry{EventID: ids.New(), UserID: &uid, EventType: "identity.login_succeeded", OccurredAt: now}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM auth_audit_log`); err == nil {
		t.Fatal("runtime role must not delete audit entries")
	}
	if _, err := pool.Exec(ctx, `UPDATE auth_audit_log SET event_type = 'tampered'`); err == nil {
		t.Fatal("runtime role must not update audit entries")
	}
}

func TestAuditRetentionDeletesOnlyEntriesOlderThanAYear(t *testing.T) {
	t.Parallel()
	s, _, pool := newStore(t)
	ctx := context.Background()
	u := mustUser(t, s, "alice@example.com", true)
	uid := u.ID()
	old := time.Now().AddDate(-2, 0, 0)
	recent := time.Now().Add(-time.Hour)
	if err := s.RecordAudit(ctx, ports.AuditEntry{EventID: ids.New(), UserID: &uid, EventType: "old", OccurredAt: old}); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordAudit(ctx, ports.AuditEntry{EventID: ids.New(), UserID: &uid, EventType: "recent", OccurredAt: recent}); err != nil {
		t.Fatal(err)
	}
	res, err := s.Cleanup(ctx, ports.CleanupCutoffs{Tokens: now, Session: now})
	if err != nil || res.AuditEntries != 1 {
		t.Fatalf("Cleanup = (%+v, %v), want 1 audit entry deleted", res, err)
	}
	var left int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM auth_audit_log WHERE event_type = 'recent'`).Scan(&left); err != nil || left != 1 {
		t.Fatalf("recent entry missing: left=%d err=%v", left, err)
	}
}

func TestASessionOlderThanTheLimitCannotBeRefreshed(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	ctx := context.Background()
	u := mustUser(t, s, "alice@example.com", true)
	first := issue(t, time.Hour, 24*time.Hour)
	if err := s.StartSession(ctx, u.ID(), ids.New(), first.tokens, now); err != nil {
		t.Fatal(err)
	}
	res, err := s.RotateRefresh(ctx, token.Hash(first.refresh), issue(t, time.Hour, time.Hour).tokens, now.Add(time.Hour), now.Add(time.Minute))
	if err != nil || res.Outcome != ports.Invalid {
		t.Fatalf("outcome = %v, err = %v, want Invalid", res.Outcome, err)
	}
}

func TestQueuedMailCommitsAndRollsBackWithItsTransaction(t *testing.T) {
	t.Parallel()
	pool := testutil.NewDB(t)
	txMgr := pg.NewTxManager(pool)
	client := river.NewClient()
	if _, err := river.New(pool, client, jobs.NewRegistry(), river.Config{}); err != nil {
		t.Fatal(err)
	}
	mq := mail.NewQueue(client)
	ctx := context.Background()
	queued := func() int {
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM river_job WHERE kind = 'mail.send'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	errRollback := errors.New("force rollback")
	err := txMgr.WithinTx(ctx, func(txCtx context.Context) error {
		if err := mq.SendTx(txCtx, mail.Message{To: "alice@example.com", Subject: "s", Text: "t"}); err != nil {
			return err
		}
		return errRollback
	})
	if !errors.Is(err, errRollback) {
		t.Fatalf("err = %v", err)
	}
	if n := queued(); n != 0 {
		t.Fatalf("%d mail jobs left after rollback, want 0", n)
	}

	if err := txMgr.WithinTx(ctx, func(txCtx context.Context) error {
		return mq.SendTx(txCtx, mail.Message{To: "alice@example.com", Subject: "s", Text: "t"})
	}); err != nil {
		t.Fatal(err)
	}
	if n := queued(); n != 1 {
		t.Fatalf("%d mail jobs after commit, want 1", n)
	}
}

func TestGetByIDForUpdateFailsClosedAndAuthenticateEnforcesMaxSessionAge(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	ctx := context.Background()
	u := mustUser(t, s, "cap@example.com", true)

	if _, err := s.GetByIDForUpdate(ctx, u.ID()); !errors.Is(err, tx.ErrNoActiveTransaction) {
		t.Fatalf("GetByIDForUpdate outside tx = %v, want ErrNoActiveTransaction", err)
	}

	sid := ids.New()
	pair := issue(t, time.Hour, 24*time.Hour)
	if err := s.StartSession(ctx, u.ID(), sid, pair.tokens, now); err != nil {
		t.Fatal(err)
	}
	// Token is still unexpired at now+5m, but oldestSession = now+time.Second puts
	// the session outside the absolute age ceiling -> must be rejected.
	if _, _, err := s.Authenticate(ctx, token.Hash(pair.access), now.Add(5*time.Minute), now.Add(time.Second)); !errs.Is(err, errs.CodeUnauthenticated) {
		t.Fatalf("Authenticate on session older than ceiling = %v, want unauthenticated", err)
	}
}
