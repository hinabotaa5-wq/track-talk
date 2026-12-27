package httpx

import (
	"net/http"
	"strings"

	"github.com/google/uuid"
)

// 規約・プライバシーへの同意を拒否した利用者は、退会とプライバシー請求を利用できる（#1883 で保持管理は廃止）。
// 拒否記録の表名は video_retention_document_refusals のまま（既存記録を壊さない）。

func (s *Server) refuseRetentionDocuments(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	accepted, err := hasInitialConsentsForResidence(r.Context(), s.q, p.ID)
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

func isPrivacyAppealPath(path string) bool {
	rest, ok := strings.CutPrefix(path, "/v1/me/privacy-requests/")
	if !ok {
		return false
	}
	id, ok := strings.CutSuffix(rest, "/appeal")
	if !ok || len(id) != 36 {
		return false
	}
	_, err := uuid.Parse(id)
	return err == nil
}

func (s *Server) requireRetentionDecision(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		switch {
		case path == "/v1/coach/me" && r.Method == http.MethodGet,
			path == "/v1/me/privacy-requests" && (r.Method == http.MethodGet || r.Method == http.MethodPost),
			path == "/v1/me/promotional-email" && r.Method == http.MethodGet,
			path == "/v1/me/promotional-email/opt-out" && r.Method == http.MethodPost,
			path == "/v1/me/locale" && r.Method == http.MethodPatch,
			path == "/v1/me/residence/google-registration" && r.Method == http.MethodPost,
			r.Method == http.MethodPost && isPrivacyAppealPath(path),
			path == "/v1/me" && (r.Method == http.MethodGet || r.Method == http.MethodDelete),
			path == "/v1/me/residence" && r.Method == http.MethodGet,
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
WHERE user_id = $1)`, identity.UserID).Scan(&refused)
		if err != nil {
			MapDBError(w, err)
			return
		}
		if refused {
			Error(w, http.StatusForbidden, "documents_consent_required", "退会を利用できます。ほかの機能には規約とプライバシーポリシーへの同意が必要です")
			return
		}
		next.ServeHTTP(w, r)
	})
}
