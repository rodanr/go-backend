package service

import (
	"time"

	"example.com/go-backend/internal/identity/domain"

	"example.com/go-backend/internal/platform/token"
)

// Session is a freshly issued token pair. The plaintext tokens exist only in
// this value: the database holds hashes.
type Session struct {
	AccessToken    string
	AccessExpires  time.Time
	RefreshToken   string
	RefreshExpires time.Time
}

// newTokens generates a pair and returns both the client-facing Session and the
// hashes to store.
func (s *Service) newTokens(now time.Time) (Session, domain.Tokens, error) {
	access, accessHash, err := token.New(domain.TokenPrefixAccess)
	if err != nil {
		return Session{}, domain.Tokens{}, err
	}
	refresh, refreshHash, err := token.New(domain.TokenPrefixRefresh)
	if err != nil {
		return Session{}, domain.Tokens{}, err
	}
	sess := Session{
		AccessToken: access, AccessExpires: now.Add(s.cfg.AccessTTL),
		RefreshToken: refresh, RefreshExpires: now.Add(s.cfg.RefreshTTL),
	}
	return sess, domain.Tokens{
		AccessHash: accessHash, AccessExpires: sess.AccessExpires,
		RefreshHash: refreshHash, RefreshExpires: sess.RefreshExpires,
	}, nil
}
