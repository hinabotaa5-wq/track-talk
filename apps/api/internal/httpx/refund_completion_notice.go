package httpx

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/push"
	"github.com/hinata/track-talk/apps/api/internal/stripe"
	"github.com/jackc/pgx/v5"
)

func enqueueConsultationRefundNotice(ctx context.Context, q *db.Queries, operationID uuid.UUID, c db.CoachingConsultation) error {
	if c.RequesterID == nil {
		return nil
	}
	return q.EnqueueConsultationRefundNotice(ctx, db.EnqueueConsultationRefundNoticeParams{
		ID: operationID, RecipientID: *c.RequesterID, Url: consultationNoticePath(c, false),
	})
}

// 既存の返金イベントで、保留中の自動返金通知だけを確定させる。
func resolvePendingReviewRefundNotice(ctx context.Context, q *db.Queries, remote stripe.Refund) (uuid.UUID, error) {
	if remote.Amount <= 0 || remote.Amount > math.MaxInt32 {
		return uuid.Nil, nil
	}
	params := db.ConfirmPendingReviewRefundNoticeParams{
		StripeRefundID: &remote.ID, PaymentIntentID: &remote.PaymentIntent, AmountYen: int32(remote.Amount),
	}
	switch remote.Status {
	case "succeeded":
		id, err := q.ConfirmPendingReviewRefundNotice(ctx, params)
		if errors.Is(err, pgx.ErrNoRows) {
			return uuid.Nil, nil
		}
		return id, err
	case "failed", "canceled":
		return uuid.Nil, q.CancelPendingReviewRefundNotice(ctx, db.CancelPendingReviewRefundNoticeParams(params))
	}
	return uuid.Nil, nil
}

func (s *Server) retryRefundCompletionNotices(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	ids, err := s.q.ListDueRefundCompletionNotices(ctx)
	if err != nil {
		slog.Warn("list refund completion notices failed")
		return
	}
	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		s.deliverRefundCompletionNotice(ctx, id)
	}
}

func (s *Server) deliverRefundCompletionNotice(ctx context.Context, id uuid.UUID) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	var recipient uuid.UUID
	var message push.Message
	var inserted int64
	err := s.tx(ctx, func(q *db.Queries) error {
		notice, err := q.LockRefundCompletionNotice(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		recipient = notice.RecipientID
		message = refundCompletionMessage(notice, refundNoticePlan(ctx, q, notice))
		message.Title, message.Body = localizeNotificationText(ctx, q, recipient, message.URL, message.Title, message.Body)
		inserted, err = q.InsertRefundCompletionBell(ctx, db.InsertRefundCompletionBellParams{
			ID: id, RecipientID: recipient, Title: &message.Title, Body: &message.Body, Url: &message.URL,
		})
		if err != nil {
			return err
		}
		return q.DeleteRefundCompletionNotice(ctx, id)
	})
	if err != nil {
		slog.Warn("refund completion notice failed", "notice_id", id)
		retryCtx, retryCancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer retryCancel()
		if err := s.q.DeferRefundCompletionNotice(retryCtx, id); err != nil {
			slog.Warn("defer refund completion notice failed", "notice_id", id)
		}
		return
	}
	// ベルと送信予定を同時に確定した処理だけが、設定に関係なく Push を送る。
	if inserted == 1 {
		s.pushQuietly(ctx, recipient, notifyImportant, message, 24*time.Hour)
	}
}

// plan は添削の依頼の plan（standard／premium）。添削の返金・取り消しの表題だけを出し分ける（本体 #1996）。
func refundCompletionMessage(notice db.RefundCompletionNotice, plan string) push.Message {
	label := reviewPlanLabel(plan)
	message := push.Message{
		Title: label + "の返金が完了しました",
		URL:   notice.Url,
		Tag:   "refund-complete-" + notice.ID.String(),
	}
	switch notice.Kind {
	case "review_cancel":
		message.Title = label + "の仮押さえの取り消しが完了しました"
	case "review_partial_refund":
		// 一部だけの返金は、全額の返金が済んだと誤解されない文面にし、返金した金額を出す（本体 #1097）。
		message.Title = label + "の代金の一部を返金しました"
		message.Body = partialRefundBody(notice)
	case "consultation_partial_refund":
		message.Title = "追加相談の代金の一部を返金しました"
		if strings.HasPrefix(notice.Url, "/coaching/requests/") {
			message.Title = "追加質問の代金の一部を返金しました"
		}
		message.Body = partialRefundBody(notice)
	case "consultation_refund":
		message.Title = "追加相談の返金が完了しました"
		// 追加相談の返金は動画添削の追加質問とサポートプランの追加相談の両方で起きる。
		// 通知の宛先 URL はサーバーが作る（添削は /coaching/requests/、契約は /coaching/personal/）ので、
		// 宛先が添削のときだけ呼び名を「追加質問」にする。
		if strings.HasPrefix(notice.Url, "/coaching/requests/") {
			message.Title = "追加質問の返金が完了しました"
		}
	}
	return message
}

// partialRefundBody は、一部返金の通知の本文（返金した金額）。
func partialRefundBody(notice db.RefundCompletionNotice) string {
	if notice.AmountYen == nil {
		return "お支払いの一部を返金しました。"
	}
	return "お支払いのうち " + formatYen64(int64(*notice.AmountYen)) + " を返金しました。"
}
