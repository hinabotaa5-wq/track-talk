package openai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

var testSchema = map[string]any{
	"type":                 "object",
	"properties":           map[string]any{"text": map[string]any{"type": "string"}},
	"required":             []string{"text"},
	"additionalProperties": false,
}

// serve は OpenAI の代役。受け取った本文を got に入れ、reply（JSON）を status で返す。
func serve(t *testing.T, status int, reply string, got *map[string]any, auth *string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/responses" || r.Method != http.MethodPost {
			t.Errorf("path %s %s", r.Method, r.URL.Path)
		}
		raw, _ := io.ReadAll(r.Body)
		if got != nil {
			_ = json.Unmarshal(raw, got)
		}
		if auth != nil {
			*auth = r.Header.Get("Authorization")
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(reply))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func completed(text string) string {
	b, _ := json.Marshal(map[string]any{
		"id": "resp_1", "object": "response", "model": "gpt-6.1-terra-2026-12-01", "status": "completed",
		"output": []any{
			map[string]any{"type": "reasoning", "summary": []any{}},
			map[string]any{"type": "message", "role": "assistant", "content": []any{map[string]any{"type": "output_text", "text": text}}},
		},
		"usage": map[string]any{
			"input_tokens": 120, "input_tokens_details": map[string]any{"cached_tokens": 20},
			"output_tokens": 30, "output_tokens_details": map[string]any{"reasoning_tokens": 0},
		},
	})
	return string(b)
}

// 受入条件1: gpt-6.1-terra・reasoning.effort=none・store=false・strict な json_schema で組み立て、
// temperature などの推論設定と衝突する値は送らない。
func TestGenerateJSONRequestShape(t *testing.T) {
	var got map[string]any
	var auth string
	url := serve(t, 200, completed(`{"text":"hello"}`), &got, &auth)
	c := Client{Key: "test-key", MaxOutputTokens: 8192, Endpoint: url}
	out, err := c.GenerateJSON(context.Background(), "訳してください", testSchema)
	if err != nil || out != `{"text":"hello"}` {
		t.Fatalf("out=%q err=%v", out, err)
	}
	if auth != "Bearer test-key" {
		t.Fatalf("auth header %q", auth)
	}
	if got["model"] != "gpt-6.1-terra" {
		t.Fatalf("model %v", got["model"])
	}
	if r, _ := got["reasoning"].(map[string]any); r["effort"] != "none" {
		t.Fatalf("reasoning %v", got["reasoning"])
	}
	if store, ok := got["store"].(bool); !ok || store {
		t.Fatalf("store must be explicit false: %v", got["store"])
	}
	if got["max_output_tokens"] != float64(8192) {
		t.Fatalf("max_output_tokens %v", got["max_output_tokens"])
	}
	for _, k := range []string{"temperature", "top_p", "top_logprobs"} {
		if _, ok := got[k]; ok {
			t.Fatalf("%s must not be sent", k)
		}
	}
	format := got["text"].(map[string]any)["format"].(map[string]any)
	if format["type"] != "json_schema" || format["strict"] != true || format["name"] != SchemaName || format["schema"] == nil {
		t.Fatalf("format %v", format)
	}
	input := got["input"].([]any)[0].(map[string]any)
	part := input["content"].([]any)[0].(map[string]any)
	if input["role"] != "user" || part["type"] != "input_text" || part["text"] != "訳してください" {
		t.Fatalf("input %v", input)
	}
}

// モデルは上書きできる（TRANSLATION_MODEL）。
func TestGenerateJSONModelOverride(t *testing.T) {
	var got map[string]any
	url := serve(t, 200, completed(`{"text":"x"}`), &got, nil)
	c := Client{Key: "k", Model: "gpt-6.1-sol", Endpoint: url}
	if _, err := c.GenerateJSON(context.Background(), "p", testSchema); err != nil {
		t.Fatal(err)
	}
	if got["model"] != "gpt-6.1-sol" {
		t.Fatalf("model %v", got["model"])
	}
}

// 受入条件5: キーが無ければ送らずに止める（原文のまま成功にしない）。
func TestGenerateJSONNoKey(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true }))
	defer srv.Close()
	out, err := Client{Endpoint: srv.URL}.GenerateJSON(context.Background(), "p", testSchema)
	if !errors.Is(err, ErrNoKey) || out != "" || called {
		t.Fatalf("out=%q err=%v called=%v", out, err, called)
	}
}

// 使ったトークン数は拒否・途中切れでも渡す。応答のモデル名を使う。
func TestGenerateJSONUsage(t *testing.T) {
	url := serve(t, 200, completed(`{"text":"x"}`), nil, nil)
	var u Usage
	c := Client{Key: "k", Endpoint: url, OnUsage: func(_ context.Context, usage Usage) { u = usage }}
	if _, err := c.GenerateJSON(context.Background(), "p", testSchema); err != nil {
		t.Fatal(err)
	}
	if u != (Usage{Model: "gpt-6.1-terra-2026-12-01", InputTokens: 120, CachedInputTokens: 20, OutputTokens: 30}) {
		t.Fatalf("usage %+v", u)
	}
}

// スキーマに合わない応答・途中切れ・拒否・本文なし・失敗の応答を成功扱いにしない。
// エラーに応答本文（原文が引用され得る）を含めない。
func TestGenerateJSONFailures(t *testing.T) {
	const secret = "原文の一部SECRET"
	cases := map[string]struct {
		status int
		reply  string
		want   error
	}{
		"refusal part":   {200, `{"model":"gpt-6.1-terra","status":"completed","output":[{"type":"message","content":[{"type":"refusal","refusal":"` + secret + `"}]}],"usage":{"input_tokens":1,"output_tokens":1}}`, ErrRefusal},
		"truncated":      {200, `{"model":"gpt-6.1-terra","status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"output":[{"type":"message","content":[{"type":"output_text","text":"{\"text\":\"` + secret + `"}]}],"usage":{"input_tokens":1,"output_tokens":1}}`, ErrTruncated},
		"content filter": {200, `{"model":"gpt-6.1-terra","status":"incomplete","incomplete_details":{"reason":"content_filter"},"output":[],"usage":{"input_tokens":1,"output_tokens":1}}`, ErrRefusal},
		"rate limit":     {429, `{"error":{"message":"` + secret + `"}}`, ErrRateLimited},
		"overloaded":     {503, `{"error":{"message":"` + secret + `"}}`, ErrRateLimited},
		"bad request":    {400, `{"error":{"message":"` + secret + `"}}`, nil},
		"failed status":  {200, `{"model":"gpt-6.1-terra","status":"failed","output":[]}`, nil},
		"empty":          {200, `{"model":"gpt-6.1-terra","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"  "}]}]}`, nil},
		"not json":       {200, `<html>` + secret, nil},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			url := serve(t, tc.status, tc.reply, nil, nil)
			usageCalls := 0
			c := Client{Key: "k", Endpoint: url, OnUsage: func(context.Context, Usage) { usageCalls++ }}
			out, err := c.GenerateJSON(context.Background(), "p", testSchema)
			if err == nil || out != "" {
				t.Fatalf("out=%q err=%v, want failure", out, err)
			}
			if tc.want != nil && !errors.Is(err, tc.want) {
				t.Fatalf("err=%v, want %v", err, tc.want)
			}
			if strings.Contains(err.Error(), "SECRET") {
				t.Fatalf("error leaks response body: %v", err)
			}
			if strings.Contains(tc.reply, `"usage"`) && usageCalls != 1 {
				t.Fatalf("usage calls %d, want 1 (billed even on failure)", usageCalls)
			}
		})
	}
}

// 時間切れは context.DeadlineExceeded として判別できる（翻訳側の分類 failureTimeout に乗る）。
func TestGenerateJSONTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, err := Client{Key: "k", Endpoint: srv.URL}.GenerateJSON(ctx, "p", testSchema)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err=%v", err)
	}
}
