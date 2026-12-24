package httpx_test

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

// 表示停止（health hold）は、依頼に紐づく追加質問の表示・操作にも及ぶ（全面監査 12/24 A-2）。
// 解除すると元どおり見え、操作できる。
func TestHealthHoldCoversReviewConsultations(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	owner, coach, root := answeredReviewRoom(t, h)
	path := "/v1/coaching/requests/" + root + "/consultations"
	m := marker()
	c := consultationDraft(t, h, owner, path, uuid.NewString(), m)
	consultationAction(t, h, owner, c.ID, "submit", nil)
	if code := payConsultation(t, h, c.ID, 500); code != 200 {
		t.Fatalf("pay %d", code)
	}
	if !strings.Contains(roomBody(t, h, coach, path), m) {
		t.Fatal("coach cannot see paid consultation before hold")
	}

	holdAction(t, h, admin, root, "hold", 200)
	for _, tok := range []string{owner, coach} {
		body := roomBody(t, h, tok, path)
		if strings.Contains(body, m) || strings.Contains(body, c.ID) || !strings.Contains(body, `"health_hold":true`) || !strings.Contains(body, `"can_purchase":false`) {
			t.Fatalf("consultation visible during hold: %s", body)
		}
	}
	if r := doJSON(t, h, "POST", "/v1/coaching/consultations/"+c.ID+"/accept", coach, nil); r.Code != 409 {
		t.Fatalf("accept during hold %d %s", r.Code, r.Body.String())
	}
	if r := doJSON(t, h, "POST", path, owner, map[string]any{"request_key": uuid.NewString(), "body": "停止中の下書き"}); r.Code != 409 {
		t.Fatalf("draft during hold %d %s", r.Code, r.Body.String())
	}
	var status string
	queryRowArgs(t, `SELECT status FROM coaching_consultations WHERE id=$1`, []any{c.ID}, &status)
	if status != "offered" {
		t.Fatalf("status changed during hold: %s", status)
	}

	holdAction(t, h, admin, root, "release", 200)
	if !strings.Contains(roomBody(t, h, owner, path), m) || !strings.Contains(roomBody(t, h, coach, path), m) {
		t.Fatal("consultation not restored after release")
	}
	consultationAction(t, h, coach, c.ID, "accept", nil)
}

// 表示停止中は「役に立ちましたか」を聞かず、★・役立ち度の回答も受け付けない。解除後に聞く（全面監査 12/24 H-1）。
func TestHealthHoldBlocksHelpfulAndRating(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	owner, _, root := answeredReviewRoom(t, h)
	execSQLArgs(t, `UPDATE review_requests SET returned_at = now() - interval '8 days' WHERE id = $1`, root)

	holdAction(t, h, admin, root, "hold", 200)
	if rec := tick(t, h, "tick-secret"); !strings.Contains(rec.Body.String(), `"helpful_ask":0`) {
		t.Fatalf("helpful asked during hold: %s", rec.Body.String())
	}
	if r := doJSON(t, h, "POST", "/v1/coaching/requests/"+root+"/helpful", owner, map[string]any{"helpful": "yes"}); r.Code != 409 {
		t.Fatalf("helpful during hold %d %s", r.Code, r.Body.String())
	}
	if r := doJSON(t, h, "POST", "/v1/coaching/requests/"+root+"/rating", owner, map[string]any{"stars": 5}); r.Code != 409 {
		t.Fatalf("rating during hold %d %s", r.Code, r.Body.String())
	}
	var saved int
	queryRowArgs(t, `SELECT (SELECT count(*) FROM review_ratings WHERE request_id=$1)+(SELECT count(*) FROM review_responses WHERE request_id=$1 AND helpful_asked_at IS NOT NULL)`, []any{root}, &saved)
	if saved != 0 {
		t.Fatal("rating or helpful saved during hold")
	}

	holdAction(t, h, admin, root, "release", 200)
	if rec := tick(t, h, "tick-secret"); !strings.Contains(rec.Body.String(), `"helpful_ask":1`) {
		t.Fatalf("helpful not asked after release: %s", rec.Body.String())
	}
	if r := doJSON(t, h, "POST", "/v1/coaching/requests/"+root+"/helpful", owner, map[string]any{"helpful": "yes"}); r.Code != 200 {
		t.Fatalf("helpful after release %d %s", r.Code, r.Body.String())
	}
	if r := doJSON(t, h, "POST", "/v1/coaching/requests/"+root+"/rating", owner, map[string]any{"stars": 5}); r.Code != 200 {
		t.Fatalf("rating after release %d %s", r.Code, r.Body.String())
	}
}
