package httpx

import (
	"context"
	"strconv"
	"time"

	"github.com/google/uuid"
)

func retentionStopsPlayback(root retentionRoot, assets []retentionAsset, role string, now time.Time) map[string]bool {
	blocked := make(map[string]bool, len(assets))
	closed := root.Purged || root.AccessClosed && !root.Held
	// 起算点（返却時点）ではなくコーチの閲覧期限で止める。期限未確定（reconcile前）は止めない。
	end := root.effectiveUntil("coach")
	coachClosed := role == "coach" && end != nil && !now.Before(*end) && !root.Held && !root.ConsultationOpen
	for _, a := range assets {
		blocked[a.Key] = closed || a.State != "active" || a.RevokedElsewhere || coachClosed
	}
	return blocked
}

func (s *Server) retentionPlayback(ctx context.Context, kind string, id uuid.UUID, role string) (retentionRoot, map[string]bool, error) {
	root, err := getRetentionRoot(ctx, s.pool, kind, id)
	if err != nil {
		return root, nil, err
	}
	assets, err := getRetentionAssets(ctx, s.pool, kind, id)
	if err != nil {
		return root, nil, err
	}
	return root, retentionStopsPlayback(root, assets, role, s.retentionNow()), nil
}

func (s *Server) filterReviewPlayback(ctx context.Context, out map[string]any, id uuid.UUID, role string) error {
	root, blocked, err := s.retentionPlayback(ctx, "review", id, role)
	if err != nil {
		return err
	}
	if blocked["video"] {
		out["video_url"], out["thumbnail_url"] = nil, nil
	}
	if blocked["demo"] {
		if response, ok := out["response"].(map[string]any); ok {
			response["demo_video_url"] = nil
		}
	}
	if groups, ok := out["premium_groups"].([]map[string]any); ok {
		for _, group := range groups {
			for _, video := range group["videos"].([]map[string]any) {
				position := video["position"].(int16)
				if blocked["video-"+strconv.Itoa(int(position))] {
					video["video_url"], video["thumbnail_url"] = nil, nil
				}
			}
		}
	}
	out["clarification_due"] = root.ClarificationDue
	return nil
}

func (s *Server) filterConsultationPlayback(ctx context.Context, out map[string]any, id uuid.UUID, role string) error {
	root, blocked, err := s.retentionPlayback(ctx, "consultation", id, role)
	if err != nil {
		return err
	}
	if blocked["video"] {
		out["video_url"], out["video_public_id"] = nil, nil
	}
	if blocked["answer-video"] {
		out["answer_video_url"] = nil
	}
	out["clarification_due"] = root.ClarificationDue
	return nil
}
