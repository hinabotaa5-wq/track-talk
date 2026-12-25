package httpx

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/hinata/track-talk/apps/api/internal/baseprice"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/jst"
	"github.com/hinata/track-talk/apps/api/internal/mail"
	"github.com/hinata/track-talk/apps/api/internal/push"
)

// 運営者通知（#624、運営者決定 2026-11-13）。
// 管理画面で見て対応まで完結する6種（問い合わせ・通報・価格申請・コーチ応募・プロフィール変更・
// 口座登録完了）は、メールではなく管理者全員へのアプリ内通知（ベル＋プッシュ）で知らせる（本体 #2385、
// 運営者決定 2026-12-24）。組み立ては operatorInAppNotice、届けるのは notifyOperatorInApp。
// 支払い・返金・送金系など外部確認が要る通知は従来どおりメールで、宛先は設定値 OPERATOR_NOTICE_EMAIL
// （config.OperatorNoticeEmail）。コードに固定しない（本体 #2180）。各メールの組み立てでは宛先を入れず、
// 送る直前（notifyOperatorNotice・operatorNoticeRecipient）で設定値を入れる。
// 問い合わせ本文・応募の実績文は通知に入れない。未ログインの /contact の mailto は対象外。
const (
	coachApplicationNoticeSubject   = "コーチ応募がありました"
	coachProfileUpdateNoticeSubject = "コーチがプロフィールを変更しました"
	inquiryNoticeSubject            = "お問い合わせがありました"
	coachPriceNoticeSubject         = "コーチから価格申請がありました"
	reviewNoticeSubject             = "支払いが完了しました"
	disputeNoticeSubject            = "支払いに異議が申し立てられました"
	reportNoticeSubject             = "通報がありました"
	coachPayoutNoticeSubject        = "コーチの受け取り口座登録が完了しました"
	operatorNoticeTimeLayout        = "2006-01-02 15:04:05"
)

// operatorAdminLink はメールに載せる管理画面リンク。直リンクが無ければ /admin。
func (s *Server) operatorAdminLink() string {
	if base := strings.TrimSpace(s.cfg.WebBaseURL); base != "" {
		return strings.TrimRight(base, "/") + "/admin"
	}
	return "/admin"
}

func operatorNoticeTime(t time.Time) string {
	return t.In(jst.Zone).Format(operatorNoticeTimeLayout) + " JST"
}

// operatorAdminPath・operatorCoachPricesPath は、アプリ内通知の行き先（相対パス）。
// 管理画面のタブは URL で直接開けないため、問い合わせ・通報・コーチ系は /admin へ送り、赤バッジで該当タブへ誘導する。
const (
	operatorAdminPath       = "/admin"
	operatorCoachPricesPath = "/admin/coaching/prices"
)

// operatorInAppNotice は、管理者へのアプリ内通知（ベル＋プッシュ）1件分。
// Title は従来のメール件名と同じ文言。Body は最小限（問い合わせ本文・件名・連絡先・通報本文・口座情報・
// プロフィール変更前後の内容・当事者の個人情報は入れない）。URL は押したときの行き先。
type operatorInAppNotice struct {
	Title string
	Body  string
	URL   string
	Tag   string
}

func coachApplicationNotice(name, tier string, events []string, desiredPriceLines []string, appliedAt time.Time) operatorInAppNotice {
	lines := []string{
		"応募者名：" + name,
		"枠：" + tier,
		"担当種目：" + strings.Join(events, "、"),
	}
	lines = append(lines, desiredPriceLines...)
	lines = append(lines, "応募時刻："+operatorNoticeTime(appliedAt))
	return operatorInAppNotice{
		Title: coachApplicationNoticeSubject,
		Body:  strings.Join(lines, "\n"),
		URL:   operatorAdminPath,
		Tag:   "operator-coach-application",
	}
}

// coachPlanLabel は価格申請・支払い完了のプラン名を運営者向けの表記にする。
func coachPlanLabel(plan string) string {
	switch plan {
	case coachPlanStandard:
		return "スタンダード"
	case coachPlanPremium:
		return "プレミアム"
	default:
		return plan
	}
}

// formatBaseAmount は基準通貨の額を表示する。JPY は円、USD は $、GBP は £、
// それ以外（CAD・AUD など）は通貨コードを併記する。JPY 以外は最小単位の100分の1が主単位。
func formatBaseAmount(currency string, amountMinor int64) string {
	if currency == "JPY" {
		return "¥" + formatYen64(amountMinor)
	}
	amount := fmt.Sprintf("%s.%02d", formatYen64(amountMinor/100), amountMinor%100)
	switch currency {
	case "USD":
		return "$" + amount
	case "GBP":
		return "£" + amount
	default:
		return currency + " " + amount
	}
}

// desiredPriceLines は応募・招待時の希望価格を、コーチ応募メールに載せる行にする。
// 設定があるプランだけを出し、基準通貨が JPY 以外なら円換算も併記する。
func desiredPriceLines(wanted map[string]*int64, bases map[string]baseprice.Price) []string {
	var lines []string
	for _, plan := range []string{coachPlanStandard, coachPlanPremium} {
		yen := wanted[plan]
		base, hasBase := bases[plan]
		if yen == nil && !hasBase {
			continue
		}
		line := "希望価格（" + coachPlanLabel(plan) + "）："
		switch {
		case hasBase && base.Currency != "JPY":
			line += formatBaseAmount(base.Currency, base.Amount)
			if yen != nil {
				line += "（円換算 ¥" + formatYen64(*yen) + "）"
			}
		case yen != nil:
			line += "¥" + formatYen64(*yen)
		default:
			line += formatBaseAmount(base.Currency, base.Amount)
		}
		lines = append(lines, line)
	}
	return lines
}

// inquiryNotice は問い合わせのアプリ内通知。送信元と種類だけを載せ、件名・本文・連絡先メール・
// 送信者のユーザーIDは入れない（管理画面で見る）。
func inquiryNotice(source, category string, receivedAt time.Time) operatorInAppNotice {
	return operatorInAppNotice{
		Title: inquiryNoticeSubject,
		Body: strings.Join([]string{
			"送信元：" + source,
			"種類：" + category,
			"受付時刻：" + operatorNoticeTime(receivedAt),
		}, "\n"),
		URL: operatorAdminPath,
		Tag: "operator-inquiry",
	}
}

// operatorNoticeMailFailed・operatorNoticeRetryAbandoned は、運営者通知の欠落を
// ログベースのアラートで拾うための定数メッセージ（本体 #1992、docs/cloud-run-deploy.md）。
// 文言を変えるとアラートが外れるので変えない。アプリ内通知へ移した6種（本体 #2385）が届けられなかった
// ときも、同じ operatorNoticeMailFailed を出す（文言に mail が残るのはアラートとの互換のため）。
const (
	operatorNoticeMailFailed     = "operator notice mail failed"
	operatorNoticeRetryAbandoned = "operator notice retry abandoned"
)

// notifyOperatorNotice は保存成功後の運営者通知を送る。送信に失敗しても（メール未設定を含む）
// 呼び出し元の保存は成功のままにし、識別子とエラーの種類だけを ERROR でログに残す。
// 本文・連絡先の値はログに出さない。失敗は戻り値でも返す。送信済みの印を使う4種
// （価格申請・支払い完了・チャージバック・口座登録完了）は呼び出し側が印を戻して tick で再送し、
// 集約対象（問い合わせ・通報）は保留に戻して tick の集約メールで再送を試みる。
func (s *Server) notifyOperatorNotice(ctx context.Context, msg mail.Message, idempotencyKey, idKey, idValue string) error {
	to, err := s.operatorNoticeRecipient()
	if err != nil {
		slog.Error(operatorNoticeMailFailed, idKey, idValue, "err", err)
		return err
	}
	msg.To = to
	if err := s.sendMailOnce(ctx, msg, idempotencyKey); err != nil {
		slog.Error(operatorNoticeMailFailed, idKey, idValue, "err", err)
		return err
	}
	return nil
}

// errOperatorNoticeRecipientMissing は、運営者通知の宛先（OPERATOR_NOTICE_EMAIL）が未設定のとき。
// 宛先の値はエラー・ログに出さない。
var errOperatorNoticeRecipientMissing = errors.New("operator notice recipient not configured")

// operatorNoticeRecipient は運営者通知の宛先（設定値）。未設定・設定例のままなら送らない（本体 #2180）。
// 未設定時に以前の固定の宛先へ送り続けると、コードから宛先をなくせないため、送信失敗と同じ扱いにして
// 既存の ERROR ログ（operatorNoticeMailFailed のアラート）で気づけるようにする。印を使う通知は再送対象のまま残る。
func (s *Server) operatorNoticeRecipient() (string, error) {
	to := strings.TrimSpace(s.cfg.OperatorNoticeEmail)
	if to == "" || isOpsAlertPlaceholderEmail(to) {
		return "", errOperatorNoticeRecipientMissing
	}
	return to, nil
}

// errOperatorNoticeNoAdmins は、アプリ内通知の宛先になる管理者が1人もいないとき。送信失敗と同じ扱いにする。
var errOperatorNoticeNoAdmins = errors.New("operator notice: no admin recipients")

// operatorNoticePushTTL は、管理者へのプッシュの有効期間。ベルには残るので、古いプッシュは送らない。
const operatorNoticePushTTL = 24 * time.Hour

// notifyOperatorInApp は、アプリ内へ移した運営者通知（本体 #2385）を管理者全員（requireAdmin と同じ
// is_admin の判定）へ届ける。ベル通知は kind=message・coaching_role なしで、同じ見出し・同じ行き先の未読が
// あれば新しく足さずに最新化される（量産でベルが溢れない）。プッシュは push outbox 経由で、
// 運営者通知は利用者向けの通知設定の対象外（notifyImportant）なので設定 OFF でも止まらない。
// 管理者がいない・ベルを作れないときは、メール送信失敗と同じく ERROR の定数ログを残してエラーを返す。
// 呼び出し側は従来どおり、印を使うものは印を戻し、集約対象は保留に戻して再送する。メールへの
// フォールバックはしない。ログに本文は出さない。
func (s *Server) notifyOperatorInApp(ctx context.Context, n operatorInAppNotice, dedupKey, idKey, idValue string) error {
	if err := s.deliverOperatorInApp(ctx, n, dedupKey); err != nil {
		slog.Error(operatorNoticeMailFailed, idKey, idValue, "channel", "in_app", "err", err)
		return err
	}
	return nil
}

func (s *Server) deliverOperatorInApp(ctx context.Context, n operatorInAppNotice, dedupKey string) error {
	ids, err := s.q.ListAdminProfileIDs(ctx)
	if err != nil {
		return err
	}
	if len(ids) == 0 {
		return errOperatorNoticeNoAdmins
	}
	url := n.URL
	if url == "" {
		url = operatorAdminPath
	}
	var failed error
	var delivered []uuid.UUID
	for _, id := range ids {
		if err := s.q.InsertMessageNotification(ctx, db.InsertMessageNotificationParams{
			ID:          uuid.New(),
			RecipientID: id,
			Title:       &n.Title,
			Body:        &n.Body,
			Url:         &url,
		}); err != nil {
			failed = err
			continue
		}
		delivered = append(delivered, id)
	}
	// ベルを作れた管理者にはプッシュも送る。一部が失敗して再送になっても、ベルは同じ見出し・行き先の
	// 未読へ最新化されるだけで増えない。
	if len(delivered) > 0 && s.push.Configured() {
		msg := push.Message{Title: n.Title, Body: n.Body, URL: url, Tag: n.Tag}
		expiresAt := s.now().Add(operatorNoticePushTTL)
		for _, id := range delivered {
			s.enqueuePushOutbox(ctx, id, notifyImportant, msg, operatorNoticePushTTL, expiresAt, dedupKey+"-"+id.String())
		}
		s.sendPendingOutbox(ctx, int32(len(delivered)))
	}
	return failed
}

// releaseOperatorNotice は送信に失敗した通知の印を戻す。戻せなくても（DB エラー）ログに残して続ける。
// 戻せなかった印は送信済みのまま残るため、ERROR で知らせる。
func releaseOperatorNotice(kind, ref string, err error) {
	if err != nil {
		slog.Error("operator notice release failed", "kind", kind, "ref", ref, "err", err)
	}
}

// coachApplicationNoticeKey の冪等キーはプロフィールID＋保存後の applied_at。
// upsert のため審査待ち中の書き直し・見送り／取下げ後の出し直しでも保存のたびに1通送る。
func coachApplicationNoticeKey(profileID string, appliedAt time.Time) string {
	return "coach-application-notice-" + profileID + "-" + appliedAt.UTC().Format(time.RFC3339Nano)
}

func inquiryNoticeKey(inquiryID string) string {
	return "inquiry-notice-" + inquiryID
}

// notifyCoachApplication はコーチ応募の保存成功後に管理者へアプリ内通知を送る。応答を失敗させない。
// 希望価格（source='coach_apply' の価格申請）は別通知にせず、この通知に載せる。
// 即時送信のみで再送はしない（失敗は ERROR ログ。審査待ちの件数は管理画面の赤バッジでも分かる）。
func (s *Server) notifyCoachApplication(ctx context.Context, profileID, name, tier string, events []string, desiredPriceLines []string, appliedAt time.Time) {
	s.notifyOperatorInApp(ctx,
		coachApplicationNotice(name, tier, events, desiredPriceLines, appliedAt),
		coachApplicationNoticeKey(profileID, appliedAt),
		"profile_id", profileID)
}

// coachProfileUpdateNotice は、承認済みコーチの自己編集の変更通知。
// 変更した項目の名前だけを載せ、変更前後の内容（実績文など）は入れない。
func coachProfileUpdateNotice(name string, fields []string, updatedAt time.Time) operatorInAppNotice {
	return operatorInAppNotice{
		Title: coachProfileUpdateNoticeSubject,
		Body: strings.Join([]string{
			"コーチ名：" + name,
			"変更した項目：" + strings.Join(fields, "、"),
			"変更時刻：" + operatorNoticeTime(updatedAt),
		}, "\n"),
		URL: operatorAdminPath,
		Tag: "operator-coach-profile-update",
	}
}

// coachProfileUpdateNoticeKey の冪等キーはプロフィールID＋更新後の updated_at。
func coachProfileUpdateNoticeKey(profileID string, updatedAt time.Time) string {
	return "coach-profile-update-notice-" + profileID + "-" + updatedAt.UTC().Format(time.RFC3339Nano)
}

// notifyCoachProfileUpdate は自己編集の保存成功後、実際に変わった項目があるときだけ管理者へ知らせる。応答を失敗させない。
func (s *Server) notifyCoachProfileUpdate(ctx context.Context, profileID, name string, fields []string, updatedAt time.Time) {
	s.notifyOperatorInApp(ctx,
		coachProfileUpdateNotice(name, fields, updatedAt),
		coachProfileUpdateNoticeKey(profileID, updatedAt),
		"profile_id", profileID)
}

// notifyInquiry は問い合わせの保存成功後に管理者へ知らせる。応答を失敗させない。
// 量産対策として15分集約＋全体上限を通す（本体 #1963）。脆弱性報告
// （category=disclosure）は集約せず即時送信する。
func (s *Server) notifyInquiry(ctx context.Context, inquiryID, source, category string, receivedAt time.Time) {
	s.notifyAggregatedOperatorNotice(ctx, operatorNoticeInquiry, category == "disclosure",
		inquiryNotice(source, category, receivedAt),
		inquiryNoticeKey(inquiryID),
		"inquiry_id", inquiryID)
}

// coachPriceNotice は、コーチ画面からの価格申請の運営者通知。
// 申請から10分たち、まだ承認待ちのものだけが tick の claim で渡ってくる。
func coachPriceNotice(row db.ClaimDueCoachPriceOperatorNoticesRow) operatorInAppNotice {
	amount := "¥" + formatYenNumber(row.PriceYen)
	if row.BaseCurrency != nil && row.BaseAmountMinor != nil && *row.BaseCurrency != "JPY" {
		amount = formatBaseAmount(*row.BaseCurrency, *row.BaseAmountMinor) +
			"（円換算（申請時）¥" + formatYenNumber(row.PriceYen) + "）"
	}
	return operatorInAppNotice{
		Title: coachPriceNoticeSubject,
		Body: strings.Join([]string{
			"コーチ名：" + row.CoachName,
			"プラン：" + coachPlanLabel(row.Plan),
			"申請額：" + amount,
			"申請時刻：" + operatorNoticeTime(row.UpdatedAt),
		}, "\n"),
		URL: operatorCoachPricesPath,
		Tag: "operator-coach-price",
	}
}

// sendDueCoachPriceOperatorNotices は、申請から10分たった価格申請を管理者へアプリ内通知で知らせる。
// claim で送信済みの印を先に付け、届けられなかったら印を戻して次の tick で送り直す（本体 #1992）。
// 戻り値は送れた数。
func (s *Server) sendDueCoachPriceOperatorNotices(ctx context.Context) (int, error) {
	rows, err := s.q.ClaimDueCoachPriceOperatorNotices(ctx)
	if err != nil {
		return 0, err
	}
	sent := 0
	for _, row := range rows {
		if err := s.notifyOperatorInApp(ctx,
			coachPriceNotice(row),
			"coach-price-operator-notice-"+row.ID.String()+"-"+row.UpdatedAt.UTC().Format(time.RFC3339Nano),
			"coach_price_application_id", row.ID.String()); err != nil {
			if row.ClaimedAt != nil {
				releaseOperatorNotice("coach_price_application", row.ID.String(),
					s.q.ReleaseCoachPriceOperatorNotice(ctx, db.ReleaseCoachPriceOperatorNoticeParams{ID: row.ID, ClaimedAt: *row.ClaimedAt}))
			}
			continue
		}
		sent++
	}
	return sent, nil
}

// reviewNoticeMail は、選手の支払い完了の運営者通知。相談文・動画・選手の個人情報は入れない。
// 米国（USD）の依頼はドル建ての内訳で出す。
func reviewNoticeMail(row db.ClaimDueReviewOperatorNoticesRow, coachName, adminLink string) mail.Message {
	amount := "¥" + formatYenNumber(row.BasePriceYen-row.CouponDiscountYen)
	if row.CouponDiscountYen > 0 {
		amount += "（価格 ¥" + formatYenNumber(row.BasePriceYen) +
			"、クーポン割引 -¥" + formatYenNumber(row.CouponDiscountYen) + "）"
	}
	plan := coachPlanLabel(row.Plan)
	if row.IsUsd {
		// 米国（USD）の依頼の円建て欄はコーチの円換算価格（取引条件通知の土台）なので、
		// 実際に払われたセント建ての内訳を出す。
		plan += "（米国・USD）"
		if row.UsdIsTest {
			plan += "［テスト注文］"
		}
		amount = formatBaseAmount("USD", row.UsdTotalCents) + "（価格 " + formatBaseAmount("USD", row.UsdPriceCents)
		if row.UsdCouponCents > 0 {
			amount += "、割引 -" + formatBaseAmount("USD", row.UsdCouponCents)
		}
		amount += "、税 " + formatBaseAmount("USD", row.UsdTaxCents) + "）"
	}
	return mail.Message{
		Subject: reviewNoticeSubject,
		Text: strings.Join([]string{
			"支払いが完了しました。",
			"プラン：" + plan,
			"コーチ名：" + coachName,
			"金額：" + amount,
			"状態：支払い完了",
			"申込時刻：" + operatorNoticeTime(row.CreatedAt),
			"管理画面：" + adminLink,
		}, "\n"),
	}
}

// reviewNoticeCoachName は、支払い完了通知に載せるコーチ名を決める。
// 指名時の名前を優先し、無ければ担当コーチ、次に指名先の現在の名前を引く。
func (s *Server) reviewNoticeCoachName(ctx context.Context, row db.ClaimDueReviewOperatorNoticesRow) string {
	if name := strings.TrimSpace(row.RequestedCoachName); name != "" {
		return name
	}
	for _, id := range []*uuid.UUID{row.CoachID, row.RequestedCoachID} {
		if id == nil {
			continue
		}
		if c, err := s.q.GetCoachProfile(ctx, *id); err == nil && strings.TrimSpace(c.Name) != "" {
			return c.Name
		}
	}
	return "指名なし"
}

// sendDueReviewOperatorNotices は、申込から1時間たち支払いが完了している依頼を運営者へ知らせる。
// 未払いの申込は送らない。米国（USD）の依頼は注文の支払い完了で判定する。判定の間隔（30分ごと）は tick 側で絞る。
// 送信に失敗したら印を戻して次の判定で送り直す（本体 #1992）。戻り値は送れた数。
func (s *Server) sendDueReviewOperatorNotices(ctx context.Context) (int, error) {
	rows, err := s.q.ClaimDueReviewOperatorNotices(ctx)
	if err != nil {
		return 0, err
	}
	sent := 0
	for _, row := range rows {
		if err := s.notifyOperatorNotice(ctx,
			reviewNoticeMail(row, s.reviewNoticeCoachName(ctx, row), s.operatorAdminLink()),
			"review-operator-notice-"+row.ID.String(),
			"review_request_id", row.ID.String()); err != nil {
			if row.ClaimedAt != nil {
				releaseOperatorNotice("review_request", row.ID.String(),
					s.q.ReleaseReviewOperatorNotice(ctx, db.ReleaseReviewOperatorNoticeParams{ID: row.ID, ClaimedAt: *row.ClaimedAt}))
			}
			continue
		}
		sent++
	}
	return sent, nil
}

// disputeNoticeMail は、チャージバックの運営者通知。カード情報・個人情報は入れない。
// 証拠の提出期限が読めなければ、その旨を明記する。
func disputeNoticeMail(amount int, currency, reason string, dueBy, occurredAt time.Time, adminLink string) mail.Message {
	if currency == "" {
		currency = "JPY"
	}
	due := "不明（Stripe のダッシュボードで確かめてください）"
	if !dueBy.IsZero() {
		due = operatorNoticeTime(dueBy)
	}
	if strings.TrimSpace(reason) == "" {
		reason = "不明"
	}
	return mail.Message{
		Subject: disputeNoticeSubject,
		Text: strings.Join([]string{
			"支払いに異議が申し立てられました。Stripe のダッシュボードで期限までに対応してください。",
			"金額：" + formatBaseAmount(currency, int64(amount)),
			"理由：" + reason,
			"証拠の提出期限：" + due,
			"発生時刻：" + operatorNoticeTime(occurredAt),
			"管理画面：" + adminLink,
		}, "\n"),
	}
}

// notifyDisputeOperator は、チャージバックを運営者へメールでも知らせる。
// fraud_disputes の送信済みの印を claim できたときだけ送り、webhook 再送で二重に送らない。
// 印を付けられなかった場合（記録が無い・DBエラー）は、知らせを落とさないよう送る側に倒す。
// 送信に失敗したら印を戻し、tick の operator_dispute_notices 段が記録から5分後に送り直す（本体 #1992）。
func (s *Server) notifyDisputeOperator(ctx context.Context, disputeID string, amount int, currency, reason string, dueBy, occurredAt time.Time) {
	var claimedAt *time.Time
	if disputeID != "" {
		at, err := s.q.ClaimDisputeOperatorNotice(ctx, disputeID)
		switch {
		case err == nil:
			claimedAt = &at
		case errors.Is(err, pgx.ErrNoRows):
			// 既に送った異議（再送）。記録が無い場合もここに来るが、その場合は
			// recordFraudDispute が先に記録しているはずなので、再送とみなす。
			if _, gerr := s.q.GetFraudDispute(ctx, disputeID); gerr == nil {
				return
			}
		default:
			slog.Warn("dispute operator notice claim", "err", err)
		}
	}
	if err := s.notifyOperatorNotice(ctx,
		disputeNoticeMail(amount, currency, reason, dueBy, occurredAt, s.operatorAdminLink()),
		"dispute-operator-notice-"+disputeID,
		"dispute_id", disputeID); err != nil && claimedAt != nil {
		releaseOperatorNotice("dispute", disputeID,
			s.q.ReleaseDisputeOperatorNotice(ctx, db.ReleaseDisputeOperatorNoticeParams{DisputeID: disputeID, ClaimedAt: *claimedAt}))
	}
}

// sendDueDisputeOperatorNotices は、webhook 時に送れなかったチャージバックの通知を、
// 記録から5分たってから保存済みの金額・理由・期限で送り直す（72時間まで）。戻り値は送れた数。
func (s *Server) sendDueDisputeOperatorNotices(ctx context.Context) (int, error) {
	rows, err := s.q.ClaimDueDisputeOperatorNotices(ctx)
	if err != nil {
		return 0, err
	}
	sent := 0
	for _, row := range rows {
		var due time.Time
		if row.EvidenceDueBy != nil {
			due = *row.EvidenceDueBy
		}
		if err := s.notifyOperatorNotice(ctx,
			disputeNoticeMail(int(row.AmountMinor), row.Currency, row.Reason, due, row.CreatedAt, s.operatorAdminLink()),
			"dispute-operator-notice-"+row.DisputeID,
			"dispute_id", row.DisputeID); err != nil {
			releaseOperatorNotice("dispute", row.DisputeID,
				s.q.ReleaseDisputeOperatorNotice(ctx, db.ReleaseDisputeOperatorNoticeParams{DisputeID: row.DisputeID, ClaimedAt: row.ClaimedAt}))
			continue
		}
		sent++
	}
	return sent, nil
}

// reportTargetLabel は通報の対象を運営者向けの表記にする。対象の中身は載せない。
func reportTargetLabel(targetType string) string {
	switch targetType {
	case "post":
		return "投稿"
	case "comment":
		return "コメント"
	case "injury_note":
		return "ケガ記録"
	case "practice_rating":
		return "練習の評価"
	case "review_response":
		return "コーチの回答"
	case "coaching_message":
		return "パーソナル指導のやりとり"
	case "coaching_consultation":
		return "追加相談"
	default:
		return targetType
	}
}

// reportNotice は、通報の運営者通知。通報本文・当事者の個人情報・会話内容は入れない。
func reportNotice(targetType, reason string, byGuardian bool, createdAt time.Time) operatorInAppNotice {
	kind := "通報"
	if byGuardian {
		kind = "保護者からの通報"
	}
	return operatorInAppNotice{
		Title: reportNoticeSubject,
		Body: strings.Join([]string{
			"種類：" + kind,
			"対象：" + reportTargetLabel(targetType),
			"理由：" + reason,
			"受付時刻：" + operatorNoticeTime(createdAt),
		}, "\n"),
		URL: operatorAdminPath,
		Tag: "operator-report",
	}
}

// notifyReportOperator は、通報の保存成功後に管理者へ知らせる。応答を失敗させない。
// 量産対策として15分集約＋全体上限を通す（本体 #1963）。保護者からの通報と
// 未成年が絡む通報（urgent）は安全に関わるため集約せず即時送信する。
func (s *Server) notifyReportOperator(ctx context.Context, reportID uuid.UUID, targetType, reason string, byGuardian, urgent bool, createdAt time.Time) {
	s.notifyAggregatedOperatorNotice(ctx, operatorNoticeReport, urgent || byGuardian,
		reportNotice(targetType, reason, byGuardian, createdAt),
		"report-operator-notice-"+reportID.String(),
		"report_id", reportID.String())
}

// coachPayoutNotice は、受け取り口座登録完了の運営者通知。口座情報は入れない。
func coachPayoutNotice(name string, at time.Time) operatorInAppNotice {
	return operatorInAppNotice{
		Title: coachPayoutNoticeSubject,
		Body: strings.Join([]string{
			"コーチ名：" + name,
			"完了時刻：" + operatorNoticeTime(at),
		}, "\n"),
		URL: operatorAdminPath,
		Tag: "operator-coach-payout",
	}
}

// coachPayoutNoticeKey は、口座登録完了の運営者通知の冪等キー。受け取れなくなってから再び受け取れるようになったら
// 改めて知らせる設計なので、コーチごとではなく印を付けた時刻ごとに分ける（送信記録 mail_sends で7日止まらないように、本体 #1998）。
func coachPayoutNoticeKey(coachID uuid.UUID, claimedAt time.Time) string {
	return "coach-payout-operator-notice-" + coachID.String() + "-" + strconv.FormatInt(claimedAt.UnixMicro(), 10)
}

// notifyCoachPayoutReady は、受け取り可能になったコーチを管理者へアプリ内通知で知らせる。
// 送信済みの印を claim できたときだけ送るため、画面側の確認と account.updated の
// どちらが先に遷移を拾っても二重に送らない。既に受け取り可能な既存コーチは
// migration の backfill で印が付いているので送られない。
func (s *Server) notifyCoachPayoutReady(ctx context.Context, coachID uuid.UUID) {
	claimed, err := s.q.ClaimCoachPayoutOperatorNotice(ctx, coachID)
	if err != nil {
		// 印が既に付いている（送信済み）か、まだ受け取り可能でない場合は送らない。
		return
	}
	if err := s.notifyOperatorInApp(ctx,
		coachPayoutNotice(claimed.Name, s.now()),
		coachPayoutNoticeKey(coachID, claimed.ClaimedAt),
		"coach_id", coachID.String()); err != nil {
		// 送れなければ印を戻し、tick の operator_payout_account_notices 段が5分後に送り直す（本体 #1992）。
		releaseOperatorNotice("coach_payout", coachID.String(),
			s.q.ReleaseCoachPayoutOperatorNotice(ctx, db.ReleaseCoachPayoutOperatorNoticeParams{ProfileID: coachID, ClaimedAt: claimed.ClaimedAt}))
	}
}

// sendDueCoachPayoutOperatorNotices は、送れなかった口座登録完了の通知を、最後の更新から
// 5分たってから送り直す（72時間まで）。完了時刻は保存していないため、送り直しの時刻を載せる。
// 戻り値は送れた数。
func (s *Server) sendDueCoachPayoutOperatorNotices(ctx context.Context) (int, error) {
	rows, err := s.q.ClaimDueCoachPayoutOperatorNotices(ctx)
	if err != nil {
		return 0, err
	}
	sent := 0
	for _, row := range rows {
		if err := s.notifyOperatorInApp(ctx,
			coachPayoutNotice(row.Name, row.UpdatedAt),
			coachPayoutNoticeKey(row.ProfileID, row.ClaimedAt),
			"coach_id", row.ProfileID.String()); err != nil {
			releaseOperatorNotice("coach_payout", row.ProfileID.String(),
				s.q.ReleaseCoachPayoutOperatorNotice(ctx, db.ReleaseCoachPayoutOperatorNoticeParams{ProfileID: row.ProfileID, ClaimedAt: row.ClaimedAt}))
			continue
		}
		sent++
	}
	return sent, nil
}

// abandonOperatorNoticeRetries は、記録から72時間たっても送れていない通知の再送を打ち切り、
// 1件ごとに ERROR の定数ログを1回出す（印を付けるので二度目は出ない）。戻り値は打ち切った数。
func (s *Server) abandonOperatorNoticeRetries(ctx context.Context) (int, error) {
	rows, err := s.q.AbandonOperatorNoticeRetries(ctx)
	if err != nil {
		return 0, err
	}
	for _, row := range rows {
		slog.Error(operatorNoticeRetryAbandoned, "kind", row.Kind, "ref", row.Ref)
	}
	return len(rows), nil
}
