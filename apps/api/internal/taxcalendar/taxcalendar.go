// Package taxcalendar は米国開放に向けた税務カレンダーです（US-08）。
//
// 設計前提（2026-12-12 運営者決定・Issue #1702 埋め込み仕様）:
//   - ECI／PE・Form 1042・州税・sales tax の期限・預託・登録経路を
//     カレンダーで管理する。1099 体制は作らない。日本在住個人事業主で
//     米国法人・支店がなく米国で事業活動を行わない現行形態では、
//     米国在住者への販売開始自体で Form 1099-NEC の発行義務は生じない
//     （税理士回答170982に基づく採用判断）。米国法人・子会社・支店の
//     設立、または米国での継続的な商業取引への形態変更が再判定
//     トリガーであり、ECI／PE の根拠記録と1099の根拠記録は分離して
//     保持する。暦年支払額集計と再判定材料を本パッケージで管理する。
//   - 外国人×米国役務の支払いは、原則30%源泉と Form 1042/1042-S の
//     要否を支払い前に判定し、必要な場合は EIN 取得・預託経路・
//     申告代行を最初の支払い前に構築する。税務身分未確認の間は
//     支払いを許可しない（fail-closed）。米国コーチの作業地が米国の
//     支払いは日本源泉所得ではなく、日本の源泉徴収・非居住者支払調書は
//     不要とする。
//   - EIN は必要性確定後に fax 申請する（電話申請は運営者拒否済み）。
//     本パッケージは EIN 申請の経路として fax 以外を受け付けない。
//   - 日本の消費税：米国在住者への販売は電気通信利用役務として
//     受領者の住所で判定し、国外取引（不課税）とする。輸出免税では
//     ない。非居住者であることの証拠（氏名、米国住所、居住国申告、
//     Stripe の請求先住所・カード発行国、購入時IP履歴、規約の対象者
//     表示）を組み合わせて保持し、保持期間は課税期間終了後2か月
//     経過日から7年とする。証拠そのもの（個人情報）は本パッケージに
//     持たず、有無だけを記録する。
//   - ドル建て記録は注文ごとに決済日・提供日・USD・割引・手数料・
//     返金・円受取額・為替を記録し Stripe と突合する。会計は認識日の
//     TTM を使い、月次表示レートは会計に使わない。プレミアムは
//     前受金として提供ごとに収益認識し、返金は前受金から控除し、
//     失効は返金義務消滅時に認識する。
//   - 外部申請・送信はしない。本パッケージは期限・判定・集計の
//     仕組みまでを担い、永続化と通知送信は呼び出し側のアダプタが担う。
package taxcalendar

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// ObligationKind は税務義務の種類です。
type ObligationKind string

const (
	// ObligationSalesTaxRegistration は sales tax 登録。
	ObligationSalesTaxRegistration ObligationKind = "sales_tax_registration"
	// ObligationSalesTaxFiling は sales tax 申告（ゼロ申告含む）。
	ObligationSalesTaxFiling ObligationKind = "sales_tax_filing"
	// ObligationSalesTaxPayment は sales tax 納付。
	ObligationSalesTaxPayment ObligationKind = "sales_tax_payment"
	// ObligationWithholdingDeposit は源泉徴収税の預託。
	ObligationWithholdingDeposit ObligationKind = "withholding_deposit"
	// ObligationForm1042Filing は Form 1042 の申告。
	ObligationForm1042Filing ObligationKind = "form_1042_filing"
	// ObligationForm1042SDelivery は Form 1042-S の交付。
	ObligationForm1042SDelivery ObligationKind = "form_1042s_delivery"
	// ObligationEINApplication は EIN 申請（必要性確定後、fax のみ）。
	ObligationEINApplication ObligationKind = "ein_application"
	// ObligationStateTax は州税の申告・納付。
	ObligationStateTax ObligationKind = "state_tax"
	// ObligationECIPEReview は ECI／PE・1099 根拠の再判定確認。
	ObligationECIPEReview ObligationKind = "eci_pe_review"
)

// Route は義務の履行経路です。
type Route string

const (
	// RouteFax は fax 申請。EIN はこの経路のみ。
	RouteFax Route = "fax"
	// RouteStatePortal は州の申告ポータル。
	RouteStatePortal Route = "state_portal"
	// RouteTaxAccountant は税理士・申告代行経由。
	RouteTaxAccountant Route = "tax_accountant"
	// RouteBankDeposit は金融機関への預託・納付。
	RouteBankDeposit Route = "bank_deposit"
	// RouteInternalReview は内部確認（再判定等）。
	RouteInternalReview Route = "internal_review"
)

// ObligationStatus は義務の状態です。
type ObligationStatus string

const (
	// StatusPending は未了。
	StatusPending ObligationStatus = "pending"
	// StatusDone は完了。
	StatusDone ObligationStatus = "done"
	// StatusNotApplicable は対象外と判定済み。
	StatusNotApplicable ObligationStatus = "not_applicable"
)

// Obligation は税務期限1件です。預託が必要な義務は DepositRequired で
// 明示し、期限・経路と合わせてカレンダーで管理します。
type Obligation struct {
	ID              string
	Kind            ObligationKind
	Jurisdiction    string // 州コード、"US"（連邦）、"JP" 等
	DueDate         time.Time
	Route           Route
	DepositRequired bool
	Status          ObligationStatus
	CompletedAt     time.Time
	Note            string
}

// Calendar は税務義務の集合です。
type Calendar struct {
	obligations map[string]*Obligation
}

// NewCalendar は空のカレンダーを返します。
func NewCalendar() *Calendar {
	return &Calendar{obligations: map[string]*Obligation{}}
}

// Add は義務を追加します。EIN 申請は fax 経路以外を受け付けません
// （電話申請は運営者拒否済み）。
func (c *Calendar) Add(o Obligation) error {
	if strings.TrimSpace(o.ID) == "" {
		return errors.New("taxcalendar: obligation id is required")
	}
	if o.Kind == "" || o.DueDate.IsZero() || o.Route == "" {
		return errors.New("taxcalendar: kind, due date and route are required")
	}
	if o.Kind == ObligationEINApplication && o.Route != RouteFax {
		return errors.New("taxcalendar: EIN application route must be fax")
	}
	if _, exists := c.obligations[o.ID]; exists {
		return fmt.Errorf("taxcalendar: obligation %q already exists", o.ID)
	}
	if o.Status == "" {
		o.Status = StatusPending
	}
	ob := o
	c.obligations[o.ID] = &ob
	return nil
}

// Complete は義務を完了にします。
func (c *Calendar) Complete(id string, at time.Time) error {
	o, ok := c.obligations[id]
	if !ok {
		return fmt.Errorf("taxcalendar: obligation %q not found", id)
	}
	o.Status = StatusDone
	o.CompletedAt = at
	return nil
}

// Upcoming は基準日から指定日数以内に期限が来る未了義務を、
// 期限の早い順に返します。期限超過の未了義務も含みます。
func (c *Calendar) Upcoming(from time.Time, withinDays int) []Obligation {
	limit := from.AddDate(0, 0, withinDays)
	var out []Obligation
	for _, o := range c.obligations {
		if o.Status != StatusPending {
			continue
		}
		if o.DueDate.After(limit) {
			continue
		}
		out = append(out, *o)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].DueDate.Equal(out[j].DueDate) {
			return out[i].DueDate.Before(out[j].DueDate)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// Overdue は期限を過ぎた未了義務を返します。
func (c *Calendar) Overdue(now time.Time) []Obligation {
	var out []Obligation
	for _, o := range c.obligations {
		if o.Status == StatusPending && o.DueDate.Before(now) {
			out = append(out, *o)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].DueDate.Equal(out[j].DueDate) {
			return out[i].DueDate.Before(out[j].DueDate)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// Payment はコーチへの支払い1件です。金額は合意通貨の最小単位
// （USD ならセント）で記録します。
type Payment struct {
	CoachID     string
	PaidAt      time.Time
	AmountCents int64
	Currency    string
}

// Ledger はコーチ支払いの記録です。
type Ledger struct {
	payments []Payment
}

// Record は支払いを記録します。
func (l *Ledger) Record(p Payment) error {
	if strings.TrimSpace(p.CoachID) == "" || p.PaidAt.IsZero() {
		return errors.New("taxcalendar: coach id and paid time are required")
	}
	if p.AmountCents < 0 {
		return errors.New("taxcalendar: amount must not be negative")
	}
	if strings.TrimSpace(p.Currency) == "" {
		return errors.New("taxcalendar: currency is required")
	}
	l.payments = append(l.payments, p)
	return nil
}

// CalendarYearTotals は指定した暦年の支払額をコーチ別・通貨別に
// 集計して返します。キーは "coachID|currency" です。
func (l *Ledger) CalendarYearTotals(year int) map[string]int64 {
	totals := map[string]int64{}
	for _, p := range l.payments {
		if p.PaidAt.Year() != year {
			continue
		}
		totals[p.CoachID+"|"+strings.ToUpper(p.Currency)] += p.AmountCents
	}
	return totals
}

// CoachTotal は指定コーチ・暦年・通貨の支払額合計を返します。
func (l *Ledger) CoachTotal(coachID string, year int, currency string) int64 {
	return l.CalendarYearTotals(year)[coachID+"|"+strings.ToUpper(currency)]
}

// TaxStatus はコーチの税務身分の確認状態です。
type TaxStatus string

const (
	// TaxStatusUnconfirmed は未確認。支払いを許可しない。
	TaxStatusUnconfirmed TaxStatus = "unconfirmed"
	// TaxStatusUSPerson は米国人（市民・居住者）として確認済み。
	TaxStatusUSPerson TaxStatus = "us_person"
	// TaxStatusForeign は外国人として確認済み。
	TaxStatusForeign TaxStatus = "foreign"
)

// CoachTaxProfile は支払い前判定に使うコーチの税務前提です。
type CoachTaxProfile struct {
	CoachID     string
	TaxStatus   TaxStatus
	WorkCountry string // 就労国。空なら未確認として扱う
	// WithholdingSetupDone は源泉・預託・Form 1042/1042-S・EIN 体制の
	// 構築完了。外国人×米国役務の最初の支払い前に必要。
	WithholdingSetupDone bool
}

// WithholdingRatePercent は外国人×米国役務の原則源泉税率です。
const WithholdingRatePercent = 30

// PaymentDecision は支払い前判定の結果です。
type PaymentDecision struct {
	Allowed              bool
	RequiresWithholding  bool
	WithholdingRatePct   int
	RequiresForm1042     bool
	RequiresEIN          bool
	RequiresDepositRoute bool
	Reasons              []string
}

// AssessPayment は支払い前に源泉・1042 判定を発動します。
// 税務身分または就労国が未確認なら支払いを許可しません。
// 外国人×米国役務では原則30%源泉と Form 1042/1042-S、EIN・預託
// 経路の構築完了を最初の支払い前に要求します。
func AssessPayment(p CoachTaxProfile) PaymentDecision {
	var d PaymentDecision
	if p.TaxStatus == TaxStatusUnconfirmed || p.TaxStatus == "" {
		d.Reasons = append(d.Reasons, "tax_status_unconfirmed")
		return d
	}
	if strings.TrimSpace(p.WorkCountry) == "" {
		d.Reasons = append(d.Reasons, "work_country_unconfirmed")
		return d
	}
	if p.TaxStatus == TaxStatusForeign &&
		strings.EqualFold(strings.TrimSpace(p.WorkCountry), "US") {
		d.RequiresWithholding = true
		d.WithholdingRatePct = WithholdingRatePercent
		d.RequiresForm1042 = true
		d.RequiresEIN = true
		d.RequiresDepositRoute = true
		if !p.WithholdingSetupDone {
			d.Reasons = append(d.Reasons, "withholding_setup_incomplete")
			return d
		}
	}
	d.Allowed = true
	return d
}

// Form1099MechanismEnabled は1099発行の仕組みを持つかどうかです。
// 現行形態では発行義務がなく、体制は作りません。
const Form1099MechanismEnabled = false

// RejudgmentTriggers は ECI／PE・1099 の再判定トリガーです。
// いずれかに該当したら根拠を再判定します。
func RejudgmentTriggers() []string {
	return []string{
		"us_corporation_established",
		"us_subsidiary_established",
		"us_branch_established",
		"continuous_us_commercial_activity",
	}
}

// BasisKind は根拠記録の種類です。ECI／PE と1099は分離して保持します。
type BasisKind string

const (
	// BasisECIPE は ECI／PE の根拠記録。
	BasisECIPE BasisKind = "eci_pe"
	// BasisForm1099 は Form 1099-NEC の根拠記録。
	BasisForm1099 BasisKind = "form_1099"
)

// BasisRecord は税務判断の根拠記録です。
type BasisRecord struct {
	Kind       BasisKind
	Statement  string
	RecordedAt time.Time
	// Trigger は再判定のきっかけ。初回記録では空でよい。
	Trigger string
}

// BasisRecords は分離保持された根拠記録の集合です。
type BasisRecords struct {
	records []BasisRecord
}

// Record は根拠記録を追加します。種類と根拠文と記録日時が必要です。
func (b *BasisRecords) Record(r BasisRecord) error {
	if r.Kind != BasisECIPE && r.Kind != BasisForm1099 {
		return errors.New("taxcalendar: basis kind must be eci_pe or form_1099")
	}
	if strings.TrimSpace(r.Statement) == "" || r.RecordedAt.IsZero() {
		return errors.New("taxcalendar: basis statement and recorded time are required")
	}
	b.records = append(b.records, r)
	return nil
}

// ByKind は指定種類の根拠記録だけを返します。
func (b *BasisRecords) ByKind(kind BasisKind) []BasisRecord {
	var out []BasisRecord
	for _, r := range b.records {
		if r.Kind == kind {
			out = append(out, r)
		}
	}
	return out
}

// Form1099Required は現行形態で Form 1099-NEC の発行義務があるかを
// 返します。発行の仕組みは作らず、再判定トリガー該当時に見直します。
// 根拠は管理画面（税務カレンダー）でそのまま読める日本語にする。関数名などの内部向けの語は入れない
// （再判定のきっかけは RejudgmentTriggers を別の項目で返す）。
func Form1099Required() (bool, string) {
	return false, "米国に法人・子会社・支店がなく、今の形態では米国での事業活動もないため。" +
		"米国に法人・子会社・支店を作ったときや、米国で継続して事業を行うようになったときは見直します"
}

// NonresidentEvidence は日本の消費税における非居住者証拠の有無です。
// 証拠そのもの（氏名・住所等の個人情報）は持たず、有無だけを記録
// します。米国在住者への販売は国外取引（不課税）です。
type NonresidentEvidence struct {
	OrderID                string
	HasBuyerName           bool
	HasUSAddress           bool
	HasResidenceDeclaration bool
	HasStripeBillingAddress bool
	HasCardIssuingCountry  bool
	HasPurchaseIPHistory   bool
	HasTermsAudienceNotice bool
	// TaxablePeriodEnd は課税期間の終了日。保持期間の起算に使う。
	TaxablePeriodEnd time.Time
}

// Complete は証拠が組み合わせとして揃っているかを返します。
func (e NonresidentEvidence) Complete() bool {
	return e.HasBuyerName && e.HasUSAddress && e.HasResidenceDeclaration &&
		e.HasStripeBillingAddress && e.HasCardIssuingCountry &&
		e.HasPurchaseIPHistory && e.HasTermsAudienceNotice
}

// RetentionUntil は証拠の保持期限を返します。
// 課税期間終了後2か月経過日から7年です。月末日は移動先の月の
// 末日に丸めます（例：12月31日の2か月後は2月末日）。
func (e NonresidentEvidence) RetentionUntil() time.Time {
	return addMonthsClamped(addMonthsClamped(e.TaxablePeriodEnd, 2), 84)
}

func addMonthsClamped(t time.Time, months int) time.Time {
	year, month, day := t.Date()
	total := int(month) - 1 + months
	year += total / 12
	month = time.Month(total%12 + 1)
	// 移動先の月の末日を求める。
	lastDay := time.Date(year, month+1, 0, 0, 0, 0, 0, t.Location()).Day()
	if day > lastDay {
		day = lastDay
	}
	return time.Date(year, month, day,
		t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), t.Location())
}

// CanDelete は証拠を削除してよいかを返します。保持期限を過ぎるまでは
// 削除できません。証拠が不完全な場合も、不足の解消まで削除しません。
func (e NonresidentEvidence) CanDelete(now time.Time) bool {
	if e.TaxablePeriodEnd.IsZero() || !e.Complete() {
		return false
	}
	return !now.Before(e.RetentionUntil())
}

// OrderTaxRecord はドル建て注文の税務記録です。注文ごとに記録し
// Stripe と突合します。会計換算は認識日の TTM を使い、月次表示
// レートは会計に使いません。
type OrderTaxRecord struct {
	OrderID       string
	PaidAt        time.Time
	DeliveredAt   time.Time
	AmountUSDCents   int64
	DiscountUSDCents int64
	FeeUSDCents      int64
	RefundUSDCents   int64
	ReceivedJPY      int64
	// TTMRate は認識日の TTM（円／ドル）。月次表示レートではない。
	TTMRate    float64
	TTMDate    time.Time
	Reconciled bool // Stripe と突合済み
}

// Validate は突合に必要な記録が揃っているかを返します。
func (r OrderTaxRecord) Validate() error {
	if strings.TrimSpace(r.OrderID) == "" || r.PaidAt.IsZero() {
		return errors.New("taxcalendar: order id and paid time are required")
	}
	if r.AmountUSDCents < 0 || r.DiscountUSDCents < 0 ||
		r.FeeUSDCents < 0 || r.RefundUSDCents < 0 || r.ReceivedJPY < 0 {
		return errors.New("taxcalendar: amounts must not be negative")
	}
	if r.TTMRate <= 0 || r.TTMDate.IsZero() {
		return errors.New("taxcalendar: recognition-date TTM rate and date are required")
	}
	return nil
}

// PremiumDeferred はプレミアム前受金の収益認識です。提供ごとに
// 認識し、返金は前受金から控除し、失効は返金義務消滅時に認識します。
type PremiumDeferred struct {
	TotalJPY    int64
	Sessions    int // 合計本数（プレミアムは最大5本）
	Delivered   int
	RefundedJPY int64
	// RefundObligationExtinguished は失効等で返金義務が消滅した状態。
	RefundObligationExtinguished bool
}

// RecognizedJPY は現時点で収益認識する額を返します。
func (p PremiumDeferred) RecognizedJPY() int64 {
	if p.Sessions <= 0 || p.TotalJPY <= 0 {
		return 0
	}
	net := p.TotalJPY - p.RefundedJPY
	if net < 0 {
		net = 0
	}
	if p.RefundObligationExtinguished || p.Delivered >= p.Sessions {
		return net
	}
	if p.Delivered <= 0 {
		return 0
	}
	return net * int64(p.Delivered) / int64(p.Sessions)
}

// DeferredJPY は前受金として残る額を返します。
func (p PremiumDeferred) DeferredJPY() int64 {
	net := p.TotalJPY - p.RefundedJPY
	if net < 0 {
		net = 0
	}
	return net - p.RecognizedJPY()
}
