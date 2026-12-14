package httpx

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/jackc/pgx/v5"
)

func (s *Server) retentionIdentity(w http.ResponseWriter, r *http.Request) (db.Profile, string, uuid.UUID, bool) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return p, "", uuid.Nil, false
	}
	kind := chi.URLParam(r, "kind")
	if retentionTable(kind) == "" {
		Error(w, http.StatusNotFound, "not_found", "見つかりませんでした")
		return p, kind, uuid.Nil, false
	}
	id, ok := parseUUIDParam(w, r, "id")
	return p, kind, id, ok
}

func (s *Server) retentionDocumentConsent(r *http.Request, p db.Profile) (bool, error) {
	docs, err := hasInitialDocumentConsents(r.Context(), s.q, p.ID)
	if err != nil || !docs {
		return false, err
	}
	return hasOverseasConsent(r.Context(), s.q, p.ID)
}

func (s *Server) listVideoRetention(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	rows, err := s.pool.Query(r.Context(), `
SELECT root_type, id, created_at FROM video_retention_roots
WHERE (CASE WHEN buyer_id IS NOT NULL AND buyer_id IS DISTINCT FROM requester_id THEN buyer_id = $1
           ELSE requester_id = $1 END
       OR coach_id = $1 AND EXISTS (
           SELECT 1 FROM video_retention_assets a WHERE a.root_type = video_retention_roots.root_type
             AND a.root_id = video_retention_roots.id AND a.owner_role = 'coach'))
  AND (root_type <> 'consultation' OR status NOT IN ('draft','awaiting_payment'))
ORDER BY created_at DESC, id DESC`, p.ID)
	if err != nil {
		MapDBError(w, err)
		return
	}
	type item struct {
		Kind string    `json:"kind"`
		ID   uuid.UUID `json:"id"`
		At   time.Time `json:"created_at"`
	}
	items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[item])
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, items)
}

func (s *Server) videoRetentionStatus(w http.ResponseWriter, r *http.Request) {
	p, kind, id, ok := s.retentionIdentity(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	accepted, err := s.retentionDocumentConsent(r, p)
	if err != nil {
		MapDBError(w, err)
		return
	}
	var result map[string]any
	err = s.withRetentionRoot(ctx, kind, id, func(tx pgx.Tx, root retentionRoot) error {
		role := root.role(p.ID)
		if role == "" {
			return pgx.ErrNoRows
		}
		assets, err := getRetentionAssets(ctx, tx, kind, id)
		if err != nil {
			return err
		}
		now := s.retentionNow()
		coachConsent, err := retentionCoachConsented(ctx, tx, root)
		if err != nil {
			return err
		}
		view := make([]map[string]any, 0, len(assets))
		var deletable bool
		for _, a := range assets {
			if role == "coach" && a.Owner != "coach" {
				continue
			}
			state := a.State
			if root.Purged && state == "active" {
				state = "deleted"
				if a.Shared {
					state = "shared_retained"
				}
			}
			if a.RevokedElsewhere && state != "deleted" {
				state = "deletion_pending"
			}
			deletable = deletable || state == "active" || role == "coach" && state == "shared_retained"
			view = append(view, map[string]any{
				"id": a.Key, "owner": a.Owner, "state": state,
				"download": state == "active" && a.Owner == "player" && root.downloadAllowed(role, now),
			})
		}
		var latest *time.Time
		if root.Anchor != nil {
			latest = retentionAfter(*root.Anchor, retentionMaxDays*retentionDay)
		}
		result = map[string]any{
			"kind": kind, "role": role, "assets": view, "policy": root.Policy, "status": root.Status,
			"player_until": root.effectiveUntil("player"), "coach_until": root.effectiveUntil("coach"),
			"clarification_due": root.ClarificationDue, "selection_deadline": root.SelectionDeadline,
			"extension_limit": latest, "coach_consented": coachConsent, "deletable": deletable,
			"can_extend": accepted && role == "player" && !root.Minor && !purchaseNoticeRequired(p, now) &&
				root.selectionAvailable(now) && deletable,
			"can_revoke":      accepted && role == "player" && root.Policy == "extended",
			"can_export_text": role != "coach" && !root.AccessClosed && !root.Hidden,
			"access_closed":   root.AccessClosed,
		}
		return nil
	})
	if err != nil {
		MapDBError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	JSON(w, http.StatusOK, result)
}

type videoRetentionSelection struct {
	Days    int    `json:"days"`
	Version string `json:"version"`
	Revoke  bool   `json:"revoke"`
}

func (s *Server) selectVideoRetention(w http.ResponseWriter, r *http.Request) {
	p, kind, id, ok := s.retentionIdentity(w, r)
	if !ok {
		return
	}
	var req videoRetentionSelection
	if err := DecodeJSON(r, &req); err != nil || !req.Revoke &&
		(req.Version != videoRetentionVersion || req.Days < retentionDefaultDays || req.Days > retentionMaxDays) {
		Error(w, http.StatusBadRequest, "validation_error", "保持期間と同意の文面を選んでください")
		return
	}
	accepted, err := s.retentionDocumentConsent(r, p)
	if err != nil {
		MapDBError(w, err)
		return
	}
	if !accepted {
		Error(w, http.StatusForbidden, "documents_consent_required", "保持を延ばすには、規約とプライバシーポリシーへの同意が必要です")
		return
	}
	ctx := r.Context()
	now := s.retentionNow()
	err = s.withRetentionRoot(ctx, kind, id, func(tx pgx.Tx, root retentionRoot) error {
		if root.role(p.ID) != "player" {
			return pgx.ErrNoRows
		}
		if root.Minor || purchaseNoticeRequired(p, now) || root.Anchor == nil || !req.Revoke && !root.selectionAvailable(now) {
			return errRetentionSelectionUnavailable
		}
		if req.Revoke {
			return revokeVideoRetention(ctx, tx, root, p.ID, now)
		}
		if req.Days == retentionDefaultDays && root.SelectionDeadline == nil {
			return errRetentionSelectionUnavailable
		}
		var active bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (
    SELECT 1 FROM video_retention_assets a LEFT JOIN video_asset_deletions d USING (root_type, root_id, asset_id)
    WHERE a.root_type = $1 AND a.root_id = $2 AND COALESCE(d.state, 'active') = 'active'
)`, kind, id).Scan(&active); err != nil {
			return err
		}
		if !active {
			return errRetentionSelectionUnavailable
		}
		coachConsented, err := retentionCoachConsented(ctx, tx, root)
		if err != nil {
			return err
		}
		chosen := retentionAfter(*root.Anchor, time.Duration(req.Days)*retentionDay)
		enrollment := latestRetentionDate(root.SelectionDeadline, root.effectiveUntil("player"))
		if root.Policy == "extended" {
			chosen = latestRetentionDate(chosen, root.PlayerUntil)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO video_retention_consents
(root_type, root_id, user_id, version, selected_days, selection_deadline)
VALUES ($1, $2, $3, $4, $5, $6)`, kind, id, p.ID, req.Version, req.Days, enrollment); err != nil {
			return err
		}
		root.PlayerUntil = latestRetentionDate(chosen, root.SelectionDeadline)
		if coachConsented {
			root.CoachUntil = latestRetentionDate(root.CoachUntil, root.PlayerUntil)
		}
		root.Policy = "extended"
		return saveRetentionRoot(ctx, tx, root)
	})
	if errors.Is(err, errRetentionSelectionUnavailable) {
		Error(w, http.StatusConflict, "retention_unavailable", "この注文の保持期間は変更できません")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

var errRetentionSelectionUnavailable = errors.New("retention selection unavailable")

func revokeVideoRetention(ctx context.Context, tx pgx.Tx, root retentionRoot, uid uuid.UUID, now time.Time) error {
	if root.Policy != "extended" {
		return errRetentionSelectionUnavailable
	}
	_, err := tx.Exec(ctx, `
UPDATE video_retention_consents SET revoked_at = $4
WHERE root_type = $1 AND root_id = $2 AND user_id = $3 AND revoked_at IS NULL`,
		root.Kind, root.ID, uid, now)
	if err != nil {
		return err
	}
	grace := retentionAfter(now, retentionGrace)
	root.PlayerUntil = latestRetentionDate(retentionAfter(*root.Anchor, retentionDefaultDays*retentionDay), grace)
	root.CoachUntil = root.PlayerUntil
	root.Policy = "default30"
	if root.SelectionDeadline != nil {
		root.Policy = "legacy"
		root.CoachUntil = latestRetentionDate(retentionAfter(*root.Anchor, retentionGrace), grace)
	}
	return saveRetentionRoot(ctx, tx, root)
}

func (r retentionRoot) downloadAllowed(role string, now time.Time) bool {
	if role != "player" && role != "buyer" || r.Purged || r.Hidden || r.AccessClosed {
		return false
	}
	due := r.effectiveUntil("player")
	return due == nil || now.Before(*due)
}

func (s *Server) downloadVideoRetention(w http.ResponseWriter, r *http.Request) {
	p, kind, id, ok := s.retentionIdentity(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	key := chi.URLParam(r, "asset")
	var audit uuid.UUID
	var asset retentionAsset
	err := s.withRetentionRoot(ctx, kind, id, func(tx pgx.Tx, root retentionRoot) error {
		now := s.retentionNow()
		if !root.downloadAllowed(root.role(p.ID), now) {
			return pgx.ErrNoRows
		}
		assets, err := getRetentionAssets(ctx, tx, kind, id)
		if err != nil {
			return err
		}
		for _, candidate := range assets {
			if candidate.Key == key && candidate.Owner == "player" && candidate.State == "active" && !candidate.RevokedElsewhere {
				asset = candidate
				audit, err = claimVideoDownload(ctx, tx, root, p.ID, &asset.ID, now)
				return err
			}
		}
		return pgx.ErrNoRows
	})
	w.Header().Set("Cache-Control", "no-store")
	if !writeVideoDownloadError(w, err) {
		return
	}
	err = streamVideoDownload(w, r, s.cloud, asset.ID)
	s.finishVideoDownload(ctx, audit, err == nil)
}

var errVideoDownloadLimit = errors.New("video download limit")

func claimVideoDownload(ctx context.Context, tx pgx.Tx, root retentionRoot, uid uuid.UUID, assetID *string, now time.Time) (uuid.UUID, error) {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('video-download:' || $1::uuid::text))`, uid); err != nil {
		return uuid.Nil, err
	}
	var inFlight, daily int
	err := tx.QueryRow(ctx, `
SELECT count(*) FILTER (WHERE completed_at IS NULL AND started_at >= $2::timestamptz - interval '3 minutes'),
       count(*) FILTER (WHERE (started_at AT TIME ZONE 'Asia/Tokyo')::date = ($2::timestamptz AT TIME ZONE 'Asia/Tokyo')::date)
FROM video_download_audit
WHERE user_id = $1 AND started_at >= $2::timestamptz - interval '25 hours' AND asset_id IS NOT NULL`, uid, now).Scan(&inFlight, &daily)
	if err != nil {
		return uuid.Nil, err
	}
	if assetID != nil && (inFlight >= 2 || daily >= 20) {
		return uuid.Nil, errVideoDownloadLimit
	}
	var audit uuid.UUID
	err = tx.QueryRow(ctx, `INSERT INTO video_download_audit (user_id, root_type, root_id, asset_id, started_at)
VALUES ($1, $2, $3, $4, $5) RETURNING id`, uid, root.Kind, root.ID, assetID, now).Scan(&audit)
	return audit, err
}

func writeVideoDownloadError(w http.ResponseWriter, err error) bool {
	switch {
	case err == nil:
		return true
	case errors.Is(err, errVideoDownloadLimit):
		Error(w, http.StatusTooManyRequests, "download_limit", "ダウンロードは同時に2本、1日に20本までです")
	default:
		MapDBError(w, err)
	}
	return false
}

func (s *Server) finishVideoDownload(ctx context.Context, audit uuid.UUID, ok bool) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	if _, err := s.pool.Exec(ctx, `UPDATE video_download_audit
SET completed_at = statement_timestamp(), succeeded = $2 WHERE id = $1`, audit, ok); err != nil {
		slog.Warn("update video download audit", "id", audit, "err", err)
	}
}

func (s *Server) exportVideoRetentionText(w http.ResponseWriter, r *http.Request) {
	p, kind, id, ok := s.retentionIdentity(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	var audit uuid.UUID
	var text string
	err := s.withRetentionRoot(ctx, kind, id, func(tx pgx.Tx, root retentionRoot) error {
		role := root.role(p.ID)
		if role != "player" && role != "buyer" || root.Hidden || root.AccessClosed {
			return pgx.ErrNoRows
		}
		var err error
		text, err = retentionExportText(ctx, db.New(tx), root, p.Locale)
		if err != nil {
			return err
		}
		audit, err = claimVideoDownload(ctx, tx, root, p.ID, nil, s.retentionNow())
		return err
	})
	if !writeVideoDownloadError(w, err) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="tracktalk-response.txt"`)
	_, err = w.Write([]byte(text))
	s.finishVideoDownload(ctx, audit, err == nil)
}

func retentionExportText(ctx context.Context, q *db.Queries, root retentionRoot, locale string) (string, error) {
	var text strings.Builder
	label := func(ja, en string) string {
		if locale == "en" {
			return en
		}
		return ja
	}
	section := func(heading string, lines ...*string) {
		var parts []string
		for _, line := range lines {
			if line != nil && *line != "" {
				parts = append(parts, *line)
			}
		}
		if len(parts) > 0 {
			text.WriteString(heading + "\n" + strings.Join(parts, "\n") + "\n\n")
		}
	}
	switch root.Kind {
	case "review":
		rr, err := q.GetReviewRequest(ctx, root.ID)
		if err != nil {
			return "", err
		}
		section(label("質問", "Question"), rr.OriginalQuestion, &rr.Question)
		section(label("内容確認", "Request for details"), rr.InfoRequest)
		rs, err := q.GetReviewResponse(ctx, root.ID)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && rs.HiddenAt != nil {
			return text.String(), nil
		}
		if err != nil {
			return "", err
		}
		fixes := strings.Join(rs.FixPoints, "\n")
		section(label("回答", "Response"), rs.GoodPoint, &fixes, rs.Drill, rs.Hitokoto, rs.Cue, rs.SuccessCriteria, rs.NextVideo, rs.DemoVideoNote)
		items, err := q.ListReviewResponseItems(ctx, []uuid.UUID{root.ID})
		if err != nil {
			return "", err
		}
		for _, item := range items {
			section(item.Title, &item.Body)
		}
		groups, err := q.ListReviewRequestVideoGroups(ctx, root.ID)
		if err != nil {
			return "", err
		}
		sections, err := q.ListReviewResponseSections(ctx, root.ID)
		if err != nil {
			return "", err
		}
		for _, group := range groups {
			for _, answer := range sections {
				if answer.GroupPosition == group.Position {
					section(group.Title, group.FocusNote, &answer.Body)
				}
			}
		}
		section(label("まとめ", "Summary"), rs.Summary)
		section(label("確認質問", "Follow-up question"), rs.ClarifyBody)
		section(label("補足", "Clarification"), rs.Clarification)
	case "contract":
		messages, err := q.ListCoachingMessages(ctx, root.ID)
		if err != nil {
			return "", err
		}
		for _, m := range messages {
			heading := label("選手", "Athlete")
			if m.SenderRole == "coach" {
				heading = label("コーチ", "Coach")
			}
			section(heading, &m.Body)
		}
	case "consultation":
		c, err := q.GetConsultation(ctx, root.ID)
		if err != nil {
			return "", err
		}
		section(label("質問", "Question"), &c.Question)
		section(label("回答", "Response"), &c.Answer)
		section(label("確認質問", "Follow-up question"), c.ClarifyBody)
		section(label("補足", "Clarification"), c.Clarification)
	}
	return text.String(), nil
}
