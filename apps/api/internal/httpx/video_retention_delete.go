package httpx

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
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

func (s *Server) requestVideoDeletion(w http.ResponseWriter, r *http.Request) {
	p, kind, id, ok := s.retentionIdentity(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	var changed bool
	err := s.withRetentionRoot(ctx, kind, id, func(tx pgx.Tx, root retentionRoot) error {
		role := root.role(p.ID)
		if role == "" {
			return pgx.ErrNoRows
		}
		if root.Held {
			return errVideoRetentionHeld
		}
		if root.Purged && role != "coach" {
			return nil
		}
		assets, err := getRetentionAssets(ctx, tx, kind, id)
		if err != nil {
			return err
		}
		for _, a := range assets {
			if role == "coach" && a.Owner != "coach" {
				continue
			}
			if a.State != "active" && !(role == "coach" && (a.State == "shared_retained" || a.State == "deletion_pending" && !a.Forced)) {
				continue
			}
			if err := queueVideoDeletion(ctx, tx, root, a, &p.ID, role == "coach"); err != nil {
				return err
			}
			if role == "coach" {
				if _, err := tx.Exec(ctx, `
SELECT pg_advisory_xact_lock(hashtextextended('media-retire:' || $1::text, 0));
`, a.ID); err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, `INSERT INTO cloudinary_retirements (public_id)
VALUES ($1) ON CONFLICT (public_id) DO NOTHING`, a.ID); err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, `DELETE FROM coach_offer_application_videos WHERE video_public_id = $1`, a.ID); err != nil {
					return err
				}
			}
			changed = true
		}
		if !changed {
			return nil
		}
		if role == "coach" {
			if root.Requester != nil {
				return queueRetentionEvent(ctx, tx, root, "coach_deleted", "player", *root.Requester, s.retentionNow())
			}
			return nil
		}
		_, err = tx.Exec(ctx, `UPDATE `+retentionTable(kind)+`
SET video_deletion_requested_at = statement_timestamp(), video_deletion_requested_by = $2 WHERE id = $1`,
			id, p.ID)
		if err == nil && root.Coach != nil && (root.Anchor == nil || root.ConsultationOpen) {
			err = queueRetentionEvent(ctx, tx, root, "player_deleted", "coach", *root.Coach, s.retentionNow())
		}
		return err
	})
	if errors.Is(err, errVideoRetentionHeld) {
		Error(w, http.StatusConflict, "video_deletion_blocked", "対応中のため、今は削除できません")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	// The pending transaction has already committed. A timeout or failed CDN
	// deletion leaves only the unfinished assets for the scheduled retry.
	if changed {
		if _, err := s.purgeRetentionRoot(ctx, kind, id, false); err != nil {
			slog.Warn("video deletion request queued for retry", "kind", kind, "id", id, "err", err)
		}
	}
	JSON(w, http.StatusAccepted, map[string]bool{"accepted": true})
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
		if err := s.cloud.DeleteCoachingVideo(ctx, a.ID); err != nil {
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
