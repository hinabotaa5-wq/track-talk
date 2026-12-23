package httpx_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/google/uuid"
)

// 管理画面タブの赤バッジの未対応数（本体 #2384）。GET /v1/admin/counts。

type adminCountsView struct {
	ReportsOpen         int64 `json:"reports_open"`
	FeedbackUnresponded int64 `json:"feedback_unresponded"`
	ContactUnresponded  int64 `json:"contact_unresponded"`
	RequestsUnresponded int64 `json:"requests_unresponded"`
	// コーチタブの要対応（本体 #2385）。
	CoachApplicationsPending int64 `json:"coach_applications_pending"`
	CoachPricesPending       int64 `json:"coach_prices_pending"`
}

func getAdminCounts(t *testing.T, h http.Handler, tok string) adminCountsView {
	t.Helper()
	rec := doJSON(t, h, http.MethodGet, "/v1/admin/counts", tok, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin counts %d %s", rec.Code, rec.Body.String())
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	if len(raw) != 6 {
		t.Fatalf("keys %v", raw)
	}
	var out adminCountsView
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func seedAdminCountReport(t *testing.T, status string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	actionSeed(t, `INSERT INTO reports (id, reporter_id, target_type, target_id, reason, status)
		VALUES ($1, NULL, 'post', gen_random_uuid(), 'harassment', $2)`, id, status)
	return id
}

func seedAdminCountInquiry(t *testing.T, source string, responded bool) uuid.UUID {
	t.Helper()
	id := uuid.New()
	actionSeed(t, `INSERT INTO inquiries (id, user_id, category, subject, body, source, responded_at, response_body)
		VALUES ($1, gen_random_uuid(), CASE WHEN $2 = 'product_request' THEN 'request' ELSE 'other' END, '件名', '本文', $2,
			CASE WHEN $3 THEN now() END, CASE WHEN $3 THEN '返信' END)`, id, source, responded)
	return id
}

func TestAdminCounts(t *testing.T) {
	h := setup(t)
	if rec := doJSON(t, h, http.MethodGet, "/v1/admin/counts", "", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous %d %s", rec.Code, rec.Body.String())
	}
	user := token(t, uuid.New())
	if rec := doJSON(t, h, http.MethodGet, "/v1/me", user, nil); rec.Code != http.StatusOK {
		t.Fatalf("me %d", rec.Code)
	}
	if rec := doJSON(t, h, http.MethodGet, "/v1/admin/counts", user, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("non-admin %d %s", rec.Code, rec.Body.String())
	}
	admin := adminToken(t, h)
	if got := getAdminCounts(t, h, admin); got != (adminCountsView{}) {
		t.Fatalf("empty %+v", got)
	}

	// 通報は open だけ。対応済み（reviewed/actioned/dismissed）は数えない。
	open1 := seedAdminCountReport(t, "open")
	seedAdminCountReport(t, "open")
	for _, s := range []string{"reviewed", "actioned", "dismissed"} {
		seedAdminCountReport(t, s)
	}
	// 問い合わせ系は source 別に未返信だけ。
	seedAdminCountInquiry(t, "feedback", false)
	seedAdminCountInquiry(t, "feedback", false)
	seedAdminCountInquiry(t, "feedback", false)
	seedAdminCountInquiry(t, "feedback", true)
	contact := seedAdminCountInquiry(t, "contact", false)
	seedAdminCountInquiry(t, "contact", true)
	seedAdminCountInquiry(t, "product_request", true)

	want := adminCountsView{ReportsOpen: 2, FeedbackUnresponded: 3, ContactUnresponded: 1, RequestsUnresponded: 0}
	if got := getAdminCounts(t, h, admin); got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}

	// 通報の対応終了と応答の記録で減る。
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/reports/"+open1.String()+"/close", admin, nil); rec.Code != http.StatusOK {
		t.Fatalf("close %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/inquiries/"+contact.String()+"/response", admin, map[string]string{"response": "返信しました"}); rec.Code != http.StatusOK {
		t.Fatalf("respond %d %s", rec.Code, rec.Body.String())
	}
	want = adminCountsView{ReportsOpen: 1, FeedbackUnresponded: 3, ContactUnresponded: 0, RequestsUnresponded: 0}
	if got := getAdminCounts(t, h, admin); got != want {
		t.Fatalf("after actions got %+v, want %+v", got, want)
	}
}

// コーチタブの要対応（本体 #2385）：審査待ちの応募と承認待ちの価格申請を数える。
// 応募時の希望価格（source='coach_apply'）は価格申請側に二重に数えず、価格申請は申請直後から数える。
// 承認・見送りで減る。テスト間で DB を共有するので差分で確かめる。
func TestAdminCountsCoachPending(t *testing.T) {
	var deleted []string
	fakeInviteCloud(t, &deleted)
	h, _ := setupStripeConfig(t, nil)
	tadmin := adminToken(t, h)
	base := getAdminCounts(t, h, tadmin)
	expect := func(when string, apps, prices int64) {
		t.Helper()
		got := getAdminCounts(t, h, tadmin)
		if got.CoachApplicationsPending-base.CoachApplicationsPending != apps || got.CoachPricesPending-base.CoachPricesPending != prices {
			t.Fatalf("%s: apps %+d prices %+d, want %+d %+d", when,
				got.CoachApplicationsPending-base.CoachApplicationsPending, got.CoachPricesPending-base.CoachPricesPending, apps, prices)
		}
	}

	// 審査待ちの応募は1件として数え、その希望価格（coach_apply）は価格申請に数えない。
	applicant := uuid.New()
	if rec := applyCoach(t, h, token(t, applicant), coachApplicationBody()); rec.Code != http.StatusOK {
		t.Fatalf("apply %d %s", rec.Code, rec.Body.String())
	}
	actionSeed(t, `INSERT INTO coach_price_applications (id, coach_id, plan, price_yen, source, status)
		VALUES (gen_random_uuid(), $1, 'standard', 3000, 'coach_apply', 'pending')`, applicant)
	expect("after application", 1, 0)

	// 承認済みコーチの価格申請は、申請直後（通知の10分遅延の前）から数える。
	coach, tc := onDutyCoach(t, h, tadmin)
	if rec := doJSON(t, h, http.MethodPut, "/v1/coach/me/prices/standard", tc, map[string]any{"price_yen": 1500}); rec.Code != http.StatusOK {
		t.Fatalf("apply price %d %s", rec.Code, rec.Body.String())
	}
	expect("after price application", 1, 1)

	// 価格の承認で減る。
	var priceID string
	queryRowArgs(t, `SELECT id::text FROM coach_price_applications WHERE coach_id = $1 AND plan = 'standard' AND status = 'pending'`, []any{coach}, &priceID)
	approveCoachPrice(t, h, tadmin, priceID)
	expect("after price approval", 1, 0)
	// 招待で承認済みになったコーチの希望価格（coach_apply）も価格申請には数えない。
	body := inviteBody(signInvitePhoto(t, h, tadmin))
	body["desired_standard_price_yen"] = 3000
	invited := uuid.New()
	if rec := useInvite(t, h, token(t, invited), createInvite(t, h, tadmin, body)); rec.Code != http.StatusOK {
		t.Fatalf("use invite %d %s", rec.Code, rec.Body.String())
	}
	if n := scalar(t, `SELECT count(*) FROM coach_price_applications WHERE coach_id = $1 AND source = 'coach_apply' AND status = 'pending'`, invited); n != 1 {
		t.Fatalf("invite coach_apply price applications = %d, want 1", n)
	}
	expect("after invite", 1, 0)

	// 応募の見送りで減る。
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coach-applications/"+applicant.String()+"/reject", tadmin, nil); rec.Code != http.StatusOK {
		t.Fatalf("reject %d %s", rec.Code, rec.Body.String())
	}
	expect("after rejection", 0, 0)
}
