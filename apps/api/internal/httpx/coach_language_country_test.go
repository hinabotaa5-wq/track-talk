package httpx_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// コーチ側の言語判定（翻訳要否・翻訳同意枠・コーチ宛て通知）を登録国基準にする（本体 #2097）。
// 選手側はブラウザ言語（profiles.locale）のまま。

// nomineeLocale は指名候補一覧でそのコーチの locale（同意枠の判定材料）を返す。
func nomineeLocale(t *testing.T, h http.Handler, tok string, coachID uuid.UUID) string {
	t.Helper()
	rec := doJSON(t, h, http.MethodGet, "/v1/coaching/nominees?event=100m", tok, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("nominees %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Coaches []struct {
			ID     uuid.UUID `json:"id"`
			Locale string    `json:"locale"`
		} `json:"coaches"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	for _, c := range out.Coaches {
		if c.ID == coachID {
			return c.Locale
		}
	}
	t.Fatalf("coach %s not in nominees %s", coachID, rec.Body.String())
	return ""
}

// notificationTitles は、その人宛てのベル通知の表題を全部返す。
func notificationTitles(t *testing.T, recipient uuid.UUID) []string {
	t.Helper()
	var raw string
	queryRowArgs(t, `SELECT coalesce(json_agg(title ORDER BY created_at), '[]')::text
		FROM notifications WHERE recipient_id = $1 AND title IS NOT NULL`, []any{recipient}, &raw)
	var out []string
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func hasTitle(titles []string, want string) bool {
	for _, title := range titles {
		if title == want {
			return true
		}
	}
	return false
}

// 日本語ブラウザでログインした海外コーチ（登録国GB）でも、同意枠の判定材料が en になり、
// 異言語ペアとして翻訳同意なしでは申し込めず、コーチ宛て通知は英語になる。
// 選手宛て通知は選手のブラウザ言語（ja）のまま。
func TestCoachLanguageByCountryForeignCoachJapaneseBrowser(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	coachID, coach := onDutyCoach(t, h, admin)
	setCoachCountry(t, coachID, "GB")
	setBrowserLocale(t, coachID, "ja")
	ownerID, owner := demoRequester(t, h, admin)
	setBrowserLocale(t, ownerID, "ja")

	if got := nomineeLocale(t, h, owner, coachID); got != "en" {
		t.Fatalf("nominee locale = %q, want en (GB coach, ja browser)", got)
	}

	create := func(consent bool) (int, string, string) {
		t.Helper()
		body := reviewBodyFor(t, h, owner)
		body["method"] = "card"
		body["requested_coach_id"] = coachID.String()
		body = foreignCoachConsentBody(body)
		if consent {
			body = translationConsentBody(body)
		}
		rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", owner, body)
		var out struct{ ID string }
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, rec.Body.String(), out.ID
	}
	if code, body, _ := create(false); code != http.StatusUnprocessableEntity || !strings.Contains(body, `"translation_consent"`) {
		t.Fatalf("without translation consent = %d %s", code, body)
	}
	code, body, id := create(true)
	if code != http.StatusCreated {
		t.Fatalf("with translation consent = %d %s", code, body)
	}
	authorizeReview(t, h, id, "pi_coach_language_country_"+id)
	if titles := notificationTitles(t, coachID); !hasTitle(titles, "New Standard request") {
		t.Fatalf("coach notification titles = %v, want English", titles)
	}
	if r := doJSON(t, h, http.MethodPost, "/v1/coach/requests/"+id+"/start", coach, nil); r.Code != http.StatusOK {
		t.Fatalf("start %d %s", r.Code, r.Body.String())
	}
	// ベルの読み取り時も、コーチ宛ては登録国判定・選手宛てはブラウザ言語で合わせ直す。
	execSQLArgs(t, `INSERT INTO notifications (id, recipient_id, kind, title, body, url)
		VALUES ($1, $2, 'message', 'スタンダードの依頼が届きました', '', '/coach')`, uuid.New(), coachID)
	execSQLArgs(t, `INSERT INTO notifications (id, recipient_id, kind, title, body, url)
		VALUES ($1, $2, 'message', 'コーチがスタンダードの依頼を引き受けました', '', '/me/coaching')`, uuid.New(), ownerID)
	if titles := bellTitles(t, h, coach); !hasTitle(titles, "New Standard request") {
		t.Fatalf("coach bell titles = %v, want English", titles)
	}
	if titles := bellTitles(t, h, owner); !hasTitle(titles, "コーチがスタンダードの依頼を引き受けました") {
		t.Fatalf("athlete bell titles = %v, want Japanese (browser locale)", titles)
	}
}

// bellTitles はベル一覧 API の表題を返す。
func bellTitles(t *testing.T, h http.Handler, tok string) []string {
	t.Helper()
	rec := doJSON(t, h, http.MethodGet, "/v1/me/notifications", tok, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("notifications %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Notifications []struct {
			Title *string `json:"title"`
		} `json:"notifications"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	titles := []string{}
	for _, n := range out.Notifications {
		if n.Title != nil {
			titles = append(titles, *n.Title)
		}
	}
	return titles
}

// 英語ブラウザでログインした国内コーチ（登録国JP）は日本語判定になる。
// 日本語の選手とは同言語ペアで同意枠も記録も無く、英語の選手とは異言語ペアで同意が必須。
func TestCoachLanguageByCountryDomesticCoachEnglishBrowser(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	coachID, _ := onDutyCoach(t, h, admin)
	setCoachCountry(t, coachID, "JP")
	setBrowserLocale(t, coachID, "en")
	ownerID, owner := demoRequester(t, h, admin)
	setBrowserLocale(t, ownerID, "ja")

	if got := nomineeLocale(t, h, owner, coachID); got != "ja" {
		t.Fatalf("nominee locale = %q, want ja (JP coach, en browser)", got)
	}

	create := func(tok string) (int, string) {
		t.Helper()
		body := reviewBodyFor(t, h, tok)
		body["method"] = "card"
		body["requested_coach_id"] = coachID.String()
		rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tok, body)
		return rec.Code, rec.Body.String()
	}
	if code, body := create(owner); code != http.StatusCreated {
		t.Fatalf("ja athlete to JP coach without consent = %d %s", code, body)
	}
	if recs := translationRecords(t, ownerID); len(recs) != 0 {
		t.Fatalf("same language recorded %+v", recs)
	}

	enID, enOwner := demoRequester(t, h, admin)
	setBrowserLocale(t, enID, "en")
	if code, body := create(enOwner); code != http.StatusUnprocessableEntity || !strings.Contains(body, `"translation_consent"`) {
		t.Fatalf("en athlete to JP coach without consent = %d %s", code, body)
	}
}

// 日本語ブラウザの海外コーチ（登録国GB）でも、選手の相談文の英訳が生成され、
// コーチの詳細に表示される（閲覧者判定も登録国に合わせる）。
func TestCoachLanguageByCountryTranslationDisplay(t *testing.T) {
	fakeCoachingCloudinary(t)
	ai := &fakeTranslator{}
	h := setupTranslationStripe(t, ai, nil)
	admin := adminToken(t, h)
	coachID, coach := onDutyCoach(t, h, admin)
	setCoachCountry(t, coachID, "GB")
	setBrowserLocale(t, coachID, "ja")
	ownerID, owner := demoRequester(t, h, admin)
	setBrowserLocale(t, ownerID, "ja")

	body := reviewBodyFor(t, h, owner)
	body["method"] = "card"
	body["question"] = translationQuestion
	body["requested_coach_id"] = coachID.String()
	body = foreignCoachConsentBody(translationConsentBody(body))
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", owner, body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create %d %s", rec.Code, rec.Body.String())
	}
	var out struct{ ID string }
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	authorizeReview(t, h, out.ID, "pi_coach_language_translation_"+out.ID)
	if r := doJSON(t, h, http.MethodPost, "/v1/coach/requests/"+out.ID+"/start", coach, nil); r.Code != http.StatusOK {
		t.Fatalf("start %d %s", r.Code, r.Body.String())
	}
	waitForItem(t, trReview, out.ID, "question", trDone)
	v, raw := getReviewTranslationView(t, h, "/v1/coach/requests/"+out.ID, coach)
	if v.QuestionEn == nil || *v.QuestionEn != fakeEnglishTranslation(translationQuestion) {
		t.Fatalf("coach view %s", raw)
	}
}
