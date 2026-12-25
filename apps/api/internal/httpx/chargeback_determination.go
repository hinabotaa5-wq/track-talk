package httpx

// 本体 #1982：チャージバック（引戻し）確定時のコーチ報酬差引き。
//
// 規約第7条第7項（国内）・Coach Terms clause 5（海外）に合わせ、次の経路を作る。
//   - 運営者が lost（引戻し確定）の dispute について「コーチ起因か」と理由を入力する（判定）。
//   - コーチ起因なら、対象報酬ごとに floor(報酬額 × min(引戻し額, 支払額) ÷ 支払額) を
//     既存の相殺台帳（coach_refund_adjustments、kind='chargeback_offset'）に積む。手数料は含めない。
//     同じ報酬への既存の差引き（通常返金・他の判定・除外済み）と合わせて報酬額を超えない。
//   - 判定から7日間（168時間）と、未解決の異議がある間は、相殺を適用せず、対象報酬も送金しない
//     （chargeback_holds ビュー。国内一括送金・Wise 手動記録・送金プレビュー・精算可能額で共通）。
//   - コーチへ重要通知し、コーチは報酬画面から異議を申し立てられる。運営者は維持（再開）か取消で答える。
//   - dispute が後から won になったとき、または運営者が判定を取り消したときは、未適用分を取消記録で消し、
//     適用済み分は補償報酬として次の支払いで戻す（返金失敗時の復元 compensateFailedRefund と同じ形）。
//
// 対象は円建ての添削（review_payments）と追加質問（coaching_consultations、funding='cash'）の支払いだけ。
// USD 注文・継続プラン／サポート契約の支払い・JPY 以外の dispute は 422 で明示的に拒否する。

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/mail"
	"github.com/hinata/track-talk/apps/api/internal/push"
	"github.com/hinata/track-talk/apps/api/internal/stripe"
)

// chargebackHold は通知から相殺を適用するまでの猶予（運営者判断で変更可。PR・報告に明記）。
const chargebackHold = 168 * time.Hour

const (
	chargebackNoticeTitle   = "チャージバックによる報酬の差引きのお知らせ"
	chargebackRestoreTitle  = "チャージバックによる報酬の差引きを取り消しました"
	chargebackRestoreBody   = "まだ差し引いていない分は取り消し、差し引いた分は次の支払いで戻します。"
	chargebackResolvedTitle = "報酬の差引きへの異議を確認しました"
	chargebackResolvedBody  = "判断を維持し、差引きを再開します。回答は報酬画面で確認できます。"
	chargebackObjectionMail = "コーチが報酬の差引きに異議を申し立てました"
)

// chargebackNoticeBody は差引き通知の本文。判断理由は運営者の自由文なので訳さない（既存慣行）。
func chargebackNoticeBody(disputeYen, offsetYen int64, reason string) string {
	return "引戻し額 ¥" + formatYen64(disputeYen) + "、差引き額 ¥" + formatYen64(offsetYen) +
		"。理由：" + reason + "。通知から7日間は差し引きません。異議は報酬画面から申し立てられます。"
}

type chargebackDetermination struct {
	ID             uuid.UUID  `json:"id"`
	DisputeID      string     `json:"dispute_id"`
	CoachID        *uuid.UUID `json:"coach_id"`
	Responsible    bool       `json:"responsible"`
	Reason         string     `json:"reason"`
	DisputeYen     int64      `json:"dispute_yen"`
	OffsetYen      int64      `json:"offset_yen"`
	CreatedAt      time.Time  `json:"created_at"`
	NotifiedAt     *time.Time `json:"notified_at"`
	HoldUntil      *time.Time `json:"hold_until"`
	Objection      *string    `json:"objection"`
	ObjectedAt     *time.Time `json:"objected_at"`
	ResolvedAt     *time.Time `json:"resolved_at"`
	Resolution     *string    `json:"resolution"`
	ReversedAt     *time.Time `json:"reversed_at"`
	ReversalReason *string    `json:"reversal_reason"`
	// State は画面用の状態：reversed（取消済み）／objection（異議の回答待ち）／hold（猶予中）／active（相殺の対象）。
	State string `json:"state"`
}

const chargebackDeterminationColumns = `id,dispute_id,coach_id,responsible,reason,dispute_yen,offset_yen,created_at,notified_at,objection,objected_at,resolved_at,resolution,reversed_at,reversal_reason`

func scanChargebackDetermination(row pgx.Row) (chargebackDetermination, error) {
	var d chargebackDetermination
	err := row.Scan(&d.ID, &d.DisputeID, &d.CoachID, &d.Responsible, &d.Reason, &d.DisputeYen, &d.OffsetYen,
		&d.CreatedAt, &d.NotifiedAt, &d.Objection, &d.ObjectedAt, &d.ResolvedAt, &d.Resolution, &d.ReversedAt, &d.ReversalReason)
	if err != nil {
		return d, err
	}
	d.fillState(time.Now())
	return d, nil
}

func (d *chargebackDetermination) fillState(now time.Time) {
	if d.NotifiedAt != nil {
		t := d.NotifiedAt.Add(chargebackHold)
		d.HoldUntil = &t
	}
	switch {
	case d.ReversedAt != nil:
		d.State = "reversed"
	case d.Objection != nil && d.ResolvedAt == nil:
		d.State = "objection"
	case d.HoldUntil == nil || now.Before(*d.HoldUntil):
		d.State = "hold"
	default:
		d.State = "active"
	}
}

// chargebackError は判定まわりの業務エラー（HTTP の状態とコード）。
type chargebackError struct {
	status        int
	code, message string
}

func (e chargebackError) Error() string { return e.code }

var (
	errChargebackNotFound        = chargebackError{http.StatusNotFound, "not_found", "見つかりませんでした"}
	errChargebackNotLost         = chargebackError{http.StatusConflict, "dispute_not_lost", "引戻しが確定（lost）した異議だけ判定できます"}
	errChargebackCurrency        = chargebackError{http.StatusUnprocessableEntity, "chargeback_currency_unsupported", "円建て以外の異議は判定の対象外です"}
	errChargebackPayment         = chargebackError{http.StatusUnprocessableEntity, "chargeback_payment_unsupported", "添削・追加質問（円建て）の支払い以外は判定の対象外です"}
	errChargebackExists          = chargebackError{http.StatusConflict, "determination_exists", "この異議には別の内容の判定があります。取り消してから判定し直してください"}
	errChargebackNoObjection     = chargebackError{http.StatusConflict, "no_pending_objection", "回答待ちの異議がありません"}
	errChargebackAlreadyReversed = chargebackError{http.StatusConflict, "determination_reversed", "この判定は取り消し済みです"}
)

func writeChargebackError(w http.ResponseWriter, err error) bool {
	if err == nil {
		return false
	}
	var ce chargebackError
	if errors.As(err, &ce) {
		Error(w, ce.status, ce.code, ce.message)
		return true
	}
	MapDBError(w, err)
	return true
}

func chargebackText(v string) (string, bool) {
	v = strings.TrimSpace(v)
	return v, v != "" && utf8.RuneCountInString(v) <= 1000
}

// chargebackPayment は dispute の payment_intent から円建ての添削・追加質問の支払いを特定する。
func chargebackPayment(ctx context.Context, tx pgx.Tx, intent string) (source string, payment uuid.UUID, paid int64, coach *uuid.UUID, err error) {
	err = tx.QueryRow(ctx, `SELECT p.id,p.amount_yen,rr.coach_id FROM review_payments p LEFT JOIN review_requests rr ON rr.id=p.request_id WHERE p.payment_intent_id=$1 ORDER BY p.created_at DESC LIMIT 1`, intent).Scan(&payment, &paid, &coach)
	if err == nil {
		return "review", payment, paid, coach, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return
	}
	err = tx.QueryRow(ctx, `SELECT id,price_yen,coach_id FROM coaching_consultations WHERE payment_intent_id=$1 AND funding='cash' ORDER BY created_at DESC LIMIT 1`, intent).Scan(&payment, &paid, &coach)
	if err == nil {
		return "consultation", payment, paid, coach, nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		err = errChargebackPayment
	}
	return
}

func activeChargebackDetermination(ctx context.Context, tx pgx.Tx, disputeID string) (chargebackDetermination, error) {
	return scanChargebackDetermination(tx.QueryRow(ctx, `SELECT `+chargebackDeterminationColumns+` FROM dispute_coach_determinations WHERE dispute_id=$1 AND reversed_at IS NULL FOR UPDATE`, disputeID))
}

// determineChargeback は判定を1件記録し、コーチ起因なら相殺台帳に差引きを積む。
// 同じ内容の再送は既存の判定を返す（created=false）。違う内容は 409。
func determineChargeback(ctx context.Context, tx pgx.Tx, disputeID string, responsible bool, reason string) (chargebackDetermination, bool, error) {
	var amount int64
	var currency, status, intent string
	err := tx.QueryRow(ctx, `SELECT amount_minor,currency,status,payment_intent_id FROM fraud_disputes WHERE dispute_id=$1 FOR UPDATE`, disputeID).Scan(&amount, &currency, &status, &intent)
	if errors.Is(err, pgx.ErrNoRows) {
		return chargebackDetermination{}, false, errChargebackNotFound
	}
	if err != nil {
		return chargebackDetermination{}, false, err
	}
	if existing, err := activeChargebackDetermination(ctx, tx, disputeID); err == nil {
		if existing.Responsible == responsible && existing.Reason == reason {
			return existing, false, nil
		}
		return chargebackDetermination{}, false, errChargebackExists
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return chargebackDetermination{}, false, err
	}
	if !strings.EqualFold(currency, "JPY") {
		return chargebackDetermination{}, false, errChargebackCurrency
	}
	if status != "lost" {
		return chargebackDetermination{}, false, errChargebackNotLost
	}
	source, payment, paid, coach, err := chargebackPayment(ctx, tx, intent)
	if err != nil {
		return chargebackDetermination{}, false, err
	}
	// 判定の時点で報酬が未記録なら、先に記録してから計算する（回答前なら報酬が無く差引き0）。
	if _, err := recordCoachEarningsWith(ctx, db.New(tx)); err != nil {
		return chargebackDetermination{}, false, err
	}
	type earning struct {
		id       uuid.UUID
		coach    *uuid.UUID
		amount   int64
		excluded bool
	}
	rows, err := tx.Query(ctx, `SELECT e.id,e.coach_id,e.amount_yen,EXISTS(SELECT 1 FROM captured_refund_earnings f WHERE f.earning_id=e.id AND f.excluded) FROM coach_earnings e WHERE
 ($1='review' AND e.source='review' AND e.id IN (SELECT earning_id FROM review_payment_earning_links WHERE payment_id=$2)) OR
 ($1='consultation' AND e.source='consultation' AND e.consultation_id=$2) ORDER BY e.created_at,e.id FOR UPDATE OF e`, source, payment)
	if err != nil {
		return chargebackDetermination{}, false, err
	}
	earnings, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (earning, error) {
		var e earning
		err := row.Scan(&e.id, &e.coach, &e.amount, &e.excluded)
		return e, err
	})
	if err != nil {
		return chargebackDetermination{}, false, err
	}
	for _, e := range earnings {
		if e.coach != nil {
			coach = e.coach
			break
		}
	}
	disputeYen := min(amount, paid)
	id := uuid.New()
	if _, err := tx.Exec(ctx, `INSERT INTO dispute_coach_determinations(id,dispute_id,coach_id,responsible,reason,dispute_yen,notified_at) VALUES($1,$2,$3,$4,$5,$6,now())`,
		id, disputeID, coach, responsible, reason, disputeYen); err != nil {
		return chargebackDetermination{}, false, err
	}
	var total int64
	if responsible && paid > 0 {
		for _, e := range earnings {
			target := e.amount * disputeYen / paid
			var deducted int64
			if e.excluded {
				deducted = e.amount
			} else if err := tx.QueryRow(ctx, `SELECT COALESCE(sum(x.amount_yen-COALESCE(c.amount_yen,0)),0)::bigint FROM coach_refund_adjustments x LEFT JOIN coach_refund_cancellations c ON c.adjustment_id=x.id
 WHERE x.earning_id=$1 AND x.kind IN ('refund_offset','chargeback_offset')`, e.id).Scan(&deducted); err != nil {
				return chargebackDetermination{}, false, err
			}
			n := min(target, e.amount-deducted)
			if n <= 0 {
				continue
			}
			if _, err := tx.Exec(ctx, `INSERT INTO coach_refund_adjustments(id,determination_id,earning_id,coach_id,kind,amount_yen) VALUES($1,$2,$3,$4,'chargeback_offset',$5)`,
				uuid.New(), id, e.id, e.coach, n); err != nil {
				return chargebackDetermination{}, false, err
			}
			total += n
		}
		if _, err := tx.Exec(ctx, `UPDATE dispute_coach_determinations SET offset_yen=$2 WHERE id=$1`, id, total); err != nil {
			return chargebackDetermination{}, false, err
		}
	}
	det, err := scanChargebackDetermination(tx.QueryRow(ctx, `SELECT `+chargebackDeterminationColumns+` FROM dispute_coach_determinations WHERE id=$1`, id))
	return det, true, err
}

// restoreChargebackDetermination は判定を取り消し、差引きを戻す。取り消し済みなら何もしない（restored=false）。
// 未適用分は取消記録、適用済み分は補償報酬（次の支払いで戻す）。過去の送金は書き換えない。
func restoreChargebackDetermination(ctx context.Context, tx pgx.Tx, id uuid.UUID, reason string) (chargebackDetermination, bool, error) {
	det, err := scanChargebackDetermination(tx.QueryRow(ctx, `UPDATE dispute_coach_determinations SET reversed_at=now(),reversal_reason=$2 WHERE id=$1 AND reversed_at IS NULL RETURNING `+chargebackDeterminationColumns, id, reason))
	if errors.Is(err, pgx.ErrNoRows) {
		return chargebackDetermination{}, false, nil
	}
	if err != nil {
		return chargebackDetermination{}, false, err
	}
	rows, err := tx.Query(ctx, `SELECT id,coach_id,amount_yen,applied_yen FROM coach_refund_adjustments WHERE determination_id=$1 AND kind='chargeback_offset' ORDER BY created_at,id FOR UPDATE`, id)
	if err != nil {
		return det, false, err
	}
	type debt struct {
		id              uuid.UUID
		coach           *uuid.UUID
		amount, applied int
	}
	debts, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (debt, error) {
		var d debt
		err := row.Scan(&d.id, &d.coach, &d.amount, &d.applied)
		return d, err
	})
	if err != nil {
		return det, false, err
	}
	for _, d := range debts {
		if d.amount > d.applied {
			if _, err := tx.Exec(ctx, `INSERT INTO coach_refund_cancellations(id,adjustment_id,determination_id,amount_yen) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, uuid.New(), d.id, id, d.amount-d.applied); err != nil {
				return det, false, err
			}
		}
		if d.applied > 0 {
			var exists bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM coach_refund_compensations WHERE adjustment_id=$1)`, d.id).Scan(&exists); err != nil {
				return det, false, err
			}
			if exists {
				continue
			}
			earning := uuid.New()
			if _, err := tx.Exec(ctx, `INSERT INTO coach_earnings(id,coach_id,source,gross_yen,share_percent,amount_yen,confirmed_at) VALUES($1,$2,'refund_compensation',$3,100,$3,now())`, earning, d.coach, d.applied); err != nil {
				return det, false, err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO coach_refund_compensations(id,adjustment_id,determination_id,earning_id,amount_yen) VALUES($1,$2,$3,$4,$5)`, uuid.New(), d.id, id, earning, d.applied); err != nil {
				return det, false, err
			}
		}
	}
	return det, true, nil
}

func (s *Server) notifyChargebackRestored(ctx context.Context, det chargebackDetermination) {
	if !det.Responsible || det.CoachID == nil {
		return
	}
	s.notify(ctx, *det.CoachID, notifyImportant, push.Message{
		Title: chargebackRestoreTitle, Body: chargebackRestoreBody,
		URL: "/coach/payouts", Tag: "chargeback-restore-" + det.ID.String(),
	}, 24*time.Hour)
}

// restoreWonChargeback は、dispute が won になった webhook で有効な判定を自動で取り消す。再送しても1回だけ。
func (s *Server) restoreWonChargeback(ctx context.Context, ev stripe.Event) error {
	d, ok := parseFraudDispute(ev)
	if !ok || d.Status != "won" {
		return nil
	}
	// #2088: チャージバックで取り消した grant・相殺を戻す（判定の有無によらない）。
	var intent struct {
		PaymentIntent string `json:"payment_intent"`
	}
	// 失敗しても判定の取消しは巻き戻さず、Webhook には 200 を返す。失敗は記録して毎分の処理で
	// 成功するまで復元し直す（本体 #2489。Stripe の再送には頼らない）。
	if json.Unmarshal(ev.Data.Object, &intent) == nil && intent.PaymentIntent != "" {
		s.restoreReferralGrantsForDispute(ctx, intent.PaymentIntent, d.ID)
	}
	var restored bool
	var det chargebackDetermination
	err := s.refundTx(ctx, func(tx pgx.Tx) error {
		active, err := activeChargebackDetermination(ctx, tx, d.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		det, restored, err = restoreChargebackDetermination(ctx, tx, active.ID, "dispute_won")
		return err
	})
	if err != nil {
		return err
	}
	if restored {
		s.notifyChargebackRestored(ctx, det)
	}
	return nil
}

type chargebackDeterminationRequest struct {
	Responsible *bool  `json:"responsible"`
	Reason      string `json:"reason"`
}

// adminDetermineChargeback は POST /v1/admin/coaching/fraud/disputes/{id}/determination。
func (s *Server) adminDetermineChargeback(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	var body chargebackDeterminationRequest
	if err := DecodeJSON(r, &body); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	reason, okReason := chargebackText(body.Reason)
	if body.Responsible == nil || !okReason {
		fields := map[string]string{}
		if body.Responsible == nil {
			fields["responsible"] = "コーチ起因かどうかを選んでください"
		}
		if !okReason {
			fields["reason"] = "判断理由を1000文字以内で入力してください"
		}
		FieldError(w, fields)
		return
	}
	disputeID := chi.URLParam(r, "id")
	var det chargebackDetermination
	var created bool
	err := s.refundTx(r.Context(), func(tx pgx.Tx) error {
		var err error
		det, created, err = determineChargeback(r.Context(), tx, disputeID, *body.Responsible, reason)
		if err != nil || !created {
			return err
		}
		return recordAdminActionKey(r.Context(), db.New(tx), r, admin.ID, "chargeback.determine", "fraud_dispute", disputeID, nil,
			map[string]any{"determination_id": det.ID, "responsible": det.Responsible, "dispute_yen": det.DisputeYen, "offset_yen": det.OffsetYen})
	})
	if writeChargebackError(w, err) {
		return
	}
	if created && det.Responsible && det.CoachID != nil {
		s.notify(r.Context(), *det.CoachID, notifyImportant, push.Message{
			Title: chargebackNoticeTitle, Body: chargebackNoticeBody(det.DisputeYen, det.OffsetYen, det.Reason),
			URL: "/coach/payouts", Tag: "chargeback-" + det.ID.String(),
		}, 24*time.Hour)
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	JSON(w, status, map[string]any{"determination": det})
}

type chargebackAnswerRequest struct {
	Reason string `json:"reason"`
}

func (s *Server) decodeChargebackAnswer(w http.ResponseWriter, r *http.Request) (string, bool) {
	var body chargebackAnswerRequest
	if err := DecodeJSON(r, &body); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return "", false
	}
	reason, ok := chargebackText(body.Reason)
	if !ok {
		FieldError(w, map[string]string{"reason": "理由を1000文字以内で入力してください"})
		return "", false
	}
	return reason, true
}

// lockDisputeDetermination は dispute の有効な判定を取る。無ければ、取消済みの判定があれば 409、無ければ 404。
func lockDisputeDetermination(ctx context.Context, tx pgx.Tx, disputeID string) (chargebackDetermination, error) {
	det, err := activeChargebackDetermination(ctx, tx, disputeID)
	if !errors.Is(err, pgx.ErrNoRows) {
		return det, err
	}
	var reversed bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM dispute_coach_determinations WHERE dispute_id=$1)`, disputeID).Scan(&reversed); err != nil {
		return det, err
	}
	if reversed {
		return det, errChargebackAlreadyReversed
	}
	return det, errChargebackNotFound
}

// adminResolveChargebackObjection は異議に「判定を維持する」で答え、相殺を再開する。
func (s *Server) adminResolveChargebackObjection(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	resolution, ok := s.decodeChargebackAnswer(w, r)
	if !ok {
		return
	}
	disputeID := chi.URLParam(r, "id")
	var det chargebackDetermination
	err := s.refundTx(r.Context(), func(tx pgx.Tx) error {
		active, err := lockDisputeDetermination(r.Context(), tx, disputeID)
		if err != nil {
			return err
		}
		if active.Objection == nil || active.ResolvedAt != nil {
			return errChargebackNoObjection
		}
		det, err = scanChargebackDetermination(tx.QueryRow(r.Context(), `UPDATE dispute_coach_determinations SET resolved_at=now(),resolution=$2 WHERE id=$1 RETURNING `+chargebackDeterminationColumns, active.ID, resolution))
		if err != nil {
			return err
		}
		return recordAdminActionKey(r.Context(), db.New(tx), r, admin.ID, "chargeback.resolve_objection", "fraud_dispute", disputeID, nil,
			map[string]any{"determination_id": det.ID})
	})
	if writeChargebackError(w, err) {
		return
	}
	if det.CoachID != nil {
		s.notify(r.Context(), *det.CoachID, notifyImportant, push.Message{
			Title: chargebackResolvedTitle, Body: chargebackResolvedBody,
			URL: "/coach/payouts", Tag: "chargeback-resolved-" + det.ID.String(),
		}, 24*time.Hour)
	}
	JSON(w, http.StatusOK, map[string]any{"determination": det})
}

// adminReverseChargebackDetermination は判定を取り消す（異議を受けての取消・誤判定の訂正）。取消後は再判定できる。
func (s *Server) adminReverseChargebackDetermination(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	reason, ok := s.decodeChargebackAnswer(w, r)
	if !ok {
		return
	}
	disputeID := chi.URLParam(r, "id")
	var det chargebackDetermination
	err := s.refundTx(r.Context(), func(tx pgx.Tx) error {
		active, err := lockDisputeDetermination(r.Context(), tx, disputeID)
		if err != nil {
			return err
		}
		var restored bool
		det, restored, err = restoreChargebackDetermination(r.Context(), tx, active.ID, reason)
		if err != nil {
			return err
		}
		if !restored {
			return errChargebackAlreadyReversed
		}
		return recordAdminActionKey(r.Context(), db.New(tx), r, admin.ID, "chargeback.reverse", "fraud_dispute", disputeID, nil,
			map[string]any{"determination_id": det.ID})
	})
	if writeChargebackError(w, err) {
		return
	}
	s.notifyChargebackRestored(r.Context(), det)
	JSON(w, http.StatusOK, map[string]any{"determination": det})
}

// coachChargebackDeterminations は GET /v1/coach/chargeback-determinations（自分のコーチ起因の判定だけ）。
func (s *Server) coachChargebackDeterminations(w http.ResponseWriter, r *http.Request) {
	profile, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	rows, err := s.pool.Query(r.Context(), `SELECT `+chargebackDeterminationColumns+` FROM dispute_coach_determinations WHERE coach_id=$1 AND responsible ORDER BY created_at DESC,id DESC LIMIT 100`, profile.ID)
	if err != nil {
		MapDBError(w, err)
		return
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (chargebackDetermination, error) {
		return scanChargebackDetermination(row)
	})
	if err != nil {
		MapDBError(w, err)
		return
	}
	if out == nil {
		out = []chargebackDetermination{}
	}
	JSON(w, http.StatusOK, map[string]any{"determinations": out})
}

type chargebackObjectionRequest struct {
	Objection string `json:"objection"`
}

// coachObjectChargeback は POST /v1/coach/chargeback-determinations/{id}/objection。
// 本人の判定だけ（他人の判定は 404）。再送は最初の申立てを保持して冪等に返す。
func (s *Server) coachObjectChargeback(w http.ResponseWriter, r *http.Request) {
	profile, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		Error(w, http.StatusNotFound, "not_found", "見つかりませんでした")
		return
	}
	var body chargebackObjectionRequest
	if err := DecodeJSON(r, &body); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	objection, ok := chargebackText(body.Objection)
	if !ok {
		FieldError(w, map[string]string{"objection": "異議の内容を1000文字以内で入力してください"})
		return
	}
	var det chargebackDetermination
	var created bool
	err = s.refundTx(r.Context(), func(tx pgx.Tx) error {
		current, err := scanChargebackDetermination(tx.QueryRow(r.Context(), `SELECT `+chargebackDeterminationColumns+` FROM dispute_coach_determinations WHERE id=$1 AND coach_id=$2 AND responsible FOR UPDATE`, id, profile.ID))
		if errors.Is(err, pgx.ErrNoRows) {
			return errChargebackNotFound
		}
		if err != nil {
			return err
		}
		if current.ReversedAt != nil {
			return errChargebackAlreadyReversed
		}
		if current.Objection != nil {
			det = current
			return nil
		}
		det, err = scanChargebackDetermination(tx.QueryRow(r.Context(), `UPDATE dispute_coach_determinations SET objection=$2,objected_at=now() WHERE id=$1 RETURNING `+chargebackDeterminationColumns, id, objection))
		created = err == nil
		return err
	})
	if writeChargebackError(w, err) {
		return
	}
	if created {
		if err := s.notifyOperatorNotice(r.Context(), chargebackObjectionNoticeMail(det, s.operatorAdminLink()),
			"chargeback-objection-"+det.ID.String(), "determination_id", det.ID.String()); err != nil {
			slog.Warn("chargeback objection notice", "err", err)
		}
	}
	JSON(w, http.StatusOK, map[string]any{"determination": det})
}

// chargebackObjectionNoticeMail は運営者あての異議の知らせ。異議の本文はメールに入れず、管理画面で読む。
func chargebackObjectionNoticeMail(det chargebackDetermination, adminLink string) mail.Message {
	at := time.Now()
	if det.ObjectedAt != nil {
		at = *det.ObjectedAt
	}
	return mail.Message{
		Subject: chargebackObjectionMail,
		Text: strings.Join([]string{
			"コーチがチャージバックによる報酬の差引きに異議を申し立てました。異議の回答が済むまで、この差引きは適用しません。",
			"異議ID（dispute）：" + det.DisputeID,
			"引戻し額：¥" + formatYen64(det.DisputeYen),
			"差引き額：¥" + formatYen64(det.OffsetYen),
			"申立て時刻：" + operatorNoticeTime(at),
			"管理画面（返金・送金）で内容を確認し、判定の維持か取消で回答してください：" + adminLink,
		}, "\n"),
	}
}

// adminChargebackDeterminations は管理の dispute 一覧に添える判定（取消済みを含む）。
func adminChargebackDeterminations(ctx context.Context, q db.DBTX) ([]chargebackDetermination, error) {
	rows, err := q.Query(ctx, `SELECT `+chargebackDeterminationColumns+` FROM dispute_coach_determinations ORDER BY created_at DESC,id DESC LIMIT 500`)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (chargebackDetermination, error) {
		return scanChargebackDetermination(row)
	})
	if out == nil {
		out = []chargebackDetermination{}
	}
	return out, err
}
