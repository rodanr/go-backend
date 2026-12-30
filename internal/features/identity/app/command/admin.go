package command

import (
	"context"
	"time"

	"example.com/go-backend/internal/features/identity/domain"
	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/cqrs"
	"example.com/go-backend/internal/platform/events"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/token"
	"example.com/go-backend/internal/platform/tx"
)

// InviteResult is the plaintext invitation code returned once to an operator.
type InviteResult struct {
	Code    string
	Expires time.Time
}

// AdminCreateInvite issues a single-use invitation code.
type AdminCreateInvite struct {
	Email string
}

// AdminCreateInviteHandler is the decorated handler contract for AdminCreateInvite.
type AdminCreateInviteHandler = cqrs.CommandResultHandler[AdminCreateInvite, InviteResult]

type adminCreateInviteHandler struct {
	invites InviteStore
	clock   clock.Clock
	cfg     Config
}

// NewAdminCreateInviteHandler returns an AdminCreateInviteHandler.
func NewAdminCreateInviteHandler(invites InviteStore, clk clock.Clock, cfg Config) AdminCreateInviteHandler {
	return &adminCreateInviteHandler{invites: invites, clock: clk, cfg: cfg}
}

func (h *adminCreateInviteHandler) Handle(ctx context.Context, cmd AdminCreateInvite) (InviteResult, error) {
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

// AdminCreateUserHandler is the decorated handler contract for AdminCreateUser.
type AdminCreateUserHandler = cqrs.CommandResultHandler[AdminCreateUser, ids.ID]

type adminCreateUserHandler struct {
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
) AdminCreateUserHandler {
	return &adminCreateUserHandler{users: users, hasher: hasher, txMgr: txMgr, events: pub, clock: clk}
}

func (h *adminCreateUserHandler) Handle(ctx context.Context, cmd AdminCreateUser) (ids.ID, error) {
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

// AdminRevokeSessionsHandler is the decorated handler contract for AdminRevokeSessions.
type AdminRevokeSessionsHandler = cqrs.CommandHandler[AdminRevokeSessions]

type adminRevokeSessionsHandler struct {
	users    UserRepository
	sessions SessionStore
	clock    clock.Clock
}

// NewAdminRevokeSessionsHandler returns an AdminRevokeSessionsHandler.
func NewAdminRevokeSessionsHandler(users UserRepository, sessions SessionStore, clk clock.Clock) AdminRevokeSessionsHandler {
	return &adminRevokeSessionsHandler{users: users, sessions: sessions, clock: clk}
}

func (h *adminRevokeSessionsHandler) Handle(ctx context.Context, cmd AdminRevokeSessions) error {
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
