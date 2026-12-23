package httpx

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/coachreward"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/jackc/pgx/v5"
)

// A13 (CM-07): コーチ報酬の永続化・HTTP・明細の配線。
//   - 報酬は合意通貨の基準額から coachreward の判定で計算し保存する。
//     クーポン・税・為替・手数料は差し引かない (判定パッケージが保証)。
//   - 海外は月2回締め・繰り越しなし、国内は月末締め・¥3,000未満は1回まで
//     繰り越し (coachreward.OverseasPlan / DomesticPlan)。
//   - 送金アダプタは差し替え可能な境界まで。既定は無効で、実送金はしない。
//     本人確認・税務身分が未確定のコーチは送金対象にならない (B4/B5)。
//   - 既存の国内報酬経路 (coach_earnings / coach_payouts) は変更しない。

var (
	errRewardConflict     = errors.New("coach reward conflict")
	errRewardIneligible   = errors.New("coach reward ineligible")
	errRemittanceDisabled = errors.New("remittance adapter is not configured")
	errCoachUnverified    = errors.New("coach identity or tax status is unconfirmed")
)

// rewardRemitter is the remittance adapter boundary (Wise / Stripe).
// Production wiring is intentionally absent in A13: the default sender is
// nil and sending is refused, so no real remittance can happen. Tests
// inject a fake. A real adapter is connected only after B4/B5 confirm
// identity, tax status and withholding handling.
type rewardRemitter interface {
	Send(ctx context.Context, remittance db.CoachRemittance) (externalReference string, err error)
}

type coachRewardAccrualInput struct {
	CoachID         uuid.UUID
	OrderID         string
	UnitID          string
	UnitKind        string // single | group | summary
	Product         string // standard | premium
	BaseCurrency    string
	BaseAmountMinor int64
	Outcome         coachreward.UnitOutcome
	CompletedAt     time.Time
}

// accrueCoachRewardQ calculates and persists one unit's reward in the
// agreed currency. It is idempotent per (order, unit): a replay with the
// same figures returns the existing record, a replay with different
// figures is a conflict. Ineligible outcomes accrue nothing.
func accrueCoachRewardQ(ctx context.Context, tx pgx.Tx, in coachRewardAccrualInput) (db.CoachRewardRecord, error) {
	q := db.New(tx)
	if in.BaseCurrency == "USD" {
		if err := lockRewardOrder(ctx, tx, in.OrderID); err != nil {
			return db.CoachRewardRecord{}, err
		}
	}
	rec, err := insertCoachRewardQ(ctx, q, in)
	if err != nil || in.BaseCurrency != "USD" {
		return rec, err
	}
	if err = reconcileUSDRewards(ctx, tx, in.OrderID, in.UnitID); err != nil {
		return db.CoachRewardRecord{}, err
	}
	return q.GetCoachRewardRecord(ctx, rec.ID)
}

func insertCoachRewardQ(ctx context.Context, q *db.Queries, in coachRewardAccrualInput) (db.CoachRewardRecord, error) {
	if in.CoachID == uuid.Nil || in.OrderID == "" || in.UnitID == "" || in.CompletedAt.IsZero() {
		return db.CoachRewardRecord{}, errRewardConflict
	}
	if in.UnitKind != "single" && in.UnitKind != "group" && in.UnitKind != "summary" {
		return db.CoachRewardRecord{}, errRewardConflict
	}
	if !coachreward.RewardEligible(in.Outcome) {
		return db.CoachRewardRecord{}, errRewardIneligible
	}
	base := coachreward.Money{Currency: in.BaseCurrency, Amount: in.BaseAmountMinor}
	var reward coachreward.Money
	var rateBps int64
	var err error
	switch in.Product {
	case "standard":
		rateBps = coachreward.SingleRateBasisPoints
		reward, err = coachreward.SingleReward(base)
	case "premium":
		terms, terr := q.GetCoachPremiumRewardTerms(ctx, in.CoachID)
		if errors.Is(terr, pgx.ErrNoRows) {
			return db.CoachRewardRecord{}, errRewardIneligible
		}
		if terr != nil {
			return db.CoachRewardRecord{}, terr
		}
		pt := premiumRewardTerms(terms)
		rateBps = terms.RateBps
		reward, err = coachreward.PremiumReward(base, pt)
	default:
		return db.CoachRewardRecord{}, errRewardConflict
	}
	if err != nil {
		return db.CoachRewardRecord{}, errRewardIneligible
	}

	// Route and closing plan. Domestic (JPY) coaches use the domestic
	// carry-over rule; everyone else uses the overseas twice-monthly
	// closing with no carry-over. The tax record's work country, when
	// recorded, decides; otherwise the agreed currency does.
	domestic := in.BaseCurrency == "JPY"
	if tax, terr := q.GetCoachTaxRecord(ctx, in.CoachID); terr == nil && tax.WorkCountry != "" {
		domestic = tax.WorkCountry == "JP"
	} else if terr != nil && !errors.Is(terr, pgx.ErrNoRows) {
		return db.CoachRewardRecord{}, terr
	}
	var plan coachreward.PayoutPlan
	if domestic {
		unpaid, uerr := q.CoachRewardUnpaidDomestic(ctx, in.CoachID)
		if uerr != nil {
			return db.CoachRewardRecord{}, uerr
		}
		plan = coachreward.DomesticPlan(in.CompletedAt, unpaid.UnpaidMinor+reward.Amount, unpaid.AlreadyCarriedOver)
	} else {
		plan = coachreward.OverseasPlan(in.CompletedAt)
	}

	existing, err := q.GetCoachRewardByUnit(ctx, db.GetCoachRewardByUnitParams{
		OrderID: in.OrderID, UnitID: in.UnitID,
	})
	if err == nil {
		if existing.CoachID != in.CoachID || existing.BaseCurrency != in.BaseCurrency ||
			existing.BaseAmountMinor != in.BaseAmountMinor || existing.RewardAmountMinor != reward.Amount {
			return db.CoachRewardRecord{}, errRewardConflict
		}
		return existing, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return db.CoachRewardRecord{}, err
	}
	return q.InsertCoachRewardRecord(ctx, db.InsertCoachRewardRecordParams{
		ID: uuid.New(), CoachID: in.CoachID, OrderID: in.OrderID, UnitID: in.UnitID,
		UnitKind: in.UnitKind, BaseCurrency: in.BaseCurrency,
		BaseAmountMinor: in.BaseAmountMinor, RateBps: rateBps,
		RewardAmountMinor: reward.Amount, Route: string(plan.Route),
		ClosingDate: plan.ClosingDate, PayEarliest: plan.PayEarliest, PayLatest: plan.PayLatest,
		CarriedOver: plan.CarriedOver, CompletedAt: in.CompletedAt,
		IdempotencyKey: "reward:" + in.OrderID + ":" + in.UnitID,
	})
}

func coachRewardJSON(r db.CoachRewardRecord) map[string]any {
	return map[string]any{
		"id": r.ID, "coach_id": r.CoachID, "order_id": r.OrderID, "unit_id": r.UnitID,
		"unit_kind": r.UnitKind, "base_currency": r.BaseCurrency,
		"base_amount_minor": r.BaseAmountMinor, "rate_bps": r.RateBps,
		"reward_amount_minor": r.RewardAmountMinor,
		"cancellation_minor":  r.CancellationMinor, "offset_minor": r.OffsetMinor,
		"net_amount_minor": r.RewardAmountMinor - r.CancellationMinor,
		"status":           r.Status, "route": r.Route,
		"closing_date": r.ClosingDate.Format("2006-01-02"),
		"pay_earliest": r.PayEarliest.Format("2006-01-02"),
		"pay_latest":   r.PayLatest.Format("2006-01-02"),
		"carried_over": r.CarriedOver, "completed_at": r.CompletedAt,
		"remittance_id": r.RemittanceID,
	}
}

type coachRewardAccrueReq struct {
	CoachID         uuid.UUID `json:"coach_id"`
	OrderID         string    `json:"order_id"`
	UnitID          string    `json:"unit_id"`
	UnitKind        string    `json:"unit_kind"`
	Product         string    `json:"product"`
	BaseCurrency    string    `json:"base_currency"`
	BaseAmountMinor int64     `json:"base_amount_minor"`
	Outcome         string    `json:"outcome"`
	CompletedAt     time.Time `json:"completed_at"`
}

// adminAccrueCoachReward records one completed unit's agreed-currency
// reward. The caller (order completion) supplies the base-amount snapshot
// agreed at order time; this endpoint never guesses a price.
var errRewardCoachNotFound = errors.New("reward coach not found")

func (s *Server) adminAccrueCoachReward(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	var req coachRewardAccrueReq
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	if req.UnitKind == "" {
		req.UnitKind = "single"
	}
	if req.Product == "" {
		req.Product = "standard"
	}
	if req.Outcome == "" {
		req.Outcome = string(coachreward.OutcomeCompleted)
	}
	if req.CompletedAt.IsZero() {
		req.CompletedAt = time.Now()
	}
	var rec db.CoachRewardRecord
	err := s.txRaw(r.Context(), func(q *db.Queries, tx pgx.Tx) error {
		// 実在しないコーチの報酬記録を作らない（穴調査 4-12、本体 #2060）。coach_id には FK が無い（000248）。
		if _, err := q.GetCoachProfile(r.Context(), req.CoachID); errors.Is(err, pgx.ErrNoRows) {
			return errRewardCoachNotFound
		} else if err != nil {
			return err
		}
		var err error
		rec, err = accrueCoachRewardQ(r.Context(), tx, coachRewardAccrualInput{
			CoachID: req.CoachID, OrderID: strings.TrimSpace(req.OrderID),
			UnitID: strings.TrimSpace(req.UnitID), UnitKind: req.UnitKind,
			Product: req.Product, BaseCurrency: req.BaseCurrency,
			BaseAmountMinor: req.BaseAmountMinor,
			Outcome:         coachreward.UnitOutcome(req.Outcome),
			CompletedAt:     req.CompletedAt,
		})
		if err != nil {
			return err
		}
		return recordAdminAction(r.Context(), q, r, admin.ID, "coach_reward.accrue",
			"coach_reward_record", rec.ID, nil, coachRewardJSON(rec))
	})
	if errors.Is(err, errRewardCoachNotFound) {
		Error(w, http.StatusNotFound, "coach_not_found", "コーチが見つかりません")
		return
	}
	if errors.Is(err, errRewardIneligible) {
		Error(w, http.StatusUnprocessableEntity, "reward_ineligible",
			"報酬対象ではありません（未完了・品質全額減額・プレミアム条件未確定など）")
		return
	}
	if errors.Is(err, errRewardConflict) {
		Error(w, http.StatusConflict, "reward_conflict", "同じ注文・単位の報酬が異なる内容で記録済みです")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusCreated, map[string]any{"reward": coachRewardJSON(rec)})
}

// coachRewardStatement builds statement lines with every required item
// (order, unit, base, rate, reward, cancellation, offset, remittance
// currency/amount/date) and reconciles each order against the A10
// order-record coach_reward events when they exist.
func (s *Server) coachRewardStatement(ctx context.Context, rows []db.CoachRewardRecord) ([]map[string]any, error) {
	remittances := map[uuid.UUID]db.CoachRemittance{}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		line := coachRewardJSON(row)
		line["remittance_currency"] = row.BaseCurrency
		line["remittance_amount_minor"] = row.RewardAmountMinor - row.CancellationMinor
		line["remittance_date"] = nil
		if row.RemittanceID != nil {
			rem, ok := remittances[*row.RemittanceID]
			if !ok {
				var err error
				rem, err = s.q.GetCoachRemittance(ctx, *row.RemittanceID)
				if err != nil && !errors.Is(err, pgx.ErrNoRows) {
					return nil, err
				}
				remittances[*row.RemittanceID] = rem
			}
			line["remittance_currency"] = rem.Currency
			if rem.SentAt != nil {
				line["remittance_date"] = rem.SentAt.Format("2006-01-02")
			}
		}
		// Validate the line carries every statement item in one currency.
		stmt := coachreward.StatementLine{
			OrderID: row.OrderID, Unit: row.UnitID,
			BaseAmount:         coachreward.Money{Currency: row.BaseCurrency, Amount: row.BaseAmountMinor},
			RateBasisPoints:    row.RateBps,
			RewardAmount:       coachreward.Money{Currency: row.BaseCurrency, Amount: row.RewardAmountMinor},
			CancellationAmount: coachreward.Money{Currency: row.BaseCurrency, Amount: row.CancellationMinor},
			OffsetAmount:       coachreward.Money{Currency: row.BaseCurrency, Amount: row.OffsetMinor},
			RemittanceCurrency: line["remittance_currency"].(string),
			RemittanceAmount:   coachreward.Money{Currency: row.BaseCurrency, Amount: row.RewardAmountMinor - row.CancellationMinor},
		}
		line["statement_valid"] = stmt.Validate() == nil
		total, err := s.q.OrderRecordRewardEventTotal(ctx, row.OrderID)
		if err != nil {
			return nil, err
		}
		line["order_record_event_count"] = total.EventCount
		line["order_record_reward_minor"] = total.TotalMinor
		// A10 events are captured by the order-record adapter; until an
		// event exists there is nothing to disagree with.
		line["order_record_matches"] = total.EventCount == 0 || total.TotalMinor == row.RewardAmountMinor-row.CancellationMinor
		out = append(out, line)
	}
	return out, nil
}

func (s *Server) myCoachRewards(w http.ResponseWriter, r *http.Request) {
	profile, ok := s.requireApprovedCoach(w, r)
	if !ok {
		return
	}
	rows, err := s.q.ListCoachRewardRecords(r.Context(), profile.ID)
	if err != nil {
		MapDBError(w, err)
		return
	}
	lines, err := s.coachRewardStatement(r.Context(), rows)
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{"rewards": lines})
}

func (s *Server) adminCoachRewards(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	var rows []db.CoachRewardRecord
	var err error
	if coachID := r.URL.Query().Get("coach_id"); coachID != "" {
		id, perr := uuid.Parse(coachID)
		if perr != nil {
			FieldError(w, map[string]string{"coach_id": "コーチIDを確認してください"})
			return
		}
		rows, err = s.q.ListCoachRewardRecords(r.Context(), id)
	} else {
		rows, err = s.q.ListAllCoachRewardRecords(r.Context())
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	lines, err := s.coachRewardStatement(r.Context(), rows)
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{"rewards": lines})
}

type coachRewardQualityCancelReq struct {
	ReductionMinor      int64 `json:"reduction_minor"`
	UnitAllocationMinor int64 `json:"unit_allocation_minor"`
}

// adminQualityCancelCoachReward applies a quality price reduction to a
// reward: proportional cancellation, with the already-paid part becoming
// an offset against the next payment (coachreward.CancelForQuality).
func (s *Server) adminQualityCancelCoachReward(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	var req coachRewardQualityCancelReq
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	var rec db.CoachRewardRecord
	err := s.tx(r.Context(), func(q *db.Queries) error {
		current, err := q.GetCoachRewardRecord(r.Context(), id)
		if err != nil {
			return err
		}
		alreadyPaid := int64(0)
		if current.Status == "paid" {
			alreadyPaid = current.RewardAmountMinor - current.CancellationMinor
		}
		cur := current.BaseCurrency
		cancel, err := coachreward.CancelForQuality(
			coachreward.Money{Currency: cur, Amount: current.RewardAmountMinor - current.CancellationMinor},
			coachreward.Money{Currency: cur, Amount: req.ReductionMinor},
			coachreward.Money{Currency: cur, Amount: req.UnitAllocationMinor},
			coachreward.Money{Currency: cur, Amount: alreadyPaid},
		)
		if err != nil {
			return errRewardConflict
		}
		totalCancelled := current.CancellationMinor + cancel.Cancelled.Amount
		status := "partially_cancelled"
		if totalCancelled >= current.RewardAmountMinor {
			status = "cancelled"
		} else if current.Status == "paid" {
			status = "paid"
		}
		rec, err = q.UpdateCoachRewardCancellation(r.Context(), db.UpdateCoachRewardCancellationParams{
			CancellationMinor: totalCancelled,
			OffsetMinor:       current.OffsetMinor + cancel.OffsetDue.Amount,
			Status:            status, ID: id,
		})
		if err != nil {
			return err
		}
		return recordAdminAction(r.Context(), q, r, admin.ID, "coach_reward.quality_cancel",
			"coach_reward_record", rec.ID, coachRewardJSON(current), coachRewardJSON(rec))
	})
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusNotFound, "not_found", "報酬記録が見つかりません")
		return
	}
	if errors.Is(err, errRewardConflict) {
		Error(w, http.StatusUnprocessableEntity, "reward_cancel_invalid", "減額の内容を確認してください")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{"reward": coachRewardJSON(rec)})
}

// coachRemittanceEligible is the B4/B5 boundary: a coach whose identity
// or tax status is unconfirmed is never a remittance target.
func coachRemittanceEligible(tax db.CoachTaxRecord) bool {
	rec := coachreward.CoachTaxRecord{
		CoachID: tax.CoachID.String(), WorkCountry: tax.WorkCountry,
		WorkState: tax.WorkState, WorkCity: tax.WorkCity,
		TaxStatus: coachreward.TaxStatus(tax.TaxStatus), ConfirmedAt: tax.ConfirmedAt,
	}
	return tax.IdentityVerifiedAt != nil && rec.Sellable()
}

func requireCoachRemittanceEligible(ctx context.Context, q *db.Queries, coachID uuid.UUID, currency string) error {
	tax, err := q.GetCoachTaxRecord(ctx, coachID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !coachRemittanceEligible(tax)) {
		return errCoachUnverified
	}
	if err != nil || currency != "USD" {
		return err
	}
	row, err := q.GetCoachMatrix(ctx, coachID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && len(coachMatrixDomain(row, "").PaymentOnlyReasons()) > 0) {
		return errCoachUnverified
	}
	return err
}

type coachRemittanceCreateReq struct {
	CoachID         uuid.UUID `json:"coach_id"`
	Currency        string    `json:"currency"`
	ClosingOnBefore string    `json:"closing_on_or_before"` // YYYY-MM-DD; default today
	IdempotencyKey  string    `json:"idempotency_key"`
}

// adminCreateCoachRemittance bundles payable rewards into one pending
// remittance. It never sends money; sending is a separate adapter call.
func (s *Server) adminCreateCoachRemittance(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	var req coachRemittanceCreateReq
	if err := DecodeJSON(r, &req); err != nil || req.CoachID == uuid.Nil || req.Currency == "" {
		FieldError(w, map[string]string{"coach_id": "コーチと通貨を指定してください"})
		return
	}
	closing := time.Now()
	if req.ClosingOnBefore != "" {
		parsed, err := time.Parse("2006-01-02", req.ClosingOnBefore)
		if err != nil {
			FieldError(w, map[string]string{"closing_on_or_before": "締め日を確認してください"})
			return
		}
		closing = parsed
	}
	key := strings.TrimSpace(req.IdempotencyKey)
	if key == "" {
		key = "remittance:" + req.CoachID.String() + ":" + req.Currency + ":" + closing.Format("2006-01-02")
	}
	var rem db.CoachRemittance
	err := s.tx(r.Context(), func(q *db.Queries) error {
		if existing, err := q.GetCoachRemittanceByKey(r.Context(), key); err == nil {
			rem = existing
			return nil
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err := requireCoachRemittanceEligible(r.Context(), q, req.CoachID, req.Currency); err != nil {
			return err
		}
		rows, err := q.ListPayableCoachRewards(r.Context(), db.ListPayableCoachRewardsParams{
			CoachID: req.CoachID, BaseCurrency: req.Currency, ClosingOnOrBefore: closing,
		})
		if err != nil {
			return err
		}
		var total int64
		ids := make([]uuid.UUID, 0, len(rows))
		route := string(coachreward.RouteWise)
		for _, row := range rows {
			net := row.RewardAmountMinor - row.CancellationMinor - row.OffsetMinor
			if net <= 0 {
				continue
			}
			total += net
			ids = append(ids, row.ID)
			route = row.Route
		}
		if total <= 0 || len(ids) == 0 {
			return errRewardIneligible
		}
		rem, err = q.InsertCoachRemittance(r.Context(), db.InsertCoachRemittanceParams{
			ID: uuid.New(), CoachID: req.CoachID, Currency: req.Currency,
			AmountMinor: total, Route: route, IdempotencyKey: key,
		})
		if err != nil {
			return err
		}
		n, err := q.LinkCoachRewardsToRemittance(r.Context(), db.LinkCoachRewardsToRemittanceParams{
			RemittanceID: rem.ID, Ids: ids,
		})
		if err != nil {
			return err
		}
		if n != int64(len(ids)) {
			return errRewardConflict
		}
		return recordAdminAction(r.Context(), q, r, admin.ID, "coach_remittance.create",
			"coach_remittance", rem.ID, nil, coachRemittanceJSON(rem))
	})
	if errors.Is(err, errCoachUnverified) {
		Error(w, http.StatusConflict, "coach_unverified",
			"本人確認・税務身分が未確定のコーチは送金対象にできません")
		return
	}
	if errors.Is(err, errRewardIneligible) {
		Error(w, http.StatusUnprocessableEntity, "no_payable_rewards", "送金対象の報酬がありません")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusCreated, map[string]any{"remittance": coachRemittanceJSON(rem)})
}

func coachRemittanceJSON(r db.CoachRemittance) map[string]any {
	return map[string]any{
		"id": r.ID, "coach_id": r.CoachID, "currency": r.Currency,
		"amount_minor": r.AmountMinor, "route": r.Route, "status": r.Status,
		"attempts": r.Attempts, "failure_reason": r.FailureReason,
		"external_reference": r.ExternalReference, "sent_at": r.SentAt,
		"created_at": r.CreatedAt,
	}
}

// adminSendCoachRemittance runs the remittance adapter once. With no
// adapter configured (the A13 default) it refuses and the remittance
// stays pending: no real money moves. A failed attempt is recorded and
// may be resent with the same amount, currency and idempotency key; a
// sent remittance is never resent.
func (s *Server) adminSendCoachRemittance(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	current, err := s.q.GetCoachRemittance(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusNotFound, "not_found", "送金記録が見つかりません")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	if current.Status == "sent" {
		Error(w, http.StatusConflict, "remittance_already_sent", "送金済みのため再送できません")
		return
	}
	// Re-check the B4/B5 boundary at send time, not only at creation.
	err = requireCoachRemittanceEligible(r.Context(), s.q, current.CoachID, current.Currency)
	if errors.Is(err, errCoachUnverified) {
		Error(w, http.StatusConflict, "coach_unverified",
			"本人確認・税務身分が未確定のコーチは送金対象にできません")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	if s.rewardRemitter == nil {
		Error(w, http.StatusServiceUnavailable, "remittance_disabled",
			"送金アダプタが未接続のため送金しません（実送金は行いません）")
		return
	}
	// Domain guard: only a failed remittance may be resent, unchanged.
	probe := coachreward.Remittance{
		ID: current.ID.String(), IdempotencyKey: current.IdempotencyKey,
		Route:    coachreward.Route(current.Route),
		Amount:   coachreward.Money{Currency: current.Currency, Amount: current.AmountMinor},
		Status:   coachreward.RemittanceStatus(current.Status),
		Attempts: int(current.Attempts),
	}
	if current.Status == "failed" {
		if err := probe.Resend(); err != nil {
			Error(w, http.StatusConflict, "remittance_not_resendable", "再送できない状態です")
			return
		}
	}
	var rem db.CoachRemittance
	var ref string
	var sendErr error
	if current.Currency != "USD" {
		ref, sendErr = s.rewardRemitter.Send(r.Context(), current)
	}
	err = s.txRaw(r.Context(), func(q *db.Queries, tx pgx.Tx) error {
		if current.Currency == "USD" {
			locked, err := q.GetCoachRemittance(r.Context(), id)
			if err != nil {
				return err
			}
			if locked.Status != current.Status || locked.AmountMinor != current.AmountMinor {
				return errRewardConflict
			}
			if err = checkUSDRemittance(r.Context(), tx, locked); err != nil {
				return err
			}
			ref, sendErr = s.rewardRemitter.Send(r.Context(), current)
		}
		var err error
		if sendErr != nil {
			rem, err = q.MarkCoachRemittanceFailed(r.Context(), db.MarkCoachRemittanceFailedParams{
				FailureReason: "adapter_error", ID: id,
			})
			if err != nil {
				return err
			}
		} else {
			var refPtr *string
			if ref != "" {
				refPtr = &ref
			}
			rem, err = q.MarkCoachRemittanceSent(r.Context(), db.MarkCoachRemittanceSentParams{
				ExternalReference: refPtr, SentAt: time.Now(), ID: id,
			})
			if err != nil {
				return err
			}
			if _, err := q.MarkCoachRewardsPaid(r.Context(), id); err != nil {
				return err
			}
		}
		return recordAdminAction(r.Context(), q, r, admin.ID, "coach_remittance.send",
			"coach_remittance", rem.ID, coachRemittanceJSON(current), coachRemittanceJSON(rem))
	})
	if errors.Is(err, errRewardConflict) {
		Error(w, http.StatusConflict, "remittance_mismatch", "送金記録と現在の報酬残額が一致しません")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{"remittance": coachRemittanceJSON(rem)})
}

type coachTaxRecordReq struct {
	WorkCountry        string     `json:"work_country"`
	WorkState          string     `json:"work_state"`
	WorkCity           string     `json:"work_city"`
	TaxStatus          string     `json:"tax_status"`
	IdentityVerifiedAt *time.Time `json:"identity_verified_at"`
	ConfirmedAt        *time.Time `json:"confirmed_at"`
}

// adminUpsertCoachTaxRecord records work location / tax status / identity
// verification results. Recording is wiring only: the confirmation work
// itself and any coach outreach are B4 and are not done here.
func (s *Server) adminUpsertCoachTaxRecord(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	coachID, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	var req coachTaxRecordReq
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	if req.TaxStatus == "" {
		req.TaxStatus = string(coachreward.TaxStatusUnconfirmed)
	}
	switch coachreward.TaxStatus(req.TaxStatus) {
	case coachreward.TaxStatusUnconfirmed, coachreward.TaxStatusUSPerson, coachreward.TaxStatusForeign:
	default:
		FieldError(w, map[string]string{"tax_status": "税務身分を確認してください"})
		return
	}
	var rec db.CoachTaxRecord
	err := s.tx(r.Context(), func(q *db.Queries) error {
		var err error
		rec, err = q.UpsertCoachTaxRecord(r.Context(), db.UpsertCoachTaxRecordParams{
			CoachID: coachID, WorkCountry: strings.ToUpper(strings.TrimSpace(req.WorkCountry)),
			WorkState: strings.TrimSpace(req.WorkState), WorkCity: strings.TrimSpace(req.WorkCity),
			TaxStatus: req.TaxStatus, IdentityVerifiedAt: req.IdentityVerifiedAt,
			ConfirmedAt: req.ConfirmedAt, UpdatedBy: &admin.ID,
		})
		if err != nil {
			return err
		}
		return recordAdminAction(r.Context(), q, r, admin.ID, "coach_tax_record.upsert",
			"coach", coachID, nil, coachTaxRecordJSON(rec))
	})
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{"tax_record": coachTaxRecordJSON(rec)})
}

func coachTaxRecordJSON(t db.CoachTaxRecord) map[string]any {
	rec := coachreward.CoachTaxRecord{
		CoachID: t.CoachID.String(), WorkCountry: t.WorkCountry, WorkState: t.WorkState,
		WorkCity: t.WorkCity, TaxStatus: coachreward.TaxStatus(t.TaxStatus),
		ConfirmedAt: t.ConfirmedAt,
	}
	return map[string]any{
		"coach_id": t.CoachID, "work_country": t.WorkCountry, "work_state": t.WorkState,
		"work_city": t.WorkCity, "tax_status": t.TaxStatus,
		"identity_verified_at": t.IdentityVerifiedAt, "confirmed_at": t.ConfirmedAt,
		"sellable": rec.Sellable(), "remittance_eligible": coachRemittanceEligible(t),
		"withholding_required": rec.WithholdingRequired(),
	}
}

type coachPremiumTermsReq struct {
	RateBps             int64      `json:"rate_bps"`
	UnitAllocationFixed bool       `json:"unit_allocation_fixed"`
	ExpiryFixed         bool       `json:"expiry_fixed"`
	RefundFixed         bool       `json:"refund_fixed"`
	QualityCancelFixed  bool       `json:"quality_cancel_fixed"`
	ConfirmedAt         *time.Time `json:"confirmed_at"`
}

func (s *Server) adminUpsertCoachPremiumTerms(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	coachID, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	var req coachPremiumTermsReq
	if err := DecodeJSON(r, &req); err != nil || req.RateBps < 0 || req.RateBps > 10000 {
		FieldError(w, map[string]string{"rate_bps": "報酬率を確認してください"})
		return
	}
	var rec db.CoachPremiumRewardTerm
	err := s.tx(r.Context(), func(q *db.Queries) error {
		var err error
		rec, err = q.UpsertCoachPremiumRewardTerms(r.Context(), db.UpsertCoachPremiumRewardTermsParams{
			CoachID: coachID, RateBps: req.RateBps,
			UnitAllocationFixed: req.UnitAllocationFixed, ExpiryFixed: req.ExpiryFixed,
			RefundFixed: req.RefundFixed, QualityCancelFixed: req.QualityCancelFixed,
			ConfirmedAt: req.ConfirmedAt, UpdatedBy: &admin.ID,
		})
		if err != nil {
			return err
		}
		return recordAdminAction(r.Context(), q, r, admin.ID, "coach_premium_terms.upsert",
			"coach", coachID, nil, map[string]any{
				"rate_bps": rec.RateBps, "confirmed_at": rec.ConfirmedAt,
			})
	})
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{"premium_terms": map[string]any{
		"coach_id": rec.CoachID, "rate_bps": rec.RateBps,
		"unit_allocation_fixed": rec.UnitAllocationFixed, "expiry_fixed": rec.ExpiryFixed,
		"refund_fixed": rec.RefundFixed, "quality_cancel_fixed": rec.QualityCancelFixed,
		"confirmed_at": rec.ConfirmedAt,
	}})
}

func premiumRewardTerms(terms db.CoachPremiumRewardTerm) coachreward.PremiumTerms {
	return coachreward.PremiumTerms{
		Confirmed:           terms.ConfirmedAt != nil,
		RateBasisPoints:     terms.RateBps,
		UnitAllocationFixed: terms.UnitAllocationFixed,
		ExpiryFixed:         terms.ExpiryFixed,
		RefundFixed:         terms.RefundFixed,
		QualityCancelFixed:  terms.QualityCancelFixed,
	}
}
