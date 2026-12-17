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
// 同意しない・撤回した場合は翻訳を行わず原文のみ表示し、申込み・購入・
// 回答受領は妨げない（同意をサービス条件にしない）。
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
