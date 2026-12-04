package httpx_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/hinata/track-talk/apps/api/internal/config"
)

// 返却後の無料の確認質問と補足（本体 #1181）。T1・T2・T4・T5 は review_response_test.go の TestReviewResponseFlow、
// ここでは T3（7日の窓・隠された返答）・T6（翻訳）・T7（プレミアム）を確かめる。

// returnedStandardReview は、返却済みのスタンダードの添削を1つ作る。
func returnedStandardReview(t *testing.T, h http.Handler) (tc, tu, id string) {
	t.Helper()
	tadmin := adminToken(t, h)
	_, tc = onDutyCoach(t, h, tadmin)
	_, tu = demoRequester(t, h, tadmin)
	id = acceptedReview(t, h, tadmin, tc, tu)
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", tc, responseBody()); rec.Code != http.StatusOK {
		t.Fatalf("response %d %s", rec.Code, rec.Body.String())
	}
	return
}

// T3：返却から7日を過ぎると、フォームの印は false になり、送っても受け付けない。
func TestReviewClarifyWindow(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setup(t)
	_, tu, id := returnedStandardReview(t, h)
	execSQLArgs(t, `UPDATE review_requests SET returned_at = now() - interval '7 days 1 minute' WHERE id = $1`, id)
	if !strings.Contains(doJSON(t, h, http.MethodGet, "/v1/coaching/requests/"+id, tu, nil).Body.String(), `"clarify_available":false`) {
		t.Fatal("clarify should not be available after 7 days")
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/clarify", tu, map[string]any{"body": "質問です"}); rec.Code != http.StatusConflict {
		t.Fatalf("clarify after window %d %s", rec.Code, rec.Body.String())
	}
	// 窓の中に戻せば送れる（期限の条件だけで止まっていたことの確認）。
	execSQLArgs(t, `UPDATE review_requests SET returned_at = now() - interval '6 days 23 hours' WHERE id = $1`, id)
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/clarify", tu, map[string]any{"body": "質問です"}); rec.Code != http.StatusOK {
		t.Fatalf("clarify within window %d %s", rec.Code, rec.Body.String())
	}
}

// 運営が隠した返答には質問できず、状態も変わらない。
func TestReviewClarifyHiddenResponse(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setup(t)
	_, tu, id := returnedStandardReview(t, h)
	execSQLArgs(t, `UPDATE review_responses SET hidden_at = now() WHERE request_id = $1`, id)
	if !strings.Contains(doJSON(t, h, http.MethodGet, "/v1/coaching/requests/"+id, tu, nil).Body.String(), `"clarify_available":false`) {
		t.Fatal("clarify should not be available on a hidden response")
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/clarify", tu, map[string]any{"body": "質問です"}); rec.Code != http.StatusConflict {
		t.Fatalf("clarify hidden %d %s", rec.Code, rec.Body.String())
	}
	if got := reviewStatus(t, h, tu, id); got != "returned" {
		t.Fatalf("status after rejected clarify %s", got)
	}
}

// 返却前（添削中）は質問できない。
func TestReviewClarifyBeforeReturn(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setup(t)
	tadmin := adminToken(t, h)
	_, tc := onDutyCoach(t, h, tadmin)
	_, tu := demoRequester(t, h, tadmin)
	id := acceptedReview(t, h, tadmin, tc, tu)
	if !strings.Contains(doJSON(t, h, http.MethodGet, "/v1/coaching/requests/"+id, tu, nil).Body.String(), `"clarify_available":false`) {
		t.Fatal("clarify should not be available before return")
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/clarify", tu, map[string]any{"body": "質問です"}); rec.Code != http.StatusConflict {
		t.Fatalf("clarify before return %d %s", rec.Code, rec.Body.String())
	}
}

// メッセージ機能が閉じているあいだは、フォームの印も false。
func TestReviewClarifyMessagingClosed(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setupConfig(t, func(c *config.Config) { c.CoachingMessaging = false })
	tadmin := adminToken(t, h)
	_, tc := onDutyCoach(t, h, tadmin)
	_, tu := demoRequester(t, h, tadmin)
	id := acceptedReview(t, h, tadmin, tc, tu)
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", tc, responseBody()); rec.Code != http.StatusOK {
		t.Fatalf("response %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(doJSON(t, h, http.MethodGet, "/v1/coaching/requests/"+id, tu, nil).Body.String(), `"clarify_available":false`) {
		t.Fatal("clarify should not be available while messaging is closed")
	}
}

// T6：海外コーチの依頼では、質問は英訳、補足は和訳を作り、双方の詳細に出す。国内コーチでは作らない。
func TestCoachingTranslationReviewClarify(t *testing.T) {
	fakeCoachingCloudinary(t)
	ai := &fakeTranslator{}
	h := setupTranslationStripe(t, ai, nil)
	owner, coach, _, id := translationReview(t, h, "en")
	if r := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", coach, translationResponseBody()); r.Code != http.StatusOK {
		t.Fatalf("response %d %s", r.Code, r.Body.String())
	}
	before := ai.calls()
	question := "ドリルの間隔は何mですか"
	if r := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/clarify", owner, map[string]any{"body": question}); r.Code != http.StatusOK {
		t.Fatalf("clarify %d %s", r.Code, r.Body.String())
	}
	if ai.calls() != before+1 {
		t.Fatalf("clarify calls = %d, want %d", ai.calls(), before+1)
	}
	var en, enHash string
	queryRowArgs(t, `SELECT clarify_body_en, coalesce(clarify_source_hash,'') FROM review_translations WHERE request_id=$1`, []any{id}, &en, &enHash)
	if en != "EN<"+question+">" || enHash != sourceHash(question) {
		t.Fatalf("clarify translation %q %q", en, enHash)
	}
	if raw := doJSON(t, h, http.MethodGet, "/v1/coach/requests/"+id, coach, nil).Body.String(); !strings.Contains(raw, `"clarify_body_en":`+jsonText("EN<"+question+">")) {
		t.Fatalf("coach view clarify_body_en %s", raw)
	}
	answer := "About 1.5 m between hurdles"
	if r := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/clarification", coach, map[string]any{"clarification": answer}); r.Code != http.StatusOK {
		t.Fatalf("clarification %d %s", r.Code, r.Body.String())
	}
	if ai.calls() != before+2 {
		t.Fatalf("clarification calls = %d, want %d", ai.calls(), before+2)
	}
	var ja, jaHash string
	queryRowArgs(t, `SELECT clarification_ja, coalesce(clarification_source_hash,'') FROM review_translations WHERE request_id=$1`, []any{id}, &ja, &jaHash)
	if ja != "JA<"+answer+">" || jaHash != sourceHash(answer) {
		t.Fatalf("clarification translation %q %q", ja, jaHash)
	}
	if raw := doJSON(t, h, http.MethodGet, "/v1/coaching/requests/"+id, owner, nil).Body.String(); !strings.Contains(raw, `"clarification_ja":`+jsonText("JA<"+answer+">")) || !strings.Contains(raw, `"clarify_body_en":`+jsonText("EN<"+question+">")) {
		t.Fatalf("requester view translations %s", raw)
	}
	// 原文が変わらなければ backfill でも API を呼ばない。
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching-translations/backfill", adminToken(t, h), nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"translated":0`) || ai.calls() != before+2 {
		t.Fatalf("backfill %d %s calls=%d", rec.Code, rec.Body.String(), ai.calls())
	}
}

func TestCoachingTranslationReviewClarifySkipsDomesticCoach(t *testing.T) {
	fakeCoachingCloudinary(t)
	ai := &fakeTranslator{}
	h := setupTranslationStripe(t, ai, nil)
	owner, coach, _, id := translationReview(t, h, "ja")
	if r := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", coach, translationResponseBody()); r.Code != http.StatusOK {
		t.Fatalf("response %d %s", r.Code, r.Body.String())
	}
	if r := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/clarify", owner, map[string]any{"body": "質問です"}); r.Code != http.StatusOK {
		t.Fatalf("clarify %d %s", r.Code, r.Body.String())
	}
	if r := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/clarification", coach, map[string]any{"clarification": "補足です"}); r.Code != http.StatusOK {
		t.Fatalf("clarification %d %s", r.Code, r.Body.String())
	}
	if ai.calls() != 0 {
		t.Fatalf("domestic coach called API %d times", ai.calls())
	}
	raw := doJSON(t, h, http.MethodGet, "/v1/coaching/requests/"+id, owner, nil).Body.String()
	if !strings.Contains(raw, `"clarify_body_en":null`) || !strings.Contains(raw, `"clarification_ja":null`) {
		t.Fatalf("domestic view %s", raw)
	}
}

// T7：プレミアムの返却でも、質問→補足の往復が同じく動く。
func TestPremiumReviewClarify(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	coach, tc := onDutyCoach(t, h, admin)
	setPremiumPrice(t, coach, 8000)
	_, tu := demoRequester(t, h, admin)
	created := createPremium(t, h, tu, premiumBody(t, h, tu, coach, g("race", 1)), "pi_card_premium_clarify")
	premiumStart(t, h, tc, created.ID)
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+created.ID+"/response", tc,
		map[string]any{"summary": "まとめ：リズムは良いです", "sections": premiumSections(1)}); rec.Code != http.StatusOK {
		t.Fatalf("return %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(doJSON(t, h, http.MethodGet, "/v1/coaching/requests/"+created.ID, tu, nil).Body.String(), `"clarify_available":true`) {
		t.Fatal("premium clarify should be available")
	}
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+created.ID+"/clarify", tu, map[string]any{"body": "まとめの意味を教えてください"})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"clarifying"`) || !strings.Contains(rec.Body.String(), `"sections"`) {
		t.Fatalf("premium clarify %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+created.ID+"/clarification", tc, map[string]any{"clarification": "接地のリズムのことです"})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"returned"`) || !strings.Contains(rec.Body.String(), "接地のリズムのことです") {
		t.Fatalf("premium clarification %d %s", rec.Code, rec.Body.String())
	}
	raw := doJSON(t, h, http.MethodGet, "/v1/coaching/requests/"+created.ID, tu, nil).Body.String()
	if !strings.Contains(raw, "まとめの意味を教えてください") || !strings.Contains(raw, "接地のリズムのことです") {
		t.Fatalf("premium view %s", raw)
	}
}
