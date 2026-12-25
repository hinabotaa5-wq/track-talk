package httpx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/logval"
	"github.com/hinata/track-talk/apps/api/internal/stripe"
	"github.com/jackc/pgx/v5"
)

// Stripe の見覚えのないお金の動きの検知。アプリが出す返金・送金は DB に記録がある。
// 記録と合わない返金・送金が Webhook か日次の照合で見つかったら、運営へメールする。
// メール本文には種類・Stripe のオブジェクト ID・金額・日時だけを入れ、鍵や個人情報は入れない。

// refundReconcileWindow は、日次照合で Stripe から読み直す返金の幅。Stripe の Webhook の再送（最大3日）が尽きた後も拾う。
const refundReconcileWindow = 8 * 24 * time.Hour

type refundNotice struct {
	RefundID      string
	PaymentIntent string
	Amount        int
	// Currency は返金の通貨（Stripe の小文字表記。usd・jpy など）。usd のときは USD 返金の記録とも照合する（本体 #2346）。
	Currency string
	// Status は返金の状態、ReviewPaymentID は返金の metadata の review_payment_id（どちらも Refund オブジェクトのときだけ。
	// Charge から読んだときは空）。アプリが作った添削の返金（CreateReviewRefund）が failed / canceled で終わったものは、
	// 作り直し（#2539）の失敗分として既知に扱う（再監査 M2-B）。
	Status          string
	ReviewPaymentID string
}

type transferNotice struct {
	ID          string
	Amount      int
	Destination string
	Metadata    map[string]string
}

// parseRefundObject は、refund.created（Refund）と charge.refunded（Charge）の両方を読む。
func parseRefundObject(raw json.RawMessage) (refundNotice, error) {
	var o struct {
		ID             string            `json:"id"`
		Status         string            `json:"status"`
		Metadata       map[string]string `json:"metadata"`
		Amount         int               `json:"amount"`
		AmountRefunded int               `json:"amount_refunded"`
		PaymentIntent  string            `json:"payment_intent"`
		Currency       string            `json:"currency"`
		Refunds        struct {
			Data []struct {
				ID     string `json:"id"`
				Amount int    `json:"amount"`
			} `json:"data"`
		} `json:"refunds"`
	}
	if err := json.Unmarshal(raw, &o); err != nil {
		return refundNotice{}, err
	}
	n := refundNotice{PaymentIntent: o.PaymentIntent, Amount: o.Amount, Currency: o.Currency}
	// Refund オブジェクトは id が re_ で始まる。Charge のときは累計額と先頭の返金を使う。
	if len(o.ID) > 3 && o.ID[:3] == "re_" {
		n.RefundID = o.ID
		n.Status = o.Status
		n.ReviewPaymentID = o.Metadata["review_payment_id"]
	} else {
		n.Amount = o.AmountRefunded
		if len(o.Refunds.Data) > 0 {
			n.RefundID = o.Refunds.Data[0].ID
			n.Amount = o.Refunds.Data[0].Amount
		}
	}
	return n, nil
}

func parseTransferObject(raw json.RawMessage) (transferNotice, error) {
	var o transferNotice
	err := json.Unmarshal(raw, &o)
	return o, err
}

// knownRefund は、アプリが出した返金の記録が DB にあるか。
// 返金 ID が残るものは ID で、残らないものは支払い（payment_intent）に返金の記録があるかで確かめる。
// USD の返金は、USD 返金の記録（実行台帳・取引記録）とも返金単位で照合する（本体 #2346、stripe_alert_usd.go）。
func (s *Server) knownRefund(ctx context.Context, n refundNotice) (bool, error) {
	if n.Currency == "usd" {
		known, err := s.knownUSDRefund(ctx, n)
		if err != nil || known {
			return known, err
		}
	}
	var byID, byPayment bool
	// 添削の全額返金が Stripe で failed / canceled になったとき、支払いは captured のまま（refunded_at なし）で
	// 定期処理が新しいキーで作り直す（#2539）。その失敗した返金はお金が動いておらず、作ったのもアプリなので、
	// 「見覚えのない返金」としては知らせない。失敗は alertReviewRefundFailed が別に知らせる（再監査 M2-B）。
	// metadata の ID は返金を作れる鍵があれば偽れるが、既知に扱うのはお金が動かなかった失敗の返金だけ。
	var failedReview *uuid.UUID
	if id, err := uuid.Parse(n.ReviewPaymentID); err == nil && reviewRefundTerminalFailure(n.Status) {
		failedReview = &id
	}
	err := s.pool.QueryRow(ctx, `
		SELECT
		  EXISTS(SELECT 1 FROM coaching_consultation_refunds WHERE stripe_refund_id = $1 AND $1 <> '')
 OR EXISTS(SELECT 1 FROM captured_payment_refunds WHERE stripe_refund_id=$1 AND $1<>'' AND origin='admin'),
		  EXISTS(SELECT 1 FROM coaching_payments WHERE payment_intent_id = $2 AND $2 <> '' AND refunded_yen > 0)
		  OR EXISTS(SELECT 1 FROM review_payments WHERE payment_intent_id = $2 AND $2 <> '' AND (refunded_at IS NOT NULL OR id = $3::uuid))`,
		n.RefundID, n.PaymentIntent, failedReview).Scan(&byID, &byPayment)
	return refundKnown(byID, byPayment), err
}

// payoutRecord は、送金の照合に使う DB の記録の抜き出し。
type payoutRecord struct {
	TransferID      string
	AmountYen       int
	StripeAccountID string
}

// transferKnown は、送金が DB の記録と合うかの判定そのもの。
// 送金 ID の一致か、metadata の payout_id で引いた記録の金額・送り先口座の一致で確かめる。
func transferKnown(byTransferID, byPayoutID *payoutRecord, n transferNotice) bool {
	if byTransferID != nil {
		return true
	}
	if byPayoutID == nil {
		return false
	}
	return byPayoutID.AmountYen == n.Amount && byPayoutID.StripeAccountID == n.Destination
}

// knownTransfer は、runCoachPayouts が作った送金の記録と合うか。
func (s *Server) knownTransfer(ctx context.Context, n transferNotice) (bool, error) {
	find := func(query string, arg any) (*payoutRecord, error) {
		var row payoutRecord
		err := s.pool.QueryRow(ctx, query, arg).Scan(&row.TransferID, &row.AmountYen, &row.StripeAccountID)
		if errors.Is(err, pgx.ErrNoRows) {
			// 記録が無いのは異常ではなく「見覚えがない」側。
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		return &row, nil
	}
	byTransferID, err := find(`
		SELECT COALESCE(p.stripe_transfer_id, ''), p.amount_yen, COALESCE(cp.stripe_account_id, '')
		FROM coach_payouts p LEFT JOIN coach_profiles cp ON cp.profile_id = p.coach_id
		WHERE p.stripe_transfer_id = $1 AND $1 <> ''`, n.ID)
	if err != nil {
		return false, err
	}
	var byPayoutID *payoutRecord
	if payoutID := n.Metadata["payout_id"]; payoutID != "" {
		if _, err := uuid.Parse(payoutID); err == nil {
			byPayoutID, err = find(`
				SELECT COALESCE(p.stripe_transfer_id, ''), p.amount_yen, COALESCE(cp.stripe_account_id, '')
				FROM coach_payouts p LEFT JOIN coach_profiles cp ON cp.profile_id = p.coach_id
				WHERE p.id::text = $1`, payoutID)
			if err != nil {
				return false, err
			}
		}
	}
	return transferKnown(byTransferID, byPayoutID, n), nil
}

// refundKnown は、返金の照合の判定そのもの。返金 ID の一致か、
// 支払い（payment_intent）にアプリの返金の記録があるか。
func refundKnown(refundIDMatched, paymentIntentRefunded bool) bool {
	return refundIDMatched || paymentIntentRefunded
}

// refundAmountText は、運営メールに書く返金額（本体 #2493）。Stripe の金額は通貨の最小単位なので、
// ドルはセントを $12.34 と書き、円は従来どおり「1500円」と書く。
// それ以外の通貨や通貨が分からないときは円と断定せず、金額と通貨コードをそのまま出す。
func refundAmountText(amount int, currency string) string {
	switch strings.ToLower(strings.TrimSpace(currency)) {
	case "usd":
		sign := ""
		if amount < 0 {
			sign, amount = "-", -amount
		}
		return fmt.Sprintf("%s$%d.%02d", sign, amount/100, amount%100)
	case "jpy":
		return fmt.Sprintf("%d円", amount)
	case "":
		return fmt.Sprintf("%d（通貨不明）", amount)
	default:
		return fmt.Sprintf("%d %s", amount, strings.ToUpper(strings.TrimSpace(currency)))
	}
}

// alertUnknownRefund は、記録のない返金だけを運営へ知らせる。同じ返金は1回だけ。
func (s *Server) alertUnknownRefund(ctx context.Context, n refundNotice, when time.Time) {
	known, err := s.knownRefund(ctx, n)
	if err != nil {
		slog.Warn("stripe refund check", "refund", logval.String(n.RefundID), "err", err)
		return
	}
	if known {
		return
	}
	key := "refund:" + n.RefundID
	if n.RefundID == "" {
		key = "refund-pi:" + n.PaymentIntent
	}
	if !s.markSecurityConnectionSeen(key) {
		return
	}
	// codeql[go/log-injection] 金額は数値（int）で改行を含み得ない。文字列の値は logval.String を通している（本体 #1490）。
	slog.Warn("unknown stripe refund", "refund", logval.String(n.RefundID), "payment_intent", logval.String(n.PaymentIntent), "amount", n.Amount)
	s.alertOps(ctx, "見覚えのない返金がありました",
		fmt.Sprintf("種類: 返金\nStripe ID: %s\n支払い: %s\n金額: %s\n日時: %s\nダッシュボード: https://dashboard.stripe.com/payments/%s\n\n心当たりがなければ、Stripe のセキュリティ履歴を確認し、APIキーを入れ替えてください。",
			n.RefundID, n.PaymentIntent, refundAmountText(n.Amount, n.Currency), when.Format(time.RFC3339), n.PaymentIntent),
		key)
}

// alertUnknownCheckout は、こちらに支払い行の無い Checkout の完了を運営へ知らせる（穴調査 3-5）。
// 支払い画面を作った後に DB 記録が失敗すると、URL は利用者に返らないが、払われた場合は仮押さえ・入金が
// 宙に浮く。同じセッションは1回だけ。返金・取り消しは運営がダッシュボードで判断する。
// 知らせを送れたら true。
func (s *Server) alertUnknownCheckout(ctx context.Context, sess stripe.CheckoutSession) bool {
	key := "checkout:" + sess.ID
	if !s.markSecurityConnectionSeen(key) {
		return false
	}
	// codeql[go/log-injection] 金額は数値（int）で改行を含み得ない。文字列の値は logval.String を通している（本体 #1490）。
	slog.Warn("unknown stripe checkout completed", "session", logval.String(sess.ID), "payment_intent", logval.String(sess.PaymentIntent),
		"amount", sess.AmountTotal, "currency", logval.String(sess.Currency), "kind", logval.String(sess.Metadata["kind"]))
	return s.alertOps(ctx, "記録のない支払いが完了しました",
		fmt.Sprintf("種類: 支払い画面（%s）\nStripe セッション: %s\n支払い: %s\n金額: %d %s\n\nこちらに支払いの記録がありません（支払い画面を作った後の記録に失敗した可能性）。"+
			"ダッシュボードで支払いを確かめ、仮押さえの取り消しか返金を判断してください: https://dashboard.stripe.com/payments/%s",
			sess.Metadata["kind"], sess.ID, sess.PaymentIntent, sess.AmountTotal, strings.ToUpper(sess.Currency), sess.PaymentIntent),
		key)
}

// alertUnknownTransfer は、記録のない送金だけを運営へ知らせる。同じ送金は1回だけ。
func (s *Server) alertUnknownTransfer(ctx context.Context, n transferNotice, when time.Time) {
	known, err := s.knownTransfer(ctx, n)
	if err != nil {
		slog.Warn("stripe transfer check", "transfer", logval.String(n.ID), "err", err)
		return
	}
	if known {
		return
	}
	key := "transfer:" + n.ID
	if !s.markSecurityConnectionSeen(key) {
		return
	}
	// codeql[go/log-injection] 金額は数値（int）で改行を含み得ない。文字列の値は logval.String を通している（本体 #1490）。
	slog.Warn("unknown stripe transfer", "transfer", logval.String(n.ID), "amount", n.Amount, "destination", logval.String(n.Destination))
	s.alertOps(ctx, "見覚えのない送金がありました",
		fmt.Sprintf("種類: 送金\nStripe ID: %s\n金額: %d円\n日時: %s\nダッシュボード: https://dashboard.stripe.com/connect/transfers/%s\n\n心当たりがなければ、Stripe のセキュリティ履歴を確認し、APIキーを入れ替えてください。",
			n.ID, n.Amount, when.Format(time.RFC3339), n.ID),
		key)
}

// handleStripeMoneyAlert は、返金・送金の Webhook を照合する。読めない知らせでも落とさず、記録だけ残す。
// 返金の警告は返金IDを持つ知らせだけで出す。charge.refunded は同じ返金で refund.* と重ねて届き、
// 返金一覧が空だと返金IDなしの別キーになって警告が2通になるため、返金IDが取れない
// charge.refunded では警告を出さない（#2123）。返金IDが取れる場合は refund.* と同じキーで
// 冪等になるため、どちらが先でも1返金1通になる。
// 返金の同期（syncCapturedRefund）は別経路で charge.refunded も従来どおり処理する。
// 取りこぼしは日次照合（ListRefunds、返金ID付き）が拾う。
func (s *Server) handleStripeMoneyAlert(ctx context.Context, ev stripe.Event) {
	switch ev.Type {
	case "charge.refunded", "refund.created", "refund.updated", "refund.failed":
		n, err := parseRefundObject(ev.Data.Object)
		if err != nil {
			slog.Warn("stripe refund parse", "event", logval.String(ev.ID), "err", err)
			return
		}
		if n.RefundID == "" {
			return
		}
		s.alertUnknownRefund(ctx, n, s.now())
	case "transfer.created":
		n, err := parseTransferObject(ev.Data.Object)
		if err != nil {
			slog.Warn("stripe transfer parse", "event", logval.String(ev.ID), "err", err)
			return
		}
		s.alertUnknownTransfer(ctx, n, s.now())
	case "transfer.reversed":
		n, err := parseTransferObject(ev.Data.Object)
		if err != nil {
			slog.Warn("stripe transfer parse", "event", logval.String(ev.ID), "err", err)
			return
		}
		// アプリは送金を取り消さない。取り消し自体を見覚えのない動きとして知らせる。
		key := "transfer-reversed:" + n.ID
		if s.markSecurityConnectionSeen(key) {
			// codeql[go/log-injection] 金額は数値（int）で改行を含み得ない。文字列の値は logval.String を通している（本体 #1490）。
			slog.Warn("stripe transfer reversed", "transfer", logval.String(n.ID), "amount", n.Amount)
			s.alertOps(ctx, "送金が取り消されました",
				fmt.Sprintf("種類: 送金の取り消し\nStripe ID: %s\n金額: %d円\n日時: %s\nダッシュボード: https://dashboard.stripe.com/connect/transfers/%s",
					n.ID, n.Amount, s.now().Format(time.RFC3339), n.ID), key)
		}
	case "payout.created":
		var p struct {
			ID     string `json:"id"`
			Amount int    `json:"amount"`
		}
		_ = json.Unmarshal(ev.Data.Object, &p)
		s.checkPayout(ctx, p.ID, p.Amount, s.now())
	}
}

// payoutLast4Mismatch は、入金の宛先チェックの判定。期待値が未設定か末尾4桁が読めなければ不一致とは言わない（安全側）。
func payoutLast4Mismatch(expected, actual string) bool {
	return expected != "" && actual != "" && expected != actual
}

// checkPayout は、運営の銀行への入金の宛先がいつもの口座か確かめる。
// OPS_PAYOUT_EXPECTED_LAST4 が未設定なら記録だけ（Stripe へも聞かない）。
// 設定時は宛先の末尾4桁だけを Stripe から読み、違えば運営へ知らせる。
// メール本文には末尾4桁も含めず、種類・ID・金額・日時・ダッシュボード URL だけを入れる。
func (s *Server) checkPayout(ctx context.Context, payoutID string, amount int, when time.Time) bool {
	// codeql[go/log-injection] 金額は数値（int）で改行を含み得ない。文字列の値は logval.String を通している（本体 #1490）。
	slog.Info("stripe payout", "payout", logval.String(payoutID), "amount", amount)
	expected := s.cfg.OpsPayoutExpectedLast4
	if expected == "" {
		return false
	}
	actual, err := s.stripe.GetPayoutDestinationLast4(ctx, payoutID)
	if err != nil || actual == "" {
		// 宛先が読めなければ、不一致と決めつけず記録だけ残す。
		slog.Warn("stripe payout destination", "payout", logval.String(payoutID), "err", err)
		return false
	}
	if !payoutLast4Mismatch(expected, actual) {
		return false
	}
	key := "payout:" + payoutID
	if !s.markSecurityConnectionSeen(key) {
		return false
	}
	// codeql[go/log-injection] 金額は数値（int）で改行を含み得ない。文字列の値は logval.String を通している（本体 #1490）。
	slog.Warn("stripe payout destination mismatch", "payout", logval.String(payoutID), "amount", amount)
	return s.alertOps(ctx, "入金先の口座がいつもと違います",
		fmt.Sprintf("種類: 銀行への入金\nStripe ID: %s\n金額: %d円\n日時: %s\nダッシュボード: https://dashboard.stripe.com/payouts/%s\n\n心当たりがなければ、Stripe のセキュリティ履歴と入金先口座を確認してください。",
			payoutID, amount, when.Format(time.RFC3339), payoutID),
		key)
}

// reconcileStripeMoney は、Webhook の取りこぼし対策の日次照合。返金は過去8日、送金は過去25時間を
// Stripe から一覧し、同じ照合にかける。1日に1回だけ（プロセス再起動時はその日に再実行されうる）。
// 返金は検知の前に Webhook と同じ同期（syncStripeRefund）を試み、同期できたものは検知しない（本体 #1097）。
// Webhook の再送が尽きた後の返金も拾えるよう、返金の照合の幅は8日にしている。使う鍵は本体側（s.stripe）。
func (s *Server) reconcileStripeMoney(ctx context.Context) error {
	if !s.stripe.Configured() {
		return nil
	}
	day := s.now().Format("2006-01-02")
	s.securityMu.Lock()
	if s.stripeReconciledDay == day {
		s.securityMu.Unlock()
		return nil
	}
	s.stripeReconciledDay = day
	s.securityMu.Unlock()

	since := s.now().Add(-25 * time.Hour)
	refunds, err := s.stripe.ListRefunds(ctx, s.now().Add(-refundReconcileWindow))
	if err != nil {
		return err
	}
	for _, r := range refunds {
		if r.Currency == "usd" {
			// A12: USD 返金は取引記録と突き合わせ、記録の無いものだけ検知に残す。
			synced, err := s.syncUSDRefund(ctx, r)
			if err != nil {
				slog.Warn("stripe usd refund reconcile sync", "refund", r.ID, "err", err)
			}
			if synced {
				continue
			}
			s.alertUnknownRefund(ctx, refundNotice{RefundID: r.ID, PaymentIntent: r.PaymentIntent, Amount: r.Amount, Currency: r.Currency, Status: r.Status, ReviewPaymentID: r.Metadata["review_payment_id"]}, s.now())
			continue
		}
		synced, err := s.syncStripeRefund(ctx, r)
		if err != nil {
			slog.Warn("stripe refund reconcile sync", "refund", r.ID, "err", err)
		}
		if synced {
			continue
		}
		s.alertUnknownRefund(ctx, refundNotice{RefundID: r.ID, PaymentIntent: r.PaymentIntent, Amount: r.Amount, Currency: r.Currency, Status: r.Status, ReviewPaymentID: r.Metadata["review_payment_id"]}, s.now())
	}
	transfers, err := s.stripe.ListTransfers(ctx, since)
	if err != nil {
		return err
	}
	for _, tr := range transfers {
		s.alertUnknownTransfer(ctx, transferNotice{ID: tr.ID, Amount: tr.Amount, Destination: tr.Destination, Metadata: tr.Metadata}, s.now())
	}
	return nil
}
