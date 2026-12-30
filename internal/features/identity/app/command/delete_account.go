package command

import (
	"context"
	"time"

	"example.com/go-backend/internal/features/identity/domain"
	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/cqrs"
	"example.com/go-backend/internal/platform/events"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/tx"
)

// DeleteAccount erases the caller's account after proving their password.
type DeleteAccount struct {
	UserID   ids.ID
	Password string
}

// DeleteAccountHandlerContract is the decorated handler contract for DeleteAccount.
type DeleteAccountHandlerContract = cqrs.CommandHandler[DeleteAccount]

// DeleteAccountHandler erases the caller's account after verifying their password.
type DeleteAccountHandler struct {
	users    UserRepository
	sessions SessionStore
	tokens   EmailTokenStore
	hasher   PasswordHasher
	txMgr    tx.Manager
	events   events.Publisher
	clock    clock.Clock
}

// NewDeleteAccountHandler returns a DeleteAccountHandler.
func NewDeleteAccountHandler(
	users UserRepository, sessions SessionStore, tokens EmailTokenStore,
	hasher PasswordHasher, txMgr tx.Manager, pub events.Publisher, clk clock.Clock,
) *DeleteAccountHandler {
	return &DeleteAccountHandler{
		users: users, sessions: sessions, tokens: tokens,
		hasher: hasher, txMgr: txMgr, events: pub, clock: clk,
	}
}

// Handle implements DeleteAccountHandlerContract.
func (h *DeleteAccountHandler) Handle(ctx context.Context, cmd DeleteAccount) error {
	user, err := h.users.FindByID(ctx, cmd.UserID)
	if err != nil {
		return err
	}
	now := h.clock.Now()
	if !user.CanAttemptLogin(now) {
		h.hasher.DummyVerify(ctx, cmd.Password)
		return domain.ErrWrongPassword
	}
	ok, _, err := h.hasher.Verify(ctx, cmd.Password, user.PasswordHash())
	if err != nil {
		return err
	}
	if !ok {
		return recordFailedLogin(ctx, h.users, h.txMgr, h.events, user.ID(), now, domain.ErrWrongPassword)
	}
	return eraseUser(ctx, h.users, h.sessions, h.tokens, h.txMgr, h.events, user.ID(), now, true, user.PasswordHash())
}

// AdminDeleteAccount erases the account of Email without a password.
type AdminDeleteAccount struct {
	Email string
}

// AdminDeleteAccountHandlerContract is the decorated handler contract for AdminDeleteAccount.
type AdminDeleteAccountHandlerContract = cqrs.CommandHandler[AdminDeleteAccount]

// AdminDeleteAccountHandler erases an account on behalf of an operator (no password).
type AdminDeleteAccountHandler struct {
	users    UserRepository
	sessions SessionStore
	tokens   EmailTokenStore
	txMgr    tx.Manager
	events   events.Publisher
	clock    clock.Clock
}

// NewAdminDeleteAccountHandler returns an AdminDeleteAccountHandler.
func NewAdminDeleteAccountHandler(
	users UserRepository, sessions SessionStore, tokens EmailTokenStore,
	txMgr tx.Manager, pub events.Publisher, clk clock.Clock,
) *AdminDeleteAccountHandler {
	return &AdminDeleteAccountHandler{
		users: users, sessions: sessions, tokens: tokens,
		txMgr: txMgr, events: pub, clock: clk,
	}
}

// Handle implements AdminDeleteAccountHandlerContract.
func (h *AdminDeleteAccountHandler) Handle(ctx context.Context, cmd AdminDeleteAccount) error {
	email, err := domain.ParseEmail(cmd.Email)
	if err != nil {
		return err
	}
	user, err := h.users.FindByEmail(ctx, email)
	if err != nil {
		return err
	}
	return eraseUser(ctx, h.users, h.sessions, h.tokens, h.txMgr, h.events, user.ID(), h.clock.Now(), false, "")
}

func eraseUser(
	ctx context.Context, users UserRepository, sessions SessionStore, tokens EmailTokenStore,
	txMgr tx.Manager, pub events.Publisher, userID ids.ID, now time.Time, checkHash bool, verifiedHash string,
) error {
	return txMgr.WithinTx(ctx, func(txCtx context.Context) error {
		u, err := users.GetByIDForUpdate(txCtx, userID)
		if err != nil {
			return err
		}
		if checkHash && u.PasswordHash() != verifiedHash {
			return domain.ErrWrongPassword
		}
		u.Delete(now)
		if _, err := users.Save(txCtx, u); err != nil {
			return err
		}
		if err := publishDomainEvents(txCtx, pub, u.PullEvents()); err != nil {
			return err
		}
		if err := sessions.RevokeAllSessions(txCtx, userID, now); err != nil {
			return err
		}
		return tokens.InvalidateEmailTokens(txCtx, userID, now)
	})
}
