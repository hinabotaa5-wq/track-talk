package httpx

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/jackc/pgx/v5"
)

func (s *Server) coachVideoRetentionConsent(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireApprovedReviewCoach(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	if r.Method == http.MethodGet {
		var consented bool
		err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM coach_retention_consents
WHERE coach_id = $1 AND version = $2 AND revoked_at IS NULL)`, p.ID, videoRetentionVersion).Scan(&consented)
		if err != nil {
			MapDBError(w, err)
			return
		}
		JSON(w, http.StatusOK, map[string]any{"consented": consented, "version": videoRetentionVersion})
		return
	}
	var req struct {
		Version string `json:"version"`
		Consent *bool  `json:"consent"`
	}
	if err := DecodeJSON(r, &req); err != nil || req.Consent == nil || req.Version != videoRetentionVersion {
		Error(w, http.StatusBadRequest, "validation_error", "動画保持の同意内容を確認してください")
		return
	}
	err := s.txRaw(ctx, func(_ *db.Queries, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('coach-video-retention:' || $1::uuid::text))`, p.ID); err != nil {
			return err
		}
		if *req.Consent {
			_, err := tx.Exec(ctx, `INSERT INTO coach_retention_consents (coach_id, version)
VALUES ($1, $2) ON CONFLICT (coach_id) WHERE revoked_at IS NULL DO NOTHING`, p.ID, req.Version)
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE coach_retention_consents SET revoked_at = statement_timestamp()
WHERE coach_id = $1 AND revoked_at IS NULL`, p.ID)
		return err
	})
	if err == nil && *req.Consent {
		err = s.applyCoachRetentionConsent(ctx, p.ID)
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) applyCoachRetentionConsent(ctx context.Context, coachID uuid.UUID) error {
	keys, err := retentionRootKeys(ctx, s.pool, `
WHERE coach_id = $1 AND retention_policy = 'extended' AND NOT purged AND NOT retention_access_closed
  AND video_retention_until > now()
  AND (coach_material_retention_until IS NULL OR coach_material_retention_until < video_retention_until)
ORDER BY id`, coachID)
	if err != nil {
		return err
	}
	for _, key := range keys {
		err := s.withRetentionRoot(ctx, key.Kind, key.ID, func(tx pgx.Tx, root retentionRoot) error {
			if root.Coach == nil || *root.Coach != coachID || root.Policy != "extended" || root.Purged {
				return nil
			}
			consented, err := retentionCoachConsented(ctx, tx, root)
			if err != nil || !consented {
				return err
			}
			root.CoachUntil = latestRetentionDate(root.CoachUntil, root.PlayerUntil)
			return saveRetentionRoot(ctx, tx, root)
		})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
	}
	return nil
}

func (s *Server) refuseRetentionDocuments(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	accepted, err := hasInitialDocumentConsents(r.Context(), s.q, p.ID)
	if err != nil {
		MapDBError(w, err)
		return
	}
	if accepted {
		Error(w, http.StatusConflict, "conflict", "すでに同意しています")
		return
	}
	_, err = s.pool.Exec(r.Context(), `
INSERT INTO video_retention_document_refusals (user_id, version) VALUES ($1, $2)
ON CONFLICT (user_id) DO UPDATE SET version = excluded.version, refused_at = statement_timestamp()`,
		p.ID, termsDocumentVersion)
	if err != nil {
		MapDBError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) requireRetentionDecision(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		switch {
		case path == "/v1/me" && (r.Method == http.MethodGet || r.Method == http.MethodDelete),
			path == "/v1/me/residence" && r.Method == http.MethodGet,
			path == "/v1/me/video-retention" || strings.HasPrefix(path, "/v1/me/video-retention/"),
			path == "/v1/me/coach-email-code" || path == "/v1/me/coach-email-code/verify",
			path == "/v1/me/consents/documents" || path == "/v1/me/consents/documents/refuse" || path == "/v1/me/consents/overseas":
			next.ServeHTTP(w, r)
			return
		}
		identity, ok := userIdentity(r.Context())
		if !ok {
			next.ServeHTTP(w, r)
			return
		}
		var refused bool
		err := s.pool.QueryRow(r.Context(), `SELECT EXISTS (SELECT 1 FROM video_retention_document_refusals
WHERE user_id = $1 AND version = $2)`, identity.UserID, termsDocumentVersion).Scan(&refused)
		if err != nil {
			MapDBError(w, err)
			return
		}
		if refused {
			Error(w, http.StatusForbidden, "documents_consent_required", "動画の保持管理と退会を利用できます。ほかの機能には規約とプライバシーポリシーへの同意が必要です")
			return
		}
		next.ServeHTTP(w, r)
	})
}
