package httpapi

import (
	"context"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"example.com/go-backend/internal/features/identity/app/command"
	"example.com/go-backend/internal/features/identity/app/query"
	"example.com/go-backend/internal/gen/api"
	"example.com/go-backend/internal/platform/authctx"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/ids"
)

// Login implements POST /v1/auth/login.
func (h *Handler) Login(ctx context.Context, req api.LoginRequestObject) (api.LoginResponseObject, error) {
	sess, err := h.app.Commands.Login.Handle(ctx, command.Login{
		Email:    req.Body.Email,
		Password: deref(req.Body.Password),
	})
	if err != nil {
		return nil, err
	}
	return api.Login200JSONResponse(toTokenPair(sess)), nil
}

// RefreshSession implements POST /v1/auth/refresh.
func (h *Handler) RefreshSession(ctx context.Context, req api.RefreshSessionRequestObject) (api.RefreshSessionResponseObject, error) {
	sess, err := h.app.Commands.Refresh.Handle(ctx, command.RefreshSession{RefreshToken: req.Body.RefreshToken})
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
	if err := h.app.Commands.Logout.Handle(ctx, command.Logout{SessionID: p.SessionID}); err != nil {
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
	if err := h.app.Commands.LogoutAll.Handle(ctx, command.LogoutAll{UserID: user}); err != nil {
		return nil, err
	}
	return api.LogoutAll204Response{}, nil
}

func toTokenPair(s command.SessionTokens) api.TokenPair {
	return api.TokenPair{
		TokenType:        api.Bearer,
		AccessToken:      s.AccessToken,
		AccessExpiresAt:  s.AccessExpires,
		RefreshToken:     s.RefreshToken,
		RefreshExpiresAt: s.RefreshExpires,
	}
}

// ListSessions implements GET /v1/auth/sessions.
func (h *Handler) ListSessions(ctx context.Context, _ api.ListSessionsRequestObject) (api.ListSessionsResponseObject, error) {
	p, ok := authctx.From(ctx)
	if !ok {
		return nil, errs.ErrUnauthenticated
	}
	sessions, err := h.app.Queries.ListSessions.Handle(ctx, query.ListSessions{
		UserID:           p.UserID,
		CurrentSessionID: p.SessionID,
	})
	if err != nil {
		return nil, err
	}
	items := make([]api.SessionInfo, len(sessions))
	for i, s := range sessions {
		items[i] = api.SessionInfo{
			Id:        openapi_types.UUID(s.ID),
			CreatedAt: s.CreatedAt,
			ExpiresAt: s.ExpiresAt,
			Current:   s.Current,
		}
	}
	return api.ListSessions200JSONResponse{Items: items}, nil
}

// RevokeSession implements DELETE /v1/auth/sessions/{id}.
func (h *Handler) RevokeSession(ctx context.Context, req api.RevokeSessionRequestObject) (api.RevokeSessionResponseObject, error) {
	user, err := authctx.RequireUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := h.app.Commands.RevokeSession.Handle(ctx, command.RevokeSession{
		UserID:    user,
		SessionID: ids.ID(req.Id),
	}); err != nil {
		return nil, err
	}
	return api.RevokeSession204Response{}, nil
}
