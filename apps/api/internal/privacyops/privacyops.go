// Package privacyops は米国開放に向けた解析・外部送信と
// データ保持／削除の是正基盤です（US-09）。
//
// 設計前提（2026-12-12 運営者決定・Issue #1703 埋め込み仕様 §8・§9・§11.6）:
//   - 解析・トラッカーはコーチング画面に置かない。健康情報の推論、
//     生体情報テンプレート抽出、自由記述の二次利用はしない。
//   - PostHog は止めない（匿名・人物プロファイルなし・IP マスク・
//     保持1年・米国、DPA 署名済み）。メールは認証メール（Supabase）・
//     API のメールとも Gmail SMTP（smtp.gmail.com）で送る。Resend は
//     使っていない（2026-12-19 ハブが Supabase の SMTP 設定で確認）。
//     Cloudinary は無料継続で DPA 適用の
//     曖昧さを受け入れる。委託先の実態と開示文面が一致しない
//     委託先は使わない。
//   - 権利行使（開示・訂正・削除）の受付と、保持・削除の実行と
//     伝播は担当を分ける。削除時はコーチ・委託先・バックアップを
//     含む開示先へ通知し、削除完了を確認する。法令保持分は理由と
//     期間を説明して分離保持する。拒否時は appeal を受け付ける。
//   - 販促停止は即時抑制する。停止リストは撤回・停止から6年、
//     最小項目で保持する。
//   - DMCA 指定代理人登録は開放ゲート外（サービスが動き始めてから）。
//     ただし通知・対抗通知・反復侵害者対応の窓口自体は用意する。
//   - 漏洩疑い時は新規販売停止を判断し、通知期限を管理する。
//     判断が記録されるまでは新規販売を止める（fail-closed）。
//   - 動画の検査状態はアップロード時に記録する。スキャナ未接続
//     （Perception Point 適用保留）の間は未検査でも JP 同水準で配信し、
//     接続時に隔離（ウイルス検査で問題なしと確認できた場合だけ配信）
//     を有効化する（R1、2026-12-14）。運用ゲートは
//     DeliverableForScanState が正で、VideoDeliverable は接続後の仕様。
//   - 個人情報そのものは本パッケージに持たず、識別子ハッシュと
//     記録だけを持つ。永続化・通知送信は呼び出し側のアダプタが担う。
package privacyops

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// 非正本（穴調査 6-14、本体 #2060）：本番のどこからも呼ばれていない。現行の方針・実挙動の正本ではなく、
// 実際の削除・計測・委託先は各ジョブ（storage cleanup・保持の削除など）、Web の計測設定、プライバシーポリシーが決める。
// AnalyticsAllowed は解析・トラッカーを置いてよい画面かを返します。
// コーチング画面（申込み・やりとり・管理のコーチング）では置きません。
func AnalyticsAllowed(pathname string) bool {
	path := strings.Split(strings.Split(pathname, "?")[0], "#")[0]
	for _, prefix := range []string{"/coaching", "/coaches", "/coach", "/admin/coaching", "/reviews"} {
		if path == prefix || strings.HasPrefix(path, prefix+"/") {
			return false
		}
	}
	return true
}

// DPAStatus は委託先との DPA の状態です。
type DPAStatus string

const (
	// DPASigned は署名済み。
	DPASigned DPAStatus = "signed"
	// DPAAutoApplied は規約等で自動適用される。
	DPAAutoApplied DPAStatus = "auto_applied"
	// DPAAmbiguityAccepted は適用の曖昧さを受け入れて使う
	// （Cloudinary 無料継続、2026-12-12 運営者決定）。
	DPAAmbiguityAccepted DPAStatus = "ambiguity_accepted"
	// DPAMissing は未締結・未確認。開示と一致しないため使わない。
	DPAMissing DPAStatus = "missing"
)

// Vendor は委託先1件の実態記録です。
type Vendor struct {
	Name    string
	Purpose string
	DPA     DPAStatus
	// Disclosed は開示文面（プライバシーポリシー等）に列挙済みか。
	Disclosed bool
}

// 非正本（穴調査 6-14、本体 #2060）：本番のどこからも呼ばれていない。現行の方針・実挙動の正本ではなく、
// 実際の削除・計測・委託先は各ジョブ（storage cleanup・保持の削除など）、Web の計測設定、プライバシーポリシーが決める。
// CurrentVendors は委託先一覧の写しです（2026-12-19 にメール送信を Gmail に直した）。
// 開示文面の列挙と一致させることが開放前ゲートです。
func CurrentVendors() []Vendor {
	return []Vendor{
		{Name: "Supabase", Purpose: "ログイン認証とデータベース", DPA: DPAAutoApplied, Disclosed: true},
		{Name: "Cloudinary", Purpose: "画像・動画の保管と配信", DPA: DPAAmbiguityAccepted, Disclosed: true},
		{Name: "Netlify", Purpose: "画面のホスティング", DPA: DPAAutoApplied, Disclosed: true},
		{Name: "Google Cloud", Purpose: "API のホスティング", DPA: DPAAutoApplied, Disclosed: true},
		{Name: "Umami", Purpose: "画面を開いた人数と回数、機能の利用回数の計測", DPA: DPAAutoApplied, Disclosed: true},
		{Name: "PostHog", Purpose: "匿名の識別子による機能の利用、画面の移動と再訪の計測", DPA: DPASigned, Disclosed: true},
		{Name: "Stripe", Purpose: "支払いの処理とコーチへの報酬の送金", DPA: DPAAutoApplied, Disclosed: true},
		// 個人の Gmail アカウントで送るため、Google の DPA が適用されるかは曖昧。Cloudinary と同じく曖昧さ受容として記録する。
		{Name: "Google (Gmail)", Purpose: "登録確認・パスワードの再設定・通知などのメール送信", DPA: DPAAmbiguityAccepted, Disclosed: true},
		{Name: "Anthropic", Purpose: "感覚メモのふりかえりの作成", DPA: DPAAutoApplied, Disclosed: true},
		// 翻訳（2026-12-23 に Anthropic から変更）。store: false で送るが ZDR ではない。DPA の適用は
		// 公式で未確認のため、運営者が確認するまで曖昧さ受容として記録する。
		{Name: "OpenAI", Purpose: "言語の異なるコーチとのやりとりとコーチのプロフィールの翻訳", DPA: DPAAmbiguityAccepted, Disclosed: true},
		{Name: "Wise", Purpose: "海外コーチへの委託費の送金", DPA: DPAAutoApplied, Disclosed: true},
		// 以下3つは公開文書（日本向け・米国向け）に列挙済み。DPA の適用は確認できておらず、Gmail と同じく曖昧さ受容として記録する（2026-12-19）。
		{Name: "Cloudflare Turnstile", Purpose: "登録・ログイン・パスワード再設定時のボット確認", DPA: DPAAmbiguityAccepted, Disclosed: true},
		// パスワードのハッシュの先頭5文字だけを送る。
		{Name: "Have I Been Pwned", Purpose: "漏洩したパスワードとの照合", DPA: DPAAmbiguityAccepted, Disclosed: true},
		// 通知を有効にした端末だけ。内容は暗号化して渡す。
		{Name: "Google, Mozilla, Apple, and Microsoft", Purpose: "プッシュ通知の配信（ブラウザごと）", DPA: DPAAmbiguityAccepted, Disclosed: true},
	}
}

// 非正本（穴調査 6-14、本体 #2060）：本番のどこからも呼ばれていない。現行の方針・実挙動の正本ではなく、
// 実際の削除・計測・委託先は各ジョブ（storage cleanup・保持の削除など）、Web の計測設定、プライバシーポリシーが決める。
// ValidateDisclosure は委託先一覧と開示文面の列挙が一致し、
// 使ってよい委託先だけかを検証します。
func ValidateDisclosure(vendors []Vendor, disclosedNames []string) error {
	disclosed := map[string]bool{}
	for _, name := range disclosedNames {
		disclosed[name] = true
	}
	for _, v := range vendors {
		if !v.Disclosed || !disclosed[v.Name] {
			return fmt.Errorf("委託先 %s が開示文面に列挙されていない", v.Name)
		}
		if v.DPA == DPAMissing || v.DPA == "" {
			return fmt.Errorf("委託先 %s の DPA が未締結・未確認のため使わない", v.Name)
		}
		delete(disclosed, v.Name)
	}
	if len(disclosed) > 0 {
		extra := make([]string, 0, len(disclosed))
		for name := range disclosed {
			extra = append(extra, name)
		}
		sort.Strings(extra)
		return fmt.Errorf("開示文面にあるが実態にない委託先: %s", strings.Join(extra, ", "))
	}
	return nil
}

// RightsKind は権利行使の種類です。
type RightsKind string

const (
	RightsAccess     RightsKind = "access"
	RightsCorrection RightsKind = "correction"
	RightsDeletion   RightsKind = "deletion"
)

// PropagationTarget は削除・開示の伝播先です。
type PropagationTarget string

const (
	TargetCoach   PropagationTarget = "coach"
	TargetVendors PropagationTarget = "vendors"
	TargetBackup  PropagationTarget = "backup"
)

// PropagationRecord は伝播1件の実行記録です。
type PropagationRecord struct {
	Target      PropagationTarget
	Executor    string
	Method      string
	CompletedAt time.Time
	// LegalHoldReason と LegalHoldUntil は法令保持で分離保持する場合。
	LegalHoldReason string
	LegalHoldUntil  time.Time
}

// RightsRequest は削除・開示・訂正請求と appeal の記録です。
type RightsRequest struct {
	ID         string
	Kind       RightsKind
	ReceivedAt time.Time
	// Extended は期限延長を通知済みか（45日→さらに45日）。
	Extended   bool
	Denied     bool
	DenialNote string
	// AppealReceivedAt は appeal 受付日時（ゼロなら未受付）。
	AppealReceivedAt time.Time
	AppealDecidedAt  time.Time
	Propagation      []PropagationRecord
	CompletedAt      time.Time
}

// Deadline は請求への回答期限です（受付から45日、延長通知でさらに45日）。
func (r RightsRequest) Deadline() time.Time {
	days := 45
	if r.Extended {
		days = 90
	}
	return r.ReceivedAt.AddDate(0, 0, days)
}

// AppealDeadline は appeal への回答期限です（受付から60日）。
func (r RightsRequest) AppealDeadline() time.Time {
	if r.AppealReceivedAt.IsZero() {
		return time.Time{}
	}
	return r.AppealReceivedAt.AddDate(0, 0, 60)
}

// Overdue は期限を過ぎて未完了かです。
func (r RightsRequest) Overdue(now time.Time) bool {
	if !r.AppealReceivedAt.IsZero() && r.AppealDecidedAt.IsZero() {
		return now.After(r.AppealDeadline())
	}
	return r.CompletedAt.IsZero() && !r.Denied && now.After(r.Deadline())
}

// Complete は伝播が全て記録された場合だけ完了にします。
// 法令保持分は理由と期間の記録があれば分離保持として完了できます。
func (r *RightsRequest) Complete(now time.Time) error {
	done := map[PropagationTarget]bool{}
	for _, p := range r.Propagation {
		if p.Executor == "" || p.Method == "" {
			return errors.New("伝播記録に実行者・方法が必要")
		}
		if p.CompletedAt.IsZero() {
			if p.LegalHoldReason == "" || p.LegalHoldUntil.IsZero() {
				return fmt.Errorf("伝播先 %s が未完了で法令保持の理由・期間もない", p.Target)
			}
		}
		done[p.Target] = true
	}
	for _, target := range []PropagationTarget{TargetCoach, TargetVendors, TargetBackup} {
		if !done[target] {
			return fmt.Errorf("伝播先 %s への通知・確認が記録されていない", target)
		}
	}
	r.CompletedAt = now
	return nil
}

// SuppressionList は販促停止リストです。停止は即時抑制します。
type SuppressionList struct {
	stopped map[string]time.Time
}

// NewSuppressionList は空の停止リストを作ります。
func NewSuppressionList() *SuppressionList {
	return &SuppressionList{stopped: map[string]time.Time{}}
}

// Suppress は販促停止を記録します。記録した瞬間から送信できません。
func (s *SuppressionList) Suppress(recipientHash string, at time.Time) {
	if _, ok := s.stopped[recipientHash]; !ok {
		s.stopped[recipientHash] = at
	}
}

// CanSend は販促メールを送ってよいかです。停止時刻以降は送れません。
func (s *SuppressionList) CanSend(recipientHash string, at time.Time) bool {
	stoppedAt, ok := s.stopped[recipientHash]
	return !ok || at.Before(stoppedAt)
}

// RetentionUntil は停止リスト項目の保持期限です（停止から6年）。
func (s *SuppressionList) RetentionUntil(recipientHash string) (time.Time, bool) {
	stoppedAt, ok := s.stopped[recipientHash]
	if !ok {
		return time.Time{}, false
	}
	return stoppedAt.AddDate(6, 0, 0), true
}

// DMCANotice は DMCA 通知の受付記録です。
type DMCANotice struct {
	WorkIdentification string
	InfringingURL      string
	ContactHash        string
	GoodFaithStatement bool
	AccuracyStatement  bool
	Signature          bool
	ReceivedAt         time.Time
	// CounterNoticeAt は対抗通知の受付日時（ゼロならなし）。
	CounterNoticeAt time.Time
}

// Validate は通知として必要な項目が揃っているかを検証します。
func (n DMCANotice) Validate() error {
	if n.WorkIdentification == "" || n.InfringingURL == "" || n.ContactHash == "" {
		return errors.New("DMCA通知に著作物の特定・侵害URL・連絡先が必要")
	}
	if !n.GoodFaithStatement || !n.AccuracyStatement || !n.Signature {
		return errors.New("DMCA通知に誠実な信念の表明・正確性の表明・署名が必要")
	}
	return nil
}

// RepeatInfringerThreshold は反復侵害者として利用停止を判断する
// 有効な通知の回数です。
const RepeatInfringerThreshold = 3

// DMCA desk の状態です。指定代理人登録は開放ゲート外です。
type DMCADesk struct {
	AgentRegistered bool
	strikes         map[string]int
}

// NewDMCADesk は窓口を作ります。登録前でも通知・対抗通知を受け付けます。
func NewDMCADesk() *DMCADesk {
	return &DMCADesk{strikes: map[string]int{}}
}

// Accept は有効な通知を受け付け、対象アカウントの回数を数えます。
func (d *DMCADesk) Accept(notice DMCANotice, accountHash string) (int, error) {
	if err := notice.Validate(); err != nil {
		return 0, err
	}
	d.strikes[accountHash]++
	return d.strikes[accountHash], nil
}

// TerminationRequired は反復侵害者として利用停止が必要かです。
func (d *DMCADesk) TerminationRequired(accountHash string) bool {
	return d.strikes[accountHash] >= RepeatInfringerThreshold
}

// BreachIncident は漏洩疑いの初動記録です。
type BreachIncident struct {
	DetectedAt time.Time
	// SalesStopDecided は新規販売停止の判断が記録済みか。
	SalesStopDecided bool
	// SalesStopped は判断の結果として新規販売を止めるか。
	SalesStopped bool
	// NotifyDeadline は通知期限（州法等の最短に合わせて設定する）。
	NotifyDeadline time.Time
	NotifiedAt     time.Time
}

// NewSalesAllowed は新規販売をしてよいかです。
// 停止判断が記録されるまでは止めます（fail-closed）。
func (b BreachIncident) NewSalesAllowed() bool {
	return b.SalesStopDecided && !b.SalesStopped
}

// NotificationOverdue は通知期限を過ぎて未通知かです。
func (b BreachIncident) NotificationOverdue(now time.Time) bool {
	return b.NotifiedAt.IsZero() && !b.NotifyDeadline.IsZero() && now.After(b.NotifyDeadline)
}

// RetentionCategory は保持期間表（§9）の対象です。
type RetentionCategory string

const (
	RetentionVideo         RetentionCategory = "video"
	RetentionConsultation  RetentionCategory = "consultation"
	RetentionAgeResidence  RetentionCategory = "age_residence"
	RetentionOrderTax      RetentionCategory = "order_tax"
	RetentionConsent       RetentionCategory = "consent_suppression"
	RetentionSupport       RetentionCategory = "support_rights"
	RetentionCoachContract RetentionCategory = "coach_contract"
	RetentionSecurityLog   RetentionCategory = "security_log"
	RetentionBackup        RetentionCategory = "backup"
	RetentionFailedUpload  RetentionCategory = "failed_upload"
)

// 非正本（穴調査 6-14、本体 #2060）：本番のどこからも呼ばれていない。現行の方針・実挙動の正本ではなく、
// 実際の削除・計測・委託先は各ジョブ（storage cleanup・保持の削除など）、Web の計測設定、プライバシーポリシーが決める。
// DeletionDue は注文終端・契約終了等を起算点とする削除期限です。
// 失敗アップロード・未成年疑いは確認完了後速やかに削除するため
// 起算点そのものを返します。税記録は米国7年を採ります。
func DeletionDue(category RetentionCategory, from time.Time) (time.Time, error) {
	switch category {
	case RetentionVideo:
		return from.AddDate(0, 0, 7), nil
	case RetentionConsultation, RetentionBackup:
		return from.AddDate(0, 0, 30), nil
	case RetentionAgeResidence, RetentionConsent, RetentionSupport, RetentionCoachContract:
		return from.AddDate(6, 0, 0), nil
	case RetentionOrderTax:
		return from.AddDate(7, 0, 0), nil
	case RetentionSecurityLog:
		return from.AddDate(1, 0, 0), nil
	case RetentionFailedUpload:
		return from, nil
	default:
		return time.Time{}, fmt.Errorf("不明な保持カテゴリ: %s", category)
	}
}

// ScanStatus は動画ウイルス検査の状態です。
type ScanStatus string

const (
	ScanPending  ScanStatus = "pending"
	ScanClean    ScanStatus = "clean"
	ScanInfected ScanStatus = "infected"
)

// VideoDeliverable はスキャナ接続後の隔離仕様です。隔離中
// （検査未完了・感染）は配信せず、署名付きURLの期限内だけ配信します。
// 未接続の間の運用ゲートは DeliverableForScanState（pending 配信可）で、
// 署名URLは期限なしで確定済みのため本関数は配信経路では使っていません。
func VideoDeliverable(scan ScanStatus, signedURLExpiresAt, now time.Time) bool {
	return scan == ScanClean && !signedURLExpiresAt.IsZero() && now.Before(signedURLExpiresAt)
}

// TaxEvidenceRetentionYears は税務証拠・取引記録の保持年数です。
// 注文・決済・返金・コーチ報酬等の取引記録とその証拠参照は
// 権利行使による削除伝播の対象外で、7年保持します（A21追記）。
// 起算点は既存設計どおり注文終端等（DeletionDue の from）で、
// order_records.retain_until が保持期限の正本です。
const TaxEvidenceRetentionYears = 7

// IsDeletionExcluded は保持カテゴリが削除伝播の対象外かを返します。
// 税務証拠（order_tax）は常に対象外です。未知カテゴリも安全側に
// 倒して対象外とし、推測で消しません（fail-closed）。
func IsDeletionExcluded(category RetentionCategory) bool {
	switch category {
	case RetentionVideo, RetentionConsultation, RetentionAgeResidence,
		RetentionConsent, RetentionSupport, RetentionCoachContract,
		RetentionSecurityLog, RetentionBackup, RetentionFailedUpload:
		return false
	default:
		// RetentionOrderTax を含む。
		return true
	}
}

// DeletionPlanEntry は削除伝播の対象・対象外の1行です。
type DeletionPlanEntry struct {
	Category RetentionCategory
	Excluded bool
	Reason   string
}

// DeletionPlan は全保持カテゴリの削除可否を返します。
// 税務証拠は理由付きで対象外として明示します。
func DeletionPlan() []DeletionPlanEntry {
	categories := []RetentionCategory{
		RetentionVideo, RetentionConsultation, RetentionAgeResidence,
		RetentionOrderTax, RetentionConsent, RetentionSupport,
		RetentionCoachContract, RetentionSecurityLog, RetentionBackup,
		RetentionFailedUpload,
	}
	plan := make([]DeletionPlanEntry, 0, len(categories))
	for _, category := range categories {
		entry := DeletionPlanEntry{Category: category, Excluded: IsDeletionExcluded(category)}
		if category == RetentionOrderTax {
			entry.Reason = "税務証拠・取引記録は7年保持し削除対象外"
		}
		plan = append(plan, entry)
	}
	return plan
}
