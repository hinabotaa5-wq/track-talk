package httpx

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/mail"
	"github.com/hinata/track-talk/apps/api/internal/privacyops"
	"github.com/jackc/pgx/v5"
)

// A21 privacyops 配線（US-09/US-05）。権利行使（開示・訂正・削除）の
// 受付→伝播記録→完了と、販促メールの即時抑制を永続化する。
// 本人確認・権限は既存の認証（requireProfile / requireAdmin）を通し、
// 迂回しない。税務証拠・取引記録は7年保持で削除伝播の対象外
// （privacyops.DeletionPlan）。委託先確認は記録の仕組みまでで、
// B6 の突合完了は主張しない。

func privacyRequestJSON(row db.PrivacyRightsRequest) map[string]any {
	_, deadline := privacyDeadline(row.ReceivedAt, row.Extended, row.AppealReceivedAt)
	return map[string]any{
		"id": row.ID, "kind": row.Kind, "status": row.Status,
		"detail": row.Detail, "received_at": row.ReceivedAt,
		"deadline": deadline, "extended": row.Extended,
		"denial_note":        row.DenialNote,
		"completed_at":       row.CompletedAt,
		"appeal_received_at": row.AppealReceivedAt,
		// 税務証拠・取引記録は削除対象外であることを応答でも明示する。
		"tax_evidence_excluded":        true,
		"tax_evidence_retention_years": privacyops.TaxEvidenceRetentionYears,
	}
}

func (s *Server) createPrivacyRequest(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	var req struct {
		Kind   string `json:"kind"`
		Detail string `json:"detail"`
	}
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	switch privacyops.RightsKind(req.Kind) {
	case privacyops.RightsAccess, privacyops.RightsCorrection, privacyops.RightsDeletion:
	default:
		FieldError(w, map[string]string{"kind": "請求の種類を選んでください"})
		return
	}
	if len([]rune(req.Detail)) > 2000 {
		FieldError(w, map[string]string{"detail": "2000文字以内で入力してください"})
		return
	}
	row, err := s.q.CreatePrivacyRightsRequest(r.Context(), db.CreatePrivacyRightsRequestParams{
		ID: uuid.New(), UserID: p.ID, Kind: req.Kind, Detail: strings.TrimSpace(req.Detail),
	})
	if err != nil {
		MapDBError(w, err)
		return
	}
	s.notifyPrivacyReceipt(r.Context(), row)
	JSON(w, http.StatusCreated, privacyRequestJSON(row))
}

func (s *Server) listMyPrivacyRequests(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	rows, err := s.q.ListMyPrivacyRightsRequests(r.Context(), p.ID)
	if err != nil {
		MapDBError(w, err)
		return
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		out = append(out, privacyRequestJSON(row))
	}
	JSON(w, http.StatusOK, map[string]any{"requests": out})
}

func (s *Server) appealPrivacyRequest(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	n, err := s.q.AppealPrivacyRightsRequest(r.Context(), db.AppealPrivacyRightsRequestParams{ID: id, UserID: p.ID})
	if err != nil {
		MapDBError(w, err)
		return
	}
	if n == 0 {
		Error(w, http.StatusConflict, "conflict", "この請求は異議申立ての対象ではありません")
		return
	}
	row, err := s.q.GetPrivacyRightsRequest(r.Context(), id)
	if err != nil {
		MapDBError(w, err)
		return
	}
	s.notifyPrivacyReceipt(r.Context(), row)
	JSON(w, http.StatusOK, privacyRequestJSON(row))
}

// promotionalEmailStatus は本人の販促メール配信停止状態を返す。
func (s *Server) promotionalEmailStatus(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	identity, _ := userIdentity(r.Context())
	if strings.TrimSpace(identity.Email) == "" {
		Error(w, http.StatusUnprocessableEntity, "validation_error", "メールアドレスを確認できませんでした")
		return
	}
	userID := p.ID
	hash := mail.RecipientHash(identity.Email)
	// アドレス単位だけでなく user_id 単位でも引く。アドレス変更で停止が外れない（M-13）。
	suppressed, err := s.q.IsPromotionalEmailSuppressedForUser(r.Context(), db.IsPromotionalEmailSuppressedForUserParams{
		RecipientHash: hash, UserID: &userID,
	})
	if err != nil {
		MapDBError(w, err)
		return
	}
	if suppressed {
		// 現在のアドレスにも停止を引き継ぐ。送信側のアドレス単位の確認でも止まるようにする。
		// 引き継ぎに失敗したら、停止中と表示する前にエラーにする（表示と実態を合わせる）。
		if err := s.q.SuppressPromotionalEmail(r.Context(), db.SuppressPromotionalEmailParams{
			RecipientHash: hash, UserID: &userID, RetainUntil: s.now().AddDate(6, 0, 0),
		}); err != nil {
			MapDBError(w, err)
			return
		}
	}
	JSON(w, http.StatusOK, map[string]any{"opted_out": suppressed})
}

// optOutPromotionalEmail は配信停止を即時に抑制リストへ反映する。
// 記録した瞬間から販促メールは送れない（取引メールは対象外）。
func (s *Server) optOutPromotionalEmail(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	identity, _ := userIdentity(r.Context())
	if strings.TrimSpace(identity.Email) == "" {
		Error(w, http.StatusUnprocessableEntity, "validation_error", "メールアドレスを確認できませんでした")
		return
	}
	now := s.now()
	// 停止リストは停止から6年保持（privacyops.SuppressionList）。
	until := now.AddDate(6, 0, 0)
	userID := p.ID
	if err := s.q.SuppressPromotionalEmail(r.Context(), db.SuppressPromotionalEmailParams{
		RecipientHash: mail.RecipientHash(identity.Email),
		UserID:        &userID,
		RetainUntil:   until,
	}); err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{"opted_out": true})
}

// sendPromotionalEmail は販促メール送信の配線口。停止リストを
// DB で確認し、停止中は送らない。実送信先の販促企画自体は範囲外で、
// ここは抑制とフッターの基盤まで。
// userID が分かっている送信では、アドレス単位に加えて user_id 単位でも
// 停止を確認する（アドレス変更後の引き継ぎ前でも止める、M-13）。
func (s *Server) sendPromotionalEmail(ctx context.Context, userID *uuid.UUID, m mail.Message, unsubscribeURL, idempotencyKey string) error {
	return s.mail.SendPromotional(ctx, m, unsubscribeURL, func(ctx context.Context, hash string) (bool, error) {
		return s.q.IsPromotionalEmailSuppressedForUser(ctx, db.IsPromotionalEmailSuppressedForUserParams{
			RecipientHash: hash, UserID: userID,
		})
	}, idempotencyKey)
}

func (s *Server) adminListPrivacyRequests(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	rows, err := s.q.ListAdminPrivacyRightsRequests(r.Context())
	if err != nil {
		MapDBError(w, err)
		return
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		item := privacyRequestJSON(row)
		item["user_id"] = row.UserID
		out = append(out, item)
	}
	JSON(w, http.StatusOK, map[string]any{"requests": out})
}

func (s *Server) adminProcessingPrivacyRequest(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	n, err := s.q.ProcessingPrivacyRightsRequest(r.Context(), id)
	if err != nil {
		MapDBError(w, err)
		return
	}
	if n == 0 {
		Error(w, http.StatusConflict, "conflict", "この請求は対応中にできません")
		return
	}
	row, err := s.q.GetPrivacyRightsRequest(r.Context(), id)
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, privacyRequestJSON(row))
}

func (s *Server) adminExtendPrivacyRequest(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	n, err := s.q.ExtendPrivacyRightsRequest(r.Context(), db.ExtendPrivacyRightsRequestParams{ID: id, Now: s.now()})
	if err != nil {
		MapDBError(w, err)
		return
	}
	if n == 0 {
		Error(w, http.StatusConflict, "conflict", "この請求は延長できません")
		return
	}
	row, err := s.q.GetPrivacyRightsRequest(r.Context(), id)
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, privacyRequestJSON(row))
}

func (s *Server) adminRecordPropagation(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	var req struct {
		Target          string `json:"target"`
		VendorName      string `json:"vendor_name"`
		Method          string `json:"method"`
		LegalHoldReason string `json:"legal_hold_reason"`
		LegalHoldUntil  string `json:"legal_hold_until"`
	}
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	switch privacyops.PropagationTarget(req.Target) {
	case privacyops.TargetCoach, privacyops.TargetVendors, privacyops.TargetBackup:
	default:
		FieldError(w, map[string]string{"target": "伝播先を選んでください"})
		return
	}
	if strings.TrimSpace(req.Method) == "" {
		FieldError(w, map[string]string{"method": "確認方法を入力してください"})
		return
	}
	if req.Target == string(privacyops.TargetVendors) && strings.TrimSpace(req.VendorName) == "" {
		FieldError(w, map[string]string{"vendor_name": "委託先名を入力してください"})
		return
	}
	if _, err := s.q.GetPrivacyRightsRequest(r.Context(), id); errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusNotFound, "not_found", "請求が見つかりませんでした")
		return
	} else if err != nil {
		MapDBError(w, err)
		return
	}
	params := db.CreatePrivacyPropagationRecordParams{
		RequestID: id, Target: req.Target,
		VendorName: strings.TrimSpace(req.VendorName),
		Executor:   admin.ID.String(), Method: strings.TrimSpace(req.Method),
		LegalHoldReason: strings.TrimSpace(req.LegalHoldReason),
	}
	if params.LegalHoldReason != "" {
		until, err := time.Parse("2006-01-02", req.LegalHoldUntil)
		if err != nil {
			FieldError(w, map[string]string{"legal_hold_until": "保持期限を入力してください"})
			return
		}
		params.LegalHoldUntil = &until
	} else {
		now := s.now()
		params.CompletedAt = &now
	}
	row, err := s.q.CreatePrivacyPropagationRecord(r.Context(), params)
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusCreated, row)
}

func (s *Server) adminCompletePrivacyRequest(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	row, err := s.q.GetPrivacyRightsRequest(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusNotFound, "not_found", "請求が見つかりませんでした")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	records, err := s.q.ListPrivacyPropagationRecords(r.Context(), id)
	if err != nil {
		MapDBError(w, err)
		return
	}
	request := privacyops.RightsRequest{
		ID: row.ID.String(), Kind: privacyops.RightsKind(row.Kind),
		ReceivedAt: row.ReceivedAt, Extended: row.Extended,
	}
	for _, rec := range records {
		propagation := privacyops.PropagationRecord{
			Target:   privacyops.PropagationTarget(rec.Target),
			Executor: rec.Executor, Method: rec.Method,
			LegalHoldReason: rec.LegalHoldReason,
		}
		if rec.CompletedAt != nil {
			propagation.CompletedAt = *rec.CompletedAt
		}
		if rec.LegalHoldUntil != nil {
			propagation.LegalHoldUntil = *rec.LegalHoldUntil
		}
		request.Propagation = append(request.Propagation, propagation)
	}
	// 伝播が全て記録された場合だけ完了できる。削除請求でも
	// 税務証拠・取引記録は対象外で、ここでは一切消さない。
	if err := request.Complete(s.now()); err != nil {
		Error(w, http.StatusConflict, "conflict", "この請求は完了できません")
		return
	}
	n, err := s.q.CompletePrivacyRightsRequest(r.Context(), id)
	if err != nil {
		MapDBError(w, err)
		return
	}
	if n == 0 {
		Error(w, http.StatusConflict, "conflict", "この請求は完了できません")
		return
	}
	done, err := s.q.GetPrivacyRightsRequest(r.Context(), id)
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, privacyRequestJSON(done))
}

func (s *Server) adminDenyPrivacyRequest(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	var req struct {
		Note string `json:"note"`
	}
	if err := DecodeJSON(r, &req); err != nil || strings.TrimSpace(req.Note) == "" {
		FieldError(w, map[string]string{"note": "拒否理由を入力してください"})
		return
	}
	n, err := s.q.DenyPrivacyRightsRequest(r.Context(), db.DenyPrivacyRightsRequestParams{
		ID: id, DenialNote: strings.TrimSpace(req.Note),
	})
	if err != nil {
		MapDBError(w, err)
		return
	}
	if n == 0 {
		Error(w, http.StatusConflict, "conflict", "この請求は拒否できません")
		return
	}
	row, err := s.q.GetPrivacyRightsRequest(r.Context(), id)
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, privacyRequestJSON(row))
}
