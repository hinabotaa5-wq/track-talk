package httpx

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/stripe"
	"github.com/jackc/pgx/v5"
)

// supportUnlimited は、動画への返答に回数の上限がない契約（無料相談の提案から成立した1ヶ月プラン）。
// 契約の動画回数は 0（回数を決めない）で保存する。
func supportUnlimited(ct db.CoachingContract) bool {
	return ct.VideoReviews != nil && *ct.VideoReviews == 0
}

func supportRemaining(ct db.CoachingContract, usage db.SupportUsageRow, now time.Time) int32 {
	if supportUnlimited(ct) {
		// 途中で終えた契約は終了の日、それ以外は今日を経過扱いにする。
		return supportUnprovidedAsOf(ct, supportAsOf(ct, now))
	}
	total := int64(ct.CallCount)
	if ct.VideoReviews != nil {
		total += int64(*ct.VideoReviews)
	}
	if total <= 0 {
		return 0
	}
	delivered := int64(usage.VideoAnswered + usage.CallsCompleted)
	return int32(int64(ct.PriceYen) * max(total-delivered, 0) / total)
}

// 未提供分は動画回答1組・実施確認済み通話1回を同じ1単位として計算する。
// 返金額と操作IDを先に確定し、外部返金後に落ちても同額・同一操作で再開する。
func (s *Server) prepareSupportSettlement(ctx context.Context, id uuid.UUID, kind string) error {
	return s.prepareContractSettlement(ctx, id, kind, 1)
}

var errRefundChanged = errors.New("contract or payment changed during refund")

type refundSnapshot struct {
	ct     db.CoachingContract
	pay    db.CoachingPayment
	amount int32
	reason string
}

func (r *refundSnapshot) sameContract(ct db.CoachingContract) bool {
	return ct.FulfillmentState == r.ct.FulfillmentState && ct.Status == r.ct.Status &&
		ct.UpdatedAt.Equal(r.ct.UpdatedAt) && ct.PriceYen == r.ct.PriceYen
}

func (r *refundSnapshot) samePayment(pay db.CoachingPayment) bool {
	return pay.ID == r.pay.ID && pay.AmountYen == r.pay.AmountYen && pay.RefundedYen == r.pay.RefundedYen &&
		pay.UpdatedAt.Equal(r.pay.UpdatedAt) &&
		pay.PaymentIntentID != nil && r.pay.PaymentIntentID != nil && *pay.PaymentIntentID == *r.pay.PaymentIntentID
}

func markContractSettled(ctx context.Context, q *db.Queries, ct db.CoachingContract) error {
	if ct.FulfillmentVersion == 2 {
		return q.MarkInPersonSettled(ctx, ct.ID)
	}
	return q.MarkSupportSettled(ctx, ct.ID)
}

func (s *Server) prepareContractSettlement(ctx context.Context, id uuid.UUID, kind string, version int16) error {
	now := s.now()
	var reconciled *db.CoachingContract
	var before *refundSnapshot
	var capped int32
	// 1回目は返金候補の読み取り。Stripe から戻った後に同じ判定と金額計算をやり直す。
	check := func(q *db.Queries) error {
		if err := q.LockCoachPayouts(ctx); err != nil {
			return err
		}
		ct, err := q.LockConsultationContract(ctx, id)
		if err != nil {
			return err
		}
		if ct.FulfillmentVersion != version {
			if version == 2 {
				return &ticketRuleError{"invalid_in_person", "対面指導の契約を選んでください"}
			}
			return &ticketRuleError{"invalid_support", "大会サポートの契約を選んでください"}
		}
		if before != nil && !before.sameContract(ct) {
			return errRefundChanged
		}
		if ct.FulfillmentState == "refund_pending" {
			return nil
		}
		if kind == "auto" {
			if ct.FulfillmentState != "open" {
				return nil
			}
			list := q.ListSupportSettlements
			if version == 2 {
				list = q.ListInPersonSettlements
			}
			eligible, err := list(ctx)
			if err != nil {
				return err
			}
			found := false
			for _, x := range eligible {
				if x == id {
					found = true
					break
				}
			}
			if !found {
				return nil
			}
		}
		earning, err := q.GetContractEarning(ctx, &ct.ID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err == nil && earning.PayoutID != nil {
			return &ticketRuleError{"payout_recorded", "送金に含めた報酬があります。運営で個別に確認してください"}
		}
		pay, err := q.GetPaidCoachingPayment(ctx, &ct.ID)
		if errors.Is(err, pgx.ErrNoRows) && kind == "auto" && before == nil {
			return markContractSettled(ctx, q, ct)
		}
		if err != nil {
			return err
		}
		pay, err = q.LockPaidCoachingPayment(ctx, pay.ID)
		if err != nil {
			return err
		}
		if pay.MustRefund || pay.ContractID == nil || *pay.ContractID != id {
			return errRefundChanged
		}
		if before != nil && !before.samePayment(pay) {
			return errRefundChanged
		}
		var amount int32
		reason := "support_unprovided"
		if version == 2 {
			usage, err := q.InPersonUsage(ctx, id)
			if err != nil {
				return err
			}
			amount = inPersonRemaining(ct, usage)
			reason = "in_person_unprovided"
			// 手動の残額返金は従来どおり残り日数で計算する。
			if kind == "remaining" {
				if ct.Status != "active" && ct.Status != "suspended" {
					return &ticketRuleError{"conflict", "残りの日数分は、期間中のものだけ返金できます"}
				}
				amount, reason = remainingRefund(ct, pay, now), "admin_remaining"
				if amount <= 0 {
					return &ticketRuleError{"conflict", "残りの日数がありません"}
				}
			}
		} else {
			usage, err := q.SupportUsage(ctx, id)
			if err != nil {
				return err
			}
			amount = supportRemaining(ct, usage, now)
		}
		if kind == "end" {
			// 運営が途中で終えた1ヶ月プラン。解約料は取らず、未経過分を日割りで全額返金する。
			// コーチ都合だけは、経過分も含めて全額を返金する。
			if ct.SupportEndCause == nil {
				return &ticketRuleError{"invalid_support", "終わり方が記録されていません"}
			}
			reason = "support_" + *ct.SupportEndCause
			if *ct.SupportEndCause == supportEndCoachFault {
				amount = pay.AmountYen
			}
			if amount <= 0 {
				if before != nil {
					return errRefundChanged
				}
				if _, err := q.EndSupportWithoutRefund(ctx, ct.ID); err != nil {
					return err
				}
				return markContractSettled(ctx, q, ct)
			}
		}
		if kind == "full" {
			amount = pay.AmountYen
			reason = "support_admin_full"
			if version == 2 {
				reason = "admin_full"
			}
		}
		if version == 1 && kind == "auto" && ct.Status == "active" {
			amount = pay.AmountYen
			reason = "support_no_response"
		}
		if ct.FulfillmentState == "refund_failed" {
			if ct.SupportRefundAmountYen == nil || ct.SupportRefundReason == nil {
				return errRefundChanged
			}
			amount = *ct.SupportRefundAmountYen
			reason = *ct.SupportRefundReason
		}
		if before != nil && (amount != before.amount || reason != before.reason) {
			return errRefundChanged
		}
		if amount <= 0 {
			if kind != "auto" {
				return &ticketRuleError{"nothing_to_refund", "すべて提供済みのため未提供分はありません"}
			}
			return markContractSettled(ctx, q, ct)
		}
		if before == nil {
			before = &refundSnapshot{ct: ct, pay: pay, amount: amount, reason: reason}
			return nil
		}
		if capped <= 0 {
			if err := settleAlreadyRefunded(ctx, q, ct, pay, reason); err != nil {
				return err
			}
			reconciled = &ct
			return nil
		}
		amount = capped
		operation := uuid.New()
		if _, err := q.PrepareSupportRefund(ctx, db.PrepareSupportRefundParams{ID: ct.ID, SupportRefundAmountYen: &amount, SupportRefundAttemptID: &operation, SupportRefundReason: &reason}); err != nil {
			return err
		}
		cancel := q.CancelSupportCalls
		if version == 2 {
			cancel = q.CancelInPersonSessions
		}
		if err := cancel(ctx, ct.ID); err != nil {
			return err
		}
		return q.DeleteUnpaidContractEarning(ctx, &ct.ID)
	}
	if err := s.tx(ctx, check); err != nil || before == nil {
		return err
	}
	var err error
	capped, err = s.capSupportRefund(ctx, before.pay, before.amount)
	if err != nil {
		return err
	}
	err = s.tx(ctx, check)
	if err == nil && reconciled != nil {
		s.alertSupportAlreadyRefunded(ctx, *reconciled)
	}
	return err
}

func (s *Server) processSupportRefund(ctx context.Context, id uuid.UUID) error {
	return s.processContractRefund(ctx, id, 1, "support-")
}

// refund_pending と保存済みの操作IDが返金の予約。外部通信中は送金・契約・支払のロックを持たない。
func (s *Server) processContractRefund(ctx context.Context, id uuid.UUID, version int16, prefix string) error {
	return s.runContractRefund(ctx, id, version, prefix, false)
}

type balanceChanged struct {
	attempt                           uuid.UUID
	saved, refundable, refunded, paid int32
}

func (*balanceChanged) Error() string { return "support refund balance changed" }

func (s *Server) runContractRefund(ctx context.Context, id uuid.UUID, version int16, prefix string, manual bool) error {
	var replacement int32

	if !s.stripe.Configured() {
		return nil
	}
	var before *refundSnapshot
	var result string
	var total int32
	check := func(q *db.Queries) error {
		if err := q.LockCoachPayouts(ctx); err != nil {
			return err
		}
		ct, err := q.LockConsultationContract(ctx, id)
		if err != nil {
			return err
		}
		if ct.FulfillmentVersion != version || ct.FulfillmentState != "refund_pending" {
			if before != nil {
				return errRefundChanged
			}
			return nil
		}
		if ct.SupportRefundAttemptID == nil || ct.SupportRefundAmountYen == nil || ct.SupportRefundReason == nil {
			return errors.New("support refund missing operation")
		}
		pay, err := q.GetPaidCoachingPayment(ctx, &id)
		if err != nil {
			return err
		}
		pay, err = q.LockPaidCoachingPayment(ctx, pay.ID)
		if err != nil {
			return err
		}
		if pay.PaymentIntentID == nil || pay.MustRefund || pay.ContractID == nil || *pay.ContractID != id || *ct.SupportRefundAmountYen <= 0 || *ct.SupportRefundAmountYen > pay.AmountYen {
			return errRefundChanged
		}
		earning, err := q.GetContractEarning(ctx, &id)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if earning.PayoutID != nil {
			return errRefundChanged
		}
		if before == nil {
			before = &refundSnapshot{ct: ct, pay: pay, amount: *ct.SupportRefundAmountYen, reason: *ct.SupportRefundReason}
			return nil
		}
		if !before.sameContract(ct) || !before.samePayment(pay) ||
			*ct.SupportRefundAttemptID != *before.ct.SupportRefundAttemptID ||
			*ct.SupportRefundAmountYen != before.amount || *ct.SupportRefundReason != before.reason {
			return errRefundChanged
		}
		switch result {
		case "reconcile":
			if replacement == 0 {
				return settleAlreadyRefunded(ctx, q, ct, pay, before.reason)
			}
			next := uuid.New()
			_, err := q.PrepareSupportRefund(ctx, db.PrepareSupportRefundParams{ID: id, SupportRefundAmountYen: &replacement, SupportRefundReason: &before.reason, SupportRefundAttemptID: &next})
			return err
		case "failed", "canceled":
			return q.FailSupportRefund(ctx, id)
		case "succeeded":
			if _, err := q.RecordCoachingRefund(ctx, db.RecordCoachingRefundParams{ID: pay.ID, RefundedYen: total, RefundReason: before.reason}); err != nil {
				return err
			}
			if err := q.DeleteUnpaidContractEarning(ctx, &id); err != nil {
				return err
			}
			return markContractSettled(ctx, q, ct)
		}
		return nil
	}
	if err := s.tx(ctx, check); err != nil || before == nil {
		return err
	}
	operation := prefix + before.ct.SupportRefundAttemptID.String()
	intent := *before.pay.PaymentIntentID
	refunds, err := s.stripe.ListPaymentIntentRefunds(ctx, intent)
	s.alertPendingRefunds(ctx, before.pay, refunds)
	if err != nil {
		return fmt.Errorf("%w: %w", errStripe, err)
	}
	var remote *stripe.Refund
	for i := range refunds {
		if refunds[i].Metadata["ticket_refund_id"] == operation {
			remote = &refunds[i]
			break
		}
	}
	if remote == nil {
		// 予約後に別の返金が進んでも、金額・操作IDを独断で変えない。残額不足は照合対象とする。
		total, err := stripeRefundedTotal(refunds, before.pay.AmountYen)
		if err != nil {
			return err
		}
		if before.amount > before.pay.AmountYen-total {
			if !manual {
				return &balanceChanged{attempt: *before.ct.SupportRefundAttemptID, saved: before.amount, refundable: before.pay.AmountYen - total, refunded: total, paid: before.pay.AmountYen}
			}
			result = "reconcile"
			replacement = before.pay.AmountYen - total
			if err := s.tx(ctx, check); err != nil {
				return err
			}
			if replacement == 0 {
				s.alertSupportAlreadyRefunded(ctx, before.ct)
				return nil
			}
			return s.processContractRefund(ctx, id, version, prefix)
		}

		// 検索中に他の処理が確定していないか再確認。同時作成時も同じ冪等キーを使う。
		if err := s.tx(ctx, check); err != nil {
			return err
		}
		created, err := s.stripe.CreateRefundWithMetadata(ctx, intent, int(before.amount), operation)
		if err != nil {
			return fmt.Errorf("%w: %w", errStripe, err)
		}
		remote = &created
	}
	if remote.ID == "" || remote.Amount != int(before.amount) {
		return errors.New("support refund amount mismatch")
	}
	result = remote.Status
	if result == "succeeded" {
		total, err = s.confirmedSupportTotal(ctx, before.pay, *remote)
		if err != nil {
			return err
		}
	}
	if err := s.tx(ctx, check); err != nil {
		return err
	}
	// 対面指導の手動返金だけは、従来どおり当事者にも知らせる。残額ゼロ時は運営通知のみ。
	if version == 2 && result == "succeeded" && (before.reason == "admin_full" || before.reason == "admin_remaining") {
		s.notifyContractRefund(ctx, before.ct)
	}
	return nil
}

// 結果待ちと失敗は次の巡回の末尾へ送る。50件の上限を超えても後続を止めない。
func (s *Server) settleContracts(ctx context.Context, version int16) (int, error) {
	list, process := s.q.ListSupportSettlements, s.processSupportRefund
	if version == 2 {
		list, process = s.q.ListInPersonSettlements, s.processInPersonRefund
	}
	ids, err := list(ctx)
	if err != nil {
		return 0, err
	}
	settled, failed := 0, 0
	for _, id := range ids {
		err := s.prepareContractSettlement(ctx, id, "auto", version)
		if err == nil {
			err = process(ctx, id)
		}
		if ctx.Err() != nil {
			return settled, ctx.Err()
		}
		// この時点でまだ対象なら再試行。updated_at は精算開始時刻ではなく巡回順。
		tag, rotateErr := s.pool.Exec(ctx, `UPDATE coaching_contracts SET updated_at=clock_timestamp()
 WHERE id=$1 AND fulfillment_version=$2 AND fulfillment_state IN ('open','refund_pending')`, id, version)
		if rotateErr != nil {
			return settled, rotateErr
		}
		if err != nil {
			var change *balanceChanged
			if errors.As(err, &change) {
				key := fmt.Sprintf("support-balance-%s-%s-%d-%d", id, change.attempt, change.saved, change.refundable)
				body := fmt.Sprintf("返金履歴を確認し、管理画面から返金を再実行してください。契約: %s\n保存済み返金額: %d円\n返金可能残額: %d円\n既返金合計: %d円\n支払額: %d円", id, change.saved, change.refundable, change.refunded, change.paid)
				s.alertOps(ctx, "継続プランの返金残額が変わりました", body, key)
				continue
			}
			if errors.Is(err, errRefundChanged) || errors.Is(err, errExternalRefundPending) || errors.Is(err, errRefundListPending) {
				continue
			}
			slog.Error("contract settlement", "contract", id, "err", err)
			failed++
			continue
		}
		if tag.RowsAffected() == 0 {
			ct, err := s.q.GetCoachingContract(ctx, id)
			if err != nil {
				return settled, err
			}
			if ct.FulfillmentState == "settled" {
				settled++
			} else if ct.FulfillmentState == "refund_failed" {
				failed++
			}
		}
	}
	if failed > 0 {
		return settled, fmt.Errorf("%d contract settlements failed", failed)
	}
	return settled, nil
}

func (s *Server) adminRefundSupport(w http.ResponseWriter, r *http.Request, id uuid.UUID, kind string, inPerson bool) {
	prepare, version, prefix := s.prepareSupportSettlement, int16(1), "support-"
	if inPerson {
		prepare, version, prefix = s.prepareInPersonSettlement, 2, "in-person-"
	}
	if err := prepare(r.Context(), id, kind); err != nil {
		writeCheckoutError(w, err)
		return
	}
	if err := s.runContractRefund(r.Context(), id, version, prefix, true); err != nil {
		slog.Error("support refund", "contract", id, "err", err)
	}
	ct, err := s.q.GetCoachingContract(r.Context(), id)
	if err != nil {
		MapDBError(w, err)
		return
	}
	out := s.contractJSON(ct)
	out["refund_amount_yen"] = ct.SupportRefundAmountYen
	if err := s.attachPayment(r.Context(), out, id); err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, 200, map[string]any{"contract": out, "payment": out["payment"]})
}
