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
)

// コーチ応募・問い合わせの運営者メール通知（#624、運営者決定 2026-11-13）。
// 宛先は設定値 OPERATOR_NOTICE_EMAIL（config.OperatorNoticeEmail）で、コードに固定しない（本体 #2180）。
// 各メールの組み立てでは宛先を入れず、送る直前（notifyOperatorNotice・operatorNoticeRecipient）で設定値を入れる。
// 問い合わせ本文・応募の実績文はメールに入れない。未ログインの /contact の mailto は対象外。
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

func coachApplicationNoticeMail(name, tier string, events []string, desiredPriceLines []string, appliedAt time.Time, adminLink string) mail.Message {
	lines := []string{
		"コーチの応募がありました。",
		"応募者名：" + name,
		"枠：" + tier,
		"担当種目：" + strings.Join(events, "、"),
	}
	lines = append(lines, desiredPriceLines...)
	lines = append(lines,
		"応募時刻："+operatorNoticeTime(appliedAt),
		"管理画面："+adminLink)
	return mail.Message{
		Subject: coachApplicationNoticeSubject,
		Text:    strings.Join(lines, "\n"),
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

func inquiryNoticeMail(source, category, subject, userID string, contactEmail *string, receivedAt time.Time, adminLink string) mail.Message {
	lines := []string{
		"お問い合わせがありました。",
		"送信元：" + source,
		"種類：" + category,
		"件名：" + subject,
		"ユーザーID：" + userID,
	}
	if contactEmail != nil && strings.TrimSpace(*contactEmail) != "" {
		lines = append(lines, "連絡先メール："+strings.TrimSpace(*contactEmail))
	}
	lines = append(lines, "受付時刻："+operatorNoticeTime(receivedAt), "管理画面："+adminLink)
	return mail.Message{
		Subject: inquiryNoticeSubject,
		Text:    strings.Join(lines, "\n"),
	}
}

// operatorNoticeMailFailed・operatorNoticeRetryAbandoned は、運営者通知の欠落を
// ログベースのアラートで拾うための定数メッセージ（本体 #1992、docs/cloud-run-deploy.md）。
// 文言を変えるとアラートが外れるので変えない。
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

// notifyCoachApplication はコーチ応募の保存成功後に運営者へ1通送る。応答を失敗させない。
// 希望価格（source='coach_apply' の価格申請）は別メールにせず、このメールに載せる。
func (s *Server) notifyCoachApplication(ctx context.Context, profileID, name, tier string, events []string, desiredPriceLines []string, appliedAt time.Time) {
	s.notifyOperatorNotice(ctx,
		coachApplicationNoticeMail(name, tier, events, desiredPriceLines, appliedAt, s.operatorAdminLink()),
		coachApplicationNoticeKey(profileID, appliedAt),
		"profile_id", profileID)
}

// coachProfileUpdateNoticeMail は、承認済みコーチの自己編集の変更通知。
// 変更した項目の名前だけを載せ、変更前後の内容（実績文など）はメールに入れない。
func coachProfileUpdateNoticeMail(name string, fields []string, updatedAt time.Time, adminLink string) mail.Message {
	return mail.Message{
		Subject: coachProfileUpdateNoticeSubject,
		Text: strings.Join([]string{
			"コーチがプロフィールを変更しました。",
			"コーチ名：" + name,
			"変更した項目：" + strings.Join(fields, "、"),
			"変更時刻：" + operatorNoticeTime(updatedAt),
			"管理画面：" + adminLink,
		}, "\n"),
	}
}

// coachProfileUpdateNoticeKey の冪等キーはプロフィールID＋更新後の updated_at。
func coachProfileUpdateNoticeKey(profileID string, updatedAt time.Time) string {
	return "coach-profile-update-notice-" + profileID + "-" + updatedAt.UTC().Format(time.RFC3339Nano)
}

// notifyCoachProfileUpdate は自己編集の保存成功後、実際に変わった項目があるときだけ運営者へ1通送る。応答を失敗させない。
func (s *Server) notifyCoachProfileUpdate(ctx context.Context, profileID, name string, fields []string, updatedAt time.Time) {
	s.notifyOperatorNotice(ctx,
		coachProfileUpdateNoticeMail(name, fields, updatedAt, s.operatorAdminLink()),
		coachProfileUpdateNoticeKey(profileID, updatedAt),
		"profile_id", profileID)
}

// notifyInquiry は問い合わせの保存成功後に運営者へ知らせる。応答を失敗させない。
// 量産対策として15分集約＋全体上限を通す（本体 #1963）。脆弱性報告
// （category=disclosure）は集約せず即時送信する。
func (s *Server) notifyInquiry(ctx context.Context, inquiryID, source, category, subject, userID string, contactEmail *string, receivedAt time.Time) {
	s.notifyAggregatedOperatorNotice(ctx, operatorNoticeInquiry, category == "disclosure",
		inquiryNoticeMail(source, category, subject, userID, contactEmail, receivedAt, s.operatorAdminLink()),
		inquiryNoticeKey(inquiryID),
		"inquiry_id", inquiryID)
}

// coachPriceNoticeMail は、コーチ画面からの価格申請の運営者通知。
// 申請から10分たち、まだ承認待ちのものだけが tick の claim で渡ってくる。
func coachPriceNoticeMail(row db.ClaimDueCoachPriceOperatorNoticesRow, adminLink string) mail.Message {
	amount := "¥" + formatYenNumber(row.PriceYen)
	if row.BaseCurrency != nil && row.BaseAmountMinor != nil && *row.BaseCurrency != "JPY" {
		amount = formatBaseAmount(*row.BaseCurrency, *row.BaseAmountMinor) +
			"（円換算（申請時）¥" + formatYenNumber(row.PriceYen) + "）"
	}
	return mail.Message{
		Subject: coachPriceNoticeSubject,
		Text: strings.Join([]string{
			"コーチから価格申請がありました。",
			"コーチ名：" + row.CoachName,
			"プラン：" + coachPlanLabel(row.Plan),
			"申請額：" + amount,
			"申請時刻：" + operatorNoticeTime(row.UpdatedAt),
			"管理画面：" + adminLink,
		}, "\n"),
	}
}

// sendDueCoachPriceOperatorNotices は、申請から10分たった価格申請を運営者へ知らせる。
// claim で送信済みの印を先に付け、送信に失敗したら印を戻して次の tick で送り直す（本体 #1992）。
// 戻り値は送れた数。
func (s *Server) sendDueCoachPriceOperatorNotices(ctx context.Context) (int, error) {
	rows, err := s.q.ClaimDueCoachPriceOperatorNotices(ctx)
	if err != nil {
		return 0, err
	}
	sent := 0
	for _, row := range rows {
		if err := s.notifyOperatorNotice(ctx,
			coachPriceNoticeMail(row, s.operatorAdminLink()+"/coaching/prices"),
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
func reviewNoticeMail(row db.ClaimDueReviewOperatorNoticesRow, coachName, adminLink string) mail.Message {
	amount := "¥" + formatYenNumber(row.BasePriceYen-row.CouponDiscountYen)
	if row.CouponDiscountYen > 0 {
		amount += "（価格 ¥" + formatYenNumber(row.BasePriceYen) +
			"、クーポン割引 -¥" + formatYenNumber(row.CouponDiscountYen) + "）"
	}
	return mail.Message{
		Subject: reviewNoticeSubject,
		Text: strings.Join([]string{
			"支払いが完了しました。",
			"プラン：" + coachPlanLabel(row.Plan),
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
// 未払いの申込は送らない。判定の間隔（30分ごと）は tick 側で絞る。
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

// reportNoticeMail は、通報の運営者通知。通報本文・当事者の個人情報・会話内容は入れない。
func reportNoticeMail(targetType, reason string, byGuardian bool, createdAt time.Time, adminLink string) mail.Message {
	kind := "通報"
	if byGuardian {
		kind = "保護者からの通報"
	}
	return mail.Message{
		Subject: reportNoticeSubject,
		Text: strings.Join([]string{
			"通報がありました。管理画面で確認してください。",
			"種類：" + kind,
			"対象：" + reportTargetLabel(targetType),
			"理由：" + reason,
			"受付時刻：" + operatorNoticeTime(createdAt),
			"管理画面：" + adminLink,
		}, "\n"),
	}
}

// notifyReportOperator は、通報の保存成功後に運営者へ知らせる。応答を失敗させない。
// 量産対策として15分集約＋全体上限を通す（本体 #1963）。保護者からの通報と
// 未成年が絡む通報（urgent）は安全に関わるため集約せず即時送信する。
func (s *Server) notifyReportOperator(ctx context.Context, reportID uuid.UUID, targetType, reason string, byGuardian, urgent bool, createdAt time.Time) {
	s.notifyAggregatedOperatorNotice(ctx, operatorNoticeReport, urgent || byGuardian,
		reportNoticeMail(targetType, reason, byGuardian, createdAt, s.operatorAdminLink()),
		"report-operator-notice-"+reportID.String(),
		"report_id", reportID.String())
}

// coachPayoutNoticeMail は、受け取り口座登録完了の運営者通知。口座情報は入れない。
func coachPayoutNoticeMail(name string, at time.Time, adminLink string) mail.Message {
	return mail.Message{
		Subject: coachPayoutNoticeSubject,
		Text: strings.Join([]string{
			"コーチの受け取り口座登録が完了しました。",
			"コーチ名：" + name,
			"完了時刻：" + operatorNoticeTime(at),
			"管理画面：" + adminLink,
		}, "\n"),
	}
}

// coachPayoutNoticeKey は、口座登録完了の運営者通知の冪等キー。受け取れなくなってから再び受け取れるようになったら
// 改めて知らせる設計なので、コーチごとではなく印を付けた時刻ごとに分ける（送信記録 mail_sends で7日止まらないように、本体 #1998）。
func coachPayoutNoticeKey(coachID uuid.UUID, claimedAt time.Time) string {
	return "coach-payout-operator-notice-" + coachID.String() + "-" + strconv.FormatInt(claimedAt.UnixMicro(), 10)
}

// notifyCoachPayoutReady は、受け取り可能になったコーチを運営者へ知らせる。
// 送信済みの印を claim できたときだけ送るため、画面側の確認と account.updated の
// どちらが先に遷移を拾っても二重に送らない。既に受け取り可能な既存コーチは
// migration の backfill で印が付いているので送られない。
func (s *Server) notifyCoachPayoutReady(ctx context.Context, coachID uuid.UUID) {
	claimed, err := s.q.ClaimCoachPayoutOperatorNotice(ctx, coachID)
	if err != nil {
		// 印が既に付いている（送信済み）か、まだ受け取り可能でない場合は送らない。
		return
	}
	if err := s.notifyOperatorNotice(ctx,
		coachPayoutNoticeMail(claimed.Name, s.now(), s.operatorAdminLink()),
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
		if err := s.notifyOperatorNotice(ctx,
			coachPayoutNoticeMail(row.Name, row.UpdatedAt, s.operatorAdminLink()),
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
