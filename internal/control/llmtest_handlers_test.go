package control

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAdaptionConnectionTest(t *testing.T) {
	t.Setenv("ADAPTION_API_KEY", t.Name())
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Stream    bool `json:"stream"`
			MaxTokens int  `json:"max_tokens"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Stream || req.MaxTokens != 2048 {
			t.Error("connection test did not use the submitted stream and max_tokens settings")
		}
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer "+t.Name() {
			t.Error("unexpected connection test endpoint or authorization")
		}
		fmt.Fprint(w, `{"choices":[{"message":{"reasoning_content":"ignored","content":"hello"}}]}`)
	}))
	defer upstream.Close()

	body := fmt.Sprintf(`{"provider":"adaption","base_url":%q,"stream":false,"max_tokens":2048}`, upstream.URL)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/config/llm/test", strings.NewReader(body))
	(&Server{}).handleLLMTest(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"reply":"hello"`) ||
		strings.Contains(rec.Body.String(), "ignored") || strings.Contains(rec.Body.String(), t.Name()) {
		t.Error("expected only reply text and timing from the connection test")
	}
}
