package db

// #2088 紹介両方20%OFF の手書きクエリ（sqlc 生成物の外に置く）。
// grant 台帳・相殺・初回購入判定・有効化はここに集約する。

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ReferralDiscountReason は紹介コード割引が使えない理由（空なら使える）。
// invalid / self / already_counted / not_first_purchase
func (q *Queries) ReferralDiscountEligibility(ctx context.Context, buyer uuid.UUID, code string) (referrer uuid.UUID, reason string, err error) {
	var owner *uuid.UUID
	var closed bool
	err = q.db.QueryRow(ctx, `SELECT owner_id, closed_at IS NOT NULL FROM coaching_referral_codes WHERE code=$1`, code).Scan(&owner, &closed)
	if err == pgx.ErrNoRows || owner == nil || closed {
		return uuid.Nil, "invalid", nil
	}
	if err != nil {
		return uuid.Nil, "", err
	}
	if *owner == buyer {
		return *owner, "self", nil
	}
	var counted bool
	if err := q.db.QueryRow(ctx, `SELECT EXISTS(SELECT FROM coaching_referral_counts WHERE referrer_id=$1 AND buyer_id=$2 AND canceled_at IS NULL)
		OR EXISTS(SELECT FROM commerce_referral_counts WHERE referrer_id=$1 AND referee_id=$2 AND status<>'dissolved')
		OR EXISTS(SELECT FROM referral_grants WHERE referrer_id=$1 AND buyer_id=$2 AND canceled_at IS NULL)`,
		*owner, buyer).Scan(&counted); err != nil {
		return uuid.Nil, "", err
	}
	if counted {
		return *owner, "already_counted", nil
	}
	first, err := q.IsFirstPurchase(ctx, buyer)
	if err != nil {
		return uuid.Nil, "", err
	}
	if !first {
		return *owner, "not_first_purchase", nil
	}
	return *owner, "", nil
}

// IsFirstPurchase は初回購入か（JPY/USD合算）。履行前全額返金で終了した
// 申込みだけなら初回に戻る。部分返金・履行後返金は初回を消費する。
// JPY のカード払いは返却まで仮押さえ（captured_at が空）なので、仮押さえ中
// （status='authorized'）の支払いも数える（#2485）。失効・取消しで canceled になれば外れ、初回に戻る。
// USD の紹介コード注文は、まだ生きている checkout（GetOwnedUSDCheckout の expired と同じ定義の反対）だけを数える。
// 支払い画面を作れずに確保期限を過ぎた checkout は閉じられないまま残るため（#2153）。
func (q *Queries) IsFirstPurchase(ctx context.Context, buyer uuid.UUID) (bool, error) {
	var exists bool
	err := q.db.QueryRow(ctx, `SELECT
		EXISTS(SELECT FROM review_payments p JOIN review_requests r ON r.id=p.request_id
			WHERE p.payer_id=$1 AND (p.captured_at IS NOT NULL OR p.status='authorized')
			  AND NOT (p.status='refunded' AND r.returned_at IS NULL))
		OR EXISTS(SELECT FROM review_requests r
			WHERE r.requester_id=$1 AND r.coupon_discount_yen>=r.base_price_yen AND r.base_price_yen>0
			  AND r.status NOT IN ('awaiting_payment','expired')
			  AND NOT EXISTS(SELECT FROM review_payments p WHERE p.request_id=r.id AND p.captured_at IS NOT NULL))
		OR EXISTS(SELECT FROM commerce_orders o
			WHERE o.user_id=$1 AND o.paid_at IS NOT NULL AND NOT o.is_test
			  AND NOT (o.state='canceled_refunded' AND o.provision_completed_at IS NULL))
		OR EXISTS(SELECT FROM review_requests r
			WHERE r.requester_id=$1 AND r.discount_kind='referral_code'
			  AND r.status NOT IN ('expired')
			  AND NOT EXISTS(SELECT FROM review_payments p
				WHERE p.request_id=r.id AND p.status='refunded' AND r.returned_at IS NULL))
		OR EXISTS(SELECT FROM commerce_us_checkouts c JOIN commerce_orders o ON o.order_id=c.order_id
			WHERE o.user_id=$1 AND c.discount_kind='referral_code' AND c.closed_at IS NULL
			  AND NOT (c.checkout_id IS NULL AND c.reserved_until <= now()))`,
		buyer).Scan(&exists)
	return !exists, err
}

// ReferralOffsetBalance は相殺残高（通貨ごと）。
func (q *Queries) ReferralOffsetBalance(ctx context.Context, owner uuid.UUID, currency string) (int64, error) {
	var bal int64
	err := q.db.QueryRow(ctx, `SELECT COALESCE((SELECT balance_minor FROM referral_offsets WHERE owner_id=$1 AND currency=$2),0)`,
		owner, currency).Scan(&bal)
	return bal, err
}

// ReferralOffsetApply は相殺残高を冪等に増減する（source で二重防止）。
func (q *Queries) ReferralOffsetApply(ctx context.Context, owner uuid.UUID, currency string, delta int64, kind, source string) (int64, error) {
	var bal int64
	err := q.db.QueryRow(ctx, `SELECT referral_offset_apply($1,$2,$3,$4,$5)`, owner, currency, delta, kind, source).Scan(&bal)
	return bal, err
}

// CreateDomesticReferralGrant は capture 時に pending クーポン＋grant を作る。
// 同じ支払いの再送・同じ友達の再カウントでは作らない（created=false）。
func (q *Queries) CreateDomesticReferralGrant(ctx context.Context, referrer, buyer, paymentID uuid.UUID) (bool, error) {
	couponID := uuid.New()
	var id *uuid.UUID
	err := q.db.QueryRow(ctx, `WITH c AS (
			INSERT INTO coaching_coupons(id, owner_id, source, amount_yen, discount_percent, status, expires_at)
			VALUES ($1,$2,'referral',0,20,'pending', now()+interval '100 years') RETURNING id)
		INSERT INTO referral_grants(referrer_id, buyer_id, currency, source_kind, source_id,
			review_request_id, review_payment_id, coaching_coupon_id)
		SELECT $2,$3,'JPY','domestic_payment','payment:'||$4::text,(SELECT request_id FROM review_payments WHERE id=$4::uuid),$4::uuid,id FROM c
		ON CONFLICT DO NOTHING RETURNING id`,
		couponID, referrer, buyer, paymentID).Scan(&id)
	if err == pgx.ErrNoRows {
		// 競合で grant を作れなかったら、作りかけのクーポンを消す。
		_, derr := q.db.Exec(ctx, `DELETE FROM coaching_coupons WHERE id=$1 AND status='pending'
			AND NOT EXISTS(SELECT FROM referral_grants WHERE coaching_coupon_id=$1)`, couponID)
		return false, derr
	}
	return err == nil, err
}

// CreateUSDReferralGrant は USD capture（支払い成立）時に pending クーポン＋grant を作る。
func (q *Queries) CreateUSDReferralGrant(ctx context.Context, referrer, buyer uuid.UUID, orderID string) (bool, error) {
	couponID := "referral20:" + orderID
	var id *uuid.UUID
	err := q.db.QueryRow(ctx, `WITH c AS (
			INSERT INTO commerce_coupons(coupon_id, owner_id, pair_key, currency, face_minor,
				min_price_minor, discount_percent, expiry_months, balance_minor, status,
				issued_at, available_at, expires_at)
			VALUES ($1,$2,NULL,'USD',0,0,20,6,0,'pending',now(),NULL,NULL)
			ON CONFLICT DO NOTHING RETURNING coupon_id)
		INSERT INTO referral_grants(referrer_id, buyer_id, currency, source_kind, source_id,
			order_id, commerce_coupon_id)
		SELECT $2,$3,'USD','usd_order','order:'||$4,$4,coupon_id FROM c
		ON CONFLICT DO NOTHING RETURNING id`,
		couponID, referrer, buyer, orderID).Scan(&id)
	if err == pgx.ErrNoRows {
		return false, nil
	}
	return err == nil, err
}

// ActivateDueReferralGrants は履行完了（返却済み／提供完了）した pending を
// available 化する（#2142: 回答期限48時間の経過は待たない）。期限は有効化から6か月。
// owner が非ゼロならその紹介者分だけ（読み取り・使用時点の追いつき）。
func (q *Queries) ActivateDueReferralGrants(ctx context.Context, owner uuid.UUID) ([]uuid.UUID, error) {
	var ownerArg any
	if owner != uuid.Nil {
		ownerArg = owner
	}
	rows, err := q.db.Query(ctx, `
		WITH due AS (
			SELECT g.id, g.referrer_id, g.coaching_coupon_id, g.commerce_coupon_id
			FROM referral_grants g
			LEFT JOIN review_requests r
				ON r.id = COALESCE(g.review_request_id,
					CASE WHEN g.order_id ~ '^[0-9a-f-]{36}$' THEN g.order_id::uuid END)
			LEFT JOIN commerce_orders o ON o.order_id = g.order_id
			WHERE g.status='pending' AND g.canceled_at IS NULL AND g.cancel_pending_at IS NULL
			  AND ($1::uuid IS NULL OR g.referrer_id=$1)
			  AND (r.returned_at IS NOT NULL OR o.provision_completed_at IS NOT NULL)
			FOR UPDATE OF g SKIP LOCKED
		), act AS (
			UPDATE referral_grants g SET status='available', available_at=now(), updated_at=now()
			FROM due WHERE g.id=due.id RETURNING g.id, g.referrer_id, g.coaching_coupon_id, g.commerce_coupon_id
		), dc AS (
			UPDATE coaching_coupons c SET status='unused', granted_at=now(),
				expires_at=now()+interval '6 months'
			FROM act WHERE c.id=act.coaching_coupon_id AND c.status='pending' RETURNING c.id
		), uc AS (
			UPDATE commerce_coupons c SET status='available', available_at=now(),
				expires_at=now()+interval '6 months', updated_at=now()
			FROM act WHERE c.coupon_id=act.commerce_coupon_id AND c.status='pending' RETURNING c.coupon_id
		)
		SELECT referrer_id FROM act`, ownerArg)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []uuid.UUID
	for rows.Next() {
		var id *uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		if id != nil {
			out = append(out, *id)
		}
	}
	return out, rows.Err()
}

// CancelReferralGrantBySource は返金・チャージバックで grant を取り消す。
func (q *Queries) CancelReferralGrantBySource(ctx context.Context, sourceID, reason string) error {
	_, err := q.db.Exec(ctx, `SELECT referral_cancel_grant(id,$2) FROM referral_grants
		WHERE source_id=$1 AND canceled_at IS NULL`, sourceID, reason)
	return err
}

// RestoreReferralGrantsByPaymentIntent はチャージバック勝ちで戻す。
func (q *Queries) RestoreReferralGrantsByPaymentIntent(ctx context.Context, intent string) error {
	_, err := q.db.Exec(ctx, `SELECT referral_restore_grant(g.id) FROM referral_grants g
		JOIN review_payments p ON p.id=g.review_payment_id
		WHERE p.payment_intent_id=$1 AND g.chargeback_canceled_at IS NOT NULL`, intent)
	if err != nil {
		return err
	}
	_, err = q.db.Exec(ctx, `SELECT referral_restore_grant(g.id) FROM referral_grants g
		JOIN order_records r ON r.order_id=g.order_id
		WHERE r.payment_id=$1 AND g.chargeback_canceled_at IS NOT NULL`, intent)
	return err
}

// ReferralGrantCounts は進捗表示用（pending/available/相殺）。
func (q *Queries) ReferralGrantCounts(ctx context.Context, owner uuid.UUID) (pending, available int, offsetJPY, offsetUSD int64, err error) {
	err = q.db.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM referral_grants WHERE referrer_id=$1 AND status='pending'),
		(SELECT count(*) FROM referral_grants WHERE referrer_id=$1 AND status='available'),
		COALESCE((SELECT balance_minor FROM referral_offsets WHERE owner_id=$1 AND currency='JPY'),0),
		COALESCE((SELECT balance_minor FROM referral_offsets WHERE owner_id=$1 AND currency='USD'),0)`,
		owner).Scan(&pending, &available, &offsetJPY, &offsetUSD)
	return
}

// SetReviewDiscountSnapshot は依頼の割引種別・率・額・相殺・帰属を記録する。
func (q *Queries) SetReviewDiscountSnapshot(ctx context.Context, requestID uuid.UUID, kind string, percent *int16, gross, offset int32, referrer *uuid.UUID, code *string) error {
	_, err := q.db.Exec(ctx, `UPDATE review_requests SET discount_kind=$2,
		discount_percent_snapshot=$3, discount_gross_yen=$4, offset_applied_yen=$5,
		referral_referrer_id=$6, referral_code_snapshot=$7 WHERE id=$1`,
		requestID, kind, percent, gross, offset, referrer, code)
	return err
}

// ReviewDiscountSnapshot は依頼の割引スナップショットを読む。
func (q *Queries) ReviewDiscountSnapshot(ctx context.Context, requestID uuid.UUID) (kind *string, percent *int16, gross, offset int32, referrer *uuid.UUID, code *string, err error) {
	err = q.db.QueryRow(ctx, `SELECT discount_kind, discount_percent_snapshot, discount_gross_yen,
		offset_applied_yen, referral_referrer_id, referral_code_snapshot
		FROM review_requests WHERE id=$1`, requestID).Scan(&kind, &percent, &gross, &offset, &referrer, &code)
	if err == pgx.ErrNoRows {
		return nil, nil, 0, 0, nil, nil, nil
	}
	return
}

// SetUSDCheckoutDiscountSnapshot は USD 注文の割引スナップショットを記録する。
func (q *Queries) SetUSDCheckoutDiscountSnapshot(ctx context.Context, orderID, kind string, percent *int16, gross, offset int64, referrer *uuid.UUID) error {
	_, err := q.db.Exec(ctx, `UPDATE commerce_us_checkouts SET discount_kind=$2,
		discount_percent_snapshot=$3, discount_gross_cents=$4, offset_applied_cents=$5,
		referral_referrer_id=$6 WHERE order_id=$1`,
		orderID, kind, percent, gross, offset, referrer)
	return err
}

// USDCheckoutDiscountSnapshot は USD 注文の割引スナップショットを読む。
func (q *Queries) USDCheckoutDiscountSnapshot(ctx context.Context, orderID string) (kind *string, percent *int16, gross, offset int64, referrer *uuid.UUID, err error) {
	err = q.db.QueryRow(ctx, `SELECT discount_kind, discount_percent_snapshot, discount_gross_cents,
		offset_applied_cents, referral_referrer_id FROM commerce_us_checkouts WHERE order_id=$1`,
		orderID).Scan(&kind, &percent, &gross, &offset, &referrer)
	if err == pgx.ErrNoRows {
		return nil, nil, 0, 0, nil, nil
	}
	return
}

var _ = time.Now

// InsertReferralCount は紹介カウントを1件入れる（重複は無操作で false）。
func (q *Queries) InsertReferralCount(ctx context.Context, referrer, buyer, paymentID uuid.UUID, code string) (bool, error) {
	tag, err := q.db.Exec(ctx, `INSERT INTO coaching_referral_counts(referrer_id, buyer_id, review_payment_id, referral_code)
		VALUES ($1,$2,$3,$4) ON CONFLICT DO NOTHING`, referrer, buyer, paymentID, code)
	return err == nil && tag.RowsAffected() > 0, err
}

// ReferralCodeOwner はコードの所有者（終了済みは nil）。
func (q *Queries) ReferralCodeOwner(ctx context.Context, code string) (*uuid.UUID, error) {
	var owner *uuid.UUID
	err := q.db.QueryRow(ctx, `SELECT owner_id FROM coaching_referral_codes WHERE code=$1 AND closed_at IS NULL`, code).Scan(&owner)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	return owner, err
}

// PendingCoachingCoupons は pending クーポン一覧（クーポン画面用）。
func (q *Queries) PendingCoachingCoupons(ctx context.Context, owner uuid.UUID) ([]CoachingCoupon, error) {
	rows, err := q.db.Query(ctx, `SELECT id, owner_id, source, amount_yen, status, request_id,
		granted_at, expires_at, reserved_at, used_at, ended_at, discount_percent
		FROM coaching_coupons WHERE owner_id=$1 AND status='pending' ORDER BY granted_at, id`, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CoachingCoupon
	for rows.Next() {
		var c CoachingCoupon
		if err := rows.Scan(&c.ID, &c.OwnerID, &c.Source, &c.AmountYen, &c.Status, &c.RequestID,
			&c.GrantedAt, &c.ExpiresAt, &c.ReservedAt, &c.UsedAt, &c.EndedAt, &c.DiscountPercent); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// AdminReferralGrants は管理画面用の grant 一覧。
func (q *Queries) AdminReferralGrants(ctx context.Context) ([]map[string]any, error) {
	rows, err := q.db.Query(ctx, `SELECT id, referrer_id, buyer_id, currency, discount_percent,
		status, source_kind, order_id, offset_amount_minor, available_at, canceled_at,
		cancel_reason, created_at FROM referral_grants ORDER BY created_at DESC LIMIT 200`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id uuid.UUID
		var referrer, buyer *uuid.UUID
		var currency, status, kind string
		var percent int16
		var orderID, reason *string
		var offset int64
		var availableAt, canceledAt *time.Time
		var created time.Time
		if err := rows.Scan(&id, &referrer, &buyer, &currency, &percent, &status, &kind,
			&orderID, &offset, &availableAt, &canceledAt, &reason, &created); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"id": id, "referrer_id": referrer, "buyer_id": buyer,
			"currency": currency, "discount_percent": percent, "status": status,
			"source_kind": kind, "order_id": orderID, "offset_amount_minor": offset,
			"available_at": availableAt, "canceled_at": canceledAt, "cancel_reason": reason,
			"created_at": created})
	}
	return out, rows.Err()
}

// PaymentDiscount は支払いの依頼の割引種別と割引額。
func (q *Queries) PaymentDiscount(ctx context.Context, paymentID uuid.UUID) (kind *string, discountYen int32, err error) {
	err = q.db.QueryRow(ctx, `SELECT r.discount_kind, r.coupon_discount_yen
		FROM review_payments p JOIN review_requests r ON r.id=p.request_id WHERE p.id=$1`,
		paymentID).Scan(&kind, &discountYen)
	if err == pgx.ErrNoRows {
		return nil, 0, nil
	}
	return
}

// GrantCancelPendingForCoupon は確保中クーポンの grant が取消し待ちか。
func (q *Queries) GrantCancelPendingForCoupon(ctx context.Context, couponID uuid.UUID) (bool, error) {
	var v bool
	err := q.db.QueryRow(ctx, `SELECT EXISTS(SELECT FROM referral_grants
		WHERE coaching_coupon_id=$1 AND cancel_pending_at IS NOT NULL AND canceled_at IS NULL)`, couponID).Scan(&v)
	return v, err
}

// FinalizeGrantCancelForCoupon は戻し時に取り消した grant を確定する。
// チャージバック起因なら chargeback_canceled_at も付け、won で戻せるようにする。
func (q *Queries) FinalizeGrantCancelForCoupon(ctx context.Context, couponID uuid.UUID) error {
	_, err := q.db.Exec(ctx, `UPDATE referral_grants SET status='canceled', canceled_at=now(), updated_at=now(),
		chargeback_canceled_at=CASE WHEN cancel_reason='chargeback'
			THEN COALESCE(chargeback_canceled_at, now()) ELSE chargeback_canceled_at END
		WHERE coaching_coupon_id=$1 AND cancel_pending_at IS NOT NULL AND canceled_at IS NULL`, couponID)
	return err
}

// CancelPendingGrantsForCoachingCoupon は、取消し待ちの grant を、クーポンが確保中から
// 抜けた後の状態で取り消し直す（#2148）。使用済みなら相殺して取り消し、それ以外は取り消す。
// 取消し待ちでない grant には何もしない。
func (q *Queries) CancelPendingGrantsForCoachingCoupon(ctx context.Context, couponID uuid.UUID) error {
	_, err := q.db.Exec(ctx, `SELECT referral_cancel_grant(id, cancel_reason) FROM referral_grants
		WHERE coaching_coupon_id=$1 AND cancel_pending_at IS NOT NULL AND canceled_at IS NULL`, couponID)
	return err
}

// CancelPendingGrantsForCommerceCoupon は USD クーポン版（#2148）。確保から戻って available なら
// クーポンを取り消し（balance 0・イベント canceled）、使用済みなら相殺して grant を取り消す。
func (q *Queries) CancelPendingGrantsForCommerceCoupon(ctx context.Context, couponID string) error {
	_, err := q.db.Exec(ctx, `SELECT referral_cancel_grant(id, cancel_reason) FROM referral_grants
		WHERE commerce_coupon_id=$1 AND cancel_pending_at IS NOT NULL AND canceled_at IS NULL`, couponID)
	return err
}

// unpaidReviewRequestCond は DeleteUnpaidReviewRequests（queries/review_payment.sql）と同じ削除条件。
const unpaidReviewRequestCond = `r.status = 'awaiting_payment'
	AND r.health_hold_at IS NULL
	AND COALESCE(r.unpaid_cleanup_at, r.created_at + interval '2 hours') <= now()
	AND NOT EXISTS (SELECT 1 FROM review_payments pay WHERE pay.request_id = r.id
		AND pay.status IN ('authorized', 'captured', 'partially_refunded', 'refund_pending'))`

// UnpaidReviewRequestsWithReservedCoupon は、2時間で消える未払いの依頼のうち、クーポンを確保しているもの（#2148）。
// 依頼が消えるとクーポンの request_id が NULL になり、取消し待ちと相殺の戻しを依頼から判定できなくなるため、
// 消す前に依頼と一緒にクーポンを戻す。
func (q *Queries) UnpaidReviewRequestsWithReservedCoupon(ctx context.Context) ([]uuid.UUID, error) {
	rows, err := q.db.Query(ctx, `SELECT r.id FROM review_requests r
		WHERE `+unpaidReviewRequestCond+`
		  AND EXISTS (SELECT 1 FROM coaching_coupons c WHERE c.request_id = r.id AND c.status = 'reserved')
		ORDER BY r.created_at LIMIT 100`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// DeleteUnpaidReviewRequest は、削除条件を満たしていれば依頼1件を消す（消したら true）。
func (q *Queries) DeleteUnpaidReviewRequest(ctx context.Context, id uuid.UUID) (bool, error) {
	tag, err := q.db.Exec(ctx, `DELETE FROM review_requests r WHERE r.id = $1 AND `+unpaidReviewRequestCond, id)
	return err == nil && tag.RowsAffected() > 0, err
}

// DueReferralRestoreRetry は、異議に勝ったあとの紹介特典の復元に失敗した支払い（本体 #2489）。
type DueReferralRestoreRetry struct {
	PaymentIntentID string
	DisputeID       string
	Attempts        int32
	LastError       string
	Alerted         bool
}

// RecordReferralRestoreFailure は復元の失敗を1回数える（行が無ければ作る）。数えたあとの回数を返す。
func (q *Queries) RecordReferralRestoreFailure(ctx context.Context, intent, dispute, lastError string) (int32, error) {
	var attempts int32
	err := q.db.QueryRow(ctx, `INSERT INTO referral_restore_retries(payment_intent_id, dispute_id, attempts, last_error)
		VALUES ($1,$2,1,left($3,500))
		ON CONFLICT (payment_intent_id) DO UPDATE SET attempts = referral_restore_retries.attempts + 1,
			dispute_id = CASE WHEN EXCLUDED.dispute_id <> '' THEN EXCLUDED.dispute_id ELSE referral_restore_retries.dispute_id END,
			last_error = EXCLUDED.last_error, updated_at = now()
		RETURNING attempts`, intent, dispute, lastError).Scan(&attempts)
	return attempts, err
}

// ClearReferralRestoreRetry は復元に成功した支払いの行を消す（無ければ何もしない）。
func (q *Queries) ClearReferralRestoreRetry(ctx context.Context, intent string) error {
	_, err := q.db.Exec(ctx, `DELETE FROM referral_restore_retries WHERE payment_intent_id=$1`, intent)
	return err
}

// ListDueReferralRestoreRetries は、いま復元し直す行。上限（maxAttempts）未満は毎回、
// 上限に達した行は1時間に1回だけ拾う。古い順に limit 件。
func (q *Queries) ListDueReferralRestoreRetries(ctx context.Context, maxAttempts int32, limit int32) ([]DueReferralRestoreRetry, error) {
	rows, err := q.db.Query(ctx, `SELECT payment_intent_id, dispute_id, attempts, last_error, alerted_at IS NOT NULL
		FROM referral_restore_retries
		WHERE attempts < $1 OR updated_at <= now() - interval '1 hour'
		ORDER BY updated_at, payment_intent_id LIMIT $2`, maxAttempts, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DueReferralRestoreRetry
	for rows.Next() {
		var r DueReferralRestoreRetry
		if err := rows.Scan(&r.PaymentIntentID, &r.DisputeID, &r.Attempts, &r.LastError, &r.Alerted); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// MarkReferralRestoreAlerted は運営へ知らせた印を付ける。初めて付けたときだけ true。
func (q *Queries) MarkReferralRestoreAlerted(ctx context.Context, intent string) (bool, error) {
	tag, err := q.db.Exec(ctx, `UPDATE referral_restore_retries SET alerted_at = now()
		WHERE payment_intent_id=$1 AND alerted_at IS NULL`, intent)
	return tag.RowsAffected() == 1, err
}
