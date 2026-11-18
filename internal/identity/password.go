package identity

import (
	"strings"
	"unicode/utf8"

	"example.com/go-backend/internal/platform/errs"
)

// Password length limits. Length is what matters (NIST SP 800-63B): no
// composition rules, and a generous maximum that still bounds hashing cost.
const (
	MinPasswordLength = 12
	MaxPasswordLength = 128
)

// ValidatePassword enforces the password policy for a new password. It checks
// the plaintext only for the moment of choosing: nothing here is stored.
//
// Checking against breached-password lists is an extension (docs/extending.md).
func ValidatePassword(plain string, email Email) error {
	weak := func(msg string) error {
		return errs.WithFields(
			errs.New(errs.KindInvalid, CodeWeakPassword, "the password does not meet the requirements"),
			errs.FieldError{Field: "password", Code: "weak", Message: msg})
	}

	n := utf8.RuneCountInString(plain)
	switch {
	case n < MinPasswordLength:
		return weak("use at least 12 characters")
	case n > MaxPasswordLength:
		return weak("use at most 128 characters")
	case !utf8.ValidString(plain):
		return weak("must be valid text")
	}

	lower := strings.ToLower(plain)
	if email != "" && (lower == string(email) || lower == email.Local()) {
		return weak("must not be your email address")
	}
	if singleRune(plain) {
		return weak("must not be one repeated character")
	}
	return nil
}

func singleRune(s string) bool {
	first, _ := utf8.DecodeRuneInString(s)
	for _, r := range s {
		if r != first {
			return false
		}
	}
	return true
}
