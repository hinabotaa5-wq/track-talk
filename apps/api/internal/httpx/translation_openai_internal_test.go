package httpx

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/hinata/track-talk/apps/api/internal/openai"
)

// 翻訳の委託先を OpenAI に変えても、健康兆候を検知した文は翻訳器へ送らない構造（#1955）が保たれる。
// 送るのは検知のない文だけで、検知文は原文のまま訳文の位置に戻る。全文が検知されたら呼び出さない。
func TestTranslateOneWithholdsHealthSentencesFromOpenAI(t *testing.T) {
	s, _ := exposureTestServer(t)
	var mu sync.Mutex
	var sent []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body struct {
			Input []struct {
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			} `json:"input"`
		}
		_ = json.Unmarshal(raw, &body)
		mu.Lock()
		sent = append(sent, body.Input[0].Content[0].Text)
		mu.Unlock()
		reply, _ := json.Marshal(map[string]string{"text": "Please check my start. Acceleration too."})
		payload, _ := json.Marshal(map[string]any{
			"model": "gpt-6.1-terra", "status": "completed",
			"output": []any{map[string]any{"type": "message", "content": []any{map[string]any{"type": "output_text", "text": string(reply)}}}},
			"usage":  map[string]int{"input_tokens": 1, "output_tokens": 1},
		})
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(payload)
	}))
	defer srv.Close()
	s.translator = openai.Client{Key: "test", Endpoint: srv.URL}
	ctx := context.Background()

	out, err := s.translateOne(ctx, toEnglish, "athlete", "スタートの姿勢を見てください。膝が痛いです。加速区間もお願いします。", false)
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	calls := append([]string(nil), sent...)
	mu.Unlock()
	if len(calls) != 2 {
		t.Fatalf("calls %d, want 2 (sentences before and after the withheld one)", len(calls))
	}
	// 指示文・用語集には「痛み」などの訳語の定義があるので、原文の欄（<<< と >>> の間）だけを見る。
	for _, p := range calls {
		i, j := strings.LastIndex(p, "<<<\n"), strings.LastIndex(p, "\n>>>")
		if i < 0 || j < i {
			t.Fatalf("source block not found:\n%s", p)
		}
		if src := p[i+4 : j]; strings.Contains(src, "膝") || strings.Contains(src, "痛い") {
			t.Fatalf("health sentence sent to translator: %q", src)
		}
	}
	if !strings.Contains(out, "膝が痛いです。") {
		t.Fatalf("withheld sentence not kept as original: %q", out)
	}

	// 全文が検知された場合は外部呼び出し自体を行わない。
	out, err = s.translateOne(ctx, toEnglish, "athlete", "膝が痛いです。", false)
	if err != nil || out != "膝が痛いです。" {
		t.Fatalf("all withheld: out=%q err=%v", out, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(sent) != 2 {
		t.Fatalf("translator called for an all-withheld source: %d calls", len(sent))
	}
}
