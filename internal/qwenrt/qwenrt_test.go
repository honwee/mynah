package qwenrt

import (
	"context"
	"encoding/base64"
	"testing"
	"testing/synctest"
)

func TestCloudBurstRetainsVAD(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := &Conn{events: make(chan event, 1), dead: make(chan struct{})}
		audio := event{Type: "response.audio.delta"}
		vad := event{Type: "input_audio_buffer.speech_started"}
		c.events <- audio
		done := make(chan bool, 1)
		go func() { done <- c.enqueue(vad, true) }()
		synctest.Wait()
		if len(done) != 0 || <-c.events != audio {
			t.Fatal("VAD was discarded or jumped ahead of earlier events")
		}
		if !<-done || <-c.events != vad {
			t.Fatal("missing speech_started after a full inbox")
		}
		c.events <- audio
		go func() { done <- c.enqueue(vad, true) }()
		synctest.Wait()
		close(c.dead)
		if <-done {
			t.Fatal("closing the connection did not release the reader")
		}
	})
}

func TestServeLateCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c := &Conn{events: make(chan event, 6), dropID: "old"}
	start := event{Type: "response.created"}
	start.Response.ID = "new"
	done := event{Type: "response.done"}
	done.Response.ID = "old"
	audio := event{Type: "response.audio.delta", ResponseID: "old", Delta: base64.StdEncoding.EncodeToString(make([]byte, 960))}
	c.events <- start
	c.events <- done
	c.events <- audio
	audio.ResponseID = "new"
	c.events <- audio
	done.Response.ID = "new"
	c.events <- done
	c.events <- event{Type: "input_audio_buffer.speech_started"}
	var pcm, ends int
	err := c.Serve(ctx, ServeEvents{
		OnPCM:         func([]float32) { pcm++ },
		OnReplyDone:   func(string) { ends++ },
		OnSpeechStart: cancel,
	})
	if err != context.Canceled || pcm != 1 || ends != 1 {
		t.Fatalf("want only the replacement's audio and end, got pcm=%d ends=%d err=%v", pcm, ends, err)
	}
}

// A canceled manual producer must not drain events from the next turn or
// submit a response after waiting for its predecessor to release the socket.
func TestCanceledManualTurnLeavesEventsAlone(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	c := &Conn{events: make(chan event, 1)}
	c.events <- event{Type: "response.created"}
	if _, err := c.Turn(ctx, "test", nil, nil, nil); err != context.Canceled {
		t.Fatalf("Turn: %v", err)
	}
	if _, err := c.SpeakVerbatimTurn(ctx, "test", nil, nil); err != context.Canceled {
		t.Fatalf("SpeakVerbatimTurn: %v", err)
	}
	if len(c.events) != 1 {
		t.Fatal("canceled turn consumed the next response")
	}
}
