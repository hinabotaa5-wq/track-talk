package httpx

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/consentlog"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/jst"
	"github.com/jackc/pgx/v5"
)

// (1) 動画添削・追加質問の購入前チェック。未成年（の可能性がある人）にだけ求める（本体 #1045）。
// 保護者が契約するサポートプランの同意には使わない。

// minorDeclarationReq は、購入の操作で一緒に送る宣言。ShownAt・CheckedAt は、画面に宣言を出した時刻と
// チェックを入れた時刻（利用者の端末の時計）。証跡として残すだけで、有無や値で購入を止めない。
type minorDeclarationReq struct {
	GuardianEmail      string     `json:"guardian_email,omitempty"`
	GuardianPermission bool       `json:"guardian_permission"`
	ShownAt            *time.Time `json:"guardian_permission_shown_at,omitempty"`
	CheckedAt          *time.Time `json:"guardian_permission_checked_at,omitempty"`
}

// minorPurchase は、宣言の記録に写す取引の中身。
type minorPurchase struct {
	paymentID *uuid.UUID
	refType   string
	refID     uuid.UUID
	amount    int32
	coachID   *uuid.UUID
}

// errMinorDeclarationRequired は、購入前チェックがないときの互換エラーコード。
var errMinorDeclarationRequired = &ticketRuleError{"guardian_permission_required", "購入前の注意事項を確認して、チェックを入れてください。"}

// birthYearKnown は、年齢の判定に使える情報があるか。
// 生まれた年（birth_year か、旧方式の birth_month）に加え、米国登録・居住変更で
// 成人判定済みの人（us_adult_assessed）は生まれた年を聞かない。
// 情報がない人はプロフィール画面で生まれた年を登録するまで、ほかの画面へ進めない（Web のゲート）。
func birthYearKnown(p db.Profile) bool {
	return p.BirthYear != nil || p.BirthMonth != nil || p.UsAdultAssessed
}

// birthDataSaysMinor は、登録済みの生年・生年月が未成年を示すか。
// 米国で成人判定済みでも、生年側が未成年を示す矛盾データでは安全側に倒す。
func birthDataSaysMinor(p db.Profile, now time.Time) bool {
	return birthDataUnderAge(p, 18, now)
}

// birthDataUnderAge は、登録済みの生年・生年月が threshold 歳未満を示すか（#2149: 米国の州ごとの成年基準 18／19／21）。
// 年精度では今年−生年≦threshold−1、月精度では生年月の threshold 年後の翌月1日より前なら未満（isMinor と同じ数え方）。
func birthDataUnderAge(p db.Profile, threshold int, now time.Time) bool {
	if p.BirthMonth != nil {
		adult := time.Date(p.BirthMonth.Year()+threshold, p.BirthMonth.Month()+1, 1, 0, 0, 0, 0, jst.Zone)
		if now.In(jst.Zone).Before(adult) {
			return true
		}
	}
	if p.BirthYear != nil && now.In(jst.Zone).Year()-int(*p.BirthYear) <= threshold-1 {
		return true
	}
	return false
}

// usBirthDataUnderage は、米国居住者の保存済みの生年・生年月が申告州の成年基準未満を示すか（#2149）。
func usBirthDataUnderage(ctx context.Context, q *db.Queries, userID uuid.UUID, state string, now time.Time) (bool, error) {
	threshold, ok := consentlog.ThresholdAge("US", state)
	if !ok {
		return false, nil
	}
	p, err := q.GetProfileByID(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return birthDataUnderAge(p, threshold, now), nil
}

// under13Certain は、登録済みの生年・生年月から確実に13歳未満と言えるか（本体 #1959）。
// 年精度では今年−生年≦12、月精度では生年月が13年前の月より後なら、誕生日によらず13歳未満。
// どちらか一方でも該当すれば13歳未満として扱う（若い方を採用し、矛盾データで成人化しない）。
// birthDataConsistent は、生年と生年月が両方あり年が一致するか。
// 一致する場合は月精度の判定をそのまま使い、矛盾する場合だけ若い方を採用する。
func birthDataConsistent(p db.Profile) bool {
	return p.BirthYear != nil && p.BirthMonth != nil && int(*p.BirthYear) == p.BirthMonth.Year()
}

func under13Certain(p db.Profile, now time.Time) bool {
	jstNow := now.In(jst.Zone)
	if p.BirthYear != nil && !birthDataConsistent(p) && jstNow.Year()-int(*p.BirthYear) <= 12 {
		return true
	}
	if p.BirthMonth != nil {
		threshold := time.Date(jstNow.Year()-13, jstNow.Month(), 1, 0, 0, 0, 0, time.UTC)
		birth := time.Date(p.BirthMonth.Year(), p.BirthMonth.Month(), 1, 0, 0, 0, 0, time.UTC)
		if birth.After(threshold) {
			return true
		}
	}
	return false
}

var errUnder13 = &ticketRuleError{"under_13_not_allowed", "13歳未満の方は登録・申込みできません。"}

// requireNotUnder13 は、確実に13歳未満の既存アカウントの新規購入・申込みを遮断する（本体 #1959）。
// アカウント自体の停止・削除はせず、ログイン・閲覧・退会は妨げない。
func requireNotUnder13(p db.Profile, now time.Time) error {
	if under13Certain(p, now) {
		return errUnder13
	}
	return nil
}

// 海外コーチへの申込みは当面、18歳以上であることが確認できる人だけ（本体 #2090）。
// 未成年（の可能性がある人）は保護者許可チェックを通しても海外コーチには申し込めないため、
// チェックや確定の前に理由を出して止める。国内コーチは従来どおり保護者許可で申し込める。
// 13歳未満は海外・国内を問わず errUnder13 を優先し、理由を取り違えない。
var errMinorForeignCoach = &ticketRuleError{"minor_foreign_coach_not_allowed", "海外のコーチへのお申し込みは、18歳以上であることが確認できる方のみです。国内のコーチには、保護者の許可を得てお申し込みいただけます。"}

func requireCoachAgeEligible(p db.Profile, coachCountryCode string, now time.Time) error {
	if err := requireNotUnder13(p, now); err != nil {
		return err
	}
	if possiblyMinor(p, now) && isForeignCoach(coachCountryCode) {
		return errMinorForeignCoach
	}
	return nil
}

// possiblyMinor は、未成年（の可能性がある人）か。birth_year と birth_month の両方を見て
// 若い方を採用する（本体 #1959。片方を成人に書き換えても、もう片方の未成年申告が残れば未成年扱い）。
//   - birth_month: 月精度の isMinor。
//   - birth_year: 今年−生年が18以下なら「未成年の可能性あり」（今年18歳になる人は誕生日前は17歳）。
//   - 年の情報がない人は、安全側で未成年側に倒す。
func possiblyMinor(p db.Profile, now time.Time) bool {
	if p.UsAdultAssessed && !birthDataSaysMinor(p, now) {
		return false
	}
	if p.BirthMonth == nil && p.BirthYear == nil {
		return true
	}
	if p.BirthMonth != nil && (p.BirthYear == nil || birthDataConsistent(p)) {
		return isMinor(*p.BirthMonth, now)
	}
	if p.BirthMonth != nil && isMinor(*p.BirthMonth, now) {
		return true
	}
	if p.BirthYear != nil && now.In(jst.Zone).Year()-int(*p.BirthYear) <= 18 {
		return true
	}
	return false
}

// purchaseNoticeRequired は、(1) の購入前チェックを求める相手か（本体 #1045）。
// クライアントの申告ではなく profile から決める。判定は possiblyMinor（若い方を採用）。
func purchaseNoticeRequired(p db.Profile, now time.Time) bool {
	return possiblyMinor(p, now)
}

const minorPurchaseAmountLimitYen int32 = 10000

var errMinorPurchaseAmountLimit = &ticketRuleError{"minor_purchase_amount_limit", "この金額の申込みは、保護者と相談のうえ、お問い合わせからご連絡ください。"}

// minorUnder16Required は、令和8年改正の16歳未満の判定を先取りする。
// birth_month 優先。birth_year のみは今年−生年≦16を安全側で対象とする。
func minorUnder16Required(p db.Profile, now time.Time) bool {
	jstNow := now.In(jst.Zone)
	if p.UsAdultAssessed && !birthDataSaysMinor(p, now) {
		return false
	}
	if p.BirthMonth == nil && p.BirthYear == nil {
		return true
	}
	monthOnly := p.BirthMonth != nil && (p.BirthYear == nil || birthDataConsistent(p))
	if p.BirthMonth != nil {
		birth := *p.BirthMonth
		age := jstNow.Year() - birth.Year()
		todayMonth, todayDay := jstNow.Month(), jstNow.Day()
		if birth.Month() > todayMonth || (birth.Month() == todayMonth && birth.Day() > todayDay) {
			age--
		}
		if age < 16 {
			return true
		}
		if monthOnly {
			return false
		}
	}
	if p.BirthYear != nil && jstNow.Year()-int(*p.BirthYear) <= 16 {
		return true
	}
	return false
}

func requireMinorPurchaseAmount(p db.Profile, amount int32, now time.Time) error {
	if err := requireNotUnder13(p, now); err != nil {
		return err
	}
	if purchaseNoticeRequired(p, now) && amount > minorPurchaseAmountLimitYen {
		return errMinorPurchaseAmountLimit
	}
	return nil
}

// minorCumulativeQuerier は累計の集計に使う最小の接続（pool でもトランザクションでもよい）。
type minorCumulativeQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// minorMonthlyCardTotal は、本人の当月（日本時間の暦月）のカード請求累計を返す（本体 #1594）。
// スタンダード・プレミアム（review_payments）と追加質問（coaching_consultations、保護者契約分を除く）を数える。
// 金額はクーポン適用後の請求額で、返金確定分（refunded_yen）は除く（返金処理中は除かない）。
// 決済画面を開いて未失効の分も数え、複数画面を開いて後からまとめて払う回避を防ぐ。
// excludeReviewRequestID / excludeConsultationID は、いま決済画面を作り直している申込み自身を二重に数えないための除外。
func minorMonthlyCardTotal(ctx context.Context, q minorCumulativeQuerier, userID uuid.UUID, now time.Time, excludeReviewRequestID, excludeConsultationID *uuid.UUID) (int32, error) {
	return minorMonthlyCardTotalMode(ctx, q, userID, now, excludeReviewRequestID, excludeConsultationID, true)
}

// minorMonthlyCardTotalMode は includePending のとき決済画面を開いた分（未失効）も数える。
// 決済完了時の再検査では、成立した支払いだけを数える（includePending=false）。
// 未失効の予約は購入開始時の判定で既に枠を押さえており、完了時に他人の予約まで数えると
// 先に払った分が後から開いた画面のせいで取り消されてしまう。完了した分同士は、
// 完了のたびに本人ロックの中で再検査することで上限を超えない。
func minorMonthlyCardTotalMode(ctx context.Context, q minorCumulativeQuerier, userID uuid.UUID, now time.Time, excludeReviewRequestID, excludeConsultationID *uuid.UUID, includePending bool) (int32, error) {
	jstNow := now.In(jst.Zone)
	monthStart := time.Date(jstNow.Year(), jstNow.Month(), 1, 0, 0, 0, 0, jst.Zone)
	monthEnd := monthStart.AddDate(0, 1, 0)
	var total int32
	err := q.QueryRow(ctx, `
SELECT (
  SELECT COALESCE(sum(CASE WHEN status='pending' THEN amount_yen ELSE amount_yen-refunded_yen END),0)
  FROM review_payments
  WHERE payer_id=$1 AND method='card'
    AND ($4::uuid IS NULL OR request_id IS DISTINCT FROM $4)
    AND ((status IN ('authorized','captured','partially_refunded','refunded','refund_pending')
          AND COALESCE(captured_at,authorized_at) >= $2 AND COALESCE(captured_at,authorized_at) < $3)
      OR ($6 AND status='pending' AND session_expires_at > now()))
) + (
  SELECT COALESCE(sum(CASE WHEN payment_state='unpaid' THEN price_yen ELSE price_yen-refunded_yen END),0)
  FROM coaching_consultations
  WHERE requester_id=$1 AND funding='cash' AND contract_id IS NULL
    AND ($5::uuid IS NULL OR id <> $5)
    AND ((payment_state IN ('paid','partially_refunded','refunded','refund_pending')
          AND paid_at >= $2 AND paid_at < $3)
      OR (payment_state='unpaid' AND status='awaiting_payment'
          AND checkout_session_id IS NOT NULL AND $6 AND session_expires_at > now()))
)`, userID, monthStart, monthEnd, excludeReviewRequestID, excludeConsultationID, includePending).Scan(&total)
	return total, err
}

// requireMinorMonthlyCumulative は、未成年（の可能性がある人）の当月累計上限（本体 #1594）。
// 当月累計 + 今回の請求額が上限を超える購入を遮断する（ちょうど上限は可）。現金0円は対象外。
func requireMinorMonthlyCumulative(ctx context.Context, q minorCumulativeQuerier, p db.Profile, amount int32, now time.Time, excludeReviewRequestID, excludeConsultationID *uuid.UUID) error {
	if err := requireNotUnder13(p, now); err != nil {
		return err
	}
	if amount <= 0 || !purchaseNoticeRequired(p, now) {
		return nil
	}
	total, err := minorMonthlyCardTotal(ctx, q, p.ID, now, excludeReviewRequestID, excludeConsultationID)
	if err != nil {
		return err
	}
	if total+amount > minorPurchaseAmountLimitYen {
		return errMinorPurchaseAmountLimit
	}
	return nil
}

// minorCompletionExceedsLimit は、決済が成立した時点で未成年の当月累計上限を超えるか（監査 B-01）。
// 決済画面の期限を過ぎてから正規の支払い通知が遅れて届くと、購入開始時の予約集計からは
// 外れた分がそのまま成立し、間に別の購入が入っていると上限を超え得た。
// 呼び出し側は本人ロック（LockReviewRequester）を持ったトランザクションの中で呼ぶこと。
// 超える場合は提供を始めず、既存の解放経路（仮押さえ取消・返金）に回す。
func minorCompletionExceedsLimit(ctx context.Context, q minorCumulativeQuerier, p db.Profile, amount int32, now time.Time) (bool, error) {
	if under13Certain(p, now) {
		return true, nil
	}
	if amount <= 0 || !purchaseNoticeRequired(p, now) {
		return false, nil
	}
	total, err := minorMonthlyCardTotalMode(ctx, q, p.ID, now, nil, nil, false)
	if err != nil {
		return false, err
	}
	return total+amount > minorPurchaseAmountLimitYen, nil
}

// requirePurchaseNotice は、決済前のチェックが必要なのにないときにエラーを返す。
// required には「支払いがあり、かつ purchaseNoticeRequired」の結果を渡す。
func requirePurchaseNotice(required, declared bool) error {
	if required && !declared {
		return errMinorDeclarationRequired
	}
	return nil
}

// decodeMinorDeclaration は、本文のない操作（追加相談の送信・支払い）で、任意の本文から宣言を読む。本文が空なら宣言なし。
func decodeMinorDeclaration(r *http.Request) (minorDeclarationReq, error) {
	var req minorDeclarationReq
	if err := DecodeJSON(r, &req); err != nil {
		if errors.Is(err, io.EOF) {
			return minorDeclarationReq{}, nil
		}
		return minorDeclarationReq{}, err
	}
	return req, nil
}

// clientTime は、端末から届いた時刻を記録に使えるものだけ通す。届いた時より1日以上前や、
// 5分以上先のもの（端末の時計の大きな狂いや作った値）は記録しない。
func clientTime(t *time.Time, now time.Time) *time.Time {
	if t == nil || t.Before(now.Add(-24*time.Hour)) || t.After(now.Add(5*time.Minute)) {
		return nil
	}
	v := t.UTC()
	return &v
}

// consultationEligibility は (1) の年齢ゲートを置かず、(2) の既存同意確認だけを維持する。
func (s *Server) consultationEligibility(ctx context.Context, q *db.Queries, owner db.Profile, reviewRoom bool) error {
	if reviewRoom {
		return nil
	}
	return s.guardianConsentEligibility(ctx, q, owner)
}

// purchaseNoticeVersion は購入前チェックの版。注意文と宣言を別々に記録する。
const purchaseNoticeVersion = "purchase-notice-2026-12-10"

// recordPurchaseNotice は、チェックを求めた購入だけ記録を残す。成人と確定できる人の購入では記録を作らない（本体 #1045）。
func recordPurchaseNotice(ctx context.Context, q *db.Queries, account db.Profile, purchase minorPurchase, decl minorDeclarationReq) error {
	now := time.Now()
	if !purchaseNoticeRequired(account, now) {
		return nil
	}
	declarationText := "保護者に許可をもらいました"
	noticeText := "未成年の方は、購入前に保護者の許可を取ってください。許可がない場合は購入できません。"
	var email *string
	if purchase.paymentID != nil {
		address := strings.TrimSpace(decl.GuardianEmail)
		email = &address
	}
	amount := purchase.amount
	return q.InsertMinorPurchaseDeclaration(ctx, db.InsertMinorPurchaseDeclarationParams{
		GuardianEmail: email, GuardianPaymentID: purchase.paymentID,
		ID: uuid.New(), MinorID: account.ID, RefType: purchase.refType, RefID: purchase.refID, TextVersion: purchaseNoticeVersion,
		DeclarationText: &declarationText, NoticeText: &noticeText, AmountYen: &amount, CoachID: purchase.coachID,
		ClientShownAt: clientTime(decl.ShownAt, now), ClientCheckedAt: clientTime(decl.CheckedAt, now),
	})
}
