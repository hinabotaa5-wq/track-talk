package db

// CM-02 sidecar adapter. Kept separate from sqlc-generated legacy yen queries:
// approval/application IDs and order snapshots continue to use those queries.
import (
	"context"
	"errors"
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
	// レート（1行だけの表）と価格を別々に読む。以前は1つのクエリで CROSS JOIN していたが、
	// 更新の少ない1行の表は自動の統計取得が走らず、PostgreSQL が行数を大きく見込んで
	// 毎回 JIT コンパイルが走り、特集の取得が約150ms遅くなっていた（点検 2026-12-22 M1）。
	// レートの行が無いときは、以前の CROSS JOIN と同じく価格を返さない。
	var rates baseprice.Rates
	var rateMonth *string
	var rateEffectiveAt *time.Time
	err := q.db.QueryRow(ctx, `SELECT s.usd_jpy_micros,s.gbp_jpy_micros,to_char(s.last_month,'YYYY-MM'),
        (SELECT (r.record->>'recorded_at')::timestamptz FROM monthly_price_rate_records r WHERE r.month=s.last_month)
 FROM monthly_price_rate_state s WHERE s.singleton`).Scan(&rates.USDJPY, &rates.GBPJPY, &rateMonth, &rateEffectiveAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rows, err := q.db.Query(ctx, `SELECT b.coach_id,b.plan,b.currency,b.amount_minor,
        EXISTS(SELECT 1 FROM coach_price_exceptions e WHERE e.coach_id=b.coach_id AND e.ended_at IS NULL)
 FROM coach_base_prices b WHERE b.coach_id=ANY($1::uuid[])`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (CoachBasePriceWithRates, error) {
		b := CoachBasePriceWithRates{Rates: rates, RateMonth: rateMonth, RateEffectiveAt: rateEffectiveAt}
		err := row.Scan(&b.CoachID, &b.Plan, &b.Price.Currency, &b.Price.Amount, &b.ElliotException)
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
