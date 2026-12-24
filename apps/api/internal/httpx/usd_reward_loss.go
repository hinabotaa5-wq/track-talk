package httpx

import (
	"context"
	"errors"
	"log/slog"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/coachreward"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/jackc/pgx/v5"
)

type usdRewardEvent struct {
	key, order, payment, unit, kind string
	cash                            int64
}

func logRewardLoss(order, unit, reason string) {
	slog.Warn("USD reward adjustment", "event", "usd_reward_adjustment", "order", order, "unit", unit, "reason", reason)
}

// Persist the source independently of the calculation. A failed adjustment
// can be replayed, and must not poison the refund/dispute transaction.
func recordUSDRewardEvent(ctx context.Context, tx pgx.Tx, e usdRewardEvent) {
	sp, err := tx.Begin(ctx)
	if err != nil {
		logRewardLoss(e.order, e.unit, "savepoint_error")
		return
	}
	defer func() { _ = sp.Rollback(ctx) }()
	if e.payment != "" {
		err = sp.QueryRow(ctx, `SELECT min(order_id) FROM order_records WHERE currency='USD' AND payment_id=$1 HAVING count(*)=1`, e.payment).Scan(&e.order)
		if err != nil {
			logRewardLoss(e.order, e.unit, "order_unavailable")
			return
		}
	}
	if err = lockRewardOrder(ctx, sp, e.order); err != nil {
		logRewardLoss(e.order, e.unit, "lock_error")
		return
	}
	// A webhook may precede local finalization. A matching outstanding
	// execution has no unambiguous unit until the Stripe ID is committed.
	if e.kind == "refund" {
		var pending bool
		err = sp.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM fraud_refund_executions x JOIN commerce_units u
    ON x.order_id=u.order_id AND x.refund_event_id='usd-refund:'||u.unit_id
    WHERE x.order_id=$1 AND x.cash_minor=$2 AND u.state='refund_approved_awaiting_execution')`, e.order, e.cash).Scan(&pending)
		if err != nil {
			logRewardLoss(e.order, "", "lookup_error")
			return
		}
		if pending {
			e.kind = "review"
		}
	}
	// A won dispute takes precedence over out-of-order loss notifications.
	// Finalization supersedes an early webhook, but must never reactivate
	// a failed refund already linked to a unit.
	_, err = sp.Exec(ctx, `INSERT INTO usd_reward_events(event_key,order_id,unit_id,kind,cash_minor)
 VALUES($1,$2,$3,$4,$5) ON CONFLICT(event_key) DO UPDATE
 SET kind=excluded.kind,unit_id=excluded.unit_id,cash_minor=excluded.cash_minor
 WHERE usd_reward_events.order_id=excluded.order_id AND
 ((excluded.kind='won' AND usd_reward_events.kind IN ('lost','review')) OR
 (excluded.kind='unit' AND usd_reward_events.kind IN ('refund','review') AND usd_reward_events.unit_id=''))`, e.key, e.order, e.unit, e.kind, e.cash)
	if err != nil || sp.Commit(ctx) != nil {
		logRewardLoss(e.order, e.unit, "event_error")
		return
	}
	if e.kind == "review" {
		logRewardLoss(e.order, e.unit, "manual_review")
	}
	recalculateUSDRewardEvent(ctx, tx, e.order, e.unit)
}

// revertFailedUSDRewardEvent は、減額の元になった返金が後から失敗・取り消しに
// なったとき、その返金の記録を計算から外して報酬を合わせ直す（#2446）。
// アプリ内返金は Stripe の返金が pending の段階で確定（finalizeUSDUnitRefund）し、
// その時点で単位の記録（kind='unit'）を書いて報酬を減らすため、失敗の知らせで戻す。
// 記録は消さず kind='review'（計算に入らない）へ変える。単位・取引記録の状態は
// 返金済みのまま残るので、手動確認のため refund_failed を記録する。
// 送金済み報酬は従来どおり凍結され、ここでは動かない（reconcileUSDRewards の t.sent）。
// 再送・日次照合で何度呼ばれても同じ結果になり、計算の失敗も次の呼び出しでやり直せる。
func revertFailedUSDRewardEvent(ctx context.Context, tx pgx.Tx, refundID string) {
	if refundID == "" {
		return
	}
	key := "refund:" + refundID
	sp, err := tx.Begin(ctx)
	if err != nil {
		logRewardLoss("", "", "savepoint_error")
		return
	}
	defer func() { _ = sp.Rollback(ctx) }()
	var order, unit string
	err = sp.QueryRow(ctx, `SELECT order_id,unit_id FROM usd_reward_events WHERE event_key=$1`, key).Scan(&order, &unit)
	if errors.Is(err, pgx.ErrNoRows) {
		return
	}
	if err != nil {
		logRewardLoss("", "", "lookup_error")
		return
	}
	if err = lockRewardOrder(ctx, sp, order); err != nil {
		logRewardLoss(order, unit, "lock_error")
		return
	}
	tag, err := sp.Exec(ctx, `UPDATE usd_reward_events SET kind='review' WHERE event_key=$1 AND kind IN ('unit','refund')`, key)
	if err != nil || sp.Commit(ctx) != nil {
		logRewardLoss(order, unit, "event_error")
		return
	}
	if tag.RowsAffected() > 0 {
		logRewardLoss(order, unit, "refund_failed")
	}
	recalculateUSDRewardEvent(ctx, tx, order, unit)
}

func recalculateUSDRewardEvent(ctx context.Context, tx pgx.Tx, order, unit string) {
	calc, err := tx.Begin(ctx)
	if err == nil {
		defer func() { _ = calc.Rollback(ctx) }()
		err = reconcileUSDRewards(ctx, calc, order, unit)
		if err == nil {
			err = calc.Commit(ctx)
		}
	}
	if err != nil {
		logRewardLoss(order, unit, "adjustment_error")
	}
}

func lockRewardOrder(ctx context.Context, tx pgx.Tx, order string) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('usd-reward:'||$1,0))`, order)
	return err
}

type rewardLoss struct {
	id         uuid.UUID
	unit       string
	unitRefund bool
	applied    int64
	sent       bool
}

// Compute cumulative targets from original amounts, rounding only once.
// A unit refund always returns that entire unit, including its own tax.
func reconcileUSDRewards(ctx context.Context, tx pgx.Tx, order, unit string) error {
	var paid, tax, external, units int64
	var full bool
	// 失敗した単位返金（#2446）: 確定後に Stripe 返金が失敗し、単位の記録を review へ
	// 変えたもの（unit_id 付きの review は単位返金の失敗だけが作る）。この単位は
	// 状態が返金済みのままでも返金扱いにせず、注文の全額返金の判定にも使わない。
	err := tx.QueryRow(ctx, `SELECT o.charged_minor,o.tax_minor,o.status='refunded' AND NOT EXISTS(SELECT 1 FROM usd_reward_events f
  WHERE f.order_id=o.order_id AND f.kind='review' AND f.unit_id<>'' AND f.event_key LIKE 'refund:%'),
 COALESCE(sum(e.cash_minor) FILTER(WHERE e.kind IN ('refund','lost')),0) +
 COALESCE((SELECT sum(d.amount_minor) FROM fraud_disputes d
  WHERE d.payment_intent_id=o.payment_id AND d.currency='USD' AND d.status='lost'
    AND d.reason IN ('fraudulent','unauthorized')
    AND NOT EXISTS (SELECT 1 FROM usd_reward_events seen WHERE seen.event_key='dispute:'||d.dispute_id)),0),
 COALESCE(sum(e.cash_minor) FILTER(WHERE e.kind='unit'),0)
 FROM order_records o LEFT JOIN usd_reward_events e USING(order_id)
 WHERE o.order_id=$1 AND o.currency='USD' GROUP BY o.order_id`, order).Scan(&paid, &tax, &full, &external, &units)
	if errors.Is(err, pgx.ErrNoRows) {
		logRewardLoss(order, unit, "order_unavailable")
		return nil
	}
	if err != nil {
		return err
	}
	if external > 0 && external+units < paid && tax > 0 {
		logRewardLoss(order, "", "tax_review")
	}
	rows, err := tx.Query(ctx, `SELECT r.id,r.unit_id,
 EXISTS(SELECT 1 FROM usd_reward_events e WHERE e.order_id=r.order_id AND e.unit_id=r.unit_id AND e.kind='unit')
 OR (EXISTS(SELECT 1 FROM commerce_units u WHERE u.order_id=r.order_id AND u.unit_id=r.unit_id AND u.refund_state='refunded')
  AND NOT EXISTS(SELECT 1 FROM usd_reward_events f WHERE f.order_id=r.order_id AND f.unit_id=r.unit_id
    AND f.kind='review' AND f.event_key LIKE 'refund:%')),
 COALESCE(a.applied_minor,0),r.status='paid' OR (r.remittance_id IS NOT NULL AND
 NOT EXISTS(SELECT 1 FROM coach_remittances m WHERE m.id=r.remittance_id AND m.status IN ('pending','failed')))
 FROM coach_reward_records r LEFT JOIN usd_reward_adjustments a ON a.reward_id=r.id
 WHERE r.order_id=$1 AND r.base_currency='USD' ORDER BY r.id FOR UPDATE OF r`, order)
	if err != nil {
		return err
	}
	targets, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (rewardLoss, error) {
		var l rewardLoss
		err := row.Scan(&l.id, &l.unit, &l.unitRefund, &l.applied, &l.sent)
		return l, err
	})
	if err != nil {
		return err
	}
	found := false
	q := db.New(tx)
	for _, t := range targets {
		if unit == "" || unit == t.unit {
			found = true
		}
		numerator, denominator := external, paid
		switch {
		case full || t.unitRefund || (paid > 0 && external+units >= paid):
			numerator, denominator = 1, 1
		case tax > 0 || paid == 0:
			numerator, denominator = 0, 1
		}
		if numerator == 0 && t.applied == 0 && !t.sent {
			continue
		}
		r, err := q.GetCoachRewardRecord(ctx, t.id)
		if err != nil {
			return err
		}
		if r.RewardAmountMinor == 0 {
			logRewardLoss(order, t.unit, "zero_reward")
			continue
		}
		money := func(n int64) coachreward.Money { return coachreward.Money{Currency: "USD", Amount: n} }
		c, err := coachreward.CancelForQuality(money(r.RewardAmountMinor), money(numerator), money(denominator), money(0))
		if err != nil {
			return err
		}
		manual := r.CancellationMinor - t.applied
		if manual < 0 {
			return errRewardConflict
		}
		target := min(c.Cancelled.Amount, r.RewardAmountMinor-manual)
		recovery := t.sent && target != t.applied
		if r.RemittanceID != nil && !t.sent && target != t.applied {
			logRewardLoss(order, t.unit, "remittance_changed")
		}
		if recovery {
			logRewardLoss(order, t.unit, "sent_review")
		}
		if t.sent {
			target = t.applied
		}
		if target != t.applied {
			total := manual + target
			status := "partially_cancelled"
			if total == 0 {
				status = "accrued"
			} else if total == r.RewardAmountMinor {
				status = "cancelled"
			}
			_, err = q.UpdateCoachRewardCancellation(ctx, db.UpdateCoachRewardCancellationParams{
				ID: t.id, Status: status, CancellationMinor: total, OffsetMinor: r.OffsetMinor})
			if err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `INSERT INTO usd_reward_adjustments(reward_id,applied_minor,recovery_required)
   VALUES($1,$2,$3) ON CONFLICT(reward_id) DO UPDATE SET applied_minor=excluded.applied_minor,
   recovery_required=excluded.recovery_required,updated_at=now()`, t.id, target, recovery)
		if err != nil {
			return err
		}
	}
	if !found {
		logRewardLoss(order, unit, "missing_reward")
	}
	return nil
}

// Lock the linked rows through send and completion, including retries.
func checkUSDRemittance(ctx context.Context, tx pgx.Tx, rem db.CoachRemittance) error {
	var ok bool
	err := tx.QueryRow(ctx, `SELECT COALESCE(bool_and(base_currency='USD' AND coach_id=$2 AND
 status IN ('accrued','partially_cancelled') AND reward_amount_minor>cancellation_minor+offset_minor)
 AND sum(reward_amount_minor-cancellation_minor-offset_minor)=$3::bigint,false)
 FROM (SELECT * FROM coach_reward_records WHERE remittance_id=$1 ORDER BY id FOR UPDATE) r`,
		rem.ID, rem.CoachID, rem.AmountMinor).Scan(&ok)
	if err != nil {
		return err
	}
	if !ok {
		return errRewardConflict
	}
	return nil
}
