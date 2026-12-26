package httpx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/jst"
	"github.com/hinata/track-talk/apps/api/internal/logval"
	"github.com/hinata/track-talk/apps/api/internal/push"
	"github.com/hinata/track-talk/apps/api/internal/stripe"
	"github.com/jackc/pgx/v5"
)

// パーソナル指導の支払い（Stripe Checkout）。TrackTalk が売り手として受け取る。
// Stripe の鍵が設定されているときだけ使い、設定されていなければ支払いなしのデモ版として動く。
// コーチが承諾したら72時間以内に払うと、その時から期間が始まる。18歳未満は保護者が同意して払う。
// 始まってから72時間コーチが1通も書かなければ全額を自動で返金する。運営は全額か残りの日数分を返金できる。

// Stripe の支払い画面は、作ってから30分〜24時間で閉じられる。
const (
	checkoutMinLife = 31 * time.Minute
	checkoutMaxLife = 24 * time.Hour
)

// reviewPaymentMethods は、動画添削とその追加質問（運営者が受け付ける都度払い）で今使える支払い方法。
// 当面はカード（Apple Pay・Google Pay を含む）のみ。コンビニ払い・銀行振込は出さない。
// PayPay を使えるようにするときは、Stripe のダッシュボードで有効にしてから、ここに "paypay" を足し、
// Web の availableReviewPayMethods（apps/web/lib/review.ts）・購入画面の案内・特商法の支払方法も合わせて直す。
// サポートプラン（契約・その追加相談）はこの定義を使わず、常にカードのみ。
var reviewPaymentMethods = []string{"card"}

// errStripe は、Stripe とのやりとりがうまくいかなかったこと（つながらない、断られた）。
var errStripe = errors.New("stripe request failed")

// errWebhookPermanent は、Stripe が再送しても直らない webhook 失敗
// （金額・通貨不一致、行欠落・不一致）。運営対応が要るため、
// 一過性失敗と区別できる定数メッセージでログに残して検知する。
var errWebhookPermanent = errors.New("stripe webhook permanent failure")

// stripeWebhookPermanentLog は、恒久失敗の ERROR ログの定数メッセージ。
// ログベースアラートのクエリ（docs/stripe-webhook-alert.md）と対で、
// 変えるときはアラートも同時に直す。
const stripeWebhookPermanentLog = "stripe webhook permanent failure"

func paymentJSON(p db.CoachingPayment) map[string]any {
	return map[string]any{
		"status":       p.Status,
		"amount_yen":   p.AmountYen,
		"refunded_yen": p.RefundedYen,
		"paid_at":      p.PaidAt,
		"refunded_at":  p.RefundedAt,
	}
}

// attachPayment は、契約の JSON に支払いを足す。支払いがなければ null。
func (s *Server) attachPayment(ctx context.Context, c map[string]any, id uuid.UUID) error {
	c["payment"] = nil
	p, err := s.q.GetLatestCoachingPayment(ctx, &id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	c["payment"] = paymentJSON(p)
	return nil
}

// checkoutURL は、支払い画面の URL を返す。まだ使える画面があればそれを、なければ新しく作る。
func (s *Server) checkoutURL(ctx context.Context, ct db.CoachingContract, payer, successURL, cancelURL string) (string, error) {
	// ops の新規販売停止中は、契約の支払い画面の作成・開き直しも止める
	// (本体 #1960)。成人・保護者・保護者同意時の作成は全てここを通る。
	if err := s.requireSalesOpen(ctx, s.q); err != nil {
		return "", err
	}
	// 購入資格は契約の申込者で判定する。保護者が払う場合も同じ（US配線 A02）。
	if err := s.requirePurchaseEligible(ctx, ct.RequesterID); err != nil {
		return "", err
	}
	if !ct.Minor {
		return s.checkoutURLWith(ctx, s.q, ct, payer, successURL, cancelURL)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	q := s.q.WithTx(tx)
	if err := q.LockReviewRequester(ctx, ct.RequesterID); err != nil {
		return "", err
	}
	msg, err := s.coachingMonthlyBlock(ctx, q, ct.RequesterID, uuid.Nil, ct.ID, ct.PriceYen)
	if err != nil {
		return "", err
	}
	if msg != "" {
		return "", &ticketRuleError{"monthly_limit", msg}
	}
	url, err := s.checkoutURLWith(ctx, q, ct, payer, successURL, cancelURL)
	if err != nil {
		return "", err
	}
	return url, tx.Commit(ctx)
}

func (s *Server) checkoutURLWith(ctx context.Context, q *db.Queries, ct db.CoachingContract, payer, successURL, cancelURL string) (string, error) {
	// 払われたのに始まらず、まだ返金できていない支払いがあれば、返金し終えるまで支払い画面を出さない。
	// 返金待ちの支払いと新しい支払いが並ばないようにする（返金は tick が拾い直す）。
	unrefunded, err := q.HasUnrefundedCoachingPayment(ctx, &ct.ID)
	if err != nil {
		return "", err
	}
	if unrefunded {
		return "", &ticketRuleError{"refund_pending", "前のお支払いを返金しています。返金が済んでから、もう一度お支払いください"}
	}
	p, err := q.GetReusableCoachingPayment(ctx, db.GetReusableCoachingPaymentParams{ContractID: &ct.ID, Payer: payer})
	if err == nil {
		return p.CheckoutUrl, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	now := time.Now()
	if ct.CompetitionDate != nil && ct.CompetitionDate.Add(24*time.Hour-9*time.Hour).Before(now.Add(checkoutMinLife)) {
		return "", &ticketRuleError{"support_closed", "大会までの支払い期限を過ぎました"}
	}
	expires := now.Add(checkoutMaxLife)
	if ct.CompetitionDate != nil {
		end := ct.CompetitionDate.Add(24*time.Hour - 9*time.Hour)
		if end.Before(expires) {
			expires = end
		}
	}

	if ct.StartBy != nil && ct.StartBy.Before(expires) {
		expires = *ct.StartBy
	}
	if expires.Before(now.Add(checkoutMinLife)) {
		expires = now.Add(checkoutMinLife)
	}
	id := uuid.New()
	// q は未成年契約ではロックを持つトランザクションのクエリ。プールから
	// 別の接続を取ると、接続が尽きたときに全員が止まるので q で読む。
	locale := recipientLocaleQ(ctx, q, ct.RequesterID)
	productName := fmt.Sprintf("パーソナル指導「%s」（%d日）", ct.PlanTitle, ct.DurationDays)
	if locale == "en" {
		productName = fmt.Sprintf("Personal coaching \"%s\" (%d days)", ct.PlanTitle, ct.DurationDays)
	}
	sess, err := s.stripe.CreateCheckoutSession(ctx, stripe.CheckoutParams{
		Name:               productName,
		Locale:             locale,
		AmountYen:          int(ct.PriceYen),
		SuccessURL:         successURL,
		CancelURL:          cancelURL,
		Reference:          id.String(),
		Metadata:           withCoachMetadata(map[string]string{"contract_id": ct.ID.String(), "payment_id": id.String()}, &ct.CoachID, int64(ct.PriceYen)),
		ExpiresAt:          expires,
		PaymentMethodTypes: []string{"card"},
		// 同じ支払いの行で送り直しても、支払い画面は1つだけ。
		IdempotencyKey: "checkout-" + id.String(),
	})
	if err != nil {
		return "", fmt.Errorf("%w: %w", errStripe, err)
	}
	if sess.ExpiresAt > 0 {
		expires = time.Unix(sess.ExpiresAt, 0)
	}
	if _, err := q.CreateCoachingPayment(ctx, db.CreateCoachingPaymentParams{
		ID: id, ContractID: &ct.ID, Payer: payer, AmountYen: ct.PriceYen,
		CheckoutSessionID: sess.ID, CheckoutUrl: sess.URL, SessionExpiresAt: expires,
	}); err != nil {
		return "", err
	}
	return sess.URL, nil
}

// writeCheckoutError は、支払い画面を作れなかったときの返事。
func writeCheckoutError(w http.ResponseWriter, err error) {
	var block *stateSaleBlock
	if errors.As(err, &block) {
		block.write(w)
		return
	}
	if writeTicketRuleError(w, err) {
		return
	}
	if errors.Is(err, errConsultationReviewHeld) {
		Error(w, http.StatusConflict, "conflict", heldConsultationReason)
		return
	}
	if errors.Is(err, errReviewCoachNotAccepting) {
		Error(w, http.StatusConflict, "coach_not_accepting", "このコーチは現在お申し込みを受け付けていません。別のコーチを選んでください")
		return
	}
	if errors.Is(err, errStripe) {
		slog.Warn("stripe checkout", "err", err)
		Error(w, http.StatusBadGateway, "payment_unavailable", "支払い画面を開けませんでした。少したってからもう一度お試しください")
		return
	}
	MapDBError(w, err)
}

// checkoutOpen は、支払いを待っている契約か。
func checkoutOpen(w http.ResponseWriter, ct db.CoachingContract) bool {
	if !ct.PaymentRequired {
		Error(w, http.StatusConflict, "conflict", "この申し込みにはお支払いがありません")
		return false
	}
	if ct.Status != "accepted" || ct.StartBy == nil || !ct.StartBy.After(time.Now()) {
		Error(w, http.StatusConflict, "conflict", "この申し込みはお支払いを待っていません")
		return false
	}
	return true
}

// checkoutCoachingContract は、大人の利用者が支払い画面を開く。
func (s *Server) checkoutCoachingContract(w http.ResponseWriter, r *http.Request) {
	me, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	ct, err := s.q.GetCoachingContract(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && ct.RequesterID != me.ID) {
		Error(w, http.StatusNotFound, "not_found", "見つかりませんでした")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	if ct.Minor {
		Error(w, http.StatusConflict, "guardian_pays", "18歳未満の人の申し込みは、保護者が同意してお支払いします")
		return
	}
	if !checkoutOpen(w, ct) {
		return
	}
	page := s.cfg.WebBaseURL + "/coaching/personal/" + ct.ID.String()
	url, err := s.checkoutURL(r.Context(), ct, "requester", page+"?paid=1", page)
	if err != nil {
		writeCheckoutError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{"checkout_url": url})
}

// guardianCheckoutURL は、保護者の支払い画面。保護者のリンクは Stripe に渡さないよう、戻り先は共通のページにする。
func (s *Server) guardianCheckoutURL(ctx context.Context, ct db.CoachingContract) (string, error) {
	page := s.cfg.WebBaseURL + "/guardian/paid"
	return s.checkoutURL(ctx, ct, "guardian", page, page+"?cancelled=1")
}

// checkoutGuardianContract は、同意を済ませた保護者が支払い画面を開き直す。
func (s *Server) checkoutGuardianContract(w http.ResponseWriter, r *http.Request) {
	ct, ok := s.guardianContract(w, r)
	if !ok {
		return
	}
	if !checkoutOpen(w, ct) {
		return
	}
	consented, err := s.q.HasGuardianContractConsent(r.Context(), ct.ID)
	if err != nil {
		MapDBError(w, err)
		return
	}
	if !consented {
		Error(w, http.StatusConflict, "conflict", "先にこの申し込みに同意してください")
		return
	}
	url, err := s.guardianCheckoutURL(r.Context(), ct)
	if err != nil {
		writeCheckoutError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{"checkout_url": url})
}

// stripeWebhook は、Stripe からの知らせを受ける。署名が正しいものだけを読む。
// 2xx を返さないと Stripe は送り直すので、こちらの都合で読めないもの以外は 200 を返す。
func (s *Server) stripeWebhook(w http.ResponseWriter, r *http.Request) {
	secrets := s.webhookSecrets()
	if !s.stripe.Configured() || len(secrets) == 0 {
		Error(w, http.StatusNotFound, "not_found", "見つかりませんでした")
		return
	}
	payload, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "読めませんでした")
		return
	}
	ev, fromConnectKey, err := verifyWebhookAny(payload, r.Header.Get("Stripe-Signature"), secrets)
	if err != nil {
		Error(w, http.StatusBadRequest, "bad_signature", "署名が正しくありません")
		return
	}
	// Connect 用の鍵で署名されたイベントは、口座の同期と金銭の異常検知にだけ使う。
	// 決済の完了・異議申し立てなど、本体用の鍵で届くべきイベントは出所が合わないので処理しない。
	if fromConnectKey && !connectKeyEventAllowed(ev.Type) {
		slog.Warn("stripe webhook origin mismatch", "event", logval.String(ev.ID), "type", logval.String(ev.Type))
		Error(w, http.StatusBadRequest, "unsupported_event", "この通知は受け付けていません")
		return
	}
	if !s.cfg.CoachingEnabled {
		// 作成済みの決済への通知だけを処理する。口座更新は専用受信口に分ける。
		// 見覚えのない返金・送金の検知は、コーチングを止めている間も続ける。
		switch ev.Type {
		case "checkout.session.completed", "checkout.session.async_payment_succeeded", "checkout.session.expired", "checkout.session.async_payment_failed", "charge.dispute.created",
			"charge.dispute.updated", "charge.dispute.closed", "charge.succeeded", "payment_intent.canceled",
			"charge.refunded", "refund.created", "refund.updated", "refund.failed", "transfer.created", "transfer.reversed", "payout.created":
		default:
			Error(w, http.StatusNotFound, "not_found", "見つかりませんでした")
			return
		}
	}
	switch ev.Type {
	case "charge.refunded", "refund.created", "refund.updated", "refund.failed", "transfer.created", "transfer.reversed", "payout.created":
		// Keep anomaly detection before synchronization so Dashboard refunds remain visible.
		s.handleStripeMoneyAlert(r.Context(), ev)
		// Connect 側の返金通知は異常検知だけに使い、本体側の通知で同期する。
		if fromConnectKey {
			break
		}
		if err := s.syncCapturedRefund(r.Context(), ev); err != nil {
			slog.Error("stripe refund sync", "event", logval.String(ev.ID), "err", err)
			Error(w, 500, "internal_error", "返金を同期できませんでした")
			return
		}
	case "account.updated":
		if err := s.syncCoachAccount(r.Context(), ev); err != nil {
			slog.Error("stripe webhook", "event", logval.String(ev.ID), "err", err)
			Error(w, http.StatusInternalServerError, "internal_error", "処理できませんでした")
			return
		}
	case "charge.succeeded":
		// Radar / 3D Secure の結果を不正対策の記録へ残す（US配線 A17）。
		// Connect 用の鍵で届いたものは対象にしない。
		if !fromConnectKey {
			if err := s.recordFraudScreening(r.Context(), ev); err != nil {
				slog.Error("fraud screening record", "event", logval.String(ev.ID), "err", err)
				Error(w, http.StatusInternalServerError, "internal_error", "処理できませんでした")
				return
			}
		}
	case "charge.dispute.updated", "charge.dispute.closed":
		// 異議の状態遷移を請求台帳へ捕捉する（US配線 A17）。
		if err := s.recordFraudDispute(r.Context(), ev); err != nil {
			slog.Error("fraud dispute record", "event", logval.String(ev.ID), "err", err)
			Error(w, http.StatusInternalServerError, "internal_error", "処理できませんでした")
			return
		}
		// 引戻しの後で代金が戻った（won）ら、コーチ報酬の差引き判定を自動で取り消す（本体 #1982）。
		if err := s.restoreWonChargeback(r.Context(), ev); err != nil {
			slog.Error("chargeback restore", "event", logval.String(ev.ID), "err", err)
			Error(w, http.StatusInternalServerError, "internal_error", "処理できませんでした")
			return
		}
	case "charge.dispute.created":
		// 請求台帳と証拠バンドルへ捕捉する（US配線 A17）。捕捉できなければ
		// 再送でやり直せるよう 500 を返す（claim ledger で再送は無変化）。
		if err := s.recordFraudDispute(r.Context(), ev); err != nil {
			slog.Error("fraud dispute record", "event", logval.String(ev.ID), "err", err)
			Error(w, http.StatusInternalServerError, "internal_error", "処理できませんでした")
			return
		}
		// 先に証拠の動画を保全し、その結果と証拠の提出期限を通知に載せる（本体 #1471）。
		// ホールドが立てられなくても、通知と紹介の取り消しは続ける。立てられなかったときは
		// 通知で手動を促したうえで 500 を返し、Stripe の再送でやり直す（ホールドは何度立てても同じ）。
		hold := s.holdDisputedVideos(r.Context(), ev)
		s.alertDispute(r.Context(), ev, hold)
		if err := s.cancelDisputedReferral(r.Context(), ev); err != nil {
			slog.Error("dispute referral cancel", "event", logval.String(ev.ID), "err", err)
			Error(w, http.StatusInternalServerError, "internal_error", "処理できませんでした")
			return
		}
		if hold.err != nil {
			Error(w, http.StatusInternalServerError, "internal_error", "処理できませんでした")
			return
		}
	case "payment_intent.canceled":
		// Stripe 側で取り消された・失効した円の添削の仮押さえを DB に写す（#2345）。USD の支払いには触れない。
		var pi stripe.PaymentIntent
		if err := json.Unmarshal(ev.Data.Object, &pi); err != nil {
			Error(w, http.StatusBadRequest, "validation_error", "読めませんでした")
			return
		}
		if err := s.syncReviewPaymentIntentCanceled(r.Context(), pi); err != nil {
			slog.Error("stripe webhook payment intent canceled", "event", logval.String(ev.ID), "err", err)
			Error(w, http.StatusInternalServerError, "internal_error", "処理できませんでした")
			return
		}
	case "checkout.session.expired", "checkout.session.async_payment_failed":
		// USD 注文の期限切れ・失敗だけを反映する（A09）。JPY の期限切れは
		// 既存 tick が拾うためここでは触らない。
		var sess stripe.CheckoutSession
		if err := json.Unmarshal(ev.Data.Object, &sess); err != nil {
			Error(w, http.StatusBadRequest, "validation_error", "読めませんでした")
			return
		}
		if sess.Metadata["kind"] == usdCheckoutKind {
			if err := s.failUSDCheckout(r.Context(), sess); err != nil {
				slog.Error("stripe webhook usd fail", "event", logval.String(ev.ID), "err", err)
				Error(w, http.StatusInternalServerError, "internal_error", "処理できませんでした")
				return
			}
		}
	case "checkout.session.completed", "checkout.session.async_payment_succeeded":
		var sess stripe.CheckoutSession
		if err := json.Unmarshal(ev.Data.Object, &sess); err != nil {
			Error(w, http.StatusBadRequest, "validation_error", "読めませんでした")
			return
		}
		complete := s.completeCoachingCheckout
		switch sess.Metadata["kind"] {
		case usdCheckoutKind:
			complete = s.completeUSDCheckout
		case "review":
			complete = s.completeReviewCheckout
		case "consultation":
			complete = s.completeConsultationCheckout
		case "tickets":
			// チケット制度は廃止済み（本体 #1909）。旧セッションの完了通知が届いても
			// 何も作らず正常応答し、Stripe の再送ループにしない。
			complete = func(context.Context, stripe.CheckoutSession) error { return nil }
		case "", "personal":
		default:
			Error(w, 400, "unknown_payment_kind", "支払いの種類が不正です")
			return
		}
		if err := complete(r.Context(), sess); err != nil {
			// 業務上の却下（非JPカードの取り消しなど）は理由を付けて返し、再送させない（本体 #796）。
			var ruleErr *ticketRuleError
			if errors.As(err, &ruleErr) {
				Error(w, http.StatusUnprocessableEntity, ruleErr.code, ruleErr.message)
				return
			}
			if errors.Is(err, errWebhookPermanent) {
				slog.Error(stripeWebhookPermanentLog, "event", logval.String(ev.ID), "type", logval.String(ev.Type), "err", err)
			} else {
				slog.Error("stripe webhook", "event", logval.String(ev.ID), "err", err)
			}
			Error(w, http.StatusInternalServerError, "internal_error", "処理できませんでした")
			return
		}
	}
	JSON(w, http.StatusOK, map[string]any{"received": true})
}

// webhookSecret は、署名を確かめる鍵と、それが Connect 用かどうか。
type webhookSecret struct {
	key     string
	connect bool
}

// webhookSecrets は、署名を確かめる鍵。Stripe は platform の知らせと Connect（コーチのアカウント）の知らせで
// 送り先ごとに鍵を分ける。公開前の通常決済通知は通常用の鍵だけで検証する。
// 公開済み環境の既存 Connect 登録との互換性のため、公開中は従来どおり両方を受け付ける。
// ただし Connect 用の鍵で届いたイベントは、connectKeyEventAllowed の種類だけを処理する。
func (s *Server) webhookSecrets() []webhookSecret {
	var out []webhookSecret
	if s.cfg.StripeWebhookSecret != "" {
		out = append(out, webhookSecret{key: s.cfg.StripeWebhookSecret})
	}
	if s.cfg.CoachingEnabled && s.cfg.StripeConnectWebhookSecret != "" {
		out = append(out, webhookSecret{key: s.cfg.StripeConnectWebhookSecret, connect: true})
	}
	return out
}

// connectKeyEventAllowed は、Connect 用の鍵で署名されたイベントのうち処理してよい種類。
// 口座の状態同期と、見覚えのない返金・送金の検知だけ。購入の成立や異議申し立ての処理は含めない。
func connectKeyEventAllowed(eventType string) bool {
	switch eventType {
	case "account.updated", "charge.refunded", "refund.created", "refund.updated", "refund.failed",
		"transfer.created", "transfer.reversed", "payout.created":
		return true
	}
	return false
}

// verifyWebhookAny は、鍵を順に試して署名が合うものを探す。同じ内容が本体用と Connect 用の
// どちらの鍵でも通ることはないので、最初に合った鍵の種類をそのままイベントの出所として返す。
func verifyWebhookAny(payload []byte, header string, secrets []webhookSecret) (stripe.Event, bool, error) {
	for _, k := range secrets {
		if ev, err := stripe.VerifyWebhook(payload, header, k.key, time.Now()); err == nil {
			return ev, k.connect, nil
		}
	}
	return stripe.Event{}, false, stripe.ErrBadSignature
}

// syncCoachAccount は、コーチの Stripe アカウントの状態が変わった知らせを、受け取れるかどうかに反映する。
// 知らないアカウントの知らせは読み飛ばす。
func (s *Server) syncCoachAccount(ctx context.Context, ev stripe.Event) error {
	var a stripe.Account
	if err := json.Unmarshal(ev.Data.Object, &a); err != nil || a.ID == "" {
		return nil
	}
	// 知らないアカウントの知らせは読み飛ばす。
	known, err := s.q.CoachStripeAccountExists(ctx, a.ID)
	if err != nil || !known {
		return err
	}
	// 同じ口座の通知が並行して届いたときも、読み直しと保存を一組で直列化する。
	// 読み直しの後だけロックすると、先に読んだ古い状態で上書きしてしまう。
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var coachID uuid.UUID
	err = tx.QueryRow(ctx, `SELECT profile_id FROM coach_profiles WHERE stripe_account_id = $1 FOR UPDATE`, a.ID).Scan(&coachID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	// 知らせは順番どおりに届くとは限らないので、中身ではなく、いまのアカウントを読み直して決める。
	// 読めなければ失敗を返し、Stripe に送り直してもらう。
	current, err := s.stripe.GetAccount(ctx, a.ID)
	if err != nil {
		return err
	}
	a.PayoutsEnabled = current.PayoutsEnabled
	_, err = s.q.WithTx(tx).SetCoachPayoutsEnabledByAccount(ctx, db.SetCoachPayoutsEnabledByAccountParams{PayoutsEnabled: a.PayoutsEnabled, StripeAccountID: &a.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	if a.PayoutsEnabled {
		// 受け取り口座登録の完了を運営者へ知らせる。画面側の確認と重なっても
		// claim 方式で二重に送らない。
		s.notifyCoachPayoutReady(ctx, coachID)
	}
	return nil
}

// alertDispute は、チャージバック（利用者がカード会社に異議を申し立てた）を運営に知らせる。中身は載せない。
// 対応は Stripe のダッシュボードで期限までに行うので、読めない知らせでも落とさず記録だけ残す。
// 証拠の提出期限（evidence_details.due_by）と、動画の保全ホールドの結果を通知とログに載せる（本体 #1471）。
// 期限が読めなかったときも、その旨を書いて知らせる。
func (s *Server) alertDispute(ctx context.Context, ev stripe.Event, hold disputeHoldResult) {
	d := parseDispute(ev)
	due := "unknown"
	if !d.dueBy.IsZero() {
		due = d.dueBy.In(jst.Zone).Format(time.RFC3339)
	}
	// codeql[go/log-injection] 金額は数値（int）で改行を含み得ない。文字列の値は logval.String を通している（本体 #1490）。
	slog.Error("stripe dispute", "dispute", logval.String(d.ID), "amount", d.Amount, "reason", logval.String(d.Reason), "payment_intent", logval.String(d.PaymentIntent),
		"evidence_due_by", due, "retention_hold", hold.logValue())
	body := disputeAlertBody(d.dueBy, hold)
	// アプリ内通知・プッシュに加え、運営者へメールでも知らせる（再送では二重に送らない）。
	occurredAt := d.created
	if occurredAt.IsZero() {
		occurredAt = s.now()
	}
	s.notifyDisputeOperator(ctx, d.ID, d.Amount, d.Currency, d.Reason, d.dueBy, occurredAt)
	ids, err := s.q.ListAdminProfileIDs(ctx)
	if err != nil {
		slog.Warn("dispute notify", "err", err)
		return
	}
	// 未読の同じ見出し・同じ行き先の知らせは1件にまとまる（本文が上書きされる）。異議ごとに行き先を分け、
	// 未読のうちに次の異議が来ても前の期限が消えないようにする。同じ異議の再送は1件のまま。
	for _, id := range ids {
		s.notify(ctx, id, notifyImportant, push.Message{
			Title: "支払いに異議が申し立てられました",
			Body:  body,
			URL:   "/admin#stripe-dispute-" + d.ID,
			Tag:   "stripe-dispute-" + d.ID,
		}, 7*24*time.Hour)
	}
}

// disputeInfo は、charge.dispute.created の中で使うところ。
type disputeInfo struct {
	ID            string
	Amount        int
	Currency      string
	Reason        string
	PaymentIntent string
	created       time.Time // 異議の発生時刻。取れなければゼロ。
	dueBy         time.Time // 証拠の提出期限。取れなければゼロ。
}

func parseDispute(ev stripe.Event) disputeInfo {
	var d struct {
		ID              string `json:"id"`
		Amount          int    `json:"amount"`
		Currency        string `json:"currency"`
		Reason          string `json:"reason"`
		PaymentIntent   string `json:"payment_intent"`
		Created         int64  `json:"created"`
		EvidenceDetails *struct {
			DueBy int64 `json:"due_by"`
		} `json:"evidence_details"`
	}
	_ = json.Unmarshal(ev.Data.Object, &d)
	out := disputeInfo{ID: d.ID, Amount: d.Amount, Currency: strings.ToUpper(d.Currency), Reason: d.Reason, PaymentIntent: d.PaymentIntent}
	if d.Created > 0 {
		out.created = time.Unix(d.Created, 0)
	}
	if d.EvidenceDetails != nil && d.EvidenceDetails.DueBy > 0 {
		out.dueBy = time.Unix(d.EvidenceDetails.DueBy, 0)
	}
	return out
}

// disputeAlertBody は、運営への通知の本文。期限（日本時間）とホールドの結果を1つにまとめる。
func disputeAlertBody(dueBy time.Time, hold disputeHoldResult) string {
	var b strings.Builder
	if dueBy.IsZero() {
		b.WriteString("証拠の提出期限を取得できませんでした。Stripe のダッシュボードで期限を確かめて対応してください。")
	} else {
		b.WriteString("証拠の提出期限は " + dueBy.In(jst.Zone).Format("2006年1月2日 15:04") + "（日本時間）です。Stripe のダッシュボードで、期限までに対応してください。")
	}
	b.WriteString(hold.message())
	return b.String()
}

// cancelDisputedReferral は、チャージバックで失効した支払いを返金と同じに扱い、その支払いの
// 紹介カウントと、そのカウントで付与された未使用の特典を取り消す（本体 #686）。
// Stripe は異議の申し立て時点で代金を引き戻すため、created を失効の時点とみなす。
func (s *Server) cancelDisputedReferral(ctx context.Context, ev stripe.Event) error {
	var d struct {
		PaymentIntent string `json:"payment_intent"`
	}
	if err := json.Unmarshal(ev.Data.Object, &d); err != nil || d.PaymentIntent == "" {
		return nil
	}
	return s.tx(ctx, func(q *db.Queries) error {
		return q.CancelDisputedCoachingReferral(ctx, d.PaymentIntent)
	})
}

// completeCoachingCheckout は、支払いが済んだ契約の期間を始める。始められないもの（期限切れ、二重の支払い）は返金する。
func (s *Server) completeCoachingCheckout(ctx context.Context, sess stripe.CheckoutSession) error {
	if sess.PaymentStatus != "paid" || sess.PaymentIntent == "" {
		// 後払いの支払い方法は、async_payment_succeeded が届いてから。
		return nil
	}
	var pay db.CoachingPayment
	var started *db.CoachingContract
	// nonJP は、この知らせで paid へ移った支払いが非JPカードのものだったこと。
	nonJP, country := false, ""
	err := s.tx(ctx, func(q *db.Queries) error {
		var err error
		pay, err = q.MarkCoachingPaymentPaid(ctx, db.MarkCoachingPaymentPaidParams{
			CheckoutSessionID: sess.ID, PaymentIntentID: &sess.PaymentIntent,
		})
		if err != nil {
			return err
		}
		// 金額・通貨・参照は、契約の版にかかわらず一致を求める（旧形式の契約も同じ）。合わないものは完了させない。
		if sess.AmountTotal != int(pay.AmountYen) || sess.Currency != "jpy" || sess.ClientReferenceID != pay.ID.String() {
			slog.Warn("stripe checkout mismatch", "payment", pay.ID, "want", pay.AmountYen, "got", sess.AmountTotal, "currency", logval.String(sess.Currency))
			return fmt.Errorf("%w: support checkout mismatch", errWebhookPermanent)
		}
		if pay.ContractID == nil {
			return nil
		}
		contract, e := q.GetCoachingContract(ctx, *pay.ContractID)
		if e != nil {
			return e
		}
		// 継続プランの契約決済にも、他の経路と同じカード発行国の確認を入れる。
		// 発行国が取れないときは通す。既に処理済みの知らせの再送は
		// MarkCoachingPaymentPaid が行を返さないので、ここには来ない。
		pi, err := s.stripe.GetPaymentIntent(ctx, sess.PaymentIntent)
		if err != nil {
			// 読み取りに失敗したら他と同じく 500 にし、再送させる。
			// 処理は戻すので、支払いは pending のまま残る。
			return fmt.Errorf("%w: %w", errStripe, err)
		}
		logUnknownCardCountry(cardKindSupport, pay.ID.String(), pi)
		blocked, err := s.cardCountryBlocked(ctx, q, &contract.RequesterID, pi)
		if err != nil {
			return err
		}
		if blocked {
			// 始めずに返金する支払いとして印を付ける。返金が Stripe で失敗しても、
			// 契約がほかの支払いで始まっていても、tick が返金し終えるまで拾い続ける。
			if err := q.MarkCoachingPaymentMustRefund(ctx, pay.ID); err != nil {
				return err
			}
			nonJP, country = true, pi.CardCountry
			return nil
		}
		ct, err := q.StartPaidCoachingContract(ctx, *pay.ContractID)
		if errors.Is(err, pgx.ErrNoRows) {
			// 始められない支払い（期限切れ、二重の支払い）も、始めずに返金する支払いとして扱う。
			return q.MarkCoachingPaymentMustRefund(ctx, pay.ID)
		}
		if err != nil {
			return err
		}
		started = &ct
		return nil
	})
	if errors.Is(err, pgx.ErrNoRows) {
		// 知らない支払い画面か、もう受け取った知らせ。
		return nil
	}
	if err != nil {
		return err
	}
	if nonJP {
		// 契約を始めず、既存の未開始返金で全額返す。返金の知らせはそちらが送る。
		// 開始の知らせは選手・コーチのどちらにも送らない。
		slog.Warn("non-jp card blocked", "payment", pay.ID, "country", country)
		if err := s.refundUnstarted(ctx, pay); err != nil {
			// 返金できなかったものは tick が拾い直す。
			slog.Error("refund unstarted payment", "payment", pay.ID, "err", err)
			return nil
		}
		return &ticketRuleError{code: "card_country_not_supported", message: nonJPCardMessage}
	}
	if started == nil {
		if err := s.refundUnstarted(ctx, pay); err != nil {
			// 返金できなかったものは tick が拾い直す。
			slog.Error("refund unstarted payment", "payment", pay.ID, "err", err)
		}
		return nil
	}
	msg := push.Message{
		Title: "パーソナル指導が始まりました",
		Body:  "お支払いが済み、「" + started.PlanTitle + "」の期間が始まりました",
		URL:   "/coaching/personal/" + started.ID.String(),
		Tag:   "contract-" + started.ID.String(),
	}
	s.notify(ctx, started.RequesterID, notifyCoaching, msg, 24*time.Hour)
	s.notify(ctx, started.CoachID, notifyCoaching, msg, 24*time.Hour)
	return nil
}

// refundPayment は、支払いを Stripe で返金して記録する。1つの支払いの返金は1回だけ。
// closeContract なら、同じトランザクションで指導を閉じ、まだ送金に含めていない報酬を消す。返金だけ記録されて
// 指導が期間中のまま残る(途中で落ちた)と、返金済みの支払いは二度と拾われず、無料で続いてしまうので。
func (s *Server) refundPayment(ctx context.Context, pay db.CoachingPayment, amount int32, reason string, closeContract bool) (db.CoachingPayment, error) {
	if pay.PaymentIntentID == nil {
		return pay, errors.New("payment has no payment intent")
	}
	// 同じ支払いの返金が重なっても Stripe に2回送らないよう、支払いの行をロックしたまま送って記録する。
	// まだ返金していないことは、ロックしてから確かめ直す（返し終えていたら ErrNoRows）。
	refunded := pay
	err := s.tx(ctx, func(q *db.Queries) error {
		if err := q.LockCoachPayouts(ctx); err != nil {
			return err
		}
		if _, err := q.LockPaidCoachingPayment(ctx, pay.ID); err != nil {
			return err
		}
		// キーは支払いだけで決める。残りの日数分の額は時間で変わるので、額を入れると、Stripe で返金できたのに
		// 記録の前に落ちたあとで押し直したとき、別の返金としてもう一度返してしまう。同じキーで額が違えば Stripe が断る。
		if _, err := s.stripe.CreateRefund(ctx, *pay.PaymentIntentID, int(amount), "refund-"+pay.ID.String()); err != nil {
			return fmt.Errorf("%w: %w", errStripe, err)
		}
		var err error
		refunded, err = q.RecordCoachingRefund(ctx, db.RecordCoachingRefundParams{ID: pay.ID, RefundedYen: amount, RefundReason: reason})
		if err != nil || !closeContract || pay.ContractID == nil {
			return err
		}
		if err := q.DeleteUnpaidContractEarning(ctx, pay.ContractID); err != nil {
			return err
		}
		if _, err := q.RefundCoachingContract(ctx, *pay.ContractID); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		return nil
	})
	if err != nil {
		return pay, err
	}
	return refunded, nil
}

// refundUnstarted は、期間が始まらなかった支払いを全額返金して、払った人の側に知らせる。
func (s *Server) refundUnstarted(ctx context.Context, pay db.CoachingPayment) error {
	if _, err := s.refundPayment(ctx, pay, pay.AmountYen, "not_started", false); err != nil {
		return err
	}
	if pay.ContractID == nil {
		return nil
	}
	ct, err := s.q.GetCoachingContract(ctx, *pay.ContractID)
	if err != nil {
		return nil
	}
	s.notify(ctx, ct.RequesterID, notifyImportant, push.Message{
		Title: "お支払いを返金しました",
		URL:   "/coaching/personal/" + ct.ID.String(),
		Tag:   "contract-" + ct.ID.String(),
	}, 24*time.Hour)
	return nil
}

// touchCoachingPayment は、Stripe で返金できなかった支払いを次の tick で後ろに回す。
// 断られ続ける支払いが50件たまっても、ほかの支払いが返金されないままにならないようにする。
func (s *Server) touchCoachingPayment(ctx context.Context, id uuid.UUID) {
	if err := s.q.TouchCoachingPayment(ctx, id); err != nil {
		slog.Error("touch coaching payment", "payment", id, "err", err)
	}
}

// refundCoachingPayments は tick から呼ぶ。始まってから72時間コーチが書いていないものを全額返金して閉じ、
// 始まらなかったのに返金し損ねた支払いも返金する。
func (s *Server) refundCoachingPayments(ctx context.Context) (int, error) {
	if !s.stripe.Configured() {
		return 0, nil
	}
	n := 0
	silent, err := s.q.ListSilentPaidContracts(ctx)
	if err != nil {
		return 0, err
	}
	for _, ct := range silent {
		pay, err := s.q.GetPaidCoachingPayment(ctx, &ct.ID)
		if err != nil {
			continue
		}
		if _, err := s.refundPayment(ctx, pay, pay.AmountYen, "no_coach_reply", true); err != nil {
			slog.Error("refund silent contract", "contract", ct.ID, "err", err)
			s.touchCoachingPayment(ctx, pay.ID)
			continue
		}
		n++
		s.notify(ctx, ct.RequesterID, notifyImportant, push.Message{
			Title: "パーソナル指導を返金しました",
			URL:   "/coaching/personal/" + ct.ID.String(),
			Tag:   "contract-" + ct.ID.String(),
		}, 24*time.Hour)
		s.notify(ctx, ct.CoachID, notifyImportant, push.Message{
			Title: "パーソナル指導が終了しました",
			URL:   "/coach",
			Tag:   "contract-" + ct.ID.String(),
		}, 24*time.Hour)
	}
	unstarted, err := s.q.ListUnstartedPaidPayments(ctx)
	if err != nil {
		return n, err
	}
	for _, pay := range unstarted {
		if err := s.refundUnstarted(ctx, pay); err != nil {
			slog.Error("refund unstarted payment", "payment", pay.ID, "err", err)
			s.touchCoachingPayment(ctx, pay.ID)
			continue
		}
		n++
	}
	return n, nil
}

// remainingRefund は、残りの日数分の返金額。止めている間は、止めた時点までで数える。
// 合意した不在日（#898）は経過に数えない。日割りの分母は当初の期間日数のまま固定し、
// 終了日が不在日数分だけ後ろ倒しになっていても、残りは「当初の終了日までの残り＋経過した不在日」で数える。
func remainingRefund(ct db.CoachingContract, pay db.CoachingPayment, now time.Time) int32 {
	if ct.StartsAt == nil || ct.EndsAt == nil {
		return 0
	}
	at := now
	if ct.SuspendedAt != nil {
		at = *ct.SuspendedAt
	}
	left := ct.EndsAt.Sub(at) - time.Duration(ct.AbsenceDays)*24*time.Hour + absentElapsed(ct, at)
	total := time.Duration(ct.DurationDays) * 24 * time.Hour
	if left <= 0 || total <= 0 {
		return 0
	}
	if left > total {
		left = total
	}
	// ナノ秒のままかけると桁があふれるので秒で数える。円未満は切り捨て。
	return int32(int64(pay.AmountYen) * int64(left/time.Second) / int64(total/time.Second))
}

// adminRefundCoachingContract は、運営が返金する。kind は full（全額）か remaining（残りの日数分）。
// 期間中のものは返金と一緒に終了する。
func (s *Server) adminRefundCoachingContract(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	var req struct {
		Kind string `json:"kind"`
	}
	if err := DecodeJSON(r, &req); err != nil || (req.Kind != "full" && req.Kind != "remaining") {
		Error(w, http.StatusBadRequest, "validation_error", "返金の種類が不正です")
		return
	}
	ct, err := s.q.GetCoachingContract(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusNotFound, "not_found", "見つかりませんでした")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	if ct.FulfillmentVersion == 1 || ct.FulfillmentVersion == 2 {
		s.adminRefundSupport(w, r, ct.ID, req.Kind, ct.FulfillmentVersion == 2)
		return
	}
	pay, err := s.q.GetPaidCoachingPayment(r.Context(), &ct.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusConflict, "conflict", "返金できる支払いがありません")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	amount, reason := pay.AmountYen, "admin_full"
	// 期間が終わった指導は、tick がコーチの報酬をもう記録している。送金に含めたあとは取り戻せないので、全額の返金はさせない。
	earning, err := s.q.GetContractEarning(r.Context(), &ct.ID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		MapDBError(w, err)
		return
	}
	if err == nil && earning.PayoutID != nil {
		Error(w, http.StatusConflict, "conflict", "コーチへの報酬を送金に含めたあとなので、ここからは返金できません。Stripe のダッシュボードで対応してください")
		return
	}
	if req.Kind == "remaining" {
		if ct.Status != "active" && ct.Status != "suspended" {
			Error(w, http.StatusConflict, "conflict", "残りの日数分は、期間中のものだけ返金できます")
			return
		}
		amount, reason = remainingRefund(ct, pay, time.Now()), "admin_remaining"
		if amount <= 0 {
			Error(w, http.StatusConflict, "conflict", "残りの日数がありません")
			return
		}
	}
	pay, err = s.refundPayment(r.Context(), pay, amount, reason, true)
	if err != nil {
		if errors.Is(err, errStripe) {
			slog.Warn("stripe refund", "err", err)
			Error(w, http.StatusBadGateway, "payment_unavailable", "Stripe で返金できませんでした。Stripe のダッシュボードで確かめてください")
			return
		}
		MapDBError(w, err)
		return
	}
	// 返金した分のコーチの報酬は refundPayment が外した。まだ記録していなければ、tick が返金後の額で記録する。
	if ended, err := s.q.GetCoachingContract(r.Context(), ct.ID); err == nil {
		ct = ended
	}
	s.notifyContractRefund(r.Context(), ct)
	JSON(w, http.StatusOK, map[string]any{"contract": s.contractJSON(ct), "payment": paymentJSON(pay)})
}

func (s *Server) notifyContractRefund(ctx context.Context, ct db.CoachingContract) {
	msg := push.Message{
		Title: "パーソナル指導を返金しました",
		URL:   "/coaching/personal/" + ct.ID.String(),
		Tag:   "contract-" + ct.ID.String(),
	}
	s.notify(ctx, ct.RequesterID, notifyImportant, msg, 24*time.Hour)
	msg.URL = "/coach"
	s.notify(ctx, ct.CoachID, notifyImportant, msg, 24*time.Hour)
}
