package httpx_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
)

// US 規約・プライバシー・CHDPP 同意配線（US配線 A03）の受け入れテスト。

func usConsentVersionsBody() map[string]string {
	return map[string]string{
		"terms":              "us-terms-2026-12-15d",
		"privacy":            "us-privacy-2026-12-15c",
		"consumerHealthData": "chdpp-2026-12-13b",
	}
}

func seedUSConsents(t *testing.T, id uuid.UUID) {
	t.Helper()
	for kind, version := range map[string]string{
		"us_terms":                "us-terms-2026-12-15d",
		"us_privacy":              "us-privacy-2026-12-15c",
		"us_consumer_health_data": "chdpp-2026-12-13b",
	} {
		execSQLArgs(t, `INSERT INTO consent_logs (user_id, kind, version, language, judgment_result)
			VALUES ($1,$2,$3,'en','consented')`, id, kind, version)
	}
}

func addUSConsentBody(body map[string]any) map[string]any {
	body["us_consent"] = true
	body["us_health_consent"] = true
	body["us_consent_versions"] = usConsentVersionsBody()
	body["us_consent_language"] = "en"
	return body
}

// 米国居住者は US 同意の版がそろわないと文書同意を記録できず、
// そろえば区別・版・言語が同意ログに残る。日本居住者は従来どおり。
func TestUSConsentRecordedWithDocumentConsent(t *testing.T) {
	h := setup(t)
	id := uuid.New()
	tok := token(t, id)
	if rec := doJSON(t, h, http.MethodGet, "/v1/me", tok, nil); rec.Code != http.StatusOK {
		t.Fatalf("me %d", rec.Code)
	}
	setTestResidence(t, id, "US", "CA")

	rec := doJSON(t, h, http.MethodPost, "/v1/me/consents/documents", tok,
		map[string]any{"versions": documentVersions(), "language": "en"})
	if rec.Code != http.StatusConflict {
		t.Fatalf("without us_versions: %d %s", rec.Code, rec.Body.String())
	}
	var count int
	queryRowArgs(t, `SELECT count(*) FROM document_consents WHERE user_id=$1`, []any{id}, &count)
	if count != 0 {
		t.Fatalf("document consents recorded without us consent: %d", count)
	}

	rec = doJSON(t, h, http.MethodPost, "/v1/me/consents/documents", tok, map[string]any{
		"versions": documentVersions(), "us_versions": usConsentVersionsBody(), "language": "en",
	})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("with us_versions: %d %s", rec.Code, rec.Body.String())
	}
	queryRowArgs(t, `SELECT count(*) FROM consent_logs
		WHERE user_id=$1 AND kind IN ('us_terms','us_privacy','us_consumer_health_data')
		AND language='en' AND judgment_result='consented' AND order_id IS NULL`, []any{id}, &count)
	if count != 3 {
		t.Fatalf("us consent logs: %d", count)
	}

	// 日本居住者は US 同意なしで従来どおり記録でき、US ログは作られない。
	jpID := uuid.New()
	jpTok := token(t, jpID)
	if rec := doJSON(t, h, http.MethodGet, "/v1/me", jpTok, nil); rec.Code != http.StatusOK {
		t.Fatalf("jp me %d", rec.Code)
	}
	setTestResidence(t, jpID, "JP", "")
	rec = doJSON(t, h, http.MethodPost, "/v1/me/consents/documents", jpTok,
		map[string]any{"versions": documentVersions(), "language": "ja"})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("jp documents: %d %s", rec.Code, rec.Body.String())
	}
	queryRowArgs(t, `SELECT count(*) FROM consent_logs WHERE user_id=$1 AND kind LIKE 'us\_%'`, []any{jpID}, &count)
	if count != 0 {
		t.Fatalf("jp us consent logs: %d", count)
	}
}

// スイッチONでも US 同意が未記録なら購入できず、記録済みでも購入画面の
// チェックがなければ申込を作らない。同意して申し込むと注文ID付きで記録される。
func TestUSConsentPurchaseGateAndOrderRecord(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripeConfig(t, func(cfg *config.Config) { cfg.USPurchaseEnabled = true })
	admin := adminToken(t, h)
	coach, _ := onDutyCoach(t, h, admin)
	seedUSDCheckoutPrices(t, coach)
	uid, tu := demoRequester(t, h, admin)
	setTestResidence(t, uid, "US", "CA")
	setTestAdultAssessment(t, uid, "CA")

	body := addUSConsentBody(reviewBodyFor(t, h, tu))
	body["method"] = "card"
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tu, body)
	expectPurchaseReject(t, rec.Code, rec.Body.String(), "us_consent_required")

	seedUSConsents(t, uid)
	// #1864: 初回同意が旧版でも、版上げだけでは購入ゲートで止まらない。
	execSQLArgs(t, `UPDATE consent_logs SET version='us-terms-2026-12-13' WHERE user_id=$1 AND kind='us_terms'`, uid)
	execSQLArgs(t, `UPDATE consent_logs SET version='us-privacy-2026-12-13' WHERE user_id=$1 AND kind='us_privacy'`, uid)
	body = reviewBodyFor(t, h, tu)
	body["method"] = "card"
	rec = doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tu, body)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "us_consent") {
		t.Fatalf("without checkbox: %d %s", rec.Code, rec.Body.String())
	}

	body = addUSConsentBody(reviewBodyFor(t, h, tu))
	body["method"] = "card"
	attachUSDQuote(t, h, tu, body, coach, "standard", "CA", false)
	rec = doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tu, body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || created.ID == "" {
		t.Fatalf("created %s err %v", rec.Body.String(), err)
	}
	var count int
	queryRowArgs(t, `SELECT count(*) FROM consent_logs
		WHERE user_id=$1 AND order_id=$2 AND language='en'
		AND kind IN ('us_terms','us_privacy','us_consumer_health_data')`, []any{uid, created.ID}, &count)
	if count != 3 {
		t.Fatalf("order consent logs: %d", count)
	}
}
