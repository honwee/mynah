package session

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/opus"
	"github.com/pion/webrtc/v4"
	"google.golang.org/grpc"

	"mynah/core"
	pb "mynah/gen/go/proto/avatarengine/v1"
	"mynah/internal/engineclient"
	"mynah/internal/mediaenc"
	"mynah/internal/rtc"
	"mynah/internal/tts"
)

type replyLLM struct{}

func (replyLLM) StreamChat(_ context.Context, _ string, _, _ []core.ChatMessage, delta func(string)) (string, error) {
	const line = "Hello again."
	delta(line)
	return line, nil
}

// Use the production ICE mux to include loopback even on isolated CI hosts.
var loopbackICE = sync.OnceValue(func() error { return rtc.ConfigureICE("127.0.0.1:0", nil) })

// Real non-trickle WebRTC and DataChannel, with only the HTTP speech
// service and LLM stubbed. Use -parallel=10 -count=10 for 100 visitors.
func TestAudioOnlyEmptyPool(t *testing.T) {
	if err := loopbackICE(); err != nil {
		t.Fatal(err)
	}
	m := NewManager(nil, nil, nil)
	m.SetAvatarResolver(func(string) string { t.Error("resolved worker avatar"); return "" })
	t.Cleanup(func() {
		if len(m.ListSessions()) != 0 || len(m.ListWorkers()) != 0 {
			t.Error("expected an empty pool and no sessions after teardown")
		}
	})
	if testing.Short() {
		testAudioVisitor(t, m)
		return
	}
	for range 10 {
		t.Run("visitor", func(t *testing.T) {
			t.Parallel()
			testAudioVisitor(t, m)
		})
	}
}

func testAudioVisitor(t *testing.T, m *Manager) {
	pcm := make([]byte, 4800*2) // 200 ms at the TTS service's 24 kHz
	for i := range len(pcm) / 2 {
		binary.LittleEndian.PutUint16(pcm[i*2:], uint16(int16(10000*math.Sin(2*math.Pi*500*float64(i)/24000))))
	}
	const interrupted = "Interrupt this line"
	stopped := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Input string }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		_, _ = w.Write(pcm)
		if req.Input == interrupted {
			// Queue a full second, then keep the producer alive until canceled.
			for range 4 {
				_, _ = w.Write(pcm)
			}
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			close(stopped)
		}
	}))
	defer server.Close()
	var se webrtc.SettingEngine
	se.SetIncludeLoopbackCandidate(true)
	se.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeTCP4})
	pc, err := webrtc.NewAPI(webrtc.WithSettingEngine(se)).NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	_, err = pc.AddTransceiverFromKind(webrtc.RTPCodecTypeAudio, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly})
	if err != nil {
		t.Fatal(err)
	}
	dc, err := pc.CreateDataChannel("chat", nil)
	if err != nil {
		t.Fatal(err)
	}
	type message struct{ Status, Text string }
	status := make(chan message, 16)
	dc.OnMessage(func(m webrtc.DataChannelMessage) {
		var v struct{ Status, Text, Event string }
		if json.Unmarshal(m.Data, &v) != nil {
			return
		}
		switch v.Event {
		case EvAgentSpeechStart, EvAgentSpeechEnd, EvInterrupted:
			status <- message{v.Event, ""}
		case "":
			status <- message{v.Status, v.Text}
		}
	})
	tracks := make(chan *webrtc.TrackRemote, 1)
	pc.OnTrack(func(tr *webrtc.TrackRemote, _ *webrtc.RTPReceiver) { tracks <- tr })
	offer, err := pc.CreateOffer(nil)
	if err != nil {
		t.Fatal(err)
	}
	gather := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(offer); err != nil {
		t.Fatal(err)
	}
	<-gather
	sdp := pc.LocalDescription().SDP
	bundle := &ClientBundle{AudioOnly: true, Greeting: "Welcome", TTS: tts.New(server.URL, "", 0), LLM: replyLLM{}}
	var releases atomic.Int32
	answer, id, err := m.CreateFromOfferChannel(sdp, m.NextSessionID(), bundle, func() { releases.Add(1) })
	if err != nil {
		t.Fatal(err)
	}
	defer m.KickSession(id)
	s := m.Get(id)
	if s.stream != nil || s.peer.Video != nil || s.idleSet != nil || len(s.peer.PC.GetTransceivers()) != 1 || strings.Contains(answer, "m=video") {
		t.Fatal("expected exactly one audio transceiver and no worker resources")
	}
	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer}); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(20 * time.Second)
	var track *webrtc.TrackRemote
	select {
	case track = <-tracks:
	case <-deadline:
		t.Fatal("no audio track")
	}
	if err := track.SetReadDeadline(time.Now().Add(15 * time.Second)); err != nil {
		t.Fatal(err)
	}
	t.Logf("connected with %d live sessions", len(m.ListSessions()))
	dec, err := opus.NewDecoderWithOutput(48000, 1)
	if err != nil {
		t.Fatal(err)
	}
	expect := func(want message) {
		t.Helper()
		select {
		case got := <-status:
			if got != want {
				t.Fatalf("got %+v, want %+v", got, want)
			}
		case <-deadline:
			t.Fatalf("missing %+v", want)
		}
	}
	var lastTimestamp uint32
	var haveRTP bool
	for _, text := range []string{bundle.Greeting, interrupted, "Hello again."} {
		switch text {
		case interrupted:
			s.Speak(text)
		case "Hello again.":
			s.Chat("hello")
		}
		expect(message{"start", ""})
		expect(message{EvAgentSpeechStart, ""})
		expect(message{"ing", text})
		// A slow producer can underrun mid-sentence. Count all ten SILK
		// packets of a 200 ms turn, even with idle CELT packets in between.
		var frames, voiced int
		for {
			pkt, _, err := track.ReadRTP()
			if err != nil {
				t.Fatal(err)
			}
			if haveRTP && pkt.Timestamp-lastTimestamp != 960 {
				t.Fatalf("RTP timestamp step %d, want 960", pkt.Timestamp-lastTimestamp)
			}
			lastTimestamp, haveRTP = pkt.Timestamp, true
			var out [960]float32
			n, err := dec.DecodeToFloat32(pkt.Payload, out[:])
			if err != nil || n != 960 {
				t.Fatalf("decoded %d samples: %v", n, err)
			}
			var energy float32
			for _, x := range out {
				energy += x * x
			}
			if pkt.Payload[0]>>3 == 9 { // Opus TOC: wideband SILK, 20 ms
				frames++
				if energy > 1 {
					voiced++
				}
				if text == interrupted && frames == 2 {
					s.Interrupt()
				}
			} else if energy <= 1 && (frames == 10 || (text == interrupted && frames >= 2)) {
				break
			}
		}
		if text == interrupted {
			expect(message{EvInterrupted, ""})
			select {
			case <-stopped:
			case <-deadline:
				t.Fatal("TTS request was not canceled")
			}
			if voiced == 0 || frames >= 12 {
				t.Fatalf("interruption received %d voiced packets in %d frames", voiced, frames)
			}
		} else {
			expect(message{EvAgentSpeechEnd, ""})
			if voiced < 8 {
				t.Fatalf("only %d voiced packets", voiced)
			}
		}
		expect(message{"end", ""})
		if s.IsSpeaking() || s.State() != "idle" {
			t.Fatal("turn did not return to idle")
		}
	}
	m.KickSession(id)
	if m.KickSession(id) || releases.Load() != 1 {
		t.Fatalf("releases: %d", releases.Load())
	}
}

type cancelProbe struct {
	cloudConn
	cancels int
}

func (p *cancelProbe) Alive() bool { return true }
func (p *cancelProbe) Cancel()     { p.cancels++ }

func TestAudioOnlyBargeIn(t *testing.T) {
	provider := &cancelProbe{}
	s := &Session{ctx: t.Context(), fsm: newConvFSM(nil), replies: mediaenc.NewReplyPacer(nil),
		pipecatURL: "fixture", qwen: qwenState{conn: provider}}
	events := qwenServeEvents(s)
	events.OnReplyStart()
	events.OnPCM(make([]float32, 350))
	events.OnReplyDone("first")
	events.OnPCM(make([]float32, 320))
	events.OnReplyDone("duplicate")
	if !s.IsSpeaking() {
		t.Fatal("speech ended with queued packets")
	}
	events.OnSpeechStart()
	events.OnPCM(make([]float32, 320))
	events.OnReplyDone("stale")
	if provider.cancels != 1 || s.IsSpeaking() || s.State() != "idle" {
		t.Fatal("barge-in did not stop local and cloud playback")
	}
	events.OnReplyStart()
	events.OnSpeechStart() // cancel while still generating, before the first PCM
	events.OnPCM(make([]float32, 320))
	events.OnReplyDelta("late text")
	events.OnReplyDone("stale")
	if provider.cancels != 2 || s.IsSpeaking() || s.State() != "idle" || len(s.history) != 2 {
		t.Fatal("stale cloud callback restarted speech or appended history")
	}
	first := s.beginReply(StateThinking)
	next := s.beginReply(StateThinking)
	first.writePCM(make([]float32, 320), "old")
	first.finish()
	first.drained()
	if !s.IsSpeaking() || s.State() != "thinking" || first.ctx.Err() == nil {
		t.Fatal("old reply interfered with replacement")
	}
	next.writePCM(make([]float32, 320), "new")
	if s.State() != "speaking" {
		t.Fatal("replacement lost its first PCM event")
	}
	s.Interrupt()
	if next.ctx.Err() == nil || s.IsSpeaking() {
		t.Fatal("interrupt did not cancel generation")
	}
}

func TestAudioOfferCannotBypassWorker(t *testing.T) {
	peer, err := rtc.NewAudio(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	offer, err := peer.PC.CreateOffer(nil)
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(nil, nil, nil)
	if _, _, err := m.CreateFromOffer(offer.SDP); !errors.Is(err, ErrNoFreeWorker) {
		t.Fatalf("raw audio SDP bypassed worker pool: %v", err)
	}
	if _, _, err := m.CreateFromOfferChannel(offer.SDP, m.NextSessionID(), &ClientBundle{}, nil); !errors.Is(err, ErrNoFreeWorker) {
		t.Fatalf("default channel bypassed worker pool: %v", err)
	}
}

// Capture the existing worker contract without starting an engine.
type recordingWorker struct {
	pb.AvatarEngineClient
	pb.AvatarEngine_SessionClient
	ctx  context.Context
	sent []*pb.ClientFrame
}

func (w *recordingWorker) Session(ctx context.Context, _ ...grpc.CallOption) (pb.AvatarEngine_SessionClient, error) {
	w.ctx = ctx
	return w, nil
}

func (w *recordingWorker) Send(f *pb.ClientFrame) error {
	w.sent = append(w.sent, f)
	return nil
}

func (w *recordingWorker) Recv() (*pb.ServerFrame, error) {
	<-w.ctx.Done()
	return nil, w.ctx.Err()
}

func TestDefaultWorkerReply(t *testing.T) {
	peer, err := rtc.New(nil, "vp8")
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	offer, err := peer.PC.CreateOffer(nil)
	if err != nil {
		t.Fatal(err)
	}
	w := &recordingWorker{}
	m := NewManager([]*Worker{NewWorker("worker", "", &engineclient.Client{AE: w})}, nil, nil)
	answer, id, err := m.CreateFromOffer(offer.SDP)
	if err != nil {
		t.Fatal(err)
	}
	defer m.KickSession(id)
	s := m.Get(id)
	if !strings.Contains(answer, "m=video") || s.replies != nil || s.peer.Video == nil ||
		m.ListWorkers()[0].Session != id || len(w.sent) != 1 || w.sent[0].GetStart().GetSessionId() != id {
		t.Fatal("default session did not acquire a worker and start video")
	}
	r := s.beginReply(StateThinking)
	r.writePCM([]float32{0.5}, "")
	r.writePCM([]float32{-0.25}, "")
	s.Interrupt()
	m.KickSession(id)
	if len(w.sent) != 5 {
		t.Fatalf("got %d worker messages, want 5", len(w.sent))
	}
	chunk := w.sent[2].GetAudio()
	if chunk.GetSeq() != 1 || math.Float32frombits(binary.LittleEndian.Uint32(chunk.GetPcmF32Le_16K())) != -0.25 ||
		w.sent[3].GetInterrupt() == nil || w.sent[4].GetClose() == nil || m.ListWorkers()[0].Session != "" {
		t.Fatal("worker PCM, interrupt or teardown changed")
	}
}
