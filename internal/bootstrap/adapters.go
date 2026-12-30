// Package bootstrap adapters translate one feature's (or platform's) contract
// into the interface another feature or platform layer expects. One small type
// per adapter, mapping only, so features never import each other and platform
// stays free of feature knowledge.
package bootstrap

import (
	"context"

	identityqry "example.com/go-backend/internal/features/identity/app/query"
	"example.com/go-backend/internal/platform/authctx"
)

// queryAuthenticator adapts identity's Authenticate query handler to
// platform/authctx.Authenticator for HTTP bearer-token middleware.
type queryAuthenticator struct {
	q identityqry.AuthenticateHandler
}

func (a queryAuthenticator) Authenticate(ctx context.Context, accessToken string) (authctx.Principal, error) {
	return a.q.Handle(ctx, identityqry.Authenticate{AccessToken: accessToken})
}
