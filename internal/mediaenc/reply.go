package mediaenc

import (
	"context"
	"sync"
	"time"

	"github.com/pion/opus"
	"github.com/pion/webrtc/v4/pkg/media"
)

// A complete Opus packet (one mono 20 ms CELT silence frame). Never infer
// silence from a short speech packet, or depend on a baked avatar's assets.
var opusSilence = []byte{0xf8, 0xff, 0xfe}

// ReplyPacer is the audio-only alternative to the paired worker pacers.
// Each producer holds its own Reply, so even a late write after Flush cannot
// land in the next turn's queue.
type ReplyPacer struct {
	track   sampleWriter
	mu      sync.Mutex
	current *Reply
}

// Reply has one producer. Cancel its context before replacing or flushing it
// to unblock backpressure, even if the peer hasn't connected yet.
type Reply struct {
	ctx     context.Context
	drained func()
	packets chan []byte

	encoder *opus.Encoder
	frame   [320]int16 // mono 16 kHz, 20 ms
	used    int
}

func NewReplyPacer(track sampleWriter) *ReplyPacer {
	return &ReplyPacer{track: track}
}

func (p *ReplyPacer) Begin(ctx context.Context, drained func()) *Reply {
	r := &Reply{ctx: ctx, drained: drained, packets: make(chan []byte, 400)}
	p.mu.Lock()
	p.current = r
	p.mu.Unlock()
	return r
}

func (p *ReplyPacer) Flush() {
	p.mu.Lock()
	p.current = nil
	p.mu.Unlock()
}

// AvailablePCM is the number of samples the sole producer can write without
// waiting for playback, including room to pad the final frame in End. The
// pacer can only increase this bound while the producer is writing.
func (r *Reply) AvailablePCM() int {
	return max(0, (cap(r.packets)-len(r.packets))*len(r.frame)-r.used)
}

// WritePCM accepts arbitrarily split normalized float PCM. EncodeSILK takes
// signed PCM at the bandwidth's native rate, avoiding a 48 kHz resample.
func (r *Reply) WritePCM(pcm []float32) error {
	for len(pcm) > 0 {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		n := min(len(pcm), len(r.frame)-r.used)
		for i, v := range pcm[:n] {
			r.frame[r.used+i] = int16(max(-32768, min(32767, v*32768)))
		}
		pcm = pcm[n:]
		r.used += n
		if r.used == len(r.frame) {
			if err := r.encode(); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *Reply) encode() error {
	r.used = 0
	if r.encoder == nil {
		enc, err := opus.NewEncoder()
		if err != nil {
			return err
		}
		r.encoder = enc
	}
	var buf [1276]byte
	n, err := r.encoder.EncodeSILK(r.frame[:], opus.BandwidthWideband, buf[:])
	if err != nil {
		return err
	}
	select {
	case r.packets <- append([]byte(nil), buf[:n]...):
		return nil
	case <-r.ctx.Done():
		return r.ctx.Err()
	}
}

// End pads the final frame and marks the queue complete. A temporary
// underrun before End should produce silence without ending the turn.
func (r *Reply) End() error {
	defer close(r.packets)
	if r.used == 0 || r.ctx.Err() != nil {
		return nil
	}
	clear(r.frame[r.used:])
	return r.encode()
}

// Run starts once the peer is connected. A slow write skips missed ticks
// instead of bursting several packets into the receiver's jitter buffer.
func (p *ReplyPacer) Run(ctx context.Context) {
	NewGate(1).Arrive("audio")
	tick := time.NewTicker(opusFrameDur)
	defer tick.Stop()
	// Prime the receiver even if a greeting queued PCM before ICE connected.
	_ = p.track.WriteSample(media.Sample{Data: opusSilence, Duration: opusFrameDur})
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			p.writeSample()
		}
	}
}

func (p *ReplyPacer) writeSample() {
	var drained func()
	data := opusSilence
	// Serialize the final handoff with Flush. Never run session callbacks
	// under this lock (interrupt also takes the session turn lock).
	p.mu.Lock()
	if r := p.current; r != nil && r.ctx.Err() == nil {
		select {
		case pkt, ok := <-r.packets:
			if ok {
				data = pkt
			} else {
				p.current = nil
				drained = r.drained
			}
		default:
		}
	}
	_ = p.track.WriteSample(media.Sample{Data: data, Duration: opusFrameDur})
	p.mu.Unlock()
	if drained != nil {
		drained()
	}
}
