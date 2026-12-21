package httpx

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// サインアップは IP ごとに1時間 signupHourlyLimit 回まで（本体 #2182）。
// 確認メールを1 IP から大量に出させて、認証メールと共有する送信枠を
// 焼き切る経路を抑える。同一 Wi-Fi の通常量は止めない。
func TestRateLimiterSignups(t *testing.T) {
	l := NewRateLimiter(nil)
	h := l.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	do := func(ip string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, signupPath, nil)
		req.RemoteAddr = net.JoinHostPort(ip, "1234")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// 上限までは今までどおり通す。
	for i := 0; i < signupHourlyLimit; i++ {
		if rec := do("203.0.113.11"); rec.Code != http.StatusOK {
			t.Fatalf("signup %d: %d", i, rec.Code)
		}
	}
	// 超えると、ほかの制限と同じ 429 rate_limited を Retry-After 付きで返す。
	rec := do("203.0.113.11")
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("over limit: %d", rec.Code)
	}
	var body errorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Error.Code != "rate_limited" || body.Error.Message != rateLimitedMessage {
		t.Fatalf("body %s", rec.Body.String())
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Fatalf("Retry-After missing")
	}
	// 別の IP は巻き込まれない。IPv6 は /64 でまとめて数える。
	if rec := do("203.0.113.12"); rec.Code != http.StatusOK {
		t.Fatalf("other ip: %d", rec.Code)
	}
	for i := 0; i < signupHourlyLimit; i++ {
		do("2001:db8:1::1")
	}
	if rec := do("2001:db8:1::2"); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("same /64: %d", rec.Code)
	}

	// 1時間たてば、また受ける。
	l.mu.Lock()
	for i := range l.signups["203.0.113.11"] {
		l.signups["203.0.113.11"][i] = l.signups["203.0.113.11"][i].Add(-time.Hour)
	}
	l.mu.Unlock()
	if rec := do("203.0.113.11"); rec.Code != http.StatusOK {
		t.Fatalf("after window: %d", rec.Code)
	}
}
