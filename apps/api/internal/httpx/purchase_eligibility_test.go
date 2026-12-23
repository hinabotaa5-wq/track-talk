package httpx_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
)

// 購入資格判定の全購入入口への配線（US配線 A02）の受け入れテスト。
// 入口の列挙結果は PR 本文に書く。ここでは代表入口（単発・プレミアム・契約作成・
// 相談承諾・追加質問送信/checkout）と、スイッチON時の
// 資格者通過・資格不足拒否・カード発行国の居住国切替・進行中注文の履行を確認する。

func setTestResidence(t *testing.T, id uuid.UUID, country, state string) {
	t.Helper()
	if country == "" {
		execSQLArgs(t, `DELETE FROM profile_residences WHERE user_id=$1`, id)
		return
	}
	var stateArg any
	if state != "" {
		stateArg = state
	}
	// 申告は2日前のものにする（申告から24時間は USD 決済を止める。本体 #1988）。
	execSQLArgs(t, `INSERT INTO profile_residences (user_id, country, state, declared_at) VALUES ($1,$2,$3,now()-interval '2 days')
		ON CONFLICT (user_id) DO UPDATE SET country=EXCLUDED.country, state=EXCLUDED.state, reassessment_pending=false, declared_at=EXCLUDED.declared_at`, id, country, stateArg)
}

func setTestAdultAssessment(t *testing.T, id uuid.UUID, state string) {
	t.Helper()
	execSQLArgs(t, `INSERT INTO age_assessments (user_id, declared_country, declared_state, threshold_age, result, method, terms_version)
		VALUES ($1,'US',$2,18,'adult','self_declared_dob','test')`, id, state)
}

func expectPurchaseReject(t *testing.T, code int, body, reason string) {
	t.Helper()
	if code != http.StatusUnprocessableEntity || !strings.Contains(body, reason) {
		t.Fatalf("reject: %d %s, want 422 %s", code, body, reason)
	}
}

// スイッチOFFでは US 申告者はどの入口からも新規購入できず、未申告も買えない。
// JP 申告に戻せば従来どおり買える（回帰なし）。
func TestPurchaseEligibilityEntrancesSwitchOff(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, f := setupStripe(t)
	admin := adminToken(t, h)
	_, _ = onDutyCoach(t, h, admin)
	uid, tu := demoRequester(t, h, admin)

	setTestResidence(t, uid, "US", "CA")
	setTestAdultAssessment(t, uid, "CA")

	body := reviewBodyFor(t, h, tu)
	body["method"] = "card"
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tu, body)
	expectPurchaseReject(t, rec.Code, rec.Body.String(), "us_purchase_disabled")

	rec = doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tu, map[string]any{"plan": "premium"})
	expectPurchaseReject(t, rec.Code, rec.Body.String(), "us_purchase_disabled")

	rec = doJSON(t, h, http.MethodPost, "/v1/coaching/contracts", tu, map[string]any{})
	expectPurchaseReject(t, rec.Code, rec.Body.String(), "us_purchase_disabled")

	rec = doJSON(t, h, http.MethodPost, "/v1/support-consults/"+uuid.NewString()+"/accept", tu, map[string]any{})
	expectPurchaseReject(t, rec.Code, rec.Body.String(), "us_purchase_disabled")

	// チケット購入ルート自体が廃止されている（本体 #1909）。
	rec = doJSON(t, h, http.MethodPost, "/v1/coaching/tickets/checkout", tu, map[string]any{})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("ticket checkout: %d %s", rec.Code, rec.Body.String())
	}

	var requests int
	queryRowArgs(t, `SELECT count(*) FROM review_requests WHERE requester_id=$1`, []any{uid}, &requests)
	if requests != 0 {
		t.Fatalf("review requests created while switch off: %d", requests)
	}
	if len(f.sessions) != 0 {
		t.Fatalf("checkout sessions created while switch off: %d", len(f.sessions))
	}

	// 未申告（Google新規等）は購入不可。
	setTestResidence(t, uid, "", "")
	body = reviewBodyFor(t, h, tu)
	body["method"] = "card"
	rec = doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tu, body)
	expectPurchaseReject(t, rec.Code, rec.Body.String(), "residence_not_declared")

	// JP申告は従来どおり。
	setTestResidence(t, uid, "JP", "")
	id, _ := createCardReview(t, h, tu)
	if id == "" {
		t.Fatal("jp review not created")
	}
}

// 資格を満たす米国申告者は、カード発行国を問わず支払いを確定できる。
func TestPurchaseEligibilityUSSwitchOnCardCountry(t *testing.T) {
	for _, tc := range []struct {
		name, intent string
	}{
		{"US issued", "pi_nonjp_us_1"},
		{"JP issued", "pi_card_jp_1"},
		{"GB issued", "pi_gb_1"},
		{"unknown issuer country", "pi_unknown_1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fakeCoachingCloudinary(t)
			h, _ := setupStripeConfig(t, func(cfg *config.Config) { cfg.USPurchaseEnabled = true })
			admin := adminToken(t, h)
			_, _ = onDutyCoach(t, h, admin)
			uid, tu := demoRequester(t, h, admin)
			// A JPY checkout created before a residence change still fulfills via
			// the original webhook and honors the buyer's declared residence.
			setTestResidence(t, uid, "JP", "")
			body := reviewBodyFor(t, h, tu)
			body["method"] = "card"
			rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tu, body)
			if rec.Code != http.StatusCreated {
				t.Fatalf("create %d %s", rec.Code, rec.Body.String())
			}
			var created struct {
				reviewRequestView
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
				t.Fatal(err)
			}
			id := created.ID
			var session string
			queryRowArgs(t, `SELECT checkout_session_id FROM review_payments WHERE request_id = $1`, []any{id}, &session)
			setTestResidence(t, uid, "US", "CA")
			setTestAdultAssessment(t, uid, "CA")
			seedUSConsents(t, uid)
			rec = completeCardWebhook(t, h, session, tc.intent)
			if rec.Code != http.StatusOK {
				t.Fatalf("webhook %d %s, want %d", rec.Code, rec.Body.String(), http.StatusOK)
			}
			if got := reviewPaymentStatus(t, id); got != "authorized" {
				t.Fatalf("payment status %q, want authorized", got)
			}
		})
	}
}

// スイッチONでも資格不足（成年判定なし・再判定待ち）は理由付きで拒否される。
func TestPurchaseEligibilityUSSwitchOnIneligible(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripeConfig(t, func(cfg *config.Config) { cfg.USPurchaseEnabled = true })
	admin := adminToken(t, h)
	_, _ = onDutyCoach(t, h, admin)
	uid, tu := demoRequester(t, h, admin)

	setTestResidence(t, uid, "US", "CA")
	body := reviewBodyFor(t, h, tu)
	body["method"] = "card"
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tu, body)
	expectPurchaseReject(t, rec.Code, rec.Body.String(), "age_assessment_required")

	setTestAdultAssessment(t, uid, "CA")
	execSQLArgs(t, `UPDATE profile_residences SET reassessment_pending=true WHERE user_id=$1`, uid)
	body = reviewBodyFor(t, h, tu)
	body["method"] = "card"
	rec = doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tu, body)
	expectPurchaseReject(t, rec.Code, rec.Body.String(), "residence_reassessment_pending")
}

// 申込後に US 申告＋スイッチOFFになっても、成立済み決済の確定（履行）は止まらず、
// checkout の開き直しは新規購入として止まる。
func TestPurchaseEligibilityExistingOrderFulfillment(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	_, _ = onDutyCoach(t, h, admin)
	uid, tu := demoRequester(t, h, admin)

	id, session := createCardReview(t, h, tu)
	setTestResidence(t, uid, "US", "CA")
	setTestAdultAssessment(t, uid, "CA")

	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/checkout", tu,
		map[string]any{"method": "card", "guardian_permission": true})
	expectPurchaseReject(t, rec.Code, rec.Body.String(), "us_purchase_disabled")

	rec = completeCardWebhook(t, h, session, "pi_gb_existing_1")
	if rec.Code != http.StatusOK {
		t.Fatalf("existing order webhook %d %s", rec.Code, rec.Body.String())
	}
	if got := reviewPaymentStatus(t, id); got != "authorized" {
		t.Fatalf("payment status %q, want authorized", got)
	}
}

// 追加質問（販売終了済みの1回プラン分も含む送信・checkout入口）は、
// US申告＋スイッチOFFで送信も checkout 開き直しも止まる。
func TestPurchaseEligibilityConsultationEntrances(t *testing.T) {
	h, _, owner, _, root := answeredCashReviewRoom(t, nil)
	path := "/v1/coaching/requests/" + root + "/consultations"
	c := consultationDraft(t, h, owner, path, uuid.NewString(), "資格確認の質問")

	var ownerID uuid.UUID
	queryRowArgs(t, `SELECT requester_id FROM review_requests WHERE id=$1`, []any{root}, &ownerID)
	setTestResidence(t, ownerID, "US", "CA")
	setTestAdultAssessment(t, ownerID, "CA")

	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/consultations/"+c.ID+"/submit", owner,
		map[string]any{"guardian_permission": true})
	expectPurchaseReject(t, rec.Code, rec.Body.String(), "us_purchase_disabled")

	setTestResidence(t, ownerID, "JP", "")
	rec = doJSON(t, h, http.MethodPost, "/v1/coaching/consultations/"+c.ID+"/submit", owner,
		map[string]any{"guardian_permission": true})
	if rec.Code != http.StatusOK {
		t.Fatalf("jp submit %d %s", rec.Code, rec.Body.String())
	}

	setTestResidence(t, ownerID, "US", "CA")
	rec = doJSON(t, h, http.MethodPost, "/v1/coaching/consultations/"+c.ID+"/checkout", owner,
		map[string]any{"guardian_permission": true})
	expectPurchaseReject(t, rec.Code, rec.Body.String(), "us_purchase_disabled")

	// 成立済み決済の確定は止めない（米国発行カード）。
	if code := payConsultationWith(t, h, c.ID, "pi_nonjp_consult_1", 500); code != http.StatusOK {
		t.Fatalf("existing consultation payment %d", code)
	}
}

func TestOldDocumentConsentDoesNotBlockPurchaseButOverseasRenewalStillGates(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, stripe := setupStripe(t)
	admin := adminToken(t, h)
	_, _ = onDutyCoach(t, h, admin)
	id, tok := demoRequester(t, h, admin)
	// #1864: 文書の版が古くても初回同意済みならゲートは出ない。
	// 国外提供同意（特定同意）は範囲外で、版が古ければ従来どおり止まる。
	execSQLArgs(t, `UPDATE privacy_consents SET version='overseas-2026-12-10' WHERE user_id=$1 AND kind='overseas'`, id)
	execSQLArgs(t, `UPDATE document_consents SET version='privacy-2026-12-13' WHERE user_id=$1 AND document='privacy'`, id)

	me := doJSON(t, h, http.MethodGet, "/v1/me", tok, nil)
	var profile struct {
		Overseas  *bool `json:"overseas_consent"`
		Documents *bool `json:"documents_consent"`
	}
	if err := json.Unmarshal(me.Body.Bytes(), &profile); err != nil || me.Code != http.StatusOK ||
		profile.Overseas == nil || *profile.Overseas || profile.Documents == nil || !*profile.Documents {
		t.Fatalf("old document consent must pass, old overseas consent must gate: %d %s", me.Code, me.Body.String())
	}

	for _, plan := range []string{"standard", "premium"} {
		rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tok, map[string]any{"plan": plan, "method": "card"})
		expectPurchaseReject(t, rec.Code, rec.Body.String(), "policy_consent_required")
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/me/consents/overseas", tok, map[string]string{"version": "overseas-2026-12-14"}); rec.Code != http.StatusNoContent {
		t.Fatalf("renew overseas consent only: %d %s", rec.Code, rec.Body.String())
	}
	// 国外提供同意を更新すれば、文書が旧版のままでも購入できる。
	body := reviewBodyFor(t, h, tok)
	body["method"] = "card"
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tok, body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("purchase with old document consent: %d %s", rec.Code, rec.Body.String())
	}
	if orders := countReviewRequests(t, id); orders != 1 || sessionCount(stripe) != 1 {
		t.Fatalf("orders: %d, checkout sessions: %d", orders, sessionCount(stripe))
	}
	// 支払い画面を開いたままでは退会できない（#2345）ので、画面の期限を過ぎた扱いにしてから退会する。
	execSQLArgs(t, `UPDATE review_payments SET session_expires_at = now() - interval '1 minute' WHERE payer_id = $1 AND status = 'pending'`, id)
	if rec := doJSON(t, h, http.MethodDelete, "/v1/me", tok, map[string]string{"confirm": "退会する"}); rec.Code != http.StatusOK {
		t.Fatalf("withdraw: %d %s", rec.Code, rec.Body.String())
	}
}
