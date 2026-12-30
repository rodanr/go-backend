// Package smtp delivers email over SMTP using the standard library,
// implementing platform/mail.Sender. It imports no business feature.
package smtp

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/quotedprintable"
	"net"
	netmail "net/mail"
	stdsmtp "net/smtp"
	"regexp"
	"strings"
	"time"

	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/mail"
	"example.com/go-backend/internal/platform/resilience"
)

// Config configures a Sender.
type Config struct {
	Addr       string
	Username   string
	Password   string
	From       string
	RequireTLS bool
	Timeout    time.Duration
	// Breaker, when non-nil, fast-fails sends while the SMTP relay is unhealthy.
	// Do not stack Retry here: mail.Queue already runs inside a retrying job worker.
	Breaker *resilience.CircuitBreaker
	// DialContext optionally overrides TCP dialing (for example, net.Pipe in tests).
	DialContext func(ctx context.Context, network, addr string) (net.Conn, error)
}

// Sender implements mail.Sender over SMTP.
type Sender struct {
	cfg   Config
	clock clock.Clock
}

// New returns a Sender.
func New(cfg Config, clk clock.Clock) *Sender {
	if cfg.Timeout <= 0 {
		cfg.Timeout = 15 * time.Second
	}
	return &Sender{cfg: cfg, clock: clk}
}

// Send delivers one message. Credentials are only ever sent over TLS.
func (s *Sender) Send(ctx context.Context, m mail.Message) error {
	if err := mail.Validate(m); err != nil {
		return err
	}
	if addr, err := netmail.ParseAddress(s.cfg.From); err != nil || addr.Address != s.cfg.From || addr.Name != "" {
		return errors.New("smtp: the sender must be a single plain address")
	}
	host, _, err := net.SplitHostPort(s.cfg.Addr)
	if err != nil {
		return fmt.Errorf("smtp: invalid address %q: %w", s.cfg.Addr, err)
	}

	if s.cfg.Breaker != nil {
		return s.cfg.Breaker.Execute(ctx, func(c context.Context) error {
			return s.deliver(c, host, m)
		})
	}
	return s.deliver(ctx, host, m)
}

func (s *Sender) deliver(ctx context.Context, host string, m mail.Message) error {
	ctx, cancel := context.WithTimeout(ctx, s.cfg.Timeout)
	defer cancel()

	dial := s.cfg.DialContext
	if dial == nil {
		var dialer net.Dialer
		dial = dialer.DialContext
	}
	conn, err := dial(ctx, "tcp", s.cfg.Addr)
	if err != nil {
		return fmt.Errorf("smtp: connect: %w", err)
	}
	if deadline, ok := ctx.Deadline(); ok {
		if err := conn.SetDeadline(deadline); err != nil {
			_ = conn.Close()
			return fmt.Errorf("smtp: set deadline: %w", err)
		}
	}

	c, err := stdsmtp.NewClient(conn, host)
	if err != nil {
		_ = conn.Close()
		return fmt.Errorf("smtp: greeting: %w", err)
	}
	defer func() { _ = c.Close() }()

	tlsActive := false
	if ok, _ := c.Extension("STARTTLS"); ok {
		if err := c.StartTLS(&tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}); err != nil {
			return fmt.Errorf("smtp: starttls: %w", err)
		}
		tlsActive = true
	}
	if s.cfg.RequireTLS && !tlsActive {
		return errors.New("smtp: server does not offer STARTTLS and RequireTLS is set")
	}
	if s.cfg.Username != "" {
		if !tlsActive {
			return errors.New("smtp: refusing to send credentials without TLS")
		}
		if err := c.Auth(stdsmtp.PlainAuth("", s.cfg.Username, s.cfg.Password, host)); err != nil {
			return fmt.Errorf("smtp: auth: %w", err)
		}
	}

	if err := c.Mail(s.cfg.From); err != nil {
		return fmt.Errorf("smtp: sender rejected: %w", err)
	}
	if err := c.Rcpt(m.To); err != nil {
		return fmt.Errorf("smtp: recipient rejected: %s", scrub(err.Error(), m.To))
	}
	w, err := c.Data()
	if err != nil {
		return fmt.Errorf("smtp: data: %w", err)
	}
	if err := s.writeMessage(w, host, m); err != nil {
		_ = w.Close()
		return err
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("smtp: finish message: %w", err)
	}
	_ = c.Quit()
	return nil
}

func scrub(text, addr string) string {
	return regexp.MustCompile("(?i)"+regexp.QuoteMeta(addr)).ReplaceAllString(text, "<recipient>")
}

func (s *Sender) writeMessage(w io.Writer, host string, m mail.Message) error {
	headers := []string{
		"From: " + s.cfg.From,
		"To: " + m.To,
		"Subject: " + mime.QEncoding.Encode("utf-8", m.Subject),
		"Date: " + s.clock.Now().Format(time.RFC1123Z),
		"Message-ID: <" + ids.New().String() + "@" + host + ">",
		"MIME-Version: 1.0",
		"Content-Type: text/plain; charset=UTF-8",
		"Content-Transfer-Encoding: quoted-printable",
	}
	if _, err := io.WriteString(w, strings.Join(headers, "\r\n")+"\r\n\r\n"); err != nil {
		return fmt.Errorf("smtp: write headers: %w", err)
	}
	qp := quotedprintable.NewWriter(w)
	if _, err := io.WriteString(qp, m.Text); err != nil {
		return fmt.Errorf("smtp: write body: %w", err)
	}
	if err := qp.Close(); err != nil {
		return fmt.Errorf("smtp: write body: %w", err)
	}
	return nil
}
