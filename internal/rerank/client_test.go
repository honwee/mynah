package rerank

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"mynah/core"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	defer r.Body.Close()
	return f(r)
}

func TestRerank(t *testing.T) {
	chunks := []core.Chunk{
		{DocID: 1, Filename: "one.md", Seq: 1, Content: "first", Score: 0.9},
		{DocID: 1, Filename: "one.md", Seq: 2, Content: "second", Score: 0.8},
		{DocID: 2, Filename: "two.md", Seq: 1, Content: "third", Score: 0.7},
	}
	const responseBody = `{"results":[
		{"index":2,"relevance_score":0.5},
		{"index":1,"relevance_score":0.9},
		{"index":0,"relevance_score":0.5}
	]}`
	// Tied chunks keep the upstream order, which reverses their input order.
	want := []core.Chunk{chunks[1], chunks[2], chunks[0]}
	want[0].RerankScore, want[1].RerankScore, want[2].RerankScore = 0.9, 0.5, 0.5

	for _, tc := range []struct {
		name, key string
		auth      []string
	}{
		{"anonymous", "", nil},
		{"bearer", t.Name(), []string{"Bearer " + t.Name()}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := New("https://example.invalid/api///", "model-1", tc.key)
			client.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.Method != http.MethodPost || r.URL.String() != "https://example.invalid/api/v1/rerank" {
					t.Errorf("unexpected request %s %s", r.Method, r.URL)
				}
				if got := r.Header.Get("Content-Type"); got != "application/json" {
					t.Errorf("Content-Type = %q, want application/json", got)
				}
				if got := r.Header.Values("Authorization"); !slices.Equal(got, tc.auth) {
					t.Errorf("Authorization = %q, want %q", got, tc.auth)
				}
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Fatal(err)
				}
				wantBody := map[string]any{
					"model":     "model-1",
					"query":     "question",
					"documents": []any{"first", "second", "third"},
				}
				if !reflect.DeepEqual(body, wantBody) {
					t.Errorf("request body = %v, want %v", body, wantBody)
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(responseBody))}, nil
			})
			input := slices.Clone(chunks)
			got, err := client.Rerank(t.Context(), "question", input)
			if err != nil || !slices.Equal(got, want) {
				t.Errorf("Rerank = %+v, %v, want %+v, nil", got, err, want)
			}
			if !slices.Equal(input, chunks) {
				t.Errorf("input changed to %+v", input)
			}
		})
	}
}

func TestRerankEmptyInput(t *testing.T) {
	client := New("https://example.invalid", "", "")
	client.http.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("empty input triggered HTTP request")
		return nil, nil
	})
	if got, err := client.Rerank(t.Context(), "question", nil); err != nil || len(got) != 0 {
		t.Fatalf("Rerank = %v, %v, want empty result and nil error", got, err)
	}
}

func TestRerankErrors(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		err    error
	}{
		{"transport", 0, "", errors.New("connection failed")},
		{"non-200", 503, `{"results":[{"index":0,"relevance_score":1}]}`, nil},
		{"malformed JSON", 200, `{"results":`, nil},
		{"empty results", 200, `{"results":[]}`, nil},
		{"negative index", 200, `{"results":[{"index":-1}]}`, nil},
		{"index past end", 200, `{"results":[{"index":0},{"index":1}]}`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := New("https://example.invalid", "", "")
			client.http.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
				if tc.err != nil {
					return nil, tc.err
				}
				return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})
			got, err := client.Rerank(t.Context(), "question", []core.Chunk{{Content: "first"}})
			if err == nil || len(got) != 0 || (tc.err != nil && !errors.Is(err, tc.err)) {
				t.Errorf("Rerank = %v, %v, want no chunks and an error", got, err)
			}
		})
	}
}
