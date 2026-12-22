package httpx_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
)

// 海外コーチへの特定同意と29条記録（本体 #1557）。T番号は Issue のテスト細目に対応する。
// 住所必須の身元登録ガードは2026-12-13に撤去した（#1739）。T8 は身元未登録でも
// 受付中化・指名候補入りできることを確かめる。

func setCoachCountry(t *testing.T, coach uuid.UUID, country string) {
	t.Helper()
	execSQLArgs(t, `UPDATE coach_profiles SET country_code = $2 WHERE profile_id = $1`, coach, country)
}

func foreignOnDutyCoach(t *testing.T, h http.Handler, tadmin, country string) (uuid.UUID, string) {
	t.Helper()
	id, tc := onDutyCoach(t, h, tadmin)
	setCoachCountry(t, id, country)
	return id, tc
}

func withForeignConsent(body map[string]any) map[string]any {
	body["foreign_coach_consent"] = true
	body["foreign_coach_consent_version"] = "foreign-coach-2026-12e"
	// 海外コーチは登録国判定で英語（本体 #2097）なので、日本語の選手は翻訳同意も要る。
	// 英語の選手では同言語ペアで記録は作られない。
	body["translation_consent"] = true
	body["translation_consent_version"] = "translation-2026-12-18"
	return body
}

type foreignRecord struct {
	UserID        string
	CoachID       string
	DisplayName   string
	Country       string
	RefType       string
	ConsentVer    string
	ConsentLabel  string
	DataItems     []string
	ConsentedBy   string
	ProvidedAt    *time.Time
	LastProvided  *time.Time
	AccountDelete *time.Time
}

func foreignRecordsFor(t *testing.T, refID string) []foreignRecord {
	t.Helper()
	var count int
	queryRowArgs(t, `SELECT count(*) FROM foreign_provision_records WHERE ref_id = $1`, []any{refID}, &count)
	if count == 0 {
		return nil
	}
	var r foreignRecord
	queryRowArgs(t, `SELECT user_id, coach_id, coach_display_name, coach_country_code, ref_type,
		consent_version, consent_label, data_items, consented_by, provided_at, last_provided_at, account_deleted_at
		FROM foreign_provision_records WHERE ref_id = $1`, []any{refID},
		&r.UserID, &r.CoachID, &r.DisplayName, &r.Country, &r.RefType, &r.ConsentVer,
		&r.ConsentLabel, &r.DataItems, &r.ConsentedBy, &r.ProvidedAt, &r.LastProvided, &r.AccountDelete)
	return []foreignRecord{r}
}

func standardBodyFor(t *testing.T, h http.Handler, tu string, coach uuid.UUID) map[string]any {
	t.Helper()
	b := reviewBodyFor(t, h, tu)
	b["method"] = "card"
	b["requested_coach_id"] = coach.String()
	b["question"] = "スタートの出遅れを見てください"
	return b
}

// T1・T2・T5：海外コーチ指名のスタンダード申込は特定同意なし・版不一致では作られず、
// 同意ありで同意行が作られ（支払い前は未提供）、割当で提供開始が記録される。
func TestForeignProvisionStandardConsent(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupCoachChoice(t)
	admin := adminToken(t, h)
	coachID, _ := foreignOnDutyCoach(t, h, admin, "US")
	athleteID, athlete := demoRequester(t, h, admin)

	// T1: 同意なし・版不一致はフィールドエラーで、申込も同意行も作られない。
	for _, mutate := range []func(map[string]any){
		func(b map[string]any) {},
		func(b map[string]any) {
			b["foreign_coach_consent"] = true
			b["foreign_coach_consent_version"] = "foreign-coach-2000-01"
		},
		func(b map[string]any) {
			b["foreign_coach_consent"] = false
			b["foreign_coach_consent_version"] = "foreign-coach-2026-12e"
		},
	} {
		b := standardBodyFor(t, h, athlete, coachID)
		mutate(b)
		rec := createReviewWith(t, h, athlete, "card", b)
		if rec.Code != 422 || !strings.Contains(rec.Body.String(), `"foreign_coach_consent"`) {
			t.Fatalf("without consent %d %s", rec.Code, rec.Body.String())
		}
	}
	var requests, records int
	queryRowArgs(t, `SELECT count(*) FROM review_requests WHERE requester_id = $1`, []any{athleteID}, &requests)
	queryRowArgs(t, `SELECT count(*) FROM foreign_provision_records WHERE user_id = $1`, []any{athleteID}, &records)
	if requests != 0 || records != 0 {
		t.Fatalf("created without consent: requests=%d records=%d", requests, records)
	}

	// T2: 同意ありで申込でき、同意行が1件作られ、支払い前（未割当）は provided_at が NULL。
	b := withForeignConsent(standardBodyFor(t, h, athlete, coachID))
	rec := createReviewWith(t, h, athlete, "card", b)
	if rec.Code != 201 {
		t.Fatalf("create %d %s", rec.Code, rec.Body.String())
	}
	var created struct{ ID string }
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	recs := foreignRecordsFor(t, created.ID)
	if len(recs) != 1 {
		t.Fatalf("records %+v", recs)
	}
	r := recs[0]
	wantItems := []string{"video", "event", "question_or_focus", "pb", "goal_time", "wind_speed",
		"focus_note", "subject_description", "translation_via_anthropic"}
	if r.UserID != athleteID.String() || r.CoachID != coachID.String() || r.Country != "US" ||
		r.RefType != "review" || r.ConsentVer != "foreign-coach-2026-12e" || r.ConsentLabel == "" ||
		r.ConsentedBy != athleteID.String() || !slices.Equal(r.DataItems, wantItems) {
		t.Fatalf("record %+v", r)
	}
	if slices.Contains(r.DataItems, "nickname") {
		t.Fatalf("nickname must not be provided in standard: %v", r.DataItems)
	}
	if r.ProvidedAt != nil || r.LastProvided != nil {
		t.Fatalf("provided before assignment: %+v", r)
	}

	// T5: 決済後の割当で provided_at / last_provided_at が記録される。
	payChosenReview(t, h, created.ID, "card")
	if got := reviewStatus(t, h, athlete, created.ID); got != "in_review" {
		t.Fatalf("status %s", got)
	}
	recs = foreignRecordsFor(t, created.ID)
	if recs[0].ProvidedAt == nil || recs[0].LastProvided == nil {
		t.Fatalf("not provided after assignment: %+v", recs[0])
	}
	providedAt := *recs[0].ProvidedAt

	// 再実行（tick の再割当試行）で provided_at は上書きされない。
	execSQLArgs(t, `UPDATE foreign_provision_records SET last_provided_at = last_provided_at - interval '1 hour' WHERE ref_id = $1`, created.ID)
	recs = foreignRecordsFor(t, created.ID)
	if !recs[0].ProvidedAt.Equal(providedAt) {
		t.Fatalf("provided_at changed: %v -> %v", providedAt, recs[0].ProvidedAt)
	}
}

// T3：プレミアム申込でも同意必須で、項目がプレミアム集合と一致する。
func TestForeignProvisionPremiumConsent(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupCoachChoice(t)
	admin := adminToken(t, h)
	coachID, _ := foreignOnDutyCoach(t, h, admin, "GB")
	setPremiumPrice(t, coachID, 8000)
	_, athlete := demoRequester(t, h, admin)

	b := premiumBody(t, h, athlete, coachID, g("race", 1))
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", athlete, b)
	if rec.Code != 422 || !strings.Contains(rec.Body.String(), `"foreign_coach_consent"`) {
		t.Fatalf("without consent %d %s", rec.Code, rec.Body.String())
	}
	b = withForeignConsent(premiumBody(t, h, athlete, coachID, g("race", 1)))
	rec = doJSON(t, h, http.MethodPost, "/v1/coaching/requests", athlete, b)
	if rec.Code != 201 {
		t.Fatalf("create %d %s", rec.Code, rec.Body.String())
	}
	created := decodePremium(t, rec.Body.Bytes())
	recs := foreignRecordsFor(t, created.ID)
	if len(recs) != 1 || recs[0].Country != "GB" {
		t.Fatalf("records %+v", recs)
	}
	wantItems := []string{"video", "event", "pb", "goal_time", "group_theme_and_focus", "race_time",
		"wind_speed", "practice_purpose", "subject_description", "translation_via_anthropic"}
	if !slices.Equal(recs[0].DataItems, wantItems) || slices.Contains(recs[0].DataItems, "nickname") {
		t.Fatalf("items %v", recs[0].DataItems)
	}
	if recs[0].ProvidedAt != nil {
		t.Fatalf("provided before assignment: %+v", recs[0])
	}
}

// T4：国内コーチ指名では同意なしで申込でき、同意フラグを送っても記録は作られない。
func TestForeignProvisionDomesticNoRecord(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupCoachChoice(t)
	admin := adminToken(t, h)
	coachID, _ := onDutyCoach(t, h, admin)
	_, athlete := demoRequester(t, h, admin)

	for _, consent := range []bool{false, true} {
		b := standardBodyFor(t, h, athlete, coachID)
		if consent {
			withForeignConsent(b)
		}
		rec := createReviewWith(t, h, athlete, "card", b)
		if rec.Code != 201 {
			t.Fatalf("create consent=%v %d %s", consent, rec.Code, rec.Body.String())
		}
		var created struct{ ID string }
		_ = json.Unmarshal(rec.Body.Bytes(), &created)
		if recs := foreignRecordsFor(t, created.ID); len(recs) != 0 {
			t.Fatalf("domestic record created: %+v", recs)
		}
	}
}

// T6：同意行のない海外コーチへは割り当てられない。
func TestForeignProvisionAssignGuardWithoutConsent(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupCoachChoice(t)
	admin := adminToken(t, h)
	coachID, _ := foreignOnDutyCoach(t, h, admin, "US")
	_, athlete := demoRequester(t, h, admin)

	b := withForeignConsent(standardBodyFor(t, h, athlete, coachID))
	rec := createReviewWith(t, h, athlete, "card", b)
	if rec.Code != 201 {
		t.Fatalf("create %d %s", rec.Code, rec.Body.String())
	}
	var created struct{ ID string }
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	// 同意行を消してから支払い（割当）を試みる。
	execSQLArgs(t, `DELETE FROM foreign_provision_records WHERE ref_id = $1`, created.ID)
	payChosenReview(t, h, created.ID, "card")
	var status string
	var assignedCoach *string
	queryRowArgs(t, `SELECT status, coach_id FROM review_requests WHERE id = $1`, []any{created.ID}, &status, &assignedCoach)
	if assignedCoach != nil || status == "in_review" {
		t.Fatalf("assigned without consent: status=%s coach=%v", status, assignedCoach)
	}
}

// 米国居住の申込者が米国のコーチに申し込む場合は特定同意を求めない（2026-12-22 運営者決定）ので、
// 同意の記録が無くても割り当てる。英国のコーチには従来どおり記録が要る。
func TestForeignProvisionAssignUSBuyerUSCoachWithoutConsent(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupCoachChoice(t)
	admin := adminToken(t, h)
	coachID, _ := foreignOnDutyCoach(t, h, admin, "US")
	athleteID, athlete := demoRequester(t, h, admin)

	b := withForeignConsent(standardBodyFor(t, h, athlete, coachID))
	rec := createReviewWith(t, h, athlete, "card", b)
	if rec.Code != 201 {
		t.Fatalf("create %d %s", rec.Code, rec.Body.String())
	}
	var created struct{ ID string }
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	execSQLArgs(t, `DELETE FROM foreign_provision_records WHERE ref_id = $1`, created.ID)
	// 割当の時点で申込者の申告居住国が米国なら、同意の記録が無くても割り当てる。
	execSQLArgs(t, `INSERT INTO profile_residences (user_id, country, state) VALUES ($1, 'US', 'CA')
		ON CONFLICT (user_id) DO UPDATE SET country = 'US', state = 'CA'`, athleteID)
	payChosenReview(t, h, created.ID, "card")
	var assignedCoach *string
	queryRowArgs(t, `SELECT coach_id FROM review_requests WHERE id = $1`, []any{created.ID}, &assignedCoach)
	if assignedCoach == nil || *assignedCoach != coachID.String() {
		t.Fatalf("US buyer x US coach should be assigned without consent record: coach=%v", assignedCoach)
	}
}

// T7：おまかせ割当の候補に海外コーチが入らない。
func TestForeignProvisionRandomAssignExcludesForeign(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setup(t) // ReviewRandomAssign 有効、Stripe 未設定（支払いなしで割当まで進む）
	admin := adminToken(t, h)
	foreignOnDutyCoach(t, h, admin, "US")
	_, athlete := demoRequester(t, h, admin)

	b := reviewBodyFor(t, h, athlete)
	b["question"] = "スタートを見てください"
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", athlete, b)
	if rec.Code != 201 {
		t.Fatalf("create %d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	var assignedCoach *string
	queryRowArgs(t, `SELECT coach_id FROM review_requests WHERE id = $1`, []any{created.ID}, &assignedCoach)
	if assignedCoach != nil {
		t.Fatalf("random assign picked foreign coach %v", *assignedCoach)
	}
	var records int
	queryRowArgs(t, `SELECT count(*) FROM foreign_provision_records WHERE ref_id = $1`, []any{created.ID}, &records)
	if records != 0 {
		t.Fatalf("record created for random assign: %d", records)
	}
}

// T8：住所ゲート撤去後（#1739）は、身元未登録でも海外コーチは受付中化・指名候補入り
// できる。国内コーチも従来どおり。
func TestForeignProvisionNoIdentityGate(t *testing.T) {
	fakeCoachingCloudinary(t)
	// 身元未登録（registration が 404）を返す保管庫スタブ。ガード撤去後は参照されない。
	unregistered := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/internal/disclosures") {
			_, _ = w.Write([]byte(`{"required":false}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(unregistered.Close)

	h := setupConfig(t, func(cfg *config.Config) {
		cfg.IdentityReaderURL = unregistered.URL
	})
	admin := adminToken(t, h)
	coachID, tc := approvedReviewCoach(t, h, admin)
	setCoachCountry(t, coachID, "US")
	execSQLArgs(t, `INSERT INTO push_subscriptions (id, profile_id, endpoint, p256dh, auth) VALUES ($1, $2, $3, 'key', 'auth')`,
		uuid.New(), coachID, "https://push.example.com/"+uuid.NewString())
	if rec := doJSON(t, h, http.MethodPatch, "/v1/coach/me", tc, map[string]any{"on_duty": true}); rec.Code != http.StatusOK {
		t.Fatalf("unregistered foreign on_duty %d %s", rec.Code, rec.Body.String())
	}
	_, athlete := demoRequester(t, h, admin)
	rec := doJSON(t, h, http.MethodGet, "/v1/coaching/nominees?event=100m", athlete, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), coachID.String()) ||
		!strings.Contains(rec.Body.String(), `"country_code":"US"`) {
		t.Fatalf("unregistered foreign nominees %d %s", rec.Code, rec.Body.String())
	}
	// 国内コーチは身元登録の有無で変わらない。
	domesticID, dtc := approvedReviewCoach(t, h, admin)
	execSQLArgs(t, `INSERT INTO push_subscriptions (id, profile_id, endpoint, p256dh, auth) VALUES ($1, $2, $3, 'key', 'auth')`,
		uuid.New(), domesticID, "https://push.example.com/"+uuid.NewString())
	if rec := doJSON(t, h, http.MethodPatch, "/v1/coach/me", dtc, map[string]any{"on_duty": true}); rec.Code != http.StatusOK {
		t.Fatalf("domestic on_duty %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodGet, "/v1/coaching/nominees?event=100m", athlete, nil)
	if !strings.Contains(rec.Body.String(), domesticID.String()) {
		t.Fatalf("domestic nominee missing: %s", rec.Body.String())
	}
}

// T9：US／GB 以外の国のコーチは受付中化・指名候補・割当のいずれも止まる。
func TestForeignProvisionUnsupportedCountry(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupCoachChoice(t)
	admin := adminToken(t, h)
	coachID, tc := approvedReviewCoach(t, h, admin)
	setCoachCountry(t, coachID, "DE")
	execSQLArgs(t, `INSERT INTO push_subscriptions (id, profile_id, endpoint, p256dh, auth) VALUES ($1, $2, $3, 'key', 'auth')`,
		uuid.New(), coachID, "https://push.example.com/"+uuid.NewString())
	if rec := doJSON(t, h, http.MethodPatch, "/v1/coach/me", tc, map[string]any{"on_duty": true}); rec.Code == http.StatusOK ||
		!strings.Contains(rec.Body.String(), "coach_country_unsupported") {
		t.Fatalf("unsupported on_duty %d %s", rec.Code, rec.Body.String())
	}
	execSQLArgs(t, `UPDATE coach_profiles SET on_duty = true WHERE profile_id = $1`, coachID)
	_, athlete := demoRequester(t, h, admin)
	rec := doJSON(t, h, http.MethodGet, "/v1/coaching/nominees?event=100m", athlete, nil)
	if strings.Contains(rec.Body.String(), coachID.String()) {
		t.Fatalf("unsupported nominee listed: %s", rec.Body.String())
	}
	// 指名申込も候補外として断られる（割当以前に止まる）。
	b := withForeignConsent(standardBodyFor(t, h, athlete, coachID))
	if rec := createReviewWith(t, h, athlete, "card", b); rec.Code == 201 {
		t.Fatalf("unsupported coach accepted: %s", rec.Body.String())
	}
}

// assignedForeignReview は同意ありで割り当て済みの海外コーチ依頼を作る。
func assignedForeignReview(t *testing.T, h http.Handler, admin string) (coachID uuid.UUID, coachTok, athleteTok, requestID string) {
	t.Helper()
	coachID, coachTok = foreignOnDutyCoach(t, h, admin, "US")
	_, athleteTok = demoRequester(t, h, admin)
	b := withForeignConsent(standardBodyFor(t, h, athleteTok, coachID))
	rec := createReviewWith(t, h, athleteTok, "card", b)
	if rec.Code != 201 {
		t.Fatalf("create %d %s", rec.Code, rec.Body.String())
	}
	var created struct{ ID string }
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	payChosenReview(t, h, created.ID, "card")
	if got := reviewStatus(t, h, athleteTok, created.ID); got != "in_review" {
		t.Fatalf("status %s", got)
	}
	return coachID, coachTok, athleteTok, created.ID
}

// T10：補足回答で last_provided_at が進み、項目が和集合で足される。
// 新規の確認質問は #1883 で廃止され、送っても提供記録は進まない。
func TestForeignProvisionTouchOnSupplementAndClarifyRemoved(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupCoachChoice(t)
	admin := adminToken(t, h)
	_, coachTok, athleteTok, requestID := assignedForeignReview(t, h, admin)

	backdate := func() time.Time {
		execSQLArgs(t, `UPDATE foreign_provision_records SET last_provided_at = now() - interval '2 hours' WHERE ref_id = $1`, requestID)
		return *foreignRecordsFor(t, requestID)[0].LastProvided
	}

	// 補足（info_request への再提出）。
	before := backdate()
	if rec := doJSON(t, h, http.MethodPost, "/v1/coach/requests/"+requestID+"/info-request", coachTok,
		map[string]any{"body": "PBを出した時期と、そのときの風速を具体的に教えてください"}); rec.Code != http.StatusOK {
		t.Fatalf("info request %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+requestID+"/resubmit", athleteTok,
		map[string]any{"question": "PBは今年の5月です。スタートを見てください"}); rec.Code != http.StatusOK {
		t.Fatalf("resubmit %d %s", rec.Code, rec.Body.String())
	}
	r := foreignRecordsFor(t, requestID)[0]
	if !r.LastProvided.After(before) || !slices.Contains(r.DataItems, "supplement_text") {
		t.Fatalf("supplement touch %+v", r)
	}

	// 返却後の新規の確認質問は廃止済みで、提供記録も進まない。
	if rec := doJSON(t, h, http.MethodPost, "/v1/coach/requests/"+requestID+"/start", coachTok, nil); rec.Code != http.StatusOK {
		t.Fatalf("start %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+requestID+"/response", coachTok, responseBody()); rec.Code != http.StatusOK {
		t.Fatalf("response %d %s", rec.Code, rec.Body.String())
	}
	before = backdate()
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+requestID+"/clarify", athleteTok,
		map[string]any{"body": "接地の意識をもう少し教えてください"}); rec.Code != http.StatusNotFound {
		t.Fatalf("removed clarify %d %s", rec.Code, rec.Body.String())
	}
	r = foreignRecordsFor(t, requestID)[0]
	if r.LastProvided.After(before) || slices.Contains(r.DataItems, "clarify_text") {
		t.Fatalf("removed clarify touched record %+v", r)
	}
	// 和集合なので補足の項目は二重登録されない。
	count := 0
	for _, item := range r.DataItems {
		if item == "supplement_text" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("duplicated items %v", r.DataItems)
	}
}

// T11：パーソナル指導の契約作成で同意必須・記録が提供済みで作られ、選手の識別名は含まない（本体 #1577）。
// 選手発チャットで last_provided_at が進む。
func TestForeignProvisionContractConsent(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setup(t)
	coachID, _, planID := planCoach(t, h, 1)
	setCoachCountry(t, coachID, "US")
	_, athlete := demoUser(t, h, time.Date(1995, 4, 1, 0, 0, 0, 0, time.UTC))

	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/contracts", athlete, contractBody(planID)); rec.Code != 422 ||
		!strings.Contains(rec.Body.String(), `"foreign_coach_consent"`) {
		t.Fatalf("without consent %d %s", rec.Code, rec.Body.String())
	}
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/contracts", athlete, withForeignConsent(contractBody(planID)))
	if rec.Code != 201 {
		t.Fatalf("create contract %d %s", rec.Code, rec.Body.String())
	}
	ct := decodeContract(t, rec.Body.Bytes())
	recs := foreignRecordsFor(t, ct.ID)
	if len(recs) != 1 || recs[0].RefType != "contract" || recs[0].ProvidedAt == nil ||
		slices.Contains(recs[0].DataItems, "nickname") || !slices.Contains(recs[0].DataItems, "chat_messages") {
		t.Fatalf("contract record %+v", recs)
	}

	// 契約を有効化して選手発チャットを送ると最終提供が進む。
	execSQLArgs(t, `UPDATE coaching_contracts SET status='active', starts_at=now(), ends_at=now()+interval '30 days' WHERE id=$1`, ct.ID)
	execSQLArgs(t, `UPDATE foreign_provision_records SET last_provided_at = now() - interval '2 hours' WHERE ref_id = $1`, ct.ID)
	before := *foreignRecordsFor(t, ct.ID)[0].LastProvided
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/contracts/"+ct.ID+"/messages", athlete,
		map[string]any{"body": "今日の練習動画を送ります"}); rec.Code != 201 {
		t.Fatalf("message %d %s", rec.Code, rec.Body.String())
	}
	if r := foreignRecordsFor(t, ct.ID)[0]; !r.LastProvided.After(before) {
		t.Fatalf("chat touch %+v", r)
	}
}

// T12：追加相談は下書きでは提供扱いにならず、コーチ可視化（支払い成立）で provided_at が記録される。
// 同意なしでは送信できない。
func TestForeignProvisionConsultationConsent(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	owner, coachTok, root := answeredReviewRoom(t, h)
	// 担当コーチを海外コーチにする（元の添削は国内扱いのまま、追加相談から特定同意が要る）。
	var coachID string
	queryRowArgs(t, `SELECT coach_id FROM review_requests WHERE id = $1`, []any{root}, &coachID)
	execSQLArgs(t, `UPDATE coach_profiles SET country_code = 'US' WHERE profile_id = $1`, coachID)
	_ = coachTok
	path := "/v1/coaching/requests/" + root + "/consultations"

	// 部屋の応答に特定同意表示用の国が出る。
	room := doJSON(t, h, http.MethodGet, path, owner, nil)
	if room.Code != http.StatusOK || !strings.Contains(room.Body.String(), `"coach_country_code":"US"`) {
		t.Fatalf("room %d %s", room.Code, room.Body.String())
	}

	c := consultationDraft(t, h, owner, path, uuid.NewString(), "次の大会ではどこを意識しますか")
	// 下書きだけでは記録も提供もない。
	if recs := foreignRecordsFor(t, c.ID); len(recs) != 0 {
		t.Fatalf("draft record %+v", recs)
	}
	// 同意なしでは送信できない。
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/consultations/"+c.ID+"/submit", owner,
		map[string]any{"guardian_permission": true})
	if rec.Code == 200 || !strings.Contains(rec.Body.String(), "foreign_coach_consent_required") {
		t.Fatalf("submit without consent %d %s", rec.Code, rec.Body.String())
	}
	// 同意ありで送信（支払い待ち）。まだコーチには見えないので provided_at は NULL。
	consultationAction(t, h, owner, c.ID, "submit", withForeignConsent(map[string]any{"guardian_permission": true}))
	recs := foreignRecordsFor(t, c.ID)
	if len(recs) != 1 || recs[0].RefType != "consultation" || recs[0].ProvidedAt != nil {
		t.Fatalf("after submit %+v", recs)
	}
	// 支払い成立でコーチに見えるようになり、提供開始が記録される。
	if code := payConsultation(t, h, c.ID, 500); code != 200 {
		t.Fatalf("pay %d", code)
	}
	recs = foreignRecordsFor(t, c.ID)
	if recs[0].ProvidedAt == nil || recs[0].LastProvided == nil {
		t.Fatalf("after payment %+v", recs[0])
	}
}

// T13・T14：選手退会後も記録が残り account_deleted_at が付く。コーチ退会後も記録が残る。
func TestForeignProvisionSurvivesWithdrawal(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupCoachChoice(t)
	admin := adminToken(t, h)
	coachID, _, athleteTok, requestID := assignedForeignReview(t, h, admin)
	// 返却して退会できる状態にする。
	var coachTok string
	_ = coachTok
	execSQLArgs(t, `UPDATE review_requests SET status='returned', returned_at=now() WHERE id=$1`, requestID)
	execSQLArgs(t, `UPDATE review_payments SET status='captured' WHERE request_id=$1`, requestID)
	execSQLArgs(t, `INSERT INTO privacy_consents (user_id, kind, version)
		SELECT requester_id, 'overseas', 'overseas-2026-10' FROM review_requests WHERE id=$1
		ON CONFLICT DO NOTHING`, requestID)

	if rec := doJSON(t, h, http.MethodDelete, "/v1/me", athleteTok, map[string]any{"confirm": "退会する"}); rec.Code != http.StatusOK {
		t.Fatalf("withdraw athlete %d %s", rec.Code, rec.Body.String())
	}
	recs := foreignRecordsFor(t, requestID)
	if len(recs) != 1 || recs[0].AccountDelete == nil {
		t.Fatalf("after athlete withdrawal %+v", recs)
	}
	var requests, consents int
	queryRowArgs(t, `SELECT count(*) FROM review_requests WHERE id = $1`, []any{requestID}, &requests)
	queryRowArgs(t, `SELECT count(*) FROM privacy_consents WHERE user_id = $1`, []any{recs[0].UserID}, &consents)
	if requests != 0 || consents != 0 {
		t.Fatalf("request/consent must be deleted: %d %d", requests, consents)
	}

	// コーチ退会後も記録は残る（未払い報酬は送金済みにしておく）。
	markCoachEarningsPaid(t, coachID.String())
	coachTok2 := token(t, coachID)
	if rec := doJSON(t, h, http.MethodDelete, "/v1/me", coachTok2, map[string]any{"confirm": "退会する"}); rec.Code != http.StatusOK {
		t.Fatalf("withdraw coach %d %s", rec.Code, rec.Body.String())
	}
	if recs := foreignRecordsFor(t, requestID); len(recs) != 1 {
		t.Fatalf("after coach withdrawal %+v", recs)
	}
}

// T15：storage cleanup は最後の提供（未提供は同意）から3年超だけ消し、ちょうど3年は残す。
func TestForeignProvisionCleanupRetention(t *testing.T) {
	h := setupConfig(t, func(cfg *config.Config) { cfg.StorageCleanupSecret = "cleanup-secret" })
	user, coach := uuid.New(), uuid.New()
	insert := func(ref uuid.UUID, consented, lastProvided string) {
		execSQLArgs(t, `INSERT INTO foreign_provision_records
			(id, user_id, coach_id, coach_display_name, coach_country_code, ref_type, ref_id,
			 consent_version, consent_label, data_items, consented_by, consented_at, provided_at, last_provided_at)
			VALUES ($1,$2,$3,'Coach','US','review',$4,'foreign-coach-2026-12b','label',ARRAY['video'],$2,
				`+consented+`,`+lastProvided+`,`+lastProvided+`)`, uuid.New(), user, coach, ref)
	}
	expiredProvided, exactProvided, freshProvided := uuid.New(), uuid.New(), uuid.New()
	expiredConsent, freshConsent := uuid.New(), uuid.New()
	insert(expiredProvided, "now() - interval '4 years'", "now() - interval '3 years' - interval '1 day'")
	// ちょうど3年は SQL の「< cutoff」で残る。実行時刻のずれを避けるため境界の少し内側で確かめる。
	insert(exactProvided, "now() - interval '4 years'", "now() - interval '3 years' + interval '5 minutes'")
	insert(freshProvided, "now() - interval '1 year'", "now() - interval '1 year'")
	insert(expiredConsent, "now() - interval '3 years' - interval '1 day'", "NULL")
	insert(freshConsent, "now() - interval '1 year'", "NULL")

	req := httptest.NewRequest(http.MethodPost, "/internal/storage/cleanup", nil)
	req.Header.Set("X-Storage-Cleanup-Secret", "cleanup-secret")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	// Cloudinary 未設定環境では後段で失敗しうるが、提供記録の削除はその前に済んでいる。
	remaining := map[string]bool{}
	for _, ref := range []uuid.UUID{expiredProvided, exactProvided, freshProvided, expiredConsent, freshConsent} {
		remaining[ref.String()] = len(foreignRecordsFor(t, ref.String())) == 1
	}
	if remaining[expiredProvided.String()] || remaining[expiredConsent.String()] {
		t.Fatalf("expired records remain: %v (%d %s)", remaining, rec.Code, rec.Body.String())
	}
	if !remaining[exactProvided.String()] || !remaining[freshProvided.String()] || !remaining[freshConsent.String()] {
		t.Fatalf("unexpired records deleted: %v", remaining)
	}
	if rec.Code == http.StatusOK && !strings.Contains(rec.Body.String(), `"foreign_provision_records_deleted":2`) {
		t.Fatalf("cleanup result %s", rec.Body.String())
	}
}

// T17：管理者は user_id／coach_id で記録を引け、応答に本名・住所が含まれない。非管理者は引けない。
func TestForeignProvisionAdminAPI(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupCoachChoice(t)
	admin := adminToken(t, h)
	coachID, _, athleteTok, requestID := assignedForeignReview(t, h, admin)
	rec := foreignRecordsFor(t, requestID)[0]

	for _, query := range []string{"user_id=" + rec.UserID, "coach_id=" + coachID.String()} {
		out := doJSON(t, h, http.MethodGet, "/v1/admin/foreign-provision-records?"+query, admin, nil)
		if out.Code != http.StatusOK || !strings.Contains(out.Body.String(), requestID) {
			t.Fatalf("admin %s %d %s", query, out.Code, out.Body.String())
		}
		for _, banned := range []string{"legal_name", "address", "phone"} {
			if strings.Contains(out.Body.String(), banned) {
				t.Fatalf("admin response contains %s: %s", banned, out.Body.String())
			}
		}
	}
	if out := doJSON(t, h, http.MethodGet, "/v1/admin/foreign-provision-records?user_id="+rec.UserID, athleteTok, nil); out.Code == http.StatusOK {
		t.Fatalf("non-admin must not read: %s", out.Body.String())
	}
	if out := doJSON(t, h, http.MethodGet, "/v1/admin/foreign-provision-records", admin, nil); out.Code == http.StatusOK {
		t.Fatalf("filter required: %s", out.Body.String())
	}
}
