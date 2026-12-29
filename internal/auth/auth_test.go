package auth

import (
	"crypto/rand"
	"errors"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"mynah/core"
)

func TestProviderVerify(t *testing.T) {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	p := &Provider{secret: key}
	sign := func(method jwt.SigningMethod, claims jwt.MapClaims, key []byte) string {
		t.Helper()
		token, err := jwt.NewWithClaims(method, claims).SignedString(key)
		if err != nil {
			t.Fatal(err)
		}
		return token
	}

	now := time.Now()
	future := now.Add(time.Hour).Unix()
	valid := jwt.MapClaims{"sub": "42", "usr": "operator", "exp": future}
	token := sign(jwt.SigningMethodHS256, valid, key)
	t.Run("valid HS256", func(t *testing.T) {
		got, err := p.Verify(t.Context(), token)
		want := core.Identity{ID: 42, Username: "operator"}
		if err != nil || got == nil || *got != want {
			t.Fatalf("Verify returned (%+v, %v), want (%+v, nil)", got, err, want)
		}
	})

	wrongKey := append([]byte(nil), key...)
	wrongKey[0] ^= 1
	expired := jwt.MapClaims{"sub": "42", "usr": "operator", "exp": now.Add(-time.Hour).Unix()}
	missingUser := jwt.MapClaims{"sub": "42", "exp": future}
	for _, tc := range []struct{ name, token string }{
		{"wrong signing key", sign(jwt.SigningMethodHS256, valid, wrongKey)},
		{"expired", sign(jwt.SigningMethodHS256, expired, key)},
		{"malformed", "malformed"},
		{"unexpected algorithm", sign(jwt.SigningMethodHS512, valid, key)},
		{"missing username", sign(jwt.SigningMethodHS256, missingUser, key)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := p.Verify(t.Context(), tc.token)
			if got != nil || !errors.Is(err, ErrBadToken) {
				t.Fatalf("Verify returned (%+v, %v), want (nil, ErrBadToken)", got, err)
			}
		})
	}
}
