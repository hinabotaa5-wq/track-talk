package httpx

import "net/http"

// adminCounts は、管理画面（/admin）のタブの赤バッジに出す未対応数を1回で返す（本体 #2384）。
// 一覧 API の meta.total（全件数）とは意味が別で、対応が残っている件数だけを数える。
//   - reports_open：通報のうち status='open'
//   - feedback_unresponded／contact_unresponded／requests_unresponded：source 別の問い合わせのうち未返信（responded_at IS NULL）
//   - coach_applications_pending：審査待ちのコーチ応募（本体 #2385、コーチタブの赤バッジ）
//   - coach_prices_pending：承認待ちの価格申請。応募時の希望価格（source='coach_apply'）は応募側で数えるので含めない
func (s *Server) adminCounts(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	c, err := s.q.CountAdminUnhandled(r.Context())
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{
		"reports_open":               c.ReportsOpen,
		"feedback_unresponded":       c.FeedbackUnresponded,
		"contact_unresponded":        c.ContactUnresponded,
		"requests_unresponded":       c.RequestsUnresponded,
		"coach_applications_pending": c.CoachApplicationsPending,
		"coach_prices_pending":       c.CoachPricesPending,
	})
}
