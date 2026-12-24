package httpx_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
)

// アカウント退会で coach_id が外れた未送金報酬は、通常の期限超過と分けて
// 見回りと管理画面に出し、外部送金の記録で精算済みにできる。
func TestWithdrawnCoachUnpaidPayoutVisibilityAndSettlement(t *testing.T) {
	now := time.Date(2027, 3, 16, 3, 0, 0, 0, time.UTC)
	h, _ := setupStripeConfig(t, func(c *config.Config) {
		c.SecurityCheckSecret = "overdue-check"
		c.Clock = func() time.Time { return now }
	})
	admin := adminToken(t, h)
	execSQLArgs(t, `DELETE FROM coach_earnings`)
	execSQLArgs(t, `DELETE FROM coach_payouts`)

	// 存続コーチの通常の期限超過（回帰）。
	jp, _ := settlementCoach(t, h, "approved", "JP")
	execSQLArgs(t, `UPDATE coach_earnings SET confirmed_at=$2 WHERE id=$1`,
		settlementEarning(t, jp, 1000), time.Date(2027, 1, 20, 0, 0, 0, 0, time.UTC))

	// 退会済み（coach_id が外れた）未紐づけ報酬と、失敗した送金に紐づいた報酬。元のコーチのキーが残っている（#2406）。
	former := uuid.New()
	withdrawnEarning := uuid.New()
	execSQLArgs(t, `INSERT INTO coach_earnings (id,coach_id,source,gross_yen,share_percent,amount_yen,confirmed_at,former_coach_id)
		VALUES ($1,NULL,'refund_compensation',2000,100,2000,$2,$3)`, withdrawnEarning, now.AddDate(0, 0, -31), former)
	failedPayout := uuid.New()
	execSQLArgs(t, `INSERT INTO coach_payouts (id,coach_id,month,amount_yen,status,failure,former_coach_id)
		VALUES ($1,NULL,CURRENT_DATE,500,'failed','account gone',$2)`, failedPayout, former)
	execSQLArgs(t, `INSERT INTO coach_earnings (id,coach_id,source,gross_yen,share_percent,amount_yen,confirmed_at,payout_id,former_coach_id)
		VALUES (gen_random_uuid(),NULL,'refund_compensation',500,100,500,$1,$2,$3)`, now.AddDate(0, 0, -40), failedPayout, former)

	check := func() []struct {
		Domestic  bool  `json:"domestic"`
		Withdrawn bool  `json:"withdrawn"`
		Coaches   int64 `json:"coaches"`
		Earnings  int64 `json:"earnings"`
		AmountYen int64 `json:"amount_yen"`
	} {
		req := httptest.NewRequest(http.MethodPost, "/internal/security/check", nil)
		req.Header.Set("X-Security-Check-Secret", "overdue-check")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var out struct {
			Overdue []struct {
				Domestic  bool  `json:"domestic"`
				Withdrawn bool  `json:"withdrawn"`
				Coaches   int64 `json:"coaches"`
				Earnings  int64 `json:"earnings"`
				AmountYen int64 `json:"amount_yen"`
			} `json:"overdue_payouts"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("check %d %s %v", rec.Code, rec.Body.String(), err)
		}
		return out.Overdue
	}
	groups := check()
	var sawDomestic, sawWithdrawn bool
	for _, g := range groups {
		if g.Domestic && !g.Withdrawn && g.Earnings == 1 && g.AmountYen == 1000 {
			sawDomestic = true
		}
		// 退会済みでも元のコーチが分かれば人数に数える（#2406。以前は coach_id が NULL で常に0人だった）。
		if g.Withdrawn && g.Coaches == 1 && g.Earnings == 2 && g.AmountYen == 2500 {
			sawWithdrawn = true
		}
	}
	if !sawDomestic || !sawWithdrawn {
		t.Fatalf("overdue groups %+v", groups)
	}

	// 管理画面の集計に出る。
	rec := doJSON(t, h, http.MethodGet, adminPayoutsPath, admin, nil)
	var adminOut struct {
		Withdrawn struct {
			Earnings      int64 `json:"earnings"`
			UnpaidYen     int64 `json:"unpaid_yen"`
			SettleableYen int64 `json:"settleable_yen"`
			OpenPayoutYen int64 `json:"open_payout_yen"`
		} `json:"withdrawn_unpaid"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &adminOut); rec.Code != http.StatusOK || err != nil {
		t.Fatalf("admin payouts %d %s %v", rec.Code, rec.Body.String(), err)
	}
	if w := adminOut.Withdrawn; w.Earnings != 1 || w.UnpaidYen != 2000 || w.SettleableYen != 2000 || w.OpenPayoutYen != 500 {
		t.Fatalf("withdrawn summary %+v", w)
	}

	// 参照番号なし・金額違いでは精算済みにしない。
	if rec := doJSON(t, h, http.MethodPost, adminPayoutsPath+"/withdrawn-manual", admin,
		map[string]any{"former_coach_id": former, "expected_unpaid_yen": 2500}); rec.Code != http.StatusBadRequest {
		t.Fatalf("no reference %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, adminPayoutsPath+"/withdrawn-manual", admin,
		map[string]any{"former_coach_id": former, "expected_unpaid_yen": 999, "external_reference": "bank-1"}); rec.Code != http.StatusConflict {
		t.Fatalf("amount mismatch %d %s", rec.Code, rec.Body.String())
	}

	// 外部送金を記録すると精算済みになり、期限超過から消える。
	if rec := doJSON(t, h, http.MethodPost, adminPayoutsPath+"/withdrawn-manual", admin,
		map[string]any{"former_coach_id": former, "expected_unpaid_yen": 2500, "external_reference": "bank-1"}); rec.Code != http.StatusCreated {
		t.Fatalf("record %d %s", rec.Code, rec.Body.String())
	}
	for _, g := range check() {
		if g.Withdrawn {
			t.Fatalf("withdrawn overdue remains %+v", g)
		}
	}
	var status, method string
	queryRowArgs(t, `SELECT status, method FROM coach_payouts WHERE id=$1`, []any{failedPayout}, &status, &method)
	if status != "paid" || method != "manual" {
		t.Fatalf("failed payout settled as %s/%s", status, method)
	}
}
