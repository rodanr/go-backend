// Package smtp delivers email over SMTP using the standard library. It is the
// template's one example integration: a client with explicit timeouts, TLS
// handling, header-injection defence and a Fake for tests, implementing the port
// declared by the code that uses it (platform/mail.Sender). It imports no business
// feature.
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
)

// Config configures a Sender.
type Config struct {
	// Addr is host:port of the SMTP server (for example smtp.example.com:587).
	Addr     string
	Username string
	Password string
	// From is the envelope and header sender address.
	From string
	// RequireTLS refuses to send unless the connection is upgraded with STARTTLS.
	// Always set it for real providers; leave it off only for a local catcher
	// such as Mailpit.
	RequireTLS bool
	// Timeout bounds the whole conversation (dial, handshake, transfer).
	Timeout time.Duration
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

	// One deadline for the whole conversation, so a stalled server cannot pin a
	// worker. It comes from the context (wall-clock time), not from the injectable
	// clock, because the network stack measures real time.
	ctx, cancel := context.WithTimeout(ctx, s.cfg.Timeout)
	defer cancel()

	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "tcp", s.cfg.Addr)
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
		// The server's reply usually repeats the address; keep it out of logs.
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
	// The message is accepted. A failing QUIT must not turn that into an error:
	// the job would retry and deliver the same email again.
	_ = c.Quit()
	return nil
}

// scrub replaces every occurrence of addr, in any letter case, with a placeholder.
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
