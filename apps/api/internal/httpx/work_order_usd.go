package httpx

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"

	"github.com/hinata/track-talk/apps/api/internal/coachreward"
	"github.com/hinata/track-talk/apps/api/internal/commerce"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/jackc/pgx/v5"
)

type usdWorkFee struct {
	price, reward, rateBps int64
	premium                bool
}

func dollars(cents int64) string { return fmt.Sprintf("US$%d.%02d", cents/100, cents%100) }

func (f usdWorkFee) text(english bool) string {
	rate := strconv.FormatFloat(float64(f.rateBps)/100, 'f', -1, 64) + "%"
	if english {
		rounding := "rounded to the nearest cent"
		if f.premium {
			rate = "premium reward rate " + rate
			rounding = "allocated by unit, rounded to the nearest cent per unit and summed"
		}
		return fmt.Sprintf("%s (list price %s, %s, %s). No deductions for coupons, tax or transfer fees.", dollars(f.reward), dollars(f.price), rate, rounding)
	}
	rounding := "セント単位で四捨五入"
	if f.premium {
		rate = "プレミアム報酬率" + rate
		rounding = "単位配分後に単位ごとにセント単位で四捨五入して合算"
	}
	return fmt.Sprintf("%s（定価%s、%s、%s。クーポン・税・送金手数料は差し引かない）", dollars(f.reward), dollars(f.price), rate, rounding)
}

// A missing commerce order is the normal JPY path. Never infer a missing USD rate.
func readUSDWorkFee(ctx context.Context, q *db.Queries, rr db.ReviewRequest) (*usdWorkFee, bool) {
	var fee *usdWorkFee
	var reason string
	err := q.WithWorkOrderSnapshot(ctx, func(snapshot *db.Queries) {
		fee, reason = lookupUSDWorkFee(ctx, snapshot, rr)
	})
	if err != nil {
		reason = "snapshot_unavailable"
	}
	if reason != "" {
		slog.Warn("work_order_usd_fallback", "reason", reason)
		return nil, true
	}
	return fee, false
}

func lookupUSDWorkFee(ctx context.Context, q *db.Queries, rr db.ReviewRequest) (*usdWorkFee, string) {
	id := rr.ID.String()
	_, err := q.GetCommerceOrder(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ""
	}
	if err != nil {
		return nil, "order_unavailable"
	}
	record, err := q.GetOrderRecord(ctx, id)
	if err != nil || record.Currency != "USD" || record.PriceMinor <= 0 {
		return nil, "record_unavailable"
	}
	fee := &usdWorkFee{price: record.PriceMinor, premium: rr.Plan == planPremium}
	if !fee.premium {
		r, err := coachreward.SingleReward(coachreward.Money{Currency: "USD", Amount: fee.price})
		if err != nil {
			return nil, "price_invalid"
		}
		fee.reward, fee.rateBps = r.Amount, coachreward.SingleRateBasisPoints
		return fee, ""
	}
	terms, err := q.GetCoachPremiumRewardTerms(ctx, *rr.CoachID)
	if err != nil {
		return nil, "rate_unavailable"
	}
	pt := premiumRewardTerms(terms)
	if !pt.PremiumSellable() {
		return nil, "rate_unconfirmed"
	}
	fee.rateBps = pt.RateBasisPoints
	units, err := q.ListCommerceUnits(ctx, id)
	if err != nil || len(units) == 0 {
		return nil, "units_unavailable"
	}
	rows, err := q.ListOrderRecordUnits(ctx, id)
	if err != nil || len(rows) != len(units) {
		return nil, "allocation_unavailable"
	}
	weights := make([]int64, len(rows))
	for i, row := range rows {
		weights[i] = row.Weight
	}
	gross, err := commerce.GrossAllocations(fee.price, weights)
	if err != nil {
		return nil, "allocation_invalid"
	}
	for _, amount := range gross {
		r, err := coachreward.PremiumReward(coachreward.Money{Currency: "USD", Amount: amount}, pt)
		if err != nil {
			return nil, "allocation_invalid"
		}
		fee.reward += r.Amount
	}
	return fee, ""
}
