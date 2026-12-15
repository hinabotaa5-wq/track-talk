package httpx_test

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
)

// 返却後に任意で書ける感想（本体 #911、#1883 で新規分は即時・非匿名化）。
// #1883 以前に送られた匿名分は、表示開始まで隠してから本文だけを見せる。

func feedbackCount(t *testing.T, requestID string) int {
	t.Helper()
	return scalar(t, `SELECT count(*) FROM review_feedbacks WHERE request_id = $1`, requestID)
}

func feedbackNoticeCount(t *testing.T, coachID uuid.UUID) int {
	t.Helper()
	return scalar(t, `SELECT count(*) FROM notifications WHERE recipient_id = $1 AND kind = 'message' AND title = '選手からの感想が届きました'`, coachID)
}

func feedbackSubmitted(t *testing.T, h http.Handler, tu, id string) bool {
	t.Helper()
	rec := doJSON(t, h, http.MethodGet, "/v1/coaching/requests/"+id, tu, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("detail %d %s", rec.Code, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	v, ok := out["feedback_submitted"].(bool)
	if !ok {
		t.Fatalf("feedback_submitted missing %s", rec.Body.String())
	}
	return v
}

// coachFeedbacks は、コーチ側一覧の各要素をそのまま（キーごと）返す。
func coachFeedbacks(t *testing.T, h http.Handler, tc string) ([]map[string]any, string) {
	t.Helper()
	rec := doJSON(t, h, http.MethodGet, "/v1/coach/feedback", tc, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("coach feedback %d %s", rec.Code, rec.Body.String())
	}
	var out map[string][]map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out["feedbacks"], rec.Body.String()
}

func TestReviewFeedback(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setupConfig(t, func(cfg *config.Config) { cfg.CoachingTickSecret = "tick-secret" })
	tadmin := adminToken(t, h)
	coachID, tc := onDutyCoach(t, h, tadmin)
	otherCoachID, tother := onDutyCoach(t, h, tadmin)
	requesterID, tu := demoRequester(t, h, tadmin)
	id := acceptedReview(t, h, tadmin, tc, tu)
	url := "/v1/coaching/requests/" + id + "/feedback"
	const text = "フォームの癖が分かりやすく、ドリルもすぐ試せました"

	// A2: 返却前（添削中）は送れない。
	if rec := doJSON(t, h, http.MethodPost, url, tu, map[string]any{"body": text}); rec.Code != http.StatusConflict {
		t.Fatalf("in_review %d %s", rec.Code, rec.Body.String())
	}
	if n := feedbackCount(t, id); n != 0 {
		t.Fatalf("saved before return: %d", n)
	}

	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", tc, responseBody()); rec.Code != http.StatusOK {
		t.Fatalf("response %d %s", rec.Code, rec.Body.String())
	}

	// A9: 送る前は false。
	if feedbackSubmitted(t, h, tu, id) {
		t.Fatal("feedback_submitted before submit")
	}

	// A3: 他人の依頼には送れない（404）。未認証では送れない。
	_, tstranger := demoRequester(t, h, tadmin)
	if rec := doJSON(t, h, http.MethodPost, url, tstranger, map[string]any{"body": text}); rec.Code != http.StatusNotFound {
		t.Fatalf("stranger %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, url, tc, map[string]any{"body": text}); rec.Code != http.StatusNotFound {
		t.Fatalf("coach as requester %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, url, "", map[string]any{"body": text}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated %d %s", rec.Code, rec.Body.String())
	}

	// A5: 空・空白だけ・501文字は 400（FieldError の形）。
	for _, bad := range []any{map[string]any{}, map[string]any{"body": ""}, map[string]any{"body": " \n\t　"}, map[string]any{"body": strings.Repeat("あ", 501)}} {
		rec := doJSON(t, h, http.MethodPost, url, tu, bad)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"validation_error"`) || !strings.Contains(rec.Body.String(), `"body"`) {
			t.Fatalf("bad body %v: %d %s", bad, rec.Code, rec.Body.String())
		}
	}
	// コーチをリクエストで指定させない（知らないフィールドは弾く）。
	if rec := doJSON(t, h, http.MethodPost, url, tu, map[string]any{"body": text, "coach_id": otherCoachID}); rec.Code != http.StatusBadRequest {
		t.Fatalf("coach_id in body %d %s", rec.Code, rec.Body.String())
	}
	if n := feedbackCount(t, id); n != 0 {
		t.Fatalf("saved invalid: %d", n)
	}

	// 本体 #1483 T1: URL・@ID・メール・電話番号を含む感想は、ほかの欄と同じ 422 と文言で止まり、保存されない。
	for _, bad := range []string{
		"ありがとうございました https://example.com",
		"続きは @trackcoach_01 まで",
		"連絡は coach@example.com へ",
		"090-1234-5678 に電話ください",
		"ありがとうございました。www.example.jp も見ます",
	} {
		rec := doJSON(t, h, http.MethodPost, url, tu, map[string]any{"body": bad})
		if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"validation_error"`) || !strings.Contains(rec.Body.String(), "連絡先らしきものは書けません") || !strings.Contains(rec.Body.String(), `"body"`) {
			t.Fatalf("contact body %q: %d %s", bad, rec.Code, rec.Body.String())
		}
	}
	if n := feedbackCount(t, id); n != 0 {
		t.Fatalf("saved contact feedback: %d", n)
	}

	// A1: 返却済みの自分の依頼に送れて、表示開始は送信直後。担当コーチはサーバ側で決まる。
	before := time.Now()
	rec := doJSON(t, h, http.MethodPost, url, tu, map[string]any{"body": "  " + text + "  "})
	if rec.Code != http.StatusCreated {
		t.Fatalf("submit %d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		Submitted bool      `json:"feedback_submitted"`
		VisibleAt time.Time `json:"visible_at"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || !created.Submitted {
		t.Fatalf("submit body %s", rec.Body.String())
	}
	if d := created.VisibleAt.Sub(before); d < -time.Minute || d > time.Minute {
		t.Fatalf("visible_at %v (diff %v)", created.VisibleAt, d)
	}
	if n := scalar(t, `SELECT count(*) FROM review_feedbacks WHERE request_id = $1 AND coach_id = $2 AND body = $3 AND anonymous = false AND visible_at <= now() AND notified_at IS NOT NULL`, id, coachID, text); n != 1 {
		t.Fatalf("stored row mismatch %d", n)
	}

	// A9: 送った後は true。
	if !feedbackSubmitted(t, h, tu, id) {
		t.Fatal("feedback_submitted after submit")
	}

	// 送信直後に担当コーチへ1回だけ知らせる。tick で二重に知らせない。
	if n := feedbackNoticeCount(t, coachID); n != 1 {
		t.Fatalf("immediate notice count %d", n)
	}
	var noticeBody, noticeURL string
	queryRowArgs(t, `SELECT body, url FROM notifications WHERE recipient_id = $1 AND title = '選手からの感想が届きました'`, []any{coachID}, &noticeBody, &noticeURL)
	if noticeBody != "添削への感想が届いています。" || noticeURL != "/coach/feedback" {
		t.Fatalf("immediate notice %q %q", noticeBody, noticeURL)
	}
	if rec := tick(t, h, "tick-secret"); !strings.Contains(rec.Body.String(), `"feedback_notified":0`) {
		t.Fatalf("tick after immediate notice %s", rec.Body.String())
	}
	if n := feedbackNoticeCount(t, coachID); n != 1 {
		t.Fatalf("notice count after tick %d", n)
	}
	if n := feedbackNoticeCount(t, otherCoachID); n != 0 {
		t.Fatalf("other coach notified %d", n)
	}

	// A4: 2回目は 409 で、二重に保存されない。
	if rec := doJSON(t, h, http.MethodPost, url, tu, map[string]any{"body": "もう一度"}); rec.Code != http.StatusConflict {
		t.Fatalf("second %d %s", rec.Code, rec.Body.String())
	}
	if n := feedbackCount(t, id); n != 1 {
		t.Fatalf("double saved: %d", n)
	}

	// A6・A7: 非匿名分は送信直後から担当コーチの一覧に、依頼ID・種目・送信日付きで出る。
	items, raw := coachFeedbacks(t, h, tc)
	if len(items) != 1 || items[0]["body"] != text || items[0]["anonymous"] != false ||
		items[0]["request_id"] != id || items[0]["event"] != "100m" || items[0]["created_at"] == nil || items[0]["created_at"] == "" {
		t.Fatalf("coach list %s", raw)
	}
	keys := make([]string, 0, len(items[0]))
	for k := range items[0] {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if strings.Join(keys, ",") != "anonymous,body,created_at,event,id,request_id" {
		t.Fatalf("coach item keys %v (%s)", keys, raw)
	}
	for _, leak := range []string{requesterID.String(), coachID.String(), "requester", "coach_id", "visible_at", "notified_at", "video", "nickname"} {
		if strings.Contains(raw, leak) {
			t.Fatalf("coach list leaks %q: %s", leak, raw)
		}
	}
	// 他のコーチ宛ての感想は含まれない。
	if items, raw := coachFeedbacks(t, h, tother); len(items) != 0 {
		t.Fatalf("other coach sees %s", raw)
	}
	// コーチでない人は一覧を読めない。
	if rec := doJSON(t, h, http.MethodGet, "/v1/coach/feedback", tu, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("non coach list %d", rec.Code)
	}
	if rec := doJSON(t, h, http.MethodGet, "/v1/coach/feedback", "", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated list %d", rec.Code)
	}
	// 依頼の詳細（コーチ向け）にも感想の有無を出さない。
	if body := doJSON(t, h, http.MethodGet, "/v1/coach/requests/"+id, tc, nil).Body.String(); strings.Contains(body, "feedback") || strings.Contains(body, text) {
		t.Fatalf("coach request detail leaks feedback %s", body)
	}

	// #1883 以前の匿名分は、表示開始を過ぎるまで一覧に出ず、tick でも通知しない。
	legacyUUID := uuid.New()
	legacyID := legacyUUID.String()
	execSQLArgs(t, `INSERT INTO review_requests (id, requester_id, tier, event, focus, video_public_id, status, due_at, coach_id)
		SELECT $1::uuid, requester_id, tier, event, focus, video_public_id || $1::text, 'returned', due_at, coach_id FROM review_requests WHERE id = $2`, legacyUUID, id)
	execSQLArgs(t, `INSERT INTO review_responses (request_id, coach_id, good_point, fix_points, drill)
		SELECT $1, coach_id, good_point, fix_points, drill FROM review_responses WHERE request_id = $2`, legacyUUID, id)
	const legacyText = "以前の匿名の感想です"
	execSQLArgs(t, `INSERT INTO review_feedbacks (id, request_id, coach_id, body, created_at, visible_at, anonymous, notified_at)
		VALUES ($1, $2, $3, $4, now() - interval '6 days 23 hours', now() + interval '1 hour', true, NULL)`,
		uuid.New(), legacyID, coachID, legacyText)
	if items, raw := coachFeedbacks(t, h, tc); len(items) != 1 || strings.Contains(raw, legacyText) {
		t.Fatalf("anonymous visible before visible_at: %s", raw)
	}
	if rec := tick(t, h, "tick-secret"); !strings.Contains(rec.Body.String(), `"feedback_notified":0`) {
		t.Fatalf("tick before anonymous visible %s", rec.Body.String())
	}
	if n := feedbackNoticeCount(t, coachID); n != 1 {
		t.Fatalf("anonymous notified before visible: %d", n)
	}

	// 表示開始を過ぎると、tick で1回だけ固定文で通知し、notified_at が立つ。
	execSQLArgs(t, `UPDATE review_feedbacks SET created_at = now() - interval '7 days 1 minute', visible_at = now() - interval '1 minute' WHERE request_id = $1`, legacyID)
	if rec := tick(t, h, "tick-secret"); !strings.Contains(rec.Body.String(), `"feedback_notified":1`) {
		t.Fatalf("tick anonymous visible %s", rec.Body.String())
	}
	if n := scalar(t, `SELECT count(*) FROM review_feedbacks WHERE request_id = $1 AND notified_at IS NOT NULL`, legacyID); n != 1 {
		t.Fatalf("anonymous notified_at not set")
	}
	if n := feedbackNoticeCount(t, coachID); n != 2 {
		t.Fatalf("notice count %d", n)
	}
	if rec := tick(t, h, "tick-secret"); !strings.Contains(rec.Body.String(), `"feedback_notified":0`) {
		t.Fatalf("tick again %s", rec.Body.String())
	}
	if n := feedbackNoticeCount(t, coachID); n != 2 {
		t.Fatalf("notice count after second tick %d", n)
	}
	if n := feedbackNoticeCount(t, otherCoachID); n != 0 {
		t.Fatalf("other coach notified %d", n)
	}
	// 匿名分の通知は本文・依頼・選手に触れない固定文で、即時分の文面とは別に1件だけある。
	if n := scalar(t, `SELECT count(*) FROM notifications WHERE recipient_id = $1 AND title = '選手からの感想が届きました' AND body = '新しい感想が届いています。' AND url = '/coach/feedback'`, coachID); n != 1 {
		t.Fatalf("anonymous notice mismatch %d", n)
	}
	if body := doJSON(t, h, http.MethodGet, "/v1/me/notifications", tc, nil).Body.String(); strings.Contains(body, text) || strings.Contains(body, legacyText) || strings.Contains(body, requesterID.String()) {
		// 返却の通知など、ほかの知らせに依頼IDが入るのは既存の仕様なので、ここでは本文と選手IDだけを見る。
		t.Fatalf("notice leaks %s", body)
	}

	// 匿名分は表示開始後も本文と anonymous だけ（依頼ID・種目・送信日は出さない）。
	items, raw = coachFeedbacks(t, h, tc)
	if len(items) != 2 {
		t.Fatalf("coach list with anonymous %s", raw)
	}
	var anonymousItem map[string]any
	for _, it := range items {
		if it["body"] == legacyText {
			anonymousItem = it
		}
	}
	if anonymousItem == nil || anonymousItem["anonymous"] != true {
		t.Fatalf("anonymous item missing %s", raw)
	}
	keys = keys[:0]
	for k := range anonymousItem {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if strings.Join(keys, ",") != "anonymous,body,id" {
		t.Fatalf("anonymous item keys %v (%s)", keys, raw)
	}
	anonymousRaw, err := json.Marshal(anonymousItem)
	if err != nil {
		t.Fatal(err)
	}
	for _, leak := range []string{legacyID, requesterID.String(), coachID.String(), "request_id", "requester", "coach_id", "created_at", "visible_at", "notified_at", "event", "video", "nickname", "date"} {
		if strings.Contains(string(anonymousRaw), leak) {
			t.Fatalf("anonymous item leaks %q: %s", leak, anonymousRaw)
		}
	}
	// 他のコーチには匿名分も含まれない。
	if items, raw := coachFeedbacks(t, h, tother); len(items) != 0 {
		t.Fatalf("other coach sees %s", raw)
	}

	// A2・A5: clarifying でも送れる。500文字ちょうどは成功する。
	execSQLArgs(t, `DELETE FROM review_feedbacks WHERE request_id = $1`, id)
	execSQLArgs(t, `UPDATE review_requests SET status = 'clarifying' WHERE id = $1`, id)
	if rec := doJSON(t, h, http.MethodPost, url, tu, map[string]any{"body": strings.Repeat("あ", 500)}); rec.Code != http.StatusCreated {
		t.Fatalf("clarifying 500 %d %s", rec.Code, rec.Body.String())
	}
	if n := scalar(t, `SELECT count(*) FROM review_feedbacks WHERE request_id = $1 AND anonymous = false AND visible_at <= now() AND notified_at IS NOT NULL`, id); n != 1 {
		t.Fatalf("clarifying saved %d", n)
	}
	// A2: returned／clarifying 以外の状態では 409 で保存されない。
	execSQLArgs(t, `DELETE FROM review_feedbacks WHERE request_id = $1`, id)
	for _, status := range []string{"queued", "offered", "in_review", "expired"} {
		execSQLArgs(t, `UPDATE review_requests SET status = $2 WHERE id = $1`, id, status)
		if rec := doJSON(t, h, http.MethodPost, url, tu, map[string]any{"body": text}); rec.Code != http.StatusConflict {
			t.Fatalf("status %s: %d %s", status, rec.Code, rec.Body.String())
		}
		if n := feedbackCount(t, id); n != 0 {
			t.Fatalf("status %s saved %d", status, n)
		}
	}
}
