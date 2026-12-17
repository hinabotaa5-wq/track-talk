package httpx_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/hinata/track-talk/apps/api/internal/config"
)

// 返却後の無料の確認質問への補足（本体 #1181、#1883 で新規質問は廃止）。
// ここでは既存の clarifying 分の期限・隠された返答・返却前・メッセージ機能の閉鎖、
// T6（翻訳）・T7（プレミアム）を確かめる。新規質問の経路そのものは review_response_test.go の
// TestReviewResponseFlow でも確かめる。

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

// seedExistingClarify は、#1883 の廃止前に確認質問を送っていた状態（clarifying）を直接作る。
// 新規質問のルートはもうないので、既存分の補足を確かめるテストはこの形で用意する。
func seedExistingClarify(t *testing.T, id, question string) {
	t.Helper()
	execSQLArgs(t, `UPDATE review_responses
		SET clarify_reason = NULL, clarify_body = $2, clarify_requested_at = now(),
		    clarification = NULL, clarified_at = NULL
		WHERE request_id = $1`, id, question)
	execSQLArgs(t, `UPDATE review_requests SET status = 'clarifying' WHERE id = $1`, id)
}

// 既存分の補足は、確認質問から168時間を過ぎると受け付けず、期限内なら受け付ける。
// 新規の確認質問は返却直後でも送れず、詳細に clarify_available は出ない。
func TestReviewClarificationDeadlineForExistingClarify(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setup(t)
	tc, tu, id := returnedStandardReview(t, h)
	if strings.Contains(doJSON(t, h, http.MethodGet, "/v1/coaching/requests/"+id, tu, nil).Body.String(), `"clarify_available"`) {
		t.Fatal("clarify_available should be removed")
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/clarify", tu, map[string]any{"body": "質問です"}); rec.Code != http.StatusNotFound {
		t.Fatalf("new clarify %d %s", rec.Code, rec.Body.String())
	}
	if got := reviewStatus(t, h, tu, id); got != "returned" {
		t.Fatalf("status after removed clarify %s", got)
	}

	seedExistingClarify(t, id, "ドリルの間隔を教えてください")
	execSQLArgs(t, `UPDATE review_responses SET clarify_requested_at = now() - interval '168 hours 1 minute' WHERE request_id = $1`, id)
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/clarification", tc, map[string]any{"clarification": "補足です"}); rec.Code != http.StatusConflict {
		t.Fatalf("clarification after deadline %d %s", rec.Code, rec.Body.String())
	}
	if got := reviewStatus(t, h, tu, id); got != "clarifying" {
		t.Fatalf("status after rejected clarification %s", got)
	}
	// 期限の中に戻せば補足できる（期限の条件だけで止まっていたことの確認）。
	execSQLArgs(t, `UPDATE review_responses SET clarify_requested_at = now() - interval '167 hours' WHERE request_id = $1`, id)
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/clarification", tc, map[string]any{"clarification": "補足です"})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"returned"`) || !strings.Contains(rec.Body.String(), "補足です") {
		t.Fatalf("clarification within deadline %d %s", rec.Code, rec.Body.String())
	}
	// 過去の確認質問と補足は表示に残り、clarify_available は出ない。
	raw := doJSON(t, h, http.MethodGet, "/v1/coaching/requests/"+id, tu, nil).Body.String()
	if !strings.Contains(raw, "ドリルの間隔を教えてください") || !strings.Contains(raw, "補足です") || strings.Contains(raw, `"clarify_available"`) {
		t.Fatalf("clarify history %s", raw)
	}
}

// 運営が隠した返答でも新規質問は送れず、状態も変わらない。
func TestReviewClarifyRemovedOnHiddenResponse(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setup(t)
	tc, tu, id := returnedStandardReview(t, h)
	execSQLArgs(t, `UPDATE review_responses SET hidden_at = now() WHERE request_id = $1`, id)
	if strings.Contains(doJSON(t, h, http.MethodGet, "/v1/coaching/requests/"+id, tu, nil).Body.String(), `"clarify_available"`) {
		t.Fatal("clarify_available should be removed")
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/clarify", tu, map[string]any{"body": "質問です"}); rec.Code != http.StatusNotFound {
		t.Fatalf("clarify hidden %d %s", rec.Code, rec.Body.String())
	}
	// 既存の確認質問がなければ、補足も返せない。
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/clarification", tc, map[string]any{"clarification": "補足です"}); rec.Code != http.StatusConflict {
		t.Fatalf("clarification without existing clarify %d %s", rec.Code, rec.Body.String())
	}
	if got := reviewStatus(t, h, tu, id); got != "returned" {
		t.Fatalf("status after rejected clarify %s", got)
	}
}

// 返却前（添削中）は新規質問を送れない。
func TestReviewClarifyRemovedBeforeReturn(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setup(t)
	tadmin := adminToken(t, h)
	_, tc := onDutyCoach(t, h, tadmin)
	_, tu := demoRequester(t, h, tadmin)
	id := acceptedReview(t, h, tadmin, tc, tu)
	if strings.Contains(doJSON(t, h, http.MethodGet, "/v1/coaching/requests/"+id, tu, nil).Body.String(), `"clarify_available"`) {
		t.Fatal("clarify_available should be removed")
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/clarify", tu, map[string]any{"body": "質問です"}); rec.Code != http.StatusNotFound {
		t.Fatalf("clarify before return %d %s", rec.Code, rec.Body.String())
	}
	if got := reviewStatus(t, h, tu, id); got != "in_review" {
		t.Fatalf("status after removed clarify %s", got)
	}
}

// メッセージ機能が閉じているあいだは、既存分の補足も止まる。新規質問はそもそも送れない。
func TestReviewClarificationMessagingClosed(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setupConfig(t, func(c *config.Config) { c.CoachingMessaging = false })
	tadmin := adminToken(t, h)
	_, tc := onDutyCoach(t, h, tadmin)
	_, tu := demoRequester(t, h, tadmin)
	id := acceptedReview(t, h, tadmin, tc, tu)
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", tc, responseBody()); rec.Code != http.StatusOK {
		t.Fatalf("response %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(doJSON(t, h, http.MethodGet, "/v1/coaching/requests/"+id, tu, nil).Body.String(), `"clarify_available"`) {
		t.Fatal("clarify_available should be removed")
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/clarify", tu, map[string]any{"body": "質問です"}); rec.Code != http.StatusNotFound {
		t.Fatalf("new clarify while messaging closed %d %s", rec.Code, rec.Body.String())
	}
	seedExistingClarify(t, id, "質問です")
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/clarification", tc, map[string]any{"clarification": "補足です"}); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "messaging_closed") {
		t.Fatalf("clarification while messaging closed %d %s", rec.Code, rec.Body.String())
	}
	if got := reviewStatus(t, h, tu, id); got != "clarifying" {
		t.Fatalf("status after blocked clarification %s", got)
	}
}

// T6：海外コーチの既存分では、確認質問は英訳、補足は和訳を作り、双方の詳細に出す。国内コーチでは作らない。
func TestCoachingTranslationExistingReviewClarify(t *testing.T) {
	fakeCoachingCloudinary(t)
	ai := &fakeTranslator{}
	h := setupTranslationStripe(t, ai, nil)
	owner, coach, _, id := translationReview(t, h, "en")
	waitForCalls(t, ai, 2)
	if r := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", coach, translationResponseBody()); r.Code != http.StatusOK {
		t.Fatalf("response %d %s", r.Code, r.Body.String())
	}
	waitForCalls(t, ai, 10)
	before := ai.calls()
	question := "ドリルの間隔は何mですか"
	seedExistingClarify(t, id, question)
	answer := "About 1.5 m between hurdles"
	if r := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/clarification", coach, map[string]any{"clarification": answer}); r.Code != http.StatusOK {
		t.Fatalf("clarification %d %s", r.Code, r.Body.String())
	}
	// 補足の書き込みで、既存の確認質問の英訳と補足の和訳の両方を作る。
	waitForCalls(t, ai, before+2)
	waitForCondition(t, "clarify translations done", func() bool {
		return storedItem(t, trReview, id, "clarify_body").State == trDone && storedItem(t, trReview, id, "clarification").State == trDone
	})
	if got := storedItem(t, trReview, id, "clarify_body"); got.Translation != fakeEnglishTranslation(question) || got.SourceHash != sourceHash(question) || got.State != trDone {
		t.Fatalf("clarify item %+v", got)
	}
	if got := storedItem(t, trReview, id, "clarification"); got.Translation != fakeJapaneseTranslation(answer) || got.SourceHash != sourceHash(answer) || got.State != trDone {
		t.Fatalf("clarification item %+v", got)
	}
	if raw := doJSON(t, h, http.MethodGet, "/v1/coach/requests/"+id, coach, nil).Body.String(); !strings.Contains(raw, `"clarify_body_en":`+jsonText(fakeEnglishTranslation(question))) {
		t.Fatalf("coach view clarify_body_en %s", raw)
	}
	// 選手本人には自分の確認質問の英訳は出ず、コーチの補足の和訳だけが出る。
	if raw := doJSON(t, h, http.MethodGet, "/v1/coaching/requests/"+id, owner, nil).Body.String(); !strings.Contains(raw, `"clarification_ja":`+jsonText(fakeJapaneseTranslation(answer))) || strings.Contains(raw, `"clarify_body_en":`+jsonText(fakeEnglishTranslation(question))) {
		t.Fatalf("requester view translations %s", raw)
	}
	// 原文が変わらなければ backfill でも API を呼ばない。
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching-translations/backfill", adminToken(t, h), nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"translated":0`) || ai.calls() != before+2 {
		t.Fatalf("backfill %d %s calls=%d", rec.Code, rec.Body.String(), ai.calls())
	}
}

func TestCoachingTranslationExistingReviewClarifySkipsDomesticCoach(t *testing.T) {
	fakeCoachingCloudinary(t)
	ai := &fakeTranslator{}
	h := setupTranslationStripe(t, ai, nil)
	owner, coach, _, id := translationReview(t, h, "ja")
	if r := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", coach, translationResponseBody()); r.Code != http.StatusOK {
		t.Fatalf("response %d %s", r.Code, r.Body.String())
	}
	seedExistingClarify(t, id, "質問です")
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

// T7：プレミアムでも新規質問は送れず、既存分の補足は同じく動く。
func TestPremiumExistingReviewClarify(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	coach, tc := onDutyCoach(t, h, admin)
	setPremiumPrice(t, coach, 8000)
	_, tu := demoRequester(t, h, admin)
	created := createPremium(t, h, tu, premiumBody(t, h, tu, coach, g("race", 1)), "pi_card_premium_clarify")
	premiumStart(t, h, tc, created.ID)
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+created.ID+"/response", tc,
		map[string]any{"summary": premiumSummary(), "sections": premiumSections(1)}); rec.Code != http.StatusOK {
		t.Fatalf("return %d %s", rec.Code, rec.Body.String())
	}
	raw := doJSON(t, h, http.MethodGet, "/v1/coaching/requests/"+created.ID, tu, nil).Body.String()
	if strings.Contains(raw, `"clarify_available"`) {
		t.Fatal("clarify_available should be removed")
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+created.ID+"/clarify", tu, map[string]any{"body": "まとめの意味を教えてください"}); rec.Code != http.StatusNotFound {
		t.Fatalf("premium new clarify %d %s", rec.Code, rec.Body.String())
	}
	seedExistingClarify(t, created.ID, "まとめの意味を教えてください")
	raw = doJSON(t, h, http.MethodGet, "/v1/coaching/requests/"+created.ID, tu, nil).Body.String()
	if !strings.Contains(raw, `"status":"clarifying"`) || !strings.Contains(raw, `"sections"`) || !strings.Contains(raw, "まとめの意味を教えてください") {
		t.Fatalf("premium existing clarify %s", raw)
	}
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+created.ID+"/clarification", tc, map[string]any{"clarification": "接地のリズムのことです"})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"returned"`) || !strings.Contains(rec.Body.String(), "接地のリズムのことです") {
		t.Fatalf("premium clarification %d %s", rec.Code, rec.Body.String())
	}
	raw = doJSON(t, h, http.MethodGet, "/v1/coaching/requests/"+created.ID, tu, nil).Body.String()
	if !strings.Contains(raw, "まとめの意味を教えてください") || !strings.Contains(raw, "接地のリズムのことです") || strings.Contains(raw, `"clarify_available"`) {
		t.Fatalf("premium view %s", raw)
	}
}
