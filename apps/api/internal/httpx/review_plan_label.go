package httpx

import (
	"context"
	"log/slog"
	"strings"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
)

// reviewPlanLabel は、添削の依頼の plan を通知の表題に出す呼び名にする（本体 #1996）。
// premium だけ「プレミアム」、それ以外（standard・空）は従来どおり「スタンダード」。
func reviewPlanLabel(plan string) string {
	if plan == "premium" {
		return "プレミアム"
	}
	return "スタンダード"
}

// reviewExpiredTitle は、依頼が期限を過ぎたときに依頼した人へ送るプッシュの表題。
func reviewExpiredTitle(plan string) string {
	return reviewPlanLabel(plan) + "の依頼が期限を過ぎました"
}

// reviewNominationEndedTitle は、指名された依頼が終わったときにコーチへ送るプッシュの表題。
func reviewNominationEndedTitle(plan string) string {
	return "指名された" + reviewPlanLabel(plan) + "の依頼が終了しました"
}

// reviewPlanByID は、依頼の plan を読む。読めないときは空（＝従来どおりスタンダード表記）にして通知は止めない。
func reviewPlanByID(ctx context.Context, q *db.Queries, id uuid.UUID) string {
	rr, err := q.GetReviewRequest(ctx, id)
	if err != nil {
		slog.Warn("review plan for notice", "review_request_id", id, "err", err)
		return ""
	}
	return rr.Plan
}

// refundNoticePlan は、返金完了のお知らせの宛先が添削の依頼（/coaching/requests/<id>）なら、その依頼の plan を返す。
func refundNoticePlan(ctx context.Context, q *db.Queries, notice db.RefundCompletionNotice) string {
	rest, ok := strings.CutPrefix(notice.Url, "/coaching/requests/")
	if !ok {
		return ""
	}
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		rest = rest[:i]
	}
	id, err := uuid.Parse(rest)
	if err != nil {
		return ""
	}
	return reviewPlanByID(ctx, q, id)
}
