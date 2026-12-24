package httpx

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/jackc/pgx/v5"
)

const removedReviewText = "（運営により削除されました）"

func healthHoldState(rr db.ReviewRequest) map[string]any {
	return map[string]any{
		"request_id": rr.ID, "status": rr.Status, "plan": rr.Plan, "assigned": rr.CoachID != nil,
		"due_at": rr.DueAt, "resubmit_by": rr.ResubmitBy, "clarification_deadline": rr.ClarificationDeadline,
		"held": rr.HealthHoldAt != nil, "held_at": rr.HealthHoldAt, "reason_code": rr.HealthHoldReason,
		"masked": rr.HealthMaskedAt != nil, "masked_at": rr.HealthMaskedAt,
	}
}

func (s *Server) adminGetHealthHold(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	rr, err := s.q.GetReviewRequest(r.Context(), id)
	s.writeHealthHold(w, r, rr, err)
}

var errHoldRequired = errors.New("review is not held")

func (s *Server) writeHealthHold(w http.ResponseWriter, r *http.Request, rr db.ReviewRequest, err error) {
	// Older clarifications derive the initial deadline from the question time.
	if err == nil && rr.Status == "clarifying" && rr.ClarificationDeadline == nil {
		err = s.pool.QueryRow(r.Context(), `SELECT clarify_requested_at + interval '168 hours' FROM review_responses WHERE request_id=$1`, rr.ID).Scan(&rr.ClarificationDeadline)
		if errors.Is(err, pgx.ErrNoRows) {
			err = nil
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		Error(w, 404, "not_found", "依頼が見つかりません")
	case errors.Is(err, errHoldRequired):
		Error(w, 409, "conflict", "表示停止中の依頼だけマスキングできます")
	case err != nil:
		MapDBError(w, err)
	default:
		JSON(w, 200, healthHoldState(rr))
	}
}

func (s *Server) adminChangeHealthHold(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	var req struct {
		ID     uuid.UUID `json:"request_id"`
		Action string    `json:"action"`
		Reason string    `json:"reason_code"`
	}
	if DecodeJSON(r, &req) != nil || req.ID == uuid.Nil || (req.Action != "hold" && req.Action != "release" && req.Action != "mask") {
		Error(w, 400, "validation_error", "依頼IDまたは操作が不正です")
		return
	}
	if (req.Action == "hold" || req.Reason != "") && req.Reason != "detection_leak" && req.Reason != "athlete_request" && req.Reason != "operator_judgment" {
		Error(w, 400, "validation_error", "理由コードが不正です")
		return
	}
	ctx := r.Context()
	var after db.ReviewRequest
	err := s.tx(ctx, func(q *db.Queries) error {
		before, err := q.LockReviewRequest(ctx, req.ID)
		if err != nil {
			return err
		}
		switch req.Action {
		case "hold":
			err = q.HoldReview(ctx, db.HoldReviewParams{ID: req.ID, Actor: admin.ID, Reason: req.Reason})
		case "release":
			err = q.ReleaseReviewHold(ctx, req.ID)
		case "mask":
			if before.HealthHoldAt == nil {
				return errHoldRequired
			}
			if before.HealthMaskedAt == nil || before.HealthMaskedAt.Before(*before.HealthHoldAt) {
				err = maskReview(ctx, q, req.ID, admin.ID)
			}
		}
		if err != nil {
			return err
		}
		after, err = q.GetReviewRequest(ctx, req.ID)
		if err != nil {
			return err
		}
		return recordAdminAction(ctx, q, r, admin.ID, "health_hold."+req.Action, "review_request", req.ID, healthHoldState(before), healthHoldState(after))
	})
	s.writeHealthHold(w, r, after, err)
}

func maskReview(ctx context.Context, q *db.Queries, id, actor uuid.UUID) error {
	if err := q.MaskReview(ctx, db.MaskReviewParams{ID: id, Actor: actor, Marker: removedReviewText}); err != nil {
		return err
	}
	if err := q.MaskReviewGroups(ctx, db.MaskReviewGroupsParams{ID: id, Marker: removedReviewText}); err != nil {
		return err
	}
	if err := q.MaskReviewVideos(ctx, db.MaskReviewVideosParams{ID: id, Marker: removedReviewText}); err != nil {
		return err
	}
	if err := q.MaskReviewConsultations(ctx, db.MaskReviewConsultationsParams{ID: id, Marker: removedReviewText}); err != nil {
		return err
	}
	if err := q.DeleteReviewConsultationTranslations(ctx, &id); err != nil {
		return err
	}
	if err := q.DeleteReviewTranslations(ctx, id); err != nil {
		return err
	}
	if err := q.ClearUSCheckoutApplication(ctx, id.String()); err != nil {
		return err
	}
	return q.DeleteReviewTranslationItems(ctx, id)
}

// Use an allowlist while suspended. In particular, no response attachments,
// nested original_question, premium titles or signed playback links may escape.
func heldReviewJSON(rr db.ReviewRequest) map[string]any {
	return map[string]any{
		"id": rr.ID, "status": rr.Status, "plan": rr.Plan, "tier": rr.Tier,
		"event": rr.Event, "events": reviewRequestEvents(rr),
		"created_at": rr.CreatedAt, "due_at": rr.DueAt, "returned_at": rr.ReturnedAt,
		"health_hold": true, "question": "", "focus": []string{},
		"video_url": nil, "thumbnail_url": nil,
	}
}

func reviewVisibility(out map[string]any, rr db.ReviewRequest) map[string]any {
	if rr.HealthHoldAt != nil {
		out["health_hold"] = true
		out["withdrawal"] = nil
	}
	if rr.HealthMaskedAt != nil {
		out["health_masked"] = true
	}
	return out
}
