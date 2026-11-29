package mail_test

import (
	"errors"
	"strings"
	"testing"

	"example.com/go-backend/internal/platform/mail"
)

func TestValidate(t *testing.T) {
	t.Parallel()

	ok := mail.Message{To: "ann@example.com", Subject: "Hello", Text: "Body"}
	tests := []struct {
		name string
		mod  func(*mail.Message)
		bad  bool
	}{
		{"valid", func(*mail.Message) {}, false},
		{"header injection through the subject", func(m *mail.Message) { m.Subject = "Hi\r\nBcc: attacker@example.com" }, true},
		{"bare newline in the subject", func(m *mail.Message) { m.Subject = "Hi\nBcc: x@y.z" }, true},
		{"two recipients", func(m *mail.Message) { m.To = "a@example.com, b@example.com" }, true},
		{"display name smuggling", func(m *mail.Message) { m.To = "Evil <e@example.com>" }, true},
		{"recipient with a newline", func(m *mail.Message) { m.To = "a@example.com\r\nBcc: b@example.com" }, true},
		{"NUL in the recipient", func(m *mail.Message) { m.To = "a@example.com\x00" }, true},
		{"NUL in the subject", func(m *mail.Message) { m.Subject = "Hi\x00there" }, true},
		{"bare carriage return in the subject", func(m *mail.Message) { m.Subject = "Hi\rBcc: x@y.z" }, true},
		{"not an address", func(m *mail.Message) { m.To = "nope" }, true},
		{"empty subject", func(m *mail.Message) { m.Subject = " " }, true},
		{"empty body", func(m *mail.Message) { m.Text = "" }, true},
		{"newlines in the body are fine", func(m *mail.Message) { m.Text = strings.Repeat("line\r\n", 3) }, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			m := ok
			tt.mod(&m)
			err := mail.Validate(m)
			if tt.bad && !errors.Is(err, mail.ErrInvalidMessage) {
				t.Fatalf("err = %v, want ErrInvalidMessage", err)
			}
			if !tt.bad && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}
