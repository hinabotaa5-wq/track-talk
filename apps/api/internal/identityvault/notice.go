package identityvault

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
)

type pendingNotice struct {
	ID        int64
	CoachID   uuid.UUID
	CreatedAt time.Time
}

func (s *Service) sendNotice(ctx context.Context, n pendingNotice) error {
	body, err := json.Marshal(map[string]any{
		"access_log_id": n.ID,
		"coach_id":      n.CoachID,
		"viewed_at":     n.CreatedAt,
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.noticeURL+"/internal/identity-view-notice", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+s.noticeToken)
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.noticeClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusNoContent {
		return errors.New("identity view notice rejected")
	}
	_, err = s.vault.Exec(ctx, "UPDATE identity_vault.access_log SET notified_at=now() WHERE id=$1 AND notified_at IS NULL", n.ID)
	return err
}

func (s *Service) notifyPending(ctx context.Context) {
	rows, err := s.vault.Query(ctx, `SELECT id, coach_id, created_at FROM identity_vault.access_log
WHERE notified_at IS NULL ORDER BY id LIMIT 50`)
	if err != nil {
		slog.Warn("identity view notice retry query failed", "err", err)
		return
	}
	var pending []pendingNotice
	for rows.Next() {
		var n pendingNotice
		if err := rows.Scan(&n.ID, &n.CoachID, &n.CreatedAt); err != nil {
			rows.Close()
			slog.Warn("identity view notice retry scan failed", "err", err)
			return
		}
		pending = append(pending, n)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		slog.Warn("identity view notice retry query failed", "err", err)
		return
	}
	for _, n := range pending {
		if err := s.sendNotice(ctx, n); err != nil {
			slog.Warn("identity view notice send failed", "access_log_id", n.ID, "err", err)
		}
	}
}

// RunNoticeRetry は未通知の閲覧記録を起動時と1分ごとに再送する。
func (s *Service) RunNoticeRetry(ctx context.Context) {
	s.notifyPending(ctx)
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.notifyPending(ctx)
		}
	}
}
