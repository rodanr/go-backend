package token_test

import (
	"bytes"
	"strings"
	"testing"

	"example.com/go-backend/internal/platform/token"
)

const (
	prefixA = "at_"
	prefixR = "rt_"
)

func TestNewIsUniqueWellFormedAndHashesConsistently(t *testing.T) {
	t.Parallel()

	seen := map[string]bool{}
	for range 500 {
		plain, hash, err := token.New(prefixA)
		if err != nil {
			t.Fatal(err)
		}
		if seen[plain] {
			t.Fatal("duplicate token")
		}
		seen[plain] = true
		if !token.WellFormed(plain, prefixA) {
			t.Fatalf("malformed token %q", plain)
		}
		if !bytes.Equal(hash, token.Hash(plain)) || len(hash) != 32 {
			t.Fatal("hash must be the 32-byte SHA-256 of the token")
		}
	}
}

func TestWellFormedRejectsJunk(t *testing.T) {
	t.Parallel()

	plain, _, _ := token.New(prefixR)
	for name, s := range map[string]string{
		"wrong prefix": strings.Replace(plain, prefixR, prefixA, 1),
		"too short":    plain[:len(plain)-1],
		"too long":     plain + "x",
		"empty":        "",
		"prefix only":  prefixR,
	} {
		if token.WellFormed(s, prefixR) {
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
