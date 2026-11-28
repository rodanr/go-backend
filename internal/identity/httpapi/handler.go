// Package httpapi is the HTTP layer of the identity feature: it implements the
// generated strict-server methods by mapping requests to use-case inputs and
// results to responses. No rules, no SQL; failures are returned and
// platform/httpx turns them into problem responses.
package httpapi

import (
	"context"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"example.com/go-backend/internal/gen/api"
	"example.com/go-backend/internal/identity"
	"example.com/go-backend/internal/platform/authctx"
	"example.com/go-backend/internal/platform/errs"
)

// Handler implements the identity operations of api.StrictServerInterface.
type Handler struct {
	svc *identity.Service
}

// New returns a Handler.
func New(svc *identity.Service) *Handler { return &Handler{svc: svc} }

// Signup implements POST /v1/auth/signup.
func (h *Handler) Signup(ctx context.Context, req api.SignupRequestObject) (api.SignupResponseObject, error) {
	err := h.svc.Signup(ctx, identity.SignupInput{
		Email: string(req.Body.Email), Password: deref(req.Body.Password), InviteCode: deref(req.Body.InviteCode),
	})
	if err != nil {
		return nil, err
	}
	return api.Signup202Response{}, nil
}

// Login implements POST /v1/auth/login.
func (h *Handler) Login(ctx context.Context, req api.LoginRequestObject) (api.LoginResponseObject, error) {
	sess, err := h.svc.Login(ctx, identity.LoginInput{Email: req.Body.Email, Password: deref(req.Body.Password)})
	if err != nil {
		return nil, err
	}
	return api.Login200JSONResponse(toTokenPair(sess)), nil
}

// RefreshSession implements POST /v1/auth/refresh.
func (h *Handler) RefreshSession(ctx context.Context, req api.RefreshSessionRequestObject) (api.RefreshSessionResponseObject, error) {
	sess, err := h.svc.Refresh(ctx, req.Body.RefreshToken)
	if err != nil {
		return nil, err
	}
	return api.RefreshSession200JSONResponse(toTokenPair(sess)), nil
}

// Logout implements POST /v1/auth/logout.
func (h *Handler) Logout(ctx context.Context, _ api.LogoutRequestObject) (api.LogoutResponseObject, error) {
	p, ok := authctx.From(ctx)
	if !ok {
		return nil, errs.ErrUnauthenticated
	}
	if err := h.svc.Logout(ctx, p.SessionID); err != nil {
		return nil, err
	}
	return api.Logout204Response{}, nil
}

// LogoutAll implements POST /v1/auth/logout-all.
func (h *Handler) LogoutAll(ctx context.Context, _ api.LogoutAllRequestObject) (api.LogoutAllResponseObject, error) {
	user, err := authctx.RequireUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := h.svc.LogoutAll(ctx, user); err != nil {
		return nil, err
	}
	return api.LogoutAll204Response{}, nil
}

// ChangePassword implements POST /v1/auth/password.
func (h *Handler) ChangePassword(ctx context.Context, req api.ChangePasswordRequestObject) (api.ChangePasswordResponseObject, error) {
	user, err := authctx.RequireUser(ctx)
	if err != nil {
		return nil, err
	}
	err = h.svc.ChangePassword(ctx, user, identity.ChangePasswordInput{
		CurrentPassword: deref(req.Body.CurrentPassword), NewPassword: deref(req.Body.NewPassword),
	})
	if err != nil {
		return nil, err
	}
	return api.ChangePassword204Response{}, nil
}

// RequestPasswordReset implements POST /v1/auth/password-reset.
func (h *Handler) RequestPasswordReset(ctx context.Context, req api.RequestPasswordResetRequestObject) (api.RequestPasswordResetResponseObject, error) {
	if err := h.svc.RequestPasswordReset(ctx, req.Body.Email); err != nil {
		return nil, err
	}
	return api.RequestPasswordReset202Response{}, nil
}

// ConfirmPasswordReset implements POST /v1/auth/password-reset/confirm.
func (h *Handler) ConfirmPasswordReset(ctx context.Context, req api.ConfirmPasswordResetRequestObject) (api.ConfirmPasswordResetResponseObject, error) {
	err := h.svc.ConfirmPasswordReset(ctx, identity.ConfirmPasswordResetInput{Token: req.Body.Token, NewPassword: deref(req.Body.NewPassword)})
	if err != nil {
		return nil, err
	}
	return api.ConfirmPasswordReset204Response{}, nil
}

// VerifyEmail implements POST /v1/auth/verify-email.
func (h *Handler) VerifyEmail(ctx context.Context, req api.VerifyEmailRequestObject) (api.VerifyEmailResponseObject, error) {
	if err := h.svc.VerifyEmail(ctx, identity.VerifyEmailInput{Token: req.Body.Token, Password: deref(req.Body.Password)}); err != nil {
		return nil, err
	}
	return api.VerifyEmail204Response{}, nil
}

// GetMe implements GET /v1/me.
func (h *Handler) GetMe(ctx context.Context, _ api.GetMeRequestObject) (api.GetMeResponseObject, error) {
	user, err := authctx.RequireUser(ctx)
	if err != nil {
		return nil, err
	}
	acct, err := h.svc.Me(ctx, user)
	if err != nil {
		return nil, err
	}
	return api.GetMe200JSONResponse{
		Id: openapi_types.UUID(acct.ID), Email: acct.Email, EmailVerified: acct.EmailVerified, CreatedAt: acct.CreatedAt,
	}, nil
}

func toTokenPair(s identity.Session) api.TokenPair {
	return api.TokenPair{
		TokenType:   api.Bearer,
		AccessToken: s.AccessToken, AccessExpiresAt: s.AccessExpires,
		RefreshToken: s.RefreshToken, RefreshExpiresAt: s.RefreshExpires,
	}
}

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}
