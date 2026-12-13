package db

// CM-02 sidecar adapter. Kept separate from sqlc-generated legacy yen queries:
// approval/application IDs and order snapshots continue to use those queries.
import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/baseprice"

	"github.com/jackc/pgx/v5"
)

type CoachBasePriceWithRates struct {
	CoachID         uuid.UUID
	Plan            string
	Price           baseprice.Price
	ElliotException bool
	Rates           baseprice.Rates
	RateMonth       *string
	RateEffectiveAt *time.Time
}

func (q *Queries) ListCoachBasePrices(ctx context.Context, ids []uuid.UUID) ([]CoachBasePriceWithRates, error) {
	rows, err := q.db.Query(ctx, `SELECT b.coach_id,b.plan,b.currency,b.amount_minor,
        EXISTS(SELECT 1 FROM coach_price_exceptions e WHERE e.coach_id=b.coach_id AND e.ended_at IS NULL)
        ,s.usd_jpy_micros,s.gbp_jpy_micros,to_char(s.last_month,'YYYY-MM'),(r.record->>'recorded_at')::timestamptz
 FROM coach_base_prices b CROSS JOIN monthly_price_rate_state s
 LEFT JOIN monthly_price_rate_records r ON r.month=s.last_month WHERE b.coach_id=ANY($1::uuid[])`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (CoachBasePriceWithRates, error) {
		var b CoachBasePriceWithRates
		err := row.Scan(&b.CoachID, &b.Plan, &b.Price.Currency, &b.Price.Amount, &b.ElliotException, &b.Rates.USDJPY, &b.Rates.GBPJPY, &b.RateMonth, &b.RateEffectiveAt)
		return b, err
	})
}

func (q *Queries) SetCoachBasePriceApplication(ctx context.Context, id uuid.UUID, p baseprice.Price) error {
	_, err := q.db.Exec(ctx, `INSERT INTO coach_base_price_applications VALUES($1,$2,$3)
        ON CONFLICT(application_id) DO UPDATE SET currency=EXCLUDED.currency,amount_minor=EXCLUDED.amount_minor`, id, p.Currency, p.Amount)
	return err
}

func (q *Queries) CoachBasePriceApplication(ctx context.Context, id uuid.UUID) (baseprice.Price, error) {
	var p baseprice.Price
	err := q.db.QueryRow(ctx, `SELECT currency,amount_minor FROM coach_base_price_applications WHERE application_id=$1`, id).Scan(&p.Currency, &p.Amount)
	return p, err
}

func (q *Queries) BasePricingRates(ctx context.Context) (baseprice.Rates, error) {
	var r baseprice.Rates
	err := q.db.QueryRow(ctx, `SELECT usd_jpy_micros,gbp_jpy_micros FROM monthly_price_rate_state WHERE singleton`).Scan(&r.USDJPY, &r.GBPJPY)
	return r, err
}

func (q *Queries) SetInviteBasePrices(ctx context.Context, code string, prices map[string]baseprice.Price) error {
	for plan, p := range prices {
		if _, err := q.db.Exec(ctx, `INSERT INTO coach_invite_base_prices VALUES($1,$2,$3,$4)`, code, plan, p.Currency, p.Amount); err != nil {
			return err
		}
	}
	return nil
}
func (q *Queries) InviteBasePrices(ctx context.Context, code string) (map[string]baseprice.Price, error) {
	rows, err := q.db.Query(ctx, `SELECT plan,currency,amount_minor FROM coach_invite_base_prices WHERE code=$1`, code)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]baseprice.Price{}
	for rows.Next() {
		var plan string
		var p baseprice.Price
		if err := rows.Scan(&plan, &p.Currency, &p.Amount); err != nil {
			return nil, err
		}
		out[plan] = p
	}
	return out, rows.Err()
}
