package tts

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"math"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
)

type speechReply struct {
	status int
	body   io.Reader
	err    error
	check  func(*http.Request)
}

func (s speechReply) RoundTrip(r *http.Request) (*http.Response, error) {
	defer r.Body.Close()
	if s.check != nil {
		s.check(r)
	}
	if s.err != nil {
		return nil, s.err
	}
	return &http.Response{StatusCode: s.status, Body: io.NopCloser(s.body)}, nil
}

func TestStreamRequest(t *testing.T) {
	for _, tc := range []struct {
		name, voice, instructions string
		seed                      int
	}{
		{"defaults", "", "", 0},
		{"seeded default voice", "", "", 17},
		{"custom voice with instructions", "demo", "更沉稳", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := New("https://tts.invalid", tc.voice, tc.seed)
			c.Instructions = tc.instructions
			want := map[string]any{
				"input": "Hello", "voice": "vivian", "response_format": "pcm",
				"speed": 1.0, "language": "Auto", "task_type": "CustomVoice", "stream": true,
			}
			if tc.voice != "" {
				want["voice"] = tc.voice
			}
			if tc.instructions != "" {
				want["instructions"] = tc.instructions
			}
			if tc.seed != 0 {
				want["seed"] = float64(tc.seed)
			}
			var got map[string]any
			check := func(r *http.Request) {
				if r.Method != "POST" || r.URL.String() != "https://tts.invalid/v1/audio/speech" {
					t.Errorf("unexpected request %s %s", r.Method, r.URL)
				}
				if ct := r.Header.Get("Content-Type"); ct != "application/json" {
					t.Errorf("Content-Type = %q, want application/json", ct)
				}
				if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
					t.Fatal(err)
				}
			}
			c.HTTP.Transport = speechReply{status: 200, body: http.NoBody, check: check}
			if err := c.Stream(t.Context(), "Hello", func([]float32) { t.Fatal("unexpected PCM") }); err != nil {
				t.Fatal(err)
			}
			if !maps.Equal(got, want) {
				t.Errorf("request = %v, want %v", got, want)
			}
		})
	}
}

func TestStreamPCM(t *testing.T) {
	var buf bytes.Buffer
	if err := binary.Write(&buf, binary.LittleEndian, []int16{-3000, -2000, -1000, 0, 1000, 2000}); err != nil {
		t.Fatal(err)
	}
	pcm := buf.Bytes()
	// At 24 -> 16 kHz the output samples land at input positions 0, 1.5, 3 and 4.5.
	want := []float32{-3000.0 / 32767, -1500.0 / 32767, 0, 1500.0 / 32767}
	for _, tc := range []struct {
		name string
		body io.Reader
		want []float32
	}{
		{"single read with EOF", iotest.DataErrReader(bytes.NewReader(pcm)), want},
		{"one byte", iotest.OneByteReader(bytes.NewReader(pcm)), want},
		{"irregular", io.MultiReader(bytes.NewReader(pcm[:5]), bytes.NewReader(pcm[5:8]), bytes.NewReader(pcm[8:])), want},
		{"truncated final sample", bytes.NewReader(pcm[:11]), want[:3]},
		{"lone byte", bytes.NewReader(pcm[:1]), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := New("https://tts.invalid", "", 0)
			c.HTTP.Transport = speechReply{status: 200, body: tc.body}
			var got []float32
			err := c.Stream(t.Context(), "Hello", func(chunk []float32) {
				got = append(got, chunk...)
			})
			if err != nil {
				t.Fatal(err)
			}
			if !slices.EqualFunc(got, tc.want, func(a, b float32) bool { return math.Abs(float64(a-b)) < 1e-7 }) {
				t.Errorf("PCM = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestResamplerAcrossChunks(t *testing.T) {
	rs := resampler{ratio: 1.5}
	for i, step := range []struct{ in, want []float32 }{
		{[]float32{-2, 6}, []float32{-2}},
		{nil, nil},                             // An incomplete PCM sample contributes no input.
		{[]float32{-4, 2, 3}, []float32{1, 2}}, // Interpolate between 6 and -4.
		{[]float32{-9}, []float32{-3}},         // Interpolate between 3 and -9.
	} {
		if got := rs.process(step.in); !slices.Equal(got, step.want) {
			t.Errorf("chunk %d produced %v, want %v", i, got, step.want)
		}
	}
}

func TestStreamCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c := New("https://tts.invalid", "", 0)
	// Cancel from the first callback. A second read would return a different error.
	body := io.MultiReader(bytes.NewReader(make([]byte, 4)), iotest.ErrReader(io.ErrUnexpectedEOF))
	c.HTTP.Transport = speechReply{status: 200, body: body}
	err := c.Stream(ctx, "Hello", func([]float32) { cancel() })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Stream = %v, want cancellation", err)
	}
}

func TestStreamErrors(t *testing.T) {
	offline := errors.New("offline")
	for _, tc := range []struct {
		name  string
		reply speechReply
		cause error
	}{
		{"transport", speechReply{err: offline}, offline},
		{"read", speechReply{status: 200, body: iotest.ErrReader(io.ErrUnexpectedEOF)}, io.ErrUnexpectedEOF},
		{"non-200", speechReply{status: 503, body: strings.NewReader("unavailable")}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := New("https://tts.invalid", "", 0)
			c.HTTP.Transport = tc.reply
			err := c.Stream(t.Context(), "Hello", func([]float32) { t.Fatal("unexpected PCM") })
			if err == nil || (tc.cause != nil && !errors.Is(err, tc.cause)) {
				t.Errorf("Stream returned %v for %s failure", err, tc.name)
			}
		})
	}
}
