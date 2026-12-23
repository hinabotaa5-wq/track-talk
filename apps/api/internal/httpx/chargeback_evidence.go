package httpx

// #2186：異議申立て（チャージバック）への対応で使う記録を、運営者が1回で取り出せるようにする。
// 既存の記録（依頼の作成・返却・選手が回答を開いた時刻・保全ホールド、支払いと取引記録の状態）を
// 異議の支払いから引いて JSON で返す。外部へは送らない（Stripe への提出は既存のテストモード限定の経路のまま）。
// 氏名・メール・本文・動画は入れず、ID と時刻と状態だけにする。
// 返却済みの依頼ごとに、提出用の証拠記録（kind=delivery、参照 ID、SHA-256）の候補も添える。
// 運営者は内容を確認してから、既存の POST /v1/admin/coaching/fraud/evidence で保存できる。

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/hinata/track-talk/apps/api/internal/db"
)

type chargebackEvidenceReview struct {
	RequestID       uuid.UUID  `json:"request_id"`
	Plan            string     `json:"plan"`
	Status          string     `json:"status"`
	CreatedAt       time.Time  `json:"created_at"`
	StartedAt       *time.Time `json:"started_at"`
	ReturnedAt      *time.Time `json:"returned_at"`
	AthleteOpenedAt *time.Time `json:"athlete_opened_at"`
	TimedOutAt      *time.Time `json:"timed_out_at"`
	CanceledAt      *time.Time `json:"canceled_at"`
	WithdrawnAt     *time.Time `json:"withdrawn_at"`
	RetentionHoldAt *time.Time `json:"retention_hold_at"`
	VideosPurgedAt  *time.Time `json:"videos_purged_at"`
}

// chargebackEvidenceWithdrawnSummary は、退会で依頼行が消えた支払いに退会時に写した納品要約（本体 #2344）。
// ID と区分と時刻だけで、文章・動画・氏名・連絡先は持たない。
type chargebackEvidenceWithdrawnSummary struct {
	RequestID       uuid.UUID  `json:"request_id"`
	Product         string     `json:"product"`
	RequestedAt     time.Time  `json:"requested_at"`
	DeliveredAt     *time.Time `json:"delivered_at"`
	AthleteOpenedAt *time.Time `json:"athlete_opened_at"`
	CoachID         *uuid.UUID `json:"coach_id"`
	WithdrawnAt     time.Time  `json:"withdrawn_at"`
}

type chargebackEvidencePayment struct {
	Source     string     `json:"source"`
	Status     string     `json:"status"`
	Currency   string     `json:"currency"`
	Amount     int64      `json:"amount_minor"`
	PaidAt     *time.Time `json:"paid_at"`
	RefundedAt *time.Time `json:"refunded_at"`
}

type chargebackEvidenceDelivery struct {
	Kind        string    `json:"kind"`
	OrderID     string    `json:"order_id"`
	ReferenceID string    `json:"reference_id"`
	Digest      string    `json:"digest"`
	OccurredAt  time.Time `json:"occurred_at"`
}

type chargebackEvidencePack struct {
	DisputeID       string                      `json:"dispute_id"`
	DisputeStatus   string                      `json:"dispute_status"`
	DisputeReason   string                      `json:"dispute_reason"`
	DisputeAmount   int64                       `json:"dispute_amount_minor"`
	DisputeCurrency string                      `json:"dispute_currency"`
	EvidenceDueBy   *time.Time                  `json:"evidence_due_by"`
	DisputedAt      time.Time                   `json:"disputed_at"`
	Payments        []chargebackEvidencePayment `json:"payments"`
	Reviews         []chargebackEvidenceReview  `json:"reviews"`
	// 退会で依頼行が消えた支払いの納品要約（本体 #2344）。依頼行が残っている依頼は Reviews に出し、ここには出さない。
	WithdrawnSummaries []chargebackEvidenceWithdrawnSummary `json:"withdrawn_delivery_summaries"`
	Contracts          []uuid.UUID                          `json:"contracts"`
	Deliveries         []chargebackEvidenceDelivery         `json:"delivery_records"`
	Recorded           []db.FraudEvidenceRecord             `json:"recorded_evidence"`
	GeneratedAt        time.Time                            `json:"generated_at"`
}

// adminChargebackEvidencePack は GET /v1/admin/coaching/fraud/disputes/{id}/evidence-pack。
// 取り出した事実を運営操作の履歴に残す（中身は残さない）。
func (s *Server) adminChargebackEvidencePack(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	disputeID := chi.URLParam(r, "id")
	pack, err := buildChargebackEvidencePack(r.Context(), s.pool, s.q, disputeID, time.Now().UTC())
	if err != nil {
		MapDBError(w, err)
		return
	}
	err = s.tx(r.Context(), func(q *db.Queries) error {
		return recordAdminActionKey(r.Context(), q, r, admin.ID, "fraud_evidence.export", "fraud_dispute", disputeID, nil,
			map[string]any{"reviews": len(pack.Reviews), "deliveries": len(pack.Deliveries)})
	})
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, pack)
}

type chargebackEvidenceQuerier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

func buildChargebackEvidencePack(ctx context.Context, conn chargebackEvidenceQuerier, q *db.Queries, disputeID string, now time.Time) (chargebackEvidencePack, error) {
	dispute, err := q.GetFraudDispute(ctx, disputeID)
	if err != nil {
		return chargebackEvidencePack{}, err
	}
	pack := chargebackEvidencePack{
		DisputeID: dispute.DisputeID, DisputeStatus: dispute.Status, DisputeReason: dispute.Reason,
		DisputeAmount: dispute.AmountMinor, DisputeCurrency: dispute.Currency, EvidenceDueBy: dispute.EvidenceDueBy,
		DisputedAt: dispute.CreatedAt, GeneratedAt: now,
		Payments: []chargebackEvidencePayment{}, Reviews: []chargebackEvidenceReview{}, Contracts: []uuid.UUID{},
		WithdrawnSummaries: []chargebackEvidenceWithdrawnSummary{},
		Deliveries:         []chargebackEvidenceDelivery{}, Recorded: []db.FraudEvidenceRecord{},
	}
	intent := dispute.PaymentIntentID
	rows, err := conn.Query(ctx, `SELECT 'review', status, 'JPY', amount_yen::bigint, captured_at, refunded_at FROM review_payments WHERE payment_intent_id = $1
 UNION ALL SELECT 'consultation', status, 'JPY', price_yen::bigint, NULL::timestamptz, NULL::timestamptz FROM coaching_consultations WHERE payment_intent_id = $1 AND funding = 'cash'
 UNION ALL SELECT 'order', status, currency, charged_minor, contracted_at, NULL::timestamptz FROM order_records WHERE payment_id = $1
 ORDER BY 1`, intent)
	if err != nil {
		return pack, err
	}
	payments, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (chargebackEvidencePayment, error) {
		var p chargebackEvidencePayment
		err := row.Scan(&p.Source, &p.Status, &p.Currency, &p.Amount, &p.PaidAt, &p.RefundedAt)
		return p, err
	})
	if err != nil {
		return pack, err
	}
	pack.Payments = append(pack.Payments, payments...)
	targets, err := q.ListDisputeRetentionTargets(ctx, intent)
	if err != nil {
		return pack, err
	}
	var reviewIDs []uuid.UUID
	for _, t := range targets {
		switch t.Target {
		case "review":
			reviewIDs = append(reviewIDs, t.ID)
		case "contract":
			pack.Contracts = append(pack.Contracts, t.ID)
		}
	}
	if len(reviewIDs) > 0 {
		rows, err := conn.Query(ctx, `SELECT id, plan, status, created_at, started_at, returned_at, athlete_opened_at, timed_out_at, canceled_at, withdrawn_at, retention_hold_at, videos_purged_at
 FROM review_requests WHERE id = ANY($1) ORDER BY created_at, id`, reviewIDs)
		if err != nil {
			return pack, err
		}
		reviews, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (chargebackEvidenceReview, error) {
			var v chargebackEvidenceReview
			err := row.Scan(&v.RequestID, &v.Plan, &v.Status, &v.CreatedAt, &v.StartedAt, &v.ReturnedAt, &v.AthleteOpenedAt, &v.TimedOutAt, &v.CanceledAt, &v.WithdrawnAt, &v.RetentionHoldAt, &v.VideosPurgedAt)
			return v, err
		})
		if err != nil {
			return pack, err
		}
		pack.Reviews = append(pack.Reviews, reviews...)
	}
	// 証拠記録の注文 ID は、異議に紐づく注文（USD）か、無ければ支払い ID。
	orderID := intent
	if dispute.OrderID != nil && *dispute.OrderID != "" {
		orderID = *dispute.OrderID
	}
	for _, v := range pack.Reviews {
		if v.ReturnedAt == nil {
			continue
		}
		digest, err := chargebackEvidenceDigest(v)
		if err != nil {
			return pack, err
		}
		pack.Deliveries = append(pack.Deliveries, chargebackEvidenceDelivery{
			Kind: "delivery", OrderID: orderID, ReferenceID: "review_request:" + v.RequestID.String(),
			Digest: digest, OccurredAt: v.ReturnedAt.UTC(),
		})
	}
	// 退会で依頼行が消えた支払い（本体 #2344）は、退会時に写した納品要約から納品の記録を組み立てる。
	// 依頼行が残っていればそちら（上の Reviews）を使い、要約では上書きしない。
	rows, err = conn.Query(ctx, `SELECT s.request_id, s.product, s.requested_at, s.delivered_at, s.athlete_opened_at, s.coach_id, s.withdrawn_at
 FROM withdraw_delivery_summaries s
 LEFT JOIN review_payments p ON p.id = s.review_payment_id
 LEFT JOIN order_records o ON o.order_id = s.order_id
 WHERE (p.payment_intent_id = $1 OR o.payment_id = $1)
   AND NOT EXISTS (SELECT 1 FROM review_requests r WHERE r.id = s.request_id)
 ORDER BY s.requested_at, s.request_id`, intent)
	if err != nil {
		return pack, err
	}
	summaries, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (chargebackEvidenceWithdrawnSummary, error) {
		var v chargebackEvidenceWithdrawnSummary
		err := row.Scan(&v.RequestID, &v.Product, &v.RequestedAt, &v.DeliveredAt, &v.AthleteOpenedAt, &v.CoachID, &v.WithdrawnAt)
		return v, err
	})
	if err != nil {
		return pack, err
	}
	pack.WithdrawnSummaries = append(pack.WithdrawnSummaries, summaries...)
	for _, v := range summaries {
		if v.DeliveredAt == nil {
			continue
		}
		digest, err := chargebackWithdrawnSummaryDigest(v)
		if err != nil {
			return pack, err
		}
		pack.Deliveries = append(pack.Deliveries, chargebackEvidenceDelivery{
			Kind: "delivery", OrderID: orderID, ReferenceID: "review_request:" + v.RequestID.String(),
			Digest: digest, OccurredAt: v.DeliveredAt.UTC(),
		})
	}
	// 追加相談の支払いで、元の依頼・契約が退会で消えたもの（本体 #2344）。相談の行は退会後も残る（依頼者が外れるだけ）ので、
	// 相談の回答日時を納品の記録にする。元の依頼が残っていれば従来どおり元の依頼の返却を使い、ここでは足さない。
	rows, err = conn.Query(ctx, `SELECT c.id, c.review_request_id, c.contract_id, c.paid_at, c.answered_at
 FROM coaching_consultations c
 WHERE c.payment_intent_id = $1 AND c.funding = 'cash' AND c.answered_at IS NOT NULL
   AND NOT EXISTS (SELECT 1 FROM review_requests r WHERE r.id = c.review_request_id)
   AND NOT EXISTS (SELECT 1 FROM coaching_contracts ct WHERE ct.id = c.contract_id)
 ORDER BY c.answered_at, c.id`, intent)
	if err != nil {
		return pack, err
	}
	consultations, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (chargebackEvidenceConsultation, error) {
		var v chargebackEvidenceConsultation
		err := row.Scan(&v.ConsultationID, &v.ReviewRequestID, &v.ContractID, &v.PaidAt, &v.AnsweredAt)
		// 指紋が接続のタイムゾーンで変わらないよう UTC にそろえる。
		v.AnsweredAt = v.AnsweredAt.UTC()
		if v.PaidAt != nil {
			u := v.PaidAt.UTC()
			v.PaidAt = &u
		}
		return v, err
	})
	if err != nil {
		return pack, err
	}
	for _, v := range consultations {
		digest, err := chargebackDigest(v)
		if err != nil {
			return pack, err
		}
		pack.Deliveries = append(pack.Deliveries, chargebackEvidenceDelivery{
			Kind: "delivery", OrderID: orderID, ReferenceID: "coaching_consultation:" + v.ConsultationID.String(),
			Digest: digest, OccurredAt: v.AnsweredAt.UTC(),
		})
	}
	recorded, err := q.ListFraudEvidence(ctx, orderID)
	if err != nil {
		return pack, err
	}
	pack.Recorded = append(pack.Recorded, recorded...)
	return pack, nil
}

// chargebackEvidenceDigest は、1件の依頼の記録（ID・時刻・状態）の SHA-256。同じ記録からは同じ値になる。
func chargebackEvidenceDigest(v chargebackEvidenceReview) (string, error) {
	norm := func(t *time.Time) *time.Time {
		if t == nil {
			return nil
		}
		u := t.UTC().Truncate(time.Microsecond)
		return &u
	}
	c := v
	c.CreatedAt = v.CreatedAt.UTC().Truncate(time.Microsecond)
	c.StartedAt, c.ReturnedAt, c.AthleteOpenedAt = norm(v.StartedAt), norm(v.ReturnedAt), norm(v.AthleteOpenedAt)
	c.TimedOutAt, c.CanceledAt, c.WithdrawnAt = norm(v.TimedOutAt), norm(v.CanceledAt), norm(v.WithdrawnAt)
	// 保全ホールド・動画削除は異議の後に変わるので、届けた事実の指紋には入れない。
	c.RetentionHoldAt, c.VideosPurgedAt = nil, nil
	return chargebackDigest(c)
}

// chargebackEvidenceConsultation は、元の依頼・契約が退会で消えた追加相談の、納品の指紋に入れる記録。
type chargebackEvidenceConsultation struct {
	ConsultationID  uuid.UUID  `json:"consultation_id"`
	ReviewRequestID *uuid.UUID `json:"review_request_id"`
	ContractID      *uuid.UUID `json:"contract_id"`
	PaidAt          *time.Time `json:"paid_at"`
	AnsweredAt      time.Time  `json:"answered_at"`
}

// chargebackWithdrawnSummaryDigest は、退会時に写した納品要約の SHA-256。退会日時（要約を写した時刻）は届けた事実ではないので入れない。
func chargebackWithdrawnSummaryDigest(v chargebackEvidenceWithdrawnSummary) (string, error) {
	norm := func(t *time.Time) *time.Time {
		if t == nil {
			return nil
		}
		u := t.UTC().Truncate(time.Microsecond)
		return &u
	}
	c := v
	c.RequestedAt = v.RequestedAt.UTC().Truncate(time.Microsecond)
	c.DeliveredAt, c.AthleteOpenedAt = norm(v.DeliveredAt), norm(v.AthleteOpenedAt)
	c.WithdrawnAt = time.Time{}
	return chargebackDigest(c)
}

func chargebackDigest(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}
