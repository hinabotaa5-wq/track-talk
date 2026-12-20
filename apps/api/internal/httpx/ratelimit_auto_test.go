package httpx

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
)

// 本体 #2100：locale 同期・通知登録などの自動処理は通常操作と別枠で数える。
// 自動処理を上限まで繰り返しても通常の書き込みは弾かれず、逆も同じ。
// 制限自体は無効化せず、自動処理の枠も同じ1分30回で止まり、429 には
// 待機案内つきの文面と Retry-After（秒）が付く。
func TestRateLimiterAutomaticWritesUseSeparateBucket(t *testing.T) {
	h := NewRateLimiter(nil).Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	do := func(method, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		req.RemoteAddr = "203.0.113.9:1234"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	automatic := []struct{ method, path string }{
		{http.MethodPatch, "/v1/me/locale"},
		{http.MethodPost, "/v1/me/push-subscriptions"},
		{http.MethodDelete, "/v1/me/push-subscriptions"},
	}
	// 自動処理を上限（30回）まで繰り返しても通る。
	for i := 0; i < writeLimit; i++ {
		a := automatic[i%len(automatic)]
		if rec := do(a.method, a.path); rec.Code != http.StatusNoContent {
			t.Fatalf("automatic write %d (%s %s): %d", i, a.method, a.path, rec.Code)
		}
	}
	// 自動処理の枠自体は止まる（悪用防止を無効化しない）。
	rec := do(http.MethodPatch, "/v1/me/locale")
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("automatic over limit: %d", rec.Code)
	}
	var body errorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Error.Code != "rate_limited" || body.Error.Message != rateLimitedMessage {
		t.Fatalf("body %s", rec.Body.String())
	}
	if retry, err := strconv.Atoi(rec.Header().Get("Retry-After")); err != nil || retry < 1 || retry > 60 {
		t.Fatalf("Retry-After %q", rec.Header().Get("Retry-After"))
	}
	// 自動処理で枠を使い切っても、通常の書き込み（添削開始など）は弾かれない。
	for i := 0; i < writeLimit; i++ {
		if rec := do(http.MethodPost, "/v1/coaching/requests"); rec.Code != http.StatusNoContent {
			t.Fatalf("normal write %d after automatic writes: %d", i, rec.Code)
		}
	}
	// 通常操作の上限到達も同じ形（待機案内＋Retry-After）で返す。
	rec = do(http.MethodPost, "/v1/coaching/requests")
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("normal over limit: %d Retry-After %q", rec.Code, rec.Header().Get("Retry-After"))
	}
	// 通知のテスト送信は利用者の操作なので自動処理の枠に入らない（通常枠で数える）。
	if rec := do(http.MethodPost, "/v1/me/push-subscriptions/test"); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("push test should count as normal write: %d", rec.Code)
	}
	// 経路が同じでも自動処理でないメソッドは通常枠で数える。
	if rec := do(http.MethodPost, "/v1/me/locale"); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("POST locale should count as normal write: %d", rec.Code)
	}
}
