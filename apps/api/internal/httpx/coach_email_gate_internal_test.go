package httpx

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/auth"
)

func coachEmailGateTestToken(t *testing.T, id uuid.UUID, session string) (*auth.Verifier, string) {
	t.Helper()
	secret := os.Getenv("SUPABASE_JWT_SECRET")
	if secret == "" {
		secret = "test-jwt-secret-for-ci-only"
	}
	v, err := auth.NewVerifier(secret, "", "authenticated")
	if err != nil {
		t.Fatal(err)
	}
	tok, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"sub": id.String(), "aud": "authenticated", "exp": time.Now().Add(time.Hour).Unix(),
		"aal": "aal1", "session_id": session,
	}).SignedString([]byte(secret))
	if err != nil {
		t.Fatal(err)
	}
	return v, tok
}

// T23：対象かどうかを調べられないときは通さない（503、fail closed）。公開 GET ではログインしていない扱い。
func TestCoachEmailGateFailsClosed(t *testing.T) {
	v, tok := coachEmailGateTestToken(t, uuid.New(), "s1")
	gate := &CoachEmailGate{enabled: true, cache: map[coachEmailGateKey]time.Time{}, now: time.Now,
		state: func(context.Context, uuid.UUID, string) (bool, bool, error) {
			return false, false, errors.New("db down")
		}}
	reached := false
	h := requireAuth(v, nil, gate, auth.Admin{})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached = true }))
	req := httptest.NewRequest(http.MethodGet, "/v1/coach/me/plans", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if reached || rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"unavailable"`) {
		t.Fatalf("fail closed %d %s reached=%v", rec.Code, rec.Body.String(), reached)
	}

	var signedIn bool
	opt := optionalAuth(v, nil, gate)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, signedIn = userIdentity(r.Context())
	}))
	req = httptest.NewRequest(http.MethodGet, "/v1/posts", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	opt.ServeHTTP(httptest.NewRecorder(), req)
	if signedIn {
		t.Fatal("optional auth let an unchecked coach in")
	}
}

// 止めてよい結果（対象外・確認済み）だけを覚え、止める結果は覚えない。照合に通ったら、その場で確認済みとして扱う。
func TestCoachEmailGateCache(t *testing.T) {
	user := uuid.New()
	calls := 0
	target, verified := true, false
	gate := &CoachEmailGate{enabled: true, cache: map[coachEmailGateKey]time.Time{}, now: time.Now,
		state: func(context.Context, uuid.UUID, string) (bool, bool, error) { calls++; return target, verified, nil }}
	id := auth.Identity{UserID: user, SessionID: "s1"}
	for i := 0; i < 2; i++ {
		if pending, err := gate.Pending(context.Background(), id); err != nil || !pending {
			t.Fatalf("pending %v %v", pending, err)
		}
	}
	if calls != 2 {
		t.Fatalf("pending was cached: %d calls", calls)
	}
	gate.MarkVerified(user, "s1")
	if pending, _ := gate.Pending(context.Background(), id); pending || calls != 2 {
		t.Fatalf("mark verified pending=%v calls=%d", pending, calls)
	}
	// 別のセッションは別に調べる。
	if pending, _ := gate.Pending(context.Background(), auth.Identity{UserID: user, SessionID: "s2"}); !pending {
		t.Fatal("other session should be pending")
	}
	// session_id の無いトークンは、確認済みと返っても止める。
	verified = true
	if pending, _ := gate.Pending(context.Background(), auth.Identity{UserID: user}); !pending {
		t.Fatal("no session should be pending")
	}
	// フラグを立てていなければ、調べもしない。
	off := &CoachEmailGate{state: func(context.Context, uuid.UUID, string) (bool, bool, error) {
		t.Fatal("queried while off")
		return false, false, nil
	}}
	if pending, err := off.Pending(context.Background(), id); pending || err != nil {
		t.Fatalf("off %v %v", pending, err)
	}
}

func TestNormalizeCoachEmailCode(t *testing.T) {
	for in, want := range map[string]string{
		"123456":      "123456",
		" 123-456 ":   "123456",
		"１２３　４５６":     "123456",
		"\t12 34\n56": "123456",
		"12a456":      "12a456",
	} {
		if got := normalizeCoachEmailCode(in); got != want {
			t.Fatalf("%q => %q, want %q", in, got, want)
		}
	}
	for i := 0; i < 50; i++ {
		code, err := newCoachEmailCode()
		if err != nil || !coachEmailCodePattern.MatchString(code) {
			t.Fatalf("code %q %v", code, err)
		}
	}
}
