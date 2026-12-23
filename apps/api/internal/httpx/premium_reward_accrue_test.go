package httpx_test

// 本体 #2320：プレミアム返却時の報酬記録の自動計上（USD 注文のみ、基準額は注文のドル定価＝クーポン前）。

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
	"github.com/jackc/pgx/v5/pgxpool"
)

type usdPremiumRewardFixture struct {
	usdBlockFixture
}

// newUSDPremiumRewardFixture は KY 在住の利用者の、動画2本・クーポン付きの USD プレミアム注文を
// 支払い完了まで進め、コーチが回答を始めたところで返す。
func newUSDPremiumRewardFixture(t *testing.T) usdPremiumRewardFixture {
	t.Helper()
	return usdPremiumFixture(t, "", 20000, 0)
}

func usdPremiumFixture(t *testing.T, country string, cents int64, bps int) usdPremiumRewardFixture {
	t.Helper()
	fakeCoachingCloudinary(t)
	h, fake := setupStripeConfigWithProviders(t, func(cfg *config.Config) { cfg.USPurchaseEnabled = true; cfg.CoachingEnabled = true }, syntheticUSRates{}, syntheticTTM{})
	admin := adminToken(t, h)
	coach, coachTok := onDutyCoach(t, h, admin)
	seedUSDCheckoutPrices(t, coach)
	if country != "" {
		setCoachCountry(t, coach, country)
	}
	execSQLArgs(t, `UPDATE coach_base_prices SET amount_minor=$2 WHERE coach_id=$1 AND plan='premium'`, coach, cents)
	uid, tok := demoRequester(t, h, admin)
	registerTaxState(t, "KY")
	setTestResidence(t, uid, "US", "KY")
	setTestAdultAssessment(t, uid, "KY")
	seedUSConsents(t, uid)
	couponID := "premium-reward-" + uuid.NewString()
	execSQLArgs(t, `INSERT INTO commerce_coupons
		(coupon_id, owner_id, currency, face_minor, min_price_minor, expiry_months, balance_minor,
		 status, issued_at, available_at, expires_at)
		VALUES ($1, $2, 'USD', 650, 2000, 6, 650, 'available', now(), now(), now()+interval '6 months')`, couponID, uid)
	t.Cleanup(func() { execSQLArgs(t, `DELETE FROM commerce_coupons WHERE coupon_id=$1`, couponID) })
	body := addUSConsentBody(premiumBody(t, h, tok, coach, g("race", 1), g("start", 1)))
	if country != "" {
		body = withForeignConsent(body)
	}
	q := attachUSDQuote(t, h, tok, body, coach, "premium", "KY", true)
	if q.PriceCents != cents || q.CouponCents != 650 {
		t.Fatalf("quote %+v", q)
	}
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tok, body)
	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || rec.Code != http.StatusCreated {
		t.Fatalf("checkout %d %s: %v", rec.Code, rec.Body, err)
	}
	orderID := created.ID
	t.Cleanup(func() {
		execSQLArgs(t, `DELETE FROM coach_reward_records WHERE order_id=$1`, orderID)
		deleteOrderRecordForTest(t, orderID)
		execSQLArgs(t, `DELETE FROM review_requests WHERE id=$1`, orderID)
		execSQLArgs(t, `DELETE FROM commerce_us_checkouts WHERE order_id=$1`, orderID)
		execSQLArgs(t, `DELETE FROM commerce_orders WHERE order_id=$1`, orderID)
	})
	var session string
	queryRowArgs(t, `SELECT checkout_id FROM commerce_us_checkouts WHERE order_id=$1`, []any{orderID}, &session)
	x := usdPremiumRewardFixture{usdBlockFixture{h, fake, uid, tok, orderID, session, couponID, q.TotalCents, q.CouponCents, coach, coachTok, admin}}
	if bps != 0 {
		x.setTerms(t, bps)
	}
	x.complete(t, map[string]any{"country": "US", "state": "KY"})
	if n := scalar(t, `SELECT count(*) FROM review_requests WHERE id=$1`, orderID); n != 1 {
		t.Fatalf("request not created: %d", n)
	}
	premiumStart(t, h, coachTok, orderID)
	return x
}

func (x usdPremiumRewardFixture) setTerms(t *testing.T, rateBps int) {
	t.Helper()
	rec := doJSON(t, x.h, http.MethodPut, "/v1/admin/coaching/coaches/"+x.coach.String()+"/premium-terms", x.admin, map[string]any{
		"rate_bps": rateBps, "unit_allocation_fixed": true, "expiry_fixed": true,
		"refund_fixed": true, "quality_cancel_fixed": true, "confirmed_at": time.Now().UTC(),
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("premium terms %d %s", rec.Code, rec.Body)
	}
}

func (x usdPremiumRewardFixture) respond(t *testing.T) {
	t.Helper()
	rec := doJSON(t, x.h, http.MethodPost, "/v1/coaching/requests/"+x.orderID+"/response", x.coachTok, map[string]any{"sections": premiumSections(1, 2)})
	if rec.Code != http.StatusOK {
		t.Fatalf("return %d %s", rec.Code, rec.Body)
	}
}

type rewardRow struct {
	unitID, unitKind, currency string
	base, rate, reward         int64
}

func rewardRows(t *testing.T, orderID string) []rewardRow {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	rows, err := pool.Query(t.Context(), `SELECT unit_id, unit_kind, base_currency, base_amount_minor, rate_bps, reward_amount_minor
		FROM coach_reward_records WHERE order_id=$1 ORDER BY unit_id`, orderID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []rewardRow
	for rows.Next() {
		var r rewardRow
		if err := rows.Scan(&r.unitID, &r.unitKind, &r.currency, &r.base, &r.rate, &r.reward); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return &logs
}

// 返却で動画ごとの報酬記録ができ、額は登録率どおり（ドル定価 $200 を2本で配分、クーポンは差し引かない）。
// 手動 accrue に同じ内容を送り直しても記録は増えない（冪等）。
func TestPremiumReturnAutoAccruesUSDReward(t *testing.T) {
	x := newUSDPremiumRewardFixture(t)
	x.setTerms(t, 7000)
	logs := captureLogs(t)
	x.respond(t)
	got := rewardRows(t, x.orderID)
	want := []rewardRow{
		{x.orderID + ":group:1", "group", "USD", 10000, 7000, 7000},
		{x.orderID + ":group:2", "group", "USD", 10000, 7000, 7000},
	}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("reward rows %+v want %+v", got, want)
	}
	if strings.Contains(logs.String(), "premium_reward_auto_accrue_skipped") {
		t.Fatalf("unexpected skip log: %s", logs)
	}
	// 同じ内容の手動 accrue は既存記録を返すだけ。
	rec := doJSON(t, x.h, http.MethodPost, "/v1/admin/coaching/rewards/accrue", x.admin, map[string]any{
		"coach_id": x.coach, "order_id": x.orderID, "unit_id": x.orderID + ":group:1", "unit_kind": "group",
		"product": "premium", "base_currency": "USD", "base_amount_minor": 10000,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("manual replay %d %s", rec.Code, rec.Body)
	}
	if n := len(rewardRows(t, x.orderID)); n != 2 {
		t.Fatalf("rows after replay %d", n)
	}
}

// 確定条件が未登録なら記録は作らず、返却は成功し、注文・単位・理由がログに残る（利用者IDは出さない）。
func TestPremiumReturnAutoAccrueIneligibleLogs(t *testing.T) {
	x := newUSDPremiumRewardFixture(t)
	logs := captureLogs(t)
	x.respond(t)
	if rows := rewardRows(t, x.orderID); len(rows) != 0 {
		t.Fatalf("rows %+v", rows)
	}
	out := logs.String()
	for _, unit := range []string{":group:1", ":group:2"} {
		if !strings.Contains(out, "event=premium_reward_auto_accrue_skipped order="+x.orderID+" reason=ineligible unit="+x.orderID+unit) {
			t.Fatalf("missing ineligible log for %s: %s", unit, out)
		}
	}
	if strings.Contains(out, x.uid.String()) {
		t.Fatalf("user id leaked into log: %s", out)
	}
	var status string
	queryRowArgs(t, `SELECT status FROM review_requests WHERE id=$1`, []any{x.orderID}, &status)
	if status != "returned" {
		t.Fatalf("status %s", status)
	}
}

// 既存記録と額が食い違う単位は conflict としてログに残し、返却も他の単位の計上も止めない。
func TestPremiumReturnAutoAccrueConflictLogs(t *testing.T) {
	x := newUSDPremiumRewardFixture(t)
	x.setTerms(t, 7000)
	rec := doJSON(t, x.h, http.MethodPost, "/v1/admin/coaching/rewards/accrue", x.admin, map[string]any{
		"coach_id": x.coach, "order_id": x.orderID, "unit_id": x.orderID + ":group:1", "unit_kind": "group",
		"product": "premium", "base_currency": "USD", "base_amount_minor": 12345,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("manual accrue %d %s", rec.Code, rec.Body)
	}
	logs := captureLogs(t)
	x.respond(t)
	got := rewardRows(t, x.orderID)
	if len(got) != 2 || got[0].base != 12345 || got[1].base != 10000 || got[1].reward != 7000 {
		t.Fatalf("rows %+v", got)
	}
	if !strings.Contains(logs.String(), "order="+x.orderID+" reason=conflict unit="+x.orderID+":group:1") {
		t.Fatalf("missing conflict log: %s", logs)
	}
}

// 円のプレミアムは既存の国内報酬（coach_earnings）が記録するので、確定条件が登録済みでも自動計上しない。
func TestPremiumReturnJPYDoesNotAutoAccrue(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	coach, tc := onDutyCoach(t, h, admin)
	setPremiumPrice(t, coach, 8000)
	_, tu := demoRequester(t, h, admin)
	if rec := doJSON(t, h, http.MethodPut, "/v1/admin/coaching/coaches/"+coach.String()+"/premium-terms", admin, map[string]any{
		"rate_bps": 7000, "unit_allocation_fixed": true, "expiry_fixed": true,
		"refund_fixed": true, "quality_cancel_fixed": true, "confirmed_at": time.Now().UTC(),
	}); rec.Code != http.StatusOK {
		t.Fatalf("premium terms %d %s", rec.Code, rec.Body)
	}
	created := createPremium(t, h, tu, premiumBody(t, h, tu, coach, g("race", 1), g("start", 1)), "pi_card_premium_jpy_reward")
	premiumStart(t, h, tc, created.ID)
	logs := captureLogs(t)
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+created.ID+"/response", tc, map[string]any{"sections": premiumSections(1, 2)}); rec.Code != http.StatusOK {
		t.Fatalf("return %d %s", rec.Code, rec.Body)
	}
	if n := scalar(t, `SELECT count(*) FROM coach_reward_records WHERE order_id=$1`, created.ID); n != 0 {
		t.Fatalf("reward records for JPY order: %d", n)
	}
	if strings.Contains(logs.String(), "premium_reward_auto_accrue_skipped") {
		t.Fatalf("JPY order should not log: %s", logs)
	}
}
