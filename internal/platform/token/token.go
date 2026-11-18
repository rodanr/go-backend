// Package token generates and hashes opaque bearer secrets (access tokens,
// refresh tokens, email tokens, invite codes).
//
// Tokens are 256 bits from crypto/rand and are never stored: only their SHA-256
// hash is. SHA-256 (not a slow password hash) is the right tool because the input
// is already high-entropy, so an attacker cannot brute-force it, and lookups by
// hash stay fast. A recognisable prefix makes leaked tokens easy to spot in
// logs and by secret scanners.
package token

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"strings"
)

// Prefixes identify what a token is for.
const (
	PrefixAccess  = "at_"
	PrefixRefresh = "rt_"
	PrefixEmail   = "et_"
	PrefixInvite  = "iv_"
)

const (
	secretBytes = 32
	// secretLen is the length of the base64url encoding of secretBytes.
	secretLen = 43
)

// New returns a fresh token with the given prefix and the hash to store.
func New(prefix string) (plain string, hash []byte, err error) {
	b := make([]byte, secretBytes)
	if _, err := rand.Read(b); err != nil {
		return "", nil, fmt.Errorf("generate token: %w", err)
	}
	plain = prefix + base64.RawURLEncoding.EncodeToString(b)
	return plain, Hash(plain), nil
}

// Hash returns the SHA-256 of the full token string.
func Hash(plain string) []byte {
	sum := sha256.Sum256([]byte(plain))
	return sum[:]
}

// WellFormed reports whether s has the given prefix and the exact length of a
// token we issue. Checking this first rejects junk without a database lookup.
func WellFormed(s, prefix string) bool {
	return strings.HasPrefix(s, prefix) && len(s) == len(prefix)+secretLen
}
