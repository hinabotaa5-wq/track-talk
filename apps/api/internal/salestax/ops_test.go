package salestax

import (
	"errors"
	"testing"
	"time"
)

func date(y int, m time.Month, d int) time.Time {
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// 州別売上が集計され閾値50%・80%で通知されること。
func TestAggregateSalesAndNexusAlerts(t *testing.T) {
	// KY 閾値$100,000。$50,000で50%、$80,000で80%。
	records := []SaleRecord{
		{OrderID: "o1", DeclaredState: "KY", BillingState: "KY", SalesCents: 3000000, TaxCents: 180000, Date: date(2027, 1, 10)},
		{OrderID: "o2", DeclaredState: "KY", BillingState: "OH", SalesCents: 2000000, TaxCents: 120000, Date: date(2027, 2, 10)},
	}
	agg, err := AggregateSales(records)
	if err != nil {
		t.Fatal(err)
	}
	// 同一州は1回、異なる州は申告州・請求先州の両方に算入。
	if agg["KY"].SalesCents != 5000000 || agg["KY"].TxCount != 2 {
		t.Fatalf("KY aggregate %+v", agg["KY"])
	}
	if agg["OH"].SalesCents != 2000000 || agg["OH"].TxCount != 1 {
		t.Fatalf("OH aggregate %+v", agg["OH"])
	}
	alerts, err := NexusAlerts(agg)
	if err != nil {
		t.Fatal(err)
	}
	if len(alerts) != 1 || alerts[0].State != "KY" || alerts[0].Level != Alert50 {
		t.Fatalf("alerts %+v", alerts)
	}
	// 50%通知済みなら再通知しない。80%到達で新たに通知する。
	prev := map[string]NexusAlertLevel{"KY": Alert50}
	fresh, err := NewNexusAlerts(prev, agg)
	if err != nil {
		t.Fatal(err)
	}
	if len(fresh) != 0 {
		t.Fatalf("re-notified same level: %+v", fresh)
	}
	agg["KY"] = StateSales{State: "KY", SalesCents: 8000000, TxCount: 3}
	fresh, err = NewNexusAlerts(prev, agg)
	if err != nil {
		t.Fatal(err)
	}
	if len(fresh) != 1 || fresh[0].Level != Alert80 || !fresh[0].RegisterAtThreshold {
		t.Fatalf("80%% alert %+v", fresh)
	}
	// 閾値到達で超過通知。
	agg["KY"] = StateSales{State: "KY", SalesCents: 10000000, TxCount: 4}
	fresh, err = NewNexusAlerts(map[string]NexusAlertLevel{"KY": Alert80}, agg)
	if err != nil {
		t.Fatal(err)
	}
	if len(fresh) != 1 || fresh[0].Level != AlertExceeded {
		t.Fatalf("exceeded alert %+v", fresh)
	}
	if _, err := AggregateSales([]SaleRecord{{OrderID: "x", DeclaredState: "ZZ", SalesCents: 1}}); err == nil {
		t.Fatal("unknown state accepted")
	}
}

// 申告カレンダーに期限・ゼロ申告・登録抹消が入ること。
func TestFilingCalendarZeroReturnAndDeregistration(t *testing.T) {
	reg := Registration{
		State: "KY", RegisteredOn: date(2027, 1, 15), Frequency: FilingQuarterly,
	}
	// FilingCalendar の範囲は課税期間ではなく期限の範囲。2027年中の
	// 期限ではQ4（期限2028-01-20）が入らず3件になる。
	cal, err := FilingCalendar(reg, date(2027, 1, 1), date(2027, 12, 31))
	if err != nil {
		t.Fatal(err)
	}
	if len(cal) != 3 {
		t.Fatalf("calendar len %d: %+v", len(cal), cal)
	}
	// 期限範囲を2028年1月まで広げると四半期4期間がそろう。
	// 期限は期間末+20日（既定・仮置き）。
	cal, err = FilingCalendar(reg, date(2027, 1, 1), date(2028, 1, 31))
	if err != nil {
		t.Fatal(err)
	}
	if len(cal) != 4 {
		t.Fatalf("calendar len %d: %+v", len(cal), cal)
	}
	if !cal[3].PeriodStart.Equal(date(2027, 10, 1)) || !cal[3].PeriodEnd.Equal(date(2027, 12, 31)) ||
		!cal[3].DueDate.Equal(date(2028, 1, 20)) {
		t.Fatalf("fourth obligation %+v", cal[3])
	}
	if !cal[0].PeriodStart.Equal(date(2027, 1, 1)) || !cal[0].PeriodEnd.Equal(date(2027, 3, 31)) ||
		!cal[0].DueDate.Equal(date(2027, 4, 20)) {
		t.Fatalf("first obligation %+v", cal[0])
	}
	for _, o := range cal {
		if !o.ZeroReturnRequired {
			t.Fatalf("zero return not required: %+v", o)
		}
		if o.Kind != FilingReturn {
			t.Fatalf("kind %+v", o)
		}
	}
	// 登録抹消: 抹消日を含む期間が最終申告となり、以降は作らない。
	reg.DeregisteredOn = date(2027, 8, 10)
	cal, err = FilingCalendar(reg, date(2027, 1, 1), date(2028, 12, 31))
	if err != nil {
		t.Fatal(err)
	}
	if len(cal) != 3 || cal[2].Kind != FilingFinalReturn {
		t.Fatalf("deregistration calendar %+v", cal)
	}
	// trailing nexus 確認項目と抹消可否。
	check, err := TrailingNexusCheck(reg, date(2027, 6, 1))
	if err != nil {
		t.Fatal(err)
	}
	if check.Kind != FilingTrailingNexusCheck || !check.DueDate.Equal(date(2028, 5, 31)) {
		t.Fatalf("trailing check %+v", check)
	}
	reg.DeregisteredOn = time.Time{}
	// trailing 期間中は抹消不可。
	a, err := AssessDeregistration(reg, StateSales{State: "KY"}, date(2027, 6, 1), date(2027, 12, 1))
	if err != nil {
		t.Fatal(err)
	}
	if a.Eligible {
		t.Fatalf("eligible during trailing nexus: %+v", a)
	}
	// 期間終了後・閾値未満なら抹消可（州条件の最終確認は別途）。
	a, err = AssessDeregistration(reg, StateSales{State: "KY", SalesCents: 100000}, date(2027, 6, 1), date(2028, 6, 2))
	if err != nil {
		t.Fatal(err)
	}
	if !a.Eligible {
		t.Fatalf("not eligible after trailing nexus: %+v", a)
	}
	// 税率変更は発効日以降のみ。確定済み注文へ遡及しない。
	changes := []RateChange{{State: "KY", OldBps: 600, NewBps: 650, EffectiveFrom: date(2027, 7, 1)}}
	if got := RateForDate(600, changes, "KY", date(2027, 6, 30)); got != 600 {
		t.Fatalf("rate before change %d", got)
	}
	if got := RateForDate(600, changes, "KY", date(2027, 7, 1)); got != 650 {
		t.Fatalf("rate after change %d", got)
	}
	if _, err := FilingCalendar(Registration{State: "KY"}, date(2027, 1, 1), date(2027, 12, 31)); !errors.Is(err, ErrInvalidRegistration) {
		t.Fatalf("want ErrInvalidRegistration, got %v", err)
	}
}

// 税調整が州表優先で差額が運営者負担として記録されること。
func TestTaxAdjustmentStateTablePriority(t *testing.T) {
	// 顧客へ返した税額$2.61、州表調整額$2.50。差額$0.11は運営者負担。
	adj, err := ResolveTaxAdjustment("KY", 261, 250)
	if err != nil {
		t.Fatal(err)
	}
	if adj.StateTableAdjustmentCents != 250 || adj.OperatorBurdenCents != 11 || adj.ExcessToStateCents != 0 {
		t.Fatalf("adjustment %+v", adj)
	}
	// 州表調整額が上回る分は運営者の利益にせず州へ納める。
	adj, err = ResolveTaxAdjustment("KY", 240, 250)
	if err != nil {
		t.Fatal(err)
	}
	if adj.OperatorBurdenCents != 0 || adj.ExcessToStateCents != 10 {
		t.Fatalf("adjustment %+v", adj)
	}
	if _, err := ResolveTaxAdjustment("KY", -1, 0); !errors.Is(err, ErrInvalidAmount) {
		t.Fatalf("want ErrInvalidAmount, got %v", err)
	}
}

// 預り金取崩しと差額処理が二重計上にならないこと。
func TestTaxLiabilityLedgerNoDoubleCounting(t *testing.T) {
	l := NewTaxLiabilityLedger()
	// 徴収$6.00。再送は無変化。
	applied, err := l.Apply(LiabilityEntry{Key: "o1:collect", State: "KY", Kind: LiabilityCollect, AmountCents: 600, Date: date(2027, 1, 10)})
	if err != nil || !applied {
		t.Fatalf("collect applied=%v err=%v", applied, err)
	}
	applied, err = l.Apply(LiabilityEntry{Key: "o1:collect", State: "KY", Kind: LiabilityCollect, AmountCents: 600, Date: date(2027, 1, 10)})
	if err != nil || applied {
		t.Fatalf("collect resend applied=%v err=%v", applied, err)
	}
	if l.Balance("KY") != 600 {
		t.Fatalf("balance %d", l.Balance("KY"))
	}
	// 税調整: 顧客返金$2.61で預り金を1回だけ取り崩し、差額$0.11は
	// 運営者負担として分離する（預り金を再度減らさない）。
	adj, err := ResolveTaxAdjustment("KY", 261, 250)
	if err != nil {
		t.Fatal(err)
	}
	applied, err = l.ApplyAdjustment("o1:refund1", adj, date(2027, 2, 1))
	if err != nil || !applied {
		t.Fatalf("adjustment applied=%v err=%v", applied, err)
	}
	if l.Balance("KY") != 600-261 {
		t.Fatalf("balance after adjustment %d, want %d", l.Balance("KY"), 600-261)
	}
	if l.OperatorBurden("KY") != 11 {
		t.Fatalf("burden %d", l.OperatorBurden("KY"))
	}
	// 同じ調整の再送は全体が無変化（二重取崩し・二重負担なし）。
	applied, err = l.ApplyAdjustment("o1:refund1", adj, date(2027, 2, 1))
	if err != nil || applied {
		t.Fatalf("adjustment resend applied=%v err=%v", applied, err)
	}
	if l.Balance("KY") != 339 || l.OperatorBurden("KY") != 11 {
		t.Fatalf("balance %d burden %d after resend", l.Balance("KY"), l.OperatorBurden("KY"))
	}
	// 納付で残高を取り崩す。残高超過の納付は拒否する。
	if _, err := l.Apply(LiabilityEntry{Key: "ky:2027q1:remit", State: "KY", Kind: LiabilityRemit, AmountCents: 339, Date: date(2027, 4, 20)}); err != nil {
		t.Fatal(err)
	}
	if l.Balance("KY") != 0 {
		t.Fatalf("balance after remit %d", l.Balance("KY"))
	}
	if _, err := l.Apply(LiabilityEntry{Key: "ky:extra", State: "KY", Kind: LiabilityRemit, AmountCents: 1}); !errors.Is(err, ErrLiabilityUnderflow) {
		t.Fatalf("want ErrLiabilityUnderflow, got %v", err)
	}
}
