package session

import (
	"context"
	"encoding/binary"
	"log"
	"math"
	"time"

	pb "mynah/gen/go/proto/avatarengine/v1"
	"mynah/internal/mediaenc"
	"mynah/internal/tts"
)

// A reply belongs to one producer. Keep its context, subtitles, codec and
// partial frame together so late callbacks cannot join a replacement turn.
type reply struct {
	s        *Session
	ctx      context.Context
	cancel   context.CancelFunc
	audio    *mediaenc.Reply
	seq      uint64
	playhead time.Time
}

func (s *Session) beginReply(initial ConvState) *reply {
	if s.replies != nil && s.qwenMode() && !s.cloudVADMode() && s.speaking.Load() {
		s.Interrupt() // abort a previous manual request before sharing the socket
	}
	s.turnMu.Lock()
	defer s.turnMu.Unlock()
	if s.turnCancel != nil {
		s.turnCancel()
	}
	ctx, cancel := context.WithCancel(s.ctx)
	s.turnCancel = cancel
	r := &reply{s: s, ctx: ctx, cancel: cancel}
	if s.replies != nil {
		r.audio = s.replies.Begin(ctx, r.drained)
		initial = StateThinking // unmute the receiver only when PCM arrives
	}
	s.turnStart.Store(time.Now().UnixNano())
	s.turnSpkSeen.Store(false)
	s.turns.Add(1)
	s.speaking.Store(true) // interruptible even during generation
	s.dcEmit("start", "")
	if initial == StateSpeaking {
		s.fsm.to(StateSpeaking, EvAgentSpeechStart, "")
	} else {
		s.fsm.to(StateThinking, EvAgentThinking, "")
	}
	return r
}

func (r *reply) synthesize(client *tts.Client, text string) {
	if err := client.Stream(r.ctx, text, r.sentence(text)); err != nil && r.ctx.Err() == nil {
		log.Printf("[session %s] tts error: %v", r.s.ID, err)
	}
}

// Only the first chunk carries the sentence subtitle. Cloud transcripts
// that arrive separately use their own timing and pass an empty string.
func (r *reply) sentence(text string) func([]float32) {
	return func(pcm []float32) {
		if len(pcm) > 0 {
			r.writePCM(pcm, text)
			text = ""
		}
	}
}

func (r *reply) writePCM(pcm []float32, subtitle string) {
	s := r.s
	if len(pcm) == 0 || r.ctx.Err() != nil {
		return
	}
	if r.playhead.IsZero() {
		s.turnMu.Lock()
		if r.ctx.Err() != nil {
			s.turnMu.Unlock()
			return
		}
		log.Printf("[turn %s] first reply pcm +%dms", s.ID, s.sinceTurnMs())
		if s.fsm.get() != StateSpeaking {
			s.fsm.to(StateSpeaking, EvAgentSpeechStart, "")
		}
		s.turnMu.Unlock()
		r.playhead = time.Now()
	}
	if subtitle != "" {
		if now := time.Now(); r.playhead.Before(now) {
			r.playhead = now
		}
		s.scheduleDC(r.ctx, r.playhead.Add(s.subtitleLag()), "ing", subtitle)
	}
	r.playhead = r.playhead.Add(pcmDur(len(pcm)))

	if r.audio != nil {
		if err := r.audio.WritePCM(pcm); err != nil && r.ctx.Err() == nil {
			log.Printf("[session %s] encode reply: %v", s.ID, err)
		}
		return
	}
	buf := make([]byte, len(pcm)*4)
	for i, v := range pcm {
		binary.LittleEndian.PutUint32(buf[i*4:], math.Float32bits(v))
	}
	_ = s.send(&pb.ClientFrame{Msg: &pb.ClientFrame_Audio{
		Audio: &pb.AudioChunk{PcmF32Le_16K: buf, Seq: r.seq},
	}})
	r.seq++
}

// Local and manual worker turns historically clear speaking at producer
// completion. Cloud VAD waits for the worker's SpeechEnd instead.
func (r *reply) finish() {
	if r.audio == nil {
		r.clearSpeaking()
	}
	r.endPlayback()
}

func (r *reply) clearSpeaking() {
	r.s.turnMu.Lock()
	defer r.s.turnMu.Unlock()
	if r.ctx.Err() == nil {
		r.s.speaking.Store(false)
	}
}

func (r *reply) endPlayback() {
	if r.audio != nil {
		if err := r.audio.End(); err != nil && r.ctx.Err() == nil {
			log.Printf("[session %s] finish reply: %v", r.s.ID, err)
		}
	} else {
		r.s.scheduleDC(r.ctx, r.playhead.Add(r.s.subtitleLag()), "end", "")
	}
}

func (r *reply) drained() {
	s := r.s
	s.turnMu.Lock()
	defer s.turnMu.Unlock()
	if r.ctx.Err() != nil {
		return // replaced or interrupted during the last track write
	}
	r.cancel() // discard any remaining estimated cloud subtitles
	s.turnCancel = nil
	s.speaking.Store(false)
	s.fsm.to(StateIdle, EvAgentSpeechEnd, "")
	s.dcEmit("end", "")
}
