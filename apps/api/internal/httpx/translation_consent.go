package httpx

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/jackc/pgx/v5"
)

// 翻訳同意（#1955）。言語が異なる相手とのやり取りを外部翻訳（Anthropic）へ
// 送ることへの同意を、規約・プライバシー同意とは分けて取る。
// 2026-12-18 運営者決定で形を変えた：言語が異なるコーチ（選手側と表示言語が
// 違うコーチ）への新規申込みでは同意を必須にし、同じ言語のコーチでは聞かない
// （チェックを表示しない）。撤回は設定画面からいつでもでき、撤回後は新しい
// 翻訳を行わず原文のみ表示する（既存の依頼の回答受領は妨げない）。
// 記録は consent_logs の kind=translation に、consented / declined /
// withdrawn の最新行で状態を表す（日時・同意文版つき）。
// 同意文の版は開示レーン（#1954）の文面確定に合わせて差し替える。

const (
	translationConsentKind    = "translation"
	translationConsentVersion = "translation-2026-12-17"
)

type translationConsentReq struct {
	Consented bool   `json:"consented"`
	Language  string `json:"language"`
}

// translationConsentGranted は、最新の翻訳同意記録が consented かを返す。
// 記録が無い・declined・withdrawn はいずれも同意なし（原文のみ）。
func (s *Server) translationConsentGranted(ctx context.Context, userID uuid.UUID) (bool, error) {
	latest, err := s.q.LatestConsentLog(ctx, db.LatestConsentLogParams{
		UserID: userID, Kind: translationConsentKind,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return latest.JudgmentResult != nil && *latest.JudgmentResult == "consented", nil
}

// requesterTranslationConsented は pairKey（requester:coach）の選手側の
// 翻訳同意を見る。pairKey が読めない場合は同意なしとして翻訳しない。
func (s *Server) requesterTranslationConsented(ctx context.Context, pairKey string) bool {
	requester, _, ok := strings.Cut(pairKey, ":")
	if !ok {
		return false
	}
	id, err := uuid.Parse(requester)
	if err != nil {
		return false
	}
	granted, err := s.translationConsentGranted(ctx, id)
	return err == nil && granted
}

// translationConsentMissingMessage は、言語が異なるコーチへの申込みで同意が無いときの欄エラー。
const translationConsentMissingMessage = "言語が異なるコーチへのお申し込みには、翻訳への同意が必要です。説明を確認して、チェックを入れてください"

// translationConsentRequired は、この選手側とコーチの組で翻訳同意が申込みに必要か
// （両者の表示言語が異なるか）を返す。コーチの言語が読めない場合は必要としない
// （翻訳の対象外になるため）。
func (s *Server) translationConsentRequired(ctx context.Context, requesterID, coachID uuid.UUID) bool {
	return s.translationPairFor(ctx, &coachID, &requesterID).target()
}

// validateTranslationConsent は、言語が異なるコーチへの申込みで翻訳同意が記録されて
// いなければ fields に欄エラーを入れる。同意はチェックの操作時に記録済みのものを見る。
func (s *Server) validateTranslationConsent(ctx context.Context, fields map[string]string, requesterID, coachID uuid.UUID) error {
	if !s.translationConsentRequired(ctx, requesterID, coachID) {
		return nil
	}
	granted, err := s.translationConsentGranted(ctx, requesterID)
	if err != nil {
		return err
	}
	if !granted {
		fields["translation_consent"] = translationConsentMissingMessage
	}
	return nil
}

func (s *Server) getMyTranslationConsent(w http.ResponseWriter, r *http.Request) {
	profile, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	s.writeTranslationConsent(w, r, profile.ID)
}

func (s *Server) myTranslationConsent(w http.ResponseWriter, r *http.Request) {
	profile, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	var req translationConsentReq
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	if req.Language != "ja" && req.Language != "en" {
		req.Language = "ja"
	}
	granted, err := s.translationConsentGranted(r.Context(), profile.ID)
	if err != nil {
		MapDBError(w, err)
		return
	}
	result := "declined"
	if req.Consented {
		result = "consented"
	} else if granted {
		// 同意済みからの取消は撤回として記録する（即時に効く）。
		result = "withdrawn"
	}
	if err := s.q.RecordConsentLog(r.Context(), db.RecordConsentLogParams{
		UserID: profile.ID, Kind: translationConsentKind,
		Version: translationConsentVersion, Language: &req.Language,
		JudgmentResult: &result,
	}); err != nil {
		MapDBError(w, err)
		return
	}
	s.writeTranslationConsent(w, r, profile.ID)
}

func (s *Server) writeTranslationConsent(w http.ResponseWriter, r *http.Request, userID uuid.UUID) {
	latest, err := s.q.LatestConsentLog(r.Context(), db.LatestConsentLogParams{
		UserID: userID, Kind: translationConsentKind,
	})
	out := map[string]any{
		"consented": false,
		"version":   translationConsentVersion,
		"state":     "none",
	}
	// coach_id を付けて読むと、そのコーチへの申込みで同意が必要か（required）も返す。
	// 読めない ID は必要なし（false）として返し、申込み時のサーバー判定に任せる。
	if raw := r.URL.Query().Get("coach_id"); raw != "" {
		required := false
		if coachID, err := uuid.Parse(raw); err == nil {
			required = s.translationConsentRequired(r.Context(), userID, coachID)
		}
		out["required"] = required
	}
	if err == nil {
		state := "none"
		if latest.JudgmentResult != nil {
			state = *latest.JudgmentResult
		}
		out["consented"] = state == "consented"
		out["state"] = state
		out["version"] = latest.Version
		out["recorded_at"] = latest.ConsentedAt
	} else if !errors.Is(err, pgx.ErrNoRows) {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, out)
}
