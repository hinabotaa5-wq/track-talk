package httpx

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/logval"
	"github.com/hinata/track-talk/apps/api/internal/stripe"
)

// 動画ファイルの保持（運営者決定 2026-11-10、本体 #506）。
// 動画添削はスレッドの終わりから7日、サポートプランは契約の終わりから30日で、動画ファイル（Cloudinary の元ファイルと派生）を消す。
// 添削のあとの追加相談は相談の終わりから7日、契約の追加相談は契約と相談の遅い方の終わりから30日。
// 通報・紛争の対応中（未対応の通報、異議の申立ての再審査待ち、運営の保全ホールド）は消さない。条件は queries/video_retention.sql。
// 文章・メニュー・取引の記録は消さない（それぞれの保持期間は従来どおり）。行は残し、動画を消した日時を書く。
// 動画の ID は残す（再生 URL に出る ID の流用を防ぐ、CoachingVideoInUse の確認のため）。

type videoRetentionResult struct {
	Reviews       int `json:"review_videos_purged"`
	Contracts     int `json:"contract_videos_purged"`
	Consultations int `json:"consultation_videos_purged"`
}

// purgeExpiredVideos は、保持期間を過ぎた動画ファイルを消す（日次の storage cleanup から）。
// Cloudinary から消せなかったものは印を付けず、翌日にやり直す。
func (s *Server) purgeExpiredVideos(ctx context.Context) (videoRetentionResult, error) {
	var out videoRetentionResult
	reviews, err := s.q.ListReviewVideosToPurge(ctx)
	if err != nil {
		return out, err
	}
	for _, id := range reviews {
		done, err := s.purgeVideosOf(ctx, id, id, func(q *db.Queries) ([]uuid.UUID, error) { return q.ListReviewVideosToPurge(ctx) },
			func(q *db.Queries) ([]string, error) { return q.ListReviewVideoIDs(ctx, id) },
			func(q *db.Queries) error { return q.MarkReviewVideosPurged(ctx, id) })
		if err != nil {
			return out, err
		}
		if done {
			out.Reviews++
		}
	}
	contracts, err := s.q.ListContractVideosToPurge(ctx)
	if err != nil {
		return out, err
	}
	for _, id := range contracts {
		done, err := s.purgeVideosOf(ctx, id, id, func(q *db.Queries) ([]uuid.UUID, error) { return q.ListContractVideosToPurge(ctx) },
			func(q *db.Queries) ([]string, error) { return q.ListContractMessageVideos(ctx, id) },
			func(q *db.Queries) error { return q.MarkContractVideosPurged(ctx, id) })
		if err != nil {
			return out, err
		}
		if done {
			out.Contracts++
		}
	}
	consultations, err := s.q.ListConsultationVideosToPurge(ctx)
	if err != nil {
		return out, err
	}
	for _, id := range consultations {
		c, err := s.q.GetConsultation(ctx, id)
		if err != nil {
			return out, err
		}
		root, _ := consultationParent(c)
		done, err := s.purgeVideosOf(ctx, id, root, func(q *db.Queries) ([]uuid.UUID, error) { return q.ListConsultationVideosToPurge(ctx) },
			func(q *db.Queries) ([]string, error) {
				c, err := q.GetConsultation(ctx, id)
				if err != nil {
					return nil, err
				}
				var ids []string
				for _, v := range []*string{c.VideoPublicID, c.AnswerVideoPublicID} {
					if v != nil {
						ids = append(ids, *v)
					}
				}
				return ids, nil
			},
			func(q *db.Queries) error { return q.MarkConsultationVideosPurged(ctx, id) })
		if err != nil {
			return out, err
		}
		if done {
			out.Consultations++
		}
	}
	return out, nil
}

// purgeVideosOf は、1件分の動画を消して印を付ける。追加相談の操作と同じ鍵（添削・契約の ID）で順番にし、
// 鍵を取ったあとに対象のままか確かめ直す（その間に通報や保全ホールドが入ったら消さない）。
// Cloudinary から消せなかったときは印を付けずに次へ進み、翌日にやり直す。
func (s *Server) purgeVideosOf(ctx context.Context, id, root uuid.UUID, eligible func(*db.Queries) ([]uuid.UUID, error), videos func(*db.Queries) ([]string, error), mark func(*db.Queries) error) (bool, error) {
	done := false
	err := s.tx(ctx, func(q *db.Queries) error {
		if err := q.LockConsultationRoot(ctx, root); err != nil {
			return err
		}
		ids, err := eligible(q)
		if err != nil {
			return err
		}
		if !slices.Contains(ids, id) {
			return nil
		}
		list, err := videos(q)
		if err != nil {
			return err
		}
		if err := s.cloud.DeleteCoachingVideos(ctx, list); err != nil {
			slog.Warn("delete expired coaching videos", "id", id, "err", err)
			return nil
		}
		if err := mark(q); err != nil {
			return err
		}
		done = true
		return nil
	})
	return done, err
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
