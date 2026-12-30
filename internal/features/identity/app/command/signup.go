package command

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"example.com/go-backend/internal/features/identity/domain"
	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/cqrs"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/events"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/mail"
	"example.com/go-backend/internal/platform/ratelimit"
	"example.com/go-backend/internal/platform/token"
	"example.com/go-backend/internal/platform/tx"
)

const (
	signupsPerEmail = 3
	signupWindow    = time.Hour
)

// Signup registers a new account.
type Signup struct {
	Email      string
	Password   string
	InviteCode string
}

// SignupHandlerContract is the decorated handler contract for Signup.
type SignupHandlerContract = cqrs.CommandHandler[Signup]

// SignupHandler registers an account with anti-enumeration guarantees.
type SignupHandler struct {
	users   UserRepository
	invites InviteStore
	tokens  EmailTokenStore
	hasher  PasswordHasher
	limits  ratelimit.Limiter
	txMgr   tx.Manager
	events  events.Publisher
	mail    mail.Enqueuer
	clock   clock.Clock
	log     *slog.Logger
	cfg     Config
}

// NewSignupHandler returns a SignupHandler.
func NewSignupHandler(
	users UserRepository, invites InviteStore, tokens EmailTokenStore,
	hasher PasswordHasher, limits ratelimit.Limiter, txMgr tx.Manager,
	pub events.Publisher, mailer mail.Enqueuer, clk clock.Clock, log *slog.Logger, cfg Config,
) *SignupHandler {
	return &SignupHandler{
		users: users, invites: invites, tokens: tokens, hasher: hasher,
		limits: limits, txMgr: txMgr, events: pub, mail: mailer, clock: clk, log: log, cfg: cfg,
	}
}

// Handle implements SignupHandlerContract.
func (h *SignupHandler) Handle(ctx context.Context, cmd Signup) error {
	email, err := domain.ParseEmail(cmd.Email)
	if err != nil {
		return err
	}
	if err := domain.ValidatePassword(cmd.Password, email); err != nil {
		return err
	}

	var inviteHash []byte
	if !h.cfg.OpenSignup {
		if !token.WellFormed(cmd.InviteCode, domain.TokenPrefixInvite) {
			return domain.ErrInvalidInvite
		}
		inviteHash = token.Hash(cmd.InviteCode)
	}

	allowed, _, err := h.limits.Allow(ctx, ratelimit.KeyForEmail("signup", email.String()), signupsPerEmail, signupWindow)
	if err != nil {
		return err
	}
	if !allowed {
		return nil
	}

	hash, err := h.hasher.Hash(ctx, cmd.Password)
	if err != nil {
		return err
	}

	now := h.clock.Now()
	newUserID := ids.New()
	err = h.txMgr.WithinTx(ctx, func(txCtx context.Context) error {
		if inviteHash != nil {
			if err := h.invites.ConsumeInvite(txCtx, inviteHash, email, now); err != nil {
				return err
			}
			existing, err := h.users.FindByEmail(txCtx, email)
			switch {
			case err == nil:
				return h.completePendingAccount(txCtx, existing.ID(), inviteHash, hash, now)
			case !errors.Is(err, errs.ErrNotFound):
				return err
			}
			u := domain.NewUser(newUserID, email, hash, true, now)
			if err := h.users.Create(txCtx, u); err != nil {
				return err
			}
			if err := publishDomainEvents(txCtx, h.events, u.PullEvents()); err != nil {
				return err
			}
			return h.invites.LinkInviteUser(txCtx, inviteHash, u.ID())
		}

		u := domain.NewUser(newUserID, email, hash, false, now)
		if err := h.users.Create(txCtx, u); err != nil {
			return err
		}
		if err := publishDomainEvents(txCtx, h.events, u.PullEvents()); err != nil {
			return err
		}
		plain, tokHash, err := token.New(domain.TokenPrefixEmail)
		if err != nil {
			return err
		}
		if err := h.tokens.CreateEmailToken(txCtx, u.ID(), domain.PurposeVerifyEmail, tokHash, now.Add(h.cfg.VerifyEmailTTL), now); err != nil {
			return err
		}
		return h.mail.SendTx(txCtx, verificationMail(h.cfg.PublicURL, email, plain))
	})
	switch {
	case errors.Is(err, domain.ErrEmailTaken):
		if h.cfg.OpenSignup {
			h.refreshPendingSignup(ctx, email, hash, now)
		}
		return nil
	case err != nil:
		return err
	}
	return nil
}

var errAlreadyVerified = errors.New("account is already verified")

func (h *SignupHandler) refreshPendingSignup(ctx context.Context, email domain.Email, hash string, now time.Time) {
	existing, err := h.users.FindByEmail(ctx, email)
	if err != nil {
		h.log.WarnContext(ctx, "repeat signup: lookup failed", "error", err)
		return
	}
	if existing.Verified() {
		return
	}
	plain, tokHash, err := token.New(domain.TokenPrefixEmail)
	if err != nil {
		h.log.WarnContext(ctx, "repeat signup: token generation failed", "error", err)
		return
	}
	err = h.txMgr.WithinTx(ctx, func(txCtx context.Context) error {
		u, err := h.users.GetByIDForUpdate(txCtx, existing.ID())
		if err != nil {
			return err
		}
		if u.Verified() {
			return errAlreadyVerified
		}
		u.ReplacePendingPassword(hash, now)
		if _, err := h.users.Save(txCtx, u); err != nil {
			return err
		}
		if err := h.tokens.CreateEmailToken(txCtx, u.ID(), domain.PurposeVerifyEmail, tokHash, now.Add(h.cfg.VerifyEmailTTL), now); err != nil {
			return err
		}
		return h.mail.SendTx(txCtx, verificationMail(h.cfg.PublicURL, email, plain))
	})
	if err != nil && !errors.Is(err, errAlreadyVerified) {
		h.log.WarnContext(ctx, "repeat signup: refresh failed", "error", err)
	}
}

func (h *SignupHandler) completePendingAccount(ctx context.Context, userID ids.ID, inviteHash []byte, hash string, now time.Time) error {
	u, err := h.users.GetByIDForUpdate(ctx, userID)
	if err != nil {
		return err
	}
	if u.Verified() {
		return domain.ErrEmailTaken
	}
	u.ReplacePendingPassword(hash, now)
	u.VerifyEmail(now)
	if _, err := h.users.Save(ctx, u); err != nil {
		return err
	}
	if err := publishDomainEvents(ctx, h.events, u.PullEvents()); err != nil {
		return err
	}
	return h.invites.LinkInviteUser(ctx, inviteHash, u.ID())
}
