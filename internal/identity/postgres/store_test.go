package postgres_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"example.com/go-backend/internal/identity"
	"example.com/go-backend/internal/identity/postgres"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/events"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/token"
	"example.com/go-backend/internal/testutil"
)

var now = time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC)

func newStore(t *testing.T) *postgres.Store {
	t.Helper()
	return postgres.NewStore(testutil.NewDB(t), events.Discard{})
}

func mustUser(t *testing.T, s *postgres.Store, email string, verified bool) *identity.User {
	t.Helper()
	e, err := identity.ParseEmail(email)
	if err != nil {
		t.Fatal(err)
	}
	u := identity.Register(ids.New(), e, "hash", verified, now)
	if err := s.Create(context.Background(), u); err != nil {
		t.Fatalf("Create: %v", err)
	}
	return u
}

// issued is a token pair as the app layer would produce it: plaintext for the
// "client", hashes for the Store.
type issued struct {
	access, refresh string
	tokens          postgres.Tokens
}

func issue(t *testing.T, accessTTL, refreshTTL time.Duration) issued {
	t.Helper()
	a, ah, err := token.New(token.PrefixAccess)
	if err != nil {
		t.Fatal(err)
	}
	r, rh, err := token.New(token.PrefixRefresh)
	if err != nil {
		t.Fatal(err)
	}
	return issued{access: a, refresh: r, tokens: postgres.Tokens{
		AccessHash: ah, AccessExpires: now.Add(accessTTL), RefreshHash: rh, RefreshExpires: now.Add(refreshTTL),
	}}
}

func TestCreateAndFind(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := context.Background()
	u := mustUser(t, s, "alice@example.com", true)

	got, err := s.FindByEmail(ctx, "alice@example.com")
	if err != nil || got.ID() != u.ID() || got.PasswordHash() != "hash" {
		t.Fatalf("FindByEmail: %v %v", got, err)
	}
	if _, err := s.FindByEmail(ctx, "nobody@example.com"); !errs.Is(err, errs.CodeNotFound) {
		t.Fatalf("missing user: %v", err)
	}
	view, err := s.Get(ctx, u.ID())
	if err != nil || !view.EmailVerified || view.Email != "alice@example.com" {
		t.Fatalf("Get: %+v %v", view, err)
	}
}

func TestDuplicateEmailIsReportedAsEmailTaken(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	mustUser(t, s, "alice@example.com", true)

	dup := identity.Register(ids.New(), "alice@example.com", "other", true, now)
	if err := s.Create(context.Background(), dup); !errs.Is(err, identity.CodeEmailTaken) {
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
			u := identity.Register(ids.New(), "race@example.com", "h", true, now)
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
		case !errs.Is(err, identity.CodeEmailTaken):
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

	view, err := s.Update(ctx, u.ID(), func(u *identity.User) error {
		u.VerifyEmail(now)
		return nil
	})
	if err != nil || !view.EmailVerified {
		t.Fatalf("Update: %+v %v", view, err)
	}
	if _, err := s.Update(ctx, ids.New(), func(*identity.User) error { return nil }); !errs.Is(err, errs.CodeNotFound) {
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
			_, err := s.Update(ctx, u.ID(), func(u *identity.User) error {
				u.RecordFailedLogin(now)
				return nil
			})
			if err != nil {
				t.Errorf("update: %v", err)
			}
		})
	}
	wg.Wait()

	got, _ := s.FindByEmail(ctx, "alice@example.com")
	if got.State().FailedLogins != attempts {
		t.Fatalf("failed_logins = %d, want %d: concurrent guesses must not lose counts", got.State().FailedLogins, attempts)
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

	if err := s.StartSession(ctx, u.ID(), sessionID, tok.tokens, now); err != nil {
		t.Fatal(err)
	}
	uid, sid, err := s.Authenticate(ctx, token.Hash(tok.access), now)
	if err != nil || uid != u.ID() || sid != sessionID {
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
	if err := s.StartSession(ctx, u.ID(), ids.New(), tok.tokens, now); err != nil {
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
	}{{u.ID(), phone}, {u.ID(), laptop}, {other.ID(), bobs}} {
		if err := s.StartSession(ctx, c.user, ids.New(), c.tok.tokens, now); err != nil {
			t.Fatal(err)
		}
	}

	if err := s.RevokeAllSessions(ctx, u.ID(), now); err != nil {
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
	if err := s.StartSession(ctx, u.ID(), sessionID, first.tokens, now); err != nil {
		t.Fatal(err)
	}

	second := issue(t, 15*time.Minute, 24*time.Hour)
	res, err := s.RotateRefresh(ctx, token.Hash(first.refresh), second.tokens, now.Add(time.Minute))
	if err != nil || res.Outcome != postgres.Rotated || res.UserID != u.ID() || res.SessionID != sessionID {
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
	if err := s.StartSession(ctx, u.ID(), ids.New(), first.tokens, now); err != nil {
		t.Fatal(err)
	}
	second := issue(t, time.Hour, 24*time.Hour)
	if res, err := s.RotateRefresh(ctx, token.Hash(first.refresh), second.tokens, now); err != nil || res.Outcome != postgres.Rotated {
		t.Fatalf("legitimate rotation: %+v %v", res, err)
	}

	// An attacker (or a buggy client) replays the retired refresh token.
	third := issue(t, time.Hour, 24*time.Hour)
	res, err := s.RotateRefresh(ctx, token.Hash(first.refresh), third.tokens, now.Add(time.Second))
	if err != nil || res.Outcome != postgres.Reused {
		t.Fatalf("reuse must be detected and reported without an error: %+v %v", res, err)
	}

	// The revocation committed: even the legitimate newest tokens are dead.
	if _, _, err := s.Authenticate(ctx, token.Hash(second.access), now.Add(time.Second)); err == nil {
		t.Fatal("after reuse detection the session's access tokens must stop working")
	}
	if res, _ := s.RotateRefresh(ctx, token.Hash(second.refresh), issue(t, time.Hour, time.Hour).tokens, now.Add(time.Second)); res.Outcome != postgres.Invalid {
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
	if err := s.StartSession(ctx, u.ID(), ids.New(), first.tokens, now); err != nil {
		t.Fatal(err)
	}

	const racers = 8
	outcomes := make(chan postgres.RotateOutcome, racers)
	var wg sync.WaitGroup
	for range racers {
		wg.Go(func() {
			res, err := s.RotateRefresh(ctx, token.Hash(first.refresh), issue(t, time.Hour, time.Hour).tokens, now)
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
		if o == postgres.Rotated {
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
	if err := s.StartSession(ctx, u.ID(), ids.New(), first.tokens, now); err != nil {
		t.Fatal(err)
	}

	res, err := s.RotateRefresh(ctx, token.Hash(first.refresh), issue(t, time.Hour, time.Hour).tokens, now.Add(25*time.Hour))
	if err != nil || res.Outcome != postgres.Invalid {
		t.Fatalf("expired: %+v %v", res, err)
	}
	res, err = s.RotateRefresh(ctx, token.Hash("rt_never-issued"), issue(t, time.Hour, time.Hour).tokens, now)
	if err != nil || res.Outcome != postgres.Invalid {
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
	plain, hash, _ := token.New(token.PrefixEmail)
	if err := s.CreateEmailToken(ctx, u.ID(), identity.PurposeVerifyEmail, hash, now.Add(time.Hour), now); err != nil {
		t.Fatal(err)
	}

	if _, err := s.ConsumeEmailToken(ctx, token.Hash(plain), identity.PurposeResetPassword, now); !errs.Is(err, identity.CodeInvalidToken) {
		t.Fatalf("a verification token must not reset a password: %v", err)
	}
	got, err := s.ConsumeEmailToken(ctx, token.Hash(plain), identity.PurposeVerifyEmail, now)
	if err != nil || got != u.ID() {
		t.Fatalf("consume: %v %v", got, err)
	}
	if _, err := s.ConsumeEmailToken(ctx, token.Hash(plain), identity.PurposeVerifyEmail, now); !errs.Is(err, identity.CodeInvalidToken) {
		t.Fatalf("a token must work only once: %v", err)
	}
}

func TestEmailTokensExpireAndANewOneInvalidatesTheOld(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := context.Background()
	u := mustUser(t, s, "alice@example.com", true)

	oldPlain, oldHash, _ := token.New(token.PrefixEmail)
	newPlain, newHash, _ := token.New(token.PrefixEmail)
	if err := s.CreateEmailToken(ctx, u.ID(), identity.PurposeResetPassword, oldHash, now.Add(time.Hour), now); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateEmailToken(ctx, u.ID(), identity.PurposeResetPassword, newHash, now.Add(time.Hour), now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}

	if _, err := s.ConsumeEmailToken(ctx, token.Hash(oldPlain), identity.PurposeResetPassword, now.Add(2*time.Minute)); !errs.Is(err, identity.CodeInvalidToken) {
		t.Fatalf("requesting a new reset link must invalidate the old one: %v", err)
	}
	if _, err := s.ConsumeEmailToken(ctx, token.Hash(newPlain), identity.PurposeResetPassword, now.Add(2*time.Hour)); !errs.Is(err, identity.CodeInvalidToken) {
		t.Fatalf("an expired token must be refused: %v", err)
	}
}

func TestInviteIsBoundToItsEmailAndSingleUse(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := context.Background()
	user := mustUser(t, s, "alice@example.com", true)
	plain, hash, _ := token.New(token.PrefixInvite)
	if err := s.CreateInvite(ctx, "alice@example.com", hash, now.Add(24*time.Hour), now); err != nil {
		t.Fatal(err)
	}

	if err := s.ConsumeInvite(ctx, token.Hash(plain), "mallory@example.com", user.ID(), now); !errs.Is(err, identity.CodeInvalidInvite) {
		t.Fatalf("an invite must only work for the address it was issued to: %v", err)
	}
	if err := s.ConsumeInvite(ctx, token.Hash(plain), "alice@example.com", user.ID(), now.Add(48*time.Hour)); !errs.Is(err, identity.CodeInvalidInvite) {
		t.Fatalf("expired invite: %v", err)
	}
	if err := s.ConsumeInvite(ctx, token.Hash(plain), "alice@example.com", user.ID(), now); err != nil {
		t.Fatalf("valid redemption: %v", err)
	}
	if err := s.ConsumeInvite(ctx, token.Hash(plain), "alice@example.com", user.ID(), now); !errs.Is(err, identity.CodeInvalidInvite) {
		t.Fatalf("a second redemption must fail: %v", err)
	}
}

func TestAtomicallyRollsBackEverythingOnFailure(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := context.Background()
	plain, hash, _ := token.New(token.PrefixInvite)
	if err := s.CreateInvite(ctx, "carol@example.com", hash, now.Add(time.Hour), now); err != nil {
		t.Fatal(err)
	}
	carol := identity.Register(ids.New(), "carol@example.com", "h", true, now)
	errBoom := errors.New("a later step failed")

	err := s.Atomically(ctx, func(tx *postgres.Store) error {
		if err := tx.Create(ctx, carol); err != nil {
			return err
		}
		if err := tx.ConsumeInvite(ctx, token.Hash(plain), "carol@example.com", carol.ID(), now); err != nil {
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
	if err := s.Atomically(ctx, func(tx *postgres.Store) error {
		return tx.ConsumeInvite(ctx, token.Hash(plain), "carol@example.com", ids.New(), now)
	}); errs.Is(err, identity.CodeInvalidInvite) {
		t.Fatal("a failed signup must not burn the invitation")
	}
}
