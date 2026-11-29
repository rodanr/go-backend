package service

import (
	"context"
	"fmt"
	"net/url"

	"example.com/go-backend/internal/identity/domain"
)

// A failing mailer must never fail a signup or reveal which addresses exist, so
// the signup paths log it and carry on (a repeat signup sends a fresh link). The
// reset path runs in a background job instead, which returns the error so the job
// is retried.

func (s *Service) sendVerification(ctx context.Context, to domain.Email, tok string) {
	err := s.send(ctx, Message{
		To:      to.String(),
		Subject: "Confirm your email address",
		Text:    "Confirm your email address to finish creating your account.\n\n" + s.tokenInstruction("verify-email", tok),
	})
	if err != nil {
		s.log.WarnContext(ctx, "send verification email failed", "error", err)
	}
}

func (s *Service) sendPasswordReset(ctx context.Context, to domain.Email, tok string) error {
	return s.send(ctx, Message{
		To:      to.String(),
		Subject: "Reset your password",
		Text:    "Someone asked to reset the password for this account. If it was you, use the link below within an hour. If not, ignore this message.\n\n" + s.tokenInstruction("reset-password", tok),
	})
}

func (s *Service) send(ctx context.Context, m Message) error {
	if err := s.mailer.Send(ctx, m); err != nil {
		return fmt.Errorf("send %q email: %w", m.Subject, err)
	}
	return nil
}

func (s *Service) tokenInstruction(page, tok string) string {
	if s.cfg.PublicURL == "" {
		return "Your code: " + tok
	}
	return s.cfg.PublicURL + "/" + page + "?token=" + url.QueryEscape(tok)
}
