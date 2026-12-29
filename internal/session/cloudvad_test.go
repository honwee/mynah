package session

import (
	"context"
	"testing"
	"testing/synctest"

	"mynah/internal/mediaenc"
)

// No pacer runs. Waiting for even one packet slot would make the subsequent
// speech_started callback unreachable on either provider's serial event loop.
func TestCloudAudioBackpressure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		provider := &cancelProbe{}
		s := &Session{ctx: ctx, fsm: newConvFSM(nil), replies: mediaenc.NewReplyPacer(nil),
			pipecatURL: "fixture", qwen: qwenState{conn: provider}}
		events := qwenServeEvents(s)
		done := make(chan struct{})
		go func() {
			events.OnReplyStart()
			events.OnPCM(make([]float32, 8*16000-1))
			events.OnPCM(make([]float32, 2)) // one sample beyond 400 packets
			events.OnReplyDone("truncated")
			events.OnSpeechStart()
			events.OnPCM(make([]float32, 320))
			events.OnReplyDone("late")
			close(done)
		}()
		synctest.Wait()
		select {
		case <-done:
		default:
			t.Fatal("cloud event loop blocked on the full reply queue")
		}
		if provider.cancels != 1 || s.IsSpeaking() || s.State() != "idle" || len(s.history) != 0 {
			t.Fatal("VAD failed to cancel queued playback or stale data reached history")
		}
	})
}
