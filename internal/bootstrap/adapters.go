// This file holds the adapters: they translate one feature's (or platform's) API into the port another
// feature declares in its ports.go. One small type per port; no logic beyond
// mapping. When a feature needs something from outside, it declares the
// interface it wants and the adapter lives here, so features never import each
// other and platform stays free of feature knowledge.

package bootstrap

import (
	"context"

	identitysvc "example.com/go-backend/internal/identity/service"
	"example.com/go-backend/internal/platform/mail"
)

// identityMailer adapts the mail queue to the port the identity feature declares.
type identityMailer struct{ q *mail.Queue }

func (m identityMailer) Send(ctx context.Context, msg identitysvc.Message) error {
	return m.q.Send(ctx, mail.Message{To: msg.To, Subject: msg.Subject, Text: msg.Text})
}
