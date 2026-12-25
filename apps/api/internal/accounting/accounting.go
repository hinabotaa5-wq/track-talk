// Package accounting は Issue #1754（US-12b / A26）の会計集計・証拠欠落
// 検出・月次照合の判定ロジック。記録済み台帳（order_records /
// order_record_units / order_record_events 等）の集計に徹し、金額の確定
// ロジック（返金配分・報酬額・税額）は変更しない。
//
// 前受配分基礎は現行台帳どおり P-C（units.allocation_minor、
// orderrecord.AllocateUnits）で集計する。正本 §7.1 の P 基礎との
// 食い違いは運営者判断の残件であり、ここでは集計式を推測で変えない。
//
// 集計境界は JST 固定（月次は対象月の JST 00:00〜翌月 JST 00:00、
// 暦年は JST 暦年）。金額は通貨別に集計し、JPY 換算額は記録済み
// jpy_amount の合計を使う（集計時に再換算しない）。
package accounting

import (
	"errors"
	"fmt"
	"sort"
	"time"
)

// JST は集計境界の基準タイムゾーン。tzdata がなくても動くよう固定する。
var JST = time.FixedZone("Asia/Tokyo", 9*60*60)

var ErrPeriod = errors.New("accounting: invalid period")

// Period は JST 境界の集計期間 [Start, End)。
type Period struct {
	Label string // "2026-12"（月次）または "2026"（暦年）
	Start time.Time
	End   time.Time
	Year  bool
}

// ParsePeriod は "YYYY-MM"（月次）または "YYYY"（暦年）を読む。
func ParsePeriod(label string) (Period, error) {
	if len(label) == 4 {
		t, err := time.ParseInLocation("2006", label, JST)
		if err != nil {
			return Period{}, fmt.Errorf("%w: %q", ErrPeriod, label)
		}
		return Period{Label: label, Start: t, End: t.AddDate(1, 0, 0), Year: true}, nil
	}
	t, err := time.ParseInLocation("2006-01", label, JST)
	if err != nil || t.Format("2006-01") != label {
		return Period{}, fmt.Errorf("%w: %q", ErrPeriod, label)
	}
	return Period{Label: label, Start: t, End: t.AddDate(0, 1, 0)}, nil
}

func (p Period) contains(at time.Time) bool {
	return !at.Before(p.Start) && at.Before(p.End)
}

// Order は order_records 1行分の集計入力。個人情報は持たない。
type Order struct {
	OrderID       string
	CoachID       string
	Product       string
	ContractedAt  time.Time
	Country       string
	DeclaredState string
	BillingState  string
	Currency      string
	PriceMinor    int64 // P
	CouponMinor   int64 // C
	TaxMinor      int64 // T
	ChargedMinor  int64 // A = P - C + T
	Status        string
	IsTest        bool
	// CouponIsDiscount は、C が率クーポン・紹介コード割引の値引きで、発行時にクーポン負債として
	// 積んでいないもの（#2152）。クーポン負債の導出・使用額に入れない。
	CouponIsDiscount bool
}

// Unit は order_record_units 1行分（前受配分、基礎は P-C）。
type Unit struct {
	OrderID         string
	Currency        string
	AllocationMinor int64
	Status          string // pending | delivered | expired | refunded
	ContractedAt    time.Time
	RecognizedAt    *time.Time
	RefundedAt      *time.Time
	IsTest          bool
}

// Event は order_record_events 1行分。AmountMinor / JPYAmount は絶対値で、
// 向きは Sign（為替差損益の損は -1、それ以外は 1）。
type Event struct {
	OrderID        string
	Kind           string
	OccurredAt     time.Time
	Currency       string
	AmountMinor    int64
	JPYAmount      int64
	Sign           int64
	StripeObjectID string
	CoachID        string
	IsTest         bool
	// CouponIsDiscount は、注文のクーポンが率クーポン・紹介コード割引（負債でない値引き）か（#2152）。
	// その注文の coupon_return はクーポン負債の導出・戻し額に入れない（既存の記録は書き換えない）。
	CouponIsDiscount bool
}

// CouponFlow はクーポン発行・活性化・失効・無効化・使用の集計入力。
// commerce_coupon_events（USD/JPY）と coaching_coupons（JPY 既存経路）を
// 呼び出し側で同じ形に寄せる。AmountMinor はその時点の残高（額面）。
// used は注文記録（order_records、ドルの注文だけ）を持たない円クーポンの使用で、
// 注文の C と二重にならないよう、呼び出し側は coaching_coupons の使用だけを渡す（#2491）。
type CouponFlow struct {
	Kind        string // issued | activated | expired | canceled | used
	Currency    string
	AmountMinor int64
	OccurredAt  time.Time
}

// Input は集計の全入力。Orders / Units / Events は期間外の行も含めて
// 渡す（期首残高・累計残高の導出に使う）。CouponFlows も同様。
type Input struct {
	Period      Period
	Orders      []Order
	Units       []Unit
	Events      []Event
	CouponFlows []CouponFlow
	// CouponCurrentBalance は現在のクーポン負債残高（通貨別、スナップ
	// ショット）。期末導出値と並べて出し、差異は照合材料にする。
	CouponCurrentBalance map[string]int64
}

// KindTotal はイベント種別ごとの期間合計。
type KindTotal struct {
	Count       int64 `json:"count"`
	AmountMinor int64 `json:"amount_minor"` // 符号つき
	JPYAmount   int64 `json:"jpy_amount"`   // 符号つき、記録済み換算額の合計
}

// Deferred は前受残高の推移（基礎 P-C）。
// Opening + Increase - Recognized - RefundDrawdown = Closing が常に成り立つ。
type Deferred struct {
	OpeningMinor        int64 `json:"opening_minor"`
	IncreaseMinor       int64 `json:"increase_minor"`
	RecognizedMinor     int64 `json:"recognized_minor"`
	RefundDrawdownMinor int64 `json:"refund_drawdown_minor"`
	ClosingMinor        int64 `json:"closing_minor"`
}

// CouponSummary はクーポン負債と販促費の材料。
type CouponSummary struct {
	IssuedCount         int64 `json:"issued_count"`
	IssuedMinor         int64 `json:"issued_minor"`
	ActivatedCount      int64 `json:"activated_count"`
	ActivatedMinor      int64 `json:"activated_minor"`
	ExpiredCount        int64 `json:"expired_count"`
	ExpiredMinor        int64 `json:"expired_minor"`
	CanceledCount       int64 `json:"canceled_count"`
	CanceledMinor       int64 `json:"canceled_minor"`
	UsedMinor           int64 `json:"used_minor"`     // 期間内の注文クーポン充当 C
	ReturnedMinor       int64 `json:"returned_minor"` // 期間内の coupon_return
	ClosingDerivedMinor int64 `json:"closing_derived_minor"`
	CurrentBalanceMinor int64 `json:"current_balance_minor"`
	CurrentBalanceKnown bool  `json:"current_balance_known"`
}

// TaxPayable は sales tax 預り金の推移（材料。申告集計は A19 の所有）。
type TaxPayable struct {
	CollectedMinor int64 `json:"collected_minor"` // 期間内の注文 T
	AdjustedMinor  int64 `json:"adjusted_minor"`  // 期間内の tax_adjustment
	RemittedMinor  int64 `json:"remitted_minor"`  // 期間内の tax_payment
	ClosingMinor   int64 `json:"closing_minor"`   // 期末累計（収受-調整-納付）
}

// CurrencySummary は通貨1件分の集計。通貨を混ぜて合計しない。
type CurrencySummary struct {
	Currency     string               `json:"currency"`
	OrderCount   int64                `json:"order_count"`
	PriceMinor   int64                `json:"price_minor"`   // ΣP（期間内契約）
	CouponMinor  int64                `json:"coupon_minor"`  // ΣC
	TaxMinor     int64                `json:"tax_minor"`     // ΣT
	ChargedMinor int64                `json:"charged_minor"` // ΣA
	Events       map[string]KindTotal `json:"events"`
	Deferred     Deferred             `json:"deferred"`
	// SalesRecognizedMinor は delivery+expiry イベント合計。
	// SalesReversalMinor は認識後に返金された単位の配分合計（売上戻し）。
	SalesRecognizedMinor int64         `json:"sales_recognized_minor"`
	SalesReversalMinor   int64         `json:"sales_reversal_minor"`
	SalesNetMinor        int64         `json:"sales_net_minor"`
	Coupon               CouponSummary `json:"coupon"`
	TaxPayable           TaxPayable    `json:"tax_payable"`
	// CoachRewardMinor / PayoutMinor は期間内イベント合計。
	// CoachUnpaidClosingMinor は期末累計（発生-支払）。
	CoachRewardMinor        int64 `json:"coach_reward_minor"`
	PayoutMinor             int64 `json:"payout_minor"`
	CoachUnpaidClosingMinor int64 `json:"coach_unpaid_closing_minor"`
}

// StateSummary は州別材料（申告州・請求先州の両方。nexus 判定・申告は
// A19/A20 の所有で、ここは材料出力のみ）。
type StateSummary struct {
	State      string `json:"state"`
	Basis      string `json:"basis"` // declared | billing
	OrderCount int64  `json:"order_count"`
	// CountExcludingFullyRefunded は全額返金注文を除いた件数（§7.4 材料）。
	// 部分返金・chargeback・クーポン全額充当は件数に含める。
	CountExcludingFullyRefunded int64 `json:"count_excluding_fully_refunded"`
	PriceMinor                  int64 `json:"price_minor"`
	NetMinor                    int64 `json:"net_minor"` // P-C
	TaxMinor                    int64 `json:"tax_minor"`
}

// CoachSummary はコーチ別報酬材料（暦年集計では年間支払明細の材料）。
type CoachSummary struct {
	CoachID     string `json:"coach_id"`
	Currency    string `json:"currency"`
	RewardMinor int64  `json:"reward_minor"`
	PayoutMinor int64  `json:"payout_minor"`
}

// Summary は集計結果。テスト注文は本体から除外し、件数と請求額だけを
// 分離表示する（TestOrders）。
type Summary struct {
	Period      string            `json:"period"`
	PeriodStart time.Time         `json:"period_start"`
	PeriodEnd   time.Time         `json:"period_end"`
	Currencies  []CurrencySummary `json:"currencies"`
	States      []StateSummary    `json:"states"`
	Coaches     []CoachSummary    `json:"coaches"`
	TestOrders  TestOrderSummary  `json:"test_orders"`
	// DeferredBasis は前受配分基礎の明示（P-C）。§7.1 の P 基礎との
	// 食い違いは運営者判断の残件。
	DeferredBasis string `json:"deferred_basis"`
}

// TestOrderSummary は除外したテスト注文の分離表示。
type TestOrderSummary struct {
	OrderCount   int64 `json:"order_count"`
	ChargedMinor int64 `json:"charged_minor"`
}

// Summarize は台帳入力から期間集計を作る。テスト注文（IsTest）は
// 本体集計・州別・コーチ別から除外する。
func Summarize(in Input) Summary {
	p := in.Period
	byCurrency := map[string]*CurrencySummary{}
	get := func(currency string) *CurrencySummary {
		cs, ok := byCurrency[currency]
		if !ok {
			cs = &CurrencySummary{Currency: currency, Events: map[string]KindTotal{}}
			byCurrency[currency] = cs
		}
		return cs
	}
	out := Summary{
		Period: p.Label, PeriodStart: p.Start, PeriodEnd: p.End,
		DeferredBasis: "P-C (units.allocation_minor)",
	}

	// 注文（期間内契約）と税預り金・クーポン使用の累計。
	for _, o := range in.Orders {
		if o.IsTest {
			if p.contains(o.ContractedAt) {
				out.TestOrders.OrderCount++
				out.TestOrders.ChargedMinor += o.ChargedMinor
			}
			continue
		}
		cs := get(o.Currency)
		if o.ContractedAt.Before(p.End) {
			cs.TaxPayable.ClosingMinor += o.TaxMinor
			if !o.CouponIsDiscount {
				cs.Coupon.ClosingDerivedMinor -= o.CouponMinor
			}
		}
		if p.contains(o.ContractedAt) {
			cs.OrderCount++
			cs.PriceMinor += o.PriceMinor
			cs.CouponMinor += o.CouponMinor
			cs.TaxMinor += o.TaxMinor
			cs.ChargedMinor += o.ChargedMinor
			cs.TaxPayable.CollectedMinor += o.TaxMinor
			if !o.CouponIsDiscount {
				cs.Coupon.UsedMinor += o.CouponMinor
			}
		}
	}

	// イベント（期間内）と累計残高の材料。
	coachKey := map[string]*CoachSummary{}
	for _, e := range in.Events {
		if e.IsTest {
			continue
		}
		cs := get(e.Currency)
		sign := e.Sign
		if sign == 0 {
			sign = 1
		}
		amount := sign * e.AmountMinor
		if e.OccurredAt.Before(p.End) {
			switch e.Kind {
			case "tax_adjustment":
				cs.TaxPayable.ClosingMinor -= amount
			case "tax_payment":
				cs.TaxPayable.ClosingMinor -= amount
			case "coupon_return":
				if !e.CouponIsDiscount {
					cs.Coupon.ClosingDerivedMinor += amount
				}
			case "coach_reward":
				cs.CoachUnpaidClosingMinor += amount
			case "payout":
				cs.CoachUnpaidClosingMinor -= amount
			}
		}
		if !p.contains(e.OccurredAt) {
			continue
		}
		kt := cs.Events[e.Kind]
		kt.Count++
		kt.AmountMinor += amount
		kt.JPYAmount += sign * e.JPYAmount
		cs.Events[e.Kind] = kt
		switch e.Kind {
		case "delivery", "expiry":
			cs.SalesRecognizedMinor += amount
		case "tax_adjustment":
			cs.TaxPayable.AdjustedMinor += amount
		case "tax_payment":
			cs.TaxPayable.RemittedMinor += amount
		case "coupon_return":
			if !e.CouponIsDiscount {
				cs.Coupon.ReturnedMinor += amount
			}
		case "coach_reward":
			cs.CoachRewardMinor += amount
		case "payout":
			cs.PayoutMinor += amount
		}
		if (e.Kind == "coach_reward" || e.Kind == "payout") && e.CoachID != "" {
			key := e.CoachID + "\x00" + e.Currency
			c, ok := coachKey[key]
			if !ok {
				c = &CoachSummary{CoachID: e.CoachID, Currency: e.Currency}
				coachKey[key] = c
			}
			if e.Kind == "coach_reward" {
				c.RewardMinor += amount
			} else {
				c.PayoutMinor += amount
			}
		}
	}

	// 前受残高（単位配分）と売上戻し。
	for _, u := range in.Units {
		if u.IsTest {
			continue
		}
		cs := get(u.Currency)
		d := &cs.Deferred
		if deferredAt(u, p.Start) {
			d.OpeningMinor += u.AllocationMinor
		}
		if p.contains(u.ContractedAt) {
			d.IncreaseMinor += u.AllocationMinor
		}
		if u.RecognizedAt != nil && p.contains(*u.RecognizedAt) {
			d.RecognizedMinor += u.AllocationMinor
		}
		if u.RefundedAt != nil && p.contains(*u.RefundedAt) {
			if u.RecognizedAt == nil || u.RecognizedAt.After(*u.RefundedAt) {
				d.RefundDrawdownMinor += u.AllocationMinor
			} else {
				cs.SalesReversalMinor += u.AllocationMinor
			}
		}
		if deferredAt(u, p.End) {
			d.ClosingMinor += u.AllocationMinor
		}
	}

	// クーポン発行・失効等。
	for _, f := range in.CouponFlows {
		cs := get(f.Currency)
		if f.OccurredAt.Before(p.End) {
			switch f.Kind {
			case "activated":
				cs.Coupon.ClosingDerivedMinor += f.AmountMinor
			case "expired", "canceled", "used":
				cs.Coupon.ClosingDerivedMinor -= f.AmountMinor
			}
		}
		if !p.contains(f.OccurredAt) {
			continue
		}
		switch f.Kind {
		case "issued":
			cs.Coupon.IssuedCount++
			cs.Coupon.IssuedMinor += f.AmountMinor
		case "activated":
			cs.Coupon.ActivatedCount++
			cs.Coupon.ActivatedMinor += f.AmountMinor
		case "expired":
			cs.Coupon.ExpiredCount++
			cs.Coupon.ExpiredMinor += f.AmountMinor
		case "canceled":
			cs.Coupon.CanceledCount++
			cs.Coupon.CanceledMinor += f.AmountMinor
		case "used":
			cs.Coupon.UsedMinor += f.AmountMinor
		}
	}

	for currency, balance := range in.CouponCurrentBalance {
		cs := get(currency)
		cs.Coupon.CurrentBalanceMinor = balance
		cs.Coupon.CurrentBalanceKnown = true
	}

	// 州別材料（US 注文のみ、期間内契約）。
	stateKey := map[string]*StateSummary{}
	addState := func(basis, state string, o Order) {
		if state == "" {
			return
		}
		key := basis + "\x00" + state
		s, ok := stateKey[key]
		if !ok {
			s = &StateSummary{State: state, Basis: basis}
			stateKey[key] = s
		}
		s.OrderCount++
		if o.Status != "refunded" {
			s.CountExcludingFullyRefunded++
		}
		s.PriceMinor += o.PriceMinor
		s.NetMinor += o.PriceMinor - o.CouponMinor
		s.TaxMinor += o.TaxMinor
	}
	for _, o := range in.Orders {
		if o.IsTest || o.Country != "US" || !p.contains(o.ContractedAt) {
			continue
		}
		addState("declared", o.DeclaredState, o)
		addState("billing", o.BillingState, o)
	}

	for _, cs := range byCurrency {
		cs.SalesNetMinor = cs.SalesRecognizedMinor - cs.SalesReversalMinor
		out.Currencies = append(out.Currencies, *cs)
	}
	sort.Slice(out.Currencies, func(i, j int) bool {
		return out.Currencies[i].Currency < out.Currencies[j].Currency
	})
	for _, s := range stateKey {
		out.States = append(out.States, *s)
	}
	sort.Slice(out.States, func(i, j int) bool {
		if out.States[i].Basis != out.States[j].Basis {
			return out.States[i].Basis < out.States[j].Basis
		}
		return out.States[i].State < out.States[j].State
	})
	for _, c := range coachKey {
		out.Coaches = append(out.Coaches, *c)
	}
	sort.Slice(out.Coaches, func(i, j int) bool {
		if out.Coaches[i].CoachID != out.Coaches[j].CoachID {
			return out.Coaches[i].CoachID < out.Coaches[j].CoachID
		}
		return out.Coaches[i].Currency < out.Coaches[j].Currency
	})
	if out.Currencies == nil {
		out.Currencies = []CurrencySummary{}
	}
	if out.States == nil {
		out.States = []StateSummary{}
	}
	if out.Coaches == nil {
		out.Coaches = []CoachSummary{}
	}
	return out
}

// deferredAt は時刻 t の直前時点で単位が前受残高に含まれるか。
// 契約済みで、認識も返金も t より前に起きていない単位が残高になる。
func deferredAt(u Unit, t time.Time) bool {
	if !u.ContractedAt.Before(t) {
		return false
	}
	if u.RecognizedAt != nil && u.RecognizedAt.Before(t) {
		return false
	}
	if u.RefundedAt != nil && u.RefundedAt.Before(t) &&
		(u.RecognizedAt == nil || u.RecognizedAt.After(*u.RefundedAt)) {
		return false
	}
	return true
}
