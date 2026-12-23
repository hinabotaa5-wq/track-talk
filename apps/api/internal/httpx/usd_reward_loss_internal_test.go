package httpx

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/coachreward"
	"github.com/hinata/track-talk/apps/api/internal/db"
)

func TestUSDRewardLossLedger(t *testing.T) {
	s := commerceTestServer(t)
	ctx := context.Background()
	for _, scenario := range []string{"coupon", "unit", "sent", "pending", "failed", "late", "error", "won", "tax"} {
		t.Run(scenario, func(t *testing.T) {
			tx, err := s.pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(ctx) }()
			q := db.New(tx)
			coach := uuid.New() // No profile remains, as after withdrawal.
			order := uuid.NewString()
			exec := func(sql string, args ...any) {
				t.Helper()
				if _, err := tx.Exec(ctx, sql, args...); err != nil {
					t.Fatal(err)
				}
			}
			tax := 0
			if scenario == "tax" {
				tax = 80
			}
			exec(`INSERT INTO order_records(order_id,user_id,coach_id,product,contracted_at,declared_country,currency,
 price_minor,coupon_minor,coupon_id,tax_minor,charged_minor,payment_id,retain_until)
 VALUES($1,$2,$3,'standard',now(),'US','USD',1000,200,'coupon',$4,800+$4::bigint,$5,current_date+100)`, order, uuid.New(), coach, tax, "pi_"+order)
			event := func(key, kind, unit string, cash int64) {
				recordUSDRewardEvent(ctx, tx, usdRewardEvent{key: key, order: order, unit: unit, kind: kind, cash: cash})
			}
			accrue := func(unit string) uuid.UUID {
				r, err := accrueCoachRewardQ(ctx, tx, coachRewardAccrualInput{CoachID: coach, OrderID: order, UnitID: unit, UnitKind: "single",
					Product: "standard", BaseCurrency: "USD", BaseAmountMinor: 1000, Outcome: coachreward.OutcomeCompleted, CompletedAt: time.Now()})
				if err != nil {
					t.Fatal(err)
				}
				return r.ID
			}
			check := func(id uuid.UUID, amount int64, status string) {
				t.Helper()
				r, err := q.GetCoachRewardRecord(ctx, id)
				if err != nil || r.CancellationMinor != amount || r.Status != status {
					t.Fatalf("got %d/%s err=%v want %d/%s", r.CancellationMinor, r.Status, err, amount, status)
				}
			}
			if scenario == "late" {
				event("r", "refund", "", 800)
			}
			id := accrue("a")
			switch scenario {
			case "late":
				check(id, 700, "cancelled")
			case "coupon":
				event("r1", "refund", "", 100)
				event("r1", "refund", "", 100)
				check(id, 88, "partially_cancelled")
				event("r2", "refund", "", 100)
				check(id, 175, "partially_cancelled")
				if blocked, err := q.HasUnpaidCoachRewardForWithdraw(ctx, coach); err != nil || !blocked {
					t.Fatal("missing block", err)
				}
				event("r3", "refund", "", 600)
				check(id, 700, "cancelled")
				if blocked, err := q.HasUnpaidCoachRewardForWithdraw(ctx, coach); err != nil || blocked {
					t.Fatal("still blocked", err)
				}
			case "tax":
				event("r", "refund", "", 440)
				check(id, 0, "accrued")
				event("r2", "refund", "", 440)
				check(id, 700, "cancelled")
			case "unit":
				other := accrue("b")
				event("r", "unit", "a", 400)
				event("r", "refund", "", 400)
				check(id, 700, "cancelled")
				check(other, 0, "accrued")
			case "won":
				exec("UPDATE coach_reward_records SET cancellation_minor=30,status='partially_cancelled' WHERE id=$1", id)
				event("d", "lost", "", 800)
				check(id, 700, "cancelled")
				event("d", "won", "", 800)
				event("d", "lost", "", 800)
				check(id, 30, "partially_cancelled")
			case "error":
				exec(`CREATE TEMP TABLE usd_reward_adjustments (LIKE public.usd_reward_adjustments INCLUDING ALL, CHECK(false)) ON COMMIT DROP`)
				event("r", "refund", "", 800)
				check(id, 0, "accrued")
				exec("DROP TABLE pg_temp.usd_reward_adjustments")
				event("r", "refund", "", 800)
				check(id, 700, "cancelled")
			default:
				rem := uuid.New()
				exec(`INSERT INTO coach_remittances(id,coach_id,currency,amount_minor,route,status,idempotency_key,sent_at)
 VALUES($1,$2,'USD',700,'wise',$3,$4,CASE WHEN $3='sent' THEN now() END)`, rem, coach, scenario, rem.String())
				exec("UPDATE coach_reward_records SET remittance_id=$1 WHERE id=$2", rem, id)
				if scenario == "sent" {
					exec("UPDATE coach_reward_records SET status='paid' WHERE id=$1", id)
				}
				m, err := q.GetCoachRemittance(ctx, rem)
				if err != nil {
					t.Fatal(err)
				}
				if scenario != "sent" {
					if err := checkUSDRemittance(ctx, tx, m); err != nil {
						t.Fatal(err)
					}
				}
				event("r", "refund", "", 400)
				if scenario == "sent" {
					check(id, 0, "paid")
					var review bool
					if err := tx.QueryRow(ctx, "SELECT recovery_required FROM usd_reward_adjustments WHERE reward_id=$1", id).Scan(&review); err != nil || !review {
						t.Fatal("missing recovery", err)
					}
				} else {
					check(id, 350, "partially_cancelled")
					if err := checkUSDRemittance(ctx, tx, m); !errors.Is(err, errRewardConflict) {
						t.Fatal("expected mismatch", err)
					}
				}
			}
		})
	}
}
