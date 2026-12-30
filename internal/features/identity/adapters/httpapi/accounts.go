package httpapi

import (
	"context"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"example.com/go-backend/internal/features/identity/ports"
	"example.com/go-backend/internal/gen/api"
	"example.com/go-backend/internal/platform/authctx"
)

// Signup implements POST /v1/auth/signup.
func (h *Handler) Signup(ctx context.Context, req api.SignupRequestObject) (api.SignupResponseObject, error) {
	if err := h.cmds.Signup.Handle(ctx, ports.SignupCommand{
		Email:      string(req.Body.Email),
		Password:   deref(req.Body.Password),
		InviteCode: deref(req.Body.InviteCode),
	}); err != nil {
		return nil, err
	}
	return api.Signup202Response{}, nil
}

// VerifyEmail implements POST /v1/auth/verify-email.
func (h *Handler) VerifyEmail(ctx context.Context, req api.VerifyEmailRequestObject) (api.VerifyEmailResponseObject, error) {
	if err := h.cmds.VerifyEmail.Handle(ctx, ports.VerifyEmailCommand{
		Token:    req.Body.Token,
		Password: deref(req.Body.Password),
	}); err != nil {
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
	acct, err := h.queries.GetMe.Handle(ctx, ports.GetMeQuery{UserID: user})
	if err != nil {
		return nil, err
	}
	return api.GetMe200JSONResponse{
		Id:            openapi_types.UUID(acct.ID),
		Email:         acct.Email,
		EmailVerified: acct.EmailVerified,
		CreatedAt:     acct.CreatedAt,
	}, nil
}

// DeleteAccount implements POST /v1/me/delete.
func (h *Handler) DeleteAccount(ctx context.Context, req api.DeleteAccountRequestObject) (api.DeleteAccountResponseObject, error) {
	user, err := authctx.RequireUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := h.cmds.DeleteAccount.Handle(ctx, ports.DeleteAccountCommand{
		UserID:   user,
		Password: deref(req.Body.Password),
	}); err != nil {
		return nil, err
	}
	return api.DeleteAccount204Response{}, nil
}
