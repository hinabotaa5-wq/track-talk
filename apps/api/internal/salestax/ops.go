package salestax

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// 本ファイルは US-03（sales tax 最終確定・継続申告・納付運用）の運用基盤です。
//
// 前提:
//   - 判定表（table.go）の最終確定と必要州登録は開放判定前（US-F4、受容不可）。
//     最終確定は米国税理士の判定メモ待ち（尾崎会計事務所へ見積もり依頼
//     送信済み・返信待ち）であり、本基盤は現行前提で実装する。未確定州が
//     残る間は米国販売を開始しない。
//   - EIN は未取得。電話申請は運営者が拒否済み、fax 申請案は未承認で、
//     sales tax 登録または外国人コーチ源泉の必要性が確定するまで保留する。
//     本基盤は外部申請・登録・支払いを行わない。
//   - 申告期限日数・trailing nexus 期間・登録抹消条件は州ごとに異なるため、
//     登録時に州当局の一次情報で確認した値を Registration に入れて使う。
//     既定値は運用上の仮置きであり、法令の確定値ではない。

var (
	ErrInvalidRegistration = errors.New("salestax: invalid registration")
	ErrInvalidLedgerEntry  = errors.New("salestax: invalid tax liability entry")
	ErrLiabilityUnderflow  = errors.New("salestax: tax liability would go negative")
)

// SaleRecord は州別売上集計の入力1件です。金額は請求通貨（USD）セント。
type SaleRecord struct {
	OrderID string
	// DeclaredState は申告居住州、BillingState は請求先州。
	// nexus 監視は両方で集計する（US-02 の前提）。
	DeclaredState string
	BillingState  string
	// SalesCents は売上額（課税基礎 P-C）。nexus 閾値の算入範囲は
	// 登録着手時に州当局の一次情報で再確認する。
	SalesCents int64
	// TaxCents は徴収した買主課税 sales tax（T）。売主課税州・非課税州は0。
	TaxCents int64
	Date     time.Time
}

// StateSales は1法域分の売上集計です。
type StateSales struct {
	State      string
	SalesCents int64
	TaxCents   int64
	TxCount    int64
}

// AggregateSales は申告州と請求先州の両方で州別売上を集計します。
// 両州が同じ場合は1回だけ数えます（同一州内での二重計上防止）。
// 異なる場合は保守側として両州に算入します。
func AggregateSales(records []SaleRecord) (map[string]StateSales, error) {
	out := make(map[string]StateSales)
	for _, r := range records {
		if r.SalesCents < 0 || r.TaxCents < 0 {
			return nil, fmt.Errorf("%w: order %s sales %d tax %d", ErrInvalidAmount, r.OrderID, r.SalesCents, r.TaxCents)
		}
		states := []string{strings.ToUpper(strings.TrimSpace(r.DeclaredState))}
		billing := strings.ToUpper(strings.TrimSpace(r.BillingState))
		if billing != "" && billing != states[0] {
			states = append(states, billing)
		}
		for _, code := range states {
			if _, ok := Rule(code); !ok {
				return nil, fmt.Errorf("%w: unknown state %q", ErrInvalidAddress, code)
			}
			s := out[code]
			s.State = code
			s.SalesCents += r.SalesCents
			s.TaxCents += r.TaxCents
			s.TxCount++
			out[code] = s
		}
	}
	return out, nil
}

// NexusAlertLevel は nexus 監視通知の段階です。
type NexusAlertLevel string

const (
	AlertNone     NexusAlertLevel = ""
	Alert50       NexusAlertLevel = "notify_50"
	Alert80       NexusAlertLevel = "notify_80_register"
	AlertExceeded NexusAlertLevel = "exceeded"
)

// NexusAlert は閾値到達通知1件です。80%到達で登録に着手します。
type NexusAlert struct {
	State      string
	Level      NexusAlertLevel
	RatioBps   int64
	SalesCents int64
	TxCount    int64
	// RegisterAtThreshold は閾値到達時に登録が必要な州か（HI・NM・SD・KY・PA）。
	RegisterAtThreshold bool
}

func alertLevel(a NexusAssessment) NexusAlertLevel {
	switch {
	case a.Exceeded:
		return AlertExceeded
	case a.Notify80:
		return Alert80
	case a.Notify50:
		return Alert50
	default:
		return AlertNone
	}
}

func alertRank(l NexusAlertLevel) int {
	switch l {
	case Alert50:
		return 1
	case Alert80:
		return 2
	case AlertExceeded:
		return 3
	default:
		return 0
	}
}

// NexusAlerts は州別集計から現在の通知段階を州コード順に返します。
func NexusAlerts(aggregates map[string]StateSales) ([]NexusAlert, error) {
	var out []NexusAlert
	for _, rule := range AllRules() {
		s, ok := aggregates[rule.Code]
		if !ok {
			continue
		}
		a, err := AssessNexus(rule.Code, s.SalesCents, s.TxCount)
		if err != nil {
			return nil, err
		}
		level := alertLevel(a)
		if level == AlertNone {
			continue
		}
		out = append(out, NexusAlert{
			State:               rule.Code,
			Level:               level,
			RatioBps:            a.RatioBps,
			SalesCents:          s.SalesCents,
			TxCount:             s.TxCount,
			RegisterAtThreshold: rule.RegisterAtThreshold,
		})
	}
	return out, nil
}

// NewNexusAlerts は前回通知済み段階より進んだ州だけを返します。
// 同じ段階の再通知を防ぎ、50%→80%→超過の遷移ごとに1回通知します。
func NewNexusAlerts(previous map[string]NexusAlertLevel, aggregates map[string]StateSales) ([]NexusAlert, error) {
	current, err := NexusAlerts(aggregates)
	if err != nil {
		return nil, err
	}
	var out []NexusAlert
	for _, alert := range current {
		if alertRank(alert.Level) > alertRank(previous[alert.State]) {
			out = append(out, alert)
		}
	}
	return out, nil
}

// FilingFrequency は申告頻度です。州・売上規模で当局が割り当てます。
type FilingFrequency string

const (
	FilingMonthly   FilingFrequency = "monthly"
	FilingQuarterly FilingFrequency = "quarterly"
	FilingAnnual    FilingFrequency = "annual"
)

// Registration は1州分の sales tax 登録と申告運用条件です。
// 期限日数・trailing nexus 期間は登録時に一次情報で確認して入れます。
type Registration struct {
	State           string
	RegisteredOn    time.Time
	Frequency       FilingFrequency
	// DueDaysAfterPeriodEnd は課税期間末から申告・納付期限までの日数。
	// 0 の場合は既定20日（仮置き。登録時に州当局の一次情報で確定する）。
	DueDaysAfterPeriodEnd int
	// TrailingNexusMonths は閾値超過後、nexus が継続する月数。
	// 0 の場合は既定12か月（仮置き。同上）。
	TrailingNexusMonths int
	// DeregisteredOn が非ゼロなら登録抹消済み。最終申告以降の義務は作らない。
	DeregisteredOn time.Time
	// EINRequired は当州登録に EIN が必要と確認できた場合に true。
	// EIN 未取得の間は登録着手前に取得要否を確定する。
	EINRequired bool
}

func (r Registration) dueDays() int {
	if r.DueDaysAfterPeriodEnd > 0 {
		return r.DueDaysAfterPeriodEnd
	}
	return 20
}

func (r Registration) trailingMonths() int {
	if r.TrailingNexusMonths > 0 {
		return r.TrailingNexusMonths
	}
	return 12
}

func (r Registration) validate() error {
	if _, ok := Rule(r.State); !ok {
		return fmt.Errorf("%w: unknown state %q", ErrInvalidRegistration, r.State)
	}
	switch r.Frequency {
	case FilingMonthly, FilingQuarterly, FilingAnnual:
	default:
		return fmt.Errorf("%w: frequency %q", ErrInvalidRegistration, r.Frequency)
	}
	if r.RegisteredOn.IsZero() {
		return fmt.Errorf("%w: registered_on is required", ErrInvalidRegistration)
	}
	if !r.DeregisteredOn.IsZero() && r.DeregisteredOn.Before(r.RegisteredOn) {
		return fmt.Errorf("%w: deregistered before registered", ErrInvalidRegistration)
	}
	return nil
}

// FilingKind は申告カレンダー項目の種類です。
type FilingKind string

const (
	FilingReturn             FilingKind = "return"
	FilingFinalReturn        FilingKind = "final_return_deregistration"
	FilingTrailingNexusCheck FilingKind = "trailing_nexus_check"
)

// FilingObligation は申告カレンダーの1項目です。
type FilingObligation struct {
	State       string
	Kind        FilingKind
	PeriodStart time.Time
	PeriodEnd   time.Time // 期間末日（含む）
	DueDate     time.Time
	// ZeroReturnRequired は売上がなくても申告が必要か。
	// 登録中はゼロ申告も含めて全期間申告する運用とする。
	ZeroReturnRequired bool
}

func periodMonths(f FilingFrequency) int {
	switch f {
	case FilingMonthly:
		return 1
	case FilingQuarterly:
		return 3
	default:
		return 12
	}
}

// periodStartOf は日付を含む課税期間の開始日（暦月・暦四半期・暦年）を返します。
func periodStartOf(f FilingFrequency, t time.Time) time.Time {
	t = time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
	switch f {
	case FilingQuarterly:
		m := ((int(t.Month())-1)/3)*3 + 1
		return time.Date(t.Year(), time.Month(m), 1, 0, 0, 0, 0, time.UTC)
	case FilingAnnual:
		return time.Date(t.Year(), 1, 1, 0, 0, 0, 0, time.UTC)
	default:
		return t
	}
}

// FilingCalendar は登録州の申告カレンダーを [from, to] の期限範囲で生成します。
//
//   - 登録期間中の全課税期間に申告義務を作り、ゼロ申告も含める
//     （ZeroReturnRequired=true）。
//   - 登録抹消日が入っている場合は、抹消日を含む期間を最終申告
//     （FilingFinalReturn）とし、それ以降の期間は作らない。
//   - trailing nexus 確認項目は TrailingNexusCheck で別途生成する。
func FilingCalendar(reg Registration, from, to time.Time) ([]FilingObligation, error) {
	if err := reg.validate(); err != nil {
		return nil, err
	}
	months := periodMonths(reg.Frequency)
	start := periodStartOf(reg.Frequency, reg.RegisteredOn)
	var out []FilingObligation
	for {
		end := start.AddDate(0, months, -1)
		due := end.AddDate(0, 0, reg.dueDays())
		kind := FilingReturn
		last := false
		if !reg.DeregisteredOn.IsZero() && !reg.DeregisteredOn.After(end) {
			kind = FilingFinalReturn
			last = true
		}
		if !due.Before(from) && !due.After(to) {
			out = append(out, FilingObligation{
				State:              strings.ToUpper(strings.TrimSpace(reg.State)),
				Kind:               kind,
				PeriodStart:        start,
				PeriodEnd:          end,
				DueDate:            due,
				ZeroReturnRequired: true,
			})
		}
		if last || due.After(to) {
			break
		}
		start = start.AddDate(0, months, 0)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].DueDate.Equal(out[j].DueDate) {
			return out[i].DueDate.Before(out[j].DueDate)
		}
		return out[i].State < out[j].State
	})
	return out, nil
}

// TrailingNexusUntil は閾値超過日から trailing nexus が継続する末日を返します。
// 期間は州ごとに異なるため登録条件（既定12か月・仮置き）で計算します。
func TrailingNexusUntil(reg Registration, exceededOn time.Time) time.Time {
	return exceededOn.AddDate(0, reg.trailingMonths(), -1)
}

// TrailingNexusCheck は trailing nexus 期間末の確認項目を作ります。
// 期間中は登録・申告を継続し、期間末に登録抹消可否を判定します。
func TrailingNexusCheck(reg Registration, exceededOn time.Time) (FilingObligation, error) {
	if err := reg.validate(); err != nil {
		return FilingObligation{}, err
	}
	until := TrailingNexusUntil(reg, exceededOn)
	return FilingObligation{
		State:              strings.ToUpper(strings.TrimSpace(reg.State)),
		Kind:               FilingTrailingNexusCheck,
		PeriodStart:        exceededOn,
		PeriodEnd:          until,
		DueDate:            until,
		ZeroReturnRequired: true,
	}, nil
}

// DeregistrationAssessment は登録抹消可否の判定です。
type DeregistrationAssessment struct {
	State    string
	Eligible bool
	Reason   string
}

// AssessDeregistration は登録抹消可否を判定します。
// trailing nexus 期間中、または直近集計が閾値以上の間は抹消できません。
// 抹消条件の最終確定は州当局の一次情報と税理士判定による。
func AssessDeregistration(reg Registration, sales StateSales, lastExceededOn, today time.Time) (DeregistrationAssessment, error) {
	if err := reg.validate(); err != nil {
		return DeregistrationAssessment{}, err
	}
	code := strings.ToUpper(strings.TrimSpace(reg.State))
	a := DeregistrationAssessment{State: code}
	if !reg.DeregisteredOn.IsZero() {
		a.Reason = "already deregistered"
		return a, nil
	}
	if !lastExceededOn.IsZero() && !today.After(TrailingNexusUntil(reg, lastExceededOn)) {
		a.Reason = "trailing nexus period is still running"
		return a, nil
	}
	assessment, err := AssessNexus(code, sales.SalesCents, sales.TxCount)
	if err != nil {
		return DeregistrationAssessment{}, err
	}
	if assessment.Exceeded {
		a.Reason = "current sales still exceed the nexus threshold"
		return a, nil
	}
	a.Eligible = true
	a.Reason = "trailing nexus ended and sales are below the threshold; confirm state conditions before deregistering"
	return a, nil
}

// RateChange は税率変更です。発効日以降の注文に新税率を適用します。
type RateChange struct {
	State         string
	OldBps        int64
	NewBps        int64
	EffectiveFrom time.Time
}

// RateForDate は注文日時点の適用税率を返します。
// 税率変更は遡及適用せず、発効日以降の注文だけに新税率を使います。
// 確定済み注文の税額は変更しません。
func RateForDate(baseBps int64, changes []RateChange, state string, date time.Time) int64 {
	rate := baseBps
	var latest time.Time
	for _, c := range changes {
		if !strings.EqualFold(c.State, state) {
			continue
		}
		if date.Before(c.EffectiveFrom) {
			continue
		}
		if latest.IsZero() || c.EffectiveFrom.After(latest) {
			latest = c.EffectiveFrom
			rate = c.NewBps
		}
	}
	return rate
}

// TaxAdjustment は返金等に伴う税調整の確定結果です。
// 州表（州当局の税率表で計算した税額）を優先し、顧客へ返した税額との
// 差額は運営者負担として分離記録します（CM-06 の州表差額分離と接続）。
type TaxAdjustment struct {
	State string
	// CustomerTaxRefundCents は顧客へ返金した税額（Tk_prop 等）。
	CustomerTaxRefundCents int64
	// StateTableAdjustmentCents は州表優先で確定した申告上の税調整額。
	StateTableAdjustmentCents int64
	// OperatorBurdenCents は差額の運営者負担分。
	// 顧客返金税額が州表調整額を上回る分は運営者が負担し、
	// 下回る分（州へ余分に戻る分）は運営者の利益にせず州へ納める。
	OperatorBurdenCents int64
	// ExcessToStateCents は州表調整額が顧客返金税額を上回る分。
	ExcessToStateCents int64
}

// ResolveTaxAdjustment は州表優先で税調整を確定します。
func ResolveTaxAdjustment(state string, customerTaxRefundCents, stateTableAdjustmentCents int64) (TaxAdjustment, error) {
	if _, ok := Rule(state); !ok {
		return TaxAdjustment{}, fmt.Errorf("%w: unknown state %q", ErrInvalidAddress, state)
	}
	if customerTaxRefundCents < 0 || stateTableAdjustmentCents < 0 {
		return TaxAdjustment{}, fmt.Errorf("%w: refund %d table %d", ErrInvalidAmount, customerTaxRefundCents, stateTableAdjustmentCents)
	}
	adj := TaxAdjustment{
		State:                     strings.ToUpper(strings.TrimSpace(state)),
		CustomerTaxRefundCents:    customerTaxRefundCents,
		StateTableAdjustmentCents: stateTableAdjustmentCents,
	}
	if customerTaxRefundCents > stateTableAdjustmentCents {
		adj.OperatorBurdenCents = customerTaxRefundCents - stateTableAdjustmentCents
	} else {
		adj.ExcessToStateCents = stateTableAdjustmentCents - customerTaxRefundCents
	}
	return adj, nil
}

// LiabilityKind は税預り金台帳の区分です。
type LiabilityKind string

const (
	LiabilityCollect LiabilityKind = "collect"  // 徴収（預り金増）
	LiabilityRemit   LiabilityKind = "remit"    // 納付（預り金減）
	LiabilityRefund  LiabilityKind = "refund"   // 顧客への税返金（預り金減）
	LiabilityBurden  LiabilityKind = "burden"   // 州表差額の運営者負担（費用。預り金は動かさない）
)

// LiabilityEntry は税預り金台帳の追記専用エントリです。
// Key は冪等キー（注文ID＋イベントID等）。同じ Key の再送は無変化です。
type LiabilityEntry struct {
	Key         string
	State       string
	Kind        LiabilityKind
	AmountCents int64
	Date        time.Time
}

// TaxLiabilityLedger は州別の税預り金残高を管理します。
//
// 二重計上防止:
//   - 同じ冪等キーのエントリは1回だけ適用する（Webhook 再送・返金再送対策）。
//   - 州表差額の運営者負担（LiabilityBurden）は費用として分離記録し、
//     預り金残高を再度減らさない。顧客への税返金で預り金は1回だけ減る。
//   - 納付・返金で残高が負になるエントリは拒否する。
type TaxLiabilityLedger struct {
	applied  map[string]bool
	balances map[string]int64
	burdens  map[string]int64
	entries  []LiabilityEntry
}

func NewTaxLiabilityLedger() *TaxLiabilityLedger {
	return &TaxLiabilityLedger{
		applied:  make(map[string]bool),
		balances: make(map[string]int64),
		burdens:  make(map[string]int64),
	}
}

// Apply はエントリを1回だけ適用します。再送は applied=false で無変化です。
func (l *TaxLiabilityLedger) Apply(e LiabilityEntry) (bool, error) {
	if strings.TrimSpace(e.Key) == "" {
		return false, fmt.Errorf("%w: key is required", ErrInvalidLedgerEntry)
	}
	code := strings.ToUpper(strings.TrimSpace(e.State))
	if _, ok := Rule(code); !ok {
		return false, fmt.Errorf("%w: unknown state %q", ErrInvalidLedgerEntry, e.State)
	}
	if e.AmountCents < 0 {
		return false, fmt.Errorf("%w: negative amount %d", ErrInvalidLedgerEntry, e.AmountCents)
	}
	if l.applied[e.Key] {
		return false, nil
	}
	switch e.Kind {
	case LiabilityCollect:
		l.balances[code] += e.AmountCents
	case LiabilityRemit, LiabilityRefund:
		if l.balances[code] < e.AmountCents {
			return false, fmt.Errorf("%w: state %s balance %d amount %d", ErrLiabilityUnderflow, code, l.balances[code], e.AmountCents)
		}
		l.balances[code] -= e.AmountCents
	case LiabilityBurden:
		// 運営者負担は費用分離のみ。預り金残高は動かさない。
		l.burdens[code] += e.AmountCents
	default:
		return false, fmt.Errorf("%w: kind %q", ErrInvalidLedgerEntry, e.Kind)
	}
	e.State = code
	l.applied[e.Key] = true
	l.entries = append(l.entries, e)
	return true, nil
}

// ApplyAdjustment は税調整を台帳へ反映します。
// 顧客税返金で預り金を1回だけ取り崩し、州表差額の運営者負担は
// 費用として分離します。同じ eventKey の再送は全体が無変化です。
func (l *TaxLiabilityLedger) ApplyAdjustment(eventKey string, adj TaxAdjustment, date time.Time) (bool, error) {
	if strings.TrimSpace(eventKey) == "" {
		return false, fmt.Errorf("%w: key is required", ErrInvalidLedgerEntry)
	}
	if l.applied[eventKey+":refund"] {
		return false, nil
	}
	applied, err := l.Apply(LiabilityEntry{
		Key: eventKey + ":refund", State: adj.State, Kind: LiabilityRefund,
		AmountCents: adj.CustomerTaxRefundCents, Date: date,
	})
	if err != nil || !applied {
		return applied, err
	}
	if adj.OperatorBurdenCents > 0 {
		if _, err := l.Apply(LiabilityEntry{
			Key: eventKey + ":burden", State: adj.State, Kind: LiabilityBurden,
			AmountCents: adj.OperatorBurdenCents, Date: date,
		}); err != nil {
			return true, err
		}
	}
	return true, nil
}

// Balance は州別の税預り金残高を返します。
func (l *TaxLiabilityLedger) Balance(state string) int64 {
	return l.balances[strings.ToUpper(strings.TrimSpace(state))]
}

// OperatorBurden は州別の運営者負担累計（費用）を返します。
func (l *TaxLiabilityLedger) OperatorBurden(state string) int64 {
	return l.burdens[strings.ToUpper(strings.TrimSpace(state))]
}

// Entries は適用済みエントリを追記順に返します（会計集計・照合用）。
func (l *TaxLiabilityLedger) Entries() []LiabilityEntry {
	out := make([]LiabilityEntry, len(l.entries))
	copy(out, l.entries)
	return out
}
