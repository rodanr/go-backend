package identity

import "example.com/go-backend/internal/platform/errs"

// Stable error codes (API). Never rename one.
const (
	CodeInvalidEmail       = "identity.invalid_email"
	CodeWeakPassword       = "identity.weak_password"
	CodeInvalidCredentials = "identity.invalid_credentials"
	CodeEmailNotVerified   = "identity.email_not_verified"
	CodeInvalidToken       = "identity.invalid_token"
	CodeInvalidInvite      = "identity.invalid_invite"
	CodeInvalidRefresh     = "identity.invalid_refresh_token"
	CodeEmailTaken         = "identity.email_taken"
	CodeWrongPassword      = "identity.wrong_password"
	CodePasswordMismatch   = "identity.password_mismatch"
)

// Domain errors.
var (
	// ErrInvalidCredentials is deliberately the only answer for every failed
	// login: wrong password, unknown email and a temporarily locked account all
	// look identical, so the response reveals nothing about which emails exist.
	ErrInvalidCredentials = errs.New(errs.KindUnauthenticated, CodeInvalidCredentials, "email or password is incorrect")
	// ErrEmailNotVerified is returned only after the password was correct.
	ErrEmailNotVerified = errs.New(errs.KindForbidden, CodeEmailNotVerified, "verify your email address before signing in")
	// ErrInvalidToken covers unknown, expired and already-used email tokens alike.
	ErrInvalidToken = errs.New(errs.KindInvalid, CodeInvalidToken, "the link is invalid or has expired")
	// ErrInvalidInvite is returned when signup needs an invitation that is missing, wrong or used.
	ErrInvalidInvite = errs.New(errs.KindForbidden, CodeInvalidInvite, "a valid invitation is required")
	// ErrEmailTaken is returned by the Store when the address is already registered.
	// The signup use case never lets it reach the client (see anti-enumeration there).
	ErrEmailTaken = errs.New(errs.KindConflict, CodeEmailTaken, "the email address is already registered")
	// ErrWrongPassword is returned when changing a password with a wrong current one.
	ErrWrongPassword = errs.WithFields(
		errs.New(errs.KindInvalid, CodeWrongPassword, "the current password is incorrect"),
		errs.FieldError{Field: "current_password", Code: "incorrect", Message: "the current password is incorrect"})
	// ErrPasswordMismatch is returned when confirming an email address with a
	// password that differs from the one chosen at signup. It stops someone who
	// registered another person's address from having the real owner activate it.
	ErrPasswordMismatch = errs.WithFields(
		errs.New(errs.KindInvalid, CodePasswordMismatch, "the password does not match the one chosen at signup"),
		errs.FieldError{Field: "password", Code: "mismatch", Message: "enter the password you chose when signing up"})
	// ErrInvalidRefresh means the refresh token is unknown, expired or was already used.
	ErrInvalidRefresh = errs.New(errs.KindUnauthenticated, CodeInvalidRefresh, "the refresh token is not valid; sign in again")
)
