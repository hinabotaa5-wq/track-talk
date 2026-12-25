package httpx_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
)

// #2491：月次集計で、円のクーポン（coaching_coupons）の使用を使った月の used に入れ、導出残高から引く。
// 率クーポン（額面0）は入れない。他テストと混ざらないよう集計期間は 2019-08 を使う。
func TestAdminAccountingJPYCouponUsed(t *testing.T) {
	h := setup(t)
	_, tadmin := auditAdmin(t, h)
	usedAt := time.Date(2019, 8, 12, 12, 0, 0, 0, time.FixedZone("JST", 9*60*60))
	owner := uuid.New()
	execSQLArgs(t, `INSERT INTO profiles(id) VALUES ($1)`, owner)
	fixed, pct, unused := uuid.New(), uuid.New(), uuid.New()
	execSQLArgs(t, `INSERT INTO coaching_coupons (id, owner_id, source, amount_yen, status, granted_at, expires_at, used_at)
		VALUES ($1, $4, 'referral', 2000, 'used', $5, $5::timestamptz + interval '6 months', $5::timestamptz + interval '1 day'),
		       ($2, $4, 'referral', 0, 'used', $5, $5::timestamptz + interval '6 months', $5::timestamptz + interval '1 day'),
		       ($3, $4, 'referral', 2000, 'unused', $5, $5::timestamptz + interval '6 months', NULL)`,
		fixed, pct, unused, owner, usedAt.AddDate(0, 0, -1))
	execSQLArgs(t, `UPDATE coaching_coupons SET discount_percent=20 WHERE id=$1`, pct)
	t.Cleanup(func() { execSQLArgs(t, `DELETE FROM coaching_coupons WHERE owner_id=$1`, owner) })

	rec := doJSON(t, h, http.MethodGet, "/v1/admin/accounting/summary?period=2019-08", tadmin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("summary %d %s", rec.Code, rec.Body.String())
	}
	var summary struct {
		Currencies []struct {
			Currency string `json:"currency"`
			Coupon   struct {
				ActivatedMinor int64 `json:"activated_minor"`
				UsedMinor      int64 `json:"used_minor"`
			} `json:"coupon"`
		} `json:"currencies"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &summary); err != nil {
		t.Fatal(err)
	}
	for _, cs := range summary.Currencies {
		if cs.Currency != "JPY" {
			continue
		}
		if cs.Coupon.ActivatedMinor != 4000 || cs.Coupon.UsedMinor != 2000 {
			t.Fatalf("JPY coupon activated=%d used=%d, want 4000/2000 (fixed coupon only)", cs.Coupon.ActivatedMinor, cs.Coupon.UsedMinor)
		}
		return
	}
	t.Fatalf("no JPY summary: %s", rec.Body.String())
}
