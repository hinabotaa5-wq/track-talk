package httpx

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/jackc/pgx/v5"
)

// Fixed-value coupons retain their original minimum. Percentage coupons have no minimum.
const couponMinPriceYen int32 = 3000
const couponMinPriceMessage = "クーポンは3,000円以上の申込みで使えます"
const referralCouponPercent int16 = 20
const referralRewardTerms = "20%OFFクーポン1枚：最低利用額・割引上限なし／有効化から6か月有効／付与された本人だけが使えます／現金への払戻しはできません／1回の申込に1枚まで／紹介コードの割引とは併用できません"

// couponCashPrice は、価格 price にクーポン discount を適用したときの選手の支払額（0円未満にはしない）。
func couponCashPrice(price, discount int32) int32 {
	return max(price-discount, 0)
}

// reviewNeedsPayment は、申込に支払い画面が要るか。クーポンで支払額が0円になったときは支払いを飛ばす。
func reviewNeedsPayment(stripeConfigured bool, cashPrice int32) bool {
	return stripeConfigured && cashPrice > 0
}

func couponDiscount(price int32, c db.CoachingCoupon) (int32, bool) {
	if c.DiscountPercent != nil {
		return int32(int64(price) * int64(*c.DiscountPercent) / 100), true
	}
	return min(price, c.AmountYen), price >= couponMinPriceYen
}

// selectReviewCoupon は相殺残高を差し引いた実割引額が最大の枚を選ぶ（同額は期限の早いもの）。
func selectReviewCoupon(coupons []db.CoachingCoupon, couponID *uuid.UUID, price int32, offset ...int64) (db.CoachingCoupon, int32, error) {
	var offsetBal int64
	if len(offset) > 0 {
		offsetBal = offset[0]
	}
	var selected db.CoachingCoupon
	var largest int32
	belowMinimum := false
	// Coupons are ordered by expiry, grant time and ID. Equal discounts keep that order.
	for _, coupon := range coupons {
		if couponID != nil && coupon.ID != *couponID {
			continue
		}
		gross, usable := couponDiscount(price, coupon)
		if !usable {
			belowMinimum = true
			continue
		}
		discount := gross - int32(min(offsetBal, int64(gross)))
		if selected.ID == uuid.Nil || discount > largest {
			selected, largest = coupon, discount
		}
	}
	if selected.ID != uuid.Nil {
		return selected, largest, nil
	}
	message := "使えるクーポンがありません。お支払い方法を選び直してください"
	if belowMinimum {
		message = couponMinPriceMessage
	}
	return selected, 0, &ticketRuleError{"coupon_unavailable", message}
}

func couponForOrder(ctx context.Context, q *db.Queries, owner uuid.UUID, couponID *uuid.UUID, price int32) (db.CoachingCoupon, int32, error) {
	if _, err := q.ActivateDueReferralGrants(ctx, owner); err != nil {
		return db.CoachingCoupon{}, 0, err
	}
	coupons, err := q.ListAvailableCoachingCoupons(ctx, owner)
	if err != nil {
		return db.CoachingCoupon{}, 0, err
	}
	offset, err := q.ReferralOffsetBalance(ctx, owner, "JPY")
	if err != nil {
		return db.CoachingCoupon{}, 0, err
	}
	return selectReviewCoupon(coupons, couponID, price, offset)
}

func couponJSON(coupons []db.CoachingCoupon) map[string]any {
	items := make([]map[string]any, 0, len(coupons))
	var next any
	var amount int32
	fixed := 0
	for _, coupon := range coupons {
		kind := "percentage"
		if coupon.DiscountPercent == nil {
			kind = "fixed"
			if fixed == 0 {
				next, amount = coupon.ExpiresAt, coupon.AmountYen
			}
			fixed++
		}
		items = append(items, map[string]any{
			"id": coupon.ID, "kind": kind, "amount_yen": coupon.AmountYen,
			"discount_percent": coupon.DiscountPercent, "expires_at": coupon.ExpiresAt,
		})
	}
	// Old Web reads only fixed-value coupons. New Web reads the full list.
	return map[string]any{"available": fixed, "next_expires_at": next, "amount_yen": amount, "terms": referralRewardTerms, "items": items}
}

// reserveReviewCoupon runs inside the request transaction with the owner lock.
func reserveReviewCoupon(ctx context.Context, q *db.Queries, owner uuid.UUID, couponID *uuid.UUID, rr db.ReviewRequest) error {
	selected, _, err := couponForOrder(ctx, q, owner, couponID, rr.BasePriceYen)
	if err != nil {
		return err
	}
	c, err := q.LockUsableCoupon(ctx, db.LockUsableCouponParams{OwnerID: owner, CouponID: selected.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return &ticketRuleError{"coupon_unavailable", "使えるクーポンがありません。お支払い方法を選び直してください"}
	}
	if err != nil {
		return err
	}
	gross, usable := couponDiscount(rr.BasePriceYen, c)
	offsetBal, err := q.ReferralOffsetBalance(ctx, owner, "JPY")
	if err != nil {
		return err
	}
	applied := min(offsetBal, int64(gross))
	if !usable || gross-int32(applied) != rr.CouponDiscountYen {
		return &ticketRuleError{"coupon_unavailable", "クーポンの内容が変わりました。画面を更新してください"}
	}
	if err := q.ReserveCoupon(ctx, db.ReserveCouponParams{ID: c.ID, RequestID: &rr.ID}); err != nil {
		return err
	}
	if applied > 0 {
		if _, err := q.ReferralOffsetApply(ctx, owner, "JPY", -applied, "offset_use", "offset-use:"+rr.ID.String()); err != nil {
			return err
		}
	}
	return q.SetReviewDiscountSnapshot(ctx, rr.ID, "coupon", c.DiscountPercent, gross, int32(applied), nil, nil)
}

// consumeReviewCoupon は、返却した依頼のクーポンを使用済にする。支払いが0円になった依頼の報酬もここで記録する
// （支払いのある依頼の報酬は、capture 後に InsertReviewEarnings が割引前の価格で記録する）。
func consumeReviewCoupon(ctx context.Context, q *db.Queries, requestID uuid.UUID) error {
	c, err := q.GetReservedCouponForReview(ctx, &requestID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := q.UseCoupon(ctx, c.ID); err != nil {
		return err
	}
	// 確保中に紹介の対象購入が返金・チャージバックされ取消し待ちになった特典は、使用で相殺して取り消す（#2148）。
	if err := q.CancelPendingGrantsForCoachingCoupon(ctx, c.ID); err != nil {
		return err
	}
	return q.RecordCouponReviewEarnings(ctx, db.RecordCouponReviewEarningsParams{SharePercent: reviewSharePercent, RequestID: requestID})
}

// releaseReviewCoupon は、不成立で終わった依頼のクーポンを戻す：
//   - 紹介の対象購入が返金されて特典が取り消されていたら、戻さずに取り消す。
//   - 戻す時点で期限を過ぎていたら、戻さずに失効させる。運営者・コーチ都合の終了なら新しい1枚を出し直す（#797）。
//   - それ以外は未使用に戻す。額面は変更しない（既存の ¥2,000 を ¥1,000 に減額しない。本体 #1623）。
func releaseReviewCoupon(ctx context.Context, q *db.Queries, id uuid.UUID) error {
	c, err := q.LockCoupon(ctx, id)
	if err != nil {
		return err
	}
	if c.Status != "reserved" {
		return nil
	}
	if c.RequestID != nil && c.OwnerID != nil {
		if _, _, _, off, _, _, err := q.ReviewDiscountSnapshot(ctx, *c.RequestID); err == nil && off > 0 {
			if _, err := q.ReferralOffsetApply(ctx, *c.OwnerID, "JPY", int64(off), "offset_restore", "offset-restore:"+c.RequestID.String()); err != nil {
				return err
			}
		}
	}
	// 取消し待ちの判定はクーポンで行う。依頼が消えて request_id が NULL になったクーポンでも戻さない（#2148）。
	if pending, err := q.GrantCancelPendingForCoupon(ctx, c.ID); err != nil {
		return err
	} else if pending {
		if err := q.EndCoupon(ctx, db.EndCouponParams{Status: "canceled", ID: c.ID}); err != nil {
			return err
		}
		return q.FinalizeGrantCancelForCoupon(ctx, c.ID)
	}
	refunded, err := q.CouponRewardHasRefund(ctx, &c.ID)
	if err != nil {
		return err
	}
	if refunded {
		if err := q.EndCoupon(ctx, db.EndCouponParams{Status: "canceled", ID: c.ID}); err != nil {
			return err
		}
		return q.CancelCouponReward(ctx, &c.ID)
	}
	if c.ExpiresAt.After(time.Now()) {
		return q.ReleaseCoupon(ctx, c.ID)
	}
	coachCaused, err := coachCausedEnd(ctx, q, c.RequestID)
	if err != nil {
		return err
	}
	if err := q.EndCoupon(ctx, db.EndCouponParams{Status: "expired", ID: c.ID}); err != nil {
		return err
	}
	if !coachCaused || c.OwnerID == nil {
		return nil
	}
	return reissueExpiredCoupon(ctx, q, c)
}

// releaseReviewCouponFor は、依頼に確保しているクーポンがあれば戻す（支払い画面を作れずに依頼を消すとき）。
func releaseReviewCouponFor(ctx context.Context, q *db.Queries, requestID uuid.UUID) error {
	c, err := q.GetReservedCouponForReview(ctx, &requestID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return releaseReviewCoupon(ctx, q, c.ID)
}

// reissueExpiredCoupon は、運営者・コーチ都合で終わった依頼で失効に回ったクーポンを、出し直した日から6か月有効の
// 新しい1枚として出し直す（本体 #797。旧クーポンの期限延長ではない）。
// 額面は旧クーポンの額面を引き継ぐ（¥2,000 は ¥2,000、¥1,000 は ¥1,000 で出し直す。本体 #1623）。
func reissueExpiredCoupon(ctx context.Context, q *db.Queries, old db.CoachingCoupon) error {
	if err := q.CreateReissueCoupon(ctx, db.CreateReissueCouponParams{ID: uuid.New(), OwnerID: old.OwnerID, AmountYen: old.AmountYen, DiscountPercent: old.DiscountPercent}); err != nil {
		return err
	}
	wanted, err := notificationWanted(ctx, q, *old.OwnerID, notifyCoaching, true)
	if err != nil || !wanted {
		return err
	}
	title := "紹介特典：期限切れのクーポンを出し直しました"
	body := fmt.Sprintf("運営者・コーチの都合で終わったスタンダードで使った分を出し直しました。新しい¥%d,%03dクーポン：3,000円以上の申込みで使えます／付与日から6か月有効／付与された本人だけが使えます／現金への払戻しはできません／1回の申込に1枚まで", old.AmountYen/1000, old.AmountYen%1000)
	if old.DiscountPercent != nil {
		body = "運営者・コーチの都合で終了した申込みに使ったクーポンを出し直しました。" + referralRewardTerms
	}
	url, role := "/me/coaching/tickets", "player"
	title, body = localizeNotificationText(ctx, q, *old.OwnerID, url, title, body)
	return q.InsertMessageNotification(ctx, db.InsertMessageNotificationParams{
		ID: uuid.New(), RecipientID: *old.OwnerID, Title: &title, Body: &body, Url: &url, CoachingRole: &role,
	})
}

// releaseEndedCoupons は tick から呼ぶ。確保中のまま依頼が不成立で終わった（expired・依頼が消えた）クーポンを戻す。
func (s *Server) releaseEndedCoupons(ctx context.Context) (int, error) {
	rows, err := s.q.ListCouponsToRelease(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, row := range rows {
		released := false
		err := s.tx(ctx, func(q *db.Queries) error {
			// 回答処理と同じ順（依頼→クーポン）でロックし、まだ終わっていない依頼のクーポンは戻さない。
			if row.RequestID != nil {
				rr, e := q.LockReviewRequest(ctx, *row.RequestID)
				if e != nil && !errors.Is(e, pgx.ErrNoRows) {
					return e
				}
				if e == nil && rr.Status != "expired" {
					return nil
				}
			}
			c, err := q.LockCoupon(ctx, row.ID)
			if err != nil || c.Status != "reserved" || (c.RequestID != nil && (row.RequestID == nil || *c.RequestID != *row.RequestID)) {
				return err
			}
			if err := releaseReviewCoupon(ctx, q, row.ID); err != nil {
				return err
			}
			released = true
			return nil
		})
		if err != nil {
			return n, err
		}
		if released {
			n++
		}
	}
	return n, nil
}

// expireCoupons は tick から呼ぶ。有効期限を過ぎた未使用のクーポンを失効させる。
func (s *Server) expireCoupons(ctx context.Context) (int, error) {
	n, err := s.q.ExpireUnusedCoupons(ctx)
	return int(n), err
}

// myCoupons は、紹介特典クーポンの保有状況を返す（クーポン画面用）。
// 通知のリンク先は従来どおり /me/coaching/tickets（クーポン専用画面）で、その既読化もここで行う。
func (s *Server) myCoupons(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	_ = s.activateReferralGrants(r.Context(), p.ID)
	coupons, err := s.q.ListAvailableCoachingCoupons(r.Context(), p.ID)
	if err != nil {
		MapDBError(w, err)
		return
	}
	pending, err := s.q.PendingCoachingCoupons(r.Context(), p.ID)
	if err != nil {
		MapDBError(w, err)
		return
	}
	_, _, offsetJPY, offsetUSD, err := s.q.ReferralGrantCounts(r.Context(), p.ID)
	if err != nil {
		MapDBError(w, err)
		return
	}
	w, read := s.coachingReadOnSuccess(w, r, p.ID, "player", nil, "/me/coaching/tickets")
	defer read()
	out := couponJSON(coupons)
	out["pending"] = couponJSON(pending)["items"]
	out["offset_yen"] = offsetJPY
	out["offset_usd_cents"] = offsetUSD
	JSON(w, 200, map[string]any{"coupons": out})
}
