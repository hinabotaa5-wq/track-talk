package httpx_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/baseprice"
	"github.com/hinata/track-talk/apps/api/internal/pricingrates"
	"github.com/hinata/track-talk/apps/api/migrations"
	"github.com/jackc/pgx/v5/pgxpool"
)

type basePriceCoachView struct {
	ReviewPrice       *int64                                `json:"review_price_yen"`
	StandardAvailable bool                                  `json:"standard_available"`
	Prices            map[string]map[string]baseprice.Quote `json:"prices"`
}

func readBasePriceCoach(t *testing.T, h http.Handler, id uuid.UUID) basePriceCoachView {
	t.Helper()
	rec := doJSON(t, h, http.MethodGet, "/v1/coaches/"+id.String(), "", nil)
	if rec.Code != 200 {
		t.Fatal(rec.Code, rec.Body.String())
	}
	var c basePriceCoachView
	if err := json.Unmarshal(rec.Body.Bytes(), &c); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestBasePriceApplicationApprovalRateChangeAndOrderSnapshot(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupCoachChoice(t)
	admin := adminToken(t, h)
	coach, tc := onDutyCoach(t, h, admin)
	// Isolate rate state, which is internal and not reset by profile truncation.
	execSQL(t, `UPDATE monthly_price_rate_state SET usd_jpy_micros=160000000,gbp_jpy_micros=210000000`)
	t.Cleanup(func() {
		execSQL(t, `UPDATE monthly_price_rate_state SET usd_jpy_micros=160000000,gbp_jpy_micros=210000000`)
	})
	athleteID, athlete := demoRequester(t, h, admin)
	coupon := grantTestCoupon(t, athleteID, "1 month")
	issuedAmount := couponAmount(t, coupon)
	before := chosenReview(t, h, athlete, coach.String(), "card", false)
	payChosenReview(t, h, before, "card")
	// Pending bases are not public. The old order's confirmed P never changes.
	rec := doJSON(t, h, http.MethodPut, "/v1/coach/me/prices/standard", tc, map[string]any{"base_currency": "GBP", "base_amount": "25"})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"currency":"GBP"`) {
		t.Fatal(rec.Code, rec.Body.String())
	}
	id := pendingPriceID(t, h, admin, coach, "standard")
	approveCoachPrice(t, h, admin, id)
	if got := readBasePriceCoach(t, h, coach).ReviewPrice; got == nil || *got != 1000 {
		t.Fatal("pending changed effective price", got)
	}
	returnReview(t, h, tc, before)
	if rec := tick(t, h, "tick-secret"); rec.Code != 200 {
		t.Fatal(rec.Code, rec.Body.String())
	}
	var currency string
	var amount int64
	queryRowArgs(t, `SELECT currency,amount_minor FROM coach_base_prices WHERE coach_id=$1 AND plan='standard'`, []any{coach}, &currency, &amount)
	if currency != "GBP" || amount != 2500 {
		t.Fatal(currency, amount)
	}
	c := readBasePriceCoach(t, h, coach)
	if c.Prices["standard"]["US"].Amount != 3300 || c.Prices["standard"]["JP"].Amount != 5300 {
		t.Fatal(c)
	}
	pool, err := pgxpool.New(context.Background(), testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	adoptedAt := time.Now().UTC().Truncate(time.Microsecond)
	if _, _, err := pricingrates.Run(context.Background(), pool, cm02RateSource{}, adoptedAt); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		execSQL(t, `TRUNCATE monthly_price_rate_records; UPDATE monthly_price_rate_state SET last_month=NULL`)
	})
	c = readBasePriceCoach(t, h, coach)
	quote := c.Prices["standard"]["US"]
	if quote.RateMonth == nil || *quote.RateMonth != pricingrates.Month(adoptedAt) || quote.RateEffectiveAt == nil || !quote.RateEffectiveAt.Equal(adoptedAt) {
		t.Fatal("missing rate application time", quote)
	}
	if c.Prices["standard"]["US"].Amount != 2600 || requestBasePrice(t, before) != 1000 {
		t.Fatal(c, "old P changed")
	}
	if couponAmount(t, coupon) != issuedAmount || couponStatus(t, coupon) != "unused" {
		t.Fatal("monthly rate update changed an issued coupon")
	}
	// Same approximate yen value must not erase a newly submitted base amount.
	rec = doJSON(t, h, http.MethodPut, "/v1/coach/me/prices/standard", tc, map[string]any{"base_currency": "USD", "base_amount": "26.50"})
	if rec.Code != 200 {
		t.Fatal(rec.Code, rec.Body.String())
	}
	approveCoachPrice(t, h, admin, pendingPriceID(t, h, admin, coach, "standard"))
	c = readBasePriceCoach(t, h, coach)
	if c.Prices["standard"]["US"].Amount != 2650 {
		t.Fatal("base currency rounded", c)
	}
}

func TestBasePriceUnavailableCoachCannotPurchase(t *testing.T) {
	h, _ := setupCoachChoice(t)
	admin := adminToken(t, h)
	coach, tc := onDutyCoach(t, h, admin)
	execSQLArgs(t, `DELETE FROM coach_prices WHERE coach_id=$1`, coach)
	// 有効価格が無いコーチは公開表示に出ない（本体 #1895）。
	if rec := doJSON(t, h, http.MethodGet, "/v1/coaches/"+coach.String(), "", nil); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "coach_not_public") {
		t.Fatal("price-unconfirmed coach is public", rec.Code, rec.Body.String())
	}
	_, athlete := demoRequester(t, h, admin)
	body := reviewBodyFor(t, h, athlete)
	body["requested_coach_id"] = coach.String()
	rec := createReviewWith(t, h, athlete, "card", body)
	if rec.Code != 422 || !strings.Contains(rec.Body.String(), "価格未確定") {
		t.Fatal("unconfirmed coach sold", rec.Code, rec.Body.String())
	}
	var duty bool
	queryRowArgs(t, `SELECT on_duty FROM coach_profiles WHERE profile_id=$1`, []any{coach}, &duty)
	if !duty {
		t.Fatal("price must not become a launch/availability gate")
	}
	// Coach can independently confirm the price later.
	rec = doJSON(t, h, http.MethodPut, "/v1/coach/me/prices/standard", tc, map[string]any{"base_currency": "USD", "base_amount": "5"})
	if rec.Code != 200 {
		t.Fatal(rec.Code, rec.Body.String())
	}
	approveCoachPrice(t, h, admin, pendingPriceID(t, h, admin, coach, "standard"))
	if !readBasePriceCoach(t, h, coach).StandardAvailable {
		t.Fatal("confirmed price unavailable")
	}
}

func TestBasePriceUnifiedFloorForBothPlans(t *testing.T) {
	h, _ := setupCoachChoice(t)
	admin := adminToken(t, h)
	coach, tc := onDutyCoach(t, h, admin)
	for _, plan := range []string{"standard", "premium"} {
		for _, currency := range []string{"JPY", "USD", "GBP"} {
			for _, text := range []string{"0", "0.01", "4.99", "499"} {
				if currency != "JPY" && text == "499" {
					continue
				}
				rec := doJSON(t, h, http.MethodPut, "/v1/coach/me/prices/"+plan, tc, map[string]any{"base_currency": currency, "base_amount": text})
				if rec.Code != 422 {
					t.Fatal(plan, currency, text, rec.Code, rec.Body.String())
				}
			}
			text := "5"
			if currency == "JPY" {
				text = "500"
			}
			rec := doJSON(t, h, http.MethodPut, "/v1/coach/me/prices/"+plan, tc, map[string]any{"base_currency": currency, "base_amount": text})
			if rec.Code != 200 {
				t.Fatal(plan, currency, text, rec.Code, rec.Body.String())
			}
			approveCoachPrice(t, h, admin, pendingPriceID(t, h, admin, coach, plan))
			for _, q := range readBasePriceCoach(t, h, coach).Prices[plan] {
				if !q.Available || q.Amount/7 == 0 {
					t.Fatal(q)
				}
			}
		}
	}
	for _, body := range []map[string]any{{"base_currency": "CAD", "base_amount": "50"}, {"base_currency": "USD", "base_amount": "5.001"}, {"base_currency": "USD", "base_amount": "5", "price_yen": 500}} {
		rec := doJSON(t, h, http.MethodPut, "/v1/coach/me/prices/premium", tc, body)
		if rec.Code != 422 {
			t.Fatal(body, rec.Code, rec.Body.String())
		}
	}
}

func TestElliotExceptionEndsPermanentlyWithRecordedRate(t *testing.T) {
	h, _ := setupCoachChoice(t)
	admin := adminToken(t, h)
	coach, tc := onDutyCoach(t, h, admin)
	execSQL(t, `UPDATE monthly_price_rate_state SET usd_jpy_micros=160000000,gbp_jpy_micros=210000000`)
	t.Cleanup(func() {
		execSQL(t, `UPDATE monthly_price_rate_state SET usd_jpy_micros=160000000,gbp_jpy_micros=210000000`)
	})
	rec := doJSON(t, h, http.MethodPut, "/v1/coach/me/prices/standard", tc, map[string]any{"base_currency": "GBP", "base_amount": "25"})
	if rec.Code != 200 {
		t.Fatal(rec.Code, rec.Body.String())
	}
	approveCoachPrice(t, h, admin, pendingPriceID(t, h, admin, coach, "standard"))
	execSQLArgs(t, `INSERT INTO coach_price_exceptions VALUES('elliot_initial_jpy',$1,'JP','standard',5250,NULL)`, coach)
	c := readBasePriceCoach(t, h, coach)
	if c.Prices["standard"]["JP"].Amount != 5250 || c.Prices["standard"]["US"].Amount != 3300 {
		t.Fatal(c)
	}
	execSQL(t, `BEGIN; UPDATE monthly_price_rate_state SET gbp_jpy_micros=220000000; ROLLBACK;`)
	if readBasePriceCoach(t, h, coach).Prices["standard"]["JP"].Amount != 5250 {
		t.Fatal("rolled-back rate ended exception")
	}
	execSQL(t, `UPDATE monthly_price_rate_state SET usd_jpy_micros=161000000`)
	if readBasePriceCoach(t, h, coach).Prices["standard"]["JP"].Amount != 5250 {
		t.Fatal("USD-only rate update ended exception")
	}
	execSQL(t, `UPDATE monthly_price_rate_state SET gbp_jpy_micros=220000000`)
	var ended time.Time
	queryRowArgs(t, `SELECT ended_at FROM coach_price_exceptions WHERE coach_id=$1`, []any{coach}, &ended)
	if ended.IsZero() {
		t.Fatal("no persistent end")
	}
	execSQL(t, `UPDATE monthly_price_rate_state SET gbp_jpy_micros=210000000`)
	if readBasePriceCoach(t, h, coach).Prices["standard"]["JP"].Amount != 5300 {
		t.Fatal("exception revived")
	}
	var same time.Time
	queryRowArgs(t, `SELECT ended_at FROM coach_price_exceptions WHERE coach_id=$1`, []any{coach}, &same)
	if !same.Equal(ended) {
		t.Fatal("end timestamp changed")
	}
}

func TestInviteKeepsBaseCurrencyThroughAcceptance(t *testing.T) {
	var deleted []string
	fakeInviteCloud(t, &deleted)
	h := setup(t)
	admin := adminToken(t, h)
	body := inviteBody(signInvitePhoto(t, h, admin))
	body["base_prices"] = map[string]any{"standard": baseprice.Price{Currency: "GBP", Amount: 2500}, "premium": baseprice.Price{Currency: "USD", Amount: 500}}
	code := createInvite(t, h, admin, body)
	user := uuid.New()
	tok := token(t, user)
	if rec := useInvite(t, h, tok, code); rec.Code != 200 {
		t.Fatal(rec.Code, rec.Body.String())
	}
	for _, plan := range []string{"standard", "premium"} {
		id := pendingPriceID(t, h, admin, user, plan)
		var currency string
		var amount int64
		queryRowArgs(t, `SELECT currency,amount_minor FROM coach_base_price_applications WHERE application_id=$1`, []any{id}, &currency, &amount)
		if (plan == "standard" && (currency != "GBP" || amount != 2500)) || (plan == "premium" && (currency != "USD" || amount != 500)) {
			t.Fatal(plan, currency, amount)
		}
	}
}

func TestBasePriceMigrationInitialValuesAndUnconfirmedCoaches(t *testing.T) {
	h, _ := setupCoachChoice(t)
	admin := adminToken(t, h)
	execSQL(t, `UPDATE monthly_price_rate_state SET usd_jpy_micros=160000000,gbp_jpy_micros=210000000`)
	cases := []struct {
		name, currency string
		amount         int64
	}{
		{"松尾祐輝", "JPY", 1000}, {"Glenn Smith", "USD", 5000}, {"Cravon Gillespie", "USD", 5000},
		{"Elliot Jones", "GBP", 2500}, {"Marcellus Example", "USD", 2000}, {"Nigel Example", "", 0}, {"黒木テスト", "", 0},
	}
	ids := make([]uuid.UUID, len(cases))
	for i, c := range cases {
		id, _ := onDutyCoach(t, h, admin)
		ids[i] = id
		execSQLArgs(t, `UPDATE coach_profiles SET name=$2 WHERE profile_id=$1`, id, c.name)
	}
	// Apply the actual checked-in SQL to an existing schema containing legacy yen
	// rows, then verify exact bases, one exception and no default for unknown prices.
	for _, direction := range []string{"down", "up"} {
		sql, err := migrations.FS.ReadFile("000238_coach_base_prices." + direction + ".sql")
		if err != nil {
			t.Fatal(err)
		}
		execSQL(t, string(sql))
	}
	for i, c := range cases {
		var count int
		queryRowArgs(t, `SELECT count(*) FROM coach_base_prices WHERE coach_id=$1`, []any{ids[i]}, &count)
		if c.currency == "" {
			if count != 0 {
				t.Fatal("unconfirmed price invented", c.name)
			}
			continue
		}
		var currency string
		var amount int64
		queryRowArgs(t, `SELECT currency,amount_minor FROM coach_base_prices WHERE coach_id=$1 AND plan='standard'`, []any{ids[i]}, &currency, &amount)
		if currency != c.currency || amount != c.amount {
			t.Fatal(c, currency, amount)
		}
	}
	var count int
	queryRowArgs(t, `SELECT count(*) FROM coach_price_exceptions WHERE coach_id=$1 AND ended_at IS NULL`, []any{ids[3]}, &count)
	if count != 1 {
		t.Fatal("Elliot exception not seeded")
	}
	queryRowArgs(t, `SELECT count(*) FROM pg_class WHERE relname IN ('coach_base_prices','coach_base_price_applications','coach_invite_base_prices','coach_price_exceptions') AND relrowsecurity`, nil, &count)
	if count != 4 {
		t.Fatal("RLS missing")
	}
	if q := readBasePriceCoach(t, h, ids[0]).Prices["standard"]["US"]; q.Amount != 650 {
		t.Fatal("Matsuo initial tie", q)
	}
}

// The real CM-01 transaction is exercised with an offline official-source-shaped observation.
type cm02RateSource struct{}

func (cm02RateSource) Fetch(_ context.Context, pair pricingrates.Pair, now time.Time) pricingrates.Observation {
	o := pricingrates.Observation{Pair: pair, FetchedAt: now, ReferenceDate: now.Format("2006-01-02"), Source: pricingrates.USDSource, Value: "200"}
	if pair == pricingrates.GBPJPY {
		o.Source = pricingrates.GBPSource
		o.Value = "210"
		o.ApplicableMonth = pricingrates.Month(now)
	}
	return o
}
