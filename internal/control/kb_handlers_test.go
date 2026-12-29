package control

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mynah/core"
	"mynah/internal/config"
)

type searchTestRetriever struct {
	hits   int
	fetchK int
}

func (r *searchTestRetriever) Retrieve(_ context.Context, _ string, topK int, _ float32) ([]core.Chunk, error) {
	r.fetchK = topK
	return make([]core.Chunk, r.hits), nil
}

type searchTestReranker struct{}

func (searchTestReranker) Rerank(_ context.Context, _ string, chunks []core.Chunk) ([]core.Chunk, error) {
	return chunks, nil
}

func TestSearchTestTopK(t *testing.T) {
	cases := []struct {
		name         string
		configured   int
		body         string
		reranker     core.Reranker
		hits         int
		wantTopK     int
		wantFetch    int
		wantChunks   int
		wantReranked bool
	}{
		{"negative config, no hits", -1, `{"query":"q"}`, nil, 0, 5, 5, 0, false},
		{"zero config", 0, `{"query":"q"}`, nil, 6, 5, 5, 5, false},
		{"positive config", 3, `{"query":"q"}`, nil, 6, 3, 3, 3, false},
		{"negative override", 3, `{"query":"q","top_k":-1,"rerank":false}`, searchTestReranker{}, 6, 5, 5, 5, false},
		{"zero override", 3, `{"query":"q","top_k":0}`, searchTestReranker{}, 6, 5, 20, 5, true},
		{"positive override", -1, `{"query":"q","top_k":1,"rerank":true}`, searchTestReranker{}, 6, 1, 12, 1, true},
		{"negative config with rerank", -1, `{"query":"q"}`, searchTestReranker{}, 6, 5, 20, 5, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			retriever := &searchTestRetriever{hits: tc.hits}
			req := httptest.NewRequest("POST", "/api/v1/kb/search-test", strings.NewReader(tc.body))
			rec := httptest.NewRecorder()
			serveSearchTest(rec, req, config.RAG{TopK: tc.configured}, retriever, tc.reranker)
			if rec.Code != http.StatusOK {
				t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
			}
			var resp struct {
				Data struct {
					TopK     int          `json:"top_k"`
					Chunks   []core.Chunk `json:"chunks"`
					Reranked bool         `json:"reranked"`
				} `json:"data"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatal(err)
			}
			got := resp.Data
			if got.TopK != tc.wantTopK {
				t.Errorf("top_k = %d, want %d", got.TopK, tc.wantTopK)
			}
			if retriever.fetchK != tc.wantFetch {
				t.Errorf("requested %d chunks, want %d", retriever.fetchK, tc.wantFetch)
			}
			if len(got.Chunks) != tc.wantChunks {
				t.Errorf("returned %d chunks, want %d", len(got.Chunks), tc.wantChunks)
			}
			if got.Reranked != tc.wantReranked {
				t.Errorf("reranked = %t, want %t", got.Reranked, tc.wantReranked)
			}
		})
	}
}
