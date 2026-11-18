package bootstrap

import (
	"context"
	"errors"
	"log/slog"

	identityapp "example.com/go-backend/internal/identity/app"
	"example.com/go-backend/internal/platform/errs"
)

// devMailer prints outgoing email to the log so the signup and password-reset
// flows work locally without an email provider. It includes tokens, so it is only
// ever used when APP_ENV=development.
type devMailer struct{ log *slog.Logger }

func (m devMailer) Send(ctx context.Context, msg identityapp.Message) error {
	m.log.InfoContext(ctx, "email (development only, not sent)", "to", msg.To, "subject", msg.Subject, "text", msg.Text)
	return nil
}

// unconfiguredMailer is the production default until a real mail adapter is
// wired (the SMTP adapter arrives with the jobs step). Sending fails closed: the
// identity use cases log the failure and carry on, and tokens never reach logs.
type unconfiguredMailer struct{}

func (unconfiguredMailer) Send(context.Context, identityapp.Message) error {
	return errs.Wrap(errs.ErrUnavailable, errMailNotConfigured)
}

var errMailNotConfigured = errors.New("no mail adapter is configured")
