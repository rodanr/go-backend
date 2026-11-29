package service

import (
	"context"
	"errors"
	"time"

	"example.com/go-backend/internal/identity/domain"

	"example.com/go-backend/internal/identity/events"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/ratelimit"
	"example.com/go-backend/internal/platform/token"
)

// Signups per address per hour. Past it requests are silently dropped (still
// answering 202), so nobody can make us mail a stranger's address over and over,
// or keep replacing the password of someone's pending account.
const (
	signupsPerEmail = 3
	signupWindow    = time.Hour
)

// SignupInput registers an account.
type SignupInput struct {
	Email      string
	Password   string
	InviteCode string // required unless open signup is enabled
}

// Signup creates an account. It always answers the same way for an address that
// is already registered as for a new one (success with nothing to see), so the
// endpoint cannot be used to find out who has an account.
func (s *Service) Signup(ctx context.Context, in SignupInput) error {
	email, err := domain.ParseEmail(in.Email)
	if err != nil {
		return err
	}
	if err := domain.ValidatePassword(in.Password, email); err != nil {
		return err
	}

	var inviteHash []byte
	if !s.cfg.OpenSignup {
		if !token.WellFormed(in.InviteCode, domain.TokenPrefixInvite) {
			return domain.ErrInvalidInvite
		}
		inviteHash = token.Hash(in.InviteCode)
	}

	allowed, _, err := s.limits.Allow(ctx, ratelimit.KeyForEmail("signup", email.String()), signupsPerEmail, signupWindow)
	if err != nil {
		return err
	}
	if !allowed {
		return nil // silently dropped: do not reveal the limit or the account
	}

	// Hash before touching the database so the cost does not depend on whether
	// the address is taken.
	hash, err := s.hasher.Hash(ctx, in.Password)
	if err != nil {
		return err
	}

	now := s.clock.Now()
	// An invitation proves control of the address, so the account starts verified.
	user := domain.NewUser(ids.New(), email, hash, !s.cfg.OpenSignup, now)
	registered := events.UserRegisteredV1{UserID: user.ID, At: now}

	var verifyToken string
	err = s.repo.InTx(ctx, func(tx domain.Repository) error {
		if inviteHash != nil {
			// Redeem the invitation BEFORE creating the account. Its validity depends
			// only on the invite and the address, so a bad invite fails identically
			// whether or not the address is taken. If the address belongs to a
			// verified account the transaction rolls back, so the invitation is not
			// burned.
			if err := tx.ConsumeInvite(ctx, inviteHash, email, now); err != nil {
				return err
			}
			existing, err := tx.FindByEmail(ctx, email)
			switch {
			case err == nil:
				return s.completePendingAccount(ctx, tx, existing, inviteHash, hash, now)
			case !errors.Is(err, errs.ErrNotFound):
				return err
			}
			if err := tx.Create(ctx, user, registered); err != nil {
				return err
			}
			return tx.LinkInviteUser(ctx, inviteHash, user.ID)
		}
		if err := tx.Create(ctx, user, registered); err != nil {
			return err
		}
		plain, hash, err := token.New(domain.TokenPrefixEmail)
		if err != nil {
			return err
		}
		verifyToken = plain
		return tx.CreateEmailToken(ctx, user.ID, domain.PurposeVerifyEmail, hash, now.Add(s.cfg.VerifyEmailTTL), now)
	})
	switch {
	case errors.Is(err, domain.ErrEmailTaken):
		// The answer stays identical to a fresh signup. If the existing account was
		// never verified, treat this as the owner trying again: replace the pending
		// password and send a fresh link, so a lost email cannot strand the address
		// and an earlier squatter's password does not survive.
		if s.cfg.OpenSignup {
			if tok := s.refreshPendingSignup(ctx, email, hash, now); tok != "" {
				s.sendVerification(ctx, email, tok)
			}
		}
		return nil
	case err != nil:
		return err
	}

	if verifyToken != "" {
		s.sendVerification(ctx, email, verifyToken)
	}
	return nil
}

var errAlreadyVerified = errors.New("account is already verified")

// refreshPendingSignup handles a repeat signup for an unverified address: it
// replaces the pending password hash and issues a new verification token. It
// returns the token to email, or "" when there is nothing to do. Failures are
// logged, never returned: the signup response must not depend on them.
func (s *Service) refreshPendingSignup(ctx context.Context, email domain.Email, hash string, now time.Time) string {
	existing, err := s.repo.FindByEmail(ctx, email)
	if err != nil {
		s.log.WarnContext(ctx, "repeat signup: lookup failed", "error", err)
		return ""
	}
	if existing.Verified() {
		return "" // a real, verified account: a repeat signup changes nothing
	}
	plain, tokenHash, err := token.New(domain.TokenPrefixEmail)
	if err != nil {
		s.log.WarnContext(ctx, "repeat signup: token generation failed", "error", err)
		return ""
	}
	err = s.repo.InTx(ctx, func(tx domain.Repository) error {
		if _, err := tx.Update(ctx, existing.ID, func(u *domain.User) ([]events.Event, error) {
			if u.Verified() {
				return nil, errAlreadyVerified // verified while we were working
			}
			// A new credential: whatever throttling the old one earned goes with it.
			u.ChangePassword(hash, now)
			return nil, nil
		}); err != nil {
			return err
		}
		return tx.CreateEmailToken(ctx, existing.ID, domain.PurposeVerifyEmail, tokenHash, now.Add(s.cfg.VerifyEmailTTL), now)
	})
	switch {
	case errors.Is(err, errAlreadyVerified):
		return ""
	case err != nil:
		s.log.WarnContext(ctx, "repeat signup: refresh failed", "error", err)
		return ""
	}
	return plain
}

// completePendingAccount finishes an account that open signup left unverified,
// when a valid invitation for its address now arrives (the deployment switched to
// invite-only, or an operator invited the person): the invitation proves the
// address, so the pending password is replaced and the account is verified. A
// verified account is never touched: that is ErrEmailTaken, which rolls the
// transaction back and keeps the invitation unused.
func (s *Service) completePendingAccount(ctx context.Context, tx domain.Repository, existing *domain.User, inviteHash []byte, hash string, now time.Time) error {
	if _, err := tx.Update(ctx, existing.ID, func(u *domain.User) ([]events.Event, error) {
		if u.Verified() {
			return nil, domain.ErrEmailTaken
		}
		u.ChangePassword(hash, now)
		u.VerifyEmail(now)
		return []events.Event{events.EmailVerifiedV1{UserID: u.ID, At: now}}, nil
	}); err != nil {
		return err
	}
	return tx.LinkInviteUser(ctx, inviteHash, existing.ID)
}
