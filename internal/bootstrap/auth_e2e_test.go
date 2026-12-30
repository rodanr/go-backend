package bootstrap_test

// End-to-end tests of the authentication flows through the real HTTP API.

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"example.com/go-backend/internal/bootstrap"
	identitydomain "example.com/go-backend/internal/features/identity/domain"
	"example.com/go-backend/internal/gen/apiclient"
	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/testutil"
)

func str(s string) *string { return &s }

func loginBody(email, pw string) apiclient.LoginJSONRequestBody {
	return apiclient.LoginJSONRequestBody{Email: email, Password: str(pw)}
}

func TestSignupWithInviteThenFullSessionLifecycle(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	anon := e.as("")

	invite, _, err := e.admin.CreateInvite(ctx, "carol@example.com")
	if err != nil {
		t.Fatal(err)
	}
	signup, err := anon.SignupWithResponse(ctx, apiclient.SignupJSONRequestBody{
		Email: "carol@example.com", Password: str(testPassword), InviteCode: str(invite),
	})
	if err != nil || signup.StatusCode() != http.StatusAccepted {
		t.Fatalf("signup: %v status=%d body=%s", err, signup.StatusCode(), signup.Body)
	}

	login, err := anon.LoginWithResponse(ctx, loginBody("carol@example.com", testPassword))
	if err != nil || login.JSON200 == nil {
		t.Fatalf("login: %v %d %s", err, login.StatusCode(), login.Body)
	}
	pair := *login.JSON200
	if pair.TokenType != apiclient.Bearer || pair.AccessToken == "" || pair.RefreshToken == "" {
		t.Fatalf("token pair = %+v", pair)
	}

	// The access token reaches a secured route.
	e.tokens["carol"] = pair.AccessToken
	me, _ := e.as("carol").GetMeWithResponse(ctx)
	if me.JSON200 == nil || me.JSON200.Email != "carol@example.com" || !me.JSON200.EmailVerified {
		t.Fatalf("me: %d %s", me.StatusCode(), me.Body)
	}

	// Refresh rotates the pair; replaying the old refresh token ends the session.
	next, _ := anon.RefreshSessionWithResponse(ctx, apiclient.RefreshInput{RefreshToken: pair.RefreshToken})
	if next.JSON200 == nil || next.JSON200.RefreshToken == pair.RefreshToken {
		t.Fatalf("refresh: %d %s", next.StatusCode(), next.Body)
	}
	e.tokens["carol-2"] = next.JSON200.AccessToken
	if res, _ := e.as("carol-2").GetMeWithResponse(ctx); res.JSON200 == nil {
		t.Fatalf("the refreshed access token must work: %d", res.StatusCode())
	}
	replay, _ := anon.RefreshSessionWithResponse(ctx, apiclient.RefreshInput{RefreshToken: pair.RefreshToken})
	if replay.StatusCode() != http.StatusUnauthorized || problemCode(replay.ApplicationproblemJSON401) != identitydomain.CodeInvalidRefresh {
		t.Fatalf("replay: %d %s", replay.StatusCode(), replay.Body)
	}
	if res, _ := e.as("carol-2").GetMeWithResponse(ctx); res.StatusCode() != http.StatusUnauthorized {
		t.Fatalf("after a replay the whole session must be dead, got %d", res.StatusCode())
	}
}

func TestLogoutEndsOnlyThatSession(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	e.tokens["alice-phone"] = e.signInAgain("alice@example.com")

	if res, _ := e.as("alice-phone").LogoutWithResponse(ctx); res.StatusCode() != http.StatusNoContent {
		t.Fatalf("logout: %d %s", res.StatusCode(), res.Body)
	}
	if res, _ := e.as("alice-phone").GetMeWithResponse(ctx); res.StatusCode() != http.StatusUnauthorized {
		t.Fatalf("the logged-out token must stop working, got %d", res.StatusCode())
	}
	if res, _ := e.as("alice-token").GetMeWithResponse(ctx); res.JSON200 == nil {
		t.Fatalf("another session of the same user must survive: %d", res.StatusCode())
	}

	if res, _ := e.as("alice-token").LogoutAllWithResponse(ctx); res.StatusCode() != http.StatusNoContent {
		t.Fatalf("logout-all: %d", res.StatusCode())
	}
	if res, _ := e.as("alice-token").GetMeWithResponse(ctx); res.StatusCode() != http.StatusUnauthorized {
		t.Fatalf("logout-all must end every session, got %d", res.StatusCode())
	}
}

// signInAgain opens a second session for an existing account.
func (e *env) signInAgain(email string) string {
	e.t.Helper()
	res, err := e.as("").LoginWithResponse(context.Background(), loginBody(email, testPassword))
	if err != nil || res.JSON200 == nil {
		e.t.Fatalf("login %s: %v %d %s", email, err, res.StatusCode(), res.Body)
	}
	return res.JSON200.AccessToken
}

func TestCredentialFailuresAreIdenticalOverTheWire(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	anon := e.as("")

	wrong, _ := anon.LoginWithResponse(ctx, loginBody("alice@example.com", "definitely not the password"))
	unknown, _ := anon.LoginWithResponse(ctx, loginBody("nobody@example.com", "definitely not the password"))

	for name, res := range map[string]*apiclient.LoginResponse{"wrong password": wrong, "unknown email": unknown} {
		if res.StatusCode() != http.StatusUnauthorized || res.ApplicationproblemJSON401 == nil ||
			res.ApplicationproblemJSON401.Code != identitydomain.CodeInvalidCredentials {
			t.Errorf("%s: %d %s", name, res.StatusCode(), res.Body)
		}
	}
	if wrong.ApplicationproblemJSON401.Detail == nil || unknown.ApplicationproblemJSON401.Detail == nil ||
		*wrong.ApplicationproblemJSON401.Detail != *unknown.ApplicationproblemJSON401.Detail {
		t.Fatal("the two failures must be byte-for-byte indistinguishable in their detail")
	}
}

func TestSignupWithoutAValidInviteIsRefused(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	res, _ := e.as("").SignupWithResponse(context.Background(), apiclient.SignupJSONRequestBody{
		Email: "mallory@example.com", Password: str(testPassword),
	})
	if res.StatusCode() != http.StatusForbidden {
		t.Fatalf("status = %d: invite-only is the default, open signup must be opted into", res.StatusCode())
	}
}

func TestSecuredRoutesRejectUnauthenticatedAndGarbageTokens(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()

	for _, token := range []string{"", "at_not-a-real-token-but-the-right-shape-xxxxxxxxxxxxxxxxxx", "garbage"} {
		res, _ := e.as(token).GetMeWithResponse(ctx)
		if res.StatusCode() != http.StatusUnauthorized {
			t.Errorf("token %q: status %d", token, res.StatusCode())
		}
	}
	// Change-password needs authentication too, and the body shape must not matter first.
	res, _ := e.as("").ChangePasswordWithResponse(ctx, apiclient.ChangePasswordJSONRequestBody{
		CurrentPassword: str("x"), NewPassword: str("y"),
	})
	if res.StatusCode() != http.StatusUnauthorized {
		t.Fatalf("anonymous change-password: %d", res.StatusCode())
	}
}

func TestChangePasswordEndsSessionsAndTheNewPasswordWorks(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	newPassword := "an entirely new passphrase"

	if res, _ := e.as("alice-token").ChangePasswordWithResponse(ctx, apiclient.ChangePasswordJSONRequestBody{
		CurrentPassword: str("not my password"), NewPassword: str(newPassword),
	}); res.StatusCode() != http.StatusUnprocessableEntity || problemCode(res.ApplicationproblemJSON422) != identitydomain.CodeWrongPassword {
		t.Fatalf("wrong current password: %d %s", res.StatusCode(), res.Body)
	}
	if res, _ := e.as("alice-token").ChangePasswordWithResponse(ctx, apiclient.ChangePasswordJSONRequestBody{
		CurrentPassword: str(testPassword), NewPassword: str(newPassword),
	}); res.StatusCode() != http.StatusNoContent {
		t.Fatalf("change: %d %s", res.StatusCode(), res.Body)
	}

	if res, _ := e.as("alice-token").GetMeWithResponse(ctx); res.StatusCode() != http.StatusUnauthorized {
		t.Fatalf("every session must end after a password change, got %d", res.StatusCode())
	}
	if res, _ := e.as("").LoginWithResponse(ctx, loginBody("alice@example.com", testPassword)); res.StatusCode() != http.StatusUnauthorized {
		t.Fatal("the old password must stop working")
	}
	if res, _ := e.as("").LoginWithResponse(ctx, loginBody("alice@example.com", newPassword)); res.JSON200 == nil {
		t.Fatal("the new password must work")
	}
}

func TestPasswordResetRequestNeverRevealsAccounts(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()

	for _, email := range []string{"alice@example.com", "nobody@example.com", "garbage"} {
		res, _ := e.as("").RequestPasswordResetWithResponse(ctx, apiclient.PasswordResetRequest{Email: email})
		if res.StatusCode() != http.StatusAccepted {
			t.Errorf("%s: status %d, want an identical 202", email, res.StatusCode())
		}
	}
	bad, _ := e.as("").ConfirmPasswordResetWithResponse(ctx, apiclient.PasswordResetConfirm{Token: "et_junk", NewPassword: str("a brand new passphrase")})
	if bad.StatusCode() != http.StatusUnprocessableEntity || problemCode(bad.ApplicationproblemJSON422) != identitydomain.CodeInvalidToken {
		t.Fatalf("junk reset token: %d %s", bad.StatusCode(), bad.Body)
	}
}

func TestAuthEndpointsAreRateLimitedPerClient(t *testing.T) {
	t.Parallel()
	// The limiter counts per wall-clock minute. Pin its clock to one minute so the
	// test cannot straddle a window boundary and see the counter reset mid-way.
	pinned := clock.Fixed(time.Now().UTC().Truncate(time.Minute))
	e := newEnvWith(t, map[string]string{"AUTH_RATE_LIMIT": "8"}, false, bootstrap.WithClock(pinned))
	ctx := context.Background()
	anon := e.as("")

	statuses := map[int]int{}
	// The harness already spent 2 of the 8 on signing in alice and bob.
	for range 9 {
		res, err := anon.LoginWithResponse(ctx, loginBody("nobody@example.com", "whatever password"))
		if err != nil {
			t.Fatal(err)
		}
		statuses[res.StatusCode()]++
		if res.StatusCode() == http.StatusTooManyRequests {
			if problemCode(res.ApplicationproblemJSON429) != errs.CodeRateLimited || res.HTTPResponse.Header.Get("Retry-After") == "" {
				t.Fatalf("429 must be a problem with Retry-After: %s", res.Body)
			}
		}
	}
	if statuses[http.StatusUnauthorized] != 6 || statuses[http.StatusTooManyRequests] != 3 {
		t.Fatalf("statuses = %v, want 6 attempts then 3 throttled", statuses)
	}

	// Throttling is for credential endpoints only: the rest of the API is unaffected.
	if res, _ := e.as("alice-token").ListNotesWithResponse(ctx, &apiclient.ListNotesParams{}); res.StatusCode() != http.StatusOK {
		t.Fatalf("notes must not be rate limited by auth attempts: %d", res.StatusCode())
	}
}

var emailToken = regexp.MustCompile(`et_[A-Za-z0-9_-]{43}`)

// eventually waits for something the job queue does.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	testutil.Eventually(t, what, cond)
}

func TestOpenSignupDeliversEmailThroughTheJobQueueAndFillsTheAuditLog(t *testing.T) {
	t.Parallel()
	e := newJobsEnv(t, map[string]string{"SIGNUP_MODE": "open"})
	ctx := context.Background()
	anon := e.as("")

	signup, err := anon.SignupWithResponse(ctx, apiclient.SignupJSONRequestBody{
		Email: "dora@example.com", Password: str(testPassword),
	})
	if err != nil || signup.StatusCode() != http.StatusAccepted {
		t.Fatalf("signup: %v %d %s", err, signup.StatusCode(), signup.Body)
	}

	// Signup returned immediately; the email arrives via the River worker.
	var token string
	eventually(t, "the verification email", func() bool {
		for _, m := range e.mail.Sent() {
			if m.To == "dora@example.com" {
				token = emailToken.FindString(m.Text)
			}
		}
		return token != ""
	})

	if res, _ := anon.LoginWithResponse(ctx, loginBody("dora@example.com", testPassword)); res.StatusCode() != http.StatusForbidden {
		t.Fatalf("an unverified account must not sign in: %d %s", res.StatusCode(), res.Body)
	}
	if res, _ := anon.VerifyEmailWithResponse(ctx, apiclient.VerifyEmailInput{Token: token, Password: str(testPassword)}); res.StatusCode() != http.StatusNoContent {
		t.Fatalf("verify: %d %s", res.StatusCode(), res.Body)
	}
	if res, _ := anon.LoginWithResponse(ctx, loginBody("dora@example.com", testPassword)); res.JSON200 == nil {
		t.Fatalf("login after verification: %d %s", res.StatusCode(), res.Body)
	}

	// The audit log is written by an event subscriber, not inline in the requests.
	eventually(t, "audit entries", func() bool {
		rows, err := e.pool.Query(ctx, `
			SELECT event_type FROM auth_audit_log
			WHERE user_id = (SELECT id FROM users WHERE email = 'dora@example.com')`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		seen := map[string]bool{}
		for rows.Next() {
			var typ string
			if err := rows.Scan(&typ); err != nil {
				t.Fatal(err)
			}
			seen[typ] = true
		}
		return seen["identity.user_registered"] && seen["identity.email_verified"] && seen["identity.login_succeeded"]
	})
}

func TestPasswordResetEmailIsQueuedAndTheResetWorks(t *testing.T) {
	t.Parallel()
	e := newJobsEnv(t, nil)
	ctx := context.Background()
	anon := e.as("")

	if res, _ := anon.RequestPasswordResetWithResponse(ctx, apiclient.PasswordResetRequest{Email: "alice@example.com"}); res.StatusCode() != http.StatusAccepted {
		t.Fatalf("request: %d", res.StatusCode())
	}
	var token string
	eventually(t, "the reset email", func() bool {
		for _, m := range e.mail.Sent() {
			if m.To == "alice@example.com" && strings.Contains(m.Subject, "Reset") {
				token = emailToken.FindString(m.Text)
			}
		}
		return token != ""
	})

	newPassword := "a brand new long passphrase"
	if res, _ := anon.ConfirmPasswordResetWithResponse(ctx, apiclient.PasswordResetConfirm{Token: token, NewPassword: &newPassword}); res.StatusCode() != http.StatusNoContent {
		t.Fatalf("confirm: %d %s", res.StatusCode(), res.Body)
	}
	if res, _ := e.as("alice-token").GetMeWithResponse(ctx); res.StatusCode() != http.StatusUnauthorized {
		t.Fatalf("a reset must end the existing sessions, got %d", res.StatusCode())
	}
	if res, _ := anon.LoginWithResponse(ctx, loginBody("alice@example.com", newPassword)); res.JSON200 == nil {
		t.Fatalf("login with the new password: %d", res.StatusCode())
	}
}

// Random well-formed bearer tokens each cost a database lookup: anonymous
// traffic to the API as a whole is throttled per client, not only /v1/auth/.
func TestTheWholeAPIIsThrottledPerClient(t *testing.T) {
	t.Parallel()
	pinned := clock.Fixed(time.Now().UTC().Truncate(time.Minute))
	e := newEnvWith(t, map[string]string{"API_RATE_LIMIT": "6"}, false, bootstrap.WithClock(pinned))
	ctx := context.Background()
	junk := "at_" + strings.Repeat("A", 43)

	statuses := map[int]int{}
	// The harness already spent 2 of the 6 on signing in alice and bob.
	for range 8 {
		res, err := e.as(junk).GetMeWithResponse(ctx)
		if err != nil {
			t.Fatal(err)
		}
		statuses[res.StatusCode()]++
	}
	if statuses[http.StatusUnauthorized] != 4 || statuses[http.StatusTooManyRequests] != 4 {
		t.Fatalf("statuses = %v, want 4 refused tokens then 4 throttled", statuses)
	}
}

func TestSessionsAreListedAndCanBeEndedOneByOne(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	// alice's first session is the one signIn made; add a second sign-in.
	second, err := e.as("").LoginWithResponse(ctx, loginBody("alice@example.com", testPassword))
	if err != nil || second.JSON200 == nil {
		t.Fatalf("second login: %v %s", err, second.Body)
	}
	e.tokens["alice-2"] = second.JSON200.AccessToken

	list, err := e.as("alice-2").ListSessionsWithResponse(ctx)
	if err != nil || list.JSON200 == nil || len(list.JSON200.Items) != 2 {
		t.Fatalf("list: %v %s", err, list.Body)
	}
	var current, other apiclient.SessionInfo
	for _, s := range list.JSON200.Items {
		if s.Current {
			current = s
		} else {
			other = s
		}
	}
	if current.Id == other.Id || other.Id.String() == "" {
		t.Fatalf("one current and one other session expected: %+v", list.JSON200.Items)
	}

	if res, _ := e.as("alice-2").RevokeSessionWithResponse(ctx, other.Id); res.StatusCode() != http.StatusNoContent {
		t.Fatalf("ending the other session: %d %s", res.StatusCode(), res.Body)
	}
	if res, _ := e.as("alice-token").GetMeWithResponse(ctx); res.StatusCode() != http.StatusUnauthorized {
		t.Fatalf("the ended session must stop working: %d", res.StatusCode())
	}
	if res, _ := e.as("alice-2").GetMeWithResponse(ctx); res.StatusCode() != http.StatusOK {
		t.Fatalf("the current session must keep working: %d", res.StatusCode())
	}
	if res, _ := e.as("alice-2").RevokeSessionWithResponse(ctx, other.Id); res.StatusCode() != http.StatusNotFound {
		t.Fatalf("ending it again: %d", res.StatusCode())
	}

	// bob cannot end alice's session: it looks like it does not exist.
	if res, _ := e.as("bob-token").RevokeSessionWithResponse(ctx, current.Id); res.StatusCode() != http.StatusNotFound {
		t.Fatalf("a stranger ending a session: %d", res.StatusCode())
	}
	if res, _ := e.as("alice-2").GetMeWithResponse(ctx); res.StatusCode() != http.StatusOK {
		t.Fatal("a stranger's attempt must not end the session")
	}
}

// The whole path: the account is erased, every session ends, and the notes (another
// feature's data) are deleted by the event, not by identity reaching into notes.
func TestDeletingAnAccountErasesItsNotesThroughTheEvent(t *testing.T) {
	t.Parallel()
	e := newJobsEnv(t, nil)
	ctx := context.Background()
	for _, title := range []string{"one", "two"} {
		e.createNote("alice-token", title)
	}
	bobsNote := e.createNote("bob-token", "bob's")

	wrong, _ := e.as("alice-token").DeleteAccountWithResponse(ctx, apiclient.DeleteAccountJSONRequestBody{Password: str("not the password")})
	if wrong.StatusCode() != http.StatusUnprocessableEntity || problemCode(wrong.ApplicationproblemJSON422) != identitydomain.CodeWrongPassword {
		t.Fatalf("wrong password: %d %s", wrong.StatusCode(), wrong.Body)
	}
	res, _ := e.as("alice-token").DeleteAccountWithResponse(ctx, apiclient.DeleteAccountJSONRequestBody{Password: str(testPassword)})
	if res.StatusCode() != http.StatusNoContent {
		t.Fatalf("delete: %d %s", res.StatusCode(), res.Body)
	}

	if r, _ := e.as("alice-token").GetMeWithResponse(ctx); r.StatusCode() != http.StatusUnauthorized {
		t.Fatalf("the deleted account's token must stop working: %d", r.StatusCode())
	}
	if r, _ := e.as("").LoginWithResponse(ctx, loginBody("alice@example.com", testPassword)); r.StatusCode() != http.StatusUnauthorized {
		t.Fatalf("signing in to a deleted account: %d", r.StatusCode())
	}
	eventually(t, "alice's notes to be erased by the event", func() bool {
		var n int
		return e.pool.QueryRow(ctx, `SELECT count(*) FROM notes n JOIN users u ON u.id = n.owner_id WHERE u.deleted_at IS NOT NULL`).Scan(&n) == nil && n == 0
	})
	if r, _ := e.as("bob-token").GetNoteWithResponse(ctx, bobsNote.Id); r.StatusCode() != http.StatusOK {
		t.Fatalf("another user's note must survive: %d", r.StatusCode())
	}
	var email string
	if err := e.pool.QueryRow(ctx, `SELECT email FROM users WHERE deleted_at IS NOT NULL`).Scan(&email); err != nil || strings.Contains(email, "alice") {
		t.Fatalf("the tombstone must not hold the address: %q %v", email, err)
	}
}
