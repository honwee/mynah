package signaling

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"

	"google.golang.org/grpc"

	pb "mynah/gen/go/proto/avatarengine/v1"
	"mynah/internal/channel"
	"mynah/internal/engineclient"
	"mynah/internal/mediaenc"
	"mynah/internal/rtc"
	"mynah/internal/session"
	"mynah/internal/tts"
)

// Keep the worker stream alive until the real manager tears down the session.
type tokenEngine struct {
	pb.AvatarEngineClient
	frames chan *pb.ServerFrame
}

type tokenStream struct {
	pb.AvatarEngine_SessionClient
	ctx    context.Context
	frames <-chan *pb.ServerFrame
}

func (e tokenEngine) Session(ctx context.Context, _ ...grpc.CallOption) (pb.AvatarEngine_SessionClient, error) {
	return &tokenStream{ctx: ctx, frames: e.frames}, nil
}
func (*tokenStream) Send(*pb.ClientFrame) error { return nil }
func (s *tokenStream) Recv() (*pb.ServerFrame, error) {
	select {
	case frame := <-s.frames:
		return frame, nil
	case <-s.ctx.Done():
		return nil, s.ctx.Err()
	}
}

const channelKey = "test-channel-key"

type tokenChannels struct{ speech *tts.Client }

func (tokenChannels) Resolve(context.Context, string) (*channel.Channel, error) {
	return &channel.Channel{ID: 1, Slug: "audio", AccessMode: "token", AccessToken: channelKey}, nil
}
func (tokenChannels) Reserve(context.Context, int64, string) error { return nil }
func (tokenChannels) Release(int64, string)                        {}
func (c tokenChannels) Bundle(context.Context, *channel.Channel) (*session.ClientBundle, error) {
	return &session.ClientBundle{AudioOnly: true, TTS: c.speech}, nil
}

var visitorControls = []string{"/human", "/interrupt_talk", "/is_speaking", "/action", "/set_audiotype"}

func postVisitor(h http.Handler, path string, fields map[string]any) *httptest.ResponseRecorder {
	body, _ := json.Marshal(fields)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", path, bytes.NewReader(body)))
	return rec
}

func visitorOffer(t *testing.T, h http.Handler, path, sdp string, required bool) (string, string) {
	t.Helper()
	fields := map[string]any{"type": "offer", "sdp": sdp}
	if path == "/channel/offer" {
		fields["slug"], fields["token"] = "audio", channelKey
	}
	rec := postVisitor(h, path, fields)
	var answer map[string]string
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &answer) != nil ||
		answer["sdp"] == "" || answer["type"] != "answer" || answer["sessionid"] == "" {
		t.Fatalf("%s did not return an SDP answer and session ID (HTTP %d)", path, rec.Code)
	}
	if !required {
		legacy, _ := json.Marshal(struct {
			SDP       string `json:"sdp"`
			Type      string `json:"type"`
			SessionID string `json:"sessionid"`
		}{answer["sdp"], "answer", answer["sessionid"]})
		if !bytes.Equal(rec.Body.Bytes(), append(legacy, '\n')) {
			t.Fatalf("%s changed the legacy wire format", path)
		}
	}
	if required && (answer["session_token"] == "" || rec.Header().Get("Cache-Control") != "no-store") {
		t.Fatalf("%s missing session token or no-store", path)
	}
	return answer["sessionid"], answer["session_token"]
}

func TestVisitorSessionToken(t *testing.T) {
	t.Run("legacy", func(t *testing.T) { testVisitorSessionToken(t, false) })
	t.Run("required", func(t *testing.T) { testVisitorSessionToken(t, true) })
}

func testVisitorSessionToken(t *testing.T, required bool) {
	// Both endpoints can negotiate this offer. Only the raw session needs a worker.
	peer, err := rtc.NewAudio(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	offer, err := peer.PC.CreateOffer(nil)
	if err != nil {
		t.Fatal(err)
	}
	speech := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(speech.Close)
	engine := tokenEngine{frames: make(chan *pb.ServerFrame)}
	worker := session.NewWorker("worker", "", &engineclient.Client{AE: engine})
	mgr := session.NewManager([]*session.Worker{worker}, nil, tts.New(speech.URL, "", 0))
	clip := &mediaenc.IdleLoop{Codec: "vp8", Frames: [][]byte{{0}}}
	mgr.SetAvatarIdle("default", &session.AvatarIdle{Idle: clip, Actions: map[string]*mediaenc.IdleLoop{"wave": clip}})
	mgr.SetIdleSilence([]byte{0xf8, 0xff, 0xfe})
	t.Cleanup(func() {
		for _, sess := range mgr.ListSessions() {
			mgr.KickSession(sess.ID)
		}
	})
	s := New(mgr, "", nil)
	s.channels = tokenChannels{speech: mgr.TTS()}
	if required {
		s.SetRequireSessionToken(true)
	}
	h := s.Handler()
	rawID, rawToken := visitorOffer(t, h, "/offer", offer.SDP, required)
	channelID, channelToken := visitorOffer(t, h, "/channel/offer", offer.SDP, required)

	// Receipt of the second frame means the raw session can play a real action.
	for _, frame := range []*pb.ServerFrame{
		{Msg: &pb.ServerFrame_Ready{Ready: &pb.Ready{Fps: 25}}},
		{Msg: &pb.ServerFrame_Stats{Stats: &pb.Stats{}}},
	} {
		select {
		case engine.frames <- frame:
		case <-time.After(5 * time.Second):
			t.Fatal("worker never became ready")
		}
	}

	var denied string
	check := func(name, id string, token any, status int) {
		t.Helper()
		fields := map[string]any{"sessionid": id, "text": "hi", "action": "wave"}
		if token != nil {
			fields["session_token"] = token
		}
		for _, path := range visitorControls {
			rec := postVisitor(h, path, fields)
			var resp struct {
				Code *int
				Msg  string
			}
			if rec.Code != status || json.Unmarshal(rec.Body.Bytes(), &resp) != nil || resp.Code == nil {
				t.Fatalf("%s %s expected JSON with a code and HTTP %d, got HTTP %d", name, path, status, rec.Code)
			}
			want := 0
			if status == 401 || (path == "/action" && id == channelID) { // audio-only has no clips
				want = -1
			}
			if *resp.Code != want {
				t.Fatalf("%s %s code = %d, want %d", name, path, *resp.Code, want)
			}
			if status == 401 {
				if resp.Msg == "" || (denied != "" && denied != resp.Msg) {
					t.Fatalf("%s %s did not return the common authorization error", name, path)
				}
				denied = resp.Msg
			}
		}
	}
	if !required {
		check("raw", rawID, nil, 200)
		check("channel", channelID, nil, 200)
		check("unknown field ignored", rawID, 42, 200)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("POST", "/set_audiotype", nil))
		if rec.Code != 200 || !bytes.Contains(rec.Body.Bytes(), []byte(`"code":0`)) {
			t.Fatal("legacy /set_audiotype must still accept an empty body")
		}
		return
	}
	check("raw", rawID, rawToken, 200)
	check("channel", channelID, channelToken, 200)
	check("missing", rawID, nil, 401)
	check("empty", rawID, "", 401)
	check("non-string", rawID, 42, 401)
	check("wrong", rawID, "invalid-credential", 401)
	check("cross-session", rawID, channelToken, 401)
	check("channel access key", channelID, channelKey, 401)
	for _, path := range visitorControls {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("POST", path, nil))
		if rec.Code != 401 || postVisitor(h, path, map[string]any{"sessionid": 100001}).Code != 401 {
			t.Fatalf("%s accepted empty or malformed credentials", path)
		}
	}
	if info, ok := mgr.GetSession(rawID); !ok || info.Turns != 1 {
		t.Fatal("rejected controls must not start a turn")
	}
	if !mgr.KickSession(rawID) {
		t.Fatal("raw session already gone")
	}
	check("expired", rawID, rawToken, 401)
	_, adminID, err := mgr.AvatarOffer(offer.SDP)
	if err != nil {
		t.Fatal(err)
	}
	check("admin without token", adminID, nil, 401)
	check("admin with visitor token", adminID, channelToken, 401)
	if err := mgr.AvatarInterrupt(adminID); err != nil {
		t.Fatal(err)
	}
}

func TestSessionTokenPreflightAndLimits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := New(session.NewManager(nil, nil, nil), "", nil)
		s.SetRequireSessionToken(true)
		s.SetRateLimit(1)
		h := s.Handler()
		const addr = "192.0.2.1:1234"
		for _, path := range visitorControls {
			checkVisitorRequest(t, h, "OPTIONS", path, addr, http.StatusNoContent)
		}
		for range SpeakingPollsPerMinute {
			checkVisitorRequest(t, h, "POST", "/is_speaking", addr, http.StatusUnauthorized)
		}
		checkVisitorRequest(t, h, "POST", "/human", addr, http.StatusUnauthorized)
		for _, path := range visitorControls {
			checkVisitorRequest(t, h, "POST", path, addr, http.StatusTooManyRequests)
			checkVisitorRequest(t, h, "OPTIONS", path, addr, http.StatusNoContent)
		}
	})
}
