package service_test

import (
	"context"
	"errors"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/go-backend/internal/identity"
	"example.com/go-backend/internal/identity/repository"
	"example.com/go-backend/internal/identity/service"
	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/ids"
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
	repo   *repository.Repository
	rec    *testutil.EventRecorder
	clock  *clock.Manual
	mail   *mailbox
	hasher *countingHasher
}

func newEnv(t *testing.T, open bool) *env {
	t.Helper()
	pool := testutil.NewDB(t)
	rec := &testutil.EventRecorder{}
	repo := repository.New(pool, rec)
	clk := clock.NewManual(start)
	mail := &mailbox{}
	hasher := &countingHasher{Hasher: password.NewHasher(fastParams(), 4)}
	cfg := service.DefaultConfig()
	cfg.OpenSignup = open
	jobClient := jobs.NewClient()
	if _, err := jobs.New(pool, jobClient, jobs.NewRegistry(), jobs.Config{Log: slog.New(slog.DiscardHandler)}); err != nil {
		t.Fatal(err)
	}
	svc := service.New(repo, hasher, mail, ratelimit.NewPostgres(pool, clk), jobClient, clk, slog.New(slog.DiscardHandler), cfg)
	return &env{pool: pool, svc: svc, repo: repo, rec: rec, clock: clk, mail: mail, hasher: hasher}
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

func TestInviteOnlySignupFlow(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	ctx := context.Background()

	if err := e.svc.Signup(ctx, service.SignupInput{Email: "ann@example.com", Password: goodPassword}); code(err) != identity.CodeInvalidInvite {
		t.Fatalf("signup without an invite: %v", err)
	}
	if err := e.svc.Signup(ctx, service.SignupInput{Email: "ann@example.com", Password: goodPassword, InviteCode: "iv_nope"}); code(err) != identity.CodeInvalidInvite {
		t.Fatalf("signup with a junk invite: %v", err)
	}

	invite, _, err := e.svc.CreateInvite(ctx, "ann@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Signup(ctx, service.SignupInput{Email: "mallory@example.com", Password: goodPassword, InviteCode: invite}); code(err) != identity.CodeInvalidInvite {
		t.Fatalf("an invite must be bound to its address: %v", err)
	}
	if err := e.svc.Signup(ctx, service.SignupInput{Email: "Ann@Example.com", Password: goodPassword, InviteCode: invite}); err != nil {
		t.Fatalf("valid signup: %v", err)
	}

	// The invitation proved the address, so the account can sign in at once.
	sess := mustLogin(t, e, "ann@example.com")
	if !e.authenticated(sess) {
		t.Fatal("the new session must authenticate")
	}
	if len(e.mail.all()) != 0 {
		t.Fatalf("an invited signup needs no verification email: %+v", e.mail.all())
	}
}

func TestOpenSignupRequiresEmailVerification(t *testing.T) {
	t.Parallel()
	e := newEnv(t, true)
	ctx := context.Background()

	if err := e.svc.Signup(ctx, service.SignupInput{Email: "bea@example.com", Password: goodPassword}); err != nil {
		t.Fatal(err)
	}
	msgs := e.mail.all()
	if len(msgs) != 1 || msgs[0].To != "bea@example.com" {
		t.Fatalf("expected one verification email: %+v", msgs)
	}

	if _, err := e.login(t, "bea@example.com", "wrong password entirely"); code(err) != identity.CodeInvalidCredentials {
		t.Fatalf("a wrong password must not reveal that the account is unverified: %v", code(err))
	}
	if _, err := e.login(t, "bea@example.com", goodPassword); code(err) != identity.CodeEmailNotVerified {
		t.Fatalf("right password, unverified email: %v", code(err))
	}

	if err := e.verify(t, e.mail.lastToken(t, "bea@example.com"), goodPassword); err != nil {
		t.Fatal(err)
	}
	mustLogin(t, e, "bea@example.com")
}

func TestSignupForAnExistingAddressIsIndistinguishableFromSuccess(t *testing.T) {
	t.Parallel()
	for _, open := range []bool{true, false} {
		e := newEnv(t, open)
		ctx := context.Background()
		e.register(t, "cat@example.com")

		cmd := service.SignupInput{Email: "cat@example.com", Password: "a different long password"}
		if !open {
			invite, _, _ := e.svc.CreateInvite(ctx, "cat@example.com")
			cmd.InviteCode = invite
		}
		if err := e.svc.Signup(ctx, cmd); err != nil {
			t.Fatalf("open=%v: a duplicate signup must look like success, got %v", open, err)
		}
		if _, err := e.login(t, "cat@example.com", cmd.Password); err == nil {
			t.Fatalf("open=%v: a duplicate signup must not change the existing password", open)
		}
		mustLogin(t, e, "cat@example.com")
	}
}

func TestSignupValidatesInputBeforeAnythingElse(t *testing.T) {
	t.Parallel()
	e := newEnv(t, true)
	ctx := context.Background()

	if err := e.svc.Signup(ctx, service.SignupInput{Email: "not-an-email", Password: goodPassword}); code(err) != identity.CodeInvalidEmail {
		t.Fatalf("bad email: %v", code(err))
	}
	if err := e.svc.Signup(ctx, service.SignupInput{Email: "dan@example.com", Password: "short"}); code(err) != identity.CodeWeakPassword {
		t.Fatalf("weak password: %v", code(err))
	}
	if e.hasher.hashes != 0 {
		t.Fatal("invalid input must be rejected before any expensive hashing")
	}
}

func TestMailerOutageDoesNotFailSignup(t *testing.T) {
	t.Parallel()
	e := newEnv(t, true)
	e.mail.fail = errors.New("smtp: connection refused")

	if err := e.svc.Signup(context.Background(), service.SignupInput{Email: "eve@example.com", Password: goodPassword}); err != nil {
		t.Fatalf("a mail outage must not fail signup: %v", err)
	}
}

// ------------------------------------------------------------------- login

func TestEveryLoginFailureLooksTheSame(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	e.register(t, "fay@example.com")

	_, wrongPassword := e.login(t, "fay@example.com", "not the password at all")
	_, unknownEmail := e.login(t, "nobody@example.com", goodPassword)
	_, malformedEmail := e.login(t, "###", goodPassword)

	for name, err := range map[string]error{"wrong password": wrongPassword, "unknown email": unknownEmail, "malformed email": malformedEmail} {
		got, ok := errs.As(err)
		if !ok || got.Code != identity.CodeInvalidCredentials || got.Message != identity.ErrInvalidCredentials.Message || got.Kind != errs.KindUnauthenticated {
			t.Errorf("%s: %+v", name, err)
		}
	}
}

func TestUnknownAccountsCostTheSameHashingWorkAsRealOnes(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	e.register(t, "gus@example.com")
	hashesBefore := e.hasher.hashes

	_, _ = e.login(t, "gus@example.com", "wrong password here")
	realVerifies := e.hasher.verifies
	_, _ = e.login(t, "unknown@example.com", "wrong password here")
	_, _ = e.login(t, "###", "wrong password here")

	if realVerifies != 1 || e.hasher.dummies != 2 {
		t.Fatalf("verifies=%d dummies=%d: unknown and malformed emails must each burn one dummy verification", realVerifies, e.hasher.dummies)
	}
	if e.hasher.hashes != hashesBefore {
		t.Fatal("login must not hash anything for a failed attempt")
	}
}

func TestLockoutBacksOffAndEventuallyExpires(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	e.register(t, "hal@example.com")

	for range 5 {
		_, _ = e.login(t, "hal@example.com", "guess guess guess guess")
	}

	// Locked: even the correct password is refused, with the same generic error.
	_, err := e.login(t, "hal@example.com", goodPassword)
	if code(err) != identity.CodeInvalidCredentials {
		t.Fatalf("during the backoff window: %v", code(err))
	}
	verifiesDuringLock := e.hasher.verifies
	_, _ = e.login(t, "hal@example.com", goodPassword)
	if e.hasher.verifies != verifiesDuringLock {
		t.Fatal("a locked account must not even check the password: no oracle for guessers")
	}

	e.clock.Advance(61 * time.Second)
	mustLogin(t, e, "hal@example.com")

	// Success cleared the counter: four more failures do not lock again.
	for range 4 {
		_, _ = e.login(t, "hal@example.com", "guess guess guess guess")
	}
	mustLogin(t, e, "hal@example.com")
}

func TestLoginUpgradesWeakerStoredHashes(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	ctx := context.Background()
	// An account created under older, weaker parameters.
	weak := password.NewHasher(password.Params{MemoryKiB: 32, Time: 1, Threads: 1, KeyLen: 32, SaltLen: 16}, 1)
	oldHash, _ := weak.Hash(ctx, goodPassword)
	user := identity.NewUser(ids.New(), "ivy@example.com", oldHash, true, start)
	if err := e.repo.Create(ctx, user); err != nil {
		t.Fatal(err)
	}

	mustLogin(t, e, "ivy@example.com")

	got, _ := e.repo.FindByEmail(ctx, "ivy@example.com")
	if got.PasswordHash == oldHash || !strings.Contains(got.PasswordHash, "m=64,") {
		t.Fatalf("the stored hash must be upgraded to the current parameters: %s", got.PasswordHash)
	}
	mustLogin(t, e, "ivy@example.com") // and still works
}

// ----------------------------------------------------------------- sessions

func TestRefreshRotatesAndReplayRevokesTheSession(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	ctx := context.Background()
	e.register(t, "jay@example.com")
	first := mustLogin(t, e, "jay@example.com")

	second, err := e.svc.Refresh(ctx, first.RefreshToken)
	if err != nil || second.RefreshToken == first.RefreshToken || second.AccessToken == first.AccessToken {
		t.Fatalf("refresh: %+v %v", second, err)
	}
	if !e.authenticated(second) {
		t.Fatal("the refreshed access token must work")
	}

	// Replaying the retired refresh token is a theft signal.
	if _, err := e.svc.Refresh(ctx, first.RefreshToken); code(err) != identity.CodeInvalidRefresh {
		t.Fatalf("replay: %v", code(err))
	}
	if e.authenticated(second) {
		t.Fatal("after a replay the whole session, including its newest tokens, must be revoked")
	}
	if _, err := e.svc.Refresh(ctx, second.RefreshToken); code(err) != identity.CodeInvalidRefresh {
		t.Fatalf("the newest refresh token must be dead too: %v", code(err))
	}
}

func TestRefreshRejectsJunkAndExpiredTokens(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	ctx := context.Background()
	e.register(t, "kim@example.com")
	sess := mustLogin(t, e, "kim@example.com")

	for _, junk := range []string{"", "rt_short", sess.AccessToken, strings.Repeat("x", 60)} {
		if _, err := e.svc.Refresh(ctx, junk); code(err) != identity.CodeInvalidRefresh {
			t.Errorf("junk %q: %v", junk, code(err))
		}
	}
	e.clock.Advance(31 * 24 * time.Hour)
	if _, err := e.svc.Refresh(ctx, sess.RefreshToken); code(err) != identity.CodeInvalidRefresh {
		t.Fatalf("expired refresh token: %v", code(err))
	}
}

func TestAccessTokensExpireAndJunkIsRejected(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	e.register(t, "lee@example.com")
	sess := mustLogin(t, e, "lee@example.com")

	if !e.authenticated(sess) {
		t.Fatal("fresh token")
	}
	for _, junk := range []string{"", "at_junk", sess.RefreshToken, "Bearer " + sess.AccessToken} {
		if _, err := e.svc.Authenticate(context.Background(), junk); code(err) != errs.CodeUnauthenticated {
			t.Errorf("junk %q: %v", junk, code(err))
		}
	}
	e.clock.Advance(15 * time.Minute)
	if e.authenticated(sess) {
		t.Fatal("an access token must expire after 15 minutes")
	}
}

func TestLogoutEndsOnlyTheCurrentSessionAndLogoutAllEndsEverything(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	ctx := context.Background()
	e.register(t, "max@example.com")
	phone, laptop := mustLogin(t, e, "max@example.com"), mustLogin(t, e, "max@example.com")

	p, _ := e.svc.Authenticate(ctx, phone.AccessToken)
	if err := e.svc.Logout(ctx, p.SessionID); err != nil {
		t.Fatal(err)
	}
	if e.authenticated(phone) || !e.authenticated(laptop) {
		t.Fatal("logout must end only the current session")
	}

	l, _ := e.svc.Authenticate(ctx, laptop.AccessToken)
	if err := e.svc.LogoutAll(ctx, l.UserID); err != nil {
		t.Fatal(err)
	}
	if e.authenticated(laptop) {
		t.Fatal("logout-all must end every session")
	}
}

// ------------------------------------------------------------- passwords

func TestChangePasswordRevokesEverySessionAndNeedsTheCurrentPassword(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	ctx := context.Background()
	e.register(t, "nat@example.com")
	sess := mustLogin(t, e, "nat@example.com")
	me, _ := e.svc.Authenticate(ctx, sess.AccessToken)

	err := e.svc.ChangePassword(ctx, me.UserID, service.ChangePasswordInput{CurrentPassword: "definitely not it", NewPassword: "a brand new passphrase"})
	if code(err) != identity.CodeWrongPassword {
		t.Fatalf("wrong current password: %v", code(err))
	}
	if !e.authenticated(sess) {
		t.Fatal("a failed change must not end the session")
	}
	if err := e.svc.ChangePassword(ctx, me.UserID, service.ChangePasswordInput{CurrentPassword: goodPassword, NewPassword: "short"}); code(err) != identity.CodeWeakPassword {
		t.Fatalf("weak new password: %v", code(err))
	}

	if err := e.svc.ChangePassword(ctx, me.UserID, service.ChangePasswordInput{CurrentPassword: goodPassword, NewPassword: "a brand new passphrase"}); err != nil {
		t.Fatal(err)
	}
	if e.authenticated(sess) {
		t.Fatal("changing the password must end every session")
	}
	if _, err := e.login(t, "nat@example.com", goodPassword); err == nil {
		t.Fatal("the old password must stop working")
	}
	if _, err := e.login(t, "nat@example.com", "a brand new passphrase"); err != nil {
		t.Fatalf("the new password must work: %v", err)
	}
}

func TestGuessingTheCurrentPasswordCountsTowardLockout(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	ctx := context.Background()
	e.register(t, "oli@example.com")
	sess := mustLogin(t, e, "oli@example.com")
	me, _ := e.svc.Authenticate(ctx, sess.AccessToken)

	for range 5 {
		_ = e.svc.ChangePassword(ctx, me.UserID, service.ChangePasswordInput{CurrentPassword: "guessing wildly", NewPassword: "another long passphrase"})
	}

	if _, err := e.login(t, "oli@example.com", goodPassword); code(err) != identity.CodeInvalidCredentials {
		t.Fatalf("a thief with a stolen token must not be able to brute-force the password unthrottled: %v", code(err))
	}
}

func TestPasswordResetFlow(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	ctx := context.Background()
	e.register(t, "pam@example.com")
	sess := mustLogin(t, e, "pam@example.com")

	// Unknown and malformed addresses get the same silent success and send nothing.
	for _, addr := range []string{"nobody@example.com", "garbage"} {
		if err := e.svc.RequestPasswordReset(ctx, addr); err != nil {
			t.Fatalf("%s: %v", addr, err)
		}
		_ = e.svc.HandlePasswordReset(ctx, addr) // the worker: quiet no-op for unknown or malformed
	}
	if len(e.mail.all()) != 0 {
		t.Fatalf("no email may be sent for unknown addresses: %+v", e.mail.all())
	}

	e.requestReset(t, "pam@example.com")
	tok := e.mail.lastToken(t, "pam@example.com")

	// A policy failure must not burn the link.
	if err := e.svc.ConfirmPasswordReset(ctx, service.ConfirmPasswordResetInput{Token: tok, NewPassword: "short"}); code(err) != identity.CodeWeakPassword {
		t.Fatalf("weak password: %v", code(err))
	}
	if err := e.svc.ConfirmPasswordReset(ctx, service.ConfirmPasswordResetInput{Token: tok, NewPassword: "pam@example.com"}); code(err) != identity.CodeWeakPassword {
		t.Fatalf("password equal to the email: %v", code(err))
	}
	if err := e.svc.ConfirmPasswordReset(ctx, service.ConfirmPasswordResetInput{Token: tok, NewPassword: "a fresh strong passphrase"}); err != nil {
		t.Fatalf("reset: %v", err)
	}

	if e.authenticated(sess) {
		t.Fatal("a reset must end every existing session")
	}
	if _, err := e.login(t, "pam@example.com", "a fresh strong passphrase"); err != nil {
		t.Fatalf("the new password must work: %v", err)
	}
	if err := e.svc.ConfirmPasswordReset(ctx, service.ConfirmPasswordResetInput{Token: tok, NewPassword: "yet another passphrase"}); code(err) != identity.CodeInvalidToken {
		t.Fatalf("a reset link must work only once: %v", code(err))
	}
}

func TestResetLinksExpireAndNewRequestsSupersedeOldOnes(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	ctx := context.Background()
	e.register(t, "quin@example.com")

	e.requestReset(t, "quin@example.com")
	older := e.mail.lastToken(t, "quin@example.com")
	e.clock.Advance(time.Minute)
	e.requestReset(t, "quin@example.com")
	newer := e.mail.lastToken(t, "quin@example.com")

	if err := e.svc.ConfirmPasswordReset(ctx, service.ConfirmPasswordResetInput{Token: older, NewPassword: "a fresh strong passphrase"}); code(err) != identity.CodeInvalidToken {
		t.Fatalf("an older link must stop working once a newer one exists: %v", code(err))
	}
	e.clock.Advance(2 * time.Hour)
	if err := e.svc.ConfirmPasswordReset(ctx, service.ConfirmPasswordResetInput{Token: newer, NewPassword: "a fresh strong passphrase"}); code(err) != identity.CodeInvalidToken {
		t.Fatalf("an expired link: %v", code(err))
	}
}

func TestVerificationTokenCannotResetAPassword(t *testing.T) {
	t.Parallel()
	e := newEnv(t, true)
	ctx := context.Background()
	if err := e.svc.Signup(ctx, service.SignupInput{Email: "rex@example.com", Password: goodPassword}); err != nil {
		t.Fatal(err)
	}
	verifyToken := e.mail.lastToken(t, "rex@example.com")

	err := e.svc.ConfirmPasswordReset(ctx, service.ConfirmPasswordResetInput{Token: verifyToken, NewPassword: "attacker chosen passphrase"})
	if code(err) != identity.CodeInvalidToken {
		t.Fatalf("tokens are purpose-bound: %v", code(err))
	}
}

func TestVerifyEmailRejectsJunk(t *testing.T) {
	t.Parallel()
	e := newEnv(t, true)
	for _, junk := range []string{"", "et_short", "garbage"} {
		if err := e.verify(t, junk, goodPassword); code(err) != identity.CodeInvalidToken {
			t.Errorf("%q: %v", junk, code(err))
		}
	}
}

func TestInviteModeSignupDoesNotRevealRegisteredAddresses(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	ctx := context.Background()
	e.register(t, "taken@example.com")
	bogus := "iv_" + strings.Repeat("A", 43) // well-formed, never issued

	existing := e.svc.Signup(ctx, service.SignupInput{Email: "taken@example.com", Password: goodPassword, InviteCode: bogus})
	fresh := e.svc.Signup(ctx, service.SignupInput{Email: "free@example.com", Password: goodPassword, InviteCode: bogus})

	if code(existing) != identity.CodeInvalidInvite || code(fresh) != identity.CodeInvalidInvite {
		t.Fatalf("a bad invite must fail the same way for a taken and a free address: %q vs %q", code(existing), code(fresh))
	}
}

func TestSignupWithAValidInviteForATakenAddressDoesNotBurnTheInvite(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	ctx := context.Background()
	e.register(t, "dup@example.com")
	invite, _, _ := e.svc.CreateInvite(ctx, "dup@example.com")

	if err := e.svc.Signup(ctx, service.SignupInput{Email: "dup@example.com", Password: goodPassword, InviteCode: invite}); err != nil {
		t.Fatalf("looks like success: %v", err)
	}
	var used int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM invites WHERE used_at IS NOT NULL`).Scan(&used); err != nil {
		t.Fatal(err)
	}
	if used != 0 {
		t.Fatal("a signup that creates nothing must not consume the invitation")
	}
}

func TestChangePasswordHonoursTheLoginLockout(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	ctx := context.Background()
	e.register(t, "lock@example.com")
	sess := mustLogin(t, e, "lock@example.com")
	me, _ := e.svc.Authenticate(ctx, sess.AccessToken)

	for range 5 {
		_ = e.svc.ChangePassword(ctx, me.UserID, service.ChangePasswordInput{CurrentPassword: "wrong guess here", NewPassword: "another long passphrase"})
	}
	verifies := e.hasher.verifies

	// Locked: even the correct current password is refused, and it is not even checked.
	err := e.svc.ChangePassword(ctx, me.UserID, service.ChangePasswordInput{CurrentPassword: goodPassword, NewPassword: "another long passphrase"})
	if code(err) != identity.CodeWrongPassword {
		t.Fatalf("a locked account must refuse a password change: %v", code(err))
	}
	if e.hasher.verifies != verifies {
		t.Fatal("a locked account must not verify guesses: no password oracle")
	}

	e.clock.Advance(2 * time.Minute)
	if err := e.svc.ChangePassword(ctx, me.UserID, service.ChangePasswordInput{CurrentPassword: goodPassword, NewPassword: "another long passphrase"}); err != nil {
		t.Fatalf("after the window the change works: %v", err)
	}
}

func TestRepeatSignupForAnUnverifiedAddressReplacesThePendingPasswordAndResendsTheLink(t *testing.T) {
	t.Parallel()
	e := newEnv(t, true)
	ctx := context.Background()

	// A squatter registers the victim's address with a password they know.
	if err := e.svc.Signup(ctx, service.SignupInput{Email: "vic@example.com", Password: "the squatters long password"}); err != nil {
		t.Fatal(err)
	}
	first := e.mail.lastToken(t, "vic@example.com")

	// The real owner signs up with their own password.
	if err := e.svc.Signup(ctx, service.SignupInput{Email: "vic@example.com", Password: goodPassword}); err != nil {
		t.Fatal(err)
	}
	second := e.mail.lastToken(t, "vic@example.com")
	if second == first {
		t.Fatal("a repeat signup must send a fresh link")
	}

	if err := e.verify(t, first, goodPassword); code(err) != identity.CodeInvalidToken {
		t.Fatalf("the earlier link must be dead: %v", code(err))
	}
	if err := e.verify(t, second, goodPassword); err != nil {
		t.Fatal(err)
	}
	if _, err := e.login(t, "vic@example.com", "the squatters long password"); err == nil {
		t.Fatal("the squatter's password must not survive the owner's signup")
	}
	mustLogin(t, e, "vic@example.com")
}

func TestRepeatSignupForAVerifiedAddressChangesNothing(t *testing.T) {
	t.Parallel()
	e := newEnv(t, true)
	ctx := context.Background()
	e.register(t, "real@example.com")
	before := len(e.mail.all())

	if err := e.svc.Signup(ctx, service.SignupInput{Email: "real@example.com", Password: "an attackers long password"}); err != nil {
		t.Fatal(err)
	}

	if len(e.mail.all()) != before {
		t.Fatal("no email may be sent for an existing verified account")
	}
	if _, err := e.login(t, "real@example.com", "an attackers long password"); err == nil {
		t.Fatal("an existing account's password must never be replaced by a signup")
	}
	mustLogin(t, e, "real@example.com")
}

func TestVerificationRequiresTheSignupPasswordSoASquatterCannotHaveTheOwnerActivateTheirAccount(t *testing.T) {
	t.Parallel()
	e := newEnv(t, true)
	ctx := context.Background()

	// A squatter registers the victim's address with a password only they know.
	if err := e.svc.Signup(ctx, service.SignupInput{Email: "victim@example.com", Password: "the squatters long password"}); err != nil {
		t.Fatal(err)
	}
	link := e.mail.lastToken(t, "victim@example.com")

	// The victim clicks the link and, not knowing that password, cannot complete it.
	if err := e.verify(t, link, goodPassword); code(err) != identity.CodePasswordMismatch {
		t.Fatalf("verifying with a password other than the signup one: %v", code(err))
	}
	if _, err := e.login(t, "victim@example.com", "the squatters long password"); code(err) != identity.CodeEmailNotVerified {
		t.Fatalf("the squatter's account must stay unusable: %v", code(err))
	}

	// The wrong password did not burn the link; the genuine signer can still use it.
	if err := e.verify(t, link, "the squatters long password"); err != nil {
		t.Fatalf("the link must survive a wrong password: %v", err)
	}
}

func TestLoginAttemptsPerAddressAreLimitedForKnownAndUnknownAddressesAlike(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	e.register(t, "known@example.com")

	for _, addr := range []string{"known@example.com", "unknown@example.com"} {
		for range 20 {
			_, _ = e.login(t, addr, "guess guess guess guess")
		}
	}
	// Past the budget even the correct password is refused, with the usual generic error.
	if _, err := e.login(t, "known@example.com", goodPassword); code(err) != identity.CodeInvalidCredentials {
		t.Fatalf("over the per-address budget: %v", code(err))
	}

	e.clock.Advance(16 * time.Minute)
	e.clock.Advance(0)
	// (the account backoff also expired by now; the budget is a fresh window)
	if _, err := e.login(t, "known@example.com", goodPassword); err != nil {
		t.Fatalf("the budget resets with the window: %v", err)
	}
}

func TestPasswordResetRequestsAreQueuedAndThrottledPerAddress(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	ctx := context.Background()

	for range 6 {
		if err := e.svc.RequestPasswordReset(ctx, "flood@example.com"); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.svc.RequestPasswordReset(ctx, "someone-else@example.com"); err != nil {
		t.Fatal(err)
	}

	var jobsForFlood, jobsTotal int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM river_job WHERE kind = 'identity.password_reset' AND args->>'email' = 'flood@example.com'`).Scan(&jobsForFlood); err != nil {
		t.Fatal(err)
	}
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM river_job WHERE kind = 'identity.password_reset'`).Scan(&jobsTotal); err != nil {
		t.Fatal(err)
	}
	if jobsForFlood != 3 || jobsTotal != 4 {
		t.Fatalf("jobs for the flooded address = %d (want 3, the budget), total = %d (want 4)", jobsForFlood, jobsTotal)
	}
	if len(e.mail.all()) != 0 {
		t.Fatal("the request itself must send nothing: delivery happens in the worker")
	}
}
