package httpx

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/mail"
	"github.com/hinata/track-talk/apps/api/internal/stripe"
	"github.com/jackc/pgx/v5"
)

// 購入操作は相談ごとに固定する。通知が先に届いても同じレコードで照合できる。
// 18歳未満が自分で払う動画添削のあとの追加質問は、decl（購入のたびの宣言）が要り、支払い画面を作る前に同じロックの中で記録する。
func (s *Server) consultationCheckout(ctx context.Context, initial db.CoachingConsultation, decl minorDeclarationReq) (string, error) {
	var c db.CoachingConsultation
	locale := "ja"
	if !s.stripe.Configured() {
		return "", &ticketRuleError{"payment_unavailable", "追加質問の決済は準備中です"}
	}
	err := s.txRaw(ctx, func(q *db.Queries, tx pgx.Tx) error {
		if initial.RequesterID == nil {
			return pgx.ErrNoRows
		}
		if err := q.LockReviewRequester(ctx, *initial.RequesterID); err != nil {
			return err
		}
		current, room, err := s.lockConsultation(ctx, q, initial)
		if err != nil {
			return err
		}
		if current.Funding != "cash" || current.Status != "awaiting_payment" || !current.ExpiresAt.After(time.Now()) {
			return &ticketRuleError{"payment_closed", "この相談は支払いを待っていません"}
		}
		if _, _, _, err := s.consultationOffer(ctx, q, room); err != nil {
			return err
		}
		owner, err := q.GetProfileByID(ctx, *current.RequesterID)
		if err != nil {
			return err
		}
		// 支払い画面の言語は、ここで読んだ本人の表示言語を使う（後で
		// プールから読み直さない）。
		locale = normalizeLocale(owner.Locale)
		if err := s.requirePurchaseEligibleQ(ctx, q, owner.ID); err != nil {
			return err
		}
		if err := s.consultationEligibility(ctx, q, owner, room.review != nil); err != nil {
			return err
		}
		if current.ContractID == nil {
			// 添削のあとの追加質問は、本人が自分で払う。保護者同意とその月の上限では止めず（未成年の当月累計上限は別に判定する）、未成年（の可能性がある人）だけ
			// 購入のたびの宣言をこのロックの中で確かめて残す（本体 #1045）。
			if err := requirePurchaseNotice(purchaseNoticeRequired(owner, time.Now()), decl.GuardianPermission); err != nil {
				return err
			}
			// 当月累計上限（本体 #1594）。追加質問500円も累計に含める。自分自身は除いて数える。
			// 集計もロックを持つトランザクションの接続で行う。プールから別の
			// 接続を取ると、接続が尽きたときに全員が止まる。
			if err := requireMinorMonthlyCumulative(ctx, tx, owner, current.PriceYen, time.Now(), nil, &current.ID); err != nil {
				return err
			}
			if err := recordPurchaseNotice(ctx, q, owner, minorPurchase{refType: "consultation", refID: current.ID, amount: current.PriceYen, coachID: current.CoachID}, decl); err != nil {
				return err
			}
		} else if current.Minor {
			consented, err := q.HasGuardianContractConsent(ctx, *current.ContractID)
			if err != nil {
				return err
			}
			if !consented {
				return &ticketRuleError{"guardian_required", "先に契約への保護者同意が必要です"}
			}
			msg, err := s.coachingMonthlyBlock(ctx, q, owner.ID, uuid.Nil, uuid.Nil, current.PriceYen, current.ID)
			if err != nil {
				return err
			}
			if msg != "" {
				return &ticketRuleError{"monthly_limit", msg}
			}
		}
		if current.SessionExpiresAt == nil {
			expiry := time.Now().Add(time.Hour)
			if current.ExpiresAt.Before(expiry) {
				expiry = current.ExpiresAt
			}
			current, err = q.SetConsultationSessionExpiry(ctx, db.SetConsultationSessionExpiryParams{ID: current.ID, SessionExpiresAt: &expiry})
			if err != nil {
				return err
			}
		}
		c = current
		return nil
	})
	if err != nil {
		return "", err
	}
	if !c.SessionExpiresAt.After(time.Now().Add(checkoutMinLife)) {
		return "", &ticketRuleError{"payment_expired", "支払いの期限を過ぎました。相談を取り下げ、新しく作成してください"}
	}
	if c.CheckoutUrl != nil {
		return *c.CheckoutUrl, nil
	}
	path := "/coaching/personal/"
	if c.ContractID != nil {
		path += c.ContractID.String()
	} else if c.ReviewRequestID != nil {
		path = "/coaching/requests/" + c.ReviewRequestID.String()
	}
	if c.Minor && c.ContractID != nil {
		path = "/guardian/paid"
	}
	methods := reviewPaymentMethods
	if c.ContractID != nil {
		methods = []string{"card"}
	}
	page := s.cfg.WebBaseURL + path
	productName := "追加質問（質問1件と回答1件）"
	if locale == "en" {
		productName = "Additional question (one question and one answer)"
	}
	sess, err := s.stripe.CreateCheckoutSession(ctx, stripe.CheckoutParams{Name: productName, Locale: locale, AmountYen: int(c.PriceYen), SuccessURL: page + "?consultation=" + c.ID.String(), CancelURL: page + "?cancelled=1", Reference: c.ID.String(), Metadata: withCoachMetadata(map[string]string{"kind": "consultation", "consultation_id": c.ID.String()}, c.CoachID, int64(c.PriceYen)), ExpiresAt: *c.SessionExpiresAt, PaymentMethodTypes: methods, IdempotencyKey: "consultation-checkout-" + c.ID.String()})
	if err != nil {
		return "", fmt.Errorf("%w: %w", errStripe, err)
	}
	if err := s.q.SaveConsultationCheckout(ctx, db.SaveConsultationCheckoutParams{ID: c.ID, CheckoutSessionID: &sess.ID, CheckoutUrl: &sess.URL}); err != nil {
		return "", err
	}
	return sess.URL, nil
}
func (s *Server) checkoutConsultation(w http.ResponseWriter, r *http.Request) {
	c, role, ok := s.consultationParty(w, r)
	if !ok {
		return
	}
	if role != consultationPayer(c) {
		Error(w, 403, "guardian_pays", "未成年のパーソナル指導の追加相談は保護者のページからお支払いください")
		return
	}
	if !s.requireContractConsultationSales(w, c.ContractID != nil) {
		return
	}
	if !s.requireConsultationSend(w, c) {
		return
	}
	declared, err := decodeMinorDeclaration(r)
	if err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	url, err := s.consultationCheckout(r.Context(), c, declared)
	if err != nil {
		writeCheckoutError(w, err)
		return
	}
	JSON(w, 200, map[string]any{"checkout_url": url})
}
func (s *Server) completeConsultationCheckout(ctx context.Context, sess stripe.CheckoutSession) error {
	if sess.PaymentStatus != "paid" || sess.PaymentIntent == "" {
		return nil
	}
	id, err := uuid.Parse(sess.Metadata["consultation_id"])
	if err != nil {
		return fmt.Errorf("%w: consultation checkout missing id", errWebhookPermanent)
	}
	initial, err := s.q.GetConsultation(ctx, id)
	if err != nil {
		return err
	}
	// 海外で発行されたカードの支払いは成立させず（コーチに届けず・知らせず）、既存の「閉じて返金」に回す
	// （単発の #796 と同じ判定。発行国が取れないときは通す）。即時確定で仮押さえがないため全額返金になる。
	// 発行国は未払いの相談にだけ読む。確定済みへの再送は下の PaymentState の確認で素通りする。
	nonJP, country := false, ""
	if initial.Funding == "cash" && initial.PaymentState == "unpaid" {
		pi, err := s.stripe.GetPaymentIntent(ctx, sess.PaymentIntent)
		if err != nil {
			return fmt.Errorf("%w: %w", errStripe, err)
		}
		blocked, err := s.cardCountryBlocked(ctx, s.q, initial.RequesterID, pi)
		if err != nil {
			return err
		}
		nonJP, country = blocked, pi.CardCountry
		logUnknownCardCountry(cardKindConsultation, id.String(), pi)
	}
	var saved db.CoachingConsultation
	notify := false
	err = s.txRaw(ctx, func(q *db.Queries, tx pgx.Tx) error {
		// 未成年の当月累計上限の再検査（監査 B-01）で使う本人ロックは、購入開始時と
		// 同じ順序（本人→相談）で取る。保護者契約分は累計の対象外なので取らない。
		if initial.ContractID == nil && initial.RequesterID != nil {
			if err := q.LockReviewRequester(ctx, *initial.RequesterID); err != nil {
				return err
			}
		}
		root, _ := consultationParent(initial)
		if err := q.LockConsultationRoot(ctx, root); err != nil {
			return err
		}
		c, err := q.LockConsultation(ctx, id)
		if err != nil {
			return err
		}
		if c.Funding != "cash" || sess.ClientReferenceID != id.String() || sess.AmountTotal != int(c.PriceYen) || sess.Currency != "jpy" || (c.CheckoutSessionID != nil && *c.CheckoutSessionID != sess.ID) {
			return fmt.Errorf("%w: consultation checkout mismatch", errWebhookPermanent)
		}
		if c.PaymentState != "unpaid" {
			return nil
		}
		// 成立時点で未成年の当月累計上限を超える場合は提供を始めず、
		// 既存の「閉じて返金」経路に回す（監査 B-01）。
		exceeds := false
		if c.ContractID == nil && c.RequesterID != nil {
			payer, err := q.GetProfileByID(ctx, *c.RequesterID)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			if err == nil {
				exceeds, err = minorCompletionExceedsLimit(ctx, tx, payer, c.PriceYen, time.Now())
				if err != nil {
					return err
				}
			}
		}
		c, err = q.MarkConsultationPaid(ctx, db.MarkConsultationPaidParams{ID: id, PaymentIntentID: &sess.PaymentIntent, CheckoutSessionID: &sess.ID})
		if err != nil {
			return err
		}
		parent, review := consultationParent(c)
		room, rootErr := s.consultationRoot(ctx, q, parent, review)
		valid := rootErr == nil && c.RequesterID != nil && c.CoachID != nil && c.HiddenAt == nil
		if valid {
			cp, e := q.GetCoachProfile(ctx, *c.CoachID)
			if e != nil && !errors.Is(e, pgx.ErrNoRows) {
				return e
			}
			valid = e == nil && cp.Status == "approved"
			if room.contract != nil && (room.contract.Status == "suspended" || room.contract.Status == "refunded") {
				valid = false
			}
		}
		if valid && c.Minor && c.ContractID != nil {
			consent, e := q.GetGuardianConsentByMinor(ctx, *c.RequesterID)
			if e != nil && !errors.Is(e, pgx.ErrNoRows) {
				return e
			}
			valid = e == nil && consent.Status == "consented"
		}
		if rootErr != nil && !errors.Is(rootErr, pgx.ErrNoRows) {
			return rootErr
		}
		if nonJP {
			slog.Warn("non-jp card blocked", "consultation", c.ID, "country", country)
			valid = false
		}
		if exceeds {
			slog.Warn("minor monthly limit exceeded at payment completion", "consultation", c.ID)
			valid = false
		}
		if !valid && c.Status == "offered" {
			c, err = q.CloseConsultation(ctx, db.CloseConsultationParams{ID: id, Status: "expired"})
			if err != nil {
				return err
			}
		}
		saved = c
		if c.Status != "offered" {
			return s.releaseConsultationFunding(ctx, q, c)
		}
		// Only record delivery once every check has passed and this transaction will commit offered.
		if err := q.RecordCashConsultationOffer(ctx, id); err != nil {
			return err
		}
		// 支払い成立でコーチに見えるようになるので提供開始を記録する（本体 #1557。
		// 国内コーチでは記録が無いので何もしない）。
		if c.CoachID != nil {
			if err := q.MarkForeignProvisionProvided(ctx, db.MarkForeignProvisionProvidedParams{
				RefType: "consultation", RefID: c.ID, CoachID: *c.CoachID,
			}); err != nil {
				return err
			}
		}
		notify = true
		return nil
	})
	if err == nil && notify {
		title := "追加相談が届きました"
		if saved.ReviewRequestID != nil {
			title = "追加質問が届きました"
		}
		s.notifyConsultation(ctx, saved, true, title)
	}
	return err
}

// consultationPayer は、追加質問・追加相談を払う人。18歳未満のパーソナル指導（保護者が契約・支払いの当事者）の相談は保護者、
// それ以外（大人の相談と、18歳未満の添削のあとの相談）は本人。
func consultationPayer(c db.CoachingConsultation) string {
	if c.Minor && c.ContractID != nil {
		return "guardian"
	}
	return "requester"
}
func (s *Server) releaseConsultationFunding(ctx context.Context, q *db.Queries, c db.CoachingConsultation) error {
	if c.PaymentState != "paid" {
		return nil
	}
	refunds, err := q.ListConsultationRefunds(ctx, c.ID)
	if err != nil {
		return err
	}
	for _, r := range refunds {
		if r.Status != "failed" {
			return nil
		}
	}
	if _, err := q.CreateConsultationRefund(ctx, db.CreateConsultationRefundParams{ID: uuid.New(), ConsultationID: c.ID}); err != nil {
		return err
	}
	return q.SetConsultationPaymentState(ctx, db.SetConsultationPaymentStateParams{ID: c.ID, PaymentState: "refund_pending"})
}
func (s *Server) processConsultationRefund(ctx context.Context, id uuid.UUID) error {
	var notify bool
	err := s.tx(ctx, func(q *db.Queries) error {
		refund, err := q.LockConsultationRefund(ctx, id)
		if err != nil {
			return err
		}
		if refund.Status != "pending" {
			return nil
		}
		c, err := q.LockConsultation(ctx, refund.ConsultationID)
		if err != nil {
			return err
		}
		if c.PaymentIntentID == nil || c.Status == "answered" {
			return errors.New("invalid consultation refund")
		}
		operation := "consultation-" + id.String()
		remote, err := s.stripe.FindRefundByOperation(ctx, *c.PaymentIntentID, operation)
		if err != nil {
			return err
		}
		if remote == nil {
			created, err := s.stripe.CreateRefundWithMetadata(ctx, *c.PaymentIntentID, int(c.PriceYen), operation)
			if err != nil {
				return err
			}
			remote = &created
		}
		if remote.ID == "" || remote.Amount != int(c.PriceYen) {
			return errors.New("consultation refund amount mismatch")
		}
		status := "pending"
		switch remote.Status {
		case "succeeded":
			status = "succeeded"
			if err := q.SetConsultationPaymentState(ctx, db.SetConsultationPaymentStateParams{ID: c.ID, PaymentState: "refunded"}); err != nil {
				return err
			}
		case "failed", "canceled":
			status = "failed"
		}
		if err := q.SaveConsultationRefund(ctx, db.SaveConsultationRefundParams{ID: id, Status: status, StripeRefundID: &remote.ID}); err != nil {
			return err
		}
		if status != "succeeded" || c.RequesterID == nil {
			return nil
		}
		notify = true
		return enqueueConsultationRefundNotice(ctx, q, id, c)
	})
	if err == nil && notify {
		s.deliverRefundCompletionNotice(ctx, id)
	}
	return err
}

// 相談返金の自動再試行の上限と間隔（本体 #2495）。failed の返金行1件を1回の試行として数え、
// 合計 consultationRefundMaxAttempts 回まで作り直す。再作成の間隔は最後の失敗から
// 1時間・2時間・4時間・8時間と倍にしていく。上限まで失敗し続けたら運営通知を出す。
// ListFailedConsultationRefunds は、上限（5回）まで失敗した相談を一覧の後ろに回す（差分監査 M-1）。
// 上限到達の相談は作り直さず通知だけなので、先頭に居座ると作り直せる相談が50件の枠から押し出される。
// SQL の 5 は consultationRefundMaxAttempts と同じ値にしておくこと。
const (
	consultationRefundMaxAttempts       = 5
	consultationRefundRetryBaseInterval = time.Hour
)

func consultationRefundRetryDue(failedCount int32, lastFailedAt, now time.Time) bool {
	if failedCount < 1 || failedCount >= consultationRefundMaxAttempts {
		return false
	}
	wait := consultationRefundRetryBaseInterval << (failedCount - 1)
	return !now.Before(lastFailedAt.Add(wait))
}

// recreateFailedConsultationRefunds は、返金が failed のまま refund_pending で止まった相談の
// 返金を作り直す。作り直した行は直後の pending 処理でそのまま実行される。二重返金は、
// 相談行のロック下で「failed 以外の行が無いこと」を再確認してから作ることと、
// pending 行の部分ユニーク索引、返金ごとの操作ID（processConsultationRefund の
// FindRefundByOperation＋冪等キー）で防ぐ。上限まで失敗した分は作り直さず運営通知を出す
// （通知は冪等キーで同じ失敗回数につき1通だけ送られ、送信失敗時は次回に送り直される）。
func (s *Server) recreateFailedConsultationRefunds(ctx context.Context) error {
	rows, err := s.q.ListFailedConsultationRefunds(ctx)
	if err != nil {
		return err
	}
	now := time.Now()
	for _, row := range rows {
		if row.FailedCount >= consultationRefundMaxAttempts {
			msg := mail.Message{
				Subject: "相談の返金が繰り返し失敗しています",
				Text: strings.Join([]string{
					"相談の返金が上限まで失敗し、自動再試行を止めました。手動での確認・再試行が必要です。",
					"相談ID：" + row.ConsultationID.String(),
					"金額：¥" + formatYenNumber(row.PriceYen),
					"失敗回数：" + strconv.Itoa(int(row.FailedCount)) + "回",
					"最後の失敗時刻：" + operatorNoticeTime(row.LastFailedAt),
					"管理画面：" + s.operatorAdminLink(),
				}, "\n"),
			}
			key := "consultation-refund-exhausted-" + row.ConsultationID.String() + "-" + strconv.Itoa(int(row.FailedCount))
			_ = s.notifyOperatorNotice(ctx, msg, key, "consultation_id", row.ConsultationID.String())
			continue
		}
		if !consultationRefundRetryDue(row.FailedCount, row.LastFailedAt, now) {
			continue
		}
		err := s.tx(ctx, func(q *db.Queries) error {
			c, err := q.LockConsultation(ctx, row.ConsultationID)
			if err != nil {
				return err
			}
			if c.Funding != "cash" || c.PaymentState != "refund_pending" || c.Status == "answered" || c.PaymentIntentID == nil {
				return nil
			}
			refunds, err := q.ListConsultationRefunds(ctx, c.ID)
			if err != nil {
				return err
			}
			failed := 0
			for _, r := range refunds {
				if r.Status != "failed" {
					return nil
				}
				failed++
			}
			if failed == 0 || failed >= consultationRefundMaxAttempts {
				return nil
			}
			_, err = q.CreateConsultationRefund(ctx, db.CreateConsultationRefundParams{ID: uuid.New(), ConsultationID: c.ID})
			return err
		})
		if err != nil {
			slog.Error("consultation refund recreate", "consultation", row.ConsultationID, "err", err)
		}
	}
	return nil
}

func (s *Server) settleConsultationRefunds(ctx context.Context) (int, error) {
	if !s.stripe.Configured() {
		return 0, nil
	}
	if err := s.recreateFailedConsultationRefunds(ctx); err != nil {
		return 0, err
	}
	rows, err := s.q.ListPendingConsultationRefunds(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, row := range rows {
		if err := s.processConsultationRefund(ctx, row.ID); err != nil {
			slog.Error("consultation refund", "refund", row.ID, "err", err)
			if err := s.q.TouchConsultationRefund(ctx, row.ID); err != nil {
				return n, err
			}
			continue
		}
		n++
	}
	return n, nil
}
func (s *Server) expireConsultations(ctx context.Context) (int, error) {
	ids, err := s.q.ListConsultationsToExpire(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, id := range ids {
		initial, err := s.q.GetConsultation(ctx, id)
		if err != nil {
			return n, err
		}
		closed := false
		err = s.tx(ctx, func(q *db.Queries) error {
			root, _ := consultationParent(initial)
			if err := q.LockConsultationRoot(ctx, root); err != nil {
				return err
			}
			// 再検索して回答との競合時に古い期限判定を使わない。
			c, err := q.LockConsultation(ctx, id)
			if err != nil {
				return err
			}
			eligible, err := q.ListConsultationsToExpire(ctx)
			if err != nil {
				return err
			}
			found := false
			for _, candidate := range eligible {
				if candidate == id {
					found = true
					break
				}
			}
			if !found {
				return nil
			}
			status := "expired"
			if c.Status == "draft" {
				status = "cancelled"
			}
			c, err = q.CloseConsultation(ctx, db.CloseConsultationParams{ID: id, Status: status})
			if err != nil {
				return err
			}
			if err := s.releaseConsultationFunding(ctx, q, c); err != nil {
				return err
			}
			closed = true
			return nil
		})
		if err != nil {
			return n, err
		}
		if closed {
			n++
			title := "追加相談の期限が過ぎました"
			if _, review := consultationParent(initial); review {
				title = "追加質問の期限が過ぎました"
			}
			s.notifyConsultation(ctx, initial, false, title)
		}
	}
	return n, nil
}
