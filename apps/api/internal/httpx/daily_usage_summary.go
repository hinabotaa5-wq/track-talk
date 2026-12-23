package httpx

import (
	"crypto/subtle"
	"log/slog"
	"net/http"
	"time"

	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/jst"
)

// dailyUsageSummary は日次報告用の集計だけを返す。秘密のヘッダーがないと受け付けない。
// 個人情報（ID・名前・メール・本文）は返さない。コーチングの公開状態には寄せない。
func (s *Server) dailyUsageSummary(w http.ResponseWriter, r *http.Request) {
	secret := s.cfg.DailyUsageSecret
	got := r.Header.Get("X-Daily-Usage-Secret")
	if secret == "" || subtle.ConstantTimeCompare([]byte(got), []byte(secret)) != 1 {
		Error(w, http.StatusNotFound, "not_found", "見つかりませんでした")
		return
	}
	now := s.now().In(jst.Zone)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, jst.Zone)
	yesterday := today.AddDate(0, 0, -1)
	row, err := s.q.DailyUsageSummary(r.Context(), db.DailyUsageSummaryParams{
		Day:      yesterday,
		DayStart: yesterday,
		DayEnd:   today,
		Now:      now,
	})
	if err != nil {
		slog.Error("daily usage summary", "err", err)
		Error(w, http.StatusInternalServerError, "internal_error", "処理できませんでした")
		return
	}
	// 収集開始日より前は未収集なので、0ではなく null を返す。
	var signups *int64
	if row.SignupsCollected != nil && *row.SignupsCollected {
		signups = &row.SignupsYesterday
	}
	w.Header().Set("Cache-Control", "no-store")
	JSON(w, http.StatusOK, map[string]any{
		"date":                              yesterday.Format("2006-01-02"),
		"generated_at":                      now.Format(time.RFC3339),
		"signups_yesterday":                 signups,
		"review_requests_created_yesterday": row.ReviewRequestsCreatedYesterday,
		"review_returned_yesterday":         row.ReviewReturnedYesterday,
		"review_pending":                    row.ReviewPending,
		"review_overdue":                    row.ReviewOverdue,
		"review_due_within_12h":             row.ReviewDueWithin12h,
		"coach_applications_pending":        row.CoachApplicationsPending,
		"coaches_on_duty":                   row.CoachesOnDuty,

		// 依頼の状態別の区分（定義は queries/daily_usage.sql の DailyUsageSummary）。
		// 既存の項目は意味を変えず、全状態がどれか1つに入るよう足している。
		"review_awaiting_payment":    row.ReviewAwaitingPayment,
		"review_needs_info":          row.ReviewNeedsInfo,
		"review_clarifying":          row.ReviewClarifying,
		"review_closed":              row.ReviewClosed,
		"review_status_unclassified": row.ReviewStatusUnclassified,
		"review_requests_total":      row.ReviewRequestsTotal,
	})
}
