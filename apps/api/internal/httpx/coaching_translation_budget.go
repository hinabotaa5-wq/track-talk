package httpx

import (
	"context"
	"time"
)

// 海外コーチとのやり取りの翻訳の API 呼び出し枠（本体 #916、用途別の優先順位は #1567）。
// coach_translation_budget.go と同方式（advisory lock + DB 予約）。
// 全体は 300回/日・30回/分。消費単位は外部API呼び出し1回で、失敗しても枠は返さない。
//
// 用途別の配分（初期値。運営がPRレビューで調整する）:
//   - 優先（添削回答・相談文）: 日次100・分次10の予約枠を確保し、全体枠まで使える。
//     他の用途は予約枠を侵食できない（日次は全体200まで、分次は全体20まで）。
//   - 追加質問: 日次100・分次10まで。
//   - やりとり欄: 日次150・分次15まで。1ペア（選手×コーチ）あたり日次60まで。
//   - backfill: 日次60・分次5まで（残り枠の一部だけを使い、通常生成の枠を食わない）。
const (
	coachingTranslationDailyLimit  = 300
	coachingTranslationMinuteLimit = 30

	translationPriorityDailyReserve  = 100
	translationPriorityMinuteReserve = 10

	translationConsultationDailyLimit  = 100
	translationConsultationMinuteLimit = 10
	translationChatDailyLimit          = 150
	translationChatMinuteLimit         = 15
	translationChatPairDailyLimit      = 60
	translationBackfillDailyLimit      = 60
	translationBackfillMinuteLimit     = 5
)

// translationPurpose は予算の用途。
type translationPurpose string

const (
	purposePriority     translationPurpose = "priority"     // 添削回答・相談文（予約枠あり）
	purposeConsultation translationPurpose = "consultation" // 追加質問
	purposeChat         translationPurpose = "chat"         // やりとり欄
	purposeBackfill     translationPurpose = "backfill"     // 管理者の backfill
)

// translationBudgetCounts は予約時点の消費数。
type translationBudgetCounts struct {
	totalDay, totalMinute     int64
	purposeDay, purposeMinute int64
	pairDay                   int64
}

// translationBudgetAllowed は、用途ごとの上限・予約枠の判定（境界値ちょうどは「使い切った」として不可）。
func translationBudgetAllowed(purpose translationPurpose, c translationBudgetCounts) bool {
	if c.totalDay >= coachingTranslationDailyLimit || c.totalMinute >= coachingTranslationMinuteLimit {
		return false
	}
	if purpose != purposePriority {
		// 予約枠は優先用途だけが使える。
		if c.totalDay >= coachingTranslationDailyLimit-translationPriorityDailyReserve ||
			c.totalMinute >= coachingTranslationMinuteLimit-translationPriorityMinuteReserve {
			return false
		}
	}
	switch purpose {
	case purposeConsultation:
		return c.purposeDay < translationConsultationDailyLimit && c.purposeMinute < translationConsultationMinuteLimit
	case purposeChat:
		return c.purposeDay < translationChatDailyLimit && c.purposeMinute < translationChatMinuteLimit &&
			c.pairDay < translationChatPairDailyLimit
	case purposeBackfill:
		return c.purposeDay < translationBackfillDailyLimit && c.purposeMinute < translationBackfillMinuteLimit
	default: // priority
		return true
	}
}

// reserveCoachingTranslationAttempt は用途・ペアの枠を確かめて1回分を予約する。
func (s *Server) reserveCoachingTranslationAttempt(ctx context.Context, purpose translationPurpose, pairKey string) (bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(context.Background())
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('coaching-translation-budget', 0))`); err != nil {
		return false, err
	}
	var now time.Time
	if err := tx.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM coaching_translation_attempts WHERE attempted_at < $1`, now.Add(-25*time.Hour)); err != nil {
		return false, err
	}
	var c translationBudgetCounts
	if err := tx.QueryRow(ctx, `SELECT
		count(*) FILTER (WHERE attempted_at > $1),
		count(*) FILTER (WHERE attempted_at > $2),
		count(*) FILTER (WHERE attempted_at > $1 AND purpose = $3),
		count(*) FILTER (WHERE attempted_at > $2 AND purpose = $3),
		count(*) FILTER (WHERE attempted_at > $1 AND purpose = 'chat' AND pair_key = $4)
		FROM coaching_translation_attempts`,
		now.Add(-24*time.Hour), now.Add(-time.Minute), string(purpose), pairKey).Scan(
		&c.totalDay, &c.totalMinute, &c.purposeDay, &c.purposeMinute, &c.pairDay); err != nil {
		return false, err
	}
	if !translationBudgetAllowed(purpose, c) {
		return false, nil
	}
	var pairArg *string
	if pairKey != "" {
		pairArg = &pairKey
	}
	if _, err := tx.Exec(ctx, `INSERT INTO coaching_translation_attempts (attempted_at, purpose, pair_key) VALUES ($1, $2, $3)`,
		now, string(purpose), pairArg); err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	return true, nil
}
