package session

import (
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pion/webrtc/v4/pkg/media"

	pb "mynah/gen/go/proto/avatarengine/v1"
	"mynah/internal/mediaenc"
)

func TestDelayedReady(t *testing.T) {
	m, stream := newLifecycleManager(t)
	loop := &mediaenc.IdleLoop{Codec: "vp8", Frames: [][]byte{{0}}}
	m.SetAvatarIdle("default", &AvatarIdle{Idle: loop, Actions: map[string]*mediaenc.IdleLoop{"nod": loop}})
	m.SetIdleSilence([]byte{0xf8, 0xff, 0xfe})
	_, id, err := m.CreateFromOffer(lifecycleOffer(t))
	if err != nil {
		t.Fatal(err)
	}
	s := m.Get(id)
	if err := s.PlayAction("nod"); err == nil {
		t.Fatal("action played before Ready")
	}

	start := make(chan struct{})
	var controls sync.WaitGroup
	for _, call := range []func(){s.Interrupt, func() { _ = s.PlayAction("nod") }, s.onKeyframeRequest} {
		controls.Go(func() {
			<-start
			call()
		})
	}
	close(start)
	ready := &pb.ServerFrame{Msg: &pb.ServerFrame_Ready{Ready: &pb.Ready{Fps: 25}}}
	stream.deliver(t, ready)
	stream.deliver(t, &pb.ServerFrame{Msg: &pb.ServerFrame_Video{Video: &pb.VideoFrame{Data: []byte{0}}}})
	if v, a := s.encoders(); v == nil || a == nil {
		t.Fatal("missing encoder pair after Ready")
	}
	if err := s.PlayAction("nod"); err != nil {
		t.Fatal(err)
	}
	stream.deliver(t, &pb.ServerFrame{Msg: &pb.ServerFrame_Audio{Audio: &pb.AudioFrame{PcmF32Le_16K: []byte{1}}}})
	stream.deliver(t, &pb.ServerFrame{Msg: &pb.ServerFrame_SpeechEnd{SpeechEnd: &pb.SpeechEnd{}}})
	// Race teardown against another Ready already handed to recvLoop.
	stream.deliver(t, ready)
	m.KickSession(id)
	controls.Wait()
	if v, a := s.encoders(); v != nil || a != nil || s.PlayAction("nod") == nil {
		t.Fatal("encoders still published after kick")
	}
}

type countingTrack struct{ samples atomic.Int32 }

func (t *countingTrack) WriteSample(media.Sample) error {
	t.samples.Add(1)
	return nil
}

func TestEncoderPacingStops(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var s Session
		var video, audio countingTrack
		loop := &mediaenc.IdleLoop{Codec: "vp8", Frames: [][]byte{{0}}}
		// Exercise the original pair, a replacement, and a pair whose
		// constructors finish after teardown. All three start real pacers.
		for i := range 3 {
			gate := mediaenc.NewGate(2)
			v, err := mediaenc.NewVideoEncoder(&video, 25, "test", gate, loop, "vp8")
			if err != nil {
				t.Fatal(err)
			}
			defer v.Close()
			a, err := mediaenc.NewAudioEncoder(&audio, "test", gate, []byte{0xf8, 0xff, 0xfe})
			if err != nil {
				t.Fatal(err)
			}
			defer a.Close()
			synctest.Wait()
			if published := s.publishEncoders(v, a); published != (i < 2) {
				t.Fatalf("pair %d published=%t", i, published)
			}
			if i == 1 {
				s.closeEncoders()
			}
		}
		synctest.Wait()
		time.Sleep(time.Second)
		synctest.Wait()
		// Only the initial sample from each pacer should have been written.
		if v, a := video.samples.Load(), audio.samples.Load(); v != 3 || a != 3 {
			t.Fatalf("video samples=%d audio samples=%d, want 3 each", v, a)
		}
	})
}
