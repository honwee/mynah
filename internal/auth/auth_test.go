package auth

import (
	"context"
	"crypto/rand"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"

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

// Only single-row reads are expected. A write (including on a rejected
// password change) would hit the nil embedded DBConn and fail the test.
type readOnlyDB struct {
	core.DBConn
	reads int
	row   testRow
}

type testRow func(...any) error

func (r testRow) Scan(dest ...any) error { return r(dest...) }

func (db *readOnlyDB) QueryRow(context.Context, string, ...any) pgx.Row {
	db.reads++
	return db.row
}

func TestVerifyTokenEpoch(t *testing.T) {
	key := []byte(rand.Text())
	outage := errors.New("database unavailable")
	for _, tc := range []struct {
		name      string
		sub, ver  any
		stored    int64
		lookupErr error
		wantErr   error
		wantReads int
	}{
		{"initial", "42", "0", 0, nil, nil, 1},
		{"full precision", "42", "9223372036854775807", math.MaxInt64, nil, nil, 1},
		{"stale", "42", "0", 1, nil, ErrBadToken, 1},
		{"future", "42", "2", 1, nil, ErrBadToken, 1},
		{"missing account", "42", "0", 0, pgx.ErrNoRows, ErrBadToken, 1},
		{"lookup failure", "42", "0", 0, outage, ErrVerificationUnavailable, 1},
		{"missing version", "42", nil, 0, nil, ErrBadToken, 0},
		{"empty", "42", "", 0, nil, ErrBadToken, 0},
		{"JSON number", "42", 0, 0, nil, ErrBadToken, 0},
		{"negative", "42", "-1", -1, nil, ErrBadToken, 0},
		{"sign", "42", "+1", 1, nil, ErrBadToken, 0},
		{"leading zero", "42", "01", 1, nil, ErrBadToken, 0},
		{"fraction", "42", "1.0", 1, nil, ErrBadToken, 0},
		{"overflow", "42", "9223372036854775808", 0, nil, ErrBadToken, 0},
		{"missing subject", nil, "0", 0, nil, ErrBadToken, 0},
		{"zero subject", "0", "0", 0, nil, ErrBadToken, 0},
		{"negative subject", "-1", "0", 0, nil, ErrBadToken, 0},
		{"numeric subject", 42, "0", 0, nil, ErrBadToken, 0},
		{"partial subject", "42x", "0", 0, nil, ErrBadToken, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			claims := jwt.MapClaims{"usr": "operator", "exp": time.Now().Add(time.Hour).Unix()}
			if tc.sub != nil {
				claims["sub"] = tc.sub
			}
			if tc.ver != nil {
				claims["ver"] = tc.ver
			}
			token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(key)
			if err != nil {
				t.Fatal(err)
			}
			db := &readOnlyDB{row: func(dest ...any) error {
				*dest[0].(*int64) = tc.stored
				return tc.lookupErr
			}}
			p := &Provider{db: db, secret: key, revokeOnChange: true}
			got, err := p.Verify(t.Context(), token)
			if !errors.Is(err, tc.wantErr) || (got == nil) != (tc.wantErr != nil) || db.reads != tc.wantReads {
				t.Fatalf("Verify = (%v, %v), reads = %d, want error %v and %d reads", got, err, db.reads, tc.wantErr, tc.wantReads)
			}
		})
	}
}

func TestLoginClaimsAndStatelessVerification(t *testing.T) {
	password := rand.Text()
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	db := &readOnlyDB{row: func(dest ...any) error {
		*dest[0].(*int64) = 42
		*dest[1].(*string) = string(hash)
		*dest[2].(*bool) = true
		*dest[3].(*int64) = math.MaxInt64
		return nil
	}}
	key := []byte(rand.Text())
	for _, enabled := range []bool{false, true} {
		p := &Provider{db: db, secret: key, revokeOnChange: enabled}
		token, mustChange, err := p.Login(t.Context(), "operator", password)
		if err != nil || !mustChange {
			t.Fatalf("Login: mustChange=%t, err=%v", mustChange, err)
		}
		parsed, err := jwt.Parse(token, func(*jwt.Token) (any, error) { return key, nil })
		if err != nil {
			t.Fatal(err)
		}
		claims := parsed.Claims.(jwt.MapClaims)
		if claims["sub"] != "42" || claims["usr"] != "operator" || claims["iat"] == nil || claims["exp"] == nil {
			t.Error("missing or incorrect standard login claims")
		}
		if enabled {
			if len(claims) != 5 || claims["ver"] != "9223372036854775807" {
				t.Error("expected full-precision decimal-string ver")
			}
		} else if len(claims) != 4 {
			t.Error("default token shape changed")
		}
		// No DB configured: neither an unversioned nor a versioned token
		// should require a lookup when verification is stateless.
		off := &Provider{secret: key}
		if id, err := off.Verify(t.Context(), token); err != nil || id == nil || id.ID != 42 {
			t.Errorf("stateless Verify = (%v, %v)", id, err)
		}
	}
	if db.reads != 2 {
		t.Errorf("expected one read per login, got %d total", db.reads)
	}
}

func TestWrongOldPasswordDoesNotWrite(t *testing.T) {
	hash, err := bcrypt.GenerateFromPassword([]byte(rand.Text()), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	db := &readOnlyDB{row: func(dest ...any) error {
		*dest[0].(*string) = string(hash)
		return nil
	}}
	for _, enabled := range []bool{false, true} {
		p := &Provider{db: db, revokeOnChange: enabled}
		if err := p.ChangePassword(t.Context(), &core.Identity{ID: 42}, rand.Text(), rand.Text()); !errors.Is(err, ErrBadCredentials) {
			t.Fatalf("ChangePassword = %v, want ErrBadCredentials", err)
		}
	}
}
