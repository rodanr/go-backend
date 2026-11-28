package identity

import (
	"time"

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
func (s *Service) newTokens(now time.Time) (Session, Tokens, error) {
	access, accessHash, err := token.New(TokenPrefixAccess)
	if err != nil {
		return Session{}, Tokens{}, err
	}
	refresh, refreshHash, err := token.New(TokenPrefixRefresh)
	if err != nil {
		return Session{}, Tokens{}, err
	}
	sess := Session{
		AccessToken: access, AccessExpires: now.Add(s.cfg.AccessTTL),
		RefreshToken: refresh, RefreshExpires: now.Add(s.cfg.RefreshTTL),
	}
	return sess, Tokens{
		AccessHash: accessHash, AccessExpires: sess.AccessExpires,
		RefreshHash: refreshHash, RefreshExpires: sess.RefreshExpires,
	}, nil
}
