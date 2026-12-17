package httpx

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/commerce"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/jackc/pgx/v5"
)

// A05 (CM-00/CM-03): commerce 状態機械の永続化アダプタ。
// 判定は internal/commerce が正本で、ここは行ロック下で判定してから
// スナップショットと追記記録を同じトランザクションで書くことだけを担う。
// 既存 JP 注文 (review_requests 等) は移行せず従来経路のまま並走させる。
// 米国向け注文の作成入口は A08 (USD Checkout) がこのアダプタを使う。

var errCommerceCapacityFull = errors.New("commerce capacity full")

type commerceOrderInput struct {
	OrderID string
	UserID  uuid.UUID
	CoachID uuid.UUID
	Product string // standard / premium
	State   commerce.OrderState
	// IsTest は明示分類が必須。未分類を集計へ入れる経路を作らないため、
	// commerce.OrderFlags の Unknown はここで拒否する。
	IsTest     commerce.Flag
	PaidAt     *time.Time
	DeclaredAt *time.Time
	Units      []commerceUnitInput
}

type commerceUnitInput struct {
	UnitID string
	Kind   commerce.UnitKind
	State  commerce.UnitState
}

func (s *Server) createCommerceOrder(ctx context.Context, in commerceOrderInput) (db.CommerceOrder, error) {
	if in.OrderID == "" || in.UserID == uuid.Nil || in.CoachID == uuid.Nil ||
		(in.Product != "standard" && in.Product != "premium") ||
		!commerce.CanTransitionOrder(commerce.OrderUndeclared, in.State) && in.State != commerce.OrderUndeclared {
		return db.CommerceOrder{}, commerce.ErrContract
	}
	if in.IsTest != commerce.Yes && in.IsTest != commerce.No {
		return db.CommerceOrder{}, commerce.ErrContract
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return db.CommerceOrder{}, err
	}
	defer tx.Rollback(ctx)
	order, err := createCommerceOrderQ(ctx, s.q.WithTx(tx), in)
	if err != nil {
		return db.CommerceOrder{}, err
	}
	return order, tx.Commit(ctx)
}

func createCommerceOrderQ(ctx context.Context, q *db.Queries, in commerceOrderInput) (db.CommerceOrder, error) {
	order, err := q.InsertCommerceOrder(ctx, db.InsertCommerceOrderParams{
		OrderID: in.OrderID, UserID: in.UserID, CoachID: in.CoachID,
		Product: in.Product, State: string(in.State), IsTest: in.IsTest == commerce.Yes,
		PaidAt: in.PaidAt, DeclaredAt: in.DeclaredAt,
	})
	if err != nil {
		return db.CommerceOrder{}, err
	}
	for _, u := range in.Units {
		if u.UnitID == "" || (u.Kind != commerce.UnitSingle && u.Kind != commerce.UnitGroup && u.Kind != commerce.UnitSummary) {
			return db.CommerceOrder{}, commerce.ErrContract
		}
		state := u.State
		if state == "" {
			state = commerce.Unconfirmed
		}
		if _, err := q.InsertCommerceUnit(ctx, db.InsertCommerceUnitParams{
			UnitID: u.UnitID, OrderID: in.OrderID, Kind: string(u.Kind), State: string(state),
		}); err != nil {
			return db.CommerceOrder{}, err
		}
	}
	return order, nil
}

func commerceUnitFromRow(row db.CommerceUnit) commerce.Unit {
	u := commerce.Unit{
		ID: row.UnitID, OrderID: row.OrderID, Kind: commerce.UnitKind(row.Kind),
		State: commerce.UnitState(row.State), Terminal: row.Terminal,
		Fulfillment: commerce.FulfillmentState(row.FulfillmentState),
		Quality:     commerce.QualityState(row.QualityState),
		Refund:      commerce.RefundState(row.RefundState),
		Reward:      commerce.RewardState(row.RewardState),
		Quarantine:  commerce.QuarantineState(row.QuarantineState),
	}
	if row.SubmittedAt != nil {
		u.SubmittedAt = *row.SubmittedAt
	}
	if row.AnswerStartedAt != nil {
		u.AnswerStartedAt = *row.AnswerStartedAt
	}
	if row.ProvidedAt != nil {
		u.ProvidedAt = *row.ProvidedAt
	}
	if row.QualityDeadline != nil {
		u.QualityDeadline = *row.QualityDeadline
	}
	if row.FinalizedAt != nil {
		u.FinalizedAt = *row.FinalizedAt
	}
	return u
}

func commerceTimePtr(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func commerceStrPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// transitionCommerceUnit は単位遷移を原子的・冪等に保存する。同じ冪等キーの
// 再送は同じ遷移なら無操作で現在状態を返し、違う遷移なら競合として拒否する。
// 不正遷移は commerce の判定で拒否され、途中状態は残らない。
func (s *Server) transitionCommerceUnit(ctx context.Context, unitID string, to commerce.UnitState, rec commerce.Record) (db.CommerceUnit, error) {
	var out db.CommerceUnit
	err := s.tx(ctx, func(q *db.Queries) error {
		var err error
		out, err = s.transitionCommerceUnitQ(ctx, q, unitID, to, rec)
		return err
	})
	return out, err
}

// transitionCommerceUnitQ は呼び出し側のトランザクション内で単位遷移を保存する。
// 提供・失効への遷移は取引記録（A10）の収益認識も同じトランザクションで残す。
func (s *Server) transitionCommerceUnitQ(ctx context.Context, q *db.Queries, unitID string, to commerce.UnitState, rec commerce.Record) (db.CommerceUnit, error) {
	if rec.Validate() != nil {
		return db.CommerceUnit{}, commerce.ErrContract
	}
	row, err := q.GetCommerceUnitForUpdate(ctx, unitID)
	if err != nil {
		return db.CommerceUnit{}, err
	}
	if prev, err := q.GetCommerceUnitTransitionByKey(ctx, rec.IdempotencyKey); err == nil {
		if prev.UnitID != unitID || prev.ToState != string(to) || prev.RecordID != rec.ID {
			return db.CommerceUnit{}, commerce.ErrConflict
		}
		return row, nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return db.CommerceUnit{}, err
	}
	order, err := q.GetCommerceOrderForUpdate(ctx, row.OrderID)
	if err != nil {
		return db.CommerceUnit{}, err
	}
	next, tr, err := commerceUnitFromRow(row).Transition(to, rec)
	if err != nil {
		return db.CommerceUnit{}, err
	}
	updated, err := q.UpdateCommerceUnit(ctx, db.UpdateCommerceUnitParams{
		UnitID: unitID, State: string(next.State), Terminal: next.Terminal,
		FulfillmentState: string(next.Fulfillment), QualityState: string(next.Quality),
		RefundState: string(next.Refund), RewardState: string(next.Reward),
		QuarantineState: string(next.Quarantine),
		SubmittedAt:     commerceTimePtr(next.SubmittedAt), AnswerStartedAt: commerceTimePtr(next.AnswerStartedAt),
		ProvidedAt: commerceTimePtr(next.ProvidedAt), QualityDeadline: commerceTimePtr(next.QualityDeadline),
		FinalizedAt: commerceTimePtr(next.FinalizedAt),
	})
	if err != nil {
		return db.CommerceUnit{}, err
	}
	if _, err := q.InsertCommerceUnitTransition(ctx, db.InsertCommerceUnitTransitionParams{
		RecordID: rec.ID, IdempotencyKey: rec.IdempotencyKey, OrderID: row.OrderID,
		UnitID: unitID, FromState: string(tr.From), ToState: string(tr.To),
		TerminalBefore: tr.TerminalBefore, ReasonCode: rec.ReasonCode,
		ActorKind: string(rec.ActorKind), ActorID: rec.ActorID,
		RefundID: commerceStrPtr(rec.RefundID), CouponID: commerceStrPtr(rec.CouponID),
		TaxAdjustmentID: commerceStrPtr(rec.TaxAdjustmentID), ReversesEventID: commerceStrPtr(rec.ReversesEventID),
		OccurredAt: rec.At,
	}); err != nil {
		return db.CommerceUnit{}, err
	}
	// 提供完了時刻は全単位の状態から一度だけ固定し、巻き戻さない。
	units, err := q.ListCommerceUnits(ctx, row.OrderID)
	if err != nil {
		return db.CommerceUnit{}, err
	}
	states := make([]commerce.UnitState, 0, len(units))
	for _, u := range units {
		states = append(states, commerce.UnitState(u.State))
	}
	var existing time.Time
	if order.ProvisionCompletedAt != nil {
		existing = *order.ProvisionCompletedAt
	}
	if completed := commerce.FixProvisionCompletedAt(existing, states, rec.At); !completed.IsZero() && existing.IsZero() {
		if _, err := q.UpdateCommerceOrderState(ctx, db.UpdateCommerceOrderStateParams{
			OrderID: row.OrderID, State: order.State, ProvisionCompletedAt: &completed,
		}); err != nil {
			return db.CommerceUnit{}, err
		}
	}
	if err := s.recognizeOrderRecordUnitQ(ctx, q, row.OrderID, unitID, to, rec.At); err != nil {
		return db.CommerceUnit{}, err
	}
	return updated, nil
}

// transitionCommerceOrder は注文遷移を原子的・冪等に保存する。
func (s *Server) transitionCommerceOrder(ctx context.Context, orderID string, to commerce.OrderState, rec commerce.Record) (db.CommerceOrder, error) {
	var out db.CommerceOrder
	err := s.tx(ctx, func(q *db.Queries) error {
		var err error
		out, err = transitionCommerceOrderQ(ctx, q, orderID, to, rec)
		return err
	})
	return out, err
}

// transitionCommerceOrderQ は呼び出し側のトランザクション内で注文遷移を保存する。
func transitionCommerceOrderQ(ctx context.Context, q *db.Queries, orderID string, to commerce.OrderState, rec commerce.Record) (db.CommerceOrder, error) {
	if rec.Validate() != nil {
		return db.CommerceOrder{}, commerce.ErrContract
	}
	order, err := q.GetCommerceOrderForUpdate(ctx, orderID)
	if err != nil {
		return db.CommerceOrder{}, err
	}
	if prev, err := q.GetCommerceOrderTransitionByKey(ctx, rec.IdempotencyKey); err == nil {
		if prev.OrderID != orderID || prev.ToState != string(to) || prev.RecordID != rec.ID {
			return db.CommerceOrder{}, commerce.ErrConflict
		}
		return order, nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return db.CommerceOrder{}, err
	}
	if !commerce.CanTransitionOrder(commerce.OrderState(order.State), to) {
		return db.CommerceOrder{}, commerce.ErrConflict
	}
	var declaredAt *time.Time
	if to == commerce.OrderInProgress && order.DeclaredAt == nil {
		declaredAt = &rec.At
	}
	updated, err := q.UpdateCommerceOrderState(ctx, db.UpdateCommerceOrderStateParams{
		OrderID: orderID, State: string(to), DeclaredAt: declaredAt,
	})
	if err != nil {
		return db.CommerceOrder{}, err
	}
	if _, err := q.InsertCommerceOrderTransition(ctx, db.InsertCommerceOrderTransitionParams{
		RecordID: rec.ID, IdempotencyKey: rec.IdempotencyKey, OrderID: orderID,
		FromState: order.State, ToState: string(to), ReasonCode: rec.ReasonCode,
		ActorKind: string(rec.ActorKind), ActorID: rec.ActorID, OccurredAt: rec.At,
	}); err != nil {
		return db.CommerceOrder{}, err
	}
	return updated, nil
}

// recordCommercePause は運営側停止区間の開始・終了を追記する。保存済み区間と
// 合わせて再生検証し、対応しない終了・キーの使い回しは拒否する。
func (s *Server) recordCommercePause(ctx context.Context, e commerce.PauseEvent) error {
	if err := e.Validate(); err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	q := s.q.WithTx(tx)
	if _, err := q.GetCommerceOrderForUpdate(ctx, e.OrderID); err != nil {
		return err
	}
	if prev, err := q.GetCommercePauseEventByKey(ctx, e.Record.IdempotencyKey); err == nil {
		if prev.RecordID != e.Record.ID || prev.IntervalID != e.IntervalID || prev.Action != string(e.Action) {
			return commerce.ErrConflict
		}
		return tx.Commit(ctx)
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	existing, err := q.ListCommercePauseEvents(ctx, e.OrderID)
	if err != nil {
		return err
	}
	events := make([]commerce.PauseEvent, 0, len(existing)+1)
	for _, row := range existing {
		events = append(events, commercePauseFromRow(row))
	}
	events = append(events, e)
	// 再生検証: 区間の対応・順序・スコープが崩れていれば保存しない。
	from := e.EffectiveAt
	for _, ev := range events {
		if ev.EffectiveAt.Before(from) {
			from = ev.EffectiveAt
		}
	}
	until := e.Record.At
	if until.Before(from) {
		until = from
	}
	if _, err := commerce.PausedDuration(events, e.OrderID, "", commerce.AnswerClock, from, until); err != nil {
		return err
	}
	if _, err := q.InsertCommercePauseEvent(ctx, db.InsertCommercePauseEventParams{
		RecordID: e.Record.ID, IdempotencyKey: e.Record.IdempotencyKey,
		IntervalID: e.IntervalID, OrderID: e.OrderID, UnitID: commerceStrPtr(e.UnitID),
		Reason: string(e.Reason), Action: string(e.Action), EffectiveAt: e.EffectiveAt,
		EvidenceID: commerceStrPtr(e.EvidenceID), UserNotifiedAt: commerceTimePtr(e.UserNotifiedAt),
		PreventsSubmission: e.PreventsSubmission, ActorKind: string(e.Record.ActorKind),
		ActorID: e.Record.ActorID, ReasonCode: e.Record.ReasonCode, OccurredAt: e.Record.At,
	}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func commercePauseFromRow(row db.CommercePauseEvent) commerce.PauseEvent {
	e := commerce.PauseEvent{
		Record: commerce.Record{
			ID: row.RecordID, IdempotencyKey: row.IdempotencyKey, ReasonCode: row.ReasonCode,
			ActorKind: commerce.ActorKind(row.ActorKind), ActorID: row.ActorID, At: row.OccurredAt,
		},
		IntervalID: row.IntervalID, OrderID: row.OrderID,
		Reason: commerce.PauseReason(row.Reason), Action: commerce.PauseAction(row.Action),
		EffectiveAt: row.EffectiveAt, PreventsSubmission: row.PreventsSubmission,
	}
	if row.UnitID != nil {
		e.UnitID = *row.UnitID
	}
	if row.EvidenceID != nil {
		e.EvidenceID = *row.EvidenceID
	}
	if row.UserNotifiedAt != nil {
		e.UserNotifiedAt = *row.UserNotifiedAt
	}
	return e
}

// commercePaused は保存済み停止区間から、期限計算で除く時間を出す。
func (s *Server) commercePaused(ctx context.Context, q *db.Queries, orderID, unitID string, clock commerce.Clock, from, until time.Time) (time.Duration, error) {
	rows, err := q.ListCommercePauseEvents(ctx, orderID)
	if err != nil {
		return 0, err
	}
	events := make([]commerce.PauseEvent, 0, len(rows))
	for _, row := range rows {
		events = append(events, commercePauseFromRow(row))
	}
	return commerce.PausedDuration(events, orderID, unitID, clock, from, until)
}

type commerceReservationInput struct {
	ReservationID  string
	IdempotencyKey string
	CoachID        uuid.UUID
	UserID         uuid.UUID
	OrderID        string
	IsTest         commerce.Flag
	PremiumSale    bool
	Summary        bool
	Now            time.Time
}

// reserveCommerceCapacity は容量を30分仮確保する。コーチ単位 (プレミアム販売は
// 全体上限も) の advisory lock 下でスナップショットを数えて commerce の判定を
// 通してから入れるので、競合しても二重確保にならない。テスト注文は容量を
// 消費せず、集計にも入らない。
func (s *Server) reserveCommerceCapacity(ctx context.Context, in commerceReservationInput) (db.CommerceCapacityReservation, error) {
	if in.ReservationID == "" || in.IdempotencyKey == "" || in.CoachID == uuid.Nil ||
		in.UserID == uuid.Nil || in.Now.IsZero() || (in.IsTest != commerce.Yes && in.IsTest != commerce.No) {
		return db.CommerceCapacityReservation{}, commerce.ErrContract
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return db.CommerceCapacityReservation{}, err
	}
	defer tx.Rollback(ctx)
	res, err := s.reserveCommerceCapacityQ(ctx, s.q.WithTx(tx), in)
	if err != nil {
		return db.CommerceCapacityReservation{}, err
	}
	return res, tx.Commit(ctx)
}

func (s *Server) reserveCommerceCapacityQ(ctx context.Context, q *db.Queries, in commerceReservationInput) (db.CommerceCapacityReservation, error) {
	if prev, err := q.GetCommerceReservationByKey(ctx, in.IdempotencyKey); err == nil {
		if prev.ReservationID != in.ReservationID || prev.CoachID != in.CoachID || prev.UserID != in.UserID {
			return db.CommerceCapacityReservation{}, commerce.ErrConflict
		}
		return prev, nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return db.CommerceCapacityReservation{}, err
	}
	if in.IsTest == commerce.No {
		if err := q.CommerceCapacityLock(ctx, "commerce-coach:"+in.CoachID.String()); err != nil {
			return db.CommerceCapacityReservation{}, err
		}
		if in.PremiumSale {
			if err := q.CommerceCapacityLock(ctx, "commerce-premium-all"); err != nil {
				return db.CommerceCapacityReservation{}, err
			}
		}
		snap, err := s.commerceCapacitySnapshot(ctx, q, in.CoachID, in.UserID, in.Now)
		if err != nil {
			return db.CommerceCapacityReservation{}, err
		}
		if !snap.Admit(commerce.CapacityRequest{Summary: in.Summary, PremiumSale: in.PremiumSale, Now: in.Now}) {
			return db.CommerceCapacityReservation{}, errCommerceCapacityFull
		}
	}
	return q.InsertCommerceReservation(ctx, db.InsertCommerceReservationParams{
		ReservationID: in.ReservationID, IdempotencyKey: in.IdempotencyKey,
		CoachID: in.CoachID, UserID: in.UserID, OrderID: commerceStrPtr(in.OrderID),
		IsTest: in.IsTest == commerce.Yes, PremiumSale: in.PremiumSale, Summary: in.Summary,
		ReservedAt: in.Now, ExpiresAt: in.Now.Add(commerce.ReservationWindow),
	})
}

func (s *Server) commerceCapacitySnapshot(ctx context.Context, q *db.Queries, coachID, userID uuid.UUID, now time.Time) (commerce.CapacitySnapshot, error) {
	row, err := q.CommerceCapacitySnapshot(ctx, db.CommerceCapacitySnapshotParams{CoachID: coachID, UserID: userID})
	if err != nil {
		return commerce.CapacitySnapshot{}, err
	}
	rolling, err := q.ListCommerceRollingAccepted(ctx, db.ListCommerceRollingAcceptedParams{CoachID: coachID, Now: now})
	if err != nil {
		return commerce.CapacitySnapshot{}, err
	}
	reservations, err := q.ListCommerceActiveReservations(ctx, db.ListCommerceActiveReservationsParams{CoachID: coachID, Now: now})
	if err != nil {
		return commerce.CapacitySnapshot{}, err
	}
	snap := commerce.CapacitySnapshot{
		SimultaneousActive:  int(row.SimultaneousActive),
		SameUserCoachActive: int(row.SameUserCoachActive),
		PremiumUnfinished:   int(row.PremiumUnfinished),
		AllCoachPremium:     int(row.AllCoachPremium),
		ActiveReservations:  reservations,
	}
	for _, t := range rolling {
		if t != nil {
			snap.RollingAccepted = append(snap.RollingAccepted, *t)
		}
	}
	return snap, nil
}

// settleCommerceReservation は仮確保を消費・解放する。同じ結果への再送は無操作。
func (s *Server) settleCommerceReservation(ctx context.Context, reservationID, status string) (db.CommerceCapacityReservation, error) {
	if status != "consumed" && status != "released" {
		return db.CommerceCapacityReservation{}, commerce.ErrContract
	}
	return s.q.SetCommerceReservationStatus(ctx, db.SetCommerceReservationStatusParams{
		ReservationID: reservationID, Status: status,
	})
}

type commerceTickResult struct {
	ReservationsExpired int
	OrdersCanceled      int
	UnitsTransitioned   int
	RefundsExecuted     int
}

// runCommerceTick は失効タイマーと自動遷移を発火させる。既存 coaching tick
// (1分ごと) から呼ばれる。遷移は通常遷移と同じ原子的経路を通り、決定的な
// 冪等キーを使うので tick の再実行・重複実行で二重遷移にならない。
func (s *Server) runCommerceTick(ctx context.Context, now time.Time) (commerceTickResult, error) {
	var out commerceTickResult
	expired, err := s.q.ExpireCommerceReservations(ctx, now)
	if err != nil {
		return out, err
	}
	out.ReservationsExpired = int(expired)

	orders, err := s.q.ListCommerceTickOrders(ctx)
	if err != nil {
		return out, err
	}
	for _, order := range orders {
		if order.PaidAt == nil {
			continue
		}
		paused, err := s.commercePaused(ctx, s.q, order.OrderID, "", commerce.DeclarationClock, *order.PaidAt, now)
		if err != nil {
			return out, err
		}
		due, err := commerce.DueOrderCancel(commerce.PremiumOrder{
			ID: order.OrderID, State: commerce.OrderState(order.State), PaidAt: *order.PaidAt,
		}, now, paused)
		if err != nil {
			return out, err
		}
		if !due {
			continue
		}
		rec := commerceTickRecord("order:"+order.OrderID+":declaration_deadline", "declaration_deadline", now)
		if _, err := s.transitionCommerceOrder(ctx, order.OrderID, commerce.OrderCancelPending, rec); err != nil {
			if errors.Is(err, commerce.ErrConflict) {
				continue // 同時実行で既に遷移済み
			}
			return out, err
		}
		out.OrdersCanceled++
	}

	units, err := s.q.ListCommerceTickUnits(ctx)
	if err != nil {
		return out, err
	}
	for _, row := range units {
		order, err := s.q.GetCommerceOrder(ctx, row.OrderID)
		if err != nil {
			return out, err
		}
		var paidAt time.Time
		if order.PaidAt != nil {
			paidAt = *order.PaidAt
		}
		paused := map[commerce.Clock]time.Duration{}
		for _, clock := range []commerce.Clock{commerce.SubmissionClock, commerce.AnswerClock} {
			from := paidAt
			if clock == commerce.AnswerClock && row.SubmittedAt != nil {
				from = *row.SubmittedAt
			}
			if from.IsZero() || now.Before(from) {
				continue
			}
			d, err := s.commercePaused(ctx, s.q, row.OrderID, row.UnitID, clock, from, now)
			if err != nil {
				return out, err
			}
			paused[clock] = d
		}
		action, due, err := commerce.DueUnitTransition(commerceUnitFromRow(row), paidAt, now, paused)
		if err != nil {
			return out, err
		}
		if !due {
			continue
		}
		rec := commerceTickRecord(fmt.Sprintf("unit:%s:%s", row.UnitID, action.Reason), action.Reason, now)
		if _, err := s.transitionCommerceUnit(ctx, row.UnitID, action.To, rec); err != nil {
			if errors.Is(err, commerce.ErrConflict) {
				continue
			}
			return out, err
		}
		out.UnitsTransitioned++
	}
	// A12: 返金待ちになった USD 単位の返金を実行する（失敗は次回 tick で再試行）。
	out.RefundsExecuted = s.runUSDRefundTick(ctx)
	return out, nil
}

func commerceTickRecord(key, reason string, now time.Time) commerce.Record {
	return commerce.Record{
		ID: "tick:" + key, IdempotencyKey: "tick:" + key, ReasonCode: reason,
		ActorKind: commerce.ActorSystem, ActorID: "commerce-tick", At: now,
	}
}

// スタンダードもプレミアムも回答全体を一括で返す。回答と同じtxで全単位を確定する。
func (s *Server) markUSDOrderProvidedQ(ctx context.Context, q *db.Queries, requestID uuid.UUID, now time.Time, actor uuid.UUID) error {
	id := requestID.String()
	order, err := q.GetCommerceOrder(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	} // JPY
	if err != nil {
		return err
	}
	if order.CoachID != actor {
		return commerce.ErrContract
	}
	units, err := q.ListCommerceUnits(ctx, id)
	if err != nil {
		return err
	}
	if len(units) == 0 {
		return commerce.ErrContract
	}
	for _, u := range units {
		row, err := q.GetCommerceUnitForUpdate(ctx, u.UnitID)
		if err != nil {
			return err
		}
		advance := func(to commerce.UnitState) error {
			key := string(to) + ":" + row.UnitID
			_, err := s.transitionCommerceUnitQ(ctx, q, row.UnitID, to, commerce.Record{ID: key, IdempotencyKey: key, ActorKind: commerce.ActorCoach, ActorID: actor.String(), At: now, ReasonCode: "answer_returned"})
			return err
		}
		switch commerce.UnitState(row.State) {
		case commerce.AwaitingAnswer:
			if err := advance(commerce.AnswerStarted); err != nil {
				return err
			}
		case commerce.AnswerStarted:
		case commerce.Provided, commerce.QualityReview:
			continue
		default:
			return commerce.ErrContract
		}
		if err := advance(commerce.Provided); err != nil {
			return err
		}
	}
	return nil
}
