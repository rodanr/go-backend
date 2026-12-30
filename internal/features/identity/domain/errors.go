package domain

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
	ErrInvalidCredentials = errs.New(errs.KindUnauthenticated, CodeInvalidCredentials, "email or password is incorrect")
	ErrEmailNotVerified   = errs.New(errs.KindForbidden, CodeEmailNotVerified, "verify your email address before signing in")
	ErrInvalidToken       = errs.New(errs.KindInvalid, CodeInvalidToken, "the link is invalid or has expired")
	ErrInvalidInvite      = errs.New(errs.KindForbidden, CodeInvalidInvite, "a valid invitation is required")
	ErrEmailTaken         = errs.New(errs.KindConflict, CodeEmailTaken, "the email address is already registered")
	ErrWrongPassword      = errs.WithFields(
		errs.New(errs.KindInvalid, CodeWrongPassword, "the current password is incorrect"),
		errs.FieldError{Field: "current_password", Code: "incorrect", Message: "the current password is incorrect"})
	ErrPasswordMismatch = errs.WithFields(
		errs.New(errs.KindInvalid, CodePasswordMismatch, "the password does not match the one chosen at signup"),
		errs.FieldError{Field: "password", Code: "mismatch", Message: "enter the password you chose when signing up"})
	ErrInvalidRefresh = errs.New(errs.KindUnauthenticated, CodeInvalidRefresh, "the refresh token is not valid; sign in again")
)
