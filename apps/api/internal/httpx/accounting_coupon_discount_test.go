package httpx_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
)

// #2152 テスト6: 月次集計のクーポン使用・戻しは固定額クーポンの注文だけを数え、
// 率クーポン・紹介コード割引（クーポンなし）の注文と戻しは入れない。
// 他テストと混ざらないよう集計期間は 2019-07 を使う。
func TestAdminAccountingCouponExcludesDiscountOrders(t *testing.T) {
	h := setup(t)
	_, tadmin := auditAdmin(t, h)
	contracted := time.Date(2019, 7, 10, 12, 0, 0, 0, time.FixedZone("JST", 9*60*60))
	pctCoupon := "acct-pct-" + uuid.NewString()
	execSQLArgs(t, `INSERT INTO commerce_coupons
		(coupon_id, owner_id, currency, face_minor, min_price_minor, discount_percent, expiry_months, balance_minor,
		 status, issued_at, available_at, expires_at)
		VALUES ($1, $2, 'USD', 0, 0, 20, 6, 0, 'used', now(), now(), now()+interval '6 months')`, pctCoupon, uuid.New())
	t.Cleanup(func() { execSQLArgs(t, `DELETE FROM commerce_coupons WHERE coupon_id=$1`, pctCoupon) })
	type order struct {
		id       string
		couponID any
		kind     string
	}
	orders := []order{
		{"acct-fixed-" + uuid.NewString(), "acct-fixed-coupon-" + uuid.NewString(), "coupon"},
		{"acct-pct-" + uuid.NewString(), pctCoupon, "coupon"},
		{"acct-ref-" + uuid.NewString(), nil, "referral_code"},
	}
	for _, o := range orders {
		execSQLArgs(t, `INSERT INTO order_records
			(order_id, user_id, coach_id, product, contracted_at, declared_country,
			 declared_state, billing_state, currency, price_minor, coupon_minor,
			 tax_minor, charged_minor, coupon_id, payment_id, status, retain_until, discount_kind)
			VALUES ($1, $2, $3, 'standard', $4, 'US', 'CA', 'CA', 'USD',
			        10000, 1000, 720, 9720, $5, $6, 'paid', '2033-01-01', $7)`,
			o.id, uuid.New(), uuid.New(), contracted, o.couponID, "pi_acct_"+uuid.NewString(), o.kind)
		execSQLArgs(t, `INSERT INTO order_record_events
			(order_id, kind, occurred_at, currency, amount_minor, ttm_rate_micros, rate_source, jpy_amount)
			VALUES ($1, 'coupon_return', $2, 'USD', 1000, 150000000, 'ttm', 150000)`, o.id, contracted)
		id := o.id
		t.Cleanup(func() { deleteOrderRecordForTest(t, id) })
	}
	rec := doJSON(t, h, http.MethodGet, "/v1/admin/accounting/summary?period=2019-07", tadmin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("summary %d %s", rec.Code, rec.Body.String())
	}
	var summary struct {
		Currencies []struct {
			Currency    string `json:"currency"`
			CouponMinor int64  `json:"coupon_minor"`
			Coupon      struct {
				UsedMinor     int64 `json:"used_minor"`
				ReturnedMinor int64 `json:"returned_minor"`
			} `json:"coupon"`
		} `json:"currencies"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &summary); err != nil {
		t.Fatal(err)
	}
	for _, cs := range summary.Currencies {
		if cs.Currency != "USD" {
			continue
		}
		if cs.Coupon.UsedMinor != 1000 || cs.Coupon.ReturnedMinor != 1000 {
			t.Fatalf("coupon used=%d returned=%d, want fixed-coupon only 1000/1000", cs.Coupon.UsedMinor, cs.Coupon.ReturnedMinor)
		}
		return
	}
	t.Fatalf("no USD summary: %s", rec.Body.String())
}
