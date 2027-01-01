// Package llm holds cored's chat providers behind core.ChatProvider: the
// openai provider (this file) speaks /v1/chat/completions and covers ollama,
// vLLM, FastGPT, RAGFlow, OneAPI and the clouds; dify.go and coze.go translate
// to those platforms' native protocols. The session orchestrator consumes the
// token stream and slices it into punctuation-bounded sentences for TTS.
package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"mynah/core"
)

// Message is one chat-history entry (alias so existing callers keep working).
type Message = core.ChatMessage

// DefaultSystemPrompt is the persona used when the operator leaves
// llm.system_prompt empty.
const DefaultSystemPrompt = "你是一个数字人助手，用简短、口语化的中文回答，不要用列表、markdown 或表情符号。"

// Client speaks the OpenAI chat completions protocol, with optional SSE.
type Client struct {
	BaseURL string // service root, or Adaption's versioned API base
	Model   string
	APIKey  string // optional (bearer)
	System  string // system prompt
	// Streaming off = one blocking request; for OpenAI-compatible backends
	// that can't do SSE. onDelta then fires once with the whole reply.
	Streaming bool
	HTTP      *http.Client

	adaption  bool
	MaxTokens int // Adaption only
}

func New(baseURL, model, apiKey, system string) *Client {
	if system == "" {
		system = DefaultSystemPrompt
	}
	return &Client{BaseURL: baseURL, Model: model, APIKey: apiKey, System: system,
		Streaming: true, HTTP: &http.Client{}}
}

type chatReq struct {
	Model    string    `json:"model"`
	Messages []Message `json:"messages"`
	Stream   bool      `json:"stream"`
	reasoningOptions
}

type reasoningOptions struct {
	ReasoningEffort string `json:"reasoning_effort,omitempty"`
	MaxTokens       int    `json:"max_tokens,omitempty"`
}

func (c *Client) reasoning() reasoningOptions {
	if !c.adaption {
		return reasoningOptions{}
	}
	// Reasoning shares the output budget. Leave room for a short spoken
	// answer even when a smaller limit would be spent entirely on reasoning.
	return reasoningOptions{ReasoningEffort: "low", MaxTokens: max(1024, c.MaxTokens)}
}

type chatChunk struct {
	Choices []struct {
		Delta struct {
			Content string `json:"content"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
}

// chatResp is the non-streaming response shape (stream toggle off).
type chatResp struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
}

// postChat is shared by ordinary turns and rounds with tools.
func (c *Client) postChat(ctx context.Context, payload any) (*http.Response, error) {
	base := c.BaseURL
	if c.adaption {
		base = strings.TrimSuffix(base, "/v1")
	}
	body, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.APIKey)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		if c.adaption {
			// Upstream diagnostics may echo credentials into session logs.
			return nil, fmt.Errorf("adaption status %d", resp.StatusCode)
		}
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return nil, fmt.Errorf("llm status %d: %s", resp.StatusCode, string(b))
	}
	return resp, nil
}

// Decode only content, never reasoning_content. A tool call can legitimately
// have no content, but a reasoning-only answer leaves nothing to speak.
func (c *Client) checkReply(ctx context.Context, reply string, calls []core.ToolCall) error {
	if c.adaption && ctx.Err() == nil && len(calls) == 0 && strings.TrimSpace(reply) == "" {
		return fmt.Errorf("adaption: empty reply content (reasoning may have exhausted max_tokens)")
	}
	return nil
}

// Stream sends the system prompt + extra per-turn messages (e.g. RAG context,
// injected after the system prompt, never stored in history) + history, and
// invokes onDelta with each content fragment as it arrives. Returns the full
// assistant reply.
func (c *Client) Stream(ctx context.Context, history []Message, extra []Message, onDelta func(string)) (string, error) {
	msgs := make([]Message, 0, len(history)+len(extra)+1)
	msgs = append(msgs, Message{Role: "system", Content: c.System})
	msgs = append(msgs, extra...)
	msgs = append(msgs, history...)
	resp, err := c.postChat(ctx, chatReq{
		Model: c.Model, Messages: msgs, Stream: c.Streaming, reasoningOptions: c.reasoning(),
	})
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if !c.Streaming {
		var cr chatResp
		if err := json.NewDecoder(io.LimitReader(resp.Body, 4*1024*1024)).Decode(&cr); err != nil {
			return "", err
		}
		if len(cr.Choices) == 0 {
			return "", fmt.Errorf("llm response has no choices")
		}
		reply := cr.Choices[0].Message.Content
		if err := c.checkReply(ctx, reply, nil); err != nil {
			return "", err
		}
		if reply != "" {
			onDelta(reply)
		}
		return reply, nil
	}

	var full strings.Builder
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(line[5:])
		if data == "" || data == "[DONE]" {
			continue
		}
		var ch chatChunk
		if err := json.Unmarshal([]byte(data), &ch); err != nil {
			continue
		}
		for _, choice := range ch.Choices {
			if choice.Delta.Content != "" {
				full.WriteString(choice.Delta.Content)
				onDelta(choice.Delta.Content)
			}
		}
	}
	if err := sc.Err(); err != nil && ctx.Err() == nil {
		return full.String(), err
	}
	return full.String(), c.checkReply(ctx, full.String(), nil)
}

// StreamChat implements core.ChatProvider. The openai protocol is stateless,
// so convKey is ignored and the full history is sent every turn.
func (c *Client) StreamChat(ctx context.Context, _ string, history, extra []core.ChatMessage, onDelta func(string)) (string, error) {
	return c.Stream(ctx, history, extra, onDelta)
}
