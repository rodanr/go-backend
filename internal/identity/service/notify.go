package service

import (
	"context"
	"net/url"

	"example.com/go-backend/internal/identity/domain"
)

// Sending is best effort: a failing mailer is logged, never returned to the
// caller, so an outage cannot fail signups or reveal which addresses exist.

func (s *Service) sendVerification(ctx context.Context, to domain.Email, tok string) {
	s.send(ctx, Message{
		To:      to.String(),
		Subject: "Confirm your email address",
		Text:    "Confirm your email address to finish creating your account.\n\n" + s.tokenInstruction("verify-email", tok),
	})
}

func (s *Service) sendPasswordReset(ctx context.Context, to domain.Email, tok string) {
	s.send(ctx, Message{
		To:      to.String(),
		Subject: "Reset your password",
		Text:    "Someone asked to reset the password for this account. If it was you, use the link below within an hour. If not, ignore this message.\n\n" + s.tokenInstruction("reset-password", tok),
	})
}

func (s *Service) send(ctx context.Context, m Message) {
	if err := s.mailer.Send(ctx, m); err != nil {
		s.log.WarnContext(ctx, "send transactional email failed", "subject", m.Subject, "error", err)
	}
}

func (s *Service) tokenInstruction(page, tok string) string {
	if s.cfg.PublicURL == "" {
		return "Your code: " + tok
	}
	return s.cfg.PublicURL + "/" + page + "?token=" + url.QueryEscape(tok)
}
