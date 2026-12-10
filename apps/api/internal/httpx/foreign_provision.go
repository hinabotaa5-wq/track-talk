package httpx

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/jackc/pgx/v5"
)

// 海外コーチへの選手データ提供の特定同意と、個人情報保護法29条の記録（本体 #1557）。
//
// 対象は日本国外のコーチ全員（country_code <> 'JP'）。英国は同等水準国で法的義務はないが、
// 運用統一のため同じ特定同意と記録を残す。国内コーチは委託であり第三者提供に当たらないため、
// 特定同意も記録も作らない。Anthropic 等の委託先への送信にも記録は作らない（翻訳経由である
// ことは特定同意文と項目列挙に明記する）。
//
// 住所必須の身元登録ガード（受付中化・指名候補・割当）は、住所の粒度の法務確認が済むまで
// フラグ ForeignCoachIdentityGateRequired（既定 OFF）の後ろに置く。確認結果で外せる形にする。

// 特定同意文の版。文面の正本は Web（components/foreign-coach-consent.tsx）に置き、
// API は版とチェック有無だけを検証する（未成年購入宣言と同じ分担）。
// 文面を変えたら版を上げ、Web 側の定数も合わせる。
const foreignCoachConsentVersion = "foreign-coach-2026-12"

// consent_label に写すチェック文言。Web 側の表示文言と一致させる。
const foreignCoachConsentLabel = "上記の内容を確認し、このコーチへ私のデータを渡すことに同意します"

// foreignCoachConsentReq は申込リクエストに埋め込む特定同意の欄。
type foreignCoachConsentReq struct {
	ForeignCoachConsent        bool   `json:"foreign_coach_consent"`
	ForeignCoachConsentVersion string `json:"foreign_coach_consent_version"`
}

// isForeignCoach は特定同意と記録の対象か（日本国外のコーチ全員）。
func isForeignCoach(countryCode string) bool {
	return countryCode != "" && countryCode != "JP"
}

// foreignCoachCountrySupported は受付可能な海外コーチの国か。当面 US と GB のみで、
// それ以外の国は28条の情報提供文を用意するまで fail closed にする。
func foreignCoachCountrySupported(countryCode string) bool {
	return countryCode == "JP" || countryCode == "US" || countryCode == "GB"
}

// 提供データ項目の列挙（項目コードの固定集合）。コーチ画面の実表示に合わせる。
// スタンダード／プレミアム／追加相談ではニックネームは渡らないので項目に入れない。
var (
	foreignProvisionStandardItems = []string{
		"video", "event", "question_or_focus", "pb", "goal_time", "wind_speed",
		"body_condition", "focus_note", "subject_description", "translation_via_anthropic",
	}
	// プレミアムは申込全体の PB・目標タイムもコーチ画面に出るため項目に含める。
	foreignProvisionPremiumItems = []string{
		"video", "event", "pb", "goal_time", "group_theme_and_focus", "race_time", "wind_speed",
		"body_condition", "practice_purpose", "subject_description", "translation_via_anthropic",
	}
	foreignProvisionContractItems = []string{
		"nickname", "event", "goal", "current_record", "application_message", "minor_flag",
		"chat_messages", "video", "service_details", "translation_via_anthropic",
	}
	foreignProvisionConsultationItems = []string{
		"question", "video", "clarify_text", "translation_via_anthropic",
	}
)

// validateForeignCoachConsent は、海外コーチ指名の申込で特定同意が必須であることを確かめる。
// 国内コーチ・指名なしでは求めない。欠落・版不一致はフィールドエラーにする。
func validateForeignCoachConsent(fields map[string]string, countryCode string, req foreignCoachConsentReq) {
	if !isForeignCoach(countryCode) {
		return
	}
	if !req.ForeignCoachConsent || req.ForeignCoachConsentVersion != foreignCoachConsentVersion {
		fields["foreign_coach_consent"] = "海外のコーチへデータを渡すことへの同意が必要です。説明を確認して、チェックを入れてください"
	}
}

// recordForeignProvisionConsent は同意行を申込作成と同一トランザクションで作る。
// 国内コーチでは何もしない。provided_at は NULL（提供開始は別に記録する）。
func recordForeignProvisionConsent(ctx context.Context, q *db.Queries, userID, consentedBy, coachID uuid.UUID, coachDisplayName, countryCode, refType string, refID uuid.UUID, dataItems []string) error {
	if !isForeignCoach(countryCode) {
		return nil
	}
	return q.InsertForeignProvisionRecord(ctx, db.InsertForeignProvisionRecordParams{
		ID: uuid.New(), UserID: userID, CoachID: coachID,
		CoachDisplayName: coachDisplayName, CoachCountryCode: countryCode,
		RefType: refType, RefID: refID,
		ConsentVersion: foreignCoachConsentVersion, ConsentLabel: foreignCoachConsentLabel,
		DataItems: dataItems, ConsentedBy: consentedBy,
	})
}

// coachDisplayNameFor は同意時点の写しに使うコーチ表示名（指名候補と同じ決め方）。
func coachDisplayNameFor(ctx context.Context, q *db.Queries, coachID uuid.UUID) (string, string, error) {
	cp, err := q.GetCoachProfile(ctx, coachID)
	if err != nil {
		return "", "", err
	}
	name := cp.Name
	if name == "" {
		p, err := q.GetProfileByID(ctx, coachID)
		if err != nil {
			return "", "", err
		}
		if p.Nickname != nil {
			name = *p.Nickname
		}
	}
	if name == "" {
		name = "コーチ"
	}
	return name, cp.CountryCode, nil
}

// foreignCoachIdentityRegistered は身元保管庫に本名・住所が登録済みか。
// 保管庫が応答しないときは error を返し、呼び出し側で海外コーチについてのみ fail closed にする。
func (s *Server) foreignCoachIdentityRegistered(ctx context.Context, coachID uuid.UUID) (bool, error) {
	return s.identity.get(ctx, "/internal/registration/"+url.PathEscape(coachID.String()), nil)
}

// foreignCoachGateAllows は、海外コーチを受付・指名・割当の対象にしてよいか。
// 対象外の国は常に対象外。住所必須の身元登録ガードは法務確認待ちのためフラグが
// 立っているときだけ効かせる（既定 OFF。確認結果で外せる形）。
func (s *Server) foreignCoachGateAllows(ctx context.Context, coachID uuid.UUID, countryCode string) bool {
	if !isForeignCoach(countryCode) {
		return true
	}
	if !foreignCoachCountrySupported(countryCode) {
		return false
	}
	if !s.cfg.ForeignCoachIdentityGateRequired {
		return true
	}
	registered, err := s.foreignCoachIdentityRegistered(ctx, coachID)
	return err == nil && registered
}

// listForeignProvisionRecords は管理者専用の記録確認 API。
// 返すのは記録表の項目のみで、コーチの本名・住所は返さない（氏名・住所の確認は
// 既存の身元保管庫の管理者経路とアクセスログを通す）。
func (s *Server) listForeignProvisionRecords(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	var userID, coachID *uuid.UUID
	for _, param := range []struct {
		name string
		dst  **uuid.UUID
	}{{"user_id", &userID}, {"coach_id", &coachID}} {
		raw := r.URL.Query().Get(param.name)
		if raw == "" {
			continue
		}
		id, err := uuid.Parse(raw)
		if err != nil {
			FieldError(w, map[string]string{param.name: "IDの形式が正しくありません"})
			return
		}
		*param.dst = &id
	}
	if userID == nil && coachID == nil {
		FieldError(w, map[string]string{"user_id": "user_id か coach_id のどちらかで絞り込んでください"})
		return
	}
	rows, err := s.q.ListForeignProvisionRecords(r.Context(), db.ListForeignProvisionRecordsParams{
		UserID: userID, CoachID: coachID,
	})
	if err != nil {
		MapDBError(w, err)
		return
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		out = append(out, map[string]any{
			"id": row.ID, "user_id": row.UserID, "coach_id": row.CoachID,
			"recipient_kind":     row.RecipientKind,
			"coach_display_name": row.CoachDisplayName, "coach_country_code": row.CoachCountryCode,
			"ref_type": row.RefType, "ref_id": row.RefID,
			"consent_version": row.ConsentVersion, "consent_label": row.ConsentLabel,
			"data_items": nonNilStrings(row.DataItems), "consented_by": row.ConsentedBy,
			"consented_at": row.ConsentedAt, "provided_at": row.ProvidedAt,
			"last_provided_at": row.LastProvidedAt, "account_deleted_at": row.AccountDeletedAt,
		})
	}
	JSON(w, http.StatusOK, map[string]any{"records": out})
}

// hasForeignProvisionConsent は割当ガード用。記録表が無い環境（migration 前）では
// エラーをそのまま返し、割り当てない（fail closed）。
func hasForeignProvisionConsent(ctx context.Context, q *db.Queries, refType string, refID, coachID uuid.UUID) (bool, error) {
	ok, err := q.HasForeignProvisionConsent(ctx, db.HasForeignProvisionConsentParams{
		RefType: refType, RefID: refID, CoachID: coachID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return ok, err
}

// recordConsultationForeignConsent は、追加相談の下書き保存時に特定同意が送られていれば
// 同意行を作る。同意が無い・国内コーチの場合は何もしない（送信時に改めて求める）。
func (s *Server) recordConsultationForeignConsent(ctx context.Context, q *db.Queries, c db.CoachingConsultation, req foreignCoachConsentReq) error {
	if c.CoachID == nil || c.RequesterID == nil {
		return nil
	}
	name, country, err := coachDisplayNameFor(ctx, q, *c.CoachID)
	if err != nil {
		return err
	}
	if !isForeignCoach(country) || !req.ForeignCoachConsent || req.ForeignCoachConsentVersion != foreignCoachConsentVersion {
		return nil
	}
	return recordForeignProvisionConsent(ctx, q, *c.RequesterID, *c.RequesterID, *c.CoachID, name, country, "consultation", c.ID, foreignProvisionConsultationItems)
}

// requireConsultationForeignConsent は、追加相談の送信時に海外コーチへの特定同意の記録が
// あることを保証する。無ければ送信時の同意で作り、それも無ければ送らせない。
// 対象外の国のコーチへは送らせない（fail closed）。
func (s *Server) requireConsultationForeignConsent(ctx context.Context, q *db.Queries, c db.CoachingConsultation, req foreignCoachConsentReq) error {
	if c.CoachID == nil || c.RequesterID == nil {
		return nil
	}
	name, country, err := coachDisplayNameFor(ctx, q, *c.CoachID)
	if err != nil {
		return err
	}
	if !isForeignCoach(country) {
		return nil
	}
	if !foreignCoachCountrySupported(country) {
		return &ticketRuleError{"coach_country_unsupported", "このコーチへの追加相談は現在受け付けていません"}
	}
	consented, err := hasForeignProvisionConsent(ctx, q, "consultation", c.ID, *c.CoachID)
	if err != nil {
		return err
	}
	if consented {
		return nil
	}
	if !req.ForeignCoachConsent || req.ForeignCoachConsentVersion != foreignCoachConsentVersion {
		return &ticketRuleError{"foreign_coach_consent_required", "海外のコーチへデータを渡すことへの同意が必要です。説明を確認して、チェックを入れてください"}
	}
	return recordForeignProvisionConsent(ctx, q, *c.RequesterID, *c.RequesterID, *c.CoachID, name, country, "consultation", c.ID, foreignProvisionConsultationItems)
}
