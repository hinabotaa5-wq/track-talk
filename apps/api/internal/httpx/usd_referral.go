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

func recordUSDReferral(ctx context.Context, q *db.Queries, order db.CommerceOrder, row db.CommerceUsCheckout, now time.Time) error {
	if order.IsTest || row.CouponCents != 0 || row.CouponID != nil {
		return nil
	}
	if row.ReferralCode != nil {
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
				_, err = recordCommerceReferralCountQ(ctx, q, commerceReferralCountInput{
					CountID: "usd:" + order.OrderID, OrderID: order.OrderID,
					ReferrerID: owner, RefereeID: order.UserID,
					PurchasedAt: now, Now: now, Terms: commerce.PercentageReferralTerms(commerce.CurrencyUSD),
				})
				return err
			}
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
