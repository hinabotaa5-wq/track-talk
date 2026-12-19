// Package launchgate は米国開放判定（US-11）の判定前に実装できる
// 範囲を担います。開放判定チェックリストと判定ロジック、実決済確認の
// 記録、購入スイッチ有効化の記録、Tier 1 停止・切り戻し演習、
// merged・deployed・live の分離記録と最終突合です。
//
// 設計前提（2026-12-12〜13 運営者決定・Issue #1705 埋め込み仕様）:
//   - 対象は米国在住の成人、50州＋DC。準州・米国外は対象外。
//     限定開放はせず、最初から通常開放とする。
//   - 米国購入スイッチは既定 OFF。有効化は運営者のみが行い、
//     開放判定が全ゲート充足の場合に限る。本パッケージ自体は
//     デプロイ・有効化・実決済を実行しない。判定と記録の仕組みまで。
//   - コーチ価格は本人が決めるものなので公開ゲートにしない
//     （価格未定のゲートは持たない）。プレミアムは準備できた
//     コーチのみで、開放条件は単発7名全員が販売可能であること。
//   - DMCA 指定代理人登録はゲート外。英国・カナダ・オーストラリア・
//     ドイツは保留で、本パッケージの対象にしない。
//   - 未確定州が残る間は米国販売を開始しない。sales tax 判定表確定と
//     必要州登録（US-F4）はリスク受容不可で、受容記録では充足扱いにできない。
//   - ABC 判定と就労州一覧（US-F5・US-F9）は 2026-12-19 運営者決定で
//     開放ゲートから外した。ABC など6判定と最終同意はコーチ単位の
//     coachmatrix.Sellable() で販売前に担保し、seven_coaches_sellable
//     （今いるメンバー全員が米国販売可）がそれを含む。
//   - 全コーチ税務身分確認（US-F7）と EIN・1042 経路（US-F15）は
//     2026-12-19 運営者決定で開放ゲートから外した。2026-12-14 02:06 決定
//     （#1928／PR #1930）どおり初回支払い前の確認に任せる（coachmatrix の
//     PaymentReady／PaymentOnlyReasons。未了なら送金を止め、支払い時期が来た
//     米国コーチは新規受付も止まる）。ABC 判定は販売前のまま残し、
//     就労地の確認は初回支払い前とする。
//   - 保険判定（US-F3）と代行担当確定（US-F11）はリスク受容可。
//     受容する場合は想定最大損失等を含む受容記録（根拠文）が必須。
package launchgate

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// GateID は開放判定チェックリストの項目です。
type GateID string

const (
	// GateSevenCoaches は今いるメンバー（承認済みの実コーチ）全員が米国で
	// 販売可能であること（2026-12-19 22:41 運営者決定。後から登録・承認された
	// コーチは対象に加わる）。項目 ID は互換のため seven のまま。
	GateSevenCoaches GateID = "seven_coaches_sellable"
	// GateSalesTax は sales tax 判定表確定と必要州登録（US-F4、受容不可）。
	GateSalesTax GateID = "sales_tax_table_and_registration"
	// GateInsurance は保険見積り取得と開放判定（US-F3、受容可）。
	GateInsurance GateID = "insurance"
	// GateVendorDPA は委託先 DPA・開示列挙の最終突合（US-F6）。
	GateVendorDPA GateID = "vendor_dpa_disclosure"
	// GateDelegate は代行担当（停止権限）確定と受入試験（US-F11、受容可）。
	GateDelegate GateID = "delegate_stop_authority"
	// GateRealPayment は実決済確認（購入・返金・部分返金・
	// チャージバック演習）の完了。
	GateRealPayment GateID = "real_payment_verification"
	// GateCIGreen は先行 PR の CI 全緑確認。
	GateCIGreen GateID = "ci_all_green"
)

// retiredGates は開放ゲートから外した項目です（2026-12-19 運営者決定）。
// 本番 DB に以前の記録行が残っていても判定には使わず、読み込みも
// 失敗させない。新しい記録は受け付けない（未知の項目として拒否する）。
var retiredGates = map[GateID]bool{
	"coach_tax_status":    true,
	"ein_1042_path":       true,
	"abc_and_work_states": true,
}

// IsRetired は開放ゲートから外した項目かを返します。
func IsRetired(g GateID) bool { return retiredGates[g] }

// gateRiskAcceptable はリスク受容で充足扱いにできる項目です。
var gateRiskAcceptable = map[GateID]bool{
	GateInsurance: true,
	GateDelegate:  true,
}

// AllGates はチェックリスト全項目を判定順に返します。
// コーチ価格の項目は意図的に含みません（公開ゲートにしない）。
func AllGates() []GateID {
	return []GateID{
		GateSevenCoaches,
		GateSalesTax,
		GateInsurance,
		GateVendorDPA,
		GateDelegate,
		GateRealPayment,
		GateCIGreen,
	}
}

// GateStatus は項目1件の確認状態です。
type GateStatus string

const (
	// GatePending は未確認・返信待ち。充足ではない。
	GatePending GateStatus = "pending"
	// GatePass は確認済みで充足。
	GatePass GateStatus = "pass"
	// GateFail は不充足が確定。充足ではない。
	GateFail GateStatus = "fail"
	// GateAccepted はリスク受容記録による充足（受容可項目のみ）。
	GateAccepted GateStatus = "accepted"
)

// GateCheck は項目1件の確認記録です。
type GateCheck struct {
	Gate     GateID
	Status   GateStatus
	Evidence string // 根拠（判定メモ・見積り・確認記録への参照等）
	CheckedBy string
	At       time.Time
}

// Satisfied はこの項目が充足扱いかを返します。受容不可項目の
// accepted は充足にしません（fail-closed）。
func (c GateCheck) Satisfied() bool {
	switch c.Status {
	case GatePass:
		return strings.TrimSpace(c.Evidence) != ""
	case GateAccepted:
		return gateRiskAcceptable[c.Gate] &&
			strings.TrimSpace(c.Evidence) != ""
	default:
		return false
	}
}

// AuditEntry は監査ログ1件です。
type AuditEntry struct {
	At     time.Time
	Actor  string
	Action string
	Detail string
}

// Checklist は開放判定チェックリストです。初期状態は全項目 pending で、
// 判定材料が揃うまで開放判定は通らない（fail-closed）。
type Checklist struct {
	checks map[GateID]GateCheck
	audit  []AuditEntry
}

// NewChecklist は全項目 pending のチェックリストを返します。
func NewChecklist() *Checklist {
	c := &Checklist{checks: make(map[GateID]GateCheck)}
	for _, g := range AllGates() {
		c.checks[g] = GateCheck{Gate: g, Status: GatePending}
	}
	return c
}

// Record は項目の確認結果を記録し、監査ログに残します。
// pass・accepted には根拠が必須で、受容不可項目の accepted は拒否します。
func (c *Checklist) Record(check GateCheck) error {
	if _, ok := c.checks[check.Gate]; !ok {
		return fmt.Errorf("launchgate: unknown gate %q", check.Gate)
	}
	if strings.TrimSpace(check.CheckedBy) == "" {
		return errors.New("launchgate: checked_by is required")
	}
	if check.At.IsZero() {
		return errors.New("launchgate: checked_at is required")
	}
	switch check.Status {
	case GatePending, GateFail:
	case GatePass:
		if strings.TrimSpace(check.Evidence) == "" {
			return errors.New("launchgate: evidence is required for pass")
		}
	case GateAccepted:
		if !gateRiskAcceptable[check.Gate] {
			return fmt.Errorf("launchgate: gate %q is not risk-acceptable", check.Gate)
		}
		if strings.TrimSpace(check.Evidence) == "" {
			return errors.New("launchgate: risk acceptance record is required")
		}
	default:
		return fmt.Errorf("launchgate: unknown status %q", check.Status)
	}
	c.checks[check.Gate] = check
	c.audit = append(c.audit, AuditEntry{
		At:     check.At,
		Actor:  check.CheckedBy,
		Action: "gate_check",
		Detail: fmt.Sprintf("%s=%s evidence=%s", check.Gate, check.Status, check.Evidence),
	})
	return nil
}

// Check は項目の現在の確認記録を返します。
func (c *Checklist) Check(g GateID) GateCheck {
	return c.checks[g]
}

// Unsatisfied は未充足項目を判定順に返します。
func (c *Checklist) Unsatisfied() []GateID {
	var out []GateID
	for _, g := range AllGates() {
		if !c.checks[g].Satisfied() {
			out = append(out, g)
		}
	}
	return out
}

// Evaluate は開放判定を行います。全項目充足の場合のみ ready=true。
// 判定結果は監査ログに残ります。
func (c *Checklist) Evaluate(actor string, at time.Time) (ready bool, unsatisfied []GateID) {
	unsatisfied = c.Unsatisfied()
	ready = len(unsatisfied) == 0
	detail := "ready"
	if !ready {
		parts := make([]string, len(unsatisfied))
		for i, g := range unsatisfied {
			parts[i] = string(g)
		}
		detail = "not_ready unsatisfied=" + strings.Join(parts, ",")
	}
	c.audit = append(c.audit, AuditEntry{
		At: at, Actor: actor, Action: "launch_evaluation", Detail: detail,
	})
	return ready, unsatisfied
}

// AuditLog は監査ログの複製を返します。
func (c *Checklist) AuditLog() []AuditEntry {
	out := make([]AuditEntry, len(c.audit))
	copy(out, c.audit)
	return out
}

// PaymentScenario は実決済確認のシナリオです。
type PaymentScenario string

const (
	ScenarioPurchase    PaymentScenario = "purchase"
	ScenarioRefund      PaymentScenario = "refund"
	ScenarioPartialRefund PaymentScenario = "partial_refund"
	ScenarioChargebackDrill PaymentScenario = "chargeback_drill"
)

// AllPaymentScenarios は実決済確認の全シナリオを返します。
func AllPaymentScenarios() []PaymentScenario {
	return []PaymentScenario{
		ScenarioPurchase, ScenarioRefund,
		ScenarioPartialRefund, ScenarioChargebackDrill,
	}
}

// PaymentCheck は実決済確認シナリオ1件の記録です。証拠参照には
// 注文ID等の参照のみを入れ、カード情報・秘密情報は入れません。
type PaymentCheck struct {
	Scenario    PaymentScenario
	Passed      bool
	EvidenceRef string
	CheckedBy   string
	At          time.Time
}

// PaymentVerification は実決済確認の記録集合です。実決済そのものは
// 開放判定時に運営者指示で実施し、ここは記録と完了判定までを担います。
type PaymentVerification struct {
	checks map[PaymentScenario]PaymentCheck
}

// NewPaymentVerification は空の記録集合を返します。
func NewPaymentVerification() *PaymentVerification {
	return &PaymentVerification{checks: make(map[PaymentScenario]PaymentCheck)}
}

// Record はシナリオ結果を記録します。合格には証拠参照が必須です。
func (p *PaymentVerification) Record(check PaymentCheck) error {
	known := false
	for _, s := range AllPaymentScenarios() {
		if s == check.Scenario {
			known = true
		}
	}
	if !known {
		return fmt.Errorf("launchgate: unknown scenario %q", check.Scenario)
	}
	if check.Passed && strings.TrimSpace(check.EvidenceRef) == "" {
		return errors.New("launchgate: evidence_ref is required for passed scenario")
	}
	if strings.TrimSpace(check.CheckedBy) == "" || check.At.IsZero() {
		return errors.New("launchgate: checked_by and checked_at are required")
	}
	p.checks[check.Scenario] = check
	return nil
}

// Complete は全シナリオ合格の場合のみ true を返します。
func (p *PaymentVerification) Complete() bool {
	for _, s := range AllPaymentScenarios() {
		check, ok := p.checks[s]
		if !ok || !check.Passed {
			return false
		}
	}
	return true
}

// Role は操作者の役割です。
type Role string

const (
	RoleOperator Role = "operator"
	RoleDelegate Role = "delegate" // 代行担当（停止権限のみ）
	RoleOther    Role = "other"
)

// Actor は操作者です。
type Actor struct {
	ID   string
	Role Role
}

// Switch は米国購入スイッチと Tier 1 停止の状態です。既定は
// スイッチ OFF・停止なしで、新規販売はできない（fail-closed）。
type Switch struct {
	enabled   bool
	stopped   bool
	audit     []AuditEntry
}

// NewSwitch は既定 OFF のスイッチを返します。
func NewSwitch() *Switch { return &Switch{} }

// Enabled は購入スイッチが ON かを返します。
func (s *Switch) Enabled() bool { return s.enabled }

// Stopped は Tier 1 停止中かを返します。
func (s *Switch) Stopped() bool { return s.stopped }

// CanStartNewSale は新規販売を開始できるかを返します。
// スイッチ ON かつ Tier 1 停止中でない場合のみ true。
func (s *Switch) CanStartNewSale() bool { return s.enabled && !s.stopped }

// CanFulfillExisting は進行中注文の履行・返金ができるかを返します。
// Tier 1 停止・スイッチ OFF でも止めません。
func (s *Switch) CanFulfillExisting() bool { return true }

// Enable は購入スイッチを ON にします。運営者のみ、かつ開放判定が
// 全ゲート充足の場合に限ります。操作は記録されます。
func (s *Switch) Enable(actor Actor, checklist *Checklist, at time.Time) error {
	if actor.Role != RoleOperator {
		return errors.New("launchgate: only the operator can enable US purchases")
	}
	if checklist == nil {
		return errors.New("launchgate: checklist is required")
	}
	if ready, unsatisfied := checklist.Evaluate(actor.ID, at); !ready {
		return fmt.Errorf("launchgate: launch gates unsatisfied: %v", unsatisfied)
	}
	s.enabled = true
	s.audit = append(s.audit, AuditEntry{
		At: at, Actor: actor.ID, Action: "us_purchase_enabled",
		Detail: "all launch gates satisfied",
	})
	return nil
}

// Disable は購入スイッチを OFF に戻します（切り戻し）。運営者のみ。
func (s *Switch) Disable(actor Actor, reason string, at time.Time) error {
	if actor.Role != RoleOperator {
		return errors.New("launchgate: only the operator can disable US purchases")
	}
	s.enabled = false
	s.audit = append(s.audit, AuditEntry{
		At: at, Actor: actor.ID, Action: "us_purchase_disabled", Detail: reason,
	})
	return nil
}

// StopSales は Tier 1 停止を掛けます。運営者と代行担当が実行でき、
// 新規販売だけを止めます（履行・返金は止めない）。
func (s *Switch) StopSales(actor Actor, reason string, at time.Time) error {
	if actor.Role != RoleOperator && actor.Role != RoleDelegate {
		return errors.New("launchgate: only the operator or delegate can stop sales")
	}
	s.stopped = true
	s.audit = append(s.audit, AuditEntry{
		At: at, Actor: actor.ID, Action: "tier1_stop", Detail: reason,
	})
	return nil
}

// ResumeSales は Tier 1 停止を解除します。再開は運営者のみです。
func (s *Switch) ResumeSales(actor Actor, at time.Time) error {
	if actor.Role != RoleOperator {
		return errors.New("launchgate: only the operator can resume sales")
	}
	s.stopped = false
	s.audit = append(s.audit, AuditEntry{
		At: at, Actor: actor.ID, Action: "tier1_resume",
	})
	return nil
}

// AuditLog はスイッチ操作の監査ログの複製を返します。
func (s *Switch) AuditLog() []AuditEntry {
	out := make([]AuditEntry, len(s.audit))
	copy(out, s.audit)
	return out
}

// DrillResult は Tier 1 停止・切り戻し演習の結果です。
type DrillResult struct {
	Steps []string
	OK    bool
}

// DrillTier1 は実状態を変えずに、停止→新規販売不可・履行可→
// 代行担当の再開拒否→運営者の再開、の演習を行います。
func DrillTier1(at time.Time) DrillResult {
	sw := &Switch{enabled: true}
	operator := Actor{ID: "drill-operator", Role: RoleOperator}
	delegate := Actor{ID: "drill-delegate", Role: RoleDelegate}
	res := DrillResult{OK: true}
	step := func(name string, ok bool) {
		res.Steps = append(res.Steps, fmt.Sprintf("%s=%v", name, ok))
		if !ok {
			res.OK = false
		}
	}
	step("new_sale_before_stop", sw.CanStartNewSale())
	step("delegate_can_stop", sw.StopSales(delegate, "drill", at) == nil)
	step("new_sale_blocked", !sw.CanStartNewSale())
	step("fulfillment_continues", sw.CanFulfillExisting())
	step("delegate_cannot_resume", sw.ResumeSales(delegate, at) != nil)
	step("operator_can_resume", sw.ResumeSales(operator, at) == nil)
	step("new_sale_after_resume", sw.CanStartNewSale())
	step("operator_can_disable", sw.Disable(operator, "drill", at) == nil)
	step("new_sale_after_disable_blocked", !sw.CanStartNewSale())
	return res
}

// ReleaseRecord は merged・deployed・live を分離して記録します。
// 3状態は別物であり、live は deployed の後、deployed は merged の
// 後でなければ記録できません。
type ReleaseRecord struct {
	MergedSHA     string
	MergedAt      time.Time
	DeployedSHA   string
	DeployedRev   string
	DeployedAt    time.Time
	LiveSHA       string
	LiveVerifiedAt time.Time
}

// RecordMerged はマージ済みを記録します。
func (r *ReleaseRecord) RecordMerged(sha string, at time.Time) error {
	if strings.TrimSpace(sha) == "" || at.IsZero() {
		return errors.New("launchgate: merged sha and time are required")
	}
	r.MergedSHA, r.MergedAt = sha, at
	return nil
}

// RecordDeployed はデプロイ済みを記録します。merged が前提です。
func (r *ReleaseRecord) RecordDeployed(sha, revision string, at time.Time) error {
	if r.MergedSHA == "" {
		return errors.New("launchgate: cannot record deployed before merged")
	}
	if strings.TrimSpace(sha) == "" || strings.TrimSpace(revision) == "" || at.IsZero() {
		return errors.New("launchgate: deployed sha, revision and time are required")
	}
	r.DeployedSHA, r.DeployedRev, r.DeployedAt = sha, revision, at
	return nil
}

// RecordLive は live 確認済みを記録します。deployed が前提です。
func (r *ReleaseRecord) RecordLive(sha string, at time.Time) error {
	if r.DeployedSHA == "" {
		return errors.New("launchgate: cannot record live before deployed")
	}
	if strings.TrimSpace(sha) == "" || at.IsZero() {
		return errors.New("launchgate: live sha and time are required")
	}
	r.LiveSHA, r.LiveVerifiedAt = sha, at
	return nil
}

// Reconcile は最終突合を行い、食い違いの一覧を返します。
// 空なら突合一致です。
func Reconcile(checklist *Checklist, payment *PaymentVerification, sw *Switch, release *ReleaseRecord) []string {
	var problems []string
	if checklist == nil {
		problems = append(problems, "checklist_missing")
	} else if unsatisfied := checklist.Unsatisfied(); len(unsatisfied) > 0 {
		parts := make([]string, len(unsatisfied))
		for i, g := range unsatisfied {
			parts[i] = string(g)
		}
		problems = append(problems, "gates_unsatisfied="+strings.Join(parts, ","))
	}
	if payment == nil || !payment.Complete() {
		problems = append(problems, "real_payment_verification_incomplete")
	}
	if sw != nil && sw.Enabled() {
		if checklist == nil || len(checklist.Unsatisfied()) > 0 {
			problems = append(problems, "switch_enabled_with_unsatisfied_gates")
		}
		if release == nil || release.LiveSHA == "" {
			problems = append(problems, "switch_enabled_before_live")
		}
	}
	if release != nil {
		if release.DeployedSHA != "" && release.MergedSHA == "" {
			problems = append(problems, "deployed_without_merged")
		}
		if release.LiveSHA != "" && release.DeployedSHA == "" {
			problems = append(problems, "live_without_deployed")
		}
		if release.LiveSHA != "" && release.DeployedSHA != "" &&
			release.LiveSHA != release.DeployedSHA {
			problems = append(problems, "live_sha_differs_from_deployed_sha")
		}
		if !release.MergedAt.IsZero() && !release.DeployedAt.IsZero() &&
			release.DeployedAt.Before(release.MergedAt) {
			problems = append(problems, "deployed_before_merged_time")
		}
		if !release.DeployedAt.IsZero() && !release.LiveVerifiedAt.IsZero() &&
			release.LiveVerifiedAt.Before(release.DeployedAt) {
			problems = append(problems, "live_verified_before_deployed_time")
		}
	}
	sort.Strings(problems)
	return problems
}

// RotationCoach は掲載順ローテーションの対象コーチです。
type RotationCoach struct {
	ID          string
	ApprovalSeq int  // コーチ承認順（小さいほど先）
	Eligible    bool // 販売資格あり（受付ONかつ条件充足。容量満杯も含む）
}

// DailyRotation は掲載順を返します。基準日（米国受付初回ON日・JST）
// から対象日までの経過日数 mod 母数だけ、承認順リストを左へ回します。
// 母数は販売資格ありコーチ数で、0なら空を返します。同順位は
// コーチID昇順です。日中の資格数変化は翌日反映とし、本関数は
// JST 0:00 スナップショットの入力を前提とします。
func DailyRotation(coaches []RotationCoach, baseDate, date time.Time) []string {
	jst := time.FixedZone("JST", 9*60*60)
	day := func(t time.Time) time.Time {
		y, m, d := t.In(jst).Date()
		return time.Date(y, m, d, 0, 0, 0, 0, jst)
	}
	var eligible []RotationCoach
	for _, c := range coaches {
		if c.Eligible {
			eligible = append(eligible, c)
		}
	}
	if len(eligible) == 0 {
		return nil
	}
	sort.Slice(eligible, func(i, j int) bool {
		if eligible[i].ApprovalSeq != eligible[j].ApprovalSeq {
			return eligible[i].ApprovalSeq < eligible[j].ApprovalSeq
		}
		return eligible[i].ID < eligible[j].ID
	})
	days := int(day(date).Sub(day(baseDate)) / (24 * time.Hour))
	if days < 0 {
		days = 0
	}
	shift := days % len(eligible)
	out := make([]string, 0, len(eligible))
	for i := range eligible {
		out = append(out, eligible[(i+shift)%len(eligible)].ID)
	}
	return out
}
