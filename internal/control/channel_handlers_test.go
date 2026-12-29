package control

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pion/webrtc/v4"

	"mynah/core"
	"mynah/internal/avatarcatalog"
	"mynah/internal/channel"
	"mynah/internal/clientfactory"
	"mynah/internal/config"
	"mynah/internal/session"
	"mynah/internal/signaling"
	"mynah/internal/store"
)

// Use an isolated schema on every pool connection, including those used by
// concurrent PATCHes and by the registry (which clears the session ledger).
func channelTestServer(t *testing.T) *Server {
	t.Helper()
	dsn := os.Getenv("MYNAH_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set MYNAH_TEST_DATABASE_URL to a PostgreSQL database with CREATE SCHEMA privileges")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "test_channels_" + randToken()
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(t.Context(), "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := pool.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Error(err)
		}
	})

	// Only the channel migrations are needed. Plain PostgreSQL suffices.
	for _, name := range []string{"0002_channels.sql", "0003_channel_display.sql", "0008_channel_brand_logo.sql"} {
		sql, err := os.ReadFile("../store/migrations/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(t.Context(), string(sql)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO channels (slug, name, config) VALUES ('audio', 'Audio', '{"audio_only": true}')`); err != nil {
		t.Fatal(err)
	}
	return &Server{deps: Deps{DB: &store.Store{Pool: pool}, VisitorTLSListen: ":8443"}}
}

func patchChannel(s *Server, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("PATCH", "/api/v1/channels/1", strings.NewReader(body))
	req.SetPathValue("id", "1")
	rec := httptest.NewRecorder()
	s.handleChannelUpdate(rec, req)
	return rec
}

func avatarChannelServer(t *testing.T) *Server {
	t.Helper()
	s := channelTestServer(t)
	prev := avatarcatalog.BakedAvatars()
	avatarcatalog.SetBaked([]avatarcatalog.Baked{
		{ID: "bake:guide", Name: "guide", Engine: "musetalk", Path: "/bakes/guide"},
	})
	t.Cleanup(func() { avatarcatalog.SetBaked(prev) })
	s.deps.AllowChannelAvatarEdit = true
	s.deps.ResolveAvatarSource = func(id string) string { return avatarcatalog.ResolveAny(id, "/assets") }
	var err error
	s.deps.Config, err = config.NewManager(t.Context(), nil, map[string]json.RawMessage{
		"avatar": json.RawMessage(`{"current":"f"}`),
		"tts":    json.RawMessage(`{"voice_seeds":{"reader":42}}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	s.deps.Channels, err = channel.NewRegistry(t.Context(), s.deps.DB, clientfactory.Deps{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.deps.DB.Pool.Exec(t.Context(), `
		UPDATE channels SET slug='guide', name='Guide', max_concurrent=2,
			access_mode='token', access_token='original', brand_name='Museum', brand_logo='/logo.png',
			config='{"avatar":"bake:guide","brain":{"mode":"local"},"tts":{"voice":"old","seed":7,"extra":true},
				"llm":{"system_prompt":"Explain the exhibits"},"greeting":"Welcome",
				"rag":{"enabled":true,"top_k":9}}'`); err != nil {
		t.Fatal(err)
	}
	return s
}

func resolveGuide(t *testing.T, s *Server) (*channel.Channel, *session.ClientBundle) {
	t.Helper()
	ch, err := s.deps.Channels.Resolve(t.Context(), "guide")
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.deps.Channels.Bundle(t.Context(), ch)
	if err != nil {
		t.Fatal(err)
	}
	return ch, b
}

func expectChannelPatch(t *testing.T, s *Server, body string, want int) {
	t.Helper()
	if rec := patchChannel(s, body); rec.Code != want {
		t.Fatalf("PATCH %s returned %d, want %d: %s", body, rec.Code, want, rec.Body)
	}
}

func TestChannelAvatarPatch(t *testing.T) {
	s := avatarChannelServer(t)
	before, active := resolveGuide(t, s)
	s.deps.AllowChannelAvatarEdit = false
	expectChannelPatch(t, s, `{"avatar":"f"}`, 200)
	expectChannelPatch(t, s, `{"avatar":{"ignored":true},"name":"Edited"}`, 200)
	want := *before
	want.Name = "Edited"
	if got, b := resolveGuide(t, s); !reflect.DeepEqual(*got, want) || b != active {
		t.Fatal("feature disabled: expected only the name to change")
	}

	s.deps.AllowChannelAvatarEdit = true
	const edit = `{"avatar":" f ","voice":"reader","access_mode":"token"}`
	expectChannelPatch(t, s, edit, 200)
	want.Version++
	want.Snapshot.Avatar = "f"
	want.Snapshot.TTS.Voice, want.Snapshot.TTS.Seed = "reader", 42
	after, next := resolveGuide(t, s)
	if !reflect.DeepEqual(*after, want) {
		t.Fatal("expected only avatar, voice, seed and one version bump to change")
	}
	var extra bool
	if err := s.deps.DB.Pool.QueryRow(t.Context(), "SELECT config->'tts'->'extra' FROM channels").Scan(&extra); err != nil || !extra {
		t.Fatalf("lost unknown frozen field: %v", err)
	}
	if next == active || next.Avatar != "f" || next.Engine != "flashhead" || next.TTS.Voice != "reader" ||
		active.Avatar != "bake:guide" || active.Engine != "musetalk" || active.TTS.Voice != "old" {
		t.Fatal("expected the new appearance and voice only on the next bundle")
	}
	expectChannelPatch(t, s, edit, 200)
	if got, b := resolveGuide(t, s); got.Version != want.Version || b != next {
		t.Fatal("identical PATCH bumped version or invalidated the bundle")
	}
}

func TestChannelAvatarStaleSave(t *testing.T) {
	s := avatarChannelServer(t)
	// Interleave a second edit between the first read and write. A stale
	// quota decision must never commit with the newer allocation.
	s.deps.ResolveAvatarSource = func(id string) string {
		expectChannelPatch(t, s, `{"max_concurrent":1,"name":"Newer"}`, 200)
		return "/assets/portrait"
	}
	expectChannelPatch(t, s, `{"avatar":"f","voice":"reader","name":"Stale"}`, 409)
	ch, _ := resolveGuide(t, s)
	if ch.Name != "Newer" || ch.MaxConcurrent != 1 || ch.Version != 1 || ch.Snapshot.Avatar != "bake:guide" {
		t.Fatal("stale avatar edit overwrote a concurrent save")
	}
}

func TestChannelAvatarPatchAudioOnly(t *testing.T) {
	s := channelTestServer(t)
	s.deps.AllowChannelAvatarEdit = true
	expectChannelPatch(t, s, `{"avatar":"bake:missing","name":"Edited"}`, 200)
	var ok bool
	if err := s.deps.DB.Pool.QueryRow(t.Context(), `
		SELECT name='Edited' AND version=1 AND config='{"audio_only":true}' FROM channels`).Scan(&ok); err != nil || !ok {
		t.Fatalf("expected audio-only PATCH to update only metadata, err=%v", err)
	}
}

func storedChannel(t *testing.T, s *Server) string {
	t.Helper()
	var row string
	if err := s.deps.DB.Pool.QueryRow(t.Context(), "SELECT to_jsonb(c)::text FROM channels c WHERE id=1").Scan(&row); err != nil {
		t.Fatal(err)
	}
	return row
}

func TestChannelAvatarPatchRollback(t *testing.T) {
	s := avatarChannelServer(t)
	if _, err := s.deps.DB.Pool.Exec(t.Context(), `ALTER TABLE channels ADD CHECK (config->>'avatar' <> 'f')`); err != nil {
		t.Fatal(err)
	}
	before := storedChannel(t, s)
	_, active := resolveGuide(t, s)
	expectChannelPatch(t, s, `{"avatar":"bake:missing","access_mode":"public","name":"Invalid","voice":"reader"}`, 400)
	if got := storedChannel(t, s); got != before {
		t.Fatal("invalid avatar partially saved the PATCH")
	}
	rec := patchChannel(s, `{"avatar":"f","access_mode":"public","name":"Rejected","voice":"reader"}`)
	if rec.Code < 400 || storedChannel(t, s) != before {
		t.Fatalf("constraint violation returned %d or partially saved the PATCH", rec.Code)
	}
	if _, b := resolveGuide(t, s); b != active {
		t.Fatal("failed PATCH invalidated the bundle")
	}
}

type mixedChannelPool struct{ stubSessions }

func (mixedChannelPool) ListWorkers() []core.WorkerInfo {
	return []core.WorkerInfo{{Detail: "MuseTalk"}, {Detail: "MuseTalk"}, {Detail: "FlashHead"}}
}

func TestChannelAvatarQuota(t *testing.T) {
	s := avatarChannelServer(t)
	s.deps.Sessions = mixedChannelPool{}
	before := storedChannel(t, s)
	// Both the explicit portrait and the live fallback need the single FlashHead worker.
	expectChannelPatch(t, s, `{"avatar":"f","name":"Rejected"}`, 409)
	expectChannelPatch(t, s, `{"avatar":"  ","max_concurrent":2}`, 409)
	req := httptest.NewRequest("POST", "/api/v1/channels/1/republish", strings.NewReader(`{"avatar":"f"}`))
	req.SetPathValue("id", "1")
	rec := httptest.NewRecorder()
	s.handleChannelRepublish(rec, req)
	if rec.Code != 409 || storedChannel(t, s) != before {
		t.Fatalf("republish returned %d or rejected edits changed the channel", rec.Code)
	}
	// Even a reduction to two slots can't fit on the target worker.
	if _, err := s.deps.DB.Pool.Exec(t.Context(), "UPDATE channels SET max_concurrent=3"); err != nil {
		t.Fatal(err)
	}
	expectChannelPatch(t, s, `{"avatar":"nova","max_concurrent":2}`, 409)
	expectChannelPatch(t, s, `{"max_concurrent":2}`, 200)

	// A disabled channel holds no slots. Re-enable against the proposed binding,
	// including a clear that follows the global portrait.
	expectChannelPatch(t, s, `{"enabled":false}`, 200)
	expectChannelPatch(t, s, `{"avatar":"f"}`, 200)
	expectChannelPatch(t, s, `{"enabled":true}`, 409)
	expectChannelPatch(t, s, `{"enabled":true,"avatar":"bake:guide"}`, 200)
	expectChannelPatch(t, s, `{"enabled":false}`, 200)
	expectChannelPatch(t, s, `{"enabled":true,"avatar":""}`, 409)
	expectChannelPatch(t, s, `{"enabled":true}`, 200)
	expectChannelPatch(t, s, `{"avatar":"  ","max_concurrent":1}`, 200)
	if ch, _ := resolveGuide(t, s); ch.Snapshot.Avatar != "" || ch.MaxConcurrent != 1 {
		t.Fatal("expected a cleared binding and one slot")
	}
}

func TestChannelAvatarLegacyRepublishQuota(t *testing.T) {
	s := avatarChannelServer(t)
	s.deps.Sessions = mixedChannelPool{}
	s.deps.AllowChannelAvatarEdit = false
	// Legacy republish checks the stored MuseTalk allocation. Preserve that
	// behavior even though the resulting FlashHead allocation is too large.
	req := httptest.NewRequest("POST", "/api/v1/channels/1/republish", strings.NewReader(`{"avatar":"f"}`))
	req.SetPathValue("id", "1")
	rec := httptest.NewRecorder()
	s.handleChannelRepublish(rec, req)
	if rec.Code != 200 {
		t.Fatalf("legacy republish returned %d: %s", rec.Code, rec.Body)
	}
	s.deps.AllowChannelAvatarEdit = true
	// An existing over-allocation must not block a same-engine edit.
	expectChannelPatch(t, s, `{"avatar":"nova","max_concurrent":2}`, 200)
	if ch, _ := resolveGuide(t, s); ch.Snapshot.Avatar != "nova" || ch.Version != 3 {
		t.Fatal("same-engine edit was not persisted")
	}
}

func TestChannelAccessModeInvalid(t *testing.T) {
	for _, body := range []string{`{"access_mode":""}`, `{"access_mode":"private"}`} {
		if rec := patchChannel(&Server{}, body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s returned %d, want 400", body, rec.Code)
		}
	}
}

func TestChannelShareURL(t *testing.T) {
	s := &Server{deps: Deps{VisitorTLSListen: ":8443"}}
	req := httptest.NewRequest("GET", "https://[::1]:9443/api/v1/channels", nil)
	const base = "https://[::1]:8443/channel/audio"
	if got := s.shareURL(req, "audio", "token", "new"); got != base+"?k=new" {
		t.Errorf("private share URL = %q", got)
	}
	if got := s.shareURL(req, "audio", "public", "old"); got != base {
		t.Errorf("public share URL = %q", got)
	}
}

func TestChannelAccessTransitions(t *testing.T) {
	s := channelTestServer(t)
	pool := s.deps.DB.Pool
	const toToken = `{"access_mode":"token"}`
	for _, tc := range []struct {
		name, mode, token, patch, wantMode, wantToken string
	}{
		{"enable", "public", "", toToken, "token", "fresh"},
		{"ignore stale public token", "public", "old", toToken, "token", "fresh"},
		{"preserve", "token", "old", toToken, "token", "old"},
		{"repair", "token", "", toToken, "token", "fresh"},
		{"clear", "token", "old", `{"access_mode":"public"}`, "public", ""},
		{"omit", "token", "old", `{"name":"Edited"}`, "token", "old"},
		{"omit on broken channel", "token", "", `{"name":"Edited"}`, "token", ""},
		{"omit on public channel", "public", "old", `{"name":"Edited"}`, "public", "old"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := pool.Exec(t.Context(), "UPDATE channels SET access_mode=$1, access_token=$2", tc.mode, tc.token); err != nil {
				t.Fatal(err)
			}
			rec := patchChannel(s, tc.patch)
			var reply struct {
				Code int
				Data map[string]bool
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil {
				t.Fatal(err)
			}
			if rec.Code != 200 || reply.Code != 0 || len(reply.Data) != 1 || !reply.Data["updated"] {
				t.Fatalf("unexpected PATCH response (HTTP %d)", rec.Code)
			}
			var mode, token string
			if err := pool.QueryRow(t.Context(), "SELECT access_mode, access_token FROM channels").Scan(&mode, &token); err != nil {
				t.Fatal(err)
			}
			if mode != tc.wantMode {
				t.Errorf("mode = %q, want %q", mode, tc.wantMode)
			}
			if tc.wantToken == "fresh" {
				if raw, err := hex.DecodeString(token); err != nil || len(raw) != 16 || token == tc.token {
					t.Error("expected a fresh 16-byte hex token")
				}
			} else if token != tc.wantToken {
				t.Error("unexpected stored token")
			}
		})
	}
}

func TestConcurrentChannelTokenPatch(t *testing.T) {
	s := channelTestServer(t)
	pool := s.deps.DB.Pool
	// Count every change to the pair, including any intermediate state or
	// token overwritten before a GET could observe it.
	if _, err := pool.Exec(t.Context(), `
		CREATE TABLE access_changes (issued boolean);
		CREATE FUNCTION record_access_change() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			INSERT INTO access_changes VALUES (NEW.access_mode = 'token' AND NEW.access_token <> '');
			RETURN NEW;
		END $$;
		CREATE TRIGGER access_change AFTER UPDATE ON channels FOR EACH ROW
		WHEN (OLD.access_mode <> NEW.access_mode OR OLD.access_token <> NEW.access_token)
		EXECUTE FUNCTION record_access_change();`); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			<-start
			if rec := patchChannel(s, `{"access_mode":"token"}`); rec.Code != 200 {
				t.Errorf("PATCH returned %d", rec.Code)
			}
		})
	}
	close(start)
	wg.Wait()
	var changes, issued int
	if err := pool.QueryRow(t.Context(),
		"SELECT count(*), count(*) FILTER (WHERE issued) FROM access_changes").Scan(&changes, &issued); err != nil {
		t.Fatal(err)
	}
	if changes != 1 || issued != 1 {
		t.Fatalf("got %d access changes and %d tokens, want one atomic issuance", changes, issued)
	}
}

func TestChannelShareLinksAndAdmission(t *testing.T) {
	s := channelTestServer(t)
	registry, err := channel.NewRegistry(t.Context(), s.deps.DB, clientfactory.Deps{})
	if err != nil {
		t.Fatal(err)
	}
	mgr := session.NewManager(nil, nil, nil)
	visitor := signaling.New(mgr, "", registry).Handler()

	// A recvonly offer exercises real admission without workers or media.
	pc, err := webrtc.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	if _, err := pc.AddTransceiverFromKind(webrtc.RTPCodecTypeAudio, webrtc.RTPTransceiverInit{
		Direction: webrtc.RTPTransceiverDirectionRecvonly,
	}); err != nil {
		t.Fatal(err)
	}
	offer, err := pc.CreateOffer(nil)
	if err != nil {
		t.Fatal(err)
	}
	admit := func(token string, want int) {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"slug": "audio", "type": "offer", "sdp": offer.SDP, "token": token})
		rec := httptest.NewRecorder()
		visitor.ServeHTTP(rec, httptest.NewRequest("POST", "/channel/offer", bytes.NewReader(body)))
		if rec.Code == 200 {
			var answer struct{ SessionID string }
			if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil || !mgr.KickSession(answer.SessionID) {
				t.Fatal("expected a live audio session")
			}
		}
		if rec.Code != want {
			t.Fatalf("offer returned %d, want %d", rec.Code, want)
		}
	}

	// The console reloads the list after PATCH and uses the visitor TLS port.
	checkLink := func(mode string) string {
		t.Helper()
		rec := httptest.NewRecorder()
		s.handleChannelList(rec, httptest.NewRequest("GET", "https://example.org:9443/api/v1/channels", nil))
		var result struct{ Data []channelRow }
		if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil || len(result.Data) != 1 {
			t.Fatal("expected one channel in admin list")
		}
		ch := result.Data[0]
		want := "https://example.org:8443/channel/audio"
		if mode == "token" {
			want += "?k=" + ch.AccessToken
		}
		if ch.AccessMode != mode || (ch.AccessToken != "") != (mode == "token") || ch.ShareURL != want {
			t.Fatalf("inconsistent %s channel credentials or share URL", mode)
		}
		return ch.AccessToken
	}
	setMode := func(mode string) string {
		t.Helper()
		if rec := patchChannel(s, `{"access_mode":"`+mode+`"}`); rec.Code != 200 {
			t.Fatalf("PATCH returned %d", rec.Code)
		}
		return checkLink(mode)
	}

	first := setMode("token")
	admit("", 401)
	admit(first, 200)
	setMode("public")
	admit("", 200)
	second := setMode("token")
	admit(first, 401)
	admit(second, 200)

	req := httptest.NewRequest("POST", "/api/v1/channels/1/rotate-token", nil)
	req.SetPathValue("id", "1")
	rec := httptest.NewRecorder()
	s.handleChannelRotateToken(rec, req)
	var rotation struct{ Data channelRow }
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &rotation) != nil || rotation.Data.AccessMode != "token" {
		t.Fatal("rotation failed")
	}
	rotated := checkLink("token")
	if rotated != rotation.Data.AccessToken {
		t.Fatal("rotation response disagrees with the reloaded share link")
	}
	admit(second, 401)
	admit(rotated, 200)

	rec = httptest.NewRecorder()
	visitor.ServeHTTP(rec, httptest.NewRequest("GET", "/channel/audio/config", nil))
	var config map[string]any
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &config) != nil || config["access_mode"] != "token" {
		t.Fatal("expected public config to indicate token mode")
	}
	_, hasToken := config["access_token"]
	_, hasURL := config["share_url"]
	if hasToken || hasURL || strings.Contains(rec.Body.String(), rotated) {
		t.Error("public config disclosed channel credentials")
	}
}
