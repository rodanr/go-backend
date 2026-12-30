package command

import (
	"context"
	"errors"
	"time"

	"example.com/go-backend/internal/features/identity/domain"
	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/cqrs"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/events"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/ratelimit"
	"example.com/go-backend/internal/platform/tx"
)

const (
	loginAttemptsPerEmail = 20
	loginAttemptWindow    = 15 * time.Minute
)

// Login authenticates credentials and starts a session.
type Login struct {
	Email    string
	Password string
}

// LoginHandlerContract is the decorated handler contract for Login.
type LoginHandlerContract = cqrs.CommandResultHandler[Login, SessionTokens]

// LoginHandler verifies credentials and starts a session.
type LoginHandler struct {
	users    UserRepository
	sessions SessionStore
	hasher   PasswordHasher
	limits   ratelimit.Limiter
	txMgr    tx.Manager
	events   events.Publisher
	clock    clock.Clock
	cfg      Config
}

// NewLoginHandler returns a LoginHandler.
func NewLoginHandler(
	users UserRepository, sessions SessionStore, hasher PasswordHasher,
	limits ratelimit.Limiter, txMgr tx.Manager, pub events.Publisher, clk clock.Clock, cfg Config,
) *LoginHandler {
	return &LoginHandler{
		users: users, sessions: sessions, hasher: hasher, limits: limits,
		txMgr: txMgr, events: pub, clock: clk, cfg: cfg,
	}
}

// Handle implements LoginHandlerContract.
func (h *LoginHandler) Handle(ctx context.Context, cmd Login) (SessionTokens, error) {
	email, parseErr := domain.ParseEmail(cmd.Email)
	limitKey := "malformed"
	if parseErr == nil {
		limitKey = email.String()
	}
	allowed, _, err := h.limits.Allow(ctx, ratelimit.KeyForEmail("login", limitKey), loginAttemptsPerEmail, loginAttemptWindow)
	if err != nil {
		return SessionTokens{}, err
	}
	if !allowed || parseErr != nil {
		h.hasher.DummyVerify(ctx, cmd.Password)
		return SessionTokens{}, domain.ErrInvalidCredentials
	}

	user, err := h.users.FindByEmail(ctx, email)
	if errors.Is(err, errs.ErrNotFound) || errs.Is(err, errs.CodeNotFound) {
		h.hasher.DummyVerify(ctx, cmd.Password)
		return SessionTokens{}, domain.ErrInvalidCredentials
	}
	if err != nil {
		return SessionTokens{}, err
	}

	now := h.clock.Now()
	if user.Deleted() || !user.CanAttemptLogin(now) {
		h.hasher.DummyVerify(ctx, cmd.Password)
		return SessionTokens{}, domain.ErrInvalidCredentials
	}

	ok, needsRehash, err := h.hasher.Verify(ctx, cmd.Password, user.PasswordHash())
	if err != nil {
		return SessionTokens{}, err
	}
	if !ok {
		return SessionTokens{}, recordFailedLogin(ctx, h.users, h.txMgr, h.events, user.ID(), now, domain.ErrInvalidCredentials)
	}
	if err := user.CheckCanSignIn(); err != nil {
		return SessionTokens{}, err
	}

	var newHash string
	if needsRehash {
		if newHash, err = h.hasher.Hash(ctx, cmd.Password); err != nil {
			return SessionTokens{}, err
		}
	}
	sess, tokens, err := newSessionTokens(h.cfg, now)
	if err != nil {
		return SessionTokens{}, err
	}

	sessionID := ids.New()
	verifiedHash := user.PasswordHash()
	err = h.txMgr.WithinTx(ctx, func(txCtx context.Context) error {
		u, err := h.users.GetByIDForUpdate(txCtx, user.ID())
		if err != nil {
			return err
		}
		if u.PasswordHash() != verifiedHash || !u.CanAttemptLogin(now) {
			return domain.ErrInvalidCredentials
		}
		u.RecordSuccessfulLogin(now)
		if newHash != "" {
			u.UpgradeHash(newHash, now)
		}
		if _, err := h.users.Save(txCtx, u); err != nil {
			return err
		}
		if err := publishDomainEvents(txCtx, h.events, u.PullEvents()); err != nil {
			return err
		}
		return h.sessions.StartSession(txCtx, u.ID(), sessionID, tokens, now)
	})
	if err != nil {
		return SessionTokens{}, err
	}
	return sess, nil
}

func recordFailedLogin(ctx context.Context, users UserRepository, txMgr tx.Manager, pub events.Publisher, userID ids.ID, now time.Time, retErr error) error {
	if err := txMgr.WithinTx(ctx, func(txCtx context.Context) error {
		u, err := users.GetByIDForUpdate(txCtx, userID)
		if err != nil {
			return err
		}
		u.RecordFailedLogin(now)
		if _, err := users.Save(txCtx, u); err != nil {
			return err
		}
		return publishDomainEvents(txCtx, pub, u.PullEvents())
	}); err != nil {
		return err
	}
	return retErr
}
