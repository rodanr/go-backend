package command

import (
	"context"

	"example.com/go-backend/internal/features/identity/domain"
	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/cqrs"
	"example.com/go-backend/internal/platform/events"
	"example.com/go-backend/internal/platform/token"
	"example.com/go-backend/internal/platform/tx"
)

// VerifyEmail confirms an address with the emailed token and signup password.
type VerifyEmail struct {
	Token    string
	Password string
}

// VerifyEmailHandlerContract is the decorated handler contract for VerifyEmail.
type VerifyEmailHandlerContract = cqrs.CommandHandler[VerifyEmail]

// VerifyEmailHandler confirms an email address using the emailed token and the
// signup password.
type VerifyEmailHandler struct {
	users  UserRepository
	tokens EmailTokenStore
	hasher PasswordHasher
	txMgr  tx.Manager
	events events.Publisher
	clock  clock.Clock
}

// NewVerifyEmailHandler returns a VerifyEmailHandler.
func NewVerifyEmailHandler(
	users UserRepository, tokens EmailTokenStore, hasher PasswordHasher,
	txMgr tx.Manager, pub events.Publisher, clk clock.Clock,
) *VerifyEmailHandler {
	return &VerifyEmailHandler{users: users, tokens: tokens, hasher: hasher, txMgr: txMgr, events: pub, clock: clk}
}

// Handle implements VerifyEmailHandlerContract.
func (h *VerifyEmailHandler) Handle(ctx context.Context, cmd VerifyEmail) error {
	if !token.WellFormed(cmd.Token, domain.TokenPrefixEmail) {
		return domain.ErrInvalidToken
	}
	now := h.clock.Now()
	hash := token.Hash(cmd.Token)

	userID, err := h.tokens.PeekEmailToken(ctx, hash, domain.PurposeVerifyEmail, now)
	if err != nil {
		return err
	}
	user, err := h.users.FindByID(ctx, userID)
	if err != nil {
		return err
	}
	if !user.CanAttemptLogin(now) {
		h.hasher.DummyVerify(ctx, cmd.Password)
		return domain.ErrPasswordMismatch
	}
	ok, _, err := h.hasher.Verify(ctx, cmd.Password, user.PasswordHash())
	if err != nil {
		return err
	}
	if !ok {
		return recordFailedLogin(ctx, h.users, h.txMgr, h.events, user.ID(), now, domain.ErrPasswordMismatch)
	}

	verifiedHash := user.PasswordHash()
	return h.txMgr.WithinTx(ctx, func(txCtx context.Context) error {
		u, err := h.users.GetByIDForUpdate(txCtx, userID)
		if err != nil {
			return err
		}
		if u.Deleted() {
			return domain.ErrInvalidToken
		}
		if u.PasswordHash() != verifiedHash {
			return domain.ErrPasswordMismatch
		}
		u.ClearFailures(now)
		u.VerifyEmail(now)
		if _, err := h.users.Save(txCtx, u); err != nil {
			return err
		}
		if err := publishDomainEvents(txCtx, h.events, u.PullEvents()); err != nil {
			return err
		}
		used, err := h.tokens.ConsumeEmailToken(txCtx, hash, domain.PurposeVerifyEmail, now)
		if err != nil {
			return err
		}
		if used != userID {
			return domain.ErrInvalidToken
		}
		return nil
	})
}
