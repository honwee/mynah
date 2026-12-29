package control

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mynah/core"
	"mynah/internal/auth"
)

type authTestProvider struct {
	token      string
	ident      core.Identity
	mustChange bool
	loginErr   error
	verifyErr  error
	changeErr  error

	loginUser, loginPassword string
	verifyCalls              int
	changedFor               *core.Identity
	oldPassword, newPassword string
}

func (p *authTestProvider) Login(_ context.Context, username, password string) (string, bool, error) {
	p.loginUser, p.loginPassword = username, password
	return p.token, p.mustChange, p.loginErr
}

func (p *authTestProvider) Verify(_ context.Context, token string) (*core.Identity, error) {
	p.verifyCalls++
	if p.verifyErr != nil {
		return nil, p.verifyErr
	}
	if token == "" || token != p.token {
		return nil, auth.ErrBadToken
	}
	return &p.ident, nil
}

func (p *authTestProvider) ChangePassword(_ context.Context, id *core.Identity, oldPw, newPw string) error {
	p.changedFor, p.oldPassword, p.newPassword = id, oldPw, newPw
	return p.changeErr
}

func serveAuth(t *testing.T, p core.AuthProvider, req *http.Request, wantStatus int, wantMsg string) map[string]any {
	t.Helper()
	rec := httptest.NewRecorder()
	New(Deps{Auth: p}).Handler().ServeHTTP(rec, req)
	if rec.Code != wantStatus {
		t.Fatalf("HTTP status = %d, want %d", rec.Code, wantStatus)
	}
	var resp struct {
		Code *int           `json:"code"`
		Msg  string         `json:"msg"`
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	wantCode := wantStatus
	if wantStatus == http.StatusOK {
		wantCode = 0
	} else if resp.Data != nil {
		t.Error("error response included data")
	}
	if resp.Code == nil {
		t.Fatal("missing response code")
	}
	if *resp.Code != wantCode || resp.Msg != wantMsg {
		t.Fatalf("response code and message = (%d, %q), want (%d, %q)", *resp.Code, resp.Msg, wantCode, wantMsg)
	}
	return resp.Data
}

func TestAuthLogin(t *testing.T) {
	for _, tc := range []struct {
		name       string
		mustChange bool
		err        error
		status     int
		msg        string
	}{
		{"first login", true, nil, http.StatusOK, ""},
		{"returning user", false, nil, http.StatusOK, ""},
		{"bad credentials", false, auth.ErrBadCredentials, http.StatusUnauthorized, "invalid username or password"},
		{"provider error", false, errors.New("provider unavailable"), http.StatusInternalServerError, "login failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &authTestProvider{token: rand.Text(), mustChange: tc.mustChange, loginErr: tc.err}
			username, password := rand.Text(), rand.Text()
			body := fmt.Sprintf(`{"username":%q,"password":%q}`, username, password)
			req := httptest.NewRequest("POST", "/api/v1/auth/login", strings.NewReader(body))
			data := serveAuth(t, p, req, tc.status, tc.msg)
			if p.verifyCalls != 0 || p.loginUser != username || p.loginPassword != password {
				t.Error("public login did not pass the supplied credentials directly to Login")
			}
			if tc.err == nil && (data["token"] != p.token || data["must_change_password"] != tc.mustChange) {
				t.Error("login response did not include the provider's token and must_change_password flag")
			}
		})
	}
}

func TestAuthRequiresBearer(t *testing.T) {
	passwordBody := fmt.Sprintf(`{"old_password":%q,"new_password":%q}`, rand.Text(), rand.Text())
	for _, tc := range []struct {
		name, header, msg string
		verifyCalls       int
	}{
		{"missing", "", "missing bearer token", 0},
		{"empty", "Bearer ", "missing bearer token", 0},
		{"wrong scheme", "Basic " + rand.Text(), "missing bearer token", 0},
		{"invalid", "Bearer " + rand.Text(), "invalid or expired token", 1},
	} {
		for _, route := range []struct{ method, path, body string }{
			{"GET", "/api/v1/auth/me", ""},
			{"POST", "/api/v1/auth/password", passwordBody},
		} {
			t.Run(route.method+"/"+tc.name, func(t *testing.T) {
				p := &authTestProvider{}
				req := httptest.NewRequest(route.method, route.path, strings.NewReader(route.body))
				if tc.header != "" {
					req.Header.Set("Authorization", tc.header)
				}
				serveAuth(t, p, req, http.StatusUnauthorized, tc.msg)
				if p.verifyCalls != tc.verifyCalls || p.changedFor != nil || p.newPassword != "" {
					t.Errorf("Verify called %d times, want %d and no password change", p.verifyCalls, tc.verifyCalls)
				}
			})
		}
	}
}

func TestAuthMe(t *testing.T) {
	p := &authTestProvider{token: rand.Text(), ident: core.Identity{ID: 19, Username: "operator"}}
	req := httptest.NewRequest("GET", "/api/v1/auth/me", nil)
	req.Header.Set("Authorization", "Bearer "+p.token)
	data := serveAuth(t, p, req, http.StatusOK, "")
	if p.verifyCalls != 1 || data["id"] != float64(p.ident.ID) || data["username"] != p.ident.Username {
		t.Errorf("expected verified identity %+v, got %v", p.ident, data)
	}
}

func TestAuthVerificationFailure(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		status int
		msg    string
	}{
		{"rejected", fmt.Errorf("stale: %w", auth.ErrBadToken), http.StatusUnauthorized, "invalid or expired token"},
		{"legacy provider", errors.New("rejected by provider"), http.StatusUnauthorized, "invalid or expired token"},
		{"unavailable", fmt.Errorf("%w: internal database error", auth.ErrVerificationUnavailable), http.StatusServiceUnavailable, "authentication temporarily unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &authTestProvider{token: rand.Text(), verifyErr: tc.err}
			body := fmt.Sprintf(`{"old_password":%q,"new_password":%q}`, rand.Text(), rand.Text())
			req := httptest.NewRequest("POST", "/api/v1/auth/password", strings.NewReader(body))
			req.Header.Set("Authorization", "Bearer "+p.token)
			serveAuth(t, p, req, tc.status, tc.msg)
			if p.verifyCalls != 1 || p.changedFor != nil {
				t.Fatal("failed verification must stop before ChangePassword")
			}
		})
	}
}

func TestAuthPassword(t *testing.T) {
	const tooShort = "new password must be at least 8 characters"
	for _, tc := range []struct {
		name, newPw string
		err         error
		status      int
		msg         string
	}{
		{"incorrect old password", rand.Text(), auth.ErrBadCredentials, http.StatusUnauthorized, "old password incorrect"},
		{"rejected new password", rand.Text()[:7], errors.New(tooShort), http.StatusBadRequest, tooShort},
		{"rotated", rand.Text(), nil, http.StatusOK, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &authTestProvider{token: rand.Text(), ident: core.Identity{ID: 23, Username: "operator"}, changeErr: tc.err}
			oldPw := rand.Text()
			body := fmt.Sprintf(`{"old_password":%q,"new_password":%q}`, oldPw, tc.newPw)
			req := httptest.NewRequest("POST", "/api/v1/auth/password", strings.NewReader(body))
			req.Header.Set("Authorization", "Bearer "+p.token)
			data := serveAuth(t, p, req, tc.status, tc.msg)
			if p.verifyCalls != 1 || p.changedFor == nil || *p.changedFor != p.ident {
				t.Error("ChangePassword did not receive the verified identity")
			}
			if p.oldPassword != oldPw || p.newPassword != tc.newPw {
				t.Error("ChangePassword did not receive the submitted passwords")
			}
			if tc.err == nil && (len(data) != 1 || data["changed"] != true) {
				t.Error("expected only changed=true in the legacy response")
			}
		})
	}
}

type authTestPolicy struct {
	*authTestProvider
	reauth bool
}

func (p authTestPolicy) ReauthRequiredAfterPasswordChange() bool { return p.reauth }

func TestAuthPasswordReauthentication(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		p := authTestPolicy{&authTestProvider{token: rand.Text()}, enabled}
		body := fmt.Sprintf(`{"old_password":%q,"new_password":%q}`, rand.Text(), rand.Text())
		req := httptest.NewRequest("POST", "/api/v1/auth/password", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+p.token)
		data := serveAuth(t, p, req, http.StatusOK, "")
		want := map[string]any{"changed": true}
		if enabled {
			want["reauth_required"] = true
		}
		if !maps.Equal(data, want) {
			t.Errorf("reauth=%t: expected exactly %v", enabled, want)
		}
	}
}
