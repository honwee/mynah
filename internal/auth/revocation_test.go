package auth_test

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"

	"mynah/core"
	"mynah/internal/auth"
	"mynah/internal/config"
	"mynah/internal/control"
	"mynah/internal/store"
)

func adminDB(t *testing.T) (*store.Store, string) {
	t.Helper()
	dsn := os.Getenv("MYNAH_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set MYNAH_TEST_DATABASE_URL to a PostgreSQL database with CREATE SCHEMA privileges")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "test_admin_" + strings.ToLower(rand.Text())
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(t.Context(), sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("CREATE SCHEMA " + schema)
	t.Cleanup(func() {
		if _, err := pool.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Error(err)
		}
	})

	// Only admins and settings are needed from the baseline, so plain PostgreSQL suffices.
	migration := func(name string) string {
		t.Helper()
		sql, err := os.ReadFile("../store/migrations/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return string(sql)
	}
	base := migration("0001_init.sql")
	start, end := strings.Index(base, "CREATE TABLE admins"), strings.Index(base, "CREATE TABLE knowledge_bases")
	if start < 0 || end <= start {
		t.Fatal("could not locate the baseline admin and settings tables")
	}
	exec(base[start:end])
	// Migrate an existing admin and keep provider bootstrap from logging a password.
	password := rand.Text()
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	exec("INSERT INTO admins (username, password_hash) VALUES ('admin', $1)", string(hash))
	exec(migration("0012_admin_token_epoch.sql"))
	var epoch int64
	if err := pool.QueryRow(t.Context(), "SELECT token_epoch FROM admins").Scan(&epoch); err != nil || epoch != 0 {
		t.Fatalf("migrated epoch = %d, want 0, err=%v", epoch, err)
	}
	return &store.Store{Pool: pool}, password
}

func enforcedProvider(t *testing.T, db *store.Store) *auth.Provider {
	t.Helper()
	p, err := auth.NewWithOptions(t.Context(), db, auth.Options{RevokeTokensOnPasswordChange: true})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func login(t *testing.T, p *auth.Provider, password string, mustChange bool, version string) string {
	t.Helper()
	token, change, err := p.Login(t.Context(), "admin", password)
	if err != nil || change != mustChange {
		t.Fatalf("login must_change_password = %v, want %v, err=%v", change, mustChange, err)
	}
	claims := jwt.MapClaims{}
	if _, _, err := jwt.NewParser().ParseUnverified(token, claims); err != nil {
		t.Fatal(err)
	}
	if ver, exists := claims["ver"]; exists != (version != "") || (exists && ver != version) {
		t.Fatalf("unexpected ver claim %v (present=%v), expected version %q", ver, exists, version)
	}
	return token
}

func verify(t *testing.T, p *auth.Provider, token string, want error) *core.Identity {
	t.Helper()
	id, err := p.Verify(t.Context(), token)
	if !errors.Is(err, want) || (id == nil) != (want != nil) {
		t.Fatalf("Verify returned (%+v, %v), want error %v", id, err, want)
	}
	return id
}

func TestPasswordRevokesBothLogins(t *testing.T) {
	db, old := adminDB(t)
	p := enforcedProvider(t, db)
	// Separate the first two JWTs, then freeze the application clock across
	// the second login, password change and fresh login, even under -race.
	synctest.Test(t, func(t *testing.T) {
		first := login(t, p, old, true, "0")
		time.Sleep(time.Second)
		issued := time.Now().Unix()
		second := login(t, p, old, true, "0")
		if first == second {
			t.Fatal("expected two distinct sessions")
		}
		firstID := verify(t, p, first, nil)
		if err := p.ChangePassword(t.Context(), firstID, rand.Text(), rand.Text()); !errors.Is(err, auth.ErrBadCredentials) {
			t.Fatalf("incorrect old password error = %v, want ErrBadCredentials", err)
		}
		verify(t, p, first, nil)
		id := verify(t, p, second, nil)
		next := rand.Text()
		if err := p.ChangePassword(t.Context(), id, old, next); err != nil {
			t.Fatal(err)
		}
		verify(t, p, first, auth.ErrBadToken)
		verify(t, p, second, auth.ErrBadToken)
		fresh := login(t, p, next, false, "1")
		if time.Now().Unix() != issued {
			t.Fatal("expected both logins and rotation in one application-clock second")
		}
		restarted := enforcedProvider(t, db)
		verify(t, restarted, first, auth.ErrBadToken)
		verify(t, restarted, second, auth.ErrBadToken)
		verify(t, restarted, fresh, nil)
		if _, _, err := restarted.Login(t.Context(), "admin", old); !errors.Is(err, auth.ErrBadCredentials) {
			t.Fatalf("old password login error = %v, want ErrBadCredentials", err)
		}
		rollback, err := auth.New(t.Context(), db)
		if err != nil {
			t.Fatal(err)
		}
		verify(t, rollback, second, nil)
	})
}

func TestPasswordChangeWithEnforcementOff(t *testing.T) {
	db, old := adminDB(t)
	on := enforcedProvider(t, db)
	versioned := login(t, on, old, true, "0")
	off, err := auth.New(t.Context(), db)
	if err != nil {
		t.Fatal(err)
	}
	unversioned := login(t, off, old, true, "")
	verify(t, on, unversioned, auth.ErrBadToken)
	id := verify(t, off, versioned, nil)
	next := rand.Text()
	if err := off.ChangePassword(t.Context(), id, old, next); err != nil {
		t.Fatal(err)
	}
	on = enforcedProvider(t, db)
	verify(t, on, versioned, auth.ErrBadToken)
	verify(t, on, login(t, on, next, false, "1"), nil)
	verify(t, off, unversioned, nil)
	verify(t, off, versioned, nil)
}

func TestConcurrentPasswordChanges(t *testing.T) {
	db, old := adminDB(t)
	p := enforcedProvider(t, db)
	token := login(t, p, old, true, "0")
	id := verify(t, p, token, nil)
	passwords := [2]string{rand.Text(), rand.Text()}
	var errs [2]error
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range passwords {
		wg.Go(func() {
			<-start
			errs[i] = p.ChangePassword(t.Context(), id, old, passwords[i])
		})
	}
	close(start)
	wg.Wait()
	winner := 0
	if errs[0] != nil {
		winner = 1
	}
	if errs[winner] != nil || !errors.Is(errs[1-winner], auth.ErrBadCredentials) {
		t.Fatalf("concurrent changes returned %v, want one success and one ErrBadCredentials", errs)
	}
	verify(t, p, token, auth.ErrBadToken)
	verify(t, p, login(t, p, passwords[winner], false, "1"), nil)
}

func TestCloudFirstBootBeforePasswordChange(t *testing.T) {
	db, password := adminDB(t)
	cfg, err := config.NewManager(t.Context(), db, nil)
	if err != nil {
		t.Fatal(err)
	}
	h := control.New(control.Deps{Auth: enforcedProvider(t, db), DB: db, Config: cfg}).Handler()
	body := fmt.Sprintf(`{"username":"admin","password":%q}`, password)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var login struct {
		Data struct {
			Token      string `json:"token"`
			MustChange bool   `json:"must_change_password"`
		} `json:"data"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &login) != nil || !login.Data.MustChange || login.Data.Token == "" {
		t.Fatalf("expected initial login with password change pending, HTTP %d", rec.Code)
	}
	req = httptest.NewRequest(http.MethodPut, "/api/v1/config/avatar", strings.NewReader(`{"current":"luna"}`))
	req.Header.Set("Authorization", "Bearer "+login.Data.Token)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || cfg.Current().Avatar.Current != "luna" {
		t.Fatalf("first_boot failed to select Luna, HTTP %d", rec.Code)
	}
}
