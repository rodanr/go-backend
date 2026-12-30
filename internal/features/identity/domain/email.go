package domain

import (
	"net/mail"
	"strings"
	"unicode/utf8"

	"example.com/go-backend/internal/platform/errs"
)

// MaxEmailLength is the RFC 5321 limit for an address.
const MaxEmailLength = 254

// Email is a normalised (trimmed, lower-cased) email address value object.
type Email string

// ParseEmail validates and normalises an address.
func ParseEmail(s string) (Email, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	invalid := func() (Email, error) {
		return "", errs.WithFields(
			errs.New(errs.KindInvalid, CodeInvalidEmail, "the email address is not valid"),
			errs.FieldError{Field: "email", Code: "invalid", Message: "enter a valid email address"})
	}
	if s == "" || len(s) > MaxEmailLength {
		return invalid()
	}
	addr, err := mail.ParseAddress(s)
	if err != nil || addr.Address != s || addr.Name != "" {
		return invalid()
	}
	if strings.ContainsFunc(s, func(r rune) bool { return r >= utf8.RuneSelf || r < 0x20 || r == 0x7f }) || strings.Contains(s, "[") {
		return invalid()
	}
	local, dom, ok := strings.Cut(s, "@")
	if !ok || local == "" || !strings.Contains(dom, ".") || strings.HasSuffix(dom, ".") || strings.HasPrefix(dom, ".") {
		return invalid()
	}
	return Email(s), nil
}

// String returns the address.
func (e Email) String() string { return string(e) }

// Local returns the part before the @.
func (e Email) Local() string {
	local, _, _ := strings.Cut(string(e), "@")
	return local
}
