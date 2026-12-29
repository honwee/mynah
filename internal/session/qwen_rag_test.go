package session

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"mynah/core"
)

// fakeRetriever returns canned chunks (or an error) for one query.
type fakeRetriever struct {
	chunks        []core.Chunk
	err           error
	gotQ          string
	gotTopK       int
	waitForCancel bool
}

func (f *fakeRetriever) Retrieve(ctx context.Context, query string, topK int, _ float32) ([]core.Chunk, error) {
	f.gotQ, f.gotTopK = query, topK
	if f.waitForCancel {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return f.chunks, f.err
}

// delayedRetriever deliberately returns successful hits even after cancellation.
type delayedRetriever struct {
	delay  time.Duration
	chunks []core.Chunk
}

func (r delayedRetriever) Retrieve(context.Context, string, int, float32) ([]core.Chunk, error) {
	time.Sleep(r.delay)
	return r.chunks, nil
}

// Model a parent whose deadline has arrived but cancellation hasn't run yet.
type deadlineOnlyContext struct {
	context.Context
	deadline time.Time
}

func (c deadlineOnlyContext) Deadline() (time.Time, bool) { return c.deadline, true }

func ragOpts() RAGOptions {
	return RAGOptions{Enabled: true, TopK: 2, Threshold: 0, Timeout: 2 * time.Second}
}

type fakeReranker struct {
	chunks []core.Chunk
	err    error
	delay  time.Duration
	called bool
}

func (f *fakeReranker) Rerank(context.Context, string, []core.Chunk) ([]core.Chunk, error) {
	f.called = true
	time.Sleep(f.delay)
	return f.chunks, f.err
}

func TestRetrieveForTurnTopK(t *testing.T) {
	m := &Manager{}
	hits := make([]core.Chunk, 6)
	cases := []struct {
		name      string
		topK      int
		reranker  core.Reranker
		wantFetch int
		wantLen   int
	}{
		{"zero", 0, nil, 5, 5},
		{"negative", -1, nil, 5, 5},
		{"positive", 2, nil, 2, 2},
		{"rerank with default", 0, &fakeReranker{chunks: hits}, 20, 5},
		{"empty rerank", 2, &fakeReranker{}, 12, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := &fakeRetriever{chunks: hits}
			opts := ragOpts()
			opts.TopK = tc.topK
			got := m.retrieveForTurn(context.Background(), "test", "q", r, tc.reranker, opts)
			if r.gotTopK != tc.wantFetch || len(got) != tc.wantLen {
				t.Fatalf("requested %d and returned %d chunks, want %d and %d", r.gotTopK, len(got), tc.wantFetch, tc.wantLen)
			}
		})
	}
}

// The knowledge a qwen push-to-talk turn seeds is exactly what the local brain
// injects as a system message: same retriever, same rendering. This pins the
// contract seedQwenRAG relies on — msgs[0].Content carries the framed chunks.
func TestRenderRAGCarriesChunksForCloudSeeding(t *testing.T) {
	const fact = "退货政策为签收后 17 天内无理由退货"
	m := &Manager{}
	r := &fakeRetriever{chunks: []core.Chunk{
		{Content: fact, Score: 0.91},
		{Content: "生鲜类商品除外", Score: 0.72},
	}}

	chunks := m.retrieveForTurn(context.Background(), "test", "退货几天？", r, nil, ragOpts())
	if len(chunks) != 2 {
		t.Fatalf("retrieveForTurn returned %d chunks, want 2", len(chunks))
	}
	if r.gotQ != "退货几天？" {
		t.Errorf("retriever saw query %q, want the user's text", r.gotQ)
	}

	msgs := renderRAG(chunks)
	if len(msgs) != 1 {
		t.Fatalf("renderRAG returned %d messages, want exactly 1 (seedQwenRAG uses msgs[0])", len(msgs))
	}
	if msgs[0].Role != "system" {
		t.Errorf("role = %q, want system", msgs[0].Role)
	}
	if !strings.Contains(msgs[0].Content, fact) {
		t.Errorf("rendered content lost the retrieved fact:\n%s", msgs[0].Content)
	}
	if !strings.Contains(msgs[0].Content, "生鲜类商品除外") {
		t.Errorf("rendered content dropped the second chunk:\n%s", msgs[0].Content)
	}
}

// RAG must never block or break a turn: a retriever failure, a timeout and an
// empty result all have to yield "no context" rather than an error path, since
// seedQwenRAG skips seeding on an empty render and proceeds with the turn.
func TestRAGDegradesToNoContext(t *testing.T) {
	m := &Manager{}
	cases := []struct {
		name string
		r    *fakeRetriever
	}{
		{"retriever error", &fakeRetriever{err: errors.New("embedder down")}},
		{"no hits", &fakeRetriever{}},
		{"timeout", &fakeRetriever{waitForCancel: true}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				chunks := m.retrieveForTurn(context.Background(), "test", "q", tc.r, nil, ragOpts())
				if len(chunks) != 0 {
					t.Fatalf("got %d chunks, want 0", len(chunks))
				}
				if msgs := renderRAG(chunks); len(msgs) != 0 {
					t.Fatalf("renderRAG returned %d messages, want 0", len(msgs))
				}
			})
		})
	}
}

func TestRetrieveForTurnExpiredRetrieval(t *testing.T) {
	m := &Manager{}
	opts := ragOpts()
	hits := []core.Chunk{{Content: "first"}, {Content: "second"}}
	check := func(t *testing.T, ctx context.Context, delay time.Duration) {
		t.Helper()
		r := delayedRetriever{delay: delay, chunks: hits}
		rr := &fakeReranker{chunks: hits}
		got := m.retrieveForTurn(ctx, "test", "q", r, rr, opts)
		if rr.called {
			t.Error("reranked expired hits")
		}
		if len(got) != 0 {
			t.Errorf("got %d expired chunks, want 0", len(got))
		}
	}
	t.Run("late success", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			check(t, context.Background(), opts.Timeout+time.Second)
		})
	})
	t.Run("parent canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		check(t, ctx, 0)
	})
	t.Run("deadline before cancellation", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx := deadlineOnlyContext{context.Background(), time.Now().Add(time.Second)}
			check(t, ctx, time.Second)
		})
	})
}

func TestRetrieveForTurnRerankBudget(t *testing.T) {
	m := &Manager{}
	opts := ragOpts()
	hits := []core.Chunk{{Content: "first"}, {Content: "second"}, {Content: "third"}}
	ranked := []core.Chunk{hits[2], hits[0]}
	failure := errors.New("reranker unavailable")
	// Retrieval consumes half the budget, leaving only half for reranking.
	half := opts.Timeout / 2
	for _, tc := range []struct {
		name  string
		delay time.Duration
		err   error
		want  []core.Chunk
	}{
		{"success", 0, nil, ranked},
		{"vector fallback", 0, failure, hits[:opts.TopK]},
		{"late success", half, nil, nil},
		{"late failure", half, failure, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := delayedRetriever{delay: half, chunks: hits}
				rr := &fakeReranker{chunks: ranked, err: tc.err, delay: tc.delay}
				got := m.retrieveForTurn(context.Background(), "test", "q", r, rr, opts)
				if !rr.called || !slices.Equal(got, tc.want) {
					t.Fatalf("reranker called=%t, got %v, want %v", rr.called, got, tc.want)
				}
			})
		})
	}
}

// A disabled knowledge base must not reach the cloud at all.
func TestRAGDisabledRetrievesNothing(t *testing.T) {
	m := &Manager{}
	r := &fakeRetriever{chunks: []core.Chunk{{Content: "should not be used"}}}
	opts := ragOpts()
	opts.Enabled = false
	if chunks := m.retrieveForTurn(context.Background(), "test", "q", r, nil, opts); len(chunks) != 0 {
		t.Fatalf("disabled RAG returned %d chunks", len(chunks))
	}
	if r.gotQ != "" {
		t.Errorf("disabled RAG still queried the retriever with %q", r.gotQ)
	}
}
