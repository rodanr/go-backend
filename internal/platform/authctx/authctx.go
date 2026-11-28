// Package authctx carries the authenticated caller through a request.
//
// platform never imports the identity feature. Instead identity's service.Service
// implements Authenticator, bootstrap injects it into the HTTP edge, and the
// edge stores the resulting Principal here for handlers to read.
package authctx

import (
	"context"
	"net/http"
	"sync/atomic"

	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/ids"
)

// Principal is the authenticated caller.
type Principal struct {
	UserID ids.ID
	// SessionID identifies the sign-in the token belongs to, so logout can end
	// exactly that session.
	SessionID ids.ID
}

// Authenticator turns a bearer token into a Principal. It returns
// errs.ErrUnauthenticated for an unknown or expired token and any other error
// for infrastructure failures (which become 5xx, not 401).
type Authenticator interface {
	Authenticate(ctx context.Context, token string) (Principal, error)
}

// Deny authenticates nobody. It is the default until an identity feature is wired.
type Deny struct{}

// Authenticate implements Authenticator.
func (Deny) Authenticate(context.Context, string) (Principal, error) {
	return Principal{}, errs.ErrUnauthenticated
}

type ctxKey struct{}

// holder lets the validation layer, which only sees the request's context,
// hand the principal to handlers further down the chain.
type holder struct{ p atomic.Pointer[Principal] }

// Middleware installs the per-request holder. It must wrap the authentication
// step.
func Middleware() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, &holder{})))
		})
	}
}

// Set records the principal for the current request. It reports false when
// Middleware is not installed.
func Set(ctx context.Context, p Principal) bool {
	h, ok := ctx.Value(ctxKey{}).(*holder)
	if ok {
		h.p.Store(&p)
	}
	return ok
}

// From returns the authenticated principal, if any.
func From(ctx context.Context) (Principal, bool) {
	h, ok := ctx.Value(ctxKey{}).(*holder)
	if !ok {
		return Principal{}, false
	}
	p := h.p.Load()
	if p == nil {
		return Principal{}, false
	}
	return *p, true
}

// RequireUser returns the caller's id or errs.ErrUnauthenticated. Handlers of
// secured operations call it; the spec already guarantees it succeeds.
func RequireUser(ctx context.Context) (ids.ID, error) {
	p, ok := From(ctx)
	if !ok {
		return ids.Nil(), errs.ErrUnauthenticated
	}
	return p.UserID, nil
}

// WithPrincipal returns a context carrying p, for tests of code that reads it.
func WithPrincipal(ctx context.Context, p Principal) context.Context {
	h := &holder{}
	h.p.Store(&p)
	return context.WithValue(ctx, ctxKey{}, h)
}
