package httpapi

import (
	"context"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"example.com/go-backend/internal/features/identity/app/command"
	"example.com/go-backend/internal/features/identity/app/query"
	"example.com/go-backend/internal/gen/api"
	"example.com/go-backend/internal/platform/authctx"
)

// Signup implements POST /v1/auth/signup.
func (h *Handler) Signup(ctx context.Context, req api.SignupRequestObject) (api.SignupResponseObject, error) {
	if err := h.app.Commands.Signup.Handle(ctx, command.Signup{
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
	if err := h.app.Commands.VerifyEmail.Handle(ctx, command.VerifyEmail{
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
	acct, err := h.app.Queries.GetMe.Handle(ctx, query.GetMe{UserID: user})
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
	if err := h.app.Commands.DeleteAccount.Handle(ctx, command.DeleteAccount{
		UserID:   user,
		Password: deref(req.Body.Password),
	}); err != nil {
		return nil, err
	}
	return api.DeleteAccount204Response{}, nil
}
