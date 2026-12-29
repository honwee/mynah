package qwenrt

import (
	"context"
	"encoding/base64"
	"testing"
)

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
