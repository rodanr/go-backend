// Package command holds the write use cases of the identity feature. Each
// handler depends only on the narrow outbound ports it needs and uses
// platform/tx.Manager, platform/events.Publisher and platform/mail.Enqueuer
// directly without knowing anything about HTTP, SQL or Postgres.
package command

import (
	"context"
	"fmt"
	"net/url"
	"time"

	"example.com/go-backend/internal/features/identity/domain"
	idevents "example.com/go-backend/internal/features/identity/events"
	"example.com/go-backend/internal/platform/events"
	"example.com/go-backend/internal/platform/mail"
	"example.com/go-backend/internal/platform/token"
)

// SessionTokens is a freshly issued access/refresh token pair.
type SessionTokens struct {
	AccessToken    string
	AccessExpires  time.Time
	RefreshToken   string
	RefreshExpires time.Time
}

func publishDomainEvents(ctx context.Context, pub events.Publisher, evs []domain.Event) error {
	if len(evs) == 0 {
		return nil
	}
	envelopes := make([]events.Envelope, 0, len(evs))
	for _, e := range evs {
		env, err := toEnvelope(e)
		if err != nil {
			return err
		}
		envelopes = append(envelopes, env)
	}
	if err := pub.Publish(ctx, envelopes...); err != nil {
		return fmt.Errorf("publish identity events: %w", err)
	}
	return nil
}

func toEnvelope(e domain.Event) (events.Envelope, error) {
	switch ev := e.(type) {
	case domain.UserRegistered:
		return events.New(idevents.TypeUserRegistered, 1, ev.UserID, ev.At, idevents.UserRegisteredV1{UserID: ev.UserID, At: ev.At})
	case domain.EmailVerified:
		return events.New(idevents.TypeEmailVerified, 1, ev.UserID, ev.At, idevents.EmailVerifiedV1{UserID: ev.UserID, At: ev.At})
	case domain.PasswordChanged:
		return events.New(idevents.TypePasswordChanged, 1, ev.UserID, ev.At, idevents.PasswordChangedV1{UserID: ev.UserID, At: ev.At})
	case domain.LoginSucceeded:
		return events.New(idevents.TypeLoginSucceeded, 1, ev.UserID, ev.At, idevents.LoginSucceededV1{UserID: ev.UserID, At: ev.At})
	case domain.LoginFailed:
		return events.New(idevents.TypeLoginFailed, 1, ev.UserID, ev.At, idevents.LoginFailedV1{UserID: ev.UserID, Failures: ev.Failures, At: ev.At})
	case domain.AccountDeleted:
		return events.New(idevents.TypeAccountDeleted, 1, ev.UserID, ev.At, idevents.AccountDeletedV1{UserID: ev.UserID, At: ev.At})
	default:
		return events.Envelope{}, fmt.Errorf("unmapped identity domain event %T", e)
	}
}

func newSessionTokens(cfg Config, now time.Time) (SessionTokens, domain.Tokens, error) {
	access, accessHash, err := token.New(domain.TokenPrefixAccess)
	if err != nil {
		return SessionTokens{}, domain.Tokens{}, err
	}
	refresh, refreshHash, err := token.New(domain.TokenPrefixRefresh)
	if err != nil {
		return SessionTokens{}, domain.Tokens{}, err
	}
	sess := SessionTokens{
		AccessToken: access, AccessExpires: now.Add(cfg.AccessTTL),
		RefreshToken: refresh, RefreshExpires: now.Add(cfg.RefreshTTL),
	}
	return sess, domain.Tokens{
		AccessHash: accessHash, AccessExpires: sess.AccessExpires,
		RefreshHash: refreshHash, RefreshExpires: sess.RefreshExpires,
	}, nil
}

func verificationMail(publicURL string, to domain.Email, tok string) mail.Message {
	return mail.Message{
		To:      to.String(),
		Subject: "Confirm your email address",
		Text:    "Confirm your email address to finish creating your account.\n\n" + tokenInstruction(publicURL, "verify-email", tok),
	}
}

func passwordResetMail(publicURL string, to domain.Email, tok string) mail.Message {
	return mail.Message{
		To:      to.String(),
		Subject: "Reset your password",
		Text:    "Someone asked to reset the password for this account. If it was you, use the link below within an hour. If not, ignore this message.\n\n" + tokenInstruction(publicURL, "reset-password", tok),
	}
}

func tokenInstruction(publicURL, pageName, tok string) string {
	if publicURL == "" {
		return "Your code: " + tok
	}
	return publicURL + "/" + pageName + "?token=" + url.QueryEscape(tok)
}
