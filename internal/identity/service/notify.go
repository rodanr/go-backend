package service

import (
	"net/url"

	"example.com/go-backend/internal/identity/domain"
)

// The emails the identity feature sends. They are queued with Repository.QueueMail
// in the same transaction that creates the token they carry, so a committed token
// always has its email and a rolled-back one never does.

func (s *Service) verificationMail(to domain.Email, tok string) domain.Mail {
	return domain.Mail{
		To:      to,
		Subject: "Confirm your email address",
		Text:    "Confirm your email address to finish creating your account.\n\n" + s.tokenInstruction("verify-email", tok),
	}
}

func (s *Service) passwordResetMail(to domain.Email, tok string) domain.Mail {
	return domain.Mail{
		To:      to,
		Subject: "Reset your password",
		Text:    "Someone asked to reset the password for this account. If it was you, use the link below within an hour. If not, ignore this message.\n\n" + s.tokenInstruction("reset-password", tok),
	}
}

func (s *Service) tokenInstruction(page, tok string) string {
	if s.cfg.PublicURL == "" {
		return "Your code: " + tok
	}
	return s.cfg.PublicURL + "/" + page + "?token=" + url.QueryEscape(tok)
}
