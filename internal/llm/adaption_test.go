package llm

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"mynah/core"
)

func TestAdaptionChat(t *testing.T) {
	if !slices.Equal(Providers, []string{"openai", "dify", "coze", "adaption"}) {
		t.Fatalf("unexpected provider order: %v", Providers)
	}
	for _, tc := range []struct {
		name       string
		stream     bool
		maxTokens  int
		wantTokens int
		response   string
		wantDeltas []string
	}{
		{"blocking", false, 0, 1024,
			`{"choices":[{"message":{"reasoning_content":"ignored","content":"hello"}}]}`,
			[]string{"hello"}},
		{"stream", true, 4096, 4096,
			"data: " + `{"choices":[{"delta":{"reasoning_content":"ignored","content":null}}]}` + "\n\n" +
				"data: " + `{"choices":[{"delta":{"content":"hel"}}]}` + "\n\n" +
				"data: " + `{"choices":[{"delta":{"content":"lo"}}]}` + "\n\ndata: [DONE]\n\n",
			[]string{"hel", "lo"}},
		{"null", false, 16, 1024,
			`{"choices":[{"message":{"reasoning_content":"ignored","content":null}}]}`, nil},
		{"empty", false, 0, 1024,
			`{"choices":[{"message":{"reasoning_content":"ignored","content":""}}]}`, nil},
		{"reasoning only stream", true, 0, 1024,
			"data: " + `{"choices":[{"delta":{"reasoning_content":"ignored"}}]}` + "\n\ndata: [DONE]\n\n", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("ADAPTION_API_KEY", t.Name())
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/api/v1/chat/completions" {
					t.Error("unexpected chat method or path")
				}
				if r.Header.Get("Authorization") != "Bearer "+t.Name() {
					t.Error("missing or incorrect bearer authorization")
				}
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
					return
				}
				if body["model"] != "glm-5.3-flash" || body["stream"] != tc.stream ||
					body["reasoning_effort"] != "low" || body["max_tokens"] != float64(tc.wantTokens) {
					t.Error("unexpected model, streaming flag or reasoning options")
				}
				for _, field := range []string{"thinking", "chat_template_kwargs", "api_key"} {
					if _, ok := body[field]; ok {
						t.Errorf("unexpected request field %q", field)
					}
				}
				if tc.stream {
					w.Header().Set("Content-Type", "text/event-stream")
				}
				fmt.Fprint(w, tc.response)
			}))
			defer srv.Close()

			p, err := FromConfig("adaption", srv.URL+"/api/v1/", "", "", "sys", "", tc.stream)
			if err != nil {
				t.Fatal(err)
			}
			c := p.(*Client)
			if c.BaseURL != srv.URL+"/api/v1" {
				t.Fatal("base_url override was not used")
			}
			c.MaxTokens = tc.maxTokens
			var deltas []string
			reply, err := c.StreamChat(t.Context(), "", []Message{{Role: "user", Content: "hi"}}, nil,
				func(d string) { deltas = append(deltas, d) })
			if !slices.Equal(deltas, tc.wantDeltas) || reply != strings.Join(tc.wantDeltas, "") {
				t.Error("reply or callbacks did not contain exactly the expected content")
			}
			if tc.wantDeltas == nil {
				if err == nil || !strings.Contains(err.Error(), "empty reply content") || strings.Contains(err.Error(), "ignored") {
					t.Error("expected an empty content error without reasoning text")
				}
			} else if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestAdaptionToolCall(t *testing.T) {
	var body string
	srv := sseServer(t, []string{
		`{"choices":[{"delta":{"reasoning_content":"ignored"}}]}`,
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"name":"refresh"}}]}}]}`,
	}, &body)
	defer srv.Close()
	p, err := FromConfig("adaption", srv.URL, "custom", t.Name(), "sys", "", true)
	if err != nil || p.(*Client).BaseURL != srv.URL {
		t.Fatal("failed to select local tool server")
	}
	reply, calls, err := p.(core.ToolChatProvider).StreamChatTools(t.Context(), "", nil, nil,
		[]core.ToolSpec{{Name: "refresh"}}, func(string) { t.Error("unexpected content delta") })
	if err != nil || reply != "" || len(calls) != 1 || calls[0].Name != "refresh" {
		t.Fatal("a tool call without content should succeed")
	}
	for _, want := range []string{`"model":"custom"`, `"max_tokens":1024`, `"reasoning_effort":"low"`} {
		if !strings.Contains(body, want) {
			t.Errorf("tool request missing %s", want)
		}
	}
}

func TestAdaptionStatusError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, r.Header.Get("Authorization"), http.StatusUnauthorized)
	}))
	defer srv.Close()
	p, err := FromConfig("adaption", srv.URL, "", t.Name(), "", "", false)
	if err != nil || p.(*Client).BaseURL != srv.URL {
		t.Fatal("failed to select local error server")
	}
	_, err = p.StreamChat(t.Context(), "", nil, nil, func(string) {})
	if err == nil || !strings.Contains(err.Error(), "401") || strings.Contains(err.Error(), t.Name()) {
		t.Error("expected HTTP status without reflected authorization")
	}
}

func TestOpenAIRequestUnchanged(t *testing.T) {
	t.Setenv("ADAPTION_API_KEY", t.Name())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		const want = `{"model":"m","messages":[{"role":"system","content":"sys"}],"stream":false}`
		if err != nil || string(b) != want || r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "" {
			t.Error("ordinary request changed")
		}
		fmt.Fprint(w, `{"choices":[{"message":{"content":null}}]}`)
	}))
	defer srv.Close()
	for _, provider := range []string{"", "openai"} {
		p, err := FromConfig(provider, srv.URL, "m", "", "sys", "", false)
		if err != nil {
			t.Fatal(err)
		}
		reply, err := p.StreamChat(t.Context(), "", nil, nil, func(string) { t.Error("unexpected delta") })
		if err != nil || reply != "" {
			t.Errorf("provider %q changed its empty reply behavior", provider)
		}
	}
}
