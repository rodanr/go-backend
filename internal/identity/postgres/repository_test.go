package postgres_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/go-backend/internal/identity/domain"
	idevents "example.com/go-backend/internal/identity/events"
	"example.com/go-backend/internal/identity/postgres"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/jobs"
	"example.com/go-backend/internal/platform/mail"
	"example.com/go-backend/internal/platform/token"
	"example.com/go-backend/internal/testutil"
)

var now = time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC)

func newStore(t *testing.T) *postgres.Repository {
	t.Helper()
	return postgres.New(testutil.NewDB(t), &testutil.EventRecorder{}, nil)
}

func mustUser(t *testing.T, s *postgres.Repository, email string, verified bool) *domain.User {
	t.Helper()
	e, err := domain.ParseEmail(email)
	if err != nil {
		t.Fatal(err)
	}
	u := domain.NewUser(ids.New(), e, "hash", verified, now)
	if err := s.Create(context.Background(), u); err != nil {
		t.Fatalf("Create: %v", err)
	}
	return u
}

// issued is a token pair as the service layer would produce it: plaintext for the
// "client", hashes for the Store.
type issued struct {
	access, refresh string
	tokens          domain.Tokens
}

func issue(t *testing.T, accessTTL, refreshTTL time.Duration) issued {
	t.Helper()
	a, ah, err := token.New(domain.TokenPrefixAccess)
	if err != nil {
		t.Fatal(err)
	}
	r, rh, err := token.New(domain.TokenPrefixRefresh)
	if err != nil {
		t.Fatal(err)
	}
	return issued{access: a, refresh: r, tokens: domain.Tokens{
		AccessHash: ah, AccessExpires: now.Add(accessTTL), RefreshHash: rh, RefreshExpires: now.Add(refreshTTL),
	}}
}

// noAgeLimit lets a refresh succeed whatever the age of the session.
var noAgeLimit = time.Time{}

func TestCreateAndFind(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := context.Background()
	u := mustUser(t, s, "alice@example.com", true)

	got, err := s.FindByEmail(ctx, "alice@example.com")
	if err != nil || got.ID != u.ID || got.PasswordHash != "hash" {
		t.Fatalf("FindByEmail: %v %v", got, err)
	}
	if _, err := s.FindByEmail(ctx, "nobody@example.com"); !errs.Is(err, errs.CodeNotFound) {
		t.Fatalf("missing user: %v", err)
	}
	if !got.Verified() || got.Email != "alice@example.com" {
		t.Fatalf("loaded user = %+v", got)
	}
}

func TestDuplicateEmailIsReportedAsEmailTaken(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	mustUser(t, s, "alice@example.com", true)

	dup := domain.NewUser(ids.New(), "alice@example.com", "other", true, now)
	if err := s.Create(context.Background(), dup); !errs.Is(err, domain.CodeEmailTaken) {
		t.Fatalf("err = %v, want email taken", err)
	}
}

func TestEmailUniquenessIsEnforcedByTheDatabaseForRacingSignups(t *testing.T) {
	t.Parallel()
	s := newStore(t)

	const racers = 8
	results := make(chan error, racers)
	var wg sync.WaitGroup
	for range racers {
		wg.Go(func() {
			u := domain.NewUser(ids.New(), "race@example.com", "h", true, now)
			results <- s.Create(context.Background(), u)
		})
	}
	wg.Wait()
	close(results)

	created := 0
	for err := range results {
		switch {
		case err == nil:
			created++
		case !errs.Is(err, domain.CodeEmailTaken):
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if created != 1 {
		t.Fatalf("%d racing signups created an account, want exactly 1", created)
	}
}

func TestUpdateAppliesTheClosureAtomically(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := context.Background()
	u := mustUser(t, s, "alice@example.com", false)

	saved, err := s.Update(ctx, u.ID, func(u *domain.User) ([]idevents.Event, error) {
		u.VerifyEmail(now)
		return []idevents.Event{idevents.EmailVerifiedV1{UserID: u.ID, At: now}}, nil
	})
	if err != nil || !saved.Verified() {
		t.Fatalf("Update: %+v %v", saved, err)
	}
	if _, err := s.Update(ctx, ids.New(), func(*domain.User) ([]idevents.Event, error) { return nil, nil }); !errs.Is(err, errs.CodeNotFound) {
		t.Fatalf("missing user: %v", err)
	}
}

func TestFailedLoginCountersSurviveConcurrentAttempts(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := context.Background()
	u := mustUser(t, s, "alice@example.com", true)

	const attempts = 12
	var wg sync.WaitGroup
	for range attempts {
		wg.Go(func() {
			_, err := s.Update(ctx, u.ID, func(u *domain.User) ([]idevents.Event, error) {
				u.RecordFailedLogin(now)
				return nil, nil
			})
			if err != nil {
				t.Errorf("update: %v", err)
			}
		})
	}
	wg.Wait()

	got, _ := s.FindByEmail(ctx, "alice@example.com")
	if got.FailedLogins != attempts {
		t.Fatalf("failed_logins = %d, want %d: concurrent guesses must not lose counts", got.FailedLogins, attempts)
	}
	if got.CanAttemptLogin(now) {
		t.Fatal("the account must be inside a backoff window")
	}
}

func TestSessionLifecycleAndImmediateRevocation(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := context.Background()
	u := mustUser(t, s, "alice@example.com", true)
	sessionID := ids.New()
	tok := issue(t, 15*time.Minute, 24*time.Hour)

	if err := s.StartSession(ctx, u.ID, sessionID, tok.tokens, now); err != nil {
		t.Fatal(err)
	}
	uid, sid, err := s.Authenticate(ctx, token.Hash(tok.access), now)
	if err != nil || uid != u.ID || sid != sessionID {
		t.Fatalf("Authenticate: %v %v %v", uid, sid, err)
	}

	if err := s.RevokeSession(ctx, sessionID, now); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Authenticate(ctx, token.Hash(tok.access), now); !errs.Is(err, errs.CodeUnauthenticated) {
		t.Fatalf("a revoked session's access token must stop working immediately, got %v", err)
	}
	if err := s.RevokeSession(ctx, sessionID, now); err != nil {
		t.Fatalf("revoking twice must be harmless: %v", err)
	}
}

func TestAccessTokensExpire(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := context.Background()
	u := mustUser(t, s, "alice@example.com", true)
	tok := issue(t, 15*time.Minute, 24*time.Hour)
	if err := s.StartSession(ctx, u.ID, ids.New(), tok.tokens, now); err != nil {
		t.Fatal(err)
	}

	if _, _, err := s.Authenticate(ctx, token.Hash(tok.access), now.Add(14*time.Minute)); err != nil {
		t.Fatalf("still valid: %v", err)
	}
	if _, _, err := s.Authenticate(ctx, token.Hash(tok.access), now.Add(15*time.Minute)); !errs.Is(err, errs.CodeUnauthenticated) {
		t.Fatalf("expired at its expiry instant: %v", err)
	}
	if _, _, err := s.Authenticate(ctx, token.Hash("at_never-issued"), now); !errs.Is(err, errs.CodeUnauthenticated) {
		t.Fatalf("unknown token: %v", err)
	}
}

func TestRevokeAllSessionsEndsEveryDevice(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := context.Background()
	u := mustUser(t, s, "alice@example.com", true)
	other := mustUser(t, s, "bob@example.com", true)

	phone, laptop, bobs := issue(t, time.Hour, time.Hour), issue(t, time.Hour, time.Hour), issue(t, time.Hour, time.Hour)
	for _, c := range []struct {
		user ids.ID
		tok  issued
	}{{u.ID, phone}, {u.ID, laptop}, {other.ID, bobs}} {
		if err := s.StartSession(ctx, c.user, ids.New(), c.tok.tokens, now); err != nil {
			t.Fatal(err)
		}
	}

	if err := s.RevokeAllSessions(ctx, u.ID, now); err != nil {
		t.Fatal(err)
	}

	for name, tok := range map[string]issued{"phone": phone, "laptop": laptop} {
		if _, _, err := s.Authenticate(ctx, token.Hash(tok.access), now); err == nil {
			t.Errorf("%s survived logout-all", name)
		}
	}
	if _, _, err := s.Authenticate(ctx, token.Hash(bobs.access), now); err != nil {
		t.Fatalf("another user's session must be untouched: %v", err)
	}
}

func TestRefreshRotationIssuesANewPairAndRetiresTheOldToken(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := context.Background()
	u := mustUser(t, s, "alice@example.com", true)
	sessionID := ids.New()
	first := issue(t, 15*time.Minute, 24*time.Hour)
	if err := s.StartSession(ctx, u.ID, sessionID, first.tokens, now); err != nil {
		t.Fatal(err)
	}

	second := issue(t, 15*time.Minute, 24*time.Hour)
	res, err := s.RotateRefresh(ctx, token.Hash(first.refresh), second.tokens, now.Add(time.Minute), noAgeLimit)
	if err != nil || res.Outcome != domain.Rotated || res.UserID != u.ID || res.SessionID != sessionID {
		t.Fatalf("rotate: %+v %v", res, err)
	}
	if _, sid, err := s.Authenticate(ctx, token.Hash(second.access), now.Add(time.Minute)); err != nil || sid != sessionID {
		t.Fatalf("the new access token must work in the same session: %v %v", sid, err)
	}
}

func TestReusingARefreshTokenRevokesTheWholeSession(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := context.Background()
	u := mustUser(t, s, "alice@example.com", true)
	first := issue(t, time.Hour, 24*time.Hour)
	if err := s.StartSession(ctx, u.ID, ids.New(), first.tokens, now); err != nil {
		t.Fatal(err)
	}
	second := issue(t, time.Hour, 24*time.Hour)
	if res, err := s.RotateRefresh(ctx, token.Hash(first.refresh), second.tokens, now, noAgeLimit); err != nil || res.Outcome != domain.Rotated {
		t.Fatalf("legitimate rotation: %+v %v", res, err)
	}

	// An attacker (or a buggy client) replays the retired refresh token.
	third := issue(t, time.Hour, 24*time.Hour)
	res, err := s.RotateRefresh(ctx, token.Hash(first.refresh), third.tokens, now.Add(time.Second), noAgeLimit)
	if err != nil || res.Outcome != domain.Reused {
		t.Fatalf("reuse must be detected and reported without an error: %+v %v", res, err)
	}

	// The revocation committed: even the legitimate newest tokens are dead.
	if _, _, err := s.Authenticate(ctx, token.Hash(second.access), now.Add(time.Second)); err == nil {
		t.Fatal("after reuse detection the session's access tokens must stop working")
	}
	if res, _ := s.RotateRefresh(ctx, token.Hash(second.refresh), issue(t, time.Hour, time.Hour).tokens, now.Add(time.Second), noAgeLimit); res.Outcome != domain.Invalid {
		t.Fatalf("the newest refresh token must be dead too, got %+v", res)
	}
	if _, _, err := s.Authenticate(ctx, token.Hash(third.access), now); err == nil {
		t.Fatal("tokens offered during a reuse attempt must never be issued")
	}
}

func TestOnlyOneOfConcurrentRefreshesWins(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := context.Background()
	u := mustUser(t, s, "alice@example.com", true)
	first := issue(t, time.Hour, 24*time.Hour)
	if err := s.StartSession(ctx, u.ID, ids.New(), first.tokens, now); err != nil {
		t.Fatal(err)
	}

	const racers = 8
	outcomes := make(chan domain.RotateOutcome, racers)
	var wg sync.WaitGroup
	for range racers {
		wg.Go(func() {
			res, err := s.RotateRefresh(ctx, token.Hash(first.refresh), issue(t, time.Hour, time.Hour).tokens, now, noAgeLimit)
			if err != nil {
				t.Errorf("rotate: %v", err)
			}
			outcomes <- res.Outcome
		})
	}
	wg.Wait()
	close(outcomes)

	rotated := 0
	for o := range outcomes {
		if o == domain.Rotated {
			rotated++
		}
	}
	if rotated != 1 {
		t.Fatalf("%d concurrent requests rotated the same token, want exactly 1", rotated)
	}
}

func TestExpiredAndUnknownRefreshTokensAreInvalid(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := context.Background()
	u := mustUser(t, s, "alice@example.com", true)
	first := issue(t, time.Hour, 24*time.Hour)
	if err := s.StartSession(ctx, u.ID, ids.New(), first.tokens, now); err != nil {
		t.Fatal(err)
	}

	res, err := s.RotateRefresh(ctx, token.Hash(first.refresh), issue(t, time.Hour, time.Hour).tokens, now.Add(25*time.Hour), noAgeLimit)
	if err != nil || res.Outcome != domain.Invalid {
		t.Fatalf("expired: %+v %v", res, err)
	}
	res, err = s.RotateRefresh(ctx, token.Hash("rt_never-issued"), issue(t, time.Hour, time.Hour).tokens, now, noAgeLimit)
	if err != nil || res.Outcome != domain.Invalid {
		t.Fatalf("unknown: %+v %v", res, err)
	}
	if _, _, err := s.Authenticate(ctx, token.Hash(first.access), now); err != nil {
		t.Fatalf("a failed refresh must not revoke a live session: %v", err)
	}
}

func TestEmailTokensAreSingleUseAndPurposeBound(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := context.Background()
	u := mustUser(t, s, "alice@example.com", false)
	plain, hash, _ := token.New(domain.TokenPrefixEmail)
	if err := s.CreateEmailToken(ctx, u.ID, domain.PurposeVerifyEmail, hash, now.Add(time.Hour), now); err != nil {
		t.Fatal(err)
	}

	if _, err := s.ConsumeEmailToken(ctx, token.Hash(plain), domain.PurposeResetPassword, now); !errs.Is(err, domain.CodeInvalidToken) {
		t.Fatalf("a verification token must not reset a password: %v", err)
	}
	got, err := s.ConsumeEmailToken(ctx, token.Hash(plain), domain.PurposeVerifyEmail, now)
	if err != nil || got != u.ID {
		t.Fatalf("consume: %v %v", got, err)
	}
	if _, err := s.ConsumeEmailToken(ctx, token.Hash(plain), domain.PurposeVerifyEmail, now); !errs.Is(err, domain.CodeInvalidToken) {
		t.Fatalf("a token must work only once: %v", err)
	}
}

func TestEmailTokensExpireAndANewOneInvalidatesTheOld(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := context.Background()
	u := mustUser(t, s, "alice@example.com", true)

	oldPlain, oldHash, _ := token.New(domain.TokenPrefixEmail)
	newPlain, newHash, _ := token.New(domain.TokenPrefixEmail)
	if err := s.CreateEmailToken(ctx, u.ID, domain.PurposeResetPassword, oldHash, now.Add(time.Hour), now); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateEmailToken(ctx, u.ID, domain.PurposeResetPassword, newHash, now.Add(time.Hour), now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}

	if _, err := s.ConsumeEmailToken(ctx, token.Hash(oldPlain), domain.PurposeResetPassword, now.Add(2*time.Minute)); !errs.Is(err, domain.CodeInvalidToken) {
		t.Fatalf("requesting a new reset link must invalidate the old one: %v", err)
	}
	if _, err := s.ConsumeEmailToken(ctx, token.Hash(newPlain), domain.PurposeResetPassword, now.Add(2*time.Hour)); !errs.Is(err, domain.CodeInvalidToken) {
		t.Fatalf("an expired token must be refused: %v", err)
	}
}

func TestInviteIsBoundToItsEmailAndSingleUse(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := context.Background()
	user := mustUser(t, s, "alice@example.com", true)
	plain, hash, _ := token.New(domain.TokenPrefixInvite)
	if err := s.CreateInvite(ctx, "alice@example.com", hash, now.Add(24*time.Hour), now); err != nil {
		t.Fatal(err)
	}

	if err := s.ConsumeInvite(ctx, token.Hash(plain), "mallory@example.com", now); !errs.Is(err, domain.CodeInvalidInvite) {
		t.Fatalf("an invite must only work for the address it was issued to: %v", err)
	}
	if err := s.ConsumeInvite(ctx, token.Hash(plain), "alice@example.com", now.Add(48*time.Hour)); !errs.Is(err, domain.CodeInvalidInvite) {
		t.Fatalf("expired invite: %v", err)
	}
	if err := s.ConsumeInvite(ctx, token.Hash(plain), "alice@example.com", now); err != nil {
		t.Fatalf("valid redemption: %v", err)
	}
	if err := s.LinkInviteUser(ctx, token.Hash(plain), user.ID); err != nil {
		t.Fatalf("link: %v", err)
	}
	if err := s.ConsumeInvite(ctx, token.Hash(plain), "alice@example.com", now); !errs.Is(err, domain.CodeInvalidInvite) {
		t.Fatalf("a second redemption must fail: %v", err)
	}
}

func TestInTxRollsBackEverythingOnFailure(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := context.Background()
	plain, hash, _ := token.New(domain.TokenPrefixInvite)
	if err := s.CreateInvite(ctx, "carol@example.com", hash, now.Add(time.Hour), now); err != nil {
		t.Fatal(err)
	}
	carol := domain.NewUser(ids.New(), "carol@example.com", "h", true, now)
	errBoom := errors.New("a later step failed")

	err := s.InTx(ctx, func(tx domain.Repository) error {
		if err := tx.Create(ctx, carol); err != nil {
			return err
		}
		if err := tx.ConsumeInvite(ctx, token.Hash(plain), "carol@example.com", now); err != nil {
			return err
		}
		return errBoom
	})

	if !errors.Is(err, errBoom) {
		t.Fatalf("err = %v", err)
	}
	if _, err := s.FindByEmail(ctx, "carol@example.com"); !errs.Is(err, errs.CodeNotFound) {
		t.Fatal("the account must not exist after a rolled-back signup")
	}
	if err := s.InTx(ctx, func(tx domain.Repository) error {
		return tx.ConsumeInvite(ctx, token.Hash(plain), "carol@example.com", now)
	}); errs.Is(err, domain.CodeInvalidInvite) {
		t.Fatal("a failed signup must not burn the invitation")
	}
}

func TestCleanupRemovesIdleSessionsButKeepsLiveOnes(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := context.Background()
	u := mustUser(t, s, "alice@example.com", true)

	idle, live := issue(t, time.Minute, time.Hour), issue(t, time.Minute, 90*24*time.Hour)
	idleSession, liveSession := ids.New(), ids.New()
	if err := s.StartSession(ctx, u.ID, idleSession, idle.tokens, now); err != nil {
		t.Fatal(err)
	}
	if err := s.StartSession(ctx, u.ID, liveSession, live.tokens, now); err != nil {
		t.Fatal(err)
	}

	// Ten days later the idle session's tokens have long expired.
	later := now.Add(10 * 24 * time.Hour)
	res, err := s.Cleanup(ctx, domain.CleanupCutoffs{Tokens: later.Add(-time.Hour), Session: later.Add(-time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	// One pass removes the expired tokens and then the session they leave empty.
	if res.AccessTokens != 2 || res.RefreshTokens != 1 {
		t.Fatalf("expired tokens must be deleted: %+v", res)
	}
	if res.Sessions != 1 {
		t.Fatalf("an idle session must not live forever: %+v", res)
	}
	// The live session still has an unexpired refresh token and survives.
	if res, _ := s.RotateRefresh(ctx, token.Hash(live.refresh), issue(t, time.Minute, time.Hour).tokens, later, noAgeLimit); res.Outcome != domain.Rotated {
		t.Fatalf("a session with a valid refresh token must survive cleanup, got %+v", res)
	}
}

func TestConcurrentTokenRequestsLeaveExactlyOneWorkingLink(t *testing.T) {
	t.Parallel()
	pool := testutil.NewDB(t)
	s := postgres.New(pool, &testutil.EventRecorder{}, nil)
	ctx := context.Background()
	u := mustUser(t, s, "alice@example.com", true)

	const requests = 8
	var wg sync.WaitGroup
	for range requests {
		wg.Go(func() {
			_, hash, _ := token.New(domain.TokenPrefixEmail)
			if err := s.CreateEmailToken(ctx, u.ID, domain.PurposeResetPassword, hash, now.Add(time.Hour), now); err != nil {
				t.Errorf("create: %v", err)
			}
		})
	}
	wg.Wait()

	var live int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM email_tokens WHERE user_id = $1 AND purpose = 'reset_password' AND used_at IS NULL`, u.ID).Scan(&live); err != nil {
		t.Fatal(err)
	}
	if live != 1 {
		t.Fatalf("%d reset links are live after %d concurrent requests, want exactly 1 (the newest)", live, requests)
	}
}

func auditRows(t *testing.T, pool *pgxpool.Pool) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM auth_audit_log`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestAuditLogIsAppendOnlyForTheRuntimeRole(t *testing.T) {
	t.Parallel()
	pool := testutil.NewDB(t)
	s := postgres.New(pool, &testutil.EventRecorder{}, nil)
	ctx := context.Background()
	u := mustUser(t, s, "alice@example.com", true)
	uid := u.ID
	entry := domain.AuditEntry{EventID: ids.New(), UserID: &uid, EventType: "identity.login_succeeded", OccurredAt: now}

	if err := s.RecordAudit(ctx, entry); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordAudit(ctx, entry); err != nil {
		t.Fatalf("redelivery must be idempotent: %v", err)
	}
	if got := auditRows(t, pool); got != 1 {
		t.Fatalf("rows = %d, want one despite redelivery", got)
	}

	if _, err := pool.Exec(ctx, `UPDATE auth_audit_log SET event_type = 'tampered'`); err == nil {
		t.Fatal("the runtime role must not be able to rewrite the audit log")
	}
	// Nor erase it: someone who took over the application must not be able to
	// remove the trail of what they did.
	if _, err := pool.Exec(ctx, `DELETE FROM auth_audit_log`); err == nil {
		t.Fatal("the runtime role must not be able to delete audit rows directly")
	}
	if _, err := pool.Exec(ctx, `TRUNCATE auth_audit_log`); err == nil {
		t.Fatal("the runtime role must not be able to truncate the audit log")
	}
	if got := auditRows(t, pool); got != 1 {
		t.Fatalf("rows = %d after the attempts, want the entry intact", got)
	}
}

// Retention still has to delete, through the one door the runtime role has: a
// function whose cutoff it cannot choose.
func TestAuditRetentionDeletesOnlyEntriesOlderThanAYear(t *testing.T) {
	t.Parallel()
	pool := testutil.NewDB(t)
	s := postgres.New(pool, &testutil.EventRecorder{}, nil)
	ctx := context.Background()
	u := mustUser(t, s, "alice@example.com", true)
	uid := u.ID
	realNow := time.Now()
	for _, at := range []time.Time{realNow.AddDate(-2, 0, 0), realNow.AddDate(0, -13, 0), realNow.AddDate(0, -6, 0), realNow} {
		if err := s.RecordAudit(ctx, domain.AuditEntry{EventID: ids.New(), UserID: &uid, EventType: "identity.login_succeeded", OccurredAt: at}); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := s.Cleanup(ctx, domain.CleanupCutoffs{Tokens: now, Session: now}); err != nil {
		t.Fatalf("cleanup must run retention: %v", err)
	}

	if got := auditRows(t, pool); got != 2 {
		t.Fatalf("rows = %d, want the two entries younger than a year", got)
	}
	// The function takes a batch size only: the cutoff is not the caller's to move.
	var removed int64
	if err := pool.QueryRow(ctx, `SELECT purge_audit_log(10000)`).Scan(&removed); err != nil || removed != 0 {
		t.Fatalf("removed = %d, err = %v: recent entries must survive any call", removed, err)
	}
	if err := pool.QueryRow(ctx, `SELECT purge_audit_log(0)`).Scan(&removed); err == nil {
		t.Fatal("an out-of-range batch must be refused")
	}
}

func TestASessionOlderThanTheLimitCannotBeRefreshed(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := context.Background()
	user := mustUser(t, s, "old@example.com", true)
	first := issue(t, time.Hour, 24*time.Hour)
	if err := s.StartSession(ctx, user.ID, ids.New(), first.tokens, now); err != nil {
		t.Fatal(err)
	}

	res, err := s.RotateRefresh(ctx, token.Hash(first.refresh), issue(t, time.Hour, time.Hour).tokens, now.Add(time.Hour), now.Add(time.Minute))

	if err != nil || res.Outcome != domain.Invalid {
		t.Fatalf("outcome = %v, err = %v: a session started before the limit must not be refreshed", res.Outcome, err)
	}
}

// QueueMail joins the Repository's transaction: an email queued in a transaction
// that rolls back never exists.
func TestQueuedMailCommitsAndRollsBackWithItsTransaction(t *testing.T) {
	t.Parallel()
	pool := testutil.NewDB(t)
	client := jobs.NewClient()
	if _, err := jobs.New(pool, client, jobs.NewRegistry(), jobs.Config{}); err != nil {
		t.Fatal(err)
	}
	s := postgres.New(pool, &testutil.EventRecorder{}, mail.NewQueue(client))
	ctx := context.Background()
	to, _ := domain.ParseEmail("alice@example.com")
	queued := func() int {
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM river_job WHERE kind = 'mail.send'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	errRollback := errors.New("force rollback")
	err := s.InTx(ctx, func(tx domain.Repository) error {
		if err := tx.QueueMail(ctx, domain.Mail{To: to, Subject: "s", Text: "t"}); err != nil {
			return err
		}
		return errRollback
	})
	if !errors.Is(err, errRollback) || queued() != 0 {
		t.Fatalf("err = %v, queued = %d: a rolled-back transaction must queue nothing", err, queued())
	}

	if err := s.InTx(ctx, func(tx domain.Repository) error {
		return tx.QueueMail(ctx, domain.Mail{To: to, Subject: "s", Text: "t"})
	}); err != nil || queued() != 1 {
		t.Fatalf("err = %v, queued = %d: a committed transaction must queue the email", err, queued())
	}

	if err := postgres.New(pool, &testutil.EventRecorder{}, nil).QueueMail(ctx, domain.Mail{To: to, Subject: "s", Text: "t"}); err == nil {
		t.Fatal("a repository without a mail queue must refuse, not drop the email")
	}
}
