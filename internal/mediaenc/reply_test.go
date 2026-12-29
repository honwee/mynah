package mediaenc

import (
	"bytes"
	"context"
	"math"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pion/opus"
	"github.com/pion/webrtc/v4/pkg/media"
)

type replyTrack chan media.Sample

func (track replyTrack) WriteSample(sample media.Sample) error {
	track <- sample
	return nil
}

func replyTone(n int) []float32 {
	pcm := make([]float32, n)
	for i := range pcm {
		pcm[i] = float32(0.4 * math.Sin(2*math.Pi*500*float64(i)/16000))
	}
	return pcm
}

func replyRMS(pcm []float32) float64 {
	var sum float64
	for _, x := range pcm {
		sum += float64(x * x)
	}
	return math.Sqrt(sum / float64(len(pcm)))
}

func TestReplyPacer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		track := make(replyTrack, 6)
		p := NewReplyPacer(track)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go p.Run(ctx)
		dec, err := opus.NewDecoderWithOutput(48000, 1)
		if err != nil {
			t.Fatal(err)
		}
		// The first tick must play immediately, without a video participant.
		decode := func(index int) []float32 {
			t.Helper()
			if index > 0 {
				time.Sleep(20 * time.Millisecond)
			}
			synctest.Wait()
			if len(track) != 1 {
				t.Fatalf("expected one sample on tick %d, got %d", index, len(track))
			}
			sample := <-track
			if sample.Duration != 20*time.Millisecond {
				t.Fatalf("tick %d duration %s, want 20 ms", index, sample.Duration)
			}
			out := make([]float32, 960)
			if n, err := dec.DecodeToFloat32(sample.Data, out); err != nil || n != 960 {
				t.Fatalf("sample %d decoded to %d samples at 48 kHz: %v", index, n, err)
			}
			return out
		}
		if replyRMS(decode(0)) > 0.001 {
			t.Fatal("idle packet was audible")
		}

		var drains atomic.Int32
		r := p.Begin(ctx, func() { drains.Add(1) })
		pcm := replyTone(480)
		if err := r.WritePCM(pcm[:79]); err != nil {
			t.Fatal(err)
		}
		if replyRMS(decode(1)) > 0.001 || drains.Load() != 0 {
			t.Fatal("underrun should play silence and keep the turn open")
		}
		if err := r.WritePCM(pcm[79:]); err != nil {
			t.Fatal(err)
		}
		if err := r.End(); err != nil {
			t.Fatal(err)
		}
		full, tail := decode(2), decode(3)
		if replyRMS(full) < 0.1 || replyRMS(tail[:480]) < 0.1 || replyRMS(tail[720:]) > 0.01 {
			t.Fatalf("expected 30 ms tone and padded silence, RMS %.3f / %.3f / %.3f",
				replyRMS(full), replyRMS(tail[:480]), replyRMS(tail[720:]))
		}
		if drains.Load() != 0 {
			t.Fatal("drained before the last frame finished playing")
		}
		if replyRMS(decode(4)[480:]) > 0.001 || drains.Load() != 1 {
			t.Fatal("expected drain and idle silence on the next tick")
		}
		if replyRMS(decode(5)) > 0.001 || drains.Load() != 1 {
			t.Fatal("expected continued silence and only one drain")
		}
	})
}

func TestReplyFlushDiscardsQueuedAndLatePCM(t *testing.T) {
	track := make(replyTrack, 3)
	p := NewReplyPacer(track)
	old := p.Begin(t.Context(), func() { t.Fatal("interrupted reply drained") })
	if err := old.WritePCM(replyTone(480)); err != nil {
		t.Fatal(err)
	}
	p.Flush()
	p.writeSample()
	next := p.Begin(t.Context(), nil)
	// Simulate an in-flight producer finishing after the new turn started.
	if err := old.WritePCM(replyTone(160)); err != nil {
		t.Fatal(err)
	}
	if err := old.End(); err != nil {
		t.Fatal(err)
	}
	p.writeSample()
	if err := next.WritePCM(replyTone(320)); err != nil {
		t.Fatal(err)
	}
	p.writeSample()
	for i, wantSilence := range []bool{true, true, false} {
		if len(track) == 0 || bytes.Equal((<-track).Data, opusSilence) != wantSilence {
			t.Fatalf("tick %d after flush, want silence=%v", i, wantSilence)
		}
	}
}

func TestReplyCancelBlockedWriter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		r := NewReplyPacer(nil).Begin(ctx, nil)
		for range cap(r.packets) {
			r.packets <- opusSilence
		}
		done := make(chan error, 1)
		go func() { done <- r.WritePCM(replyTone(320)) }()
		synctest.Wait()
		if len(done) != 0 {
			t.Fatal("writer did not block on the full queue")
		}
		cancel()
		if err := <-done; err != context.Canceled {
			t.Fatalf("blocked writer returned %v", err)
		}
		if err := r.WritePCM(replyTone(1)); err != context.Canceled {
			t.Fatalf("late PCM returned %v", err)
		}
	})
}

func TestAvailablePCMReservesPaddedTail(t *testing.T) {
	r := NewReplyPacer(nil).Begin(t.Context(), nil)
	for range cap(r.packets) - 1 {
		r.packets <- opusSilence
	}
	if err := r.WritePCM(replyTone(79)); err != nil {
		t.Fatal(err)
	}
	if n := r.AvailablePCM(); n != 320-79 {
		t.Fatalf("remaining samples = %d, want 241", n)
	}
	if err := r.End(); err != nil {
		t.Fatal(err)
	}
	if len(r.packets) != cap(r.packets) {
		t.Fatal("expected the padded tail to occupy the last packet")
	}
}

func BenchmarkReplyEncode20ms(b *testing.B) {
	r := NewReplyPacer(nil).Begin(b.Context(), nil)
	pcm := replyTone(320)
	b.ReportAllocs()
	for b.Loop() {
		if err := r.WritePCM(pcm); err != nil {
			b.Fatal(err)
		}
		<-r.packets
	}
}
