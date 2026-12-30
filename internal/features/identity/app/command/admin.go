package command

import (
	"context"

	"example.com/go-backend/internal/features/identity/domain"
	"example.com/go-backend/internal/features/identity/ports"
	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/events"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/token"
	"example.com/go-backend/internal/platform/tx"
)

// AdminCreateInviteHandler issues a single-use invitation code.
type AdminCreateInviteHandler struct {
	invites ports.InviteStore
	clock   clock.Clock
	cfg     ports.Config
}

// NewAdminCreateInviteHandler returns an AdminCreateInviteHandler.
func NewAdminCreateInviteHandler(invites ports.InviteStore, clk clock.Clock, cfg ports.Config) *AdminCreateInviteHandler {
	return &AdminCreateInviteHandler{invites: invites, clock: clk, cfg: cfg}
}

// Handle implements cqrs.CommandResultHandler[ports.AdminCreateInviteCommand, ports.InviteResult].
func (h *AdminCreateInviteHandler) Handle(ctx context.Context, cmd ports.AdminCreateInviteCommand) (ports.InviteResult, error) {
	email, err := domain.ParseEmail(cmd.Email)
	if err != nil {
		return ports.InviteResult{}, err
	}
	plain, hash, err := token.New(domain.TokenPrefixInvite)
	if err != nil {
		return ports.InviteResult{}, err
	}
	now := h.clock.Now()
	expires := now.Add(h.cfg.InviteTTL)
	if err := h.invites.CreateInvite(ctx, email, hash, expires, now); err != nil {
		return ports.InviteResult{}, err
	}
	return ports.InviteResult{Code: plain, Expires: expires}, nil
}

// AdminCreateUserHandler creates a verified account directly.
type AdminCreateUserHandler struct {
	users  ports.UserRepository
	hasher ports.PasswordHasher
	txMgr  tx.Manager
	events events.Publisher
	clock  clock.Clock
}

// NewAdminCreateUserHandler returns an AdminCreateUserHandler.
func NewAdminCreateUserHandler(
	users ports.UserRepository, hasher ports.PasswordHasher, txMgr tx.Manager,
	pub events.Publisher, clk clock.Clock,
) *AdminCreateUserHandler {
	return &AdminCreateUserHandler{users: users, hasher: hasher, txMgr: txMgr, events: pub, clock: clk}
}

// Handle implements cqrs.CommandResultHandler[ports.AdminCreateUserCommand, ids.ID].
func (h *AdminCreateUserHandler) Handle(ctx context.Context, cmd ports.AdminCreateUserCommand) (ids.ID, error) {
	email, err := domain.ParseEmail(cmd.Email)
	if err != nil {
		return ids.Nil(), err
	}
	if err := domain.ValidatePassword(cmd.Password, email); err != nil {
		return ids.Nil(), err
	}
	hash, err := h.hasher.Hash(ctx, cmd.Password)
	if err != nil {
		return ids.Nil(), err
	}
	now := h.clock.Now()
	userID := ids.New()
	err = h.txMgr.WithinTx(ctx, func(txCtx context.Context) error {
		u := domain.NewUser(userID, email, hash, true, now)
		if err := h.users.Create(txCtx, u); err != nil {
			return err
		}
		return publishDomainEvents(txCtx, h.events, u.PullEvents())
	})
	if err != nil {
		return ids.Nil(), err
	}
	return userID, nil
}

// AdminRevokeSessionsHandler ends every session of the account with Email.
type AdminRevokeSessionsHandler struct {
	users    ports.UserRepository
	sessions ports.SessionStore
	clock    clock.Clock
}

// NewAdminRevokeSessionsHandler returns an AdminRevokeSessionsHandler.
func NewAdminRevokeSessionsHandler(users ports.UserRepository, sessions ports.SessionStore, clk clock.Clock) *AdminRevokeSessionsHandler {
	return &AdminRevokeSessionsHandler{users: users, sessions: sessions, clock: clk}
}

// Handle implements cqrs.CommandHandler[ports.AdminRevokeSessionsCommand].
func (h *AdminRevokeSessionsHandler) Handle(ctx context.Context, cmd ports.AdminRevokeSessionsCommand) error {
	email, err := domain.ParseEmail(cmd.Email)
	if err != nil {
		return err
	}
	user, err := h.users.FindByEmail(ctx, email)
	if err != nil {
		return err
	}
	return h.sessions.RevokeAllSessions(ctx, user.ID(), h.clock.Now())
}
