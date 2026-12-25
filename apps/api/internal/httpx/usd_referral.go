package httpx

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/commerce"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/jackc/pgx/v5"
)

func usableUSDReferralCode(ctx context.Context, q *db.Queries, buyer uuid.UUID, input string) (*string, error) {
	code, err := usableReferralCode(ctx, q, buyer, input)
	if err != nil || code == nil {
		return nil, err
	}
	counted, err := q.CommerceReferralAlreadyCounted(ctx, db.CommerceReferralAlreadyCountedParams{Code: *code, RefereeID: buyer})
	if err != nil || counted {
		return nil, err
	}
	return code, nil
}

// recordUSDReferral は支払い成立時に紹介を記録する（#2088）。
// クーポン利用購入は対象外。紹介コード割引購入・定価購入は友達1人として
// 数え、紹介者に20%OFFクーポン1枚を pending で付与する。数えた購入では
// 購入者自身のコードは発行しない。
func recordUSDReferral(ctx context.Context, q *db.Queries, order db.CommerceOrder, row db.CommerceUsCheckout, now time.Time) error {
	if order.IsTest {
		return nil
	}
	if row.CouponID != nil || (row.ReferralCode == nil && row.CouponCents > 0) {
		return nil
	}
	if row.CouponID == nil && row.ReferralCode != nil {
		owner, err := q.LockUSDReferralOwner(ctx, *row.ReferralCode)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err == nil && owner != order.UserID {
			code, err := usableUSDReferralCode(ctx, q, order.UserID, *row.ReferralCode)
			if err != nil {
				return err
			}
			if code != nil {
				if _, err := q.InsertCommerceReferralCount(ctx, db.InsertCommerceReferralCountParams{
					CountID: "usd:" + order.OrderID, OrderID: order.OrderID,
					ReferrerID: owner, RefereeID: order.UserID,
					PurchasedAt: now, CouponUsed: false, Status: "granted",
					// 起点返金でコードを無効化するとき、このコードで数えた分
					// だけを取り消せるよう使われたコードを残す（#2500）。
					ReferralCode: code,
				}); err != nil {
					return err
				}
				created, err := q.CreateUSDReferralGrant(ctx, owner, order.UserID, order.OrderID)
				if err != nil {
					return err
				}
				if created {
					return notifyReferralGrantCreated(ctx, q, owner)
				}
				return nil
			}
		}
		// 数えられなかった紹介コード購入は起点にしない（既存の発行条件）。
		if row.CouponCents > 0 {
			return nil
		}
	}
	return q.IssueUSDCoachingReferralOrigin(ctx, db.IssueUSDCoachingReferralOriginParams{Owner: order.UserID, OrderID: order.OrderID})
}

func usdReferralOutcome(ctx context.Context, q *db.Queries, order db.CommerceOrder) (commerce.OrderOutcome, error) {
	out := commerce.OrderOutcome{OrderID: order.OrderID}
	if order.State == string(commerce.OrderCancelPending) || order.State == string(commerce.OrderCancelRefunded) {
		out.Canceled = true
		return out, nil
	}
	units, err := q.ListCommerceUnits(ctx, order.OrderID)
	if err != nil {
		return out, err
	}
	states := make([]commerce.UnitState, 0, len(units))
	for _, u := range units {
		state := commerce.UnitState(u.State)
		states = append(states, state)
		if state == commerce.Provided {
			out.ProvidedUnits++
		}
	}
	// 品質審査・返金処理の途中では確定を待つ。
	if order.ProvisionCompletedAt != nil {
		out.ProvisionCompletedAt = commerce.FixProvisionCompletedAt(time.Time{}, states, *order.ProvisionCompletedAt)
	}
	if order.State == string(commerce.OrderTerminal) && out.ProvidedUnits == 0 {
		out.Canceled = true
	}
	return out, nil
}
