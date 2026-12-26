package httpx

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/mail"
	"github.com/hinata/track-talk/apps/api/internal/privacyops"
)

// 異議は元の請求の期限・延長とは別に、異議を受け付けた日から数える。
func privacyDeadline(received time.Time, extended bool, appeal *time.Time) (privacyops.RightsRequest, time.Time) {
	req := privacyops.RightsRequest{ReceivedAt: received, Extended: extended}
	if appeal != nil {
		req.AppealReceivedAt = *appeal
		return req, req.AppealDeadline()
	}
	return req, req.Deadline()
}

func (s *Server) notifyPrivacyReceipt(ctx context.Context, row db.PrivacyRightsRequest) {
	req, due := privacyDeadline(row.ReceivedAt, row.Extended, row.AppealReceivedAt)
	// 保存済み。失敗は notifyOperatorNotice が記録し、受付結果には影響させない。
	_ = s.sendPrivacyNotice(ctx, row.ID, row.Kind, req, due, "received")
}

func (s *Server) sendPrivacyNotice(ctx context.Context, id uuid.UUID, kind string, req privacyops.RightsRequest, due time.Time, event string) error {
	received := req.ReceivedAt
	phase := "request"
	if !req.AppealReceivedAt.IsZero() {
		received = req.AppealReceivedAt
		phase = "appeal"
		kind += "（異議）"
	}
	title := map[string]string{"received": "受付", "week": "回答期限まで7日以内", "overdue": "回答期限超過"}[event]
	msg := mail.Message{Subject: "プライバシー請求の" + title, Text: fmt.Sprintf("種類：%s\n受付日時：%s\n回答期限：%s\n請求ID：%s\n%s/privacy", kind, operatorNoticeTime(received), operatorNoticeTime(due), id, s.operatorAdminLink())}
	key := fmt.Sprintf("privacy-%s-%s-%s-%d", id, phase, event, due.UnixMicro())
	return s.notifyOperatorNotice(ctx, msg, key, "privacy_request_id", id.String())
}

func (s *Server) notifyPrivacyDeadlines(ctx context.Context, now time.Time) error {
	rows, err := s.q.ListPrivacyNoticeCandidates(ctx, now)
	if err != nil {
		return err
	}
	for _, row := range rows {
		req, due := privacyDeadline(row.ReceivedAt, row.Extended, row.AppealReceivedAt)
		if now.Before(due.AddDate(0, 0, -7)) {
			continue
		}
		overdue := req.Overdue(now)
		event, sent := "week", row.RemindedDeadline
		if overdue {
			event, sent = "overdue", row.OverdueNotifiedDeadline
		}
		if sent != nil && sent.Equal(due) {
			continue
		}
		if err := s.sendPrivacyNotice(ctx, row.ID, row.Kind, req, due, event); err != nil {
			continue
		}
		if err := s.q.MarkPrivacyDeadlineNotice(ctx, db.MarkPrivacyDeadlineNoticeParams{
			ID: row.ID, Deadline: due, Overdue: overdue, Status: row.Status, Extended: row.Extended, AppealReceivedAt: row.AppealReceivedAt,
		}); err != nil {
			return err
		}
	}
	return nil
}
