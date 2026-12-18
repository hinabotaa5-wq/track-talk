package httpx

import (
	"context"
	"fmt"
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
	if response, ok := out["response"].(map[string]any); ok {
		if blocked["demo"] {
			response["demo_video_url"] = nil
		}
		// 注釈写真（本体 #2052）は1枚ずつ保持の対象。期限・削除の後は URL を出さず、期限切れとして示す。
		expireAnnotationPhotos(response, blocked)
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

// expireAnnotationPhotos は、見せられなくなった注釈写真の URL を消して expired にする。blocked が nil なら全部。
func expireAnnotationPhotos(response map[string]any, blocked map[string]bool) {
	photos, ok := response["annotation_photos"].([]map[string]any)
	if !ok {
		return
	}
	for _, photo := range photos {
		key := fmt.Sprintf("annotation-%v", photo["id"])
		if blocked == nil || blocked[key] {
			photo["url"], photo["expired"] = nil, true
		}
	}
}
