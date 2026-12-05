package httpx_test

// 本体 #1233：コーチ画面の件数を履歴ページへ移すための completed_count と、
// 受付スイッチ（on_duty）1つでスタンダード／プレミアムの両方が止まる・始まることの固定。

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"

	webpush "github.com/SherClockHolmes/webpush-go"
	"github.com/google/uuid"

	"github.com/hinata/track-talk/apps/api/internal/config"
)

// A1：scope=completed の応答だけに completed_count が入り、値は CountCoachReturnedReviews
// （/v1/coach/me の completed_review_count と同じ定義）。一覧が100件で打ち切られても件数は打ち切らない。
func TestCoachRequestsCompletedCount1233(t *testing.T) {
	h := setup(t)
	admin := adminToken(t, h)
	coachID, coach := approvedReviewCoach(t, h, admin)
	// 返却済み101件（一覧は100件で切れる）。
	actionSeed(t, `INSERT INTO review_requests (id, requester_id, tier, event, focus, question, status, due_at, coach_id, returned_at)
		SELECT gen_random_uuid(), gen_random_uuid(), 'coach', '100m', ARRAY['start'], 'スタートを見てください', 'returned', now(), $1,
			now() - make_interval(mins => g)
		FROM generate_series(1, 101) AS g`, coachID)
	// 返却後の追加質問中（returned_at あり）は数え、対応中・補足待ち（returned_at なし）は数えない。
	seedHistoryReview(t, coachID, "clarifying", "2 hours")
	seedHistoryReview(t, coachID, "in_review", "")
	seedHistoryReview(t, coachID, "needs_info", "")
	// 別のコーチの返却済みは数えない。
	otherID, _ := approvedReviewCoach(t, h, admin)
	seedHistoryReview(t, otherID, "returned", "1 hour")

	comp := coachRequestsRawPath(t, h, coach, "/v1/coach/requests?scope=completed")
	raw, ok := comp["completed_count"]
	if !ok {
		t.Fatalf("A1 completed_count がない: %v", comp)
	}
	var count int
	if err := json.Unmarshal(raw, &count); err != nil {
		t.Fatalf("A1 completed_count が整数でない: %s", raw)
	}
	var rows []json.RawMessage
	if err := json.Unmarshal(comp["completed"], &rows); err != nil {
		t.Fatal(err)
	}
	if count != 102 || len(rows) != 100 {
		t.Fatalf("A1 completed_count=%d rows=%d, want 102 and 100", count, len(rows))
	}
	if me := completedReviewCount(t, coachMeRaw(t, h, coach)); me != count {
		t.Fatalf("A1 completed_review_count=%d, completed_count=%d", me, count)
	}
	// scope なし・reviewing・未知の値には足さない（ダッシュボードは件数を使わない）。
	for _, path := range []string{"/v1/coach/requests", "/v1/coach/requests?scope=reviewing", "/v1/coach/requests?scope=unknown"} {
		if _, ok := coachRequestsRawPath(t, h, coach, path)["completed_count"]; ok {
			t.Fatalf("A1 %s に completed_count がある", path)
		}
	}
	// 返却済みが無いコーチは 0（キーはある）。
	_, fresh := approvedReviewCoach(t, h, admin)
	if got := string(coachRequestsRawPath(t, h, fresh, "/v1/coach/requests?scope=completed")["completed_count"]); got != "0" {
		t.Fatalf("A1 fresh completed_count = %q", got)
	}
}

// A2（C2）：受付スイッチは1つで両プラン共通。受付停止中のコーチにはスタンダードもプレミアムも新規申込が作れず、
// 受付中＋プレミアム価格ありならプレミアムもスタンダードも作れる。
func TestCoachDutySwitchCoversBothPlans1233(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	coach, tc := onDutyCoach(t, h, admin)
	setPremiumPrice(t, coach, 8000)
	_, tu := demoRequester(t, h, admin)

	setDuty := func(on bool) {
		t.Helper()
		if rec := doJSON(t, h, http.MethodPatch, "/v1/coach/me", tc, map[string]any{"on_duty": on}); rec.Code != http.StatusOK {
			t.Fatalf("on_duty=%v %d %s", on, rec.Code, rec.Body.String())
		}
	}
	standard := func() map[string]any {
		body := reviewBodyFor(t, h, tu)
		body["method"] = "card"
		body["requested_coach_id"] = coach
		return body
	}
	countRequests := func() int {
		var n int
		queryRowArgs(t, `SELECT count(*) FROM review_requests WHERE requested_coach_id = $1`, []any{coach}, &n)
		return n
	}

	// 受付停止：両プランとも 422（requested_coach_id）で、依頼は作られない。
	setDuty(false)
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tu, standard()); rec.Code != 422 || !strings.Contains(rec.Body.String(), `"requested_coach_id"`) {
		t.Fatalf("off-duty standard %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tu, premiumBody(t, h, tu, coach, g("race", 1))); rec.Code != 422 || !strings.Contains(rec.Body.String(), `"requested_coach_id"`) {
		t.Fatalf("off-duty premium %d %s", rec.Code, rec.Body.String())
	}
	// 指名候補にも両プランとも出ない。
	for _, path := range []string{"/v1/coaching/nominees?event=100m", "/v1/coaching/nominees?event=100m&plan=premium"} {
		if rec := doJSON(t, h, http.MethodGet, path, tu, nil); strings.Contains(rec.Body.String(), coach.String()) {
			t.Fatalf("off-duty nominee %s %s", path, rec.Body.String())
		}
	}
	if n := countRequests(); n != 0 {
		t.Fatalf("off-duty created %d", n)
	}

	// 同じスイッチを入れ直すと、プレミアムもスタンダードも作れる。
	setDuty(true)
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tu, premiumBody(t, h, tu, coach, g("race", 1))); rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), `"plan":"premium"`) {
		t.Fatalf("on-duty premium %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tu, standard()); rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), `"plan":"standard"`) {
		t.Fatalf("on-duty standard %d %s", rec.Code, rec.Body.String())
	}
	if n := countRequests(); n != 2 {
		t.Fatalf("on-duty created %d", n)
	}
}

// A3（C3）：受付 ON 時のプッシュ2通（接続テスト・受付開始）はプラン中立の文面。
func TestCoachDutyPushWordingPlanNeutral1233(t *testing.T) {
	captures := newCapturePushes(t)
	priv, pub, err := webpush.GenerateVAPIDKeys()
	if err != nil {
		t.Fatal(err)
	}
	h := setupConfig(t, func(cfg *config.Config) {
		cfg.VAPIDPublicKey = pub
		cfg.VAPIDPrivateKey = priv
		cfg.VAPIDSubject = "mailto:test@example.com"
		cfg.PushHTTP = captures.server.Client()
	})
	admin := adminToken(t, h)
	id, tc := approvedReviewCoach(t, h, admin)
	subPriv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	authSecret := make([]byte, 16)
	if _, err := rand.Read(authSecret); err != nil {
		t.Fatal(err)
	}
	path := "/duty-" + uuid.NewString()
	execSQLArgs(t, `INSERT INTO push_subscriptions (id, profile_id, endpoint, p256dh, auth) VALUES ($1, $2, $3, $4, $5)`,
		uuid.New(), id, captures.server.URL+path,
		base64.RawURLEncoding.EncodeToString(subPriv.PublicKey().Bytes()), base64.RawURLEncoding.EncodeToString(authSecret))
	if rec := doJSON(t, h, http.MethodPatch, "/v1/coach/me", tc, map[string]any{"on_duty": true}); rec.Code != http.StatusOK {
		t.Fatalf("on duty %d %s", rec.Code, rec.Body.String())
	}
	got := captures.get(path)
	if len(got) != 2 {
		t.Fatalf("pushes %d", len(got))
	}
	test := decryptPush(t, got[0], subPriv, authSecret)
	start := decryptPush(t, got[1], subPriv, authSecret)
	if test["title"] != "依頼の通知テスト" || test["body"] != "依頼の受付を始める前の接続テストです" {
		t.Fatalf("test push %+v", test)
	}
	if start["title"] != "依頼の受付を始めました" || start["body"] != "依頼が届くと、この端末に通知します" {
		t.Fatalf("start push %+v", start)
	}
	// 旧文（スタンダードだけを名指しする2文）は review.go に残っていない。
	src, err := os.ReadFile("review.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, old := range []string{"スタンダードの通知テスト", "スタンダードの依頼が届くと"} {
		if strings.Contains(string(src), old) {
			t.Fatalf("review.go に旧文 %q が残っている", old)
		}
	}
}
