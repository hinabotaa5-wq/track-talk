package accounting

import (
	"strings"
	"testing"
	"time"
)

func jst(y int, m time.Month, d, hh, mm, ss int) time.Time {
	return time.Date(y, m, d, hh, mm, ss, 0, JST)
}

func TestParsePeriodBoundaries(t *testing.T) {
	dec, err := ParsePeriod("2026-12")
	if err != nil {
		t.Fatal(err)
	}
	// JST 月末 23:59:59 は当月、翌月 00:00:00 JST（UTC では前月）は翌月。
	if !dec.contains(jst(2026, 12, 31, 23, 59, 59)) {
		t.Fatal("month end JST must be inside")
	}
	if dec.contains(jst(2027, 1, 1, 0, 0, 0)) {
		t.Fatal("next month JST midnight must be outside")
	}
	// UTC 2026-12-31 15:00 = JST 2027-01-01 00:00 は12月に入らない。
	if dec.contains(time.Date(2026, 12, 31, 15, 0, 0, 0, time.UTC)) {
		t.Fatal("UTC instant at JST new year must be outside December")
	}
	year, err := ParsePeriod("2028")
	if err != nil {
		t.Fatal(err)
	}
	if !year.contains(jst(2028, 2, 29, 12, 0, 0)) || year.contains(jst(2029, 1, 1, 0, 0, 0)) {
		t.Fatal("leap year calendar boundary wrong")
	}
	feb, err := ParsePeriod("2028-02")
	if err != nil {
		t.Fatal(err)
	}
	if feb.End != jst(2028, 3, 1, 0, 0, 0) {
		t.Fatalf("leap Feb end = %v", feb.End)
	}
	for _, bad := range []string{"", "2026-13", "2026-1", "26-12", "2026/12"} {
		if _, err := ParsePeriod(bad); err == nil {
			t.Fatalf("ParsePeriod(%q) must fail", bad)
		}
	}
}

// 合成フィクスチャ: プレミアム複数単位が月をまたぎ、部分返金・
// chargeback・クーポン・手数料・報酬・為替差損益（損益両方向）を含む。
func TestSummarizeMonthly(t *testing.T) {
	period, _ := ParsePeriod("2026-12")
	contracted := jst(2026, 11, 20, 10, 0, 0)
	recog := jst(2026, 12, 5, 10, 0, 0)
	refunded := jst(2026, 12, 10, 10, 0, 0)
	in := Input{
		Period: period,
		Orders: []Order{
			{OrderID: "o1", CoachID: "c1", Product: "premium", ContractedAt: contracted,
				Country: "US", DeclaredState: "CA", BillingState: "NV", Currency: "USD",
				PriceMinor: 10000, CouponMinor: 1000, TaxMinor: 720, ChargedMinor: 9720,
				Status: "partially_refunded"},
			{OrderID: "o2", CoachID: "c1", Product: "standard", ContractedAt: jst(2026, 12, 2, 9, 0, 0),
				Country: "US", DeclaredState: "CA", BillingState: "CA", Currency: "USD",
				PriceMinor: 5000, CouponMinor: 5000, TaxMinor: 0, ChargedMinor: 0,
				Status: "paid"},
			{OrderID: "o3", CoachID: "c2", Product: "standard", ContractedAt: jst(2026, 12, 3, 9, 0, 0),
				Country: "JP", Currency: "JPY", PriceMinor: 1000, ChargedMinor: 1000,
				Status: "paid"},
			{OrderID: "t1", ContractedAt: jst(2026, 12, 3, 9, 0, 0), Country: "US",
				DeclaredState: "CA", Currency: "USD", PriceMinor: 9999,
				ChargedMinor: 9999, Status: "paid", IsTest: true},
		},
		Units: []Unit{
			// o1: P-C=9000 を 6000/3000 に配分。6000 は12月提供、
			// 3000 は未提供のまま12月返金（前受取崩し）。
			{OrderID: "o1", Currency: "USD", AllocationMinor: 6000, Status: "delivered",
				ContractedAt: contracted, RecognizedAt: &recog},
			{OrderID: "o1", Currency: "USD", AllocationMinor: 3000, Status: "refunded",
				ContractedAt: contracted, RefundedAt: &refunded},
			{OrderID: "o2", Currency: "USD", AllocationMinor: 0, Status: "pending",
				ContractedAt: jst(2026, 12, 2, 9, 0, 0)},
		},
		Events: []Event{
			{OrderID: "o1", Kind: "payment", OccurredAt: contracted, Currency: "USD",
				AmountMinor: 9720, JPYAmount: 1458000, Sign: 1, StripeObjectID: "pi_1"},
			{OrderID: "o1", Kind: "delivery", OccurredAt: recog, Currency: "USD",
				AmountMinor: 6000, JPYAmount: 900000, Sign: 1},
			{OrderID: "o1", Kind: "refund", OccurredAt: refunded, Currency: "USD",
				AmountMinor: 3240, JPYAmount: 486000, Sign: 1, StripeObjectID: "re_1"},
			{OrderID: "o1", Kind: "coupon_return", OccurredAt: refunded, Currency: "USD",
				AmountMinor: 333, JPYAmount: 49950, Sign: 1},
			{OrderID: "o1", Kind: "tax_adjustment", OccurredAt: refunded, Currency: "USD",
				AmountMinor: 240, JPYAmount: 36000, Sign: 1},
			{OrderID: "o1", Kind: "chargeback", OccurredAt: jst(2026, 12, 15, 0, 0, 0),
				Currency: "USD", AmountMinor: 1000, JPYAmount: 150000, Sign: 1,
				StripeObjectID: "dp_1"},
			{OrderID: "o1", Kind: "stripe_fee", OccurredAt: contracted, Currency: "USD",
				AmountMinor: 312, JPYAmount: 46800, Sign: 1, StripeObjectID: "ch_1"},
			{OrderID: "o1", Kind: "coach_reward", OccurredAt: recog, Currency: "USD",
				AmountMinor: 4200, JPYAmount: 630000, Sign: 1, CoachID: "c1"},
			{OrderID: "o1", Kind: "payout", OccurredAt: jst(2026, 12, 20, 0, 0, 0),
				Currency: "USD", AmountMinor: 4200, JPYAmount: 630000, Sign: 1, CoachID: "c1"},
			{OrderID: "o1", Kind: "fx_difference", OccurredAt: jst(2026, 12, 20, 0, 0, 0),
				Currency: "USD", AmountMinor: 100, JPYAmount: 15000, Sign: 1},
			{OrderID: "o1", Kind: "fx_difference", OccurredAt: jst(2026, 12, 21, 0, 0, 0),
				Currency: "USD", AmountMinor: 40, JPYAmount: 6000, Sign: -1},
			{OrderID: "o3", Kind: "payment", OccurredAt: jst(2026, 12, 3, 9, 0, 0),
				Currency: "JPY", AmountMinor: 1000, JPYAmount: 1000, Sign: 1},
		},
		CouponFlows: []CouponFlow{
			{Kind: "issued", Currency: "USD", AmountMinor: 1000, OccurredAt: jst(2026, 11, 1, 0, 0, 0)},
			{Kind: "activated", Currency: "USD", AmountMinor: 1000, OccurredAt: jst(2026, 11, 2, 0, 0, 0)},
			{Kind: "activated", Currency: "USD", AmountMinor: 5000, OccurredAt: jst(2026, 11, 2, 0, 0, 0)},
			{Kind: "expired", Currency: "USD", AmountMinor: 700, OccurredAt: jst(2026, 12, 8, 0, 0, 0)},
			{Kind: "activated", Currency: "USD", AmountMinor: 700, OccurredAt: jst(2026, 6, 8, 0, 0, 0)},
		},
		CouponCurrentBalance: map[string]int64{"USD": 333},
	}
	sum := Summarize(in)
	if sum.TestOrders.OrderCount != 1 || sum.TestOrders.ChargedMinor != 9999 {
		t.Fatalf("test orders = %+v", sum.TestOrders)
	}
	var usd, jpy *CurrencySummary
	for i := range sum.Currencies {
		switch sum.Currencies[i].Currency {
		case "USD":
			usd = &sum.Currencies[i]
		case "JPY":
			jpy = &sum.Currencies[i]
		}
	}
	if usd == nil || jpy == nil {
		t.Fatalf("currencies = %+v", sum.Currencies)
	}
	// 期間内契約は o2 のみ（o1 は11月、テスト注文は除外）。
	if usd.OrderCount != 1 || usd.PriceMinor != 5000 || usd.CouponMinor != 5000 {
		t.Fatalf("usd orders = %+v", usd)
	}
	// 前受: 期首9000 + 増加0 - 認識6000 - 返金取崩し3000 = 期末0。
	d := usd.Deferred
	if d.OpeningMinor != 9000 || d.IncreaseMinor != 0 || d.RecognizedMinor != 6000 ||
		d.RefundDrawdownMinor != 3000 || d.ClosingMinor != 0 {
		t.Fatalf("deferred = %+v", d)
	}
	if d.OpeningMinor+d.IncreaseMinor-d.RecognizedMinor-d.RefundDrawdownMinor != d.ClosingMinor {
		t.Fatal("deferred identity broken")
	}
	if usd.SalesRecognizedMinor != 6000 || usd.SalesNetMinor != 6000 {
		t.Fatalf("sales = %d/%d", usd.SalesRecognizedMinor, usd.SalesNetMinor)
	}
	// 為替差損益は符号つき: 100-40=60、円換算は記録済み合計 15000-6000。
	fx := usd.Events["fx_difference"]
	if fx.AmountMinor != 60 || fx.JPYAmount != 9000 || fx.Count != 2 {
		t.Fatalf("fx = %+v", fx)
	}
	// 税預り金期末 = 720 - 240 = 480。
	if usd.TaxPayable.ClosingMinor != 480 || usd.TaxPayable.AdjustedMinor != 240 {
		t.Fatalf("tax payable = %+v", usd.TaxPayable)
	}
	// クーポン負債期末導出 = 活性化(1000+5000+700) - 使用(1000+5000)
	// + 戻し333 - 失効700 = 333。現在残高と一致する。
	if usd.Coupon.ClosingDerivedMinor != 333 || usd.Coupon.ExpiredMinor != 700 ||
		usd.Coupon.UsedMinor != 5000 || usd.Coupon.ReturnedMinor != 333 {
		t.Fatalf("coupon = %+v", usd.Coupon)
	}
	if usd.CoachRewardMinor != 4200 || usd.PayoutMinor != 4200 ||
		usd.CoachUnpaidClosingMinor != 0 {
		t.Fatalf("coach = %+v", usd)
	}
	if jpy.OrderCount != 1 || jpy.ChargedMinor != 1000 ||
		jpy.Events["payment"].JPYAmount != 1000 {
		t.Fatalf("jpy = %+v", jpy)
	}
	// 州別: 申告CAは o2（クーポン全額充当でも件数算入）。請求NVは
	// 期間内契約が無いので出ない。テスト注文は混入しない。
	found := false
	for _, s := range sum.States {
		if s.Basis == "declared" && s.State == "CA" {
			found = true
			if s.OrderCount != 1 || s.CountExcludingFullyRefunded != 1 || s.NetMinor != 0 {
				t.Fatalf("state CA = %+v", s)
			}
		}
		if s.State == "NV" {
			t.Fatalf("NV must not appear: %+v", s)
		}
	}
	if !found {
		t.Fatalf("states = %+v", sum.States)
	}
	if len(sum.Coaches) != 1 || sum.Coaches[0].RewardMinor != 4200 {
		t.Fatalf("coaches = %+v", sum.Coaches)
	}
}

func TestSummarizeRecognizedThenRefunded(t *testing.T) {
	period, _ := ParsePeriod("2027-01")
	contracted := jst(2026, 12, 1, 0, 0, 0)
	recog := jst(2026, 12, 5, 0, 0, 0)
	refunded := jst(2027, 1, 10, 0, 0, 0)
	sum := Summarize(Input{
		Period: period,
		Units: []Unit{{OrderID: "o1", Currency: "USD", AllocationMinor: 5000,
			Status: "refunded", ContractedAt: contracted,
			RecognizedAt: &recog, RefundedAt: &refunded}},
	})
	usd := sum.Currencies[0]
	// 認識済み単位の返金は前受ではなく売上戻し。
	if usd.Deferred.OpeningMinor != 0 || usd.Deferred.RefundDrawdownMinor != 0 ||
		usd.Deferred.ClosingMinor != 0 || usd.SalesReversalMinor != 5000 {
		t.Fatalf("usd = %+v", usd)
	}
}

func TestReconcileClassifications(t *testing.T) {
	period, _ := ParsePeriod("2026-12")
	at := jst(2026, 12, 10, 0, 0, 0)
	events := []Event{
		{Kind: "payment", OccurredAt: at, Currency: "USD", AmountMinor: 1000, StripeObjectID: "pi_ok"},
		{Kind: "refund", OccurredAt: at, Currency: "USD", AmountMinor: 500, StripeObjectID: "re_amt"},
		{Kind: "stripe_fee", OccurredAt: at, Currency: "USD", AmountMinor: 30, StripeObjectID: "ch_cur"},
		{Kind: "chargeback", OccurredAt: at, Currency: "USD", AmountMinor: 700, StripeObjectID: "dp_stmt"},
		{Kind: "payment", OccurredAt: jst(2026, 11, 30, 0, 0, 0), Currency: "USD",
			AmountMinor: 2000, StripeObjectID: "pi_timing"},
	}
	lines := []StatementLine{
		{ObjectID: "pi_ok", Kind: "payment", Currency: "USD", AmountMinor: 1000},
		{ObjectID: "re_amt", Kind: "refund", Currency: "USD", AmountMinor: 499},
		{ObjectID: "ch_cur", Kind: "stripe_fee", Currency: "JPY", AmountMinor: 30},
		{ObjectID: "pi_missing", Kind: "payment", Currency: "USD", AmountMinor: 3000},
		{ObjectID: "pi_timing", Kind: "payment", Currency: "USD", AmountMinor: 2000},
	}
	res, err := Reconcile(period, events, lines)
	if err != nil {
		t.Fatal(err)
	}
	if res.MatchedCount != 1 || len(res.Diffs) != 5 {
		t.Fatalf("res = %+v", res)
	}
	for _, cat := range []DiffCategory{DiffAmountMismatch, DiffCurrencyMismatch,
		DiffMissingInLedger, DiffMissingInStatement, DiffTiming} {
		if res.ByCategory[string(cat)] != 1 {
			t.Fatalf("category %s = %d (%+v)", cat, res.ByCategory[string(cat)], res.Diffs)
		}
	}
	// 一致時は差異0。
	res, err = Reconcile(period, events[:1], lines[:1])
	if err != nil || len(res.Diffs) != 0 || res.MatchedCount != 1 {
		t.Fatalf("clean reconcile = %+v, %v", res, err)
	}
	// 重複明細・不正kindは拒否。
	if _, err := Reconcile(period, nil, []StatementLine{lines[0], lines[0]}); err == nil {
		t.Fatal("duplicate lines must fail")
	}
	if _, err := Reconcile(period, nil, []StatementLine{
		{ObjectID: "x", Kind: "delivery", Currency: "USD", AmountMinor: 1}}); err == nil {
		t.Fatal("non-statement kind must fail")
	}
}

func TestParseStatementCSV(t *testing.T) {
	lines, err := ParseStatementCSV(strings.NewReader(
		"object_id,kind,currency,amount_minor\npi_1,payment,usd,1000\nre_1,refund,USD,500\n"))
	if err != nil || len(lines) != 2 || lines[0].Currency != "USD" {
		t.Fatalf("lines = %+v, %v", lines, err)
	}
	if _, err := ParseStatementCSV(strings.NewReader("pi_1,payment,USD,abc\n")); err == nil {
		t.Fatal("non-integer amount must fail")
	}
	if _, err := ParseStatementCSV(strings.NewReader("pi_1,payment,USD,100,extra\n")); err == nil {
		t.Fatal("extra column (possible PII) must fail")
	}
}

func TestEvidenceGaps(t *testing.T) {
	gaps := EvidenceGaps([]EvidenceInput{
		{OrderID: "ok", Country: "US", DeclaredState: "CA", BillingState: "CA",
			HasPaymentID: true, HasConsentLog: true, HasScreening: true},
		{OrderID: "gap", Country: "US", DeclaredState: "CA",
			HasPaymentID: true, HasConsentLog: false, HasScreening: true},
		{OrderID: "jp", Country: "JP"},
		{OrderID: "test", Country: "US", IsTest: true},
	})
	if len(gaps) != 1 || gaps[0].OrderID != "gap" {
		t.Fatalf("gaps = %+v", gaps)
	}
	if len(gaps[0].Missing) != 2 || len(gaps[0].Undetermined) == 0 {
		t.Fatalf("gap = %+v", gaps[0])
	}
}
