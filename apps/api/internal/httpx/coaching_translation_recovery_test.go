package httpx_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
)

// 本体 #1567 の統合テスト：遅延再生成・再試行・予算優先順位・表示状態・競合・backfill。

func enContract(t *testing.T, h http.Handler) (tc, tu, id string, coachID uuid.UUID) {
	t.Helper()
	tc, tu, id = activeContract(t, h)
	queryRowArgs(t, `SELECT coach_id FROM coaching_contracts WHERE id=$1`, []any{id}, &coachID)
	setLocale(t, coachID, "en")
	return
}

func sendCoachMessage(t *testing.T, h http.Handler, tc, id, body string) string {
	t.Helper()
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/contracts/"+id+"/messages", tc, map[string]any{"body": body})
	if rec.Code != http.StatusCreated {
		t.Fatalf("coach send %d %s", rec.Code, rec.Body.String())
	}
	var messageID uuid.UUID
	queryRowArgs(t, `SELECT id FROM coaching_messages WHERE contract_id=$1 ORDER BY created_at DESC LIMIT 1`, []any{id}, &messageID)
	return messageID.String()
}

func lastCoachMessageView(t *testing.T, h http.Handler, tok, id string) messageTranslationView {
	t.Helper()
	msgs, raw := messageTranslations(t, h, tok, id)
	var last messageTranslationView
	found := false
	for _, m := range msgs {
		if m.SenderRole == "coach" {
			last, found = m, true
		}
	}
	if !found {
		t.Fatalf("no coach message %s", raw)
	}
	return last
}

// テスト2・4b・5: 一時失敗した訳が表示取得で補完され、再試行時刻前は起動せず、
// 同じ画面の繰り返し表示で多重起動しない。
func TestCoachingTranslationLazyRecovery(t *testing.T) {
	fakeCoachingCloudinary(t)
	ai := &fakeTranslator{status: http.StatusInternalServerError}
	h := setupTranslation(t, ai, nil)
	tc, tu, id, _ := enContract(t, h)
	messageID := sendCoachMessage(t, h, tc, id, "Do strides today.")
	waitForItem(t, trMessage, messageID, "body", trFailed)
	if ai.calls() != 1 {
		t.Fatalf("calls %d, want 1", ai.calls())
	}
	// 失敗直後（再試行時刻前）は表示しても再生成せず、表示状態は failed。
	ai.mu.Lock()
	ai.status = 0
	ai.mu.Unlock()
	if m := lastCoachMessageView(t, h, tu, id); m.BodyJa != nil || m.BodyState != "failed" {
		t.Fatalf("failed view %+v", m)
	}
	time.Sleep(100 * time.Millisecond)
	if ai.calls() != 1 {
		t.Fatalf("retry before next_retry_at: calls %d", ai.calls())
	}
	// 再試行時刻を過ぎたら、表示取得で非同期に補完される。繰り返し表示でも呼び出しは1回だけ。
	execSQLArgs(t, `UPDATE coaching_translation_items SET next_retry_at = now() - interval '1 minute'
		WHERE ref_type=$1 AND ref_id=$2 AND item_key='body'`, trMessage, messageID)
	for i := 0; i < 5; i++ {
		_ = lastCoachMessageView(t, h, tu, id)
	}
	waitForItem(t, trMessage, messageID, "body", trDone)
	if ai.calls() != 2 {
		t.Fatalf("lazy recovery calls %d, want 2 (no duplicate generation)", ai.calls())
	}
	if m := lastCoachMessageView(t, h, tu, id); m.BodyJa == nil || m.BodyState != "ready" {
		t.Fatalf("recovered view %+v", m)
	}
}

// テスト4b: 最大試行回数で再試行が止まり、backfill でもリセットされない。
// backfill は次回再試行時刻を迂回できる。
func TestCoachingTranslationRetryLimits(t *testing.T) {
	fakeCoachingCloudinary(t)
	ai := &fakeTranslator{status: http.StatusInternalServerError}
	h := setupTranslation(t, ai, nil)
	tc, tu, id, _ := enContract(t, h)
	messageID := sendCoachMessage(t, h, tc, id, "Rest tomorrow.")
	waitForItem(t, trMessage, messageID, "body", trFailed)
	ai.mu.Lock()
	ai.status = 0
	ai.mu.Unlock()
	// 最大試行回数到達：表示取得でも backfill でも生成しない。
	execSQLArgs(t, `UPDATE coaching_translation_items
		SET attempt_count=5, next_retry_at = now() - interval '1 minute'
		WHERE ref_type=$1 AND ref_id=$2 AND item_key='body'`, trMessage, messageID)
	_ = lastCoachMessageView(t, h, tu, id)
	if rep := runBackfill(t, h, adminToken(t, h)); rep.Translated != 0 || rep.Deferred != 1 {
		t.Fatalf("backfill at max attempts %+v", rep)
	}
	time.Sleep(100 * time.Millisecond)
	if ai.calls() != 1 {
		t.Fatalf("generation after max attempts: calls %d", ai.calls())
	}
	if m := lastCoachMessageView(t, h, tu, id); m.BodyState != "failed" {
		t.Fatalf("maxed view %+v", m)
	}
	// 試行回数が上限未満なら、backfill は再試行時刻を迂回して生成する。
	execSQLArgs(t, `UPDATE coaching_translation_items
		SET attempt_count=1, next_retry_at = now() + interval '1 hour'
		WHERE ref_type=$1 AND ref_id=$2 AND item_key='body'`, trMessage, messageID)
	if rep := runBackfill(t, h, adminToken(t, h)); rep.Translated != 1 {
		t.Fatalf("backfill bypass retry time %+v", rep)
	}
	if got := storedItem(t, trMessage, messageID, "body"); got.State != trDone {
		t.Fatalf("after backfill %+v", got)
	}
}

// テスト5: 書き込み応答は翻訳生成を待たず、生成中は pending、次回表示で訳に置き換わる。
func TestCoachingTranslationWriteDoesNotWait(t *testing.T) {
	fakeCoachingCloudinary(t)
	ai := &fakeTranslator{delay: 600 * time.Millisecond}
	h := setupTranslation(t, ai, nil)
	tc, tu, id, _ := enContract(t, h)
	start := time.Now()
	messageID := sendCoachMessage(t, h, tc, id, "Warm up well.")
	if elapsed := time.Since(start); elapsed >= 600*time.Millisecond {
		t.Fatalf("write waited for translation: %s", elapsed)
	}
	if m := lastCoachMessageView(t, h, tu, id); m.BodyJa != nil || m.BodyState != "pending" {
		t.Fatalf("pending view %+v", m)
	}
	waitForItem(t, trMessage, messageID, "body", trDone)
	if m := lastCoachMessageView(t, h, tu, id); m.BodyJa == nil || m.BodyState != "ready" {
		t.Fatalf("ready view %+v", m)
	}
}

// テスト4: 予算が予約枠に食い込む状態では、追加質問は止まっても添削回答は生成される。
func TestCoachingTranslationBudgetPriority(t *testing.T) {
	fakeCoachingCloudinary(t)
	ai := &fakeTranslator{}
	h := setupTranslationStripe(t, ai, nil)
	_, coach, _, reviewID := translationReview(t, h, "en")
	waitForCalls(t, ai, 2)
	owner, _, root := endedCashRoom(t, h)
	var coachID uuid.UUID
	queryRowArgs(t, `SELECT coach_id FROM coaching_contracts WHERE id=$1`, []any{root}, &coachID)
	setLocale(t, coachID, "en")
	path := "/v1/coaching/contracts/" + root + "/consultations"
	c := consultationDraft(t, h, owner, path, uuid.NewString(), "大会前の調整について教えてください")
	// 全体日次を予約枠の境界（200）まで消費済みにする。優先用途以外は使えない。
	execSQLArgs(t, `TRUNCATE coaching_translation_attempts`)
	execSQLArgs(t, `INSERT INTO coaching_translation_attempts (attempted_at, purpose)
		SELECT now() - interval '2 hours', 'chat' FROM generate_series(1, 200)`)
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/consultations/"+c.ID+"/submit", owner, foreignCoachConsentBody(translationConsentBody(map[string]any{"guardian_permission": true}))); rec.Code != http.StatusOK {
		t.Fatalf("submit %d %s", rec.Code, rec.Body.String())
	}
	waitForItem(t, trConsultation, c.ID, "question", trFailed)
	if ai.calls() != 2 {
		t.Fatalf("consultation consumed reserved budget: calls %d", ai.calls())
	}
	var kind string
	queryRowArgs(t, `SELECT coalesce(failure_kind,'') FROM coaching_translation_items
		WHERE ref_type=$1 AND ref_id=$2 AND item_key='question'`, []any{trConsultation, c.ID}, &kind)
	if kind != "budget" {
		t.Fatalf("failure kind %q, want budget", kind)
	}
	// 添削回答（優先）は予約枠を使って生成される。
	if r := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+reviewID+"/response", coach, translationResponseBody()); r.Code != http.StatusOK {
		t.Fatalf("response %d %s", r.Code, r.Body.String())
	}
	waitForCalls(t, ai, 10)
	waitForItem(t, trReview, reviewID, "response.good_point", trDone)
}

// テスト7・8: コーチ locale が ja に戻ると生成・表示が止まり（データ保持）、en に戻ると再び表示される。
// フラグOFFでは既存訳も表示されず生成もされない（キルスイッチ）。
func TestCoachingTranslationLocaleAndFlagSwitch(t *testing.T) {
	fakeCoachingCloudinary(t)
	ai := &fakeTranslator{}
	h := setupTranslation(t, ai, nil)
	tc, tu, id, coachID := enContract(t, h)
	messageID := sendCoachMessage(t, h, tc, id, "See you Monday.")
	waitForItem(t, trMessage, messageID, "body", trDone)
	if m := lastCoachMessageView(t, h, tu, id); m.BodyJa == nil || m.BodyState != "ready" {
		t.Fatalf("en view %+v", m)
	}
	setLocale(t, coachID, "ja")
	if m := lastCoachMessageView(t, h, tu, id); m.BodyJa != nil || m.BodyState != "not_applicable" {
		t.Fatalf("ja locale should hide existing translation %+v", m)
	}
	if got := storedItem(t, trMessage, messageID, "body"); got.State != trDone || got.Translation == "" {
		t.Fatalf("translation data must be kept %+v", got)
	}
	// ja の間は新規生成もしない。
	before := ai.calls()
	_ = sendCoachMessage(t, h, tc, id, "Another message.")
	time.Sleep(100 * time.Millisecond)
	if ai.calls() != before {
		t.Fatalf("generation while locale ja: calls %d -> %d", before, ai.calls())
	}
	// en に戻ると既存訳が再び表示され、過去分も遅延再生成の対象になる。
	setLocale(t, coachID, "en")
	if m := lastCoachMessageView(t, h, tu, id); m.BodyState != "pending" && m.BodyState != "ready" {
		t.Fatalf("back to en view %+v", m)
	}
	waitForCondition(t, "past message translated after locale back to en", func() bool {
		return ai.calls() == before+1
	})

	// フラグOFF：既存訳があっても表示せず、生成もしない。
	ai2 := &fakeTranslator{}
	h2 := setupTranslationStripe(t, ai2, func(c *config.Config) { c.CoachingTranslationEnabled = false })
	_, coach2, _, reviewID := translationReview(t, h2, "en")
	execSQLArgs(t, `INSERT INTO coaching_translation_items (ref_type, ref_id, item_key, source_hash, translation, state, translation_version)
		VALUES ($1, $2, 'question', $3, 'EN<existing>', 'done', 2)`, trReview, reviewID, sourceHash(translationQuestion))
	v, raw := getReviewTranslationView(t, h2, "/v1/coach/requests/"+reviewID, coach2)
	if v.QuestionEn != nil || v.QuestionEnState != "not_applicable" {
		t.Fatalf("flag off should hide existing translation %s", raw)
	}
	if ai2.calls() != 0 {
		t.Fatalf("flag off called API %d", ai2.calls())
	}
}

// テスト9: 生成権の有効期限切れで再生成でき、原文変更で古い生成権が無効化される。
func TestCoachingTranslationClaimExpiryAndSourceChange(t *testing.T) {
	fakeCoachingCloudinary(t)
	ai := &fakeTranslator{}
	h := setupTranslation(t, ai, nil)
	tc, tu, id, _ := enContract(t, h)
	messageID := sendCoachMessage(t, h, tc, id, "First version.")
	waitForItem(t, trMessage, messageID, "body", trDone)
	// 生成中（期限内）に見せると pending で、多重生成しない。
	execSQLArgs(t, `UPDATE coaching_translation_items
		SET state='generating', translation=NULL, claim_token=$3, claim_expires_at = now() + interval '1 hour'
		WHERE ref_type=$1 AND ref_id=$2 AND item_key='body'`, trMessage, messageID, uuid.New())
	before := ai.calls()
	if m := lastCoachMessageView(t, h, tu, id); m.BodyState != "pending" || m.BodyJa != nil {
		t.Fatalf("generating view %+v", m)
	}
	time.Sleep(100 * time.Millisecond)
	if ai.calls() != before {
		t.Fatalf("duplicate generation while claim valid: %d -> %d", before, ai.calls())
	}
	// 期限切れ後は表示取得で再生成できる。
	execSQLArgs(t, `UPDATE coaching_translation_items SET claim_expires_at = now() - interval '1 minute'
		WHERE ref_type=$1 AND ref_id=$2 AND item_key='body'`, trMessage, messageID)
	_ = lastCoachMessageView(t, h, tu, id)
	waitForItem(t, trMessage, messageID, "body", trDone)
	if ai.calls() != before+1 {
		t.Fatalf("claim expiry recovery calls %d, want %d", ai.calls(), before+1)
	}
	// 原文が変わったら、期限内の古い生成権があっても新しい原文で生成し直し、古い訳は出ない。
	execSQLArgs(t, `UPDATE coaching_messages SET body='Second version 200m.' WHERE id=$1`, messageID)
	execSQLArgs(t, `UPDATE coaching_translation_items
		SET state='generating', claim_token=$3, claim_expires_at = now() + interval '1 hour'
		WHERE ref_type=$1 AND ref_id=$2 AND item_key='body'`, trMessage, messageID, uuid.New())
	if m := lastCoachMessageView(t, h, tu, id); m.BodyJa != nil && strings.Contains(*m.BodyJa, "First") {
		t.Fatalf("stale translation exposed %+v", m)
	}
	waitForCondition(t, "new source translated", func() bool {
		got := storedItem(t, trMessage, messageID, "body")
		return got.State == trDone && got.SourceHash == sourceHash("Second version 200m.")
	})
	if m := lastCoachMessageView(t, h, tu, id); m.BodyJa == nil || !strings.Contains(*m.BodyJa, "200") {
		t.Fatalf("new source view %+v", m)
	}
}

// テスト1・3: backfill の失敗が種類別に集計され、失敗項目が版数古い項目より先に処理される。
// 分次上限に当たった残りは失敗として打ち切られず、次回実行で続きから処理される。
func TestCoachingTranslationBackfillPriorityAndKinds(t *testing.T) {
	fakeCoachingCloudinary(t)
	ai := &fakeTranslator{}
	h := setupTranslation(t, ai, nil)
	tc, _, id, _ := enContract(t, h)
	failedID := sendCoachMessage(t, h, tc, id, "Failed item.")
	staleID := sendCoachMessage(t, h, tc, id, "Stale item.")
	waitForItem(t, trMessage, failedID, "body", trDone)
	waitForItem(t, trMessage, staleID, "body", trDone)
	execSQLArgs(t, `UPDATE coaching_translation_items
		SET state='failed', translation=NULL, attempt_count=1, next_retry_at = now() + interval '1 hour'
		WHERE ref_type=$1 AND ref_id=$2 AND item_key='body'`, trMessage, failedID)
	execSQLArgs(t, `UPDATE coaching_translation_items SET translation_version=0
		WHERE ref_type=$1 AND ref_id=$2 AND item_key='body'`, trMessage, staleID)
	// backfill の分次枠をあと1回分だけ残す。
	execSQLArgs(t, `TRUNCATE coaching_translation_attempts`)
	execSQLArgs(t, `INSERT INTO coaching_translation_attempts (attempted_at, purpose)
		SELECT clock_timestamp(), 'backfill' FROM generate_series(1, 4)`)
	rep := runBackfill(t, h, adminToken(t, h))
	if rep.Translated != 1 || rep.Deferred != 1 || rep.Failed != 0 {
		t.Fatalf("backfill batch %+v", rep)
	}
	if got := storedItem(t, trMessage, failedID, "body"); got.State != trDone {
		t.Fatalf("failed item must be processed before stale item %+v", got)
	}
	if got := storedItem(t, trMessage, staleID, "body"); got.Version != 0 {
		t.Fatalf("stale item should wait for next run %+v", got)
	}
	// 分次枠の経過後は続きから処理され、全件完了する。
	execSQLArgs(t, `UPDATE coaching_translation_attempts SET attempted_at = now() - interval '2 minutes' WHERE purpose='backfill'`)
	if rep := runBackfill(t, h, adminToken(t, h)); rep.Translated != 1 || rep.Deferred != 0 {
		t.Fatalf("backfill resume %+v", rep)
	}
	if got := storedItem(t, trMessage, staleID, "body"); got.Version != 5 {
		t.Fatalf("stale item after resume %+v", got)
	}

	// 失敗の種類別集計（不正JSON）。
	ai.mu.Lock()
	ai.override = func(string) string { return "not json" }
	ai.mu.Unlock()
	execSQLArgs(t, `UPDATE coaching_translation_items
		SET state='failed', translation=NULL, attempt_count=1
		WHERE ref_type=$1 AND ref_id=$2 AND item_key='body'`, trMessage, failedID)
	execSQLArgs(t, `UPDATE coaching_translation_attempts SET attempted_at = now() - interval '2 minutes' WHERE purpose='backfill'`)
	rep = runBackfill(t, h, adminToken(t, h))
	if rep.Failed != 1 || rep.FailureKinds["invalid_json"] != 1 {
		t.Fatalf("failure kinds %+v", rep)
	}
	var kind string
	queryRowArgs(t, `SELECT coalesce(failure_kind,'') FROM coaching_translation_items
		WHERE ref_type=$1 AND ref_id=$2 AND item_key='body'`, []any{trMessage, failedID}, &kind)
	if kind != "invalid_json" {
		t.Fatalf("stored failure kind %q", kind)
	}
}
