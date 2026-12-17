package httpx

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/jackc/pgx/v5"
)

// 旧条件が適用されるパーソナル指導のやりとりを削除する。
// パーソナル指導の文章とメニューは既存の保存・保全条件で処理する。動画には個別の保持期限がある。
// 未解決の通報がある契約は、運営が対応を終えるまで消さない。契約・支払い・報酬の記録は残す。

// purgeCoachingMessages は、保存期間を過ぎた契約のやりとりを消す（tick から）。
// 動画の削除が済んでいないやりとりは、日次ジョブの完了を待つ。
func (s *Server) purgeCoachingMessages(ctx context.Context) (int, error) {
	ids, err := s.q.ListContractsToPurge(ctx)
	if err != nil {
		return 0, err
	}
	purged := 0
	var errs []error
	for _, id := range ids {
		done := false
		err = s.tx(ctx, func(q *db.Queries) error {
			if err := q.LockConsultationRoot(ctx, id); err != nil {
				return err
			}
			if _, err := q.LockConsultationContract(ctx, id); err != nil {
				return err
			}
			eligible, err := q.ListContractsToPurge(ctx)
			if err != nil {
				return err
			}
			found := false
			for _, candidate := range eligible {
				if candidate == id {
					found = true
					break
				}
			}
			if !found {
				return nil
			}
			if _, err := q.DeleteContractMessages(ctx, id); err != nil {
				return err
			}
			if err := q.PurgeSupportLinks(ctx, id); err != nil {
				return err
			}
			if err := q.MarkContractMessagesPurged(ctx, id); err != nil {
				return err
			}
			done = true
			return nil
		})
		if err != nil {
			// 1件ごとに続け、失敗は集約して返す（本体 #1979）。
			slog.Warn("delete coaching message videos", "contract", id, "err", err)
			errs = append(errs, fmt.Errorf("contract %s: %w", id, err))
			continue
		}
		if done {
			purged++
		}
	}
	if err := s.q.PurgeArchivedLegacyContractText(ctx); err != nil {
		errs = append(errs, fmt.Errorf("legacy contract text: %w", err))
	}
	return purged, errors.Join(errs...)
}

// closeReport は、運営が通報の対応を終える。やりとり欄の通報は、終えるまで保存期間を過ぎても会話を消さない。
func (s *Server) closeReport(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	ctx := r.Context()
	var rp db.CloseReportRow
	err := s.txRaw(ctx, func(q *db.Queries, tx pgx.Tx) error {
		var kind string
		var targetID uuid.UUID
		if err := tx.QueryRow(ctx, `SELECT target_type, target_id FROM reports WHERE id = $1 AND status = 'open'`, id).
			Scan(&kind, &targetID); err != nil {
			return err
		}
		var lockID uuid.UUID
		switch kind {
		case "review_response":
			lockID = targetID
		case "coaching_message":
			message, err := q.GetCoachingMessageContract(ctx, targetID)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			lockID = message.ContractID
		case "coaching_consultation":
			consultation, err := q.GetConsultation(ctx, targetID)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			lockID, _ = consultationParent(consultation)
		}
		if lockID != uuid.Nil {
			if err := q.LockConsultationRoot(ctx, lockID); err != nil {
				return err
			}
		}
		var err error
		rp, err = q.CloseReport(ctx, id)
		if err != nil || lockID == uuid.Nil {
			return err
		}
		return s.releaseRetentionHold(ctx, tx, lockID)
	})
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{"report": rp})
}
