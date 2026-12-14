// Package salestax は米国 sales tax の州別判定表と税額計算基盤です。
//
// 設計前提（2026-12-12 運営者決定・2026-12-13 Stripe Tax 実測）:
//   - sales tax は別途徴収し、総額 A = P - C + T（P=価格、C=クーポン割引、
//     T=買主課税 sales tax）。課税基礎は P-C。
//   - 課税するか否かは自前の判定表（table.go）で決める。Stripe Tax は
//     税率・税額の計算だけに使い、分類判定には使わない。既定形
//     （本社JP・起点指定なし）では人的役務コードが全51法域で税額0になり、
//     起点を買主州に置くと非課税州でも課税されるため、Stripe の計算結果を
//     そのまま徴収額にはしない。
//   - 売主課税州（HI GET・NM GRT 等）は T に含めず価格内コストとし、
//     T=0 を自前判定で固定する。Stripe Tax に計算させると買主税として
//     混入する（実測で確定）ため、売主課税州では税率取得自体を行わない。
//   - 販売計算を通すのは判定済み州のみ（2026-12-13 運営者決定）。未確定州
//     （二次情報で非課税見込みの州を含む）の見積りは fail-closed でエラーに
//     し、税額0として黙って通さない。
//   - 未確定4州（WA・CT・AK・CO）は販売停止が正であり、PA（当局回答では課税、
//     徴収開始は前暦年売上$100,000超の翌年4月1日から）とWV（課税該当性未確定）は
//     閾値未満で税額0・販売可。判定表の
//     分類が更新されても、運営者の再開決定で販売停止一覧から外すまで
//     販売可能に切り替えない（CheckSaleAllowed / Calculate が停止を優先する）。
//     判定表自体は差し替え可能な形を維持し、停止州の税率・分類を推測で埋めない。
package salestax

import (
	"errors"
	"fmt"
	"strings"
)

// Classification は州別分類です。
type Classification string

const (
	// ClassBuyerTaxable は買主課税 sales tax 対象（SD・KY）。
	ClassBuyerTaxable Classification = "buyer_taxable"
	// ClassNonTaxable は非課税（一次情報で裏付けあり）。
	ClassNonTaxable Classification = "non_taxable"
	// ClassSellerTax は売主課税（HI GET・NM GRT・AZ TPT 等）。T=0 固定。
	ClassSellerTax Classification = "seller_tax"
	// ClassNoSalesTax は sales tax 自体がない州（DE・MT・NH・OR）。
	// DE GRT・OR CAT 等の別体系州税は sales tax 判定の対象外。
	ClassNoSalesTax Classification = "no_sales_tax"
	// ClassUndetermined は判定不能。税理士判定で確定するまで販売を開始しない。
	ClassUndetermined Classification = "undetermined"
)

// NexusMode は economic nexus 閾値の金額・件数の組み合わせ方です。
type NexusMode string

const (
	NexusAmountOnly  NexusMode = "amount_only"
	NexusAmountOrTx  NexusMode = "amount_or_transactions"
	NexusAmountAndTx NexusMode = "amount_and_transactions"
	NexusNone        NexusMode = "none"
)

// StateRule は1法域分の判定表行です。
type StateRule struct {
	Code           string // 州コード（DC 含む）
	Name           string
	Classification Classification
	// ExpectedNonTaxable は未確定だが二次情報で非課税見込みの場合に true。
	// 見込みであって確定ではないため、見積りは未確定として止める。
	ExpectedNonTaxable bool
	// NexusThresholdCents は economic nexus の金額閾値（セント）。0 は閾値なし。
	NexusThresholdCents int64
	// NexusTxThreshold は取引件数閾値。0 は件数条件なし。
	NexusTxThreshold int64
	NexusMode        NexusMode
	// NexusPeriod は測定期間の説明。
	NexusPeriod string
	// RegisterAtThreshold は閾値到達時に登録が必要な州（HI・NM・SD・KY・PA）。
	RegisterAtThreshold bool
	// OpenUnderThreshold は economic nexus 閾値未満の間は税額0で販売可とする州
	// （PA・WV）。PA は当局回答では課税（2026-12-15受領）で、前暦年売上
	// $100,000 超の翌年4月1日までに登録し同日から徴収する（止めない）。
	// WV は課税該当性未確定で、当年/前年 $100,000 以上または200件以上で
	// 到達後から徴収義務、到達時の対応は未決定。閾値監視は別途行う。
	OpenUnderThreshold bool
	Note               string
}

// Rule は州コードの判定表行を返します。50州＋DC以外は ok=false。
func Rule(code string) (StateRule, bool) {
	r, ok := stateRules[strings.ToUpper(strings.TrimSpace(code))]
	return r, ok
}

// AllRules は50州＋DCの判定表を州コード順に返します。
func AllRules() []StateRule {
	out := make([]StateRule, 0, len(stateOrder))
	for _, code := range stateOrder {
		out = append(out, stateRules[code])
	}
	return out
}

// UndeterminedStates は未確定州コードの一覧を返します。
// 未確定州は販売計算を通さず fail-closed にする（判定済み州のみ販売）。
func UndeterminedStates() []string {
	var out []string
	for _, code := range stateOrder {
		if stateRules[code].Classification == ClassUndetermined {
			out = append(out, code)
		}
	}
	return out
}

// suspendedStates は販売停止中の未確定4州です（2026-12-13 運営者決定。PA・WV は 2026-12-14 に閾値未満販売可へ変更）。
// ruling 回答や判定確定があっても、判定表の更新だけでは販売可能にせず、
// 運営者の再開決定でこの一覧から外すまで停止を維持します。
var suspendedStates = map[string]bool{
	"AK": true, "CO": true, "CT": true, "WA": true,
}

// SuspendedStates は販売停止中の州コードを州コード順に返します。
func SuspendedStates() []string {
	var out []string
	for _, code := range stateOrder {
		if suspendedStates[code] {
			out = append(out, code)
		}
	}
	return out
}

// IsSuspended はその州が販売停止中かを返します。
func IsSuspended(code string) bool {
	return suspendedStates[strings.ToUpper(strings.TrimSpace(code))]
}

// CheckSaleAllowed は州単位の販売可否を判定します。販売停止4州は
// ErrStateSuspended、未確定州（二次情報見込みを含む）と未知値は
// ErrUndeterminedState で fail-closed にし、判定済み州だけを通します。
// 判定表の分類が後から確定しても、販売停止一覧に残る州は通しません。
func CheckSaleAllowed(code string) error {
	rule, ok := Rule(code)
	if !ok {
		return fmt.Errorf("%w: unknown state %q", ErrUndeterminedState, code)
	}
	if suspendedStates[rule.Code] {
		return fmt.Errorf("%w: %s", ErrStateSuspended, rule.Code)
	}
	switch rule.Classification {
	case ClassBuyerTaxable, ClassNonTaxable, ClassSellerTax, ClassNoSalesTax:
		return nil
	case ClassUndetermined:
		if rule.OpenUnderThreshold {
			return nil
		}
		return fmt.Errorf("%w: %s", ErrUndeterminedState, rule.Code)
	default:
		return fmt.Errorf("%w: %s", ErrUndeterminedState, rule.Code)
	}
}

// Address は確認画面で入力してもらう請求先住所です。
// 非居住者であることの証拠（氏名・米国住所・居住国申告等）として保持する。
type Address struct {
	Name    string
	Line1   string
	City    string
	State   string
	ZIP     string
	Country string // "US" のみ受け付ける
}

var (
	ErrInvalidAddress    = errors.New("salestax: invalid billing address")
	ErrUndeterminedState = errors.New("salestax: state classification undetermined")
	ErrStateSuspended    = errors.New("salestax: sales suspended in state")
	ErrInvalidAmount     = errors.New("salestax: invalid amount")
	ErrRateRequired      = errors.New("salestax: tax rate provider required for buyer-taxable state")
	ErrChargeMismatch    = errors.New("salestax: charge amount differs from displayed amount")
)

// Validate は住所の必須項目と形式を検証します。
func (a Address) Validate() error {
	if strings.TrimSpace(a.Name) == "" || strings.TrimSpace(a.Line1) == "" ||
		strings.TrimSpace(a.City) == "" {
		return fmt.Errorf("%w: name, line1 and city are required", ErrInvalidAddress)
	}
	if !strings.EqualFold(strings.TrimSpace(a.Country), "US") {
		return fmt.Errorf("%w: country must be US", ErrInvalidAddress)
	}
	if _, ok := Rule(a.State); !ok {
		return fmt.Errorf("%w: unknown state %q", ErrInvalidAddress, a.State)
	}
	if !validZIP(strings.TrimSpace(a.ZIP)) {
		return fmt.Errorf("%w: invalid ZIP %q", ErrInvalidAddress, a.ZIP)
	}
	return nil
}

func validZIP(z string) bool {
	if len(z) == 5 {
		return allDigits(z)
	}
	if len(z) == 10 && z[5] == '-' {
		return allDigits(z[:5]) && allDigits(z[6:])
	}
	return false
}

func allDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return len(s) > 0
}

// RateProvider は買主課税州の税率取得口です。実装は Stripe Tax 等の
// アダプタが担い、本パッケージは分類判定だけを自前で持ちます。
// 戻り値は税率（basis points、1bp=0.01%）。地方税込みの合算率を返すこと。
type RateProvider interface {
	RateBps(state string, addr Address, taxableBaseCents int64) (int64, error)
}

// Quote は住所確定後の見積りです。表示額＝請求額とし、Checkout 側で
// 再計算して増額しない。
type Quote struct {
	State          string
	Classification Classification
	PriceCents     int64 // P
	CouponCents    int64 // C
	TaxCents       int64 // T
	TotalCents     int64 // A = P - C + T
	RateBps        int64 // 適用税率（買主課税州のみ。それ以外は0）
}

// DisplayCents は確認画面の表示総額です。
func (q Quote) DisplayCents() int64 { return q.TotalCents }

// EnsureChargeMatches は請求額が表示額と一致することを検証します。
func (q Quote) EnsureChargeMatches(chargeCents int64) error {
	if chargeCents != q.TotalCents {
		return fmt.Errorf("%w: displayed %d, charge %d", ErrChargeMismatch, q.TotalCents, chargeCents)
	}
	return nil
}

// Calculate は住所確定後に P・C・T・A を計算します。
//
//   - 買主課税州（SD・KY）: provider から税率を取り、課税基礎 P-C に
//     half-up で T を計算する。
//   - 非課税州・売主課税州・sales tax なし州: T=0。provider は呼ばない
//     （HI/NM の買主税混入防止）。
//   - 販売停止4州: ErrStateSuspended。判定表が更新されても停止を優先する。
//   - 未確定州: ErrUndeterminedState。税額0で通さない fail-closed。
func Calculate(priceCents, couponCents int64, addr Address, provider RateProvider) (Quote, error) {
	if priceCents < 0 || couponCents < 0 || couponCents > priceCents {
		return Quote{}, fmt.Errorf("%w: price %d coupon %d", ErrInvalidAmount, priceCents, couponCents)
	}
	if err := addr.Validate(); err != nil {
		return Quote{}, err
	}
	if err := CheckSaleAllowed(addr.State); err != nil {
		return Quote{}, err
	}
	rule, _ := Rule(addr.State)
	q := Quote{
		State:          rule.Code,
		Classification: rule.Classification,
		PriceCents:     priceCents,
		CouponCents:    couponCents,
	}
	base := priceCents - couponCents
	switch rule.Classification {
	case ClassBuyerTaxable:
		if provider == nil {
			return Quote{}, ErrRateRequired
		}
		bps, err := provider.RateBps(rule.Code, addr, base)
		if err != nil {
			return Quote{}, err
		}
		if bps < 0 {
			return Quote{}, fmt.Errorf("%w: negative rate %d bps", ErrInvalidAmount, bps)
		}
		q.RateBps = bps
		q.TaxCents = taxFromBps(base, bps)
	case ClassNonTaxable, ClassSellerTax, ClassNoSalesTax:
		q.TaxCents = 0
	case ClassUndetermined:
		if !rule.OpenUnderThreshold {
			return Quote{}, fmt.Errorf("%w: %s", ErrUndeterminedState, rule.Code)
		}
		// 閾値未満では徴収義務がないため税額0で通す（PA・WV）。
		q.TaxCents = 0
	default:
		return Quote{}, fmt.Errorf("%w: %s", ErrUndeterminedState, rule.Code)
	}
	q.TotalCents = base + q.TaxCents
	return q, nil
}

// taxFromBps は課税基礎×税率をセント単位で half-up 丸めします。
func taxFromBps(baseCents, bps int64) int64 {
	return (baseCents*bps + 5000) / 10000
}

// TaxNote は米国向け表示で価格の隣に付ける税別注記です。
// 申告居住国が米国、または未申告でドル表示の場合に付け、日本向けは
// 税込表示のまま付けない。付ける必要がない場合は空文字を返します。
func TaxNote(declaredCountry, currency string) string {
	us := strings.EqualFold(strings.TrimSpace(declaredCountry), "US")
	undeclaredUSD := strings.TrimSpace(declaredCountry) == "" &&
		strings.EqualFold(strings.TrimSpace(currency), "USD")
	if us || undeclaredUSD {
		return "+ tax"
	}
	return ""
}

// NexusAssessment は economic nexus 監視の判定結果です。
type NexusAssessment struct {
	State               string
	RatioBps            int64 // 閾値に対する到達率（10000=100%）。閾値なしは0
	Notify50            bool  // 50%到達通知
	Notify80            bool  // 80%到達通知（登録着手）
	Exceeded            bool  // 閾値超過
	RegisterAtThreshold bool
}

// AssessNexus は州別売上集計から nexus 到達状況を判定します。
// 監視は申告州と請求先州の両方で集計し、50%・80%で通知、80%で登録に
// 着手する。閾値・測定期間・算入範囲は登録着手時に州当局の一次情報で
// 再確認すること（判定表の閾値は二次情報集約が出典）。
func AssessNexus(state string, salesCents, txCount int64) (NexusAssessment, error) {
	rule, ok := Rule(state)
	if !ok {
		return NexusAssessment{}, fmt.Errorf("%w: unknown state %q", ErrInvalidAddress, state)
	}
	a := NexusAssessment{State: rule.Code, RegisterAtThreshold: rule.RegisterAtThreshold}
	if rule.NexusMode == NexusNone || rule.NexusThresholdCents <= 0 {
		return a, nil
	}
	a.RatioBps = salesCents * 10000 / rule.NexusThresholdCents
	amountHit := salesCents >= rule.NexusThresholdCents
	// SD は「$100,000超」、WA は「$100,000超」、NY は「$500,000超かつ100取引超」。
	// 境界の厳密さは登録着手時の一次確認で確定するため、ここでは到達で
	// 超過扱いにする安全側判定とする。
	txHit := rule.NexusTxThreshold > 0 && txCount >= rule.NexusTxThreshold
	switch rule.NexusMode {
	case NexusAmountOnly:
		a.Exceeded = amountHit
	case NexusAmountOrTx:
		a.Exceeded = amountHit || txHit
	case NexusAmountAndTx:
		a.Exceeded = amountHit && txHit
	}
	a.Notify50 = a.RatioBps >= 5000
	a.Notify80 = a.RatioBps >= 8000
	return a, nil
}
