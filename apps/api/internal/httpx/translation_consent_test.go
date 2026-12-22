package httpx_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
)

// 翻訳同意を申込みごとの必須項目にし、撤回機能を無くす（本体 #2023）。
// 2026-12-18 運営者決定：翻訳同意は海外コーチへのデータ提供同意と同格の必須項目。
// 言語が異なるコーチへの申込みは、申込みごとのチェック＋版が無いと作れず、申込単位の記録で翻訳を判定する。

const translationConsentTestVersion = "translation-2026-12-23"

// translationRecord は申込単位の記録の中身。
type translationRecord struct {
	Version  string
	Language string
	RefType  string
	RefID    string
	CoachID  string
}

func translationRecords(t *testing.T, user uuid.UUID) []translationRecord {
	t.Helper()
	var raw string
	queryRowArgs(t, `SELECT coalesce(json_agg(json_build_object(
			'Version', version, 'Language', coalesce(language, ''),
			'RefType', coalesce(declared_value->>'ref_type', ''), 'RefID', coalesce(declared_value->>'ref_id', ''),
			'CoachID', coalesce(declared_value->>'coach_id', '')) ORDER BY id), '[]')::text
		FROM consent_logs WHERE user_id = $1 AND kind = 'translation' AND declared_value ? 'ref_id'`, []any{user}, &raw)
	var out []translationRecord
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func countReviews(t *testing.T, user uuid.UUID) int {
	t.Helper()
	var n int
	queryRowArgs(t, `SELECT count(*)::int FROM review_requests WHERE requester_id = $1`, []any{user}, &n)
	return n
}

// T1・T2・T3・T5・T6（次回申込み）・T12：スタンダード申込。
func TestTranslationConsentStandardApplication(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	coachID, _ := onDutyCoach(t, h, admin)
	ownerID, owner := demoRequester(t, h, admin)
	setLocale(t, ownerID, "ja")

	create := func(consent bool, version string) (int, string, string) {
		t.Helper()
		body := reviewBodyFor(t, h, owner)
		body["method"] = "card"
		body["requested_coach_id"] = coachID.String()
		body = foreignCoachConsentBody(body)
		if consent {
			body["translation_consent"] = true
			body["translation_consent_version"] = version
		}
		rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", owner, body)
		var out struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, rec.Body.String(), out.ID
	}
	reset := func() { execSQLArgs(t, `DELETE FROM review_requests WHERE requester_id = $1`, ownerID) }

	// T1: 同じ言語（ja×ja）はチェック欄なしで作れ、記録も作られない。
	setLocale(t, coachID, "ja")
	if code, body, _ := create(false, ""); code != http.StatusCreated {
		t.Fatalf("same language create %d %s", code, body)
	}
	reset()
	// T5: 同じ言語にチェック＋版を送っても記録は作られない。
	if code, body, _ := create(true, translationConsentTestVersion); code != http.StatusCreated {
		t.Fatalf("same language with consent %d %s", code, body)
	}
	if recs := translationRecords(t, ownerID); len(recs) != 0 {
		t.Fatalf("same language recorded %+v", recs)
	}
	reset()

	// T2: 言語が異なる（en コーチ×ja 選手）はチェックなし・版不一致で止まり、申込も作られない。
	setLocale(t, coachID, "en")
	for _, tc := range []struct {
		consent bool
		version string
	}{{false, ""}, {true, "translation-2026-12-17"}} {
		code, body, _ := create(tc.consent, tc.version)
		if code != http.StatusUnprocessableEntity || !strings.Contains(body, `"translation_consent"`) {
			t.Fatalf("without valid consent (%v %q) = %d %s", tc.consent, tc.version, code, body)
		}
	}
	// 全体同意の記録（旧形式）があっても、この申込みのチェックの代わりにはしない。
	execSQLArgs(t, `INSERT INTO consent_logs (user_id, kind, version, language, judgment_result)
		VALUES ($1, 'translation', 'translation-2026-12-17', 'ja', 'consented')`, ownerID)
	if code, body, _ := create(false, ""); code != http.StatusUnprocessableEntity || !strings.Contains(body, `"translation_consent"`) {
		t.Fatalf("global consent substituted = %d %s", code, body)
	}
	if n := countReviews(t, ownerID); n != 0 {
		t.Fatalf("review created without consent: %d", n)
	}

	// T3: チェック＋正しい版で作れ、申込単位の記録が残る。
	code, body, id := create(true, translationConsentTestVersion)
	if code != http.StatusCreated {
		t.Fatalf("with consent %d %s", code, body)
	}
	recs := translationRecords(t, ownerID)
	if len(recs) != 1 || recs[0] != (translationRecord{translationConsentTestVersion, "ja", "review", id, coachID.String()}) {
		t.Fatalf("record %+v, want review %s", recs, id)
	}
	reset()

	// T6: 次の申込みでは改めてチェックが要る（前回の記録で素通りしない）。
	if code, body, _ := create(false, ""); code != http.StatusUnprocessableEntity || !strings.Contains(body, `"translation_consent"`) {
		t.Fatalf("next application without consent = %d %s", code, body)
	}

	// T12: 英語表示の選手（en 選手×ja コーチ）でも同じ必須判定で、記録の言語は en。
	setLocale(t, coachID, "ja")
	setLocale(t, ownerID, "en")
	if code, body, _ := create(false, ""); code != http.StatusUnprocessableEntity || !strings.Contains(body, `"translation_consent"`) {
		t.Fatalf("en athlete without consent = %d %s", code, body)
	}
	code, body, id = create(true, translationConsentTestVersion)
	if code != http.StatusCreated {
		t.Fatalf("en athlete with consent %d %s", code, body)
	}
	recs = translationRecords(t, ownerID)
	if last := recs[len(recs)-1]; last.Language != "en" || last.RefID != id {
		t.Fatalf("en athlete record %+v", last)
	}
}

// T4（プレミアム）：スタンダードと同じ必須判定と記録。
func TestTranslationConsentPremiumApplication(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	coachID, _ := onDutyCoach(t, h, admin)
	setPremiumPrice(t, coachID, 8000)
	setLocale(t, coachID, "en")
	ownerID, owner := demoRequester(t, h, admin)
	setLocale(t, ownerID, "ja")
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", owner, premiumBody(t, h, owner, coachID, g("race", 1)))
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"translation_consent"`) {
		t.Fatalf("premium without consent = %d %s", rec.Code, rec.Body.String())
	}
	if n := countReviews(t, ownerID); n != 0 {
		t.Fatalf("premium created without consent: %d", n)
	}
	created := createPremium(t, h, owner, foreignCoachConsentBody(translationConsentBody(premiumBody(t, h, owner, coachID, g("race", 1)))), "pi_card_premium_translation_consent")
	recs := translationRecords(t, ownerID)
	if len(recs) != 1 || recs[0].RefType != "review" || recs[0].RefID != created.ID || recs[0].CoachID != coachID.String() {
		t.Fatalf("premium record %+v, want %s", recs, created.ID)
	}
}

// T4（USD）：米国の申込準備でも同じ必須判定で、記録は review / orderID（＝作られる review の ID）。
func TestTranslationConsentUSDApplication(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripeConfigWithSalesTax(t, func(cfg *config.Config) { cfg.USPurchaseEnabled = true }, syntheticUSRates{})
	admin := adminToken(t, h)
	coach, _ := onDutyCoach(t, h, admin)
	seedUSDCheckoutPrices(t, coach)
	setLocale(t, coach, "en")
	uid, tok := demoRequester(t, h, admin)
	setLocale(t, uid, "ja")
	setTestResidence(t, uid, "US", "PA")
	setTestAdultAssessment(t, uid, "PA")
	seedUSConsents(t, uid)
	body := reviewBodyFor(t, h, tok)
	body["method"] = "card"
	body = foreignCoachConsentBody(addUSConsentBody(body))
	attachUSDQuote(t, h, tok, body, coach, "standard", "PA", false)
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tok, body)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"translation_consent"`) {
		t.Fatalf("usd without consent = %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tok, translationConsentBody(body))
	var out struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusCreated || out.ID == "" {
		t.Fatalf("usd with consent %d %s", rec.Code, rec.Body.String())
	}
	recs := translationRecords(t, uid)
	if len(recs) != 1 || recs[0].RefType != "review" || recs[0].RefID != out.ID {
		t.Fatalf("usd record %+v, want %s", recs, out.ID)
	}
}

// T4（パーソナル指導の申込）：テスト用に開いた経路で、同じ必須判定と記録。
func TestTranslationConsentContractApplication(t *testing.T) {
	h := setup(t)
	coachID, _, planID := planCoach(t, h, 3)
	setLocale(t, coachID, "en")
	userID, tu := demoUser(t, h, time.Date(1995, 4, 1, 0, 0, 0, 0, time.UTC))
	setLocale(t, userID, "ja")
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/contracts", tu, contractBody(planID))
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"translation_consent"`) {
		t.Fatalf("contract without consent = %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodPost, "/v1/coaching/contracts", tu, foreignCoachConsentBody(translationConsentBody(contractBody(planID))))
	if rec.Code != http.StatusCreated {
		t.Fatalf("contract with consent %d %s", rec.Code, rec.Body.String())
	}
	id := decodeContract(t, rec.Body.Bytes()).ID
	recs := translationRecords(t, userID)
	if len(recs) != 1 || recs[0].RefType != "contract" || recs[0].RefID != id || recs[0].CoachID != coachID.String() {
		t.Fatalf("contract record %+v, want %s", recs, id)
	}
}

// T4（追加相談の送信）：下書き保存時の記録・送信時の記録の両経路と、記録なし送信の拒否。
// 親（contract）の記録があっても、相談の送信時チェックは省略しない。
func TestTranslationConsentConsultationSubmit(t *testing.T) {
	h, _ := setupStripe(t)
	owner, _, root := endedCashRoom(t, h)
	var coachID, ownerID uuid.UUID
	queryRowArgs(t, `SELECT coach_id, requester_id FROM coaching_contracts WHERE id=$1`, []any{root}, &coachID, &ownerID)
	setLocale(t, coachID, "en")
	setLocale(t, ownerID, "ja")
	// 親の契約には記録がある（移行で写された等）。
	execSQLArgs(t, `INSERT INTO consent_logs (user_id, kind, version, language, declared_value, judgment_result)
		VALUES ($1, 'translation', $2, 'ja', jsonb_build_object('ref_type', 'contract', 'ref_id', $3::text), 'consented')`,
		ownerID, translationConsentTestVersion, root)
	path := "/v1/coaching/contracts/" + root + "/consultations"
	submit := func(id string, consent bool) (int, string) {
		body := foreignCoachConsentBody(map[string]any{"guardian_permission": true})
		if consent {
			body = translationConsentBody(body)
		}
		rec := doJSON(t, h, http.MethodPost, "/v1/coaching/consultations/"+id+"/submit", owner, body)
		return rec.Code, rec.Body.String()
	}
	// 記録なしの送信は拒否する。
	c := consultationDraft(t, h, owner, path, uuid.NewString(), "大会前の調整で、流しは何本がいいですか")
	if code, body := submit(c.ID, false); code == http.StatusOK || !strings.Contains(body, "translation_consent_required") {
		t.Fatalf("submit without consent = %d %s", code, body)
	}
	// 送信時のチェック＋版で記録を作って送れる。
	if code, body := submit(c.ID, true); code != http.StatusOK {
		t.Fatalf("submit with consent = %d %s", code, body)
	}
	found := false
	for _, r := range translationRecords(t, ownerID) {
		if r.RefType == "consultation" && r.RefID == c.ID {
			found = true
		}
	}
	if !found {
		t.Fatal("consultation record missing after submit")
	}
}

// T4（追加相談の下書き保存時の記録）：下書き保存でチェック＋版を送ると記録が作られる。
func TestTranslationConsentConsultationDraftRecord(t *testing.T) {
	h, _ := setupStripe(t)
	owner, _, root := endedCashRoom(t, h)
	var coachID, ownerID uuid.UUID
	queryRowArgs(t, `SELECT coach_id, requester_id FROM coaching_contracts WHERE id=$1`, []any{root}, &coachID, &ownerID)
	setLocale(t, coachID, "en")
	setLocale(t, ownerID, "ja")
	path := "/v1/coaching/contracts/" + root + "/consultations"
	rec := doJSON(t, h, http.MethodPost, path, owner, foreignCoachConsentBody(translationConsentBody(map[string]any{"request_key": uuid.NewString(), "body": "流しの本数を教えてください"})))
	if rec.Code != http.StatusOK {
		t.Fatalf("draft %d %s", rec.Code, rec.Body.String())
	}
	var out struct{ Consultation consultationView }
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	recs := translationRecords(t, ownerID)
	if len(recs) != 1 || recs[0].RefType != "consultation" || recs[0].RefID != out.Consultation.ID {
		t.Fatalf("draft record %+v", recs)
	}
	// 下書き保存で記録があれば、送信は通る。
	if r := doJSON(t, h, http.MethodPost, "/v1/coaching/consultations/"+out.Consultation.ID+"/submit", owner, map[string]any{"guardian_permission": true}); r.Code != http.StatusOK {
		t.Fatalf("submit after draft consent %d %s", r.Code, r.Body.String())
	}
}

// T11：旧 API は無く、同意記録は作られない。
func TestTranslationConsentOldEndpointsRemoved(t *testing.T) {
	h := setup(t)
	user := uuid.New()
	tok := token(t, user)
	if rec := doJSON(t, h, http.MethodGet, "/v1/me", tok, nil); rec.Code != http.StatusOK {
		t.Fatalf("me %d", rec.Code)
	}
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		rec := doJSON(t, h, method, "/v1/me/translation-consent", tok, map[string]any{"consented": true, "language": "ja"})
		if rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s old endpoint = %d %s", method, rec.Code, rec.Body.String())
		}
	}
	var n int
	queryRowArgs(t, `SELECT count(*)::int FROM consent_logs WHERE user_id = $1 AND kind = 'translation'`, []any{user}, &n)
	if n != 0 {
		t.Fatalf("old endpoint recorded %d rows", n)
	}
}

// T6・T7・T9（全体同意の行を変えても判定は変わらない）：生成・表示・旧形式・backfill のゲート。
func TestTranslationConsentGatesGenerationAndDisplay(t *testing.T) {
	fakeCoachingCloudinary(t)
	ai := &fakeTranslator{}
	h := setupTranslationStripe(t, ai, nil)
	// 同意の記録がある申込み（下ごしらえのトリガーで記録が入る）。
	owner, coach, _, consented := translationReview(t, h, "en")
	ownerID := reviewOwner(t, consented)
	// 撤回に当たる全体同意の行を後から入れても、申込単位の記録で翻訳が続く（T6・T9）。
	execSQLArgs(t, `INSERT INTO consent_logs (user_id, kind, version, language, judgment_result)
		VALUES ($1, 'translation', 'translation-2026-12-17', 'ja', 'withdrawn')`, ownerID)
	if r := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+consented+"/response", coach, translationResponseBody()); r.Code != http.StatusOK {
		t.Fatalf("response %d %s", r.Code, r.Body.String())
	}
	waitForItem(t, trReview, consented, "response.good_point", trDone)
	v, raw := getReviewTranslationView(t, h, "/v1/coaching/requests/"+consented, owner)
	if v.Response == nil || v.Response.GoodPointJa == nil || v.Response.GoodPointJaState != "ready" {
		t.Fatalf("consented review not translated %s", raw)
	}

	// 同意の記録が無い申込み（移行で写されなかった進行中など）。
	owner2, coach2, _, missing := translationReview(t, h, "en")
	execSQLArgs(t, `DELETE FROM consent_logs WHERE kind = 'translation' AND declared_value->>'ref_id' = $1`, missing)
	if r := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+missing+"/response", coach2, translationResponseBody()); r.Code != http.StatusOK {
		t.Fatalf("response %d %s", r.Code, r.Body.String())
	}
	// 書き込み後生成・表示取得時の遅延再生成のどちらでも外部翻訳を呼ばない。
	v, raw = getReviewTranslationView(t, h, "/v1/coaching/requests/"+missing, owner2)
	if v.Response == nil || v.Response.GoodPointJa != nil || v.Response.GoodPointJaState != "not_applicable" {
		t.Fatalf("missing-consent review shows translation %s", raw)
	}
	// 旧形式の訳があっても表示しない。
	body := translationResponseBody()
	good := body["good_point"].(string)
	fixes := body["fix_points"].([]string)
	drill := body["drill"].(string)
	execSQLArgs(t, `INSERT INTO review_translations
		(request_id, good_point_ja, fix_points_ja, drill_ja, response_source_hash)
		VALUES ($1, 'LEGACY_GOOD', $2, 'LEGACY_DRILL', $3)`,
		missing, fixes, sourceHash(good, strings.Join(fixes, "\x00"), drill))
	v, raw = getReviewTranslationView(t, h, "/v1/coaching/requests/"+missing, owner2)
	if strings.Contains(raw, "LEGACY_GOOD") || v.Response.GoodPointJa != nil {
		t.Fatalf("legacy translation shown without consent %s", raw)
	}
	// backfill でも生成せず deferred に数える。
	rep := runBackfill(t, h, adminToken(t, h))
	if rep.Deferred == 0 {
		t.Fatalf("backfill did not defer missing-consent items %+v", rep)
	}
	// 申込み時（同意の記録があった間）に作られた申込文の訳以外、回答の項目は作られない。
	var responseItems int
	queryRowArgs(t, `SELECT count(*)::int FROM coaching_translation_items WHERE ref_type=$1 AND ref_id=$2 AND item_key LIKE 'response.%'`,
		[]any{trReview, missing}, &responseItems)
	if responseItems != 0 {
		t.Fatalf("response items generated for missing-consent review: %d", responseItems)
	}
}

// T8：review の記録で、その review を親とする相談の翻訳ができる。別の申込みの記録では翻訳できない。
func TestTranslationConsentScopeForConsultation(t *testing.T) {
	fakeCoachingCloudinary(t)
	ai := &fakeTranslator{}
	h := setupTranslationStripe(t, ai, nil)
	owner, coach, root := endedCashRoom(t, h)
	var coachID, ownerID uuid.UUID
	queryRowArgs(t, `SELECT coach_id, requester_id FROM coaching_contracts WHERE id=$1`, []any{root}, &coachID, &ownerID)
	setLocale(t, coachID, "en")
	path := "/v1/coaching/contracts/" + root + "/consultations"
	c := consultationDraft(t, h, owner, path, uuid.NewString(), "大会前の調整で、流しは何本がいいですか")
	// 相談自身の記録を消し、親の契約の記録だけで翻訳できることを確かめる。
	execSQLArgs(t, `DELETE FROM consent_logs WHERE kind = 'translation' AND declared_value->>'ref_id' = $1`, c.ID)
	if r := doJSON(t, h, http.MethodPost, "/v1/coaching/consultations/"+c.ID+"/submit", owner,
		foreignCoachConsentBody(translationConsentBody(map[string]any{"guardian_permission": true}))); r.Code != http.StatusOK {
		t.Fatalf("submit %d %s", r.Code, r.Body.String())
	}
	execSQLArgs(t, `DELETE FROM consent_logs WHERE kind = 'translation' AND declared_value->>'ref_id' = $1`, c.ID)
	if code := payConsultation(t, h, c.ID, 1200); code != 200 {
		t.Fatalf("pay %d", code)
	}
	consultationAction(t, h, coach, c.ID, "accept", nil)
	if r := doJSON(t, h, http.MethodPost, "/v1/coaching/consultations/"+c.ID+"/answer", coach, map[string]any{"body": "Do 3 relaxed runs."}); r.Code != 200 {
		t.Fatalf("answer %d %s", r.Code, r.Body.String())
	}
	waitForItem(t, trConsultation, c.ID, "answer", trDone)

	// 親の記録を別の申込みの記録に差し替えると、新しい書き込みは訳さない。
	execSQLArgs(t, `UPDATE consent_logs SET declared_value = jsonb_set(declared_value, '{ref_id}', to_jsonb($2::text))
		WHERE kind = 'translation' AND declared_value->>'ref_id' = $1`, root, uuid.NewString())
	consultationAction(t, h, owner, c.ID, "clarify", map[string]any{"body": "流しの距離も教えてください"})
	rows := consultationRoomTranslations(t, h, owner, path)
	if len(rows) != 1 || rows[0].AnswerJa != nil || rows[0].AnswerJaState != "not_applicable" {
		t.Fatalf("translation shown with another application's record %+v", rows)
	}
	if got := storedItem(t, trConsultation, c.ID, "clarify_body"); got.State != "" {
		t.Fatalf("clarify translated without consent: %+v", got)
	}
	_ = ownerID
}

// T10：進行中の申込みへの同意取得。
func TestTranslationConsentInProgressPrompt(t *testing.T) {
	fakeCoachingCloudinary(t)
	ai := &fakeTranslator{}
	h := setupTranslationStripe(t, ai, nil)
	owner, coach, _, id := translationReview(t, h, "en")
	ownerID := reviewOwner(t, id)
	execSQLArgs(t, `DELETE FROM consent_logs WHERE kind = 'translation' AND declared_value->>'ref_id' = $1`, id)

	prompt := func(tok string) string {
		t.Helper()
		rec := doJSON(t, h, http.MethodGet, "/v1/coaching/requests/"+id, tok, nil)
		var out struct {
			Prompt *struct {
				RefType string `json:"ref_type"`
				RefID   string `json:"ref_id"`
			} `json:"translation_consent_prompt"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		if out.Prompt == nil {
			return ""
		}
		return out.Prompt.RefType + ":" + out.Prompt.RefID
	}
	if got := prompt(owner); got != "review:"+id {
		t.Fatalf("owner prompt = %q", got)
	}
	post := func(tok string, body map[string]any) (int, string) {
		rec := doJSON(t, h, http.MethodPost, "/v1/coaching/translation-consent", tok, body)
		return rec.Code, rec.Body.String()
	}
	base := func() map[string]any { return map[string]any{"ref_type": "review", "ref_id": id} }
	// チェックなし・版不一致は記録しない。
	if code, body := post(owner, base()); code != http.StatusUnprocessableEntity {
		t.Fatalf("without check = %d %s", code, body)
	}
	wrong := base()
	wrong["translation_consent"], wrong["translation_consent_version"] = true, "translation-2026-12-17"
	if code, body := post(owner, wrong); code != http.StatusUnprocessableEntity {
		t.Fatalf("wrong version = %d %s", code, body)
	}
	// 他人（担当コーチ）の申込みには記録しない。
	if code, body := post(coach, translationConsentBody(base())); code != http.StatusNotFound {
		t.Fatalf("other user = %d %s", code, body)
	}
	if recs := translationRecords(t, ownerID); len(recs) != 0 {
		t.Fatalf("recorded before valid consent %+v", recs)
	}
	// 本人・進行中・言語が異なる・チェック＋版で記録され、再送しても二重にならない。
	for i := 0; i < 2; i++ {
		if code, body := post(owner, translationConsentBody(base())); code != http.StatusOK {
			t.Fatalf("consent #%d = %d %s", i, code, body)
		}
	}
	if recs := translationRecords(t, ownerID); len(recs) != 1 || recs[0].RefID != id {
		t.Fatalf("records %+v", recs)
	}
	if got := prompt(owner); got != "" {
		t.Fatalf("prompt after consent = %q", got)
	}
	// 同意後は翻訳生成が起動する（申込文の英訳）。
	waitForItem(t, trReview, id, "question", trDone)

	// 完了済み・同じ言語の申込みには記録しない。
	owner3, _, _, done := translationReview(t, h, "en")
	execSQLArgs(t, `DELETE FROM consent_logs WHERE kind = 'translation' AND declared_value->>'ref_id' = $1`, done)
	execSQLArgs(t, `UPDATE review_requests SET status = 'expired' WHERE id = $1`, done)
	if code, body := post(owner3, translationConsentBody(map[string]any{"ref_type": "review", "ref_id": done})); code != http.StatusConflict {
		t.Fatalf("completed application = %d %s", code, body)
	}
	owner4, _, _, same := translationReview(t, h, "ja")
	execSQLArgs(t, `DELETE FROM consent_logs WHERE kind = 'translation' AND declared_value->>'ref_id' = $1`, same)
	if code, body := post(owner4, translationConsentBody(map[string]any{"ref_type": "review", "ref_id": same})); code != http.StatusConflict {
		t.Fatalf("same language application = %d %s", code, body)
	}
}

func reviewOwner(t *testing.T, id string) uuid.UUID {
	t.Helper()
	var owner uuid.UUID
	queryRowArgs(t, `SELECT requester_id FROM review_requests WHERE id = $1`, []any{id}, &owner)
	return owner
}
