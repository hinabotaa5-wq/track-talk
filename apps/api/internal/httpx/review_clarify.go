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

// 返却後の無料の確認質問と、コーチの補足（本体 #1181、運営者決定 2026-12-04。2026-11-13 の廃止決定を置き換える）。
// 選手は返却から7日以内に1回だけ、自由記述（500字まで）で質問でき、コーチは補足（1000字まで）を1回だけ返す。
// 料金はかからず、決済・チケット・クーポン・報酬には触らない。有料の「追加質問」（販売終了）とは別物。
// 理由の選択肢（term／drill／fix／other）は廃止前のデータの表示にだけ残し、新しい質問では送らない（NULL）。
// スタンダード・プレミアムとも同じ。継続プランの相談の確認質問（coaching_consultation.go）とは別の経路。

const (
	reviewClarifyMaxRunes       = 500
	reviewClarificationMaxRunes = 1000
	reviewClarifyWindow         = 7 * 24 * time.Hour
)

// reviewClarifyAvailable は、選手の依頼詳細に確認質問のフォームを出してよいか。
// 返却済み（clarifying は使用済み）・返却から7日以内・返答が隠されていない・未使用・メッセージ機能が開いているときだけ true。
// 最終的な判定は送信時の MarkReviewClarifying／RequestReviewClarification の条件が担う。
func (s *Server) reviewClarifyAvailable(rr db.ReviewRequest, out map[string]any) bool {
	if !s.cfg.CoachingMessaging || rr.Status != "returned" || rr.ReturnedAt == nil || time.Since(*rr.ReturnedAt) >= reviewClarifyWindow {
		return false
	}
	resp, _ := out["response"].(map[string]any)
	if resp == nil || resp["hidden"] == true {
		return false
	}
	requested, _ := resp["clarify_requested_at"].(*time.Time)
	return requested == nil
}

type clarifyReq struct {
	Body string `json:"body"`
}

// clarifyReview は、選手が返却された添削に確認質問を1回だけ送る。
func (s *Server) clarifyReview(w http.ResponseWriter, r *http.Request) {
	rr, ok := s.requesterReview(w, r)
	if !ok {
		return
	}
	var req clarifyReq
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	body := strings.TrimSpace(req.Body)
	healthOutcome := scanHealthTextField("body", &body)
	switch n := utf8.RuneCountInString(body); {
	case n == 0:
		FieldError(w, map[string]string{"body": "質問を入力してください"})
		return
	case n > reviewClarifyMaxRunes:
		FieldError(w, map[string]string{"body": "質問は500文字以内で入力してください"})
		return
	case looksLikeContact(body):
		FieldError(w, map[string]string{"body": "URL・メールアドレス・電話番号・SNS の ID など、連絡先らしきものは書けません"})
		return
	}
	tx, err := s.pool.Begin(r.Context())
	if err != nil {
		MapDBError(w, err)
		return
	}
	defer tx.Rollback(r.Context())
	q := s.q.WithTx(tx)
	// 返却済み・7日以内（MarkReviewClarifying）と、未使用・隠されていない返答（RequestReviewClarification）の両方を満たすときだけ通す。
	updated, err := q.MarkReviewClarifying(r.Context(), db.MarkReviewClarifyingParams{ID: rr.ID, RequesterID: rr.RequesterID})
	if err == nil {
		_, err = q.RequestReviewClarification(r.Context(), db.RequestReviewClarificationParams{Body: &body, RequestID: rr.ID})
	}
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusConflict, "conflict", "この添削にはもう確認質問を送れません")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	// 確認質問は元の申込の同意の範囲内。新たな同意は求めず、最終提供だけ進める（本体 #1557）。
	if updated.CoachID != nil {
		if err := q.TouchForeignProvision(r.Context(), db.TouchForeignProvisionParams{
			RefType: "review", RefID: rr.ID, CoachID: *updated.CoachID, DataItems: []string{"clarify_text"},
		}); err != nil {
			MapDBError(w, err)
			return
		}
	}
	if healthOutcome.detected() {
		if _, err := quarantineHealthText(r.Context(), q, "clarification", rr.ID.String(), rr.ID.String(), rr.RequesterID, healthOutcome, time.Now()); err != nil {
			MapDBError(w, err)
			return
		}
	}
	if err := tx.Commit(r.Context()); err != nil {
		MapDBError(w, err)
		return
	}
	if healthOutcome.detected() {
		s.notifyAdminsHealthReview(r.Context(), healthOutcome.Level)
	}
	if updated.CoachID != nil && !healthOutcome.detected() {
		s.notifyReview(r.Context(), *updated.CoachID, rr.ID, "review_clarify", push.Message{
			Title: "添削の補足を頼まれました",
			Body:  "選手の確認質問に、補足を1回返してください",
			URL:   "/coach/requests/" + rr.ID.String(),
			Tag:   "review-" + rr.ID.String(),
		})
	}
	// 海外コーチの依頼では質問を英訳する（失敗しても送信は成功のまま）。
	// 審査中は翻訳へ渡さない。
	if !healthOutcome.detected() {
		s.translateReviewAfterWrite(r.Context(), updated)
	}
	s.writeRequesterReview(w, r, updated)
}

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
	if err := tx.Commit(r.Context()); err != nil {
		MapDBError(w, err)
		return
	}
	s.notifyReview(r.Context(), rr.RequesterID, rr.ID, "review_clarified", push.Message{
		Title: "添削の補足が届きました",
		Body:  "確認質問へのコーチの補足を見てみましょう",
		URL:   "/coaching/requests/" + rr.ID.String(),
		Tag:   "review-" + rr.ID.String(),
	})
	// 海外コーチの補足は和訳する（失敗しても送信は成功のまま）。
	s.translateReviewAfterWrite(r.Context(), rr)
	out := s.coachRequestJSON(rr, coachSeesVideo(rr))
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
