package httpx

import "net/http"

// adminCounts は、管理画面（/admin）のタブの赤バッジの件数を1回で返す（本体 #2384）。
// 一覧 API の meta.total（全件数）とは意味が別で、問い合わせは未読、通報とコーチは未対応を数える。
//   - reports_open：通報のうち status='open'
//   - feedback_unseen／contact_unseen：未読（応答済みを除く）
//   - requests_unresponded：商品リクエストの未返信数（画面には非表示）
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
		"privacy_pending":            c.PrivacyPending,
		"feedback_unseen":            c.FeedbackUnseen,
		"contact_unseen":             c.ContactUnseen,
		"requests_unresponded":       c.RequestsUnresponded,
		"coach_applications_pending": c.CoachApplicationsPending,
		"coach_prices_pending":       c.CoachPricesPending,
	})
}
