package httpx

import (
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/push"
	"github.com/jackc/pgx/v5"
)

// 返却後の無料の確認質問へのコーチの補足（本体 #1181、#1883 で新規質問は廃止）。
// 新規の確認質問は受け付けない。廃止前に質問済みの既存分（clarifying）に限り、
// 購入時条件を守るため期限までコーチの補足（1000字まで）を1回だけ受け付ける。
// 料金はかからず、決済・クーポン・報酬には触らない。有料の「追加質問」（販売終了）とは別物。
// 理由の選択肢（term／drill／fix／other）は過去データの表示にだけ残る。
// 継続プランの相談の確認質問（coaching_consultation.go）とは別の経路。

const reviewClarificationMaxRunes = 1000

type clarificationReq struct {
	Clarification string `json:"clarification"`
}

// submitClarification は、担当コーチが確認質問への補足を1回だけ返す。
func (s *Server) submitClarification(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireApprovedReviewCoach(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	var req clarificationReq
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	text := strings.TrimSpace(req.Clarification)
	switch n := utf8.RuneCountInString(text); {
	case n == 0:
		FieldError(w, map[string]string{"clarification": "補足を入力してください"})
		return
	case n > reviewClarificationMaxRunes:
		FieldError(w, map[string]string{"clarification": "補足は1000文字以内で入力してください"})
		return
	case looksLikeContact(text):
		FieldError(w, map[string]string{"clarification": "URL・メールアドレス・電話番号・SNS の ID など、連絡先らしきものは書けません"})
		return
	}
	tx, err := s.pool.Begin(r.Context())
	if err != nil {
		MapDBError(w, err)
		return
	}
	defer tx.Rollback(r.Context())
	q := s.q.WithTx(tx)
	// 担当コーチの clarifying の依頼だけ（MarkReviewClarified）。補足は1回だけ（SaveReviewClarification）。
	rr, err := q.MarkReviewClarified(r.Context(), db.MarkReviewClarifiedParams{ID: id, CoachID: p.ID})
	if err == nil {
		_, err = q.SaveReviewClarification(r.Context(), db.SaveReviewClarificationParams{Clarification: text, RequestID: id})
	}
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusConflict, "conflict", "この依頼には補足を返せません")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	// 健康情報の検知は記録と運営への通知だけ。補足は書き換えない。
	detection, err := recordHealthDetection(r.Context(), q, rr.ID, healthDetectionAnswer, healthDetectionClarification,
		detectHealthFields(map[string]*string{"clarification": &text}), time.Now())
	if err != nil {
		MapDBError(w, err)
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		MapDBError(w, err)
		return
	}
	s.notifyHealthDetection(r.Context(), detection)
	s.notifyReview(r.Context(), rr.RequesterID, rr.ID, "review_clarified", push.Message{
		Title: "添削の補足が届きました",
		Body:  "確認質問へのコーチの補足を見てみましょう",
		URL:   "/coaching/requests/" + rr.ID.String(),
		Tag:   "review-" + rr.ID.String(),
	})
	// 海外コーチの補足は和訳する（失敗しても送信は成功のまま）。
	s.translateReviewAfterWrite(r.Context(), rr)
	out := s.coachRequestJSON(rr, coachSeesVideo(rr))
	s.attachCoachUSDRewardAfterWrite(r.Context(), out)
	out["pb"], out["goal_time"], out["wind_speed"], out["body_condition"] = rr.Pb, rr.GoalTime, rr.WindSpeed, rr.BodyCondition
	out["focus_note"] = rr.FocusNote
	if err := s.withResponse(r.Context(), out, rr.ID); err != nil {
		MapDBError(w, err)
		return
	}
	if err := s.withPremium(r.Context(), s.q, out, rr, coachSeesVideo(rr)); err != nil {
		MapDBError(w, err)
		return
	}
	// 訳は、回答と premium_groups を足した最後に付ける（本体 #916・#1565）。
	if err := s.filterReviewPlayback(r.Context(), out, rr.ID, "coach"); err != nil {
		MapDBError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	s.withReviewTranslations(r.Context(), out, rr)
	delete(out, "rating")
	JSON(w, http.StatusOK, out)
}
