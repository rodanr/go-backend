// Password operations: changing a password and the reset flow.

package httpapi

import (
	"context"

	"example.com/go-backend/internal/gen/api"
	"example.com/go-backend/internal/identity/service"
	"example.com/go-backend/internal/platform/authctx"
)

// ChangePassword implements POST /v1/auth/password.
func (h *Handler) ChangePassword(ctx context.Context, req api.ChangePasswordRequestObject) (api.ChangePasswordResponseObject, error) {
	user, err := authctx.RequireUser(ctx)
	if err != nil {
		return nil, err
	}
	err = h.svc.ChangePassword(ctx, user, service.ChangePasswordInput{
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
	err := h.svc.ConfirmPasswordReset(ctx, service.ConfirmPasswordResetInput{Token: req.Body.Token, NewPassword: deref(req.Body.NewPassword)})
	if err != nil {
		return nil, err
	}
	return api.ConfirmPasswordReset204Response{}, nil
}
