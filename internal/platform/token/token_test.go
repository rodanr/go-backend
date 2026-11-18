package token_test

import (
	"bytes"
	"strings"
	"testing"

	"example.com/go-backend/internal/platform/token"
)

func TestNewIsUniqueWellFormedAndHashesConsistently(t *testing.T) {
	t.Parallel()

	seen := map[string]bool{}
	for range 500 {
		plain, hash, err := token.New(token.PrefixAccess)
		if err != nil {
			t.Fatal(err)
		}
		if seen[plain] {
			t.Fatal("duplicate token")
		}
		seen[plain] = true
		if !token.WellFormed(plain, token.PrefixAccess) {
			t.Fatalf("malformed token %q", plain)
		}
		if !bytes.Equal(hash, token.Hash(plain)) || len(hash) != 32 {
			t.Fatal("hash must be the 32-byte SHA-256 of the token")
		}
	}
}

func TestWellFormedRejectsJunk(t *testing.T) {
	t.Parallel()

	plain, _, _ := token.New(token.PrefixRefresh)
	for name, s := range map[string]string{
		"wrong prefix": strings.Replace(plain, token.PrefixRefresh, token.PrefixAccess, 1),
		"too short":    plain[:len(plain)-1],
		"too long":     plain + "x",
		"empty":        "",
		"prefix only":  token.PrefixRefresh,
	} {
		if token.WellFormed(s, token.PrefixRefresh) {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestHashesDifferForDifferentTokens(t *testing.T) {
	t.Parallel()
	if bytes.Equal(token.Hash("at_a"), token.Hash("at_b")) {
		t.Fatal("distinct tokens must not collide")
	}
}
