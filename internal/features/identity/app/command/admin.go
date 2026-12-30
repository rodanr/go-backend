package command

import (
	"context"

	"example.com/go-backend/internal/features/identity/domain"
	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/cqrs"
	"example.com/go-backend/internal/platform/events"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/token"
	"example.com/go-backend/internal/platform/tx"
)

// AdminCreateInvite issues a single-use invitation code.
type AdminCreateInvite struct {
	Email string
}

// AdminCreateInviteHandlerContract is the decorated handler contract for AdminCreateInvite.
type AdminCreateInviteHandlerContract = cqrs.CommandResultHandler[AdminCreateInvite, InviteResult]

// AdminCreateInviteHandler issues a single-use invitation code.
type AdminCreateInviteHandler struct {
	invites InviteStore
	clock   clock.Clock
	cfg     Config
}

// NewAdminCreateInviteHandler returns an AdminCreateInviteHandler.
func NewAdminCreateInviteHandler(invites InviteStore, clk clock.Clock, cfg Config) *AdminCreateInviteHandler {
	return &AdminCreateInviteHandler{invites: invites, clock: clk, cfg: cfg}
}

// Handle implements AdminCreateInviteHandlerContract.
func (h *AdminCreateInviteHandler) Handle(ctx context.Context, cmd AdminCreateInvite) (InviteResult, error) {
	email, err := domain.ParseEmail(cmd.Email)
	if err != nil {
		return InviteResult{}, err
	}
	plain, hash, err := token.New(domain.TokenPrefixInvite)
	if err != nil {
		return InviteResult{}, err
	}
	now := h.clock.Now()
	expires := now.Add(h.cfg.InviteTTL)
	if err := h.invites.CreateInvite(ctx, email, hash, expires, now); err != nil {
		return InviteResult{}, err
	}
	return InviteResult{Code: plain, Expires: expires}, nil
}

// AdminCreateUser creates a verified account directly.
type AdminCreateUser struct {
	Email    string
	Password string
}

// AdminCreateUserHandlerContract is the decorated handler contract for AdminCreateUser.
type AdminCreateUserHandlerContract = cqrs.CommandResultHandler[AdminCreateUser, ids.ID]

// AdminCreateUserHandler creates a verified account directly.
type AdminCreateUserHandler struct {
	users  UserRepository
	hasher PasswordHasher
	txMgr  tx.Manager
	events events.Publisher
	clock  clock.Clock
}

// NewAdminCreateUserHandler returns an AdminCreateUserHandler.
func NewAdminCreateUserHandler(
	users UserRepository, hasher PasswordHasher, txMgr tx.Manager,
	pub events.Publisher, clk clock.Clock,
) *AdminCreateUserHandler {
	return &AdminCreateUserHandler{users: users, hasher: hasher, txMgr: txMgr, events: pub, clock: clk}
}

// Handle implements AdminCreateUserHandlerContract.
func (h *AdminCreateUserHandler) Handle(ctx context.Context, cmd AdminCreateUser) (ids.ID, error) {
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

// AdminRevokeSessions revokes all sessions of Email.
type AdminRevokeSessions struct {
	Email string
}

// AdminRevokeSessionsHandlerContract is the decorated handler contract for AdminRevokeSessions.
type AdminRevokeSessionsHandlerContract = cqrs.CommandHandler[AdminRevokeSessions]

// AdminRevokeSessionsHandler ends every session of the account with Email.
type AdminRevokeSessionsHandler struct {
	users    UserRepository
	sessions SessionStore
	clock    clock.Clock
}

// NewAdminRevokeSessionsHandler returns an AdminRevokeSessionsHandler.
func NewAdminRevokeSessionsHandler(users UserRepository, sessions SessionStore, clk clock.Clock) *AdminRevokeSessionsHandler {
	return &AdminRevokeSessionsHandler{users: users, sessions: sessions, clock: clk}
}

// Handle implements AdminRevokeSessionsHandlerContract.
func (h *AdminRevokeSessionsHandler) Handle(ctx context.Context, cmd AdminRevokeSessions) error {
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
