package db

// #2149 居住変更での年齢判定の再入力制限（本人単位）の手書きクエリ。

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// CountRecentUnderageAssessmentsForUser は、本人の since 以降の未成年判定の件数。
func (q *Queries) CountRecentUnderageAssessmentsForUser(ctx context.Context, userID uuid.UUID, since time.Time) (int64, error) {
	var n int64
	err := q.db.QueryRow(ctx, `SELECT count(*) FROM age_assessments
		WHERE user_id = $1 AND result = 'underage' AND assessed_at > $2`, userID, since).Scan(&n)
	return n, err
}
