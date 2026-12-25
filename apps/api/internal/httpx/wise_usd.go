package httpx

import (
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type wiseUSDReward struct {
	ID         uuid.UUID  `json:"id"`
	CoachID    uuid.UUID  `json:"coach_id"`
	Name       string     `json:"name"`
	Amount     int64      `json:"amount_minor"`
	Completed  time.Time  `json:"completed_at"`
	Remittance *uuid.UUID `json:"remittance_id"`
}

func (s *Server) adminWiseRewards(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	rows, err := s.pool.Query(r.Context(), `SELECT r.id,r.coach_id,coalesce(p.name,''),r.reward_amount_minor-r.cancellation_minor-r.offset_minor,r.completed_at,r.remittance_id
 FROM coach_reward_records r LEFT JOIN coach_profiles p ON p.profile_id=r.coach_id
 LEFT JOIN coach_remittances m ON m.id=r.remittance_id
 WHERE r.base_currency='USD' AND r.route='wise' AND r.status IN ('accrued','partially_cancelled')
 AND r.reward_amount_minor>r.cancellation_minor+r.offset_minor
 AND (r.remittance_id IS NULL OR (m.status IN ('pending','failed') AND m.currency='USD' AND m.route='wise' AND m.coach_id=r.coach_id))
 ORDER BY r.coach_id,r.completed_at,r.id`)
	if err != nil {
		MapDBError(w, err)
		return
	}
	rewards, err := pgx.CollectRows(rows, pgx.RowToStructByPos[wiseUSDReward])
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, 200, map[string]any{"rewards": rewards})
}

type wiseUSDRequest struct {
	CoachID    uuid.UUID   `json:"coach_id"`
	IDs        []uuid.UUID `json:"reward_ids"`
	Amount     int64       `json:"amount_minor"`
	Ref        string      `json:"external_reference"`
	Remittance *uuid.UUID  `json:"remittance_id"`
}

// 実送金は行わない。既存の送金を完了するときは、紐付く報酬の一部だけの記録を許さない。
func (s *Server) adminRecordWiseUSD(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	var in wiseUSDRequest
	err := DecodeJSON(r, &in)
	in.Ref = strings.TrimSpace(in.Ref)
	if err != nil || in.Ref == "" || utf8.RuneCountInString(in.Ref) > 200 || in.Amount <= 0 || in.CoachID == uuid.Nil || len(in.IDs) == 0 {
		Error(w, 400, "invalid_request", "送金対象・金額・参照番号を確認してください")
		return
	}
	ctx := r.Context()
	var rem db.CoachRemittance
	err = s.txRaw(ctx, func(q *db.Queries, tx pgx.Tx) error {
		if err := requireCoachRemittanceEligible(ctx, q, in.CoachID, "USD"); err != nil {
			return err
		}
		var err error
		var before any
		if in.Remittance != nil {
			rem, err = q.GetCoachRemittance(ctx, *in.Remittance)
			if err != nil {
				return err
			}
			if rem.CoachID != in.CoachID || rem.Route != "wise" || rem.Currency != "USD" || rem.AmountMinor != in.Amount || (rem.Status != "pending" && rem.Status != "failed") {
				return errRewardConflict
			}
			before = coachRemittanceJSON(rem)
		}
		// 行ロック後に再計算し、重複ID、支払済み、取消済み、別の送金への混入を拒否する。
		var valid bool
		err = tx.QueryRow(ctx, `SELECT COALESCE(count(*)=$2 AND sum(net)=$3::bigint
 AND bool_and(net>0 AND coach_id=$4 AND base_currency='USD' AND route='wise'
 AND status IN ('accrued','partially_cancelled') AND remittance_id IS NOT DISTINCT FROM $5::uuid),false)
 FROM (SELECT *,reward_amount_minor-cancellation_minor-offset_minor AS net FROM coach_reward_records
 WHERE id=ANY($1::uuid[]) ORDER BY id FOR UPDATE) selected`, in.IDs, len(in.IDs), in.Amount, in.CoachID, in.Remittance).Scan(&valid)
		if err != nil {
			return err
		}
		if !valid {
			return errRewardConflict
		}
		if in.Remittance == nil {
			id := uuid.New()
			rem, err = q.InsertCoachRemittance(ctx, db.InsertCoachRemittanceParams{ID: id, CoachID: in.CoachID, Currency: "USD", AmountMinor: in.Amount, Route: "wise", IdempotencyKey: "wise-manual:" + id.String()})
			if err != nil {
				return err
			}
			n, err := q.LinkCoachRewardsToRemittance(ctx, db.LinkCoachRewardsToRemittanceParams{RemittanceID: id, Ids: in.IDs})
			if err != nil {
				return err
			}
			if n != int64(len(in.IDs)) {
				return errRewardConflict
			}
		}
		if err := checkUSDRemittance(ctx, tx, rem); err != nil {
			return err
		}
		rem, err = q.MarkCoachRemittanceSent(ctx, db.MarkCoachRemittanceSentParams{ID: rem.ID, ExternalReference: &in.Ref, SentAt: time.Now().UTC()})
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, "UPDATE coach_remittances SET recorded_by=$2 WHERE id=$1", rem.ID, admin.ID); err != nil {
			return err
		}
		n, err := q.MarkCoachRewardsPaid(ctx, rem.ID)
		if err != nil {
			return err
		}
		if n != int64(len(in.IDs)) {
			return errRewardConflict
		}
		return recordAdminAction(ctx, q, r, admin.ID, "coach_remittance.wise_manual", "coach_remittance", rem.ID, before, coachRemittanceJSON(rem))
	})
	var pe *pgconn.PgError
	switch {
	case errors.As(err, &pe) && pe.ConstraintName == "coach_remittances_usd_wise_ref":
		Error(w, 409, "duplicate_reference", "この送金参照番号は記録済みです")
	case errors.Is(err, errCoachUnverified):
		Error(w, 409, "coach_unverified", "本人確認・税務身分が未確定のコーチは送金対象にできません")
	case errors.Is(err, errRewardConflict) || errors.Is(err, pgx.ErrNoRows):
		Error(w, 409, "reward_conflict", "送金対象と金額を再確認してください")
	case err != nil:
		MapDBError(w, err)
	default:
		JSON(w, 200, map[string]any{"remittance": coachRemittanceJSON(rem)})
	}
}
