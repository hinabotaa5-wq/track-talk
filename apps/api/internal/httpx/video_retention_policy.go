package httpx

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/jackc/pgx/v5"
)

const (
	retentionDay          = 24 * time.Hour
	retentionDefaultDays  = 30
	retentionMaxDays      = 180
	retentionGrace        = 7 * retentionDay
	videoRetentionVersion = "video-retention-2026-12-13"
)

const retentionRootColumns = `
root_type, id, status, created_at, requester_id, coach_id, lock_id, parent_contract_id,
purged, hidden, buyer_id, minor, clarification_due, terminal, candidate_anchor, old_anchor_at,
extract(epoch FROM old_window)::bigint, retention_anchor_at, video_retention_until,
coach_material_retention_until, retention_policy, retention_selection_deadline,
video_deletion_requested_at, retention_access_closed, retention_was_held, held, consultation_open`

type retentionRoot struct {
	Kind              string
	ID                uuid.UUID
	Status            string
	Created           time.Time
	Requester         *uuid.UUID
	Coach             *uuid.UUID
	LockID            uuid.UUID
	Contract          *uuid.UUID
	Purged            bool
	Hidden            bool
	Buyer             *uuid.UUID
	Minor             bool
	ClarificationDue  *time.Time
	Terminal          bool
	CandidateAnchor   *time.Time
	OldAnchor         *time.Time
	OldWindowSeconds  int64
	Anchor            *time.Time
	PlayerUntil       *time.Time
	CoachUntil        *time.Time
	Policy            string
	SelectionDeadline *time.Time
	DeletionRequested *time.Time
	AccessClosed      bool
	WasHeld           bool
	Held              bool
	ConsultationOpen  bool
}

func scanRetentionRoot(row pgx.Row) (retentionRoot, error) {
	var root retentionRoot
	err := row.Scan(
		&root.Kind, &root.ID, &root.Status, &root.Created, &root.Requester, &root.Coach, &root.LockID, &root.Contract,
		&root.Purged, &root.Hidden, &root.Buyer, &root.Minor, &root.ClarificationDue, &root.Terminal, &root.CandidateAnchor,
		&root.OldAnchor, &root.OldWindowSeconds, &root.Anchor, &root.PlayerUntil, &root.CoachUntil, &root.Policy,
		&root.SelectionDeadline, &root.DeletionRequested, &root.AccessClosed, &root.WasHeld, &root.Held, &root.ConsultationOpen,
	)
	return root, err
}

func getRetentionRoot(ctx context.Context, conn db.DBTX, kind string, id uuid.UUID) (retentionRoot, error) {
	row := conn.QueryRow(ctx, `SELECT `+retentionRootColumns+` FROM video_retention_roots WHERE root_type = $1 AND id = $2`, kind, id)
	return scanRetentionRoot(row)
}

func retentionTable(kind string) string {
	switch kind {
	case "review":
		return "review_requests"
	case "contract":
		return "coaching_contracts"
	case "consultation":
		return "coaching_consultations"
	default:
		return ""
	}
}

func latestRetentionDate(a, b *time.Time) *time.Time {
	if a == nil || b != nil && b.After(*a) {
		return b
	}
	return a
}

func retentionAfter(t time.Time, d time.Duration) *time.Time {
	deadline := t.Add(d)
	return &deadline
}

func (r retentionRoot) effectiveUntil(role string) *time.Time {
	deadline := r.PlayerUntil
	if role == "coach" {
		deadline = r.CoachUntil
	}
	return latestRetentionDate(deadline, r.SelectionDeadline)
}

func (r retentionRoot) role(id uuid.UUID) string {
	if r.Buyer != nil && *r.Buyer != uuid.Nil && (r.Requester == nil || *r.Buyer != *r.Requester) {
		if id == *r.Buyer {
			return "buyer"
		}
	} else if r.Requester != nil && *r.Requester == id {
		return "player"
	}
	if r.Coach != nil && *r.Coach == id {
		return "coach"
	}
	return ""
}

func (r retentionRoot) selectionAvailable(now time.Time) bool {
	if r.Anchor == nil || r.AccessClosed || r.Hidden || r.Purged ||
		!now.Before(r.Anchor.Add(retentionMaxDays*retentionDay)) {
		return false
	}
	return r.effectiveUntil("player") != nil && now.Before(*r.effectiveUntil("player"))
}

func (r *retentionRoot) reconcile(now time.Time) bool {
	changed := r.Held != r.WasHeld
	if r.Anchor == nil && r.Terminal && r.CandidateAnchor != nil && !r.CandidateAnchor.After(now) {
		r.Anchor = r.CandidateAnchor
		if r.Policy == "legacy" {
			oldAnchor := r.OldAnchor
			if oldAnchor == nil {
				oldAnchor = r.Anchor
			}
			r.PlayerUntil = retentionAfter(*oldAnchor, time.Duration(r.OldWindowSeconds)*time.Second)
			r.CoachUntil = retentionAfter(*r.Anchor, retentionGrace)
			r.SelectionDeadline = retentionAfter(*r.Anchor, retentionDefaultDays*retentionDay)
		} else {
			r.PlayerUntil = retentionAfter(*r.Anchor, retentionDefaultDays*retentionDay)
			r.CoachUntil = r.PlayerUntil
		}
		changed = true
	}
	if r.WasHeld && !r.Held && r.Anchor != nil {
		grace := retentionAfter(now, retentionGrace)
		r.PlayerUntil = latestRetentionDate(r.PlayerUntil, grace)
		r.CoachUntil = latestRetentionDate(r.CoachUntil, grace)
	}
	r.WasHeld = r.Held
	return changed
}

func saveRetentionRoot(ctx context.Context, tx pgx.Tx, r retentionRoot) error {
	_, err := tx.Exec(ctx, `UPDATE `+retentionTable(r.Kind)+`
SET retention_anchor_at = $2, video_retention_until = $3, coach_material_retention_until = $4,
    retention_policy = $5, retention_selection_deadline = $6, retention_was_held = $7
WHERE id = $1`, r.ID, r.Anchor, r.PlayerUntil, r.CoachUntil, r.Policy, r.SelectionDeadline, r.WasHeld)
	return err
}

// Existing report, dispute and consultation writes use this root lock. Re-read
// after taking it so an action never relies on a stale deadline or hold.
func (s *Server) withRetentionRoot(ctx context.Context, kind string, id uuid.UUID, fn func(pgx.Tx, retentionRoot) error) error {
	if retentionTable(kind) == "" {
		return pgx.ErrNoRows
	}
	return s.txRaw(ctx, func(q *db.Queries, tx pgx.Tx) error {
		root, err := getRetentionRoot(ctx, tx, kind, id)
		if err != nil {
			return err
		}
		if err := q.LockConsultationRoot(ctx, root.LockID); err != nil {
			return err
		}
		root, err = getRetentionRoot(ctx, tx, kind, id)
		if err != nil {
			return err
		}
		now := s.retentionNow()
		if root.reconcile(now) {
			if err := saveRetentionRoot(ctx, tx, root); err != nil {
				return err
			}
		}
		if root.Kind == "review" && root.Status == "clarifying" && root.ClarificationDue != nil && !now.Before(*root.ClarificationDue) {
			if _, err := tx.Exec(ctx, `UPDATE review_requests SET status = 'returned' WHERE id = $1 AND status = 'clarifying'`, root.ID); err != nil {
				return err
			}
			root.Status = "returned"
		}
		return fn(tx, root)
	})
}

func (s *Server) retentionNow() time.Time {
	if s.cfg.Clock != nil {
		return s.cfg.Clock()
	}
	return time.Now()
}

func retentionCoachConsented(ctx context.Context, conn db.DBTX, root retentionRoot) (bool, error) {
	if root.Coach == nil {
		return false, nil
	}
	var consented bool
	err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM coach_retention_consents
WHERE coach_id = $1 AND version = $2 AND (revoked_at IS NULL OR revoked_at > $3))`,
		root.Coach, videoRetentionVersion, root.Created).Scan(&consented)
	return consented, err
}

type retentionRootKey struct {
	Kind string
	ID   uuid.UUID
}

func retentionRootKeys(ctx context.Context, conn db.DBTX, condition string, args ...any) ([]retentionRootKey, error) {
	rows, err := conn.Query(ctx, `SELECT root_type, id FROM video_retention_roots `+condition, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[retentionRootKey])
}

func (s *Server) reconcileRetentionRoots(ctx context.Context) error {
	now := s.retentionNow()
	keys, err := retentionRootKeys(ctx, s.pool, `
WHERE NOT purged AND (
    (retention_anchor_at IS NULL AND terminal AND candidate_anchor <= $1)
    OR retention_was_held IS DISTINCT FROM held)
ORDER BY candidate_anchor NULLS LAST, id`, now)
	if err != nil {
		return err
	}
	for _, key := range keys {
		err := s.withRetentionRoot(ctx, key.Kind, key.ID, func(tx pgx.Tx, root retentionRoot) error {
			if root.Kind != "consultation" || root.Anchor == nil || root.Contract != nil {
				return nil
			}
			// 原依頼として閲覧できる期間は進行中の相談が終わるまで確保する。
			_, err := tx.Exec(ctx, `UPDATE review_requests
SET video_retention_until = GREATEST(video_retention_until, $2),
    coach_material_retention_until = GREATEST(coach_material_retention_until, $3)
WHERE id = $1 AND retention_anchor_at IS NOT NULL`,
				root.LockID, root.effectiveUntil("player"), root.effectiveUntil("coach"))
			return err
		})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
	}
	return nil
}

// releaseRetentionHold runs under the same lock as report, objection and
// deletion writes. Grace begins at the final release, even between job runs.
func (s *Server) releaseRetentionHold(ctx context.Context, tx pgx.Tx, lockID uuid.UUID) error {
	keys, err := retentionRootKeys(ctx, tx, `
WHERE lock_id = $1 AND NOT held AND NOT purged
  AND EXISTS (
    SELECT 1 FROM video_retention_assets a WHERE a.root_type = video_retention_roots.root_type
      AND a.root_id = video_retention_roots.id)
ORDER BY root_type, id`, lockID)
	if err != nil {
		return err
	}
	now := s.retentionNow()
	for _, key := range keys {
		root, err := getRetentionRoot(ctx, tx, key.Kind, key.ID)
		if err != nil {
			return err
		}
		root.WasHeld = true
		if root.reconcile(now) {
			if err := saveRetentionRoot(ctx, tx, root); err != nil {
				return err
			}
		}
	}
	return nil
}
