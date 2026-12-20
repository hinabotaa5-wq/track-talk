package httpx

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// 保護者トークンの URL への GET は IP ごとに1分60回まで（監査 S9-02）。
func TestRateLimiterGuardianReads(t *testing.T) {
	l := NewRateLimiter(nil)
	h := l.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	do := func(method, path, ip string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		req.RemoteAddr = net.JoinHostPort(ip, "1234")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	const token = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	paths := []string{"/v1/guardian/" + token, "/v1/guardian/" + token + "/contracts", "/v1/guardian/" + token + "/contracts/1/messages"}

	// T1: 閾値までは今までどおり通す（経路をまたいで数える）。
	for i := 0; i < guardianReadLimit; i++ {
		if rec := do(http.MethodGet, paths[i%len(paths)], "203.0.113.7"); rec.Code != http.StatusOK {
			t.Fatalf("read %d: %d", i, rec.Code)
		}
	}
	// T2: 超えると、ほかの制限と同じ 429 rate_limited を返す。
	rec := do(http.MethodGet, paths[0], "203.0.113.7")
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
	if rec := do(http.MethodHead, paths[0], "203.0.113.7"); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("head over limit: %d", rec.Code)
	}
	// T3: 別の IP は巻き込まれない。IPv6 は /64 でまとめて数える。
	if rec := do(http.MethodGet, paths[0], "203.0.113.8"); rec.Code != http.StatusOK {
		t.Fatalf("other ip: %d", rec.Code)
	}
	for i := 0; i < guardianReadLimit; i++ {
		do(http.MethodGet, paths[0], "2001:db8::1")
	}
	if rec := do(http.MethodGet, paths[0], "2001:db8::2"); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("same /64: %d", rec.Code)
	}
	// ほかの公開 GET と保護者の書き込みの数え方は変えない。
	for _, p := range []string{"/v1/coaches", "/health", "/v1/coaching/featured-coaches"} {
		if rec := do(http.MethodGet, p, "203.0.113.7"); rec.Code != http.StatusOK {
			t.Fatalf("other get %s: %d", p, rec.Code)
		}
	}
	if rec := do(http.MethodPost, paths[0]+"/consent", "203.0.113.7"); rec.Code != http.StatusOK {
		t.Fatalf("guardian write: %d", rec.Code)
	}
	if len(l.writes["203.0.113.7"]) != 1 {
		t.Fatalf("writes %v", l.writes)
	}

	// 1分たてば、また受ける。
	l.mu.Lock()
	for i := range l.guardianReads["203.0.113.7"] {
		l.guardianReads["203.0.113.7"][i] = l.guardianReads["203.0.113.7"][i].Add(-time.Minute)
	}
	l.mu.Unlock()
	if rec := do(http.MethodGet, paths[0], "203.0.113.7"); rec.Code != http.StatusOK {
		t.Fatalf("after window: %d", rec.Code)
	}
}

func TestRateLimiterSweepDropsIdleGuardianReads(t *testing.T) {
	l := NewRateLimiter(nil)
	now := time.Now()
	l.guardianReads["198.51.100.1"] = []time.Time{now.Add(-2 * time.Minute)}
	l.guardianReads["198.51.100.2"] = []time.Time{now.Add(-10 * time.Second)}
	l.sweep(now)
	if _, ok := l.guardianReads["198.51.100.1"]; ok || len(l.guardianReads["198.51.100.2"]) != 1 {
		t.Fatalf("guardian reads %v", l.guardianReads)
	}
}

func TestRateLimiterPublicReads(t *testing.T) {
	h := NewRateLimiter(nil).Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	check := func(method, path, ip string, want int) {
		t.Helper()
		r := httptest.NewRequest(method, path, nil)
		r.RemoteAddr = ip + ":1111"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s got %d want %d", method, path, w.Code, want)
		}
	}
	for _, tc := range []struct {
		path  string
		limit int
	}{{"/v1/posts?q=test", 120}, {"/v1/posts", 600}, {"/health", 60}} {
		for i := 0; i < tc.limit; i++ {
			check([]string{"HEAD", "GET"}[i%2], tc.path, "203.0.113.1", 200)
		}
		check("GET", tc.path, "203.0.113.1", 429)
		check("GET", tc.path, "203.0.113.2", 200)
	}
	for _, path := range []string{"posts?keyword=x", "coaches", "coaches/support-plan", "coaches/id", "coaches/id/availability", "coaches/id/support-consult", "coaching/plans/id", "coaching/featured-coaches", "posts/id/comments", "posts/id/meet-resources", "products/id/reviews", "injury/groups/x/public", "competitions"} {
		check("GET", "/v1/"+path, "203.0.113.1", 429)
	}
	for _, path := range []string{"me", "coaching/contracts/id/messages", "injury/groups/x/posts"} {
		check("GET", "/v1/"+path, "203.0.113.1", 200)
	}
}
