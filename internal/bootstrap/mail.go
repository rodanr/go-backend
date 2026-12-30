package bootstrap

import (
	"context"
	"errors"
	"log/slog"

	"example.com/go-backend/internal/infra/smtp"
	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/config"
	"example.com/go-backend/internal/platform/mail"
	"example.com/go-backend/internal/platform/resilience"
)

// newSender picks the delivery adapter: SMTP (protected by a CircuitBreaker —
// never stacked with Retry because River already retries mail jobs) when
// configured, a log-only sender in development, and a failing sender in production.
func newSender(cfg config.Config, log *slog.Logger, clk clock.Clock) mail.Sender {
	switch {
	case cfg.SMTPAddr != "":
		breaker := resilience.NewCircuitBreaker(resilience.CircuitBreakerConfig{}, clk)
		return smtp.New(smtp.Config{
			Addr: cfg.SMTPAddr, Username: cfg.SMTPUsername, Password: cfg.SMTPPassword,
			From: cfg.SMTPFrom, RequireTLS: cfg.SMTPRequireTLS, Breaker: breaker,
		}, clk)
	case !cfg.IsProduction():
		return devSender{log: log}
	default:
		return unconfiguredSender{}
	}
}

// devSender prints email to the log so the signup and password-reset flows work
// locally without a mail server. It includes tokens, so it is used only when
// APP_ENV=development.
type devSender struct{ log *slog.Logger }

func (s devSender) Send(ctx context.Context, m mail.Message) error {
	s.log.InfoContext(ctx, "email (development only, not sent)", "to", m.To, "subject", m.Subject, "text", m.Text)
	return nil
}

var errNoSMTP = errors.New("SMTP is not configured: set SMTP_ADDR and SMTP_FROM")

type unconfiguredSender struct{}

func (unconfiguredSender) Send(context.Context, mail.Message) error { return errNoSMTP }
