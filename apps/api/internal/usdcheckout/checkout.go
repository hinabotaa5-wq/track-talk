// Package usdcheckout は米国向け Stripe ドル課金のドメイン基盤です。
//
// 設計前提（米国正本 §11.2・§3・§10、2026-12-12 運営者決定）:
//   - 請求通貨は USD。確認画面で請求先住所を確定してから sales tax T を
//     計算し、P・C・T・A（A = P - C + T）を表示する。表示額＝請求額とし、
//     Checkout 側で税額を再計算して増額しない（automatic_tax は使わない）。
//   - 州別の課税判定は自前判定表（US-02 salestax）で持ち、Stripe Tax は
//     買主課税州（SD・KY）の税率取得だけに使う。HI・NM 等の売主課税州は
//     T=0 固定で、買主税として混入させない。
//   - Radar・3D セキュアは有効化を強制する（CM-12）。Checkout では
//     request_three_d_secure=any を要求する。
//   - 米国購入スイッチ US_PURCHASE_ENABLED は既定 OFF（US-01）。OFF の間は
//     新規 Session を作らない。進行中注文の履行は止めない。
//   - Webhook は署名検証を通過したものだけを処理し、金額・通貨・Session の
//     不整合、決済成立時点の容量超過では自動返金・クーポン復元・枠解放を
//     指示する。二重 Webhook・複数 Session は1注文に集約し、二重返金・
//     二重成立を防ぐ。
//   - 表示通貨は居住国基準（米国ドル、日本円）。未申告の訪問者はブラウザ
//     言語が日本語なら円、それ以外はドル。税別注記は米国向け表示
//     （申告居住国が米国、または未申告でドル表示の場合）に付け、日本向けは
//     税込表示のまま注記を付けない。
//
// 本パッケージは判定と指示の生成までを担い、Stripe API 呼び出し、Webhook
// 受信口、永続化は後続のアダプタ範囲とする。本番 Stripe への書き込みは
// 行わない。日本 Stripe アカウントの USD 決済・返金為替仕様の実機確認は
// US-F12（着手前フラグ）として残課題に明記する。
package usdcheckout

import (
	"errors"
	"fmt"
	"strings"
)

// Currency は表示・請求通貨です。
type Currency string

const (
	CurrencyUSD Currency = "usd"
	CurrencyJPY Currency = "jpy"
)

// Display は表示通貨と税別注記の要否です。
type Display struct {
	Currency Currency
	// TaxNote は価格の隣へ税別注記（"+ tax"）を付ける場合に true。
	TaxNote bool
}

// DisplayFor は申告居住国とブラウザ言語から表示通貨を決めます。
// residenceCountry は申告居住国の ISO コード（"US"・"JP" 等）。空文字は未申告。
// browserLang は表示言語（"ja"・"en" 等）。判定は表示言語ではなく
// 居住国・請求通貨で行い、未申告の場合だけブラウザ言語で補う。
func DisplayFor(residenceCountry, browserLang string) Display {
	switch strings.ToUpper(strings.TrimSpace(residenceCountry)) {
	case "US":
		return Display{Currency: CurrencyUSD, TaxNote: true}
	case "JP":
		return Display{Currency: CurrencyJPY, TaxNote: false}
	case "":
		if isJapanese(browserLang) {
			return Display{Currency: CurrencyJPY, TaxNote: false}
		}
		return Display{Currency: CurrencyUSD, TaxNote: true}
	default:
		// 米国・日本以外の申告は開放対象外。表示はドル・税別注記とし、
		// 購入資格は Session 前ゲートで止める。
		return Display{Currency: CurrencyUSD, TaxNote: true}
	}
}

func isJapanese(lang string) bool {
	l := strings.ToLower(strings.TrimSpace(lang))
	return l == "ja" || strings.HasPrefix(l, "ja-") || strings.HasPrefix(l, "ja_")
}

// Locale は表示言語から Checkout の locale を決めます。
// 日本語表示は "ja"、それ以外は "en"。
func Locale(displayLang string) string {
	if isJapanese(displayLang) {
		return "ja"
	}
	return "en"
}

// Quote は確認画面で確定した金額内訳です。単位はセント。
// A = P - C + T を満たすものだけを有効とする。
type Quote struct {
	PriceCents  int64 // P
	CouponCents int64 // C
	TaxCents    int64 // T（買主課税 sales tax。売主課税州・非課税州は 0）
	TotalCents  int64 // A
}

var (
	ErrInvalidQuote      = errors.New("usdcheckout: invalid quote")
	ErrGateClosed        = errors.New("usdcheckout: purchase gate closed")
	ErrSessionConflict   = errors.New("usdcheckout: session belongs to another order")
	ErrUnknownSession    = errors.New("usdcheckout: unknown session")
	ErrOrderNotFound     = errors.New("usdcheckout: order not found")
	ErrInvalidTransition = errors.New("usdcheckout: invalid order transition")
)

// Validate は内訳の整合を検証します。
func (q Quote) Validate() error {
	if q.PriceCents <= 0 {
		return fmt.Errorf("%w: price must be positive", ErrInvalidQuote)
	}
	if q.CouponCents < 0 || q.CouponCents > q.PriceCents {
		return fmt.Errorf("%w: coupon out of range", ErrInvalidQuote)
	}
	if q.TaxCents < 0 {
		return fmt.Errorf("%w: tax must not be negative", ErrInvalidQuote)
	}
	if want := q.PriceCents - q.CouponCents + q.TaxCents; q.TotalCents != want {
		return fmt.Errorf("%w: total %d != P-C+T %d", ErrInvalidQuote, q.TotalCents, want)
	}
	if q.TotalCents <= 0 {
		return fmt.Errorf("%w: total must be positive", ErrInvalidQuote)
	}
	return nil
}

// Gate は Session 作成前の購入資格判定の入力です。
type Gate struct {
	// USPurchaseEnabled は米国購入スイッチ。既定 OFF。
	USPurchaseEnabled bool
	// ResidenceCountry は申告居住国。"US" 以外は米国課金の対象外。
	ResidenceCountry string
	// AdultAssessed は州別年齢基準（一般18歳、AL・NE 19歳、MS 21歳）を
	// 満たす判定が完了している場合に true。DOB 実値は保持しない（US-01）。
	AdultAssessed bool
	// ReassessmentPending は居住国・州変更の再判定待ちの場合に true。
	ReassessmentPending bool
	// TaxDetermined は sales tax 判定が確定している場合に true。
	// 未確定州は fail-closed で Session を作らない（US-02）。
	TaxDetermined bool
	// CapacityAvailable はコーチの受付枠に空きがある場合に true。
	// 単発は容量満杯で購入不可。プレミアムは購入可で枠待ち注意のため、
	// 呼び出し側で Premium の場合に true として渡す。
	CapacityAvailable bool
}

// CheckGate は Session 前ゲートを判定します。閉じている場合は理由付きで
// ErrGateClosed を返し、Session を作らせない。
func CheckGate(g Gate) error {
	if !g.USPurchaseEnabled {
		return fmt.Errorf("%w: US purchase switch is off", ErrGateClosed)
	}
	if !strings.EqualFold(strings.TrimSpace(g.ResidenceCountry), "US") {
		return fmt.Errorf("%w: residence is not US", ErrGateClosed)
	}
	if g.ReassessmentPending {
		return fmt.Errorf("%w: residence reassessment pending", ErrGateClosed)
	}
	if !g.AdultAssessed {
		return fmt.Errorf("%w: age assessment not completed", ErrGateClosed)
	}
	if !g.TaxDetermined {
		return fmt.Errorf("%w: sales tax undetermined", ErrGateClosed)
	}
	if !g.CapacityAvailable {
		return fmt.Errorf("%w: coach capacity full", ErrGateClosed)
	}
	return nil
}

// CheckoutParams は Stripe Checkout Session 作成パラメータのドメイン表現です。
// 確認画面で確定した総額をそのまま請求し、Checkout 側で再計算しない。
type CheckoutParams struct {
	Currency    Currency
	Locale      string
	AmountCents int64 // 請求総額 A。表示額と一致する
	// AutomaticTax は常に false。税額は確認画面で確定済みであり、
	// Checkout 側の再計算による増額を防ぐ。
	AutomaticTax bool
	// RequestThreeDSecure は常に "any"（CM-12）。
	RequestThreeDSecure string
	// PaymentMethodTypes は "card" だけ。Apple Pay・Google Pay は Stripe 上カードのウォレットとして
	// "card" 指定で出るため、"apple_pay"・"google_pay" を並べて書かない（本体 #2429）。
	// 銀行振込は返金経路が確定するまで許さない（§10）。
	PaymentMethodTypes []string
	// OrderID は冪等キーと Webhook 突合に使う注文 ID。
	OrderID string
}

// BuildCheckoutParams はゲートと内訳を検証して Session パラメータを作ります。
func BuildCheckoutParams(orderID string, q Quote, g Gate, displayLang string) (CheckoutParams, error) {
	if strings.TrimSpace(orderID) == "" {
		return CheckoutParams{}, fmt.Errorf("%w: order id required", ErrInvalidQuote)
	}
	if err := q.Validate(); err != nil {
		return CheckoutParams{}, err
	}
	if err := CheckGate(g); err != nil {
		return CheckoutParams{}, err
	}
	return CheckoutParams{
		Currency:            CurrencyUSD,
		Locale:              Locale(displayLang),
		AmountCents:         q.TotalCents,
		AutomaticTax:        false,
		RequestThreeDSecure: "any",
		PaymentMethodTypes:  []string{"card"},
		OrderID:             orderID,
	}, nil
}

// OrderStatus は注文の決済状態です。
type OrderStatus string

const (
	StatusPending        OrderStatus = "pending"
	StatusPaid           OrderStatus = "paid"
	StatusRefundRequired OrderStatus = "refund_required"
	StatusRefunded       OrderStatus = "refunded"
)

// RefundReason は自動返金の理由です。
type RefundReason string

const (
	ReasonAmountMismatch   RefundReason = "amount_mismatch"
	ReasonCurrencyMismatch RefundReason = "currency_mismatch"
	ReasonCapacityExceeded RefundReason = "capacity_exceeded"
	ReasonDuplicatePayment RefundReason = "duplicate_payment"
)

// Instruction は Webhook 処理の結果としてアダプタが実行すべき指示です。
type Instruction struct {
	OrderID string
	Status  OrderStatus
	// Refund は自動返金を実行する場合に true。請求通貨・元の支払い方法へ
	// 総額 A を返金し、Stripe 手数料が返金されなくても差し引かない。
	Refund       bool
	RefundReason RefundReason
	RefundCents  int64
	// RestoreCoupon はクーポン残高を復元する場合に true（C>0 のときのみ）。
	RestoreCoupon bool
	// ReleaseCapacity は確保した受付枠を解放する場合に true。
	ReleaseCapacity bool
	// Duplicate は二重 Webhook・集約済み Session で状態が変わらなかった場合に true。
	Duplicate bool
}

type order struct {
	id              string
	quote           Quote
	status          OrderStatus
	couponReserved  bool
	capacityHeld    bool
	paidSessionID   string
	refundReason    RefundReason
}

// Ledger は注文・Session・Webhook イベントの集約台帳です。
// 永続化はアダプタ範囲とし、ここでは遷移と冪等化だけを担う。
type Ledger struct {
	orders   map[string]*order
	sessions map[string]string // sessionID -> orderID
	events   map[string]bool   // 処理済み Webhook イベント ID
}

func NewLedger() *Ledger {
	return &Ledger{
		orders:   map[string]*order{},
		sessions: map[string]string{},
		events:   map[string]bool{},
	}
}

// RegisterOrder は確認画面で確定した注文を登録します。
// couponReserved はクーポンを確保済み、capacityHeld は受付枠を確保済みの場合に true。
func (l *Ledger) RegisterOrder(orderID string, q Quote, couponReserved, capacityHeld bool) error {
	if err := q.Validate(); err != nil {
		return err
	}
	if _, ok := l.orders[orderID]; ok {
		return fmt.Errorf("%w: order %s already registered", ErrInvalidTransition, orderID)
	}
	l.orders[orderID] = &order{
		id:             orderID,
		quote:          q,
		status:         StatusPending,
		couponReserved: couponReserved,
		capacityHeld:   capacityHeld,
	}
	return nil
}

// RegisterSession は Checkout Session を注文に紐付けます。
// 同一注文の複数 Session は1注文に集約する。別注文の Session は競合。
func (l *Ledger) RegisterSession(orderID, sessionID string) error {
	if _, ok := l.orders[orderID]; !ok {
		return ErrOrderNotFound
	}
	if existing, ok := l.sessions[sessionID]; ok {
		if existing == orderID {
			return nil
		}
		return ErrSessionConflict
	}
	l.sessions[sessionID] = orderID
	return nil
}

// WebhookEvent は署名検証済み Webhook のドメイン表現です。
// SignatureValid が false のイベントは処理しない（受信口で 400 拒否）。
type WebhookEvent struct {
	EventID        string
	SessionID      string
	SignatureValid bool
	Paid           bool
	AmountCents    int64
	Currency       Currency
	// CapacityAvailable は決済成立時点で受付枠に空きがある場合に true。
	// 確保済みの枠がある注文では true として渡す。
	CapacityAvailable bool
}

// HandleWebhook は決済成立 Webhook を処理し、実行指示を返します。
// 金額・通貨の不整合、容量超過では自動返金・クーポン復元・枠解放を指示する。
// 二重 Webhook は状態を変えず Duplicate を返す。
func (l *Ledger) HandleWebhook(ev WebhookEvent) (Instruction, error) {
	if !ev.SignatureValid {
		return Instruction{}, fmt.Errorf("%w: signature invalid", ErrInvalidTransition)
	}
	if ev.EventID == "" {
		return Instruction{}, fmt.Errorf("%w: event id required", ErrInvalidTransition)
	}
	orderID, ok := l.sessions[ev.SessionID]
	if !ok {
		return Instruction{}, ErrUnknownSession
	}
	o := l.orders[orderID]
	if l.events[ev.EventID] {
		return Instruction{OrderID: orderID, Status: o.status, Duplicate: true}, nil
	}
	l.events[ev.EventID] = true
	if !ev.Paid {
		return Instruction{OrderID: orderID, Status: o.status}, nil
	}
	// 既に成立済みの注文への別 Session 決済は重複請求として返金する。
	if o.status == StatusPaid && o.paidSessionID != ev.SessionID {
		return Instruction{
			OrderID: orderID, Status: o.status,
			Refund: true, RefundReason: ReasonDuplicatePayment, RefundCents: ev.AmountCents,
		}, nil
	}
	if o.status != StatusPending {
		return Instruction{OrderID: orderID, Status: o.status, Duplicate: true}, nil
	}
	if ev.Currency != CurrencyUSD {
		return l.requireRefund(o, ReasonCurrencyMismatch, ev.AmountCents), nil
	}
	if ev.AmountCents != o.quote.TotalCents {
		return l.requireRefund(o, ReasonAmountMismatch, ev.AmountCents), nil
	}
	if !ev.CapacityAvailable {
		return l.requireRefund(o, ReasonCapacityExceeded, ev.AmountCents), nil
	}
	o.status = StatusPaid
	o.paidSessionID = ev.SessionID
	return Instruction{OrderID: orderID, Status: o.status}, nil
}

func (l *Ledger) requireRefund(o *order, reason RefundReason, amountCents int64) Instruction {
	o.status = StatusRefundRequired
	o.refundReason = reason
	inst := Instruction{
		OrderID:         o.id,
		Status:          o.status,
		Refund:          true,
		RefundReason:    reason,
		RefundCents:     amountCents,
		RestoreCoupon:   o.couponReserved && o.quote.CouponCents > 0,
		ReleaseCapacity: o.capacityHeld,
	}
	o.couponReserved = false
	o.capacityHeld = false
	return inst
}

// MarkRefunded は自動返金の実行完了を記録します。
func (l *Ledger) MarkRefunded(orderID string) error {
	o, ok := l.orders[orderID]
	if !ok {
		return ErrOrderNotFound
	}
	if o.status != StatusRefundRequired {
		return fmt.Errorf("%w: order %s is %s", ErrInvalidTransition, orderID, o.status)
	}
	o.status = StatusRefunded
	return nil
}

// Status は注文の現在状態を返します。
func (l *Ledger) Status(orderID string) (OrderStatus, bool) {
	o, ok := l.orders[orderID]
	if !ok {
		return "", false
	}
	return o.status, true
}
