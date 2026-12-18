package httpx

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/cloudinary"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/jackc/pgx/v5"
)

var errVideoRetentionHeld = errors.New("video retention held")

type retentionAsset struct {
	ID               string
	Owner            string
	Key              string
	Shared           bool
	State            string
	Requested        *time.Time
	Forced           bool
	RevokedElsewhere bool
}

func getRetentionAssets(ctx context.Context, conn db.DBTX, kind string, id uuid.UUID) ([]retentionAsset, error) {
	rows, err := conn.Query(ctx, `
SELECT a.asset_id, a.owner_role, a.asset_key, a.shared,
       COALESCE(d.state, 'active'), d.requested_at, COALESCE(d.force_shared_delete, false),
       EXISTS (SELECT 1 FROM video_asset_deletions revoked
               WHERE revoked.asset_id = a.asset_id AND revoked.force_shared_delete
                 AND revoked.state IN ('deletion_pending', 'deleted')
                 AND (revoked.root_type, revoked.root_id) <> (a.root_type, a.root_id))
FROM video_retention_assets a
LEFT JOIN video_asset_deletions d USING (root_type, root_id, asset_id)
WHERE a.root_type = $1 AND a.root_id = $2
ORDER BY a.owner_role, a.asset_key`, kind, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[retentionAsset])
}

func queueVideoDeletion(ctx context.Context, tx pgx.Tx, root retentionRoot, a retentionAsset, uid *uuid.UUID, forced bool) error {
	var requested time.Time
	err := tx.QueryRow(ctx, `
INSERT INTO video_asset_deletions (
    root_type, root_id, review_id, contract_id, consultation_id, asset_id, owner_role, state, requested_at, force_shared_delete
) VALUES (
    $1, $2, CASE WHEN $1::text = 'review' THEN $2::uuid END, CASE WHEN $1::text = 'contract' THEN $2::uuid END,
    CASE WHEN $1::text = 'consultation' THEN $2::uuid END, $3, $4, 'deletion_pending', statement_timestamp(), $5
)
ON CONFLICT (root_type, root_id, asset_id) DO UPDATE SET state = 'deletion_pending',
    requested_at = CASE WHEN video_asset_deletions.state = 'deletion_pending'
                        THEN video_asset_deletions.requested_at ELSE excluded.requested_at END,
    completed_at = NULL, force_shared_delete = excluded.force_shared_delete OR video_asset_deletions.force_shared_delete
WHERE video_asset_deletions.state = 'active'
    OR excluded.force_shared_delete AND (video_asset_deletions.state = 'shared_retained'
        OR video_asset_deletions.state = 'deletion_pending' AND NOT video_asset_deletions.force_shared_delete)
RETURNING requested_at`, root.Kind, root.ID, a.ID, a.Owner, forced).Scan(&requested)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
INSERT INTO video_deletion_evidence (root_type, root_id, asset_id, owner_role, requested_by, requested_at, outcome)
VALUES ($1, $2, $3, $4, $5, $6, 'requested')`, root.Kind, root.ID, a.ID, a.Owner, uid, requested)
	return err
}

func (s *Server) purgeRetentionRoot(ctx context.Context, kind string, id uuid.UUID, scheduled bool) (bool, error) {
	var finished bool
	err := s.withRetentionRoot(ctx, kind, id, func(tx pgx.Tx, root retentionRoot) error {
		if root.Held {
			return nil
		}
		if !s.cloud.Configured() {
			return errors.New("video storage is unavailable")
		}
		assets, err := getRetentionAssets(ctx, tx, kind, id)
		if err != nil {
			return err
		}
		now := s.retentionNow()
		allRemoved := len(assets) > 0
		for _, a := range assets {
			switch a.State {
			case "deleted":
				continue
			case "shared_retained":
				if !scheduled || a.Shared {
					continue
				}
				if err := queueVideoDeletion(ctx, tx, root, a, nil, true); err != nil {
					return err
				}
			case "active":
				due := root.effectiveUntil(a.Owner)
				if !scheduled || root.Purged || root.ConsultationOpen || due == nil || now.Before(*due) {
					allRemoved = false
					continue
				}
				if err := queueVideoDeletion(ctx, tx, root, a, nil, false); err != nil {
					return err
				}
			}
			completed, err := s.purgeRetentionAsset(ctx, tx, root, a)
			if err != nil {
				return err
			}
			finished = finished || completed
			allRemoved = allRemoved && completed
		}
		// In-progress orders may receive more material. A root-level legacy
		// marker would also hide that material, so only mark finished orders.
		if allRemoved && root.Anchor != nil {
			_, err := tx.Exec(ctx, `UPDATE `+retentionTable(kind)+`
SET videos_purged_at = statement_timestamp() WHERE id = $1`, id)
			return err
		}
		return nil
	})
	return finished && err == nil, err
}

func (s *Server) purgeRetentionAsset(ctx context.Context, tx pgx.Tx, root retentionRoot, a retentionAsset) (bool, error) {
	outcome := "shared_retained"
	if !a.Shared || a.Forced {
		if err := s.deleteRetentionAsset(ctx, a.ID); err != nil {
			slog.Warn("retention video deletion failed", "kind", root.Kind, "id", root.ID, "err", err)
			_, err := tx.Exec(ctx, `UPDATE video_asset_deletions SET failure_count = failure_count + 1
WHERE root_type = $1 AND root_id = $2 AND asset_id = $3`, root.Kind, root.ID, a.ID)
			return false, err
		}
		outcome = "deleted"
	}
	_, err := tx.Exec(ctx, `
WITH completed AS (
    UPDATE video_asset_deletions
    SET state = $4, completed_at = statement_timestamp()
    WHERE root_type = $1 AND root_id = $2 AND asset_id = $3
    RETURNING *
)
INSERT INTO video_deletion_evidence (root_type, root_id, asset_id, owner_role, requested_at, completed_at, outcome)
SELECT root_type, root_id, asset_id, owner_role, requested_at, completed_at, state FROM completed`,
		root.Kind, root.ID, a.ID, outcome)
	return err == nil, err
}

// deleteRetentionAsset は、保持の対象の実体を1つ消す。注釈写真（本体 #2052）は非公開の image、それ以外は非公開の動画。
func (s *Server) deleteRetentionAsset(ctx context.Context, assetID string) error {
	if cloudinary.ValidAnnotationPublicID(assetID) {
		return s.cloud.DeleteStoredAsset(ctx, "image", cloudinary.CoachingVideoType, assetID)
	}
	return s.cloud.DeleteCoachingVideo(ctx, assetID)
}
