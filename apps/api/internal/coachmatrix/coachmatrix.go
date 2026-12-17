// Package coachmatrix は米国開放に向けたコーチ別判定マトリクスと
// 最終同意の記録基盤です（US-07）。
//
// 設計前提（2026-12-12 運営者決定・Issue #1701 埋め込み仕様）:
//   - 対象コーチは7名（松尾、Glenn、Cravon、Elliot、Nigel、Marcellus、
//     黒木）。全員が米国販売の対象だが、販売可能化は本マトリクスの
//     全判定が揃ってからとする。
//   - CA（カリフォルニア）在住・就労コーチは使わない。就労地が CA の
//     コーチは判定結果にかかわらず販売可能にならない（fail-closed）。
//   - 就労地・税務身分の確認は販売前必須にせず、初回支払い前に
//     確認完了を必須とする（2026-12-14 02:06 運営者決定）。未確認でも
//     販売・受付開始は可だが、送金は確認完了まで行わない
//     （PaymentReady で判定）。外国人×米国役務の場合は、源泉徴収・
//     Form 1042/1042-S・EIN の要否判定と必要な体制構築も最初の
//     支払い前に完了する。Wise（受け取り口座）も同様に販売前必須に
//     しないため、本パッケージに Wise 用フィールドは持たない。
//   - ABC／IRS／FLSA／保険／フリーランス法／契約必須項目の判定が
//     未了（pending）または不適合（fail）の間は販売可能にならない。
//     AZ Declaration of Independent Business Status は任意のため
//     ゲートにしない。NY Freelance Isn't Free Act は120日合算800ドル
//     以上で書面契約が必須になるため、その条件を満たしたら書面契約
//     なしでは販売可能にならない（合算600ドル超の監視・報告は
//     別途 cron が担う）。
//   - 価格はコーチ本人が決めるものなので公開ゲートにしない
//     （2026-12-12 運営者決定）。本パッケージは価格を判定材料に
//     持たない。プレミアムは準備できたコーチのみで、単発の販売
//     可否とは分離する。
//   - 就労州・就労国が変わったら再判定待ちにし、再判定完了まで
//     販売を止める。再判定手順は記録に残す。
//   - 最終同意は版と日時を記録する。本人確認の実作業とコーチへの
//     確認送信は運営者が行い、本パッケージは判定記録の仕組みまでを
//     担う。外部送信はしない。
package coachmatrix

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Judgment は判定項目1件の結果です。
type Judgment string

const (
	// JudgmentPending は未判定・確認待ち。
	JudgmentPending Judgment = "pending"
	// JudgmentPass は適合。
	JudgmentPass Judgment = "pass"
	// JudgmentFail は不適合。販売可能にならない。
	JudgmentFail Judgment = "fail"
	// JudgmentNotApplicable は対象外（例：日本就労コーチの ABC 判定）。
	JudgmentNotApplicable Judgment = "not_applicable"
)

// TaxStatus はコーチの税務身分の確認状態です。
type TaxStatus string

const (
	// TaxStatusUnconfirmed は未確認。販売は可だが、初回支払い前に確認完了が必要。
	TaxStatusUnconfirmed TaxStatus = "unconfirmed"
	// TaxStatusUSPerson は米国人（市民・居住者）として確認済み。
	TaxStatusUSPerson TaxStatus = "us_person"
	// TaxStatusForeign は外国人として確認済み。
	TaxStatusForeign TaxStatus = "foreign"
)

// WorkLocation は就労地です。Country が空なら未確認として扱います。
// State は米国就労時の州コード（DC 含む）、City は就労市です。
type WorkLocation struct {
	Country string
	State   string
	City    string
}

// Confirmed は就労地が確定しているかを返します。米国就労では州まで
// 確定していることが必要です。
func (w WorkLocation) Confirmed() bool {
	if strings.TrimSpace(w.Country) == "" {
		return false
	}
	if strings.EqualFold(w.Country, "US") && strings.TrimSpace(w.State) == "" {
		return false
	}
	return true
}

// IsCalifornia は CA 就労かどうかを返します。
func (w WorkLocation) IsCalifornia() bool {
	return strings.EqualFold(w.Country, "US") &&
		strings.EqualFold(strings.TrimSpace(w.State), "CA")
}

// Judgments はコーチ1名分の判定項目です。
type Judgments struct {
	ABC          Judgment // ABC テスト・独立請負判定
	IRS          Judgment // IRS 分類判定
	FLSA         Judgment // FLSA 判定
	Insurance    Judgment // 保険判定
	Freelance    Judgment // フリーランス法判定
	Contract     Judgment // 契約必須項目（非専属・辞退自由等）の充足
	FinalConsent Judgment // 最終同意取得
}

// Event は判定記録に残す手順・変更の履歴です。
type Event struct {
	At     time.Time
	Kind   string
	Detail string
}

// CoachRecord はコーチ1名分の判定マトリクス行です。
type CoachRecord struct {
	ID   string
	Name string
	Work WorkLocation

	// ResidenceCountry は居住国。就労国と異なる場合がある（例：Glenn）。
	// 空なら未確認。居住国自体は販売可否の直接条件にしないが、
	// 税務身分確認の前提として記録する。
	ResidenceCountry string

	TaxStatus TaxStatus
	// WithholdingSetupDone は外国人×米国役務で必要な源泉・1042・EIN
	// 体制の構築完了。支払い可否（PaymentReady）の条件。
	WithholdingSetupDone bool

	Judgments Judgments

	// FinalConsentVersion と FinalConsentAt は最終同意の版と日時。
	// 両方が揃うまでは最終同意済みとして扱わない。
	FinalConsentVersion string
	FinalConsentAt      time.Time

	// NYPaymentAggregateCents は NY 就労コーチへの120日合算支払額
	// （セント）。800ドル以上で書面契約が必須になる。
	NYPaymentAggregateCents int64
	NYAutomaticCents        int64
	NYEffectiveCents        int64
	NYAggregateUnverifiable bool
	// NYWrittenContractDone は NY 書面契約の締結完了。
	NYWrittenContractDone bool

	// ReassessmentPending は就労地変更後の再判定待ち。再判定完了まで
	// 販売を止める。
	ReassessmentPending bool

	Events []Event
}

// NYWrittenContractThresholdCents は NY Freelance Isn't Free Act の
// 書面契約義務が生じる120日合算額（800ドル）です。
const NYWrittenContractThresholdCents int64 = 80000

// Sellable は販売可能かどうかと、不可の理由一覧を返します。
// 理由が空の場合のみ販売可能です。価格は判定材料にしません。
// 就労地・税務身分の未確認は販売前遮断にせず、PaymentReady の
// 初回支払い前確認として扱います（2026-12-14 02:06 運営者決定）。
func (r CoachRecord) Sellable() (bool, []string) {
	var reasons []string
	if r.Work.IsCalifornia() {
		reasons = append(reasons, "california_work_not_allowed")
	}
	if r.ReassessmentPending {
		reasons = append(reasons, "reassessment_pending")
	}
	for _, item := range []struct {
		name string
		j    Judgment
	}{
		{"abc", r.Judgments.ABC},
		{"irs", r.Judgments.IRS},
		{"flsa", r.Judgments.FLSA},
		{"insurance", r.Judgments.Insurance},
		{"freelance", r.Judgments.Freelance},
		{"contract", r.Judgments.Contract},
	} {
		switch item.j {
		case JudgmentPass, JudgmentNotApplicable:
		case JudgmentFail:
			reasons = append(reasons, item.name+"_fail")
		default:
			reasons = append(reasons, item.name+"_pending")
		}
	}
	if r.Judgments.FinalConsent != JudgmentPass ||
		strings.TrimSpace(r.FinalConsentVersion) == "" ||
		r.FinalConsentAt.IsZero() {
		reasons = append(reasons, "final_consent_incomplete")
	}
	if r.WorksInNY() && !r.NYWrittenContractDone {
		if r.NYAggregateUnverifiable {
			reasons = append(reasons, "ny_aggregate_unverifiable")
		} else if max(r.NYPaymentAggregateCents, r.NYAutomaticCents) >= NYWrittenContractThresholdCents {
			reasons = append(reasons, "ny_written_contract_required")
		}
	}
	return len(reasons) == 0, reasons
}

// PaymentReady は最初の支払いを行えるかどうかを返します。
// 販売可能であることに加え、就労地・税務身分の確認完了
// （2026-12-14 02:06 運営者決定で初回支払い前確認）が必要です。
// 外国人×米国役務では源泉・1042・EIN 体制の構築完了も必要です。
// 税務身分が未確認の間は外国人かどうか自体が未確定のため、
// tax_status_unconfirmed で止め、源泉判定を先回りしません。
func (r CoachRecord) PaymentReady() (bool, []string) {
	_, reasons := r.Sellable()
	reasons = append(reasons, r.PaymentOnlyReasons()...)
	return len(reasons) == 0, reasons
}

// PaymentOnlyReasons excludes sale restrictions that must not block earned payouts.
func (r CoachRecord) PaymentOnlyReasons() []string {
	var reasons []string
	if !r.Work.Confirmed() {
		reasons = append(reasons, "work_location_unconfirmed")
	}
	if r.TaxStatus == TaxStatusUnconfirmed || r.TaxStatus == "" {
		reasons = append(reasons, "tax_status_unconfirmed")
	}
	if r.TaxStatus == TaxStatusForeign &&
		strings.EqualFold(r.Work.Country, "US") &&
		!r.WithholdingSetupDone {
		reasons = append(reasons, "withholding_setup_incomplete")
	}
	return reasons
}

// Registry はコーチ判定記録の集合です。永続化は呼び出し側のアダプタが
// 担い、本型は記録と遷移の規則だけを持ちます。
type Registry struct {
	records map[string]*CoachRecord
}

// NewRegistry は空のレジストリを返します。
func NewRegistry() *Registry {
	return &Registry{records: map[string]*CoachRecord{}}
}

// Add は記録を追加します。同一 ID の重複はエラーです。
func (g *Registry) Add(r CoachRecord) error {
	if strings.TrimSpace(r.ID) == "" {
		return errors.New("coachmatrix: coach id is required")
	}
	if _, exists := g.records[r.ID]; exists {
		return fmt.Errorf("coachmatrix: coach %q already exists", r.ID)
	}
	rec := r
	g.records[r.ID] = &rec
	return nil
}

// Get は記録のコピーを返します。
func (g *Registry) Get(id string) (CoachRecord, bool) {
	r, ok := g.records[id]
	if !ok {
		return CoachRecord{}, false
	}
	return *r, true
}

// IDs は登録済みコーチ ID を昇順で返します。
func (g *Registry) IDs() []string {
	ids := make([]string, 0, len(g.records))
	for id := range g.records {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// AllSellable は全コーチが販売可能かどうかを返します。
// 開放条件は単発7名全員が販売可能であることです。
func (g *Registry) AllSellable() bool {
	if len(g.records) == 0 {
		return false
	}
	for _, r := range g.records {
		if ok, _ := r.Sellable(); !ok {
			return false
		}
	}
	return true
}

func (g *Registry) mustGet(id string) (*CoachRecord, error) {
	r, ok := g.records[id]
	if !ok {
		return nil, fmt.Errorf("coachmatrix: coach %q not found", id)
	}
	return r, nil
}

// RecordFinalConsent は最終同意の版と日時を記録します。
// 版が空、または日時がゼロの場合は記録しません。
func (g *Registry) RecordFinalConsent(id, version string, at time.Time) error {
	if strings.TrimSpace(version) == "" || at.IsZero() {
		return errors.New("coachmatrix: final consent version and time are required")
	}
	r, err := g.mustGet(id)
	if err != nil {
		return err
	}
	r.FinalConsentVersion = version
	r.FinalConsentAt = at
	r.Judgments.FinalConsent = JudgmentPass
	r.Events = append(r.Events, Event{
		At:     at,
		Kind:   "final_consent",
		Detail: "version=" + version,
	})
	return nil
}

// RecordWorkLocationChange は就労地変更を記録し、再判定待ちにして
// 販売を止めます。再判定手順を履歴に残します。
func (g *Registry) RecordWorkLocationChange(id string, next WorkLocation, at time.Time) error {
	r, err := g.mustGet(id)
	if err != nil {
		return err
	}
	prev := r.Work
	r.Work = next
	r.ReassessmentPending = true
	// 就労地に依存する判定は再判定まで未了に戻す。
	r.Judgments.ABC = JudgmentPending
	r.Judgments.IRS = JudgmentPending
	r.Judgments.FLSA = JudgmentPending
	r.Judgments.Freelance = JudgmentPending
	r.Events = append(r.Events, Event{
		At:   at,
		Kind: "work_location_change",
		Detail: fmt.Sprintf("from=%s/%s/%s to=%s/%s/%s; reassessment required: "+
			"confirm work state/city, ABC/IRS/FLSA, freelance law, tax status; "+
			"sales stopped until reassessment completes",
			prev.Country, prev.State, prev.City,
			next.Country, next.State, next.City),
	})
	return nil
}

// CompleteReassessment は再判定結果を記録して再判定待ちを解きます。
// CA 就労のままでは完了できません（販売停止を維持します）。
func (g *Registry) CompleteReassessment(id string, j Judgments, tax TaxStatus, at time.Time) error {
	r, err := g.mustGet(id)
	if err != nil {
		return err
	}
	if r.Work.IsCalifornia() {
		return errors.New("coachmatrix: california work coach cannot be reassessed as sellable")
	}
	if !r.Work.Confirmed() {
		return errors.New("coachmatrix: work location is unconfirmed")
	}
	consent := r.Judgments.FinalConsent
	r.Judgments = j
	// 最終同意の記録は再判定で消さない。
	if consent == JudgmentPass {
		r.Judgments.FinalConsent = JudgmentPass
	}
	if tax != "" {
		r.TaxStatus = tax
	}
	r.ReassessmentPending = false
	r.Events = append(r.Events, Event{
		At:     at,
		Kind:   "reassessment_complete",
		Detail: "judgments updated; sellable re-evaluated by Sellable()",
	})
	return nil
}

// SeedCoaches は対象7名の初期記録を返します。就労地は現行の確認済み
// 前提（松尾・黒木=日本、Glenn=FL、Cravon=AZ、Elliot=英国、
// Nigel=NY、Marcellus=未確認）で、判定と税務身分は全員未了です。
// 本人確認の実作業は運営者が行い、結果を本記録へ反映します。
func SeedCoaches() []CoachRecord {
	pending := Judgments{
		ABC: JudgmentPending, IRS: JudgmentPending, FLSA: JudgmentPending,
		Insurance: JudgmentPending, Freelance: JudgmentPending,
		Contract: JudgmentPending, FinalConsent: JudgmentPending,
	}
	return []CoachRecord{
		{ID: "matsuo", Name: "松尾", Work: WorkLocation{Country: "JP"},
			ResidenceCountry: "JP", TaxStatus: TaxStatusUnconfirmed, Judgments: pending},
		{ID: "glenn", Name: "Glenn", Work: WorkLocation{Country: "US", State: "FL"},
			TaxStatus: TaxStatusUnconfirmed, Judgments: pending},
		{ID: "cravon", Name: "Cravon", Work: WorkLocation{Country: "US", State: "AZ"},
			TaxStatus: TaxStatusUnconfirmed, Judgments: pending},
		{ID: "elliot", Name: "Elliot", Work: WorkLocation{Country: "GB"},
			ResidenceCountry: "GB", TaxStatus: TaxStatusUnconfirmed, Judgments: pending},
		{ID: "nigel", Name: "Nigel", Work: WorkLocation{Country: "US", State: "NY"},
			TaxStatus: TaxStatusUnconfirmed, Judgments: pending},
		{ID: "marcellus", Name: "Marcellus", Work: WorkLocation{},
			TaxStatus: TaxStatusUnconfirmed, Judgments: pending},
		{ID: "kuroki", Name: "黒木", Work: WorkLocation{Country: "JP"},
			ResidenceCountry: "JP", TaxStatus: TaxStatusUnconfirmed, Judgments: pending},
	}
}

// SeedRegistry は対象7名を登録したレジストリを返します。
func SeedRegistry() *Registry {
	g := NewRegistry()
	for _, r := range SeedCoaches() {
		// SeedCoaches は ID 重複がないためエラーにならない。
		_ = g.Add(r)
	}
	return g
}

func (r CoachRecord) WorksInNY() bool {
	return strings.EqualFold(r.Work.Country, "US") && strings.EqualFold(strings.TrimSpace(r.Work.State), "NY")
}
