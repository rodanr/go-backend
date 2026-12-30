package httpapi

import (
	"context"

	"example.com/go-backend/internal/features/identity/ports"
	"example.com/go-backend/internal/gen/api"
	"example.com/go-backend/internal/platform/authctx"
)

// ChangePassword implements POST /v1/auth/password.
func (h *Handler) ChangePassword(ctx context.Context, req api.ChangePasswordRequestObject) (api.ChangePasswordResponseObject, error) {
	user, err := authctx.RequireUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := h.cmds.ChangePassword.Handle(ctx, ports.ChangePasswordCommand{
		UserID:          user,
		CurrentPassword: deref(req.Body.CurrentPassword),
		NewPassword:     deref(req.Body.NewPassword),
	}); err != nil {
		return nil, err
	}
	return api.ChangePassword204Response{}, nil
}

// RequestPasswordReset implements POST /v1/auth/password-reset.
func (h *Handler) RequestPasswordReset(ctx context.Context, req api.RequestPasswordResetRequestObject) (api.RequestPasswordResetResponseObject, error) {
	if err := h.cmds.RequestPasswordReset.Handle(ctx, ports.RequestPasswordResetCommand{Email: req.Body.Email}); err != nil {
		return nil, err
	}
	return api.RequestPasswordReset202Response{}, nil
}

// ConfirmPasswordReset implements POST /v1/auth/password-reset/confirm.
func (h *Handler) ConfirmPasswordReset(ctx context.Context, req api.ConfirmPasswordResetRequestObject) (api.ConfirmPasswordResetResponseObject, error) {
	if err := h.cmds.ConfirmPasswordReset.Handle(ctx, ports.ConfirmPasswordResetCommand{
		Token:       req.Body.Token,
		NewPassword: deref(req.Body.NewPassword),
	}); err != nil {
		return nil, err
	}
	return api.ConfirmPasswordReset204Response{}, nil
}
