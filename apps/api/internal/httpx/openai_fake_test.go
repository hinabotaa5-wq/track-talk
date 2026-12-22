package httpx_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

// fakeOpenAI は翻訳（OpenAI Responses API）の代わりに reply を返し、届いたプロンプト・モデル・推論設定・store を残す。
// 実 API は叩かない。感覚メモのまとめ（Anthropic）の代役は fakeClaude。
type fakeOpenAI struct {
	mu    sync.Mutex
	reply string
	// status が 0 でなければ、その HTTP ステータスで返す（回数の上限の 429 など）。
	status  int
	prompts []string
	models  []string
	efforts []string
	stores  []any
}

// openAIRequest は代役が読む Responses API の本文。
type openAIRequest struct {
	Model     string `json:"model"`
	Store     any    `json:"store"`
	Reasoning struct {
		Effort string `json:"effort"`
	} `json:"reasoning"`
	Input []struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	} `json:"input"`
}

func decodeOpenAIRequest(t *testing.T, r *http.Request) openAIRequest {
	t.Helper()
	if r.URL.Path != "/responses" {
		t.Errorf("openai path = %s", r.URL.Path)
	}
	raw, _ := io.ReadAll(r.Body)
	var body openAIRequest
	_ = json.Unmarshal(raw, &body)
	return body
}

func (b openAIRequest) prompt() string {
	if len(b.Input) == 0 || len(b.Input[0].Content) == 0 {
		return ""
	}
	return b.Input[0].Content[0].Text
}

// openAICompleted は完了した応答（本文 text）を返す。
func openAICompleted(model, text string) []byte {
	payload, _ := json.Marshal(map[string]any{
		"id": "resp_test", "object": "response", "model": model, "status": "completed",
		"output": []any{map[string]any{
			"type": "message", "role": "assistant",
			"content": []any{map[string]any{"type": "output_text", "text": text}},
		}},
		"usage": map[string]any{"input_tokens": 1, "output_tokens": 1},
	})
	return payload
}

func (f *fakeOpenAI) serve(t *testing.T) string {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := decodeOpenAIRequest(t, r)
		f.mu.Lock()
		defer f.mu.Unlock()
		f.prompts = append(f.prompts, body.prompt())
		f.models = append(f.models, body.Model)
		f.efforts = append(f.efforts, body.Reasoning.Effort)
		f.stores = append(f.stores, body.Store)
		w.Header().Set("Content-Type", "application/json")
		if f.status != 0 {
			w.WriteHeader(f.status)
			_, _ = w.Write([]byte(`{"error":{"type":"rate_limit_error","message":"rate limited"}}`))
			return
		}
		_, _ = w.Write(openAICompleted(body.Model, f.reply))
	}))
	t.Cleanup(server.Close)
	return server.URL
}
