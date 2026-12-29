package control

import (
	"encoding/json"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"mynah/core"
	"mynah/internal/avatarcatalog"
	"mynah/internal/channel"
	"mynah/internal/config"
)

func decodeEdit(t *testing.T, s *Server, body string) channelPatch {
	t.Helper()
	var p channelPatch
	rec := httptest.NewRecorder()
	if !s.decodeChannelPatch(rec, httptest.NewRequest("PATCH", "/", strings.NewReader(body)), &p) {
		t.Fatalf("decode %s: %s", body, rec.Body)
	}
	return p
}

func TestChannelAvatarEditOptIn(t *testing.T) {
	s := &Server{deps: Deps{Gate: core.AllFeatures()}}
	for _, allow := range []bool{false, true} {
		s.deps.AllowChannelAvatarEdit = allow
		rec := httptest.NewRecorder()
		s.handleFeatures(rec, httptest.NewRequest("GET", "/api/v1/features", nil))
		var result struct {
			Data struct{ Features map[string]bool }
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if got, present := result.Data.Features["channel_avatar_edit"]; got != allow || present != allow {
			t.Fatalf("feature when allow=%t: %v", allow, result.Data.Features)
		}
		if !allow {
			for _, body := range []string{`{"avatar":"nova","name":"keep"}`, `{"avatar":{},"name":"keep"}`} {
				p := decodeEdit(t, s, body)
				if p.Avatar != nil || p.Name == nil || *p.Name != "keep" {
					t.Errorf("legacy PATCH did not ignore avatar in %s", body)
				}
			}
		} else if rec := patchChannel(s, `{"avatar":{}}`); rec.Code != 400 {
			t.Errorf("non-string avatar returned %d", rec.Code)
		}
	}
}

func TestChannelEditBinding(t *testing.T) {
	for _, tc := range []struct {
		name, body, want, resolved string
		audio, invalid             bool
	}{
		{"omitted", `{"name":"renamed"}`, "old", "", false, false},
		{"null", `{"avatar":null}`, "old", "", false, false},
		{"same unavailable", `{"avatar":" old "}`, "old", "", false, false},
		{"clear", `{"avatar":""}`, "", "", false, false},
		{"whitespace", `{"avatar":" \t "}`, "", "", false, false},
		{"new", `{"avatar":" trained:1 "}`, "trained:1", "trained:1", false, false},
		{"unresolved", `{"avatar":"missing","voice":"new","enabled":false}`, "old", "missing", false, true},
		{"audio only", `{"avatar":"missing"}`, "old", "", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var resolved []string
			s := &Server{deps: Deps{AllowChannelAvatarEdit: true, ResolveAvatarSource: func(id string) string {
				resolved = append(resolved, id)
				if id == "trained:1" {
					return "/trained/1"
				}
				return ""
			}}}
			cur := channelEditState{snap: channel.Snapshot{Avatar: "old", AudioOnly: tc.audio}, version: 7, enabled: true}
			next, err := s.proposeChannelPatch(cur, decodeEdit(t, s, tc.body))
			if (err != nil) != tc.invalid || strings.Join(resolved, ",") != tc.resolved {
				t.Fatalf("resolved %v, err=%v", resolved, err)
			}
			want := cur
			if tc.want != cur.snap.Avatar {
				want.snap.Avatar = tc.want
				want.version++
			}
			if !reflect.DeepEqual(next, want) {
				t.Fatalf("got avatar=%q version=%d enabled=%t", next.snap.Avatar, next.version, next.enabled)
			}
		})
	}
}

func TestChannelSnapshotCombinedEdit(t *testing.T) {
	mgr, err := config.NewManager(t.Context(), nil, map[string]json.RawMessage{
		"tts": json.RawMessage(`{"voice_seeds":{"reader":42}}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{deps: Deps{AllowChannelAvatarEdit: true, Config: mgr,
		ResolveAvatarSource: func(id string) string { return avatarcatalog.ResolveAny(id, "/assets") }}}
	for _, mode := range []string{"local", "qwen"} {
		t.Run(mode, func(t *testing.T) {
			cur := channelEditState{version: 5, snap: channel.Snapshot{
				Avatar: "f", Greeting: "Hello",
				LLM: config.LLM{SystemPrompt: "frozen persona"}, RAG: config.RAG{Enabled: true, TopK: 8},
				TTS:   config.TTS{Voice: "old", Seed: 17, Instructions: "frozen style"},
				Brain: config.Brain{Mode: mode, Model: "frozen model", Voice: "cloud"},
			}}
			patch := decodeEdit(t, s, `{"avatar":"nova","voice":"reader"}`)
			next, err := s.proposeChannelPatch(cur, patch)
			want := cur
			want.snap.Avatar, want.version = "nova", 6
			if mode == "qwen" {
				want.snap.Brain.Voice = "reader"
			} else {
				want.snap.TTS.Voice, want.snap.TTS.Seed = "reader", 42
			}
			group, fields := cur.voicePatch(next)
			wantGroup := "tts"
			if mode == "qwen" {
				wantGroup = "brain"
			}
			if err != nil || !reflect.DeepEqual(next, want) || group != wantGroup || fields["voice"] != "reader" {
				t.Fatalf("combined edit changed unrelated fields or wrong version, err=%v", err)
			}
			same, err := s.proposeChannelPatch(next, patch)
			if err != nil || !reflect.DeepEqual(same, next) {
				t.Fatal("identical edit was not a no-op")
			}
		})
	}
}

func TestChannelEditQuotaDecision(t *testing.T) {
	mgr, err := config.NewManager(t.Context(), nil, map[string]json.RawMessage{
		"avatar": json.RawMessage(`{"current":"f"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{deps: Deps{AllowChannelAvatarEdit: true, Config: mgr,
		ResolveAvatarSource: func(id string) string { return avatarcatalog.ResolveAny(id, "/assets") }}}
	for _, tc := range []struct {
		name, avatar, body     string
		disabled, audio, check bool
	}{
		{"same engine", "f", `{"avatar":"nova"}`, false, false, false},
		{"lower same engine", "f", `{"avatar":"nova","max_concurrent":1}`, false, false, false},
		{"raise", "f", `{"max_concurrent":3}`, false, false, true},
		{"move", "default", `{"avatar":"f"}`, false, false, true},
		{"move and lower", "default", `{"avatar":"f","max_concurrent":1}`, false, false, true},
		{"global changes engine", "default", `{"avatar":""}`, false, false, true},
		{"global same engine", "nova", `{"avatar":""}`, false, false, false},
		{"disable and move", "default", `{"enabled":false,"avatar":"f"}`, false, false, false},
		{"stay disabled", "default", `{"avatar":"f"}`, true, false, false},
		{"re-enable", "f", `{"enabled":true,"avatar":"nova"}`, true, false, true},
		{"audio only", "", `{"enabled":true,"max_concurrent":3}`, true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cur := channelEditState{enabled: !tc.disabled, maxConcurrent: 2,
				snap: channel.Snapshot{Avatar: tc.avatar, AudioOnly: tc.audio}}
			next, err := s.proposeChannelPatch(cur, decodeEdit(t, s, tc.body))
			if err != nil || s.needsChannelQuota(cur, next) != tc.check {
				t.Fatalf("want quota check=%t, err=%v", tc.check, err)
			}
			// No reporter means unknown capacity. A move must still be accepted.
			rec := httptest.NewRecorder()
			if !s.checkChannelEditQuota(rec, httptest.NewRequest("PATCH", "/", nil), 1, cur, next) {
				t.Fatalf("rejected with unknown pool: %s", rec.Body)
			}
		})
	}
}
