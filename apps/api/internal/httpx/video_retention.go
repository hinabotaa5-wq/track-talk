package httpx

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/logval"
	"github.com/hinata/track-talk/apps/api/internal/stripe"
	"github.com/jackc/pgx/v5"
)

type videoRetentionResult struct {
	Reviews       int `json:"review_videos_purged"`
	Contracts     int `json:"contract_videos_purged"`
	Consultations int `json:"consultation_videos_purged"`
}

// purgeExpiredVideos は、各種類20件まで古い期限から処理する。
func (s *Server) purgeExpiredVideos(ctx context.Context) (videoRetentionResult, error) {
	var out videoRetentionResult
	// 起算日の補正も root ごとに隔離する。補正に失敗した root があっても、削除の対象選びには進む（本体 #1979）。
	var errs []error
	if err := s.reconcileRetentionRoots(ctx); err != nil {
		if ctx.Err() != nil {
			return out, err
		}
		errs = append(errs, err)
	}
	rows, err := s.pool.Query(ctx, `
WITH eligible AS (
    SELECT r.root_type, a.root_id,
           min(COALESCE(d.requested_at, CASE a.owner_role WHEN 'player' THEN player_due ELSE coach_due END)) AS due
    FROM video_retention_roots r
    JOIN video_retention_assets a ON a.root_type = r.root_type AND a.root_id = r.id
    LEFT JOIN video_asset_deletions d ON d.root_type = a.root_type AND d.root_id = a.root_id AND d.asset_id = a.asset_id
    WHERE NOT r.held AND (
        d.state = 'deletion_pending' OR d.state = 'shared_retained' AND NOT a.shared
        OR NOT r.purged AND NOT r.consultation_open AND COALESCE(d.state, 'active') = 'active'
             AND CASE a.owner_role WHEN 'player' THEN player_due ELSE coach_due END <= $1)
    GROUP BY r.root_type, a.root_id
), ranked AS (
    SELECT *, row_number() OVER (PARTITION BY root_type ORDER BY due, root_id) AS position FROM eligible
)
SELECT root_type, root_id FROM ranked WHERE position <= 20 ORDER BY due, root_type, root_id`, s.retentionNow())
	if err != nil {
		return out, err
	}
	keys, err := pgx.CollectRows(rows, pgx.RowToStructByPos[retentionRootKey])
	if err != nil {
		return out, err
	}

	// root1件の失敗で残りを止めない。失敗は集約して返す（本体 #1979）。
	for _, key := range keys {
		done, err := s.purgeRetentionRoot(ctx, key.Kind, key.ID, true)
		if err != nil {
			if ctx.Err() != nil {
				return out, errors.Join(append(errs, err)...)
			}
			slog.Warn("video retention purge failed; retry on next cleanup", "kind", key.Kind, "root", key.ID, "err", err)
			errs = append(errs, fmt.Errorf("%s %s: %w", key.Kind, key.ID, err))
			continue
		}
		if done {
			switch key.Kind {
			case "review":
				out.Reviews++
			case "contract":
				out.Contracts++
			case "consultation":
				out.Consultations++
			}
		}
	}
	return out, errors.Join(errs...)
}

type retentionHoldReq struct {
	Target string    `json:"target"`
	ID     uuid.UUID `json:"id"`
	Hold   bool      `json:"hold"`
}

// adminSetRetentionHold は、運営の保全ホールドを立てる・外す。通報・紛争（チャージバックなど）の対応中に立て、
// 対応を終えたら外す。立っている間は動画を消さず、サポートプランのやりとり欄は終わった後も閉じない。
// target は review（動画添削の依頼の ID）か contract（契約の ID）。
func (s *Server) adminSetRetentionHold(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	var req retentionHoldReq
	if err := DecodeJSON(r, &req); err != nil || req.ID == uuid.Nil {
		Error(w, http.StatusBadRequest, "validation_error", "対象の ID を指定してください")
		return
	}
	if req.Target != "review" && req.Target != "contract" {
		Error(w, http.StatusBadRequest, "validation_error", "対象は review か contract です")
		return
	}
	// 対象は本文で受けるので、URL からは分からない。変更と同じトランザクションで、
	// 対象つき・前後の状態つきで履歴に残す（本体 #1420）。書けなければホールドも変えない。
	ctx := r.Context()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		MapDBError(w, err)
		return
	}
	defer tx.Rollback(ctx)
	q := s.q.WithTx(tx)
	if err := q.LockConsultationRoot(ctx, req.ID); err != nil {
		MapDBError(w, err)
		return
	}
	var (
		targetType   string
		beforeHold   *time.Time
		holdAt       *time.Time
		purgedAt     *time.Time
		targetID     uuid.UUID
		errOperation error
	)
	if req.Target == "review" {
		targetType = "review_request"
		var cur db.ReviewRequest
		if cur, errOperation = q.GetReviewRequest(ctx, req.ID); errOperation == nil {
			beforeHold = cur.RetentionHoldAt
			var row db.SetReviewRetentionHoldRow
			if row, errOperation = q.SetReviewRetentionHold(ctx, db.SetReviewRetentionHoldParams{ID: req.ID, Hold: req.Hold}); errOperation == nil {
				targetID, holdAt, purgedAt = row.ID, row.RetentionHoldAt, row.VideosPurgedAt
			}
		}
	} else {
		targetType = "coaching_contract"
		var cur db.CoachingContract
		if cur, errOperation = q.LockCoachingContract(ctx, req.ID); errOperation == nil {
			beforeHold = cur.RetentionHoldAt
			var row db.SetContractRetentionHoldRow
			if row, errOperation = q.SetContractRetentionHold(ctx, db.SetContractRetentionHoldParams{ID: req.ID, Hold: req.Hold}); errOperation == nil {
				targetID, holdAt, purgedAt = row.ID, row.RetentionHoldAt, row.VideosPurgedAt
			}
		}
	}
	if errOperation != nil {
		MapDBError(w, errOperation)
		return
	}
	if !req.Hold && beforeHold != nil {
		if err := s.releaseRetentionHold(ctx, tx, req.ID); err != nil {
			MapDBError(w, err)
			return
		}
	}
	action := targetType + ".retention_hold"
	if !req.Hold {
		action = targetType + ".retention_release"
	}
	if err := recordAdminAction(ctx, q, r, admin.ID, action, targetType, targetID,
		map[string]any{"retention_hold_at": beforeHold},
		map[string]any{"retention_hold_at": holdAt, "videos_purged_at": purgedAt}); err != nil {
		MapDBError(w, err)
		return
	}
	if err := tx.Commit(ctx); err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{"target": req.Target, "id": targetID, "retention_hold_at": holdAt, "videos_purged_at": purgedAt})
}

// disputeHoldResult は、チャージバックを受けて立てた保全ホールドの結果（本体 #1471）。
type disputeHoldResult struct {
	reviews   int   // ホールドを立てた（立っていた）動画添削の依頼
	contracts int   // 同じく、サポートプランの契約
	purged    int   // そのうち、動画が既に消えていたもの
	err       error // 立てられなかった（読めない・DB の失敗）
}

// message は、運営への通知に足す一文。対象が無い・失敗したときも黙らずに書く。
func (h disputeHoldResult) message() string {
	switch {
	case h.err != nil:
		return "動画の保全ホールドを立てられませんでした。管理画面から手動で立ててください。"
	case h.reviews+h.contracts == 0:
		return "動画の保全ホールドの対象を特定できませんでした。必要なら管理画面から手動で立ててください。"
	}
	var parts []string
	if h.reviews > 0 {
		parts = append(parts, "動画添削 "+strconv.Itoa(h.reviews)+"件")
	}
	if h.contracts > 0 {
		parts = append(parts, "サポートプラン "+strconv.Itoa(h.contracts)+"件")
	}
	msg := "動画の保全ホールドを自動で立てました（" + strings.Join(parts, "・") + "）。"
	if h.purged > 0 {
		msg += "うち " + strconv.Itoa(h.purged) + "件は動画が既に削除されています。"
	}
	return msg
}

func (h disputeHoldResult) logValue() string {
	switch {
	case h.err != nil:
		return "failed"
	case h.reviews+h.contracts == 0:
		return "no_target"
	}
	return fmt.Sprintf("reviews=%d contracts=%d purged=%d", h.reviews, h.contracts, h.purged)
}

// holdDisputedVideos は、チャージバックを受けた支払いに紐づく依頼・契約に保全ホールドを立てる（本体 #1471）。
// 管理画面の手動ホールドと同じ列（retention_hold_at）を立てるので、外すのも管理画面の同じ操作。
// 追加相談の支払いは元の依頼・契約に立てる（追加相談の動画は元のホールドで止まる）。
// 日次の削除と同じ鍵を取ってから立て、削除と行き違わないようにする。
func (s *Server) holdDisputedVideos(ctx context.Context, ev stripe.Event) disputeHoldResult {
	var out disputeHoldResult
	d := parseDispute(ev)
	if d.PaymentIntent == "" {
		return out
	}
	err := s.tx(ctx, func(q *db.Queries) error {
		out = disputeHoldResult{}
		targets, err := q.ListDisputeRetentionTargets(ctx, d.PaymentIntent)
		if err != nil {
			return err
		}
		for _, t := range targets {
			if err := q.LockConsultationRoot(ctx, t.ID); err != nil {
				return err
			}
			var purgedAt *time.Time
			switch t.Target {
			case "review":
				row, err := q.SetReviewRetentionHold(ctx, db.SetReviewRetentionHoldParams{ID: t.ID, Hold: true})
				if err != nil {
					return err
				}
				purgedAt = row.VideosPurgedAt
				out.reviews++
			case "contract":
				row, err := q.SetContractRetentionHold(ctx, db.SetContractRetentionHoldParams{ID: t.ID, Hold: true})
				if err != nil {
					return err
				}
				purgedAt = row.VideosPurgedAt
				out.contracts++
			}
			if purgedAt != nil {
				out.purged++
			}
			slog.Info("dispute retention hold", "dispute", logval.String(d.ID), "target", logval.String(t.Target), "id", t.ID, "videos_purged", purgedAt != nil)
		}
		return nil
	})
	if err != nil {
		slog.Error("dispute retention hold", "dispute", logval.String(d.ID), "payment_intent", logval.String(d.PaymentIntent), "err", err)
		return disputeHoldResult{err: err}
	}
	return out
}
