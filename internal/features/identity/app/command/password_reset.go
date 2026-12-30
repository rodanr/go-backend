package command

import (
	"context"
	"errors"
	"time"

	"example.com/go-backend/internal/features/identity/domain"
	"example.com/go-backend/internal/features/identity/ports"
	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/events"
	"example.com/go-backend/internal/platform/jobs"
	"example.com/go-backend/internal/platform/mail"
	"example.com/go-backend/internal/platform/ratelimit"
	"example.com/go-backend/internal/platform/token"
	"example.com/go-backend/internal/platform/tx"
)

const (
	resetRequestsPerEmail = 3
	resetRequestWindow    = time.Hour
)

// ChangePasswordHandler replaces the caller's password and revokes all sessions.
type ChangePasswordHandler struct {
	users    ports.UserRepository
	sessions ports.SessionStore
	hasher   ports.PasswordHasher
	txMgr    tx.Manager
	events   events.Publisher
	clock    clock.Clock
}

// NewChangePasswordHandler returns a ChangePasswordHandler.
func NewChangePasswordHandler(
	users ports.UserRepository, sessions ports.SessionStore, hasher ports.PasswordHasher,
	txMgr tx.Manager, pub events.Publisher, clk clock.Clock,
) *ChangePasswordHandler {
	return &ChangePasswordHandler{users: users, sessions: sessions, hasher: hasher, txMgr: txMgr, events: pub, clock: clk}
}

// Handle implements cqrs.CommandHandler[ports.ChangePasswordCommand].
func (h *ChangePasswordHandler) Handle(ctx context.Context, cmd ports.ChangePasswordCommand) error {
	user, err := h.users.FindByID(ctx, cmd.UserID)
	if err != nil {
		return err
	}
	if err := domain.ValidatePassword(cmd.NewPassword, user.Email()); err != nil {
		return err
	}

	now := h.clock.Now()
	if !user.CanAttemptLogin(now) {
		h.hasher.DummyVerify(ctx, cmd.CurrentPassword)
		return domain.ErrWrongPassword
	}
	ok, _, err := h.hasher.Verify(ctx, cmd.CurrentPassword, user.PasswordHash())
	if err != nil {
		return err
	}
	if !ok {
		return recordFailedLogin(ctx, h.users, h.txMgr, h.events, user.ID(), h.clock.Now(), domain.ErrWrongPassword)
	}

	hash, err := h.hasher.Hash(ctx, cmd.NewPassword)
	if err != nil {
		return err
	}
	now = h.clock.Now()
	verifiedHash := user.PasswordHash()
	return h.txMgr.WithinTx(ctx, func(txCtx context.Context) error {
		u, err := h.users.GetByIDForUpdate(txCtx, user.ID())
		if err != nil {
			return err
		}
		if u.PasswordHash() != verifiedHash {
			return domain.ErrWrongPassword
		}
		u.ChangePassword(hash, now)
		if _, err := h.users.Save(txCtx, u); err != nil {
			return err
		}
		if err := publishDomainEvents(txCtx, h.events, u.PullEvents()); err != nil {
			return err
		}
		return h.sessions.RevokeAllSessions(txCtx, u.ID(), now)
	})
}

// RequestPasswordResetHandler accepts a password reset request and enqueues a worker job.
type RequestPasswordResetHandler struct {
	limits ratelimit.Limiter
	jobs   jobs.Enqueuer
}

// NewRequestPasswordResetHandler returns a RequestPasswordResetHandler.
func NewRequestPasswordResetHandler(limits ratelimit.Limiter, enqueuer jobs.Enqueuer) *RequestPasswordResetHandler {
	return &RequestPasswordResetHandler{limits: limits, jobs: enqueuer}
}

// Handle implements cqrs.CommandHandler[ports.RequestPasswordResetCommand].
func (h *RequestPasswordResetHandler) Handle(ctx context.Context, cmd ports.RequestPasswordResetCommand) error {
	email, err := domain.ParseEmail(cmd.Email)
	if err != nil {
		return nil //nolint:nilerr // anti-enumeration: malformed looks identical to unknown
	}
	allowed, _, err := h.limits.Allow(ctx, ratelimit.KeyForEmail("reset", email.String()), resetRequestsPerEmail, resetRequestWindow)
	if err != nil {
		return err
	}
	if !allowed {
		return nil
	}
	return h.jobs.Enqueue(ctx, ports.PasswordResetJobArgs{Email: email.String()}, &jobs.InsertOpts{Queue: jobs.QueueCritical})
}

// HandlePasswordResetHandler executes the queued password reset job.
type HandlePasswordResetHandler struct {
	users  ports.UserRepository
	tokens ports.EmailTokenStore
	txMgr  tx.Manager
	mail   mail.Enqueuer
	clock  clock.Clock
	cfg    ports.Config
}

// NewHandlePasswordResetHandler returns a HandlePasswordResetHandler.
func NewHandlePasswordResetHandler(
	users ports.UserRepository, tokens ports.EmailTokenStore, txMgr tx.Manager,
	mailer mail.Enqueuer, clk clock.Clock, cfg ports.Config,
) *HandlePasswordResetHandler {
	return &HandlePasswordResetHandler{users: users, tokens: tokens, txMgr: txMgr, mail: mailer, clock: clk, cfg: cfg}
}

// Handle implements cqrs.CommandHandler[ports.HandlePasswordResetCommand].
func (h *HandlePasswordResetHandler) Handle(ctx context.Context, cmd ports.HandlePasswordResetCommand) error {
	email, err := domain.ParseEmail(cmd.Email)
	if err != nil {
		return jobs.Cancel(err)
	}
	user, err := h.users.FindByEmail(ctx, email)
	if errors.Is(err, errs.ErrNotFound) || errs.Is(err, errs.CodeNotFound) {
		return nil
	}
	if err != nil {
		return err
	}

	plain, hash, err := token.New(domain.TokenPrefixEmail)
	if err != nil {
		return err
	}
	now := h.clock.Now()
	return h.txMgr.WithinTx(ctx, func(txCtx context.Context) error {
		// User row first, token row second: preserves lock ordering with account
		// deletion and prevents minting a reset link for a tombstoned account.
		u, err := h.users.GetByIDForUpdate(txCtx, user.ID())
		if errors.Is(err, errs.ErrNotFound) || errs.Is(err, errs.CodeNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if u.Deleted() {
			return nil
		}
		if err := h.tokens.CreateEmailToken(txCtx, u.ID(), ports.PurposeResetPassword, hash, now.Add(h.cfg.ResetTTL), now); err != nil {
			return err
		}
		return h.mail.SendTx(txCtx, passwordResetMail(h.cfg.PublicURL, email, plain))
	})
}

// ConfirmPasswordResetHandler applies a password reset token and revokes all sessions.
type ConfirmPasswordResetHandler struct {
	users    ports.UserRepository
	tokens   ports.EmailTokenStore
	sessions ports.SessionStore
	hasher   ports.PasswordHasher
	txMgr    tx.Manager
	events   events.Publisher
	clock    clock.Clock
}

// NewConfirmPasswordResetHandler returns a ConfirmPasswordResetHandler.
func NewConfirmPasswordResetHandler(
	users ports.UserRepository, tokens ports.EmailTokenStore, sessions ports.SessionStore,
	hasher ports.PasswordHasher, txMgr tx.Manager, pub events.Publisher, clk clock.Clock,
) *ConfirmPasswordResetHandler {
	return &ConfirmPasswordResetHandler{
		users: users, tokens: tokens, sessions: sessions,
		hasher: hasher, txMgr: txMgr, events: pub, clock: clk,
	}
}

// Handle implements cqrs.CommandHandler[ports.ConfirmPasswordResetCommand].
func (h *ConfirmPasswordResetHandler) Handle(ctx context.Context, cmd ports.ConfirmPasswordResetCommand) error {
	if !token.WellFormed(cmd.Token, domain.TokenPrefixEmail) {
		return domain.ErrInvalidToken
	}
	if err := domain.ValidatePassword(cmd.NewPassword, ""); err != nil {
		return err
	}
	hash, err := h.hasher.Hash(ctx, cmd.NewPassword)
	if err != nil {
		return err
	}

	now := h.clock.Now()
	resetHash := token.Hash(cmd.Token)
	userID, err := h.tokens.PeekEmailToken(ctx, resetHash, ports.PurposeResetPassword, now)
	if err != nil {
		return err
	}
	return h.txMgr.WithinTx(ctx, func(txCtx context.Context) error {
		u, err := h.users.GetByIDForUpdate(txCtx, userID)
		if err != nil {
			return err
		}
		if u.Deleted() {
			return domain.ErrInvalidToken
		}
		if err := domain.ValidatePassword(cmd.NewPassword, u.Email()); err != nil {
			return err
		}
		u.ChangePassword(hash, now)
		u.VerifyEmail(now)
		if _, err := h.users.Save(txCtx, u); err != nil {
			return err
		}
		if err := publishDomainEvents(txCtx, h.events, u.PullEvents()); err != nil {
			return err
		}
		used, err := h.tokens.ConsumeEmailToken(txCtx, resetHash, ports.PurposeResetPassword, now)
		if err != nil {
			return err
		}
		if used != userID {
			return domain.ErrInvalidToken
		}
		return h.sessions.RevokeAllSessions(txCtx, userID, now)
	})
}
