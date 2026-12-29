package session

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
	"google.golang.org/grpc"

	pb "mynah/gen/go/proto/avatarengine/v1"
	"mynah/internal/engineclient"
	"mynah/internal/rtc"
)

// Each connection needs its own context, even if the previous stream's
// receiver is still returning from cancellation when the visitor reconnects.
type lifecycleEngine struct {
	pb.AvatarEngineClient
	next *lifecycleStream
}

func (e *lifecycleEngine) Session(ctx context.Context, _ ...grpc.CallOption) (pb.AvatarEngine_SessionClient, error) {
	s := e.next
	e.next = &lifecycleStream{}
	s.ctx = ctx
	return s, nil
}

type lifecycleStream struct {
	pb.AvatarEngine_SessionClient
	ctx         context.Context
	frames      chan *pb.ServerFrame
	start       *pb.SessionSpec
	startErr    error
	onInterrupt func() error
	onClose     func()
	closes      atomic.Int32
}

func (s *lifecycleStream) Send(f *pb.ClientFrame) error {
	if f.GetStart() != nil {
		s.start = f.GetStart()
		return s.startErr
	}
	if f.GetInterrupt() != nil && s.onInterrupt != nil {
		return s.onInterrupt()
	}
	if f.GetClose() != nil {
		s.closes.Add(1)
		if s.onClose != nil {
			s.onClose()
		}
	}
	return nil
}

func (s *lifecycleStream) Recv() (*pb.ServerFrame, error) {
	select {
	case <-s.ctx.Done():
		return nil, s.ctx.Err()
	case f, ok := <-s.frames:
		if !ok {
			return nil, io.EOF
		}
		return f, nil
	}
}

// An unbuffered handoff confirms the previous frame was processed.
func (s *lifecycleStream) deliver(t *testing.T, f *pb.ServerFrame) {
	t.Helper()
	select {
	case s.frames <- f:
	case <-s.ctx.Done():
		t.Fatal("stream canceled before frame delivery")
	case <-time.After(5 * time.Second):
		t.Fatal("timed out delivering frame")
	}
}

func newLifecycleManager(t *testing.T) (*Manager, *lifecycleStream) {
	t.Helper()
	// Use a real, lazy gRPC connection so the pool can close a drained
	// worker. All Session calls go to the scripted engine.
	client, err := engineclient.Dial("passthrough:///worker")
	if err != nil {
		t.Fatal(err)
	}
	stream := &lifecycleStream{frames: make(chan *pb.ServerFrame)}
	client.AE = &lifecycleEngine{next: stream}
	m := NewManager([]*Worker{NewWorker("worker", "", client)}, nil, nil)
	t.Cleanup(func() {
		for _, s := range m.ListSessions() {
			m.KickSession(s.ID)
		}
		_ = client.Close()
	})
	return m, stream
}

func lifecycleOffer(t *testing.T) string {
	t.Helper()
	if err := loopbackICE(); err != nil {
		t.Fatal(err)
	}
	peer, err := rtc.New(nil, "vp8")
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	offer, err := peer.PC.CreateOffer(nil)
	if err != nil {
		t.Fatal(err)
	}
	return offer.SDP
}

func checkLifecycleReconnect(t *testing.T, m *Manager, offer, previousID string) {
	t.Helper()
	if got := m.ListSessions(); len(got) != 0 {
		t.Fatalf("sessions after teardown: %+v", got)
	}
	if got := m.ListWorkers(); len(got) != 1 || got[0].Session != "" {
		t.Fatalf("expected one free worker, got %+v", got)
	}
	_, id, err := m.CreateFromOfferChannel(offer, m.NextSessionID(), &ClientBundle{}, nil)
	if err != nil {
		t.Fatalf("reconnect: %v", err)
	}
	// A delayed callback from the old stream can arrive after the same
	// worker has been assigned to the new session.
	m.remove(previousID)
	workers := m.ListWorkers()
	if s := m.Get(id); s == nil || s.ctx.Err() != nil || len(workers) != 1 || workers[0].Session != id {
		t.Fatalf("removing stale session %q disrupted reconnect %q: workers=%+v", previousID, id, workers)
	}
	if !m.KickSession(id) {
		t.Fatal("could not kick the reconnected session")
	}
}

func TestVisitorReconnectRotatesToken(t *testing.T) {
	m, _ := newLifecycleManager(t)
	offer := lifecycleOffer(t)
	var previous string
	for _, required := range []bool{true, true, false} {
		_, id, token, err := m.CreateVisitor(offer, "", nil, nil, required)
		if err != nil {
			t.Fatal(err)
		}
		s := m.Get(id)
		if s == nil || id == "" || (token != "") != required || m.GetWithToken(id, previous) != nil {
			t.Fatal("unexpected session or stale capability on reconnect")
		}
		if required {
			if m.GetWithToken(id, token) != s || s.tokenDigest == nil || *s.tokenDigest != sha256.Sum256([]byte(token)) {
				t.Fatal("session was not registered with the token digest")
			}
		} else if s.tokenDigest != nil {
			t.Fatal("legacy session has a capability")
		}
		if !m.KickSession(id) || s.tokenDigest != nil || m.GetWithToken(id, token) != nil {
			t.Fatal("capability survived teardown")
		}
		previous = token
	}
}

func TestUnresolvedAvatarRejectedBeforeDispatch(t *testing.T) {
	for _, id := range []string{"unknown", "bake:missing", "trained:missing"} {
		t.Run(id, func(t *testing.T) {
			m, stream := newLifecycleManager(t)
			m.SetAvatarSource(func() string { return id }, "/assets")
			_, _, err := m.CreateFromOffer("")
			if err == nil || !strings.Contains(err.Error(), id) {
				t.Fatalf("global avatar error = %v, want unresolved %q", err, id)
			}

			m.SetAvatarSource(func() string { return "default" }, "/assets")
			var releases atomic.Int32
			_, _, err = m.CreateFromOfferChannel("", m.NextSessionID(), &ClientBundle{Avatar: id},
				func() { releases.Add(1) })
			if err == nil || !strings.Contains(err.Error(), id) {
				t.Fatalf("channel avatar error = %v, want unresolved %q", err, id)
			}
			if stream.ctx != nil || m.ListWorkers()[0].Session != "" || len(m.ListSessions()) != 0 || releases.Load() != 0 {
				t.Fatal("unresolved avatar opened a stream or took ownership of a slot")
			}
		})
	}
}

func TestWorkerAvatarSelection(t *testing.T) {
	offer := lifecycleOffer(t)
	for _, tc := range []struct{ engine, id, want string }{
		{"flashhead", "default", "/assets/mynah-default.jpg"},
		{"musetalk", "default", ""},
		{"wav2lipls", "default", ""},
		{"flashhead", "trained:42", "/trained/42.jpg"},
	} {
		t.Run(tc.engine+"/"+tc.id, func(t *testing.T) {
			m, stream := newLifecycleManager(t)
			m.workers[0].Engine = tc.engine
			m.SetAvatarSource(func() string { return tc.id }, "/assets")
			if tc.id == "trained:42" {
				m.SetAvatarResolver(func(string) string { return "/trained/42.jpg" })
			}
			if _, _, err := m.CreateFromOffer(offer); err != nil {
				t.Fatal(err)
			}
			if stream.start.GetAvatarId() != tc.id || stream.start.GetCondImage() != tc.want {
				t.Fatalf("SessionSpec = %v, want avatar %q and override %q", stream.start, tc.id, tc.want)
			}
		})
	}
}

// Hold sendMu inside a normal RPC write before teardown starts. Cancellation
// must unblock that write before Close can use the stream.
func kickDuringBlockedSend(t *testing.T, s *Session, stream *lifecycleStream) {
	t.Helper()
	started := make(chan struct{})
	sent := make(chan error, 1)
	stream.onInterrupt = func() error {
		close(started)
		<-stream.ctx.Done()
		if stream.closes.Load() != 0 {
			return errors.New("Close overtook the in-flight Send")
		}
		return stream.ctx.Err()
	}
	t.Cleanup(s.cancel) // unblock the writer even if teardown regresses
	go func() {
		sent <- s.send(&pb.ClientFrame{Msg: &pb.ClientFrame_Interrupt{Interrupt: &pb.Interrupt{}}})
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("interrupt did not reach the stream")
	}
	go s.mgr.KickSession(s.ID)
	select {
	case err := <-sent:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("blocked Send returned %v, want context cancellation", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("teardown did not unblock Send")
	}
}

func TestWorkerSessionTeardown(t *testing.T) {
	offer := lifecycleOffer(t)
	for _, cause := range []string{
		"immediate EOF", "EOF after ready", "engine error before ready", "engine error after ready",
		"zero FPS", "stalled Close", "blocked Send", "concurrent kick, disconnect and EOF",
	} {
		t.Run(cause, func(t *testing.T) {
			m, stream := newLifecycleManager(t)
			if cause == "immediate EOF" {
				close(stream.frames)
			}
			var releases atomic.Int32
			released := make(chan struct{})
			sid := m.NextSessionID()
			stream.onClose = func() {
				// A second removal while the first is still sending Close
				// must neither release the worker nor block on the manager.
				m.remove(sid)
				if got := m.ListWorkers()[0].Session; got != sid {
					t.Errorf("worker owner during Close = %q, want %q", got, sid)
				}
				if cause == "stalled Close" {
					<-stream.ctx.Done() // only RPC cancellation can unblock Send
				}
			}
			_, id, token, err := m.CreateVisitor(offer, sid, &ClientBundle{}, func() {
				if releases.Add(1) == 1 {
					close(released)
				}
			}, true)
			if err != nil {
				t.Fatal(err)
			}
			s := m.Get(id)
			if cause != "immediate EOF" && (s == nil || m.GetWithToken(id, token) != s) {
				t.Fatal("session missing before teardown")
			}
			switch cause {
			case "EOF after ready":
				stream.deliver(t, &pb.ServerFrame{Msg: &pb.ServerFrame_Ready{Ready: &pb.Ready{Fps: 25}}})
				close(stream.frames)
			case "engine error before ready", "engine error after ready":
				if cause == "engine error after ready" {
					stream.deliver(t, &pb.ServerFrame{Msg: &pb.ServerFrame_Ready{Ready: &pb.Ready{Fps: 25}}})
				}
				// Leave the stream open. EngineError alone must release the slot.
				stream.deliver(t, &pb.ServerFrame{Msg: &pb.ServerFrame_Error{
					Error: &pb.EngineError{Message: "avatar load failed"},
				}})
			case "zero FPS":
				// Leave the stream open. Encoder initialization failure alone
				// must return the slot.
				stream.deliver(t, &pb.ServerFrame{Msg: &pb.ServerFrame_Ready{Ready: &pb.Ready{}}})
			case "stalled Close":
				go m.KickSession(id)
			case "blocked Send":
				kickDuringBlockedSend(t, s, stream)
			case "concurrent kick, disconnect and EOF":
				start := make(chan struct{})
				var wg sync.WaitGroup
				wg.Go(func() { <-start; m.KickSession(id) })
				wg.Go(func() { <-start; s.peer.Close() })
				wg.Go(func() { <-start; close(stream.frames) })
				close(start)
				wg.Wait()
			}
			select {
			case <-released:
			case <-time.After(5 * time.Second):
				t.Fatalf("quota still held: sessions=%+v workers=%+v", m.ListSessions(), m.ListWorkers())
			}
			if stream.ctx.Err() == nil || (s != nil && s.peer.PC.ConnectionState() != webrtc.PeerConnectionStateClosed) {
				t.Fatal("stream or peer still open after release")
			}
			if m.GetWithToken(id, token) != nil || (s != nil && s.tokenDigest != nil) {
				t.Fatal("capability survived worker release")
			}
			checkLifecycleReconnect(t, m, offer, id)
			if m.KickSession(id) || releases.Load() != 1 || stream.closes.Load() != 1 {
				t.Fatalf("quota releases=%d, worker closes=%d", releases.Load(), stream.closes.Load())
			}
		})
	}
}

func TestWorkerSessionCreateRollback(t *testing.T) {
	offer := lifecycleOffer(t)
	for _, tc := range []struct {
		name, sdp string
		startErr  error
	}{
		{"invalid SDP", "invalid", nil},
		{"failed SessionSpec", offer, io.ErrClosedPipe},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, stream := newLifecycleManager(t)
			stream.startErr = tc.startErr
			// Between SessionSpec and Answer, let the worker start both
			// pacers before the invalid offer forces negotiation rollback.
			m.SetMouthParams(func() string {
				stream.deliver(t, &pb.ServerFrame{Msg: &pb.ServerFrame_Ready{Ready: &pb.Ready{Fps: 25}}})
				stream.deliver(t, &pb.ServerFrame{Msg: &pb.ServerFrame_Stats{Stats: &pb.Stats{}}})
				return ""
			})
			var releases atomic.Int32
			sid := m.NextSessionID()
			_, _, token, err := m.CreateVisitor(tc.sdp, sid, &ClientBundle{}, func() { releases.Add(1) }, true)
			m.SetMouthParams(nil)
			if err == nil || (tc.startErr != nil && !errors.Is(err, tc.startErr)) {
				t.Fatalf("unexpected create result: %v", err)
			}
			if token != "" || m.Get(sid) != nil {
				t.Fatal("failed negotiation issued a capability or registered a session")
			}
			if stream.ctx.Err() == nil || stream.closes.Load() != 1 {
				t.Fatalf("incomplete worker cleanup: context=%v closes=%d", stream.ctx.Err(), stream.closes.Load())
			}
			checkLifecycleReconnect(t, m, offer, sid)
			// Signaling owns rollback when creation fails.
			if releases.Load() != 0 {
				t.Fatalf("failed create invoked the quota callback %d times", releases.Load())
			}
		})
	}
}

func TestKickSessionReapsDrainingWorker(t *testing.T) {
	m, stream := newLifecycleManager(t)
	var releases atomic.Int32
	_, id, err := m.CreateFromOfferChannel(lifecycleOffer(t), m.NextSessionID(), &ClientBundle{}, func() { releases.Add(1) })
	if err != nil {
		t.Fatal(err)
	}
	m.evictOrDrain("worker", errTest{})
	if got := m.ListWorkers(); len(got) != 1 || got[0].Session != id {
		t.Fatalf("lost worker before kick: %+v", got)
	}
	if !m.KickSession(id) || len(m.ListSessions()) != 0 || len(m.ListWorkers()) != 0 {
		t.Fatalf("failed to reap worker: sessions=%+v workers=%+v", m.ListSessions(), m.ListWorkers())
	}
	if stream.ctx.Err() == nil || releases.Load() != 1 {
		t.Fatalf("stream context=%v, quota releases=%d", stream.ctx.Err(), releases.Load())
	}
}
