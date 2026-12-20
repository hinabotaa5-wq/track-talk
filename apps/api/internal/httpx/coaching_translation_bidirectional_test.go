package httpx_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// 日本コーチ（locale ja）×英語ユーザー（locale en）の双方向翻訳（本体 #1912）。
// 選手側の文は和訳（保存キー @ja）、コーチの文は英訳（保存キー @en）。

func reviewViewMap(t *testing.T, h http.Handler, path, tok string) map[string]any {
	t.Helper()
	rec := doJSON(t, h, http.MethodGet, path, tok, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("get %s %d %s", path, rec.Code, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
	return out
}

func nestedMap(t *testing.T, m map[string]any, key string) map[string]any {
	t.Helper()
	v, _ := m[key].(map[string]any)
	if v == nil {
		t.Fatalf("missing %s in %v", key, m)
	}
	return v
}

// テスト1: コーチ ja × 選手側 en の添削。相談文・申込自由記述は和訳、差し戻し・回答は英訳。
func TestCoachingTranslationJapaneseCoachEnglishAthleteReview(t *testing.T) {
	fakeCoachingCloudinary(t)
	ai := &fakeTranslator{}
	h := setupTranslationStripe(t, ai, nil)
	owner, coach, _, id := translationReviewLocales(t, h, "ja", "en")
	waitForCalls(t, ai, 2)
	waitForItem(t, trReview, id, "question@ja", trDone)
	waitForItem(t, trReview, id, "subject_description@ja", trDone)
	if got := storedItem(t, trReview, id, "question@ja"); got.Translation != fakeJapaneseTranslation(translationQuestion) {
		t.Fatalf("question@ja item %+v", got)
	}
	// 既存方向の保存キーは作られない。
	if n := storedItem(t, trReview, id, "question").Rows; n != 0 {
		t.Fatalf("plain question item rows %d", n)
	}
	// コーチ画面では相談文の和訳が question_ja に ready で返り、question_en は対象外。
	cv := reviewViewMap(t, h, "/v1/coach/requests/"+id, coach)
	if cv["question_ja"] != fakeJapaneseTranslation(translationQuestion) || cv["question_ja_translation_state"] != "ready" ||
		cv["question_en"] != nil || cv["question_en_translation_state"] != "not_applicable" {
		t.Fatalf("coach view question %+v", cv)
	}
	if cv["subject_description_ja"] != fakeJapaneseTranslation(translationSubject) {
		t.Fatalf("coach view subject %+v", cv)
	}
	// 英語ユーザー本人には自分の相談文の和訳を出さない。
	ov := reviewViewMap(t, h, "/v1/coaching/requests/"+id, owner)
	if ov["question_ja"] != nil || ov["question_ja_translation_state"] != "not_applicable" {
		t.Fatalf("owner view question %+v", ov)
	}

	// 差し戻しの質問（コーチの文）は英訳される。
	if r := doJSON(t, h, http.MethodPost, "/v1/coach/requests/"+id+"/info-request", coach, map[string]any{"body": translationInfo, "reason": "scene"}); r.Code != http.StatusOK {
		t.Fatalf("info request %d %s", r.Code, r.Body.String())
	}
	waitForCalls(t, ai, 3)
	waitForItem(t, trReview, id, "info_request@en", trDone)
	ov = reviewViewMap(t, h, "/v1/coaching/requests/"+id, owner)
	if ov["info_request_en"] != fakeEnglishTranslation(translationInfo) || ov["info_request_en_translation_state"] != "ready" ||
		ov["info_request_ja"] != nil || ov["info_request_ja_translation_state"] != "not_applicable" {
		t.Fatalf("owner view info %+v", ov)
	}

	// 選手が再提出してから回答する（差し戻し後の流れ）。
	if r := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/resubmit", owner, map[string]any{"question": "Please look at my first steps from the start."}); r.Code != http.StatusOK {
		t.Fatalf("resubmit %d %s", r.Code, r.Body.String())
	}
	waitForCalls(t, ai, 4)
	waitForCondition(t, "resubmitted question@ja stored", func() bool {
		got := storedItem(t, trReview, id, "question@ja")
		return got.State == trDone && got.Translation == fakeJapaneseTranslation("Please look at my first steps from the start.")
	})

	// 回答の各欄は英訳され、英語ユーザーに *_en で返る。コーチ本人には出さない。
	body := translationResponseBody()
	if r := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", coach, body); r.Code != http.StatusOK {
		t.Fatalf("response %d %s", r.Code, r.Body.String())
	}
	waitForCalls(t, ai, 12)
	waitForCondition(t, "response @en items stored", func() bool {
		return countItems(t, trReview, id, "response.%@en", trDone) == 8
	})
	ov = reviewViewMap(t, h, "/v1/coaching/requests/"+id, owner)
	resp := nestedMap(t, ov, "response")
	if resp["good_point_en"] != fakeEnglishTranslation(translationGoodPoint) || resp["good_point_en_translation_state"] != "ready" ||
		resp["good_point_ja"] != nil || resp["good_point_ja_translation_state"] != "not_applicable" {
		t.Fatalf("owner response good_point %+v", resp)
	}
	fixesEn, _ := resp["fix_points_en"].([]any)
	if len(fixesEn) != 2 || resp["fix_points_en_translation_state"] != "ready" || resp["fix_points_ja"] != nil {
		t.Fatalf("owner response fix_points %+v", resp)
	}
	if resp["drill_en"] == nil || resp["hitokoto_en"] == nil || resp["cue_en"] == nil ||
		resp["success_criteria_en"] == nil || resp["next_video_en"] == nil {
		t.Fatalf("owner response fields %+v", resp)
	}
	cv = reviewViewMap(t, h, "/v1/coach/requests/"+id, coach)
	cresp := nestedMap(t, cv, "response")
	if cresp["good_point_en"] != nil || cresp["good_point_en_translation_state"] != "not_applicable" {
		t.Fatalf("coach own response translation leaked %+v", cresp)
	}
	// backfill は現行分を skipped と数え、新規生成しない。
	if rep := runBackfill(t, h, adminToken(t, h)); rep.Translated != 0 || rep.Skipped != 11 || rep.Failed != 0 || rep.None != 0 {
		t.Fatalf("backfill %+v", rep)
	}
}

// テスト2: コーチ ja × 選手側 en のプレミアム申込自由記述は和訳される。
func TestCoachingTranslationJapaneseCoachEnglishAthletePremium(t *testing.T) {
	fakeCoachingCloudinary(t)
	ai := &fakeTranslator{}
	h := setupTranslationStripe(t, ai, nil)
	admin := adminToken(t, h)
	coachID, coach := onDutyCoach(t, h, admin)
	setPremiumPrice(t, coachID, 8000)
	setLocale(t, coachID, "ja")
	ownerID, owner := demoRequester(t, h, admin)
	setLocale(t, ownerID, "en")
	body := translationConsentBody(premiumBody(t, h, owner, coachID, g("race", 1)))
	created := createPremium(t, h, owner, body, "pi_card_premium_translation_ja_coach")
	premiumStart(t, h, coach, created.ID)

	videoID := premiumVideosOf(body)[0]
	waitForItem(t, trReview, created.ID, "video."+videoID+".subject_description@ja", trDone)
	waitForItem(t, trReview, created.ID, "video."+videoID+".body_condition@ja", trDone)
	waitForItem(t, trReview, created.ID, "group.1.focus_note@ja", trDone)
	// 固定ラベルのグループタイトルは訳されない（どちらのキーも作らない）。
	if n := countItems(t, trReview, created.ID, "group.1.title%", trDone); n != 0 {
		t.Fatalf("fixed label title items %d", n)
	}
	cv := reviewViewMap(t, h, "/v1/coach/requests/"+created.ID, coach)
	groups, _ := cv["premium_groups"].([]any)
	if len(groups) != 1 {
		t.Fatalf("premium groups %+v", cv)
	}
	group := groups[0].(map[string]any)
	if group["focus_note_ja"] == nil || group["focus_note_ja_translation_state"] != "ready" ||
		group["focus_note_en"] != nil || group["title_ja"] != nil {
		t.Fatalf("coach premium group %+v", group)
	}
	videos, _ := group["videos"].([]any)
	if len(videos) != 1 {
		t.Fatalf("premium videos %+v", group)
	}
	video := videos[0].(map[string]any)
	if video["subject_description_ja"] == nil || video["body_condition_ja"] == nil ||
		video["subject_description_en"] != nil {
		t.Fatalf("coach premium video %+v", video)
	}
}

// テスト3: コーチ ja × 選手側 en の追加質問。質問・確認質問は和訳、回答・補足は英訳。
func TestCoachingTranslationJapaneseCoachEnglishAthleteConsultation(t *testing.T) {
	ai := &fakeTranslator{}
	h := setupTranslationStripe(t, ai, nil)
	owner, coach, root := endedCashRoom(t, h)
	var coachID uuid.UUID
	queryRowArgs(t, `SELECT coach_id FROM coaching_contracts WHERE id=$1`, []any{root}, &coachID)
	setLocale(t, coachID, "ja")
	setLocale(t, contractAthleteID(t, root), "en")
	path := "/v1/coaching/contracts/" + root + "/consultations"
	question := "How many strides should I do before the meet?"
	c := consultationDraft(t, h, owner, path, uuid.NewString(), question)
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/consultations/"+c.ID+"/submit", owner, foreignCoachConsentBody(translationConsentBody(map[string]any{"guardian_permission": true}))); rec.Code != http.StatusOK {
		t.Fatalf("submit %d %s", rec.Code, rec.Body.String())
	}
	waitForCalls(t, ai, 1)
	waitForItem(t, trConsultation, c.ID, "question@ja", trDone)
	if code := payConsultation(t, h, c.ID, 1200); code != 200 {
		t.Fatalf("pay %d", code)
	}
	consultationAction(t, h, coach, c.ID, "accept", nil)
	answer := "大会前は流しを3本にしましょう。"
	if r := doJSON(t, h, http.MethodPost, "/v1/coaching/consultations/"+c.ID+"/answer", coach, map[string]any{"body": answer}); r.Code != 200 {
		t.Fatalf("answer %d %s", r.Code, r.Body.String())
	}
	waitForCalls(t, ai, 2)
	clarify := "How long should each stride be?"
	consultationAction(t, h, owner, c.ID, "clarify", map[string]any{"body": clarify})
	clarification := "1本100mくらいです。"
	consultationAction(t, h, coach, c.ID, "clarification", map[string]any{"body": clarification})
	waitForCalls(t, ai, 4)
	for _, key := range []string{"question@ja", "answer@en", "clarify_body@ja", "clarification@en"} {
		waitForItem(t, trConsultation, c.ID, key, trDone)
	}
	if got := storedItem(t, trConsultation, c.ID, "answer@en"); got.Translation != fakeEnglishTranslation(answer) {
		t.Fatalf("answer@en item %+v", got)
	}
	// 英語ユーザーには回答・補足の英訳だけ。自分の質問の和訳は出ない。
	rec := doJSON(t, h, http.MethodGet, path, owner, nil)
	raw := rec.Body.String()
	if !strings.Contains(raw, `"answer_en":`+jsonText(fakeEnglishTranslation(answer))) ||
		!strings.Contains(raw, `"clarification_en":`+jsonText(fakeEnglishTranslation(clarification))) ||
		!strings.Contains(raw, `"question_ja":null`) || !strings.Contains(raw, `"answer_ja":null`) {
		t.Fatalf("owner consultation view %s", raw)
	}
	// コーチには質問・確認質問の和訳だけ。
	rec = doJSON(t, h, http.MethodGet, path, coach, nil)
	raw = rec.Body.String()
	if !strings.Contains(raw, `"question_ja":`+jsonText(fakeJapaneseTranslation(question))) ||
		!strings.Contains(raw, `"clarify_body_ja":`+jsonText(fakeJapaneseTranslation(clarify))) ||
		!strings.Contains(raw, `"answer_en":null`) {
		t.Fatalf("coach consultation view %s", raw)
	}
}

// テスト3: コーチ ja × 選手側 en のやりとり欄。本文は送り手で向きが反転し、メニューは menu_en。
func TestCoachingTranslationJapaneseCoachEnglishAthleteMessages(t *testing.T) {
	fakeCoachingCloudinary(t)
	ai := &fakeTranslator{}
	h := setupTranslation(t, ai, nil)
	tc, tu, id := activeContract(t, h)
	var coachID uuid.UUID
	queryRowArgs(t, `SELECT coach_id FROM coaching_contracts WHERE id=$1`, []any{id}, &coachID)
	setLocale(t, coachID, "ja")
	setLocale(t, contractAthleteID(t, id), "en")
	path := "/v1/coaching/contracts/" + id + "/messages"
	userBody := "I did 5 strides this week."
	if rec := doJSON(t, h, http.MethodPost, path, tu, map[string]any{"body": userBody}); rec.Code != http.StatusCreated {
		t.Fatalf("user send %d %s", rec.Code, rec.Body.String())
	}
	waitForCalls(t, ai, 1)
	menu := map[string]any{"title": "1週目", "period": "12月1日から12月7日", "days": []map[string]any{{"day": "月", "content": "流し100m×5本"}, {"day": "水", "content": "Aスキップ3セット"}}}
	coachBody := "今週のメニューです。"
	if rec := doJSON(t, h, http.MethodPost, path, tc, map[string]any{"body": coachBody, "menu": menu}); rec.Code != http.StatusCreated {
		t.Fatalf("coach send %d %s", rec.Code, rec.Body.String())
	}
	// 選手本文1件＋コーチ本文1件＋メニュー（title・period・2日分の day/content）6件。
	waitForCalls(t, ai, 8)
	waitForCondition(t, "message @en/@ja items stored", func() bool {
		var n int
		queryRowArgs(t, `SELECT count(*)::int FROM coaching_translation_items WHERE ref_type=$1 AND state=$2 AND item_key LIKE '%@%'`, []any{trMessage, trDone}, &n)
		return n == 8
	})
	msgs, raw := messageTranslations(t, h, tu, id)
	byRole := map[string]messageTranslationView{}
	for _, m := range msgs {
		byRole[m.SenderRole] = m
	}
	if m := byRole["requester"]; m.BodyJa != nil || m.BodyEn != nil || m.BodyState != "not_applicable" {
		t.Fatalf("own message %+v", m)
	}
	m := byRole["coach"]
	if m.BodyEn == nil || *m.BodyEn != fakeEnglishTranslation(coachBody) || m.BodyJa != nil || m.BodyState != "ready" || m.MenuState != "ready" {
		t.Fatalf("coach message for en athlete %s", raw)
	}
	if !strings.Contains(raw, `"menu_en":`) || !strings.Contains(raw, `"menu_ja":null`) {
		t.Fatalf("menu_en missing %s", raw)
	}
	coachMsgs, coachRaw := messageTranslations(t, h, tc, id)
	coachByRole := map[string]messageTranslationView{}
	for _, cm := range coachMsgs {
		coachByRole[cm.SenderRole] = cm
	}
	if cm := coachByRole["requester"]; cm.BodyJa == nil || *cm.BodyJa != fakeJapaneseTranslation(userBody) || cm.BodyState != "ready" {
		t.Fatalf("athlete message for ja coach %s", coachRaw)
	}
	if cm := coachByRole["coach"]; cm.BodyEn != nil || cm.BodyState != "not_applicable" {
		t.Fatalf("coach own message %s", coachRaw)
	}
}

// テスト6: locale 切替。同言語で表示・生成が止まり（データ保持）、対象ペアに戻れば再表示。
// 向きが変わる切替では前の向きの訳が新しい向きの訳として表示されず、両方向の訳が共存する。
func TestCoachingTranslationLocaleSwitchBothDirections(t *testing.T) {
	fakeCoachingCloudinary(t)
	ai := &fakeTranslator{}
	h := setupTranslationStripe(t, ai, nil)
	owner, coach, coachID, id := translationReviewLocales(t, h, "ja", "en")
	var ownerID uuid.UUID
	queryRowArgs(t, `SELECT requester_id FROM review_requests WHERE id=$1`, []any{id}, &ownerID)
	waitForCalls(t, ai, 2)
	waitForItem(t, trReview, id, "question@ja", trDone)
	body := translationResponseBody()
	if r := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", coach, body); r.Code != http.StatusOK {
		t.Fatalf("response %d %s", r.Code, r.Body.String())
	}
	waitForCalls(t, ai, 10)
	waitForItem(t, trReview, id, "response.good_point@en", trDone)

	// 選手側 en→ja（ja/ja）：表示が止まり、生成もしない。データは残る。
	setLocale(t, ownerID, "ja")
	ov := reviewViewMap(t, h, "/v1/coaching/requests/"+id, owner)
	resp := nestedMap(t, ov, "response")
	if resp["good_point_en"] != nil || resp["good_point_en_translation_state"] != "not_applicable" {
		t.Fatalf("ja/ja should hide translations %+v", resp)
	}
	cv := reviewViewMap(t, h, "/v1/coach/requests/"+id, coach)
	if cv["question_ja"] != nil || cv["question_ja_translation_state"] != "not_applicable" {
		t.Fatalf("ja/ja coach view %+v", cv)
	}
	if ai.calls() != 10 {
		t.Fatalf("ja/ja generated: calls %d", ai.calls())
	}
	if got := storedItem(t, trReview, id, "question@ja"); got.State != trDone {
		t.Fatalf("data should be kept %+v", got)
	}

	// 選手側 ja→en：既存訳が再表示される（再生成なし）。
	setLocale(t, ownerID, "en")
	ov = reviewViewMap(t, h, "/v1/coaching/requests/"+id, owner)
	resp = nestedMap(t, ov, "response")
	if resp["good_point_en"] == nil || resp["good_point_en_translation_state"] != "ready" {
		t.Fatalf("back to target pair should reshow %+v", resp)
	}
	if ai.calls() != 10 {
		t.Fatalf("reshow regenerated: calls %d", ai.calls())
	}

	// 向きが変わる切替：コーチ ja→en（en/en で停止）→選手側 en→ja（コーチ en×選手側 ja）。
	setLocale(t, coachID, "en")
	setLocale(t, ownerID, "ja")
	// 相談文は今度は英訳（保存キー question）が遅延生成され、和訳（question@ja）は英訳として出ない。
	cv = reviewViewMap(t, h, "/v1/coach/requests/"+id, coach)
	waitForItem(t, trReview, id, "question", trDone)
	cv = reviewViewMap(t, h, "/v1/coach/requests/"+id, coach)
	if cv["question_en"] != fakeEnglishTranslation(translationQuestion) || cv["question_ja"] != nil {
		t.Fatalf("direction switch question %+v", cv)
	}
	// 回答は今度は和訳（response.good_point）が生成され、英訳（@en）は和訳として出ない。
	ov = reviewViewMap(t, h, "/v1/coaching/requests/"+id, owner)
	waitForItem(t, trReview, id, "response.good_point", trDone)
	ov = reviewViewMap(t, h, "/v1/coaching/requests/"+id, owner)
	resp = nestedMap(t, ov, "response")
	if resp["good_point_ja"] != fakeJapaneseTranslation(translationGoodPoint) || resp["good_point_en"] != nil {
		t.Fatalf("direction switch good_point %+v", resp)
	}
	// 両方向の訳が互いを上書きせず共存する。
	if got := storedItem(t, trReview, id, "question@ja"); got.Translation != fakeJapaneseTranslation(translationQuestion) {
		t.Fatalf("question@ja overwritten %+v", got)
	}
	if got := storedItem(t, trReview, id, "response.good_point@en"); got.Translation != fakeEnglishTranslation(translationGoodPoint) {
		t.Fatalf("good_point@en overwritten %+v", got)
	}
}

// テスト7: backfill はコーチ ja×選手側 en を対象にし、ja/ja は件数にも数えない。
func TestCoachingTranslationBackfillJapaneseCoachEnglishAthlete(t *testing.T) {
	fakeCoachingCloudinary(t)
	ai := &fakeTranslator{}
	h := setupTranslation(t, ai, nil)
	// ja/ja のうちに送り、選手側を en にしてから backfill する。
	tc, tu, id := activeContract(t, h)
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/contracts/"+id+"/messages", tu, map[string]any{"body": "I did strides."}); rec.Code != http.StatusCreated {
		t.Fatalf("user send %d", rec.Code)
	}
	_ = sendCoachMessage(t, h, tc, id, "流しをしましょう。")
	if ai.calls() != 0 {
		t.Fatalf("ja/ja called API %d", ai.calls())
	}
	// ja/ja のままの別契約は件数にも数えない。
	_, tu2, id2 := activeContract(t, h)
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/contracts/"+id2+"/messages", tu2, map[string]any{"body": "流しをしました"}); rec.Code != http.StatusCreated {
		t.Fatalf("ja/ja send %d", rec.Code)
	}
	setLocale(t, contractAthleteID(t, id), "en")
	if rep := runBackfill(t, h, adminToken(t, h)); rep.Translated != 2 || rep.Skipped != 0 || rep.Failed != 0 || rep.None != 0 || ai.calls() != 2 {
		t.Fatalf("backfill ja coach/en athlete %+v calls=%d", rep, ai.calls())
	}
}

// テスト8: 旧形式フォールバックは新ペア（コーチ ja×選手側 en）では表示されない。
func TestCoachingTranslationLegacyFallbackHiddenForJapaneseCoach(t *testing.T) {
	fakeCoachingCloudinary(t)
	ai := &fakeTranslator{}
	h := setupTranslationStripe(t, ai, nil)
	owner, coach, _, id := translationReviewLocales(t, h, "ja", "en")
	body := translationResponseBody()
	if r := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", coach, body); r.Code != http.StatusOK {
		t.Fatalf("response %d %s", r.Code, r.Body.String())
	}
	waitForItem(t, trReview, id, "response.good_point@en", trDone)
	execSQLArgs(t, `DELETE FROM coaching_translation_items WHERE ref_type=$1 AND ref_id=$2 AND item_key LIKE 'response.%'`, trReview, id)
	good := body["good_point"].(string)
	fixes := body["fix_points"].([]string)
	drill := body["drill"].(string)
	execSQLArgs(t, `INSERT INTO review_translations
		(request_id, good_point_ja, fix_points_ja, drill_ja, response_source_hash)
		VALUES ($1, 'LEGACY_GOOD', $2, 'LEGACY_DRILL', $3)`,
		id, fixes, sourceHash(good, strings.Join(fixes, "\x00"), drill))
	rec := doJSON(t, h, http.MethodGet, "/v1/coaching/requests/"+id, owner, nil)
	if strings.Contains(rec.Body.String(), "LEGACY") {
		t.Fatalf("legacy leaked for ja coach pair %s", rec.Body.String())
	}
	// 遅延再生成で英訳が作り直される。
	waitForItem(t, trReview, id, "response.good_point@en", trDone)
}

// テスト9: 新ペアでも生成失敗は fail-open（書き込み成功・表示状態は現行規則）。
func TestCoachingTranslationJapaneseCoachFailureFailOpen(t *testing.T) {
	fakeCoachingCloudinary(t)
	ai := &fakeTranslator{}
	h := setupTranslationStripe(t, ai, nil)
	owner, coach, _, id := translationReviewLocales(t, h, "ja", "en")
	waitForCalls(t, ai, 2)
	ai.mu.Lock()
	ai.status = http.StatusInternalServerError
	ai.mu.Unlock()
	if r := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", coach, translationResponseBody()); r.Code != http.StatusOK {
		t.Fatalf("response must succeed: %d %s", r.Code, r.Body.String())
	}
	waitForCondition(t, "failed @en items recorded", func() bool {
		return countItems(t, trReview, id, "response.%@en", trFailed) == 8
	})
	ov := reviewViewMap(t, h, "/v1/coaching/requests/"+id, owner)
	resp := nestedMap(t, ov, "response")
	if resp["good_point_en"] != nil || resp["good_point_en_translation_state"] != "failed" {
		t.Fatalf("failed state %+v", resp)
	}
}

// テスト10: requester_id null の追加質問は、コーチ ja では対象外（選手側 ja とみなす）。
func TestCoachingTranslationConsultationNullRequesterJapaneseCoach(t *testing.T) {
	ai := &fakeTranslator{}
	h := setupTranslationStripe(t, ai, nil)
	owner, coach, root := endedCashRoom(t, h)
	var coachID uuid.UUID
	queryRowArgs(t, `SELECT coach_id FROM coaching_contracts WHERE id=$1`, []any{root}, &coachID)
	setLocale(t, coachID, "ja")
	path := "/v1/coaching/contracts/" + root + "/consultations"
	c := consultationDraft(t, h, owner, path, uuid.NewString(), "大会前の調整を教えてください")
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/consultations/"+c.ID+"/submit", owner, foreignCoachConsentBody(translationConsentBody(map[string]any{"guardian_permission": true}))); rec.Code != http.StatusOK {
		t.Fatalf("submit %d %s", rec.Code, rec.Body.String())
	}
	if code := payConsultation(t, h, c.ID, 1200); code != 200 {
		t.Fatalf("pay %d", code)
	}
	consultationAction(t, h, coach, c.ID, "accept", nil)
	if r := doJSON(t, h, http.MethodPost, "/v1/coaching/consultations/"+c.ID+"/answer", coach, map[string]any{"body": "流しを3本にしましょう。"}); r.Code != 200 {
		t.Fatalf("answer %d %s", r.Code, r.Body.String())
	}
	execSQLArgs(t, `UPDATE coaching_consultations SET requester_id = NULL WHERE id = $1`, c.ID)
	if rep := runBackfill(t, h, adminToken(t, h)); rep.Translated != 0 || rep.Skipped != 0 || rep.Failed != 0 || rep.None != 0 || ai.calls() != 0 {
		t.Fatalf("backfill null requester ja coach %+v calls=%d", rep, ai.calls())
	}
}
