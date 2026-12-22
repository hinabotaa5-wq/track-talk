package httpx

import (
	"context"
	"log/slog"
	"math"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/jst"
	"github.com/hinata/track-talk/apps/api/internal/mail"
)

// 保護者同意（フル版）の仕組み。保護者は、本人が入力した保護者のメールに届いた同意用のリンクからだけ同意できる
// （本人のアカウントでは同意を完結させない）。保護者のページは、パーソナル指導など保護者が契約する指導の入口として使い続ける。
//
// 18歳未満が自分で払う動画添削・追加相談は、この同意とその月の上限では止めず（未成年の当月累計上限は minor_purchase.go で別に判定する）、購入のたびの宣言で確かめる（minor_purchase.go）。
// それに合わせて、動画添削・追加相談の購入の通知と、上限で止めたときの上限変更のお願いのメールは新しく作らない。
// 前の仕組みで予約済みの購入の通知だけは、tick が送り直す（retryGuardianNotices）。同意・証跡・通知の記録は消さず、保管期間の管理下に残す。

// guardianTermsVersion は、保護者が同意した文面の版。同意ページや規約の文面を変えたら上げる。
// プラン改名（サポートプラン→継続プラン）で版を上げた。
const guardianTermsVersion = "guardian-consent-2026-11-16-ongoing-plan-scope"

// minorRecordRetentionAge は、退会した本人の保護者同意の証跡と購入の記録、購入のたびの宣言を残す年齢。
// 本人がこの年齢になる月の終わりまで残す。未成年者取消しの取消権は成年（18歳）になってから5年で消える（民法126条）ため、それに合わせる。
const minorRecordRetentionAge = 23

// guardianRecordRetentionYears は、生まれた年月を書き写す前（マイグレーション134より前）に退会した本人の記録を残す年数（最後の取引から）。
const guardianRecordRetentionYears = 5

// guardianManageLinkLife は、上限の変更・撤回のためのリンクが使える期間。メールを送るたびに新しく作り、
// 前に出したリンクは失効させる（使えるのは最新の1本だけ。穴調査 1-1）。
const guardianManageLinkLife = 30 * 24 * time.Hour

// guardianAccess は、保護者のリンクで分かること。manage は、同意用ではなく上限の変更・撤回のためのリンクで開いたとき。
type guardianAccess struct {
	hash    string
	consent db.GuardianConsent
	manage  bool
}

// newGuardianManageLink は、上限の変更・撤回のためのリンクを作って URL を返す。
func (s *Server) newGuardianManageLink(ctx context.Context, q *db.Queries, minorID uuid.UUID) (string, error) {
	token, hash, err := newGuardianToken()
	if err != nil {
		return "", err
	}
	// リンクは保護者のページの全操作（契約・メッセージ・お支払い・上限・撤回）に使えるので、増やさない。
	if err := q.DeleteGuardianManageLinks(ctx, minorID); err != nil {
		return "", err
	}
	if err := q.CreateGuardianManageLink(ctx, db.CreateGuardianManageLinkParams{
		TokenHash: hash, MinorID: minorID, ExpiresAt: time.Now().Add(guardianManageLinkLife),
	}); err != nil {
		return "", err
	}
	return s.cfg.WebBaseURL + "/guardian/" + token, nil
}

// recordGuardianEvent は、同意の証跡を1行足す。残せなくても操作そのものは止めず、記録だけする。
func recordGuardianEvent(ctx context.Context, q *db.Queries, ev db.InsertGuardianConsentEventParams) {
	if err := q.InsertGuardianConsentEvent(ctx, ev); err != nil {
		slog.Error("guardian consent event", "event", ev.Event, "err", err)
	}
}

func optionalText(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}

// sendGuardianNotice は、予約した購入の通知を送り、結果を記録する。送れなかったものは tick が送り直す。
func (s *Server) sendGuardianNotice(ctx context.Context, n db.GuardianNotice) bool {
	ctx = context.WithoutCancel(ctx)
	if !s.mail.Configured() {
		return false
	}
	link, err := s.newGuardianManageLink(ctx, s.q, n.MinorID)
	if err != nil {
		slog.Error("guardian manage link", "err", err)
		return false
	}
	consent, err := s.q.GetGuardianConsentByMinor(ctx, n.MinorID)
	if err != nil {
		slog.Error("guardian purchase consent", "err", err)
		return false
	}
	used, err := s.q.SumMinorSelfPaidSpend(ctx, db.SumMinorSelfPaidSpendParams{MinorID: n.MinorID})
	if err != nil {
		slog.Error("guardian purchase month spend", "err", err)
		return false
	}
	m := guardianPurchaseMail(n, used, consent.SelfPayLimitYen, link, s.recipientLocale(ctx, n.MinorID))
	if err := s.sendMailOnce(ctx, m, "guardian-purchase-"+n.ID.String()); err != nil {
		slog.Warn("guardian purchase mail", "notice", n.ID, "err", err)
		if err := s.q.MarkGuardianNotice(ctx, db.MarkGuardianNoticeParams{ID: n.ID, Status: "failed", LastError: optionalText(err.Error())}); err != nil {
			slog.Error("mark guardian notice", "err", err)
		}
		return false
	}
	if err := s.q.MarkGuardianNotice(ctx, db.MarkGuardianNoticeParams{ID: n.ID, Status: "sent"}); err != nil {
		slog.Error("mark guardian notice", "err", err)
	}
	return true
}

// retryGuardianNotices は tick から呼ぶ。送れていない購入の通知を送り直す。
func (s *Server) retryGuardianNotices(ctx context.Context) (int, error) {
	if !s.mail.Configured() {
		return 0, nil
	}
	rows, err := s.q.ListGuardianNoticesToSend(ctx)
	if err != nil {
		return 0, err
	}
	sent := 0
	for _, n := range rows {
		if s.sendGuardianNotice(ctx, n) {
			sent++
		}
	}
	return sent, nil
}

// sendGuardianConsentedMail は、同意を受け付けたことと、保護者のページのリンク（同意用とは別に作る）を保護者に送る。
func (s *Server) sendGuardianConsentedMail(ctx context.Context, consent db.GuardianConsent) {
	ctx = context.WithoutCancel(ctx)
	if consent.GuardianEmail == nil || !s.mail.Configured() {
		return
	}
	link, err := s.newGuardianManageLink(ctx, s.q, consent.MinorID)
	if err != nil {
		slog.Error("guardian manage link", "err", err)
		return
	}
	id := uuid.New()
	status, lastErr := "sent", (*string)(nil)
	if err := s.sendMailOnce(ctx, guardianConsentedMail(*consent.GuardianEmail, consent, link, s.recipientLocale(ctx, consent.MinorID)), "guardian-consented-"+id.String()); err != nil {
		slog.Warn("guardian consented mail", "err", err)
		status, lastErr = "failed", optionalText(err.Error())
	}
	if _, err := s.q.CreateGuardianNotice(ctx, db.CreateGuardianNoticeParams{
		ID: id, MinorID: consent.MinorID, Kind: "consented", GuardianEmail: *consent.GuardianEmail, Status: status,
	}); err != nil {
		slog.Error("guardian notice", "kind", "consented", "err", err)
	} else if lastErr != nil {
		_ = s.q.MarkGuardianNotice(ctx, db.MarkGuardianNoticeParams{ID: id, Status: "failed", LastError: lastErr})
	}
}

func guardianItemText(refType string) string {
	if refType == "consultation" {
		return "追加相談"
	}
	return "スタンダード"
}

// guardianCoachText は、メールの「担当コーチ」。コーチを選ばずに頼んだ添削は、支払いのあとに担当が決まる。
func guardianCoachText(name string) string {
	if name == "" {
		return "これから決まります"
	}
	return name
}

func guardianMailTime(t time.Time) string {
	return t.In(jst.Zone).Format("2006年1月2日 15:04")
}

// guardianMailTimeEn は英語メールの日時（JST 明記）。
func guardianMailTimeEn(t time.Time) string {
	return t.In(jst.Zone).Format("2006-01-02 15:04 JST")
}

// 同意のお願いと同意の受付のメールは、保護者のページ（guardian-consent-2026-11-16-ongoing-plan-scope）に合わせて、
// サポートプランの同意として書く。月の上限・購入の通知・PayPay には触れない（サポートプランの支払いはクレジットカードのみ）。
// 購入の通知（guardianPurchaseMail）は、前の仕組みで予約済みの分を送り直すときだけ使うので、前の版の確定文面のまま。

const guardianMailGreeting = "TrackTalkをご利用いただきありがとうございます。\n"

const guardianMailSignature = "\nTrackTalk 運営者\n"

// guardianConsentedMail は、同意を受け付けたことの確認。link は保護者のページ（プランごとの同意・お支払いと、同意の取り消し）。
// locale は未成年本人の表示言語。
func guardianConsentedMail(to string, c db.GuardianConsent, link, locale string) mail.Message {
	if locale == "en" {
		when := ""
		if c.ConsentedAt != nil {
			when = guardianMailTimeEn(*c.ConsentedAt)
		}
		return mail.Message{
			To:      to,
			Subject: "Your guardian consent has been received",
			Text: "Thank you for using TrackTalk.\n" +
				"We have received your consent for your child's account to use a support plan (one month of ongoing support).\n\n" +
				"- Consented at: " + when + "\n\n" +
				"When a coach accepts your child's application, it will appear under \"Personal coaching\" on the page at the link below. Please review each plan and give your consent and payment. Plans with a fee are paid by credit card.\n" +
				"You can also withdraw your consent from the link below.\n\n" +
				"Consent and payment for plans, and withdrawing consent: " + link + "\n" +
				"(The link is valid for 30 days from when it was issued. If it has expired, ask your child to log in to TrackTalk and email you a new link from the \"Support plan setup\" page (/me/coaching). You can withdraw your consent from the new link as well.)\n" +
				"\nTrackTalk",
		}
	}
	when := ""
	if c.ConsentedAt != nil {
		when = guardianMailTime(*c.ConsentedAt)
	}
	return mail.Message{
		To:      to,
		Subject: "保護者同意を受け付けました",
		Text: guardianMailGreeting +
			"お子さまのアカウントの継続プラン（1ヶ月の継続サポート）利用について、保護者の方の同意を受け付けました。\n\n" +
			"・同意日時：" + when + "\n\n" +
			"コーチがお子さまのお申し込みを引き受けると、下記のリンクのページの「パーソナル指導」に表示されます。プランごとに内容を確認して、同意とお支払いをしてください。お支払いがあるプランは、クレジットカードでお支払いいただきます。\n" +
			"同意の取り消しも、下記のリンクから行えます。\n\n" +
			"プランへの同意・お支払い、同意の取り消しはこちら：" + link + "\n" +
			"（リンクの有効期限は発行から30日です。期限が過ぎた場合は、お子さまにTrackTalkへログインしてもらい、「継続プランの準備」ページ（/me/coaching）から新しいリンクをメールで送ってもらってください。同意の取り消しも、新しいリンクから行えます。）\n" +
			guardianMailSignature,
	}
}

// guardianManageLinkMail は、同意済みの保護者に管理用リンクを送り直すメール。
// 同意のお願い（guardianLinkMail）と違い、同意し直しは求めない。link は発行から30日有効で、
// 送り直すと前のリンクは使えなくなる（newGuardianManageLink が古いリンクを消す）。
// locale は未成年本人の表示言語。
func guardianManageLinkMail(to, link, locale string) mail.Message {
	if locale == "en" {
		return mail.Message{
			To:      to,
			Subject: "Your guardian page link has been resent",
			Text: "Thank you for using TrackTalk.\n" +
				"We have resent the link to the guardian page for your child's account, where you can review each support plan (one month of ongoing support), give your consent and payment, and withdraw your consent. Plans with a fee are paid by credit card.\n\n" +
				"Consent and payment for plans, and withdrawing consent: " + link + "\n" +
				"(The link is valid for 30 days from when it was issued, and resending disables the previous link. If it has expired, ask your child to log in to TrackTalk and email you a new link from the \"Support plan setup\" page (/me/coaching).)\n\n" +
				"If you do not recognize this request, please discard this email.\n" +
				"\nTrackTalk",
		}
	}
	return mail.Message{
		To:      to,
		Subject: "保護者のページのリンクを送り直しました",
		Text: guardianMailGreeting +
			"お子さまのアカウントについて、継続プラン（1ヶ月の継続サポート）のプランごとに内容を確認して同意とお支払いをしたり、同意を取り消したりできる保護者のページのリンクを送り直しました。お支払いがあるプランは、クレジットカードでお支払いいただきます。\n\n" +
			"プランへの同意・お支払い、同意の取り消しはこちら：" + link + "\n" +
			"（リンクの有効期限は発行から30日です。送り直すと、前に送ったリンクは使えなくなります。期限が過ぎた場合は、お子さまにTrackTalkへログインしてもらい、「継続プランの準備」ページ（/me/coaching）から新しいリンクをメールで送ってもらってください。）\n\n" +
			"心当たりがない場合は、このメールを破棄してください。\n" +
			guardianMailSignature,
	}
}

// guardianPurchaseMail は、お子さまの購入の通知。used は今月の利用合計（この購入を含む）。
// locale は未成年本人の表示言語。金額は円建てのまま ¥ 表記にする。
func guardianPurchaseMail(n db.GuardianNotice, used int64, limit int32, link, locale string) mail.Message {
	what := guardianItemText("")
	if n.RefType != nil {
		what = guardianItemText(*n.RefType)
	}
	amount := int32(0)
	if n.AmountYen != nil {
		amount = *n.AmountYen
	}
	coach := ""
	if n.CoachName != nil {
		coach = *n.CoachName
	}
	at := n.CreatedAt
	if n.PurchasedAt != nil {
		at = *n.PurchasedAt
	}
	if locale == "en" {
		whatEn := "Standard"
		if n.RefType != nil && *n.RefType == "consultation" {
			whatEn = "Additional consultation"
		}
		coachEn := coach
		if coachEn == "" {
			coachEn = "to be decided"
		}
		return mail.Message{
			To:      n.GuardianEmail,
			Subject: "Your child's purchase (¥" + formatYenNumber(amount) + ")",
			Text: "Thank you for using TrackTalk.\n" +
				"Your child's account purchased a paid service.\n\n" +
				"- Item: " + whatEn + " (coach: " + coachEn + ")\n" +
				"- Amount: ¥" + formatYenNumber(amount) + "\n" +
				"- Date and time: " + guardianMailTimeEn(at) + "\n" +
				"- Total this month: ¥" + formatYen64(used) + " (monthly limit: ¥" + formatYenNumber(limit) + ")\n\n" +
				"You can change the limit or withdraw your consent from the link below.\n" +
				link + "\n" +
				"(The link is valid for 30 days from when it was issued. If it has expired, ask your child to log in to TrackTalk and email you a new link from the \"Support plan setup\" page (/me/coaching).)\n\n" +
				"If you do not recognize this purchase, please contact us by replying to this email.\n" +
				"\nTrackTalk",
		}
	}
	return mail.Message{
		To:      n.GuardianEmail,
		Subject: "お子さまの購入のお知らせ（" + formatYenNumber(amount) + "円）",
		Text: guardianMailGreeting +
			"お子さまのアカウントが有料サービスを購入しました。\n\n" +
			"・内容：" + what + "（担当コーチ：" + guardianCoachText(coach) + "）\n" +
			"・金額：" + formatYenNumber(amount) + "円\n" +
			"・日時：" + guardianMailTime(at) + "\n" +
			"・今月の利用合計：" + formatYen64(used) + "円（月の上限：" + formatYenNumber(limit) + "円）\n\n" +
			"上限の変更、または同意の取り消しは、下記のリンクから行えます。\n" +
			link + "\n" +
			"（リンクの有効期限は発行から30日です。期限が過ぎた場合は、お子さまにTrackTalkへログインしてもらい、「継続プランの準備」ページ（/me/coaching）から新しいリンクをメールで送ってもらってください。）\n\n" +
			"購入に心当たりがない場合は、このメールへの返信で運営者までご連絡ください。\n" +
			guardianMailSignature,
	}
}

func formatYen64(v int64) string {
	return formatYenNumber(int32(min(v, int64(math.MaxInt32))))
}
