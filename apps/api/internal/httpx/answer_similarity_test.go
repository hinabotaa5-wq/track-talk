package httpx_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// #2185：同じコーチがほぼ同じ回答を続けて返すと、運営者の確認用に記録される。
// 記録されても返却・確定は従来どおり。別の内容の回答は記録されない。
func TestAnswerSimilarityRecordedForNearDuplicate(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupCoachChoice(t)
	admin := adminToken(t, h)
	coach, tc := onDutyCoach(t, h, admin)
	returnWith := func(body map[string]any) string {
		t.Helper()
		_, tu := demoRequester(t, h, admin)
		id := chosenReview(t, h, tu, coach.String(), "card")
		payChosenReview(t, h, id, "card")
		if rec := doJSON(t, h, http.MethodPost, "/v1/coach/requests/"+id+"/start", tc, nil); rec.Code != http.StatusOK {
			t.Fatalf("start %d %s", rec.Code, rec.Body.String())
		}
		if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", tc, body); rec.Code != http.StatusOK {
			t.Fatalf("response %d %s", rec.Code, rec.Body.String())
		}
		if got := reviewStatus(t, h, tu, id); got != "returned" {
			t.Fatalf("status %s", got)
		}
		return id
	}
	paragraph := func(s string) string { return strings.Repeat(s, 4) }
	first := map[string]any{
		"good_point": paragraph("スタートの一歩目で上体が早く起きています。"),
		"fix_points": []string{paragraph("腕を大きく後ろに引いて、前傾を三歩目まで保ちましょう。")},
		"drill":      paragraph("壁押しドリルを十秒三セット行い、前傾の角度を体で覚えましょう。"),
		"hitokoto":   paragraph("次は一歩目の接地の位置だけを意識してみましょう。"),
	}
	different := map[string]any{
		"good_point": paragraph("ハードル間の三歩のリズムが一定で安定しています。"),
		"fix_points": []string{paragraph("抜き脚の膝を高く保ち、着地を体の真下にそろえましょう。")},
		"drill":      paragraph("ミニハードルを五台並べ、抜き脚だけを通す練習を二セット行いましょう。"),
		"hitokoto":   paragraph("踏み切りの位置を半足ぶん手前にしてみましょう。"),
	}
	a := returnWith(first)
	b := returnWith(first) // 使い回し
	c := returnWith(different)

	var n int
	queryRowArgs(t, `SELECT count(*) FROM review_response_similarities`, nil, &n)
	if n != 1 {
		t.Fatalf("similarity rows = %d", n)
	}
	var similar string
	var score float32
	queryRowArgs(t, `SELECT similar_request_id::text, score FROM review_response_similarities WHERE request_id=$1`, []any{b}, &similar, &score)
	if similar != a || score < 0.99 {
		t.Fatalf("similar=%s score=%v want %s", similar, score, a)
	}
	queryRowArgs(t, `SELECT count(*) FROM review_response_similarities WHERE request_id=$1`, []any{c}, &n)
	if n != 0 {
		t.Fatal("different answer recorded")
	}
	// 記録された回答の支払いも、ほかと同じく確定する（返却・確定は止めない）。
	var captured int
	queryRowArgs(t, `SELECT count(*) FROM review_payments WHERE request_id = ANY($1::uuid[]) AND status='captured'`, []any{[]string{a, b, c}}, &captured)
	if captured != 3 {
		t.Fatalf("captured payments = %d", captured)
	}

	if rec := doJSON(t, h, http.MethodGet, "/v1/admin/coaching/answer-similarities", tc, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("non-admin %d", rec.Code)
	}
	rec := doJSON(t, h, http.MethodGet, "/v1/admin/coaching/answer-similarities", admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Similarities []struct {
			RequestID        string  `json:"request_id"`
			SimilarRequestID string  `json:"similar_request_id"`
			CoachID          string  `json:"coach_id"`
			Score            float32 `json:"score"`
		} `json:"similarities"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Similarities) != 1 || out.Similarities[0].RequestID != b || out.Similarities[0].SimilarRequestID != a || out.Similarities[0].CoachID != coach.String() {
		t.Fatalf("list %+v", out)
	}
	if strings.Contains(rec.Body.String(), "前傾") {
		t.Fatal("list must not contain answer text")
	}
}
