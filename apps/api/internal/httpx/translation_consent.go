package httpx

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
)

// 翻訳同意（#1955 → 本体 #2023 で申込単位に変更）。言語が異なる相手とのやり取りを
// 外部翻訳（OpenAI。2026-12-23 に Anthropic から変更）へ送ることへの同意を、規約・プライバシー同意とは分けて取る。
//
// 2026-12-18 運営者決定（#2023）：翻訳同意は海外コーチへのデータ提供同意と同格の必須項目。
// - 言語が異なるコーチへの申込みでは、申込みごとに黄色枠のチェックを必須にし、申込作成と
//   同一トランザクションで申込単位の記録を残す。同じ言語のコーチでは聞かず、記録も作らない。
// - 撤回機能は無い（設定画面の同意・撤回と GET/POST /v1/me/translation-consent は撤去）。
//   その申込みのやり取りは途中で翻訳が止まらない。次の申込みでは改めてチェックする。
// - 翻訳の生成・表示は、その申込みの範囲に選手本人の記録があるかで判定する。全体同意の
//   最新行はもう見ない。
//
// 記録は consent_logs の kind=translation、judgment_result=consented に、
// declared_value = {"ref_type", "ref_id", "coach_id"} で残す。ref_type は海外コーチ提供記録と
// 同じ語彙（review / contract / consultation）。効く範囲：
// - review の記録：その review のやり取りと、その review を親とする consultation。
// - contract の記録：その contract のメッセージと、その contract を親とする consultation。
// - consultation の記録：その consultation。
// 移行（000291）で全体同意済みの利用者の既存申込みへ写した記録は migrated_from_global を持つ。
//
// 同意文の版とチェック文言は Web（lib/translation-consent.ts）と一致させる。文面を変えたら版を上げる。
// translation-2026-12-23: 文面の翻訳先を Anthropic から OpenAI に変更。既存の申込みの記録は版を見ずに
// 申込みの範囲で判定するため、旧版で同意した進行中の申込みも翻訳は続く（翻訳は委託で、委託先の変更は
// プライバシーポリシーの改定で知らせる）。

const (
	translationConsentKind    = "translation"
	translationConsentVersion = "translation-2026-12-23"

	translationRefReview       = "review"
	translationRefContract     = "contract"
	translationRefConsultation = "consultation"
)

// translationConsentReq は申込リクエストに埋め込む翻訳同意の欄（海外コーチ同意と同じ分担）。
type translationConsentReq struct {
	TranslationConsent        bool   `json:"translation_consent"`
	TranslationConsentVersion string `json:"translation_consent_version"`
}

func (r translationConsentReq) checked() bool {
	return r.TranslationConsent && r.TranslationConsentVersion == translationConsentVersion
}

// translationConsentRef は同意の効く範囲の1つ（ref_type と ref_id）。
type translationConsentRef struct {
	refType string
	refID   uuid.UUID
}

func (r translationConsentRef) key() string { return r.refType + ":" + r.refID.String() }

// reviewConsentRefs は review のやり取りに効く記録の範囲。
func reviewConsentRefs(id uuid.UUID) []translationConsentRef {
	return []translationConsentRef{{translationRefReview, id}}
}

// contractConsentRefs は contract のメッセージに効く記録の範囲。
func contractConsentRefs(id uuid.UUID) []translationConsentRef {
	return []translationConsentRef{{translationRefContract, id}}
}

// consultationConsentRefs は consultation に効く記録の範囲（自身と親の review / contract）。
func consultationConsentRefs(c db.CoachingConsultation) []translationConsentRef {
	refs := []translationConsentRef{{translationRefConsultation, c.ID}}
	if c.ReviewRequestID != nil {
		refs = append(refs, translationConsentRef{translationRefReview, *c.ReviewRequestID})
	}
	if c.ContractID != nil {
		refs = append(refs, translationConsentRef{translationRefContract, *c.ContractID})
	}
	return refs
}

// hasTranslationConsent は、選手本人の申込単位の記録が範囲のどれかにあるかを返す。
// 選手が分からない・範囲が空・問い合わせに失敗した場合は同意なし（fail closed）。
func hasTranslationConsent(ctx context.Context, q *db.Queries, requesterID *uuid.UUID, refs []translationConsentRef) bool {
	if requesterID == nil || len(refs) == 0 {
		return false
	}
	keys := make([]string, 0, len(refs))
	for _, r := range refs {
		keys = append(keys, r.key())
	}
	ok, err := q.HasTranslationConsentForRefs(ctx, db.HasTranslationConsentForRefsParams{UserID: *requesterID, Refs: keys})
	return err == nil && ok
}

// translationConsentMissingMessage は、言語が異なるコーチへの申込みで同意が無いときの欄エラー。
const translationConsentMissingMessage = "言語が異なるコーチへのお申し込みには、翻訳への同意が必要です。説明を確認して、チェックを入れてください"

// translationConsentRequired は、この選手側とコーチの組で翻訳同意が申込みに必要か
// （コーチの登録国言語と選手側のブラウザ言語が異なるか、本体 #2097）を返す。
// コーチの登録国が読めない場合は必要としない
// （翻訳の対象外になるため。現行の翻訳対象判定と一致させる）。
func (s *Server) translationConsentRequired(ctx context.Context, requesterID, coachID uuid.UUID) bool {
	return s.translationPairFor(ctx, &coachID, &requesterID).target()
}

// validateTranslationConsent は、言語が異なるコーチへの申込みでこの申込みのチェック＋版が
// 無ければ fields に欄エラーを入れる。全体同意や前回の記録はこの申込みのチェックの代わりにしない。
func (s *Server) validateTranslationConsent(ctx context.Context, fields map[string]string, requesterID, coachID uuid.UUID, req translationConsentReq) {
	if !s.translationConsentRequired(ctx, requesterID, coachID) {
		return
	}
	if !req.checked() {
		fields["translation_consent"] = translationConsentMissingMessage
	}
}

// recordTranslationConsent は申込単位の記録を申込作成と同一トランザクション（q）で作る。
// 同じ言語の組・チェックなしでは何もしない（検証は validateTranslationConsent が先に行う）。
func (s *Server) recordTranslationConsent(ctx context.Context, q *db.Queries, requesterID, coachID uuid.UUID, ref translationConsentRef, req translationConsentReq) error {
	if !req.checked() || !s.translationConsentRequired(ctx, requesterID, coachID) {
		return nil
	}
	return insertTranslationConsent(ctx, q, requesterID, s.athleteLocale(ctx, &requesterID), coachID, ref)
}

func insertTranslationConsent(ctx context.Context, q *db.Queries, requesterID uuid.UUID, language string, coachID uuid.UUID, ref translationConsentRef) error {
	if language != "en" {
		language = "ja"
	}
	value, err := json.Marshal(map[string]string{
		"ref_type": ref.refType, "ref_id": ref.refID.String(), "coach_id": coachID.String(),
	})
	if err != nil {
		return err
	}
	result := "consented"
	return q.RecordConsentLog(ctx, db.RecordConsentLogParams{
		UserID: requesterID, Kind: translationConsentKind, Version: translationConsentVersion,
		Language: &language, DeclaredValue: value, JudgmentResult: &result,
	})
}

// recordConsultationTranslationConsent は、追加相談の下書き保存時にチェック＋版が送られていれば
// その consultation の記録を作る（無ければ何もせず、送信時に改めて求める）。
func (s *Server) recordConsultationTranslationConsent(ctx context.Context, q *db.Queries, c db.CoachingConsultation, req translationConsentReq) error {
	if c.CoachID == nil || c.RequesterID == nil {
		return nil
	}
	if hasTranslationConsent(ctx, q, c.RequesterID, []translationConsentRef{{translationRefConsultation, c.ID}}) {
		return nil
	}
	return s.recordTranslationConsent(ctx, q, *c.RequesterID, *c.CoachID, translationConsentRef{translationRefConsultation, c.ID}, req)
}

// requireConsultationTranslationConsent は、追加相談の送信時に言語が異なるコーチならその consultation の
// 記録があることを保証する。無ければ送信時のチェック＋版で作り、それも無ければ送らせない。
// 親（review / contract）の記録では省略しない（申込みごとの必須項目）。
func (s *Server) requireConsultationTranslationConsent(ctx context.Context, q *db.Queries, c db.CoachingConsultation, req translationConsentReq) error {
	if c.CoachID == nil || c.RequesterID == nil {
		return nil
	}
	if !s.translationConsentRequired(ctx, *c.RequesterID, *c.CoachID) {
		return nil
	}
	ref := translationConsentRef{translationRefConsultation, c.ID}
	if hasTranslationConsent(ctx, q, c.RequesterID, []translationConsentRef{ref}) {
		return nil
	}
	if !req.checked() {
		return &ticketRuleError{"translation_consent_required", translationConsentMissingMessage}
	}
	return insertTranslationConsent(ctx, q, *c.RequesterID, s.athleteLocale(ctx, c.RequesterID), *c.CoachID, ref)
}

// ---- 進行中の申込みへの同意取得（移行で写されなかった申込み向け） ----

// 進行中の状態。完了済みの申込みには同意取得口を出さない。
var (
	translationPromptReviewStatuses       = map[string]bool{"awaiting_payment": true, "queued": true, "offered": true, "in_review": true, "needs_info": true, "clarifying": true}
	translationPromptConsultationStatuses = map[string]bool{"awaiting_payment": true, "offered": true, "in_review": true}
	translationPromptContractStatuses     = map[string]bool{"applied": true, "accepted": true, "active": true, "suspended": true}
)

// translationConsentPrompt は、詳細 payload の translation_consent_prompt を返す。
// 言語が異なり、進行中で、その範囲に記録が無く、閲覧者が選手本人のときだけ {ref_type, ref_id}、それ以外は nil。
func (s *Server) translationConsentPrompt(ctx context.Context, viewerID uuid.UUID, requesterID, coachID *uuid.UUID, status string, ref translationConsentRef, scope []translationConsentRef) map[string]any {
	if requesterID == nil || coachID == nil || viewerID != *requesterID {
		return nil
	}
	var active bool
	switch ref.refType {
	case translationRefReview:
		active = translationPromptReviewStatuses[status]
	case translationRefConsultation:
		active = translationPromptConsultationStatuses[status]
	case translationRefContract:
		active = translationPromptContractStatuses[status]
	}
	if !active || !s.translationConsentRequired(ctx, *requesterID, *coachID) {
		return nil
	}
	if hasTranslationConsent(ctx, s.q, requesterID, scope) {
		return nil
	}
	return map[string]any{"ref_type": ref.refType, "ref_id": ref.refID}
}

type applicationTranslationConsentReq struct {
	RefType string    `json:"ref_type"`
	RefID   uuid.UUID `json:"ref_id"`
	translationConsentReq
}

// postApplicationTranslationConsent は POST /v1/coaching/translation-consent。
// 選手本人が、進行中の申込み1件の翻訳に同意する。設定画面のトグルではない。
// 本人・言語が異なる・進行中・チェック＋版を検証して記録を作り、その申込みの翻訳生成を起動する。
// 既に範囲に記録があれば冪等に成功として扱い、二重に記録しない。
func (s *Server) postApplicationTranslationConsent(w http.ResponseWriter, r *http.Request) {
	profile, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	var req applicationTranslationConsentReq
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	if !req.checked() {
		FieldError(w, map[string]string{"translation_consent": translationConsentMissingMessage})
		return
	}
	ctx := r.Context()
	ref := translationConsentRef{req.RefType, req.RefID}
	var (
		requesterID, coachID *uuid.UUID
		status               string
		scope                []translationConsentRef
		after                func()
	)
	switch req.RefType {
	case translationRefReview:
		rr, err := s.q.GetReviewRequest(ctx, req.RefID)
		if err != nil {
			MapDBError(w, err)
			return
		}
		requesterID, coachID, status, scope = &rr.RequesterID, rr.CoachID, rr.Status, reviewConsentRefs(rr.ID)
		after = func() { s.translateReviewAfterWrite(ctx, rr) }
	case translationRefContract:
		ct, err := s.q.GetCoachingContract(ctx, req.RefID)
		if err != nil {
			MapDBError(w, err)
			return
		}
		requesterID, coachID, status, scope = &ct.RequesterID, &ct.CoachID, ct.Status, contractConsentRefs(ct.ID)
		after = func() { s.translateContractMessagesAfterConsent(ctx, ct) }
	case translationRefConsultation:
		c, err := s.q.GetConsultation(ctx, req.RefID)
		if err != nil {
			MapDBError(w, err)
			return
		}
		requesterID, coachID, status, scope = c.RequesterID, c.CoachID, c.Status, consultationConsentRefs(c)
		after = func() { s.translateConsultationAfterWrite(ctx, c) }
	default:
		FieldError(w, map[string]string{"ref_type": "申込みの種類が正しくありません"})
		return
	}
	// 他人の申込みは存在も含めて見せない。
	if requesterID == nil || *requesterID != profile.ID {
		Error(w, http.StatusNotFound, "not_found", "申込みが見つかりません")
		return
	}
	if hasTranslationConsent(ctx, s.q, requesterID, scope) {
		JSON(w, http.StatusOK, map[string]any{"recorded": true})
		return
	}
	if s.translationConsentPrompt(ctx, profile.ID, requesterID, coachID, status, ref, scope) == nil {
		Error(w, http.StatusConflict, "translation_consent_not_applicable", "この申込みには翻訳への同意は必要ありません")
		return
	}
	if err := insertTranslationConsent(ctx, s.q, profile.ID, s.athleteLocale(ctx, requesterID), *coachID, ref); err != nil {
		MapDBError(w, err)
		return
	}
	after()
	JSON(w, http.StatusOK, map[string]any{"recorded": true})
}
