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

// 紹介特典のクーポン（本体 #1031。額面は #1453 で ¥500 → ¥2,000、#1623 で ¥1,000×2枚に分割。¥3,000 以上の申込みだけで使える）。
// 紹介の周を達成すると ¥1,000 を2枚付与する（DB の coaching_grant_referral）。既存の ¥2,000×1枚もそのまま使える。
// クーポンは運営が負担し、コーチ報酬は割引前の価格 × 70%（reviewSharePercent）で計算する。
// 1回の申込に使えるのは1枚まで。依頼が不成立で終わったら未使用に戻す。

// referralCouponYen は、新規付与する紹介特典クーポン1枚の額面（¥1,000×2枚）。DB の coaching_grant_referral（000235）と揃える
// （一致は TestReferralCouponFaceMatchesGrantFunction が migration 適用後の関数本体と照合する。本体 #1468）。
// 既存の ¥2,000 クーポンの割引・戻し・出し直しは実際の額面を使う（この定数に揃えない。本体 #1623）。
const referralCouponYen int32 = 1000

// couponMinPriceYen は、クーポンを使える申込金額（割引前の価格）の下限（本体 #1453）。
const couponMinPriceYen int32 = 3000

// couponMinPriceMessage は、下限に満たない申込みでクーポンを使おうとしたときのフィールドエラー（キー use_coupon）。
const couponMinPriceMessage = "クーポンは3,000円以上の申込みで使えます"

// referralRewardTerms は、紹介特典のクーポンの条件。付与の通知と画面に出す。Web の coaching-referral.tsx と揃える。
const referralRewardTerms = "¥1,000クーポン2枚（合計2,000円分）：3,000円以上の申込みで使えます／付与日から6か月有効／付与された本人だけが使えます／現金への払戻しはできません／1回の申込に1枚まで"

// couponCashPrice は、価格 price にクーポン discount を適用したときの選手の支払額（0円未満にはしない）。
func couponCashPrice(price, discount int32) int32 {
	return max(price-discount, 0)
}

// reviewNeedsPayment は、申込に支払い画面が要るか。クーポンで支払額が0円になったときは支払いを飛ばす。
func reviewNeedsPayment(stripeConfigured bool, cashPrice int32) bool {
	return stripeConfigured && cashPrice > 0
}

// couponDiscount は、価格 price の申込に額面 amount のクーポンを使ったときの割引額（価格を超えない）。
func couponDiscount(price, amount int32) int32 {
	return min(price, amount)
}

// couponUsableFor は、割引前の価格 price の申込みにクーポンを使えるか（下限 couponMinPriceYen 以上）。
func couponUsableFor(price int32) bool {
	return price >= couponMinPriceYen
}

// couponAmountForOrder は、申込に使うクーポン1枚の実際の額面（指定があればその1枚、なければ期限の早いもの）。
// 使えるものがなければ新規付与の額面を返し、確保（reserveReviewCoupon）の段階で断る。
// 既存の ¥2,000 と新規の ¥1,000 が混在しても、割引額が実際の額面と一致する（本体 #1623）。
func couponAmountForOrder(ctx context.Context, q *db.Queries, owner uuid.UUID, couponID *uuid.UUID) (int32, error) {
	amount, err := q.UsableCouponAmount(ctx, db.UsableCouponAmountParams{OwnerID: owner, CouponID: couponID})
	if err != nil {
		return 0, err
	}
	if amount <= 0 {
		return referralCouponYen, nil
	}
	return amount, nil
}

// couponJSON は、本人に見せるクーポンの保有状況（枚数・いちばん早い失効日・額面）。
func couponJSON(b db.CouponBalanceRow) map[string]any {
	var next any
	if b.Available > 0 {
		next = b.NextExpiresAt
	}
	// amount_yen は次に使われる1枚の実際の額面（残高クエリが返す）。保有がなければ新規付与の額面を出す。
	amount := b.AmountYen
	if amount <= 0 {
		amount = referralCouponYen
	}
	return map[string]any{"available": b.Available, "next_expires_at": next, "amount_yen": amount, "terms": referralRewardTerms}
}

// reserveReviewCoupon は、依頼にクーポン1枚を確保する。呼び出し側は利用者のロックを持ち、依頼の作成と同じトランザクションで呼ぶ。
// 指定（couponID）があればその1枚、なければ期限の早いものを使う。他人の・使用済・確保中・失効したクーポンは使えない。
// 申込金額が下限（couponMinPriceYen）に満たない依頼には確保しない（申込口の検査を抜けた場合の二重の防御。本体 #1453）。
func reserveReviewCoupon(ctx context.Context, q *db.Queries, owner uuid.UUID, couponID *uuid.UUID, rr db.ReviewRequest) error {
	if !couponUsableFor(rr.BasePriceYen) {
		return &ticketRuleError{"coupon_unavailable", couponMinPriceMessage}
	}
	c, err := q.LockUsableCoupon(ctx, db.LockUsableCouponParams{OwnerID: owner, CouponID: couponID})
	if errors.Is(err, pgx.ErrNoRows) {
		return &ticketRuleError{"coupon_unavailable", "使えるクーポンがありません。お支払い方法を選び直してください"}
	}
	if err != nil {
		return err
	}
	if couponDiscount(rr.BasePriceYen, c.AmountYen) != rr.CouponDiscountYen {
		return &ticketRuleError{"coupon_unavailable", "クーポンの内容が変わりました。画面を更新してください"}
	}
	return q.ReserveCoupon(ctx, db.ReserveCouponParams{ID: c.ID, RequestID: &rr.ID})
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
	if err := q.CreateReissueCoupon(ctx, db.CreateReissueCouponParams{ID: uuid.New(), OwnerID: old.OwnerID, AmountYen: old.AmountYen}); err != nil {
		return err
	}
	wanted, err := notificationWanted(ctx, q, *old.OwnerID, notifyCoaching, true)
	if err != nil || !wanted {
		return err
	}
	title := "紹介特典：期限切れのクーポンを出し直しました"
	body := fmt.Sprintf("運営者・コーチの都合で終わったスタンダードで使った分を出し直しました。新しい¥%d,%03dクーポン：3,000円以上の申込みで使えます／付与日から6か月有効／付与された本人だけが使えます／現金への払戻しはできません／1回の申込に1枚まで", old.AmountYen/1000, old.AmountYen%1000)
	url, role := "/me/coaching/tickets", "player"
	title, body = localizeNotificationText(ctx, q, *old.OwnerID, title, body)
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
	coupons, err := s.q.CouponBalance(r.Context(), &p.ID)
	if err != nil {
		MapDBError(w, err)
		return
	}
	w, read := s.coachingReadOnSuccess(w, r, p.ID, "player", nil, "/me/coaching/tickets")
	defer read()
	JSON(w, 200, map[string]any{"coupons": couponJSON(coupons)})
}
