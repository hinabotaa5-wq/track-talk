package httpx

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/push"
)

// 円のカード払いの仮押さえの期限切れへの備え（本体 B-1）。
//
// 円のカード払いは申込みで仮押さえし（manual capture）、返却で確定する。仮押さえには Stripe の期限
// （capture_before）があり、日本のアカウントの円は多くのブランドで30日、American Express などは7日。
// 期限は仮押さえした時から数えるので、表示停止で依頼の期限を延ばしても仮押さえは延びない。
// 期限を過ぎると Stripe が仮押さえを取り消し、そのまま返却すると代金を受け取れず報酬も付かない。そこで:
//   - 期限まで72時間を切った返却前の依頼（表示停止中・差し戻し中・返却の目安が間に合わないもの）を運営者に知らせる
//     （運営者への知らせはメールではなく管理者へのアプリ内通知。運営者決定 2026-12-24）
//   - 仮押さえが切れた依頼は返却させない（409）
//   - 仮押さえが切れた返却前の依頼は終了（expired）にして、選手とコーチに知らせる

// authExpiryFallback は、Stripe が capture_before を返さなかったときに仮押さえから数える期限。
// 短い方（7日）に倒す。
const authExpiryFallback = 7 * 24 * time.Hour

const (
	authExpiryNoticeSubject         = "カードの仮押さえの期限が近い依頼があります"
	authLapsedNoticeSubject         = "カードの仮押さえが切れたため依頼を終了しました"
	authLapsedReturnedNoticeSubject = "返却済みの依頼の代金を確定できませんでした"
	// authLapsedAfterReturnLog は、返却のあとで仮押さえが切れていて確定できなかったときのログ（管理者へのアプリ内通知も送る）。
	authLapsedAfterReturnLog = "review payment authorization lapsed after return"
	// errReviewPaymentLapsedMessage は、仮押さえが切れた依頼を返却しようとしたときの 409 の文言。
	errReviewPaymentLapsedMessage = "選手のお支払い（カードの仮押さえ）の期限が切れたため、この依頼は返却できません。依頼は終了になります"
)

// 選手・コーチへの通知の表題と本文（英語は locale.go の pushTitleEN・pushBodyEN）。
const (
	reviewLapsedAthleteTitle = "お支払いの期限が切れたため、依頼が終了しました"
	reviewLapsedAthleteBody  = "カードの仮押さえの期限が切れました。代金は請求されません"
	reviewLapsedCoachTitle   = "担当中の依頼が終了しました"
	reviewLapsedCoachBody    = "選手のお支払いの期限が切れたため、依頼を終了しました。返却は不要です"
)

// checkReviewAuthExpiry は tick から呼ぶ。仮押さえの期限を読み、近いものを運営者に知らせ、
// 期限を過ぎたものは Stripe で失効を確かめて依頼を終える。戻り値は終えた依頼の数。
func (s *Server) checkReviewAuthExpiry(ctx context.Context) (ended int, err error) {
	if !s.stripe.Configured() {
		return 0, nil
	}
	var errs []error
	if err := s.fillReviewCaptureBefore(ctx); err != nil {
		errs = append(errs, fmt.Errorf("fill capture_before: %w", err))
	}
	if err := s.sendReviewAuthExpiryNotices(ctx); err != nil {
		errs = append(errs, fmt.Errorf("auth expiry notices: %w", err))
	}
	n, err := s.settleLapsedReviewPayments(ctx)
	if err != nil {
		errs = append(errs, fmt.Errorf("lapsed payments: %w", err))
	}
	return n, errors.Join(errs...)
}

// fillReviewCaptureBefore は、返却前の仮押さえの期限を Stripe から読んで残す。
// 読めなかった行は後ろに回し、次の tick で読み直す。
func (s *Server) fillReviewCaptureBefore(ctx context.Context) error {
	rows, err := s.q.ListReviewPaymentsMissingCaptureBefore(ctx)
	if err != nil {
		return err
	}
	for _, pay := range rows {
		auth, err := s.stripe.GetPaymentIntentAuthorization(ctx, *pay.PaymentIntentID)
		if err != nil || auth.ID != *pay.PaymentIntentID {
			slog.Warn("read review payment authorization", "payment", pay.ID, "err", err)
			s.touchReviewPayment(ctx, pay.ID)
			continue
		}
		var deadline time.Time
		switch {
		case auth.CaptureBefore > 0:
			deadline = time.Unix(auth.CaptureBefore, 0)
		case pay.AuthorizedAt != nil:
			deadline = pay.AuthorizedAt.Add(authExpiryFallback)
		default:
			deadline = pay.CreatedAt.Add(authExpiryFallback)
		}
		if err := s.q.SetReviewPaymentCaptureBefore(ctx, db.SetReviewPaymentCaptureBeforeParams{ID: pay.ID, CaptureBefore: deadline}); err != nil {
			return err
		}
		if auth.Status == "canceled" {
			// 期限を読む前に Stripe で取り消されていた（Webhook を取りこぼした）。
			if err := s.applyStripeAuthCanceled(ctx, *pay.PaymentIntentID); err != nil {
				return err
			}
		}
	}
	return nil
}

// sendReviewAuthExpiryNotices は、仮押さえの期限まで72時間を切った依頼を管理者へのアプリ内通知で知らせる（1回だけ）。
func (s *Server) sendReviewAuthExpiryNotices(ctx context.Context) error {
	rows, err := s.q.ClaimReviewAuthExpiryNotices(ctx)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if err := s.notifyOperatorInApp(ctx, authExpiryNotice(row),
			"review-auth-expiry-"+row.ID.String(), "review_payment_id", row.ID.String()); err != nil && row.ClaimedAt != nil {
			if rerr := s.q.ReleaseReviewAuthExpiryNotice(ctx, db.ReleaseReviewAuthExpiryNoticeParams{ID: row.ID, ClaimedAt: *row.ClaimedAt}); rerr != nil {
				slog.Error("release review auth expiry notice", "payment", row.ID, "err", rerr)
			}
		}
	}
	return nil
}

// authExpiryNotice の行き先は表示停止の画面。依頼ごとに行き先を分け、別の依頼の未読に上書きされないようにする。
func authExpiryNotice(row db.ClaimReviewAuthExpiryNoticesRow) operatorInAppNotice {
	held := "なし"
	if row.HealthHoldAt != nil {
		held = "表示停止中（" + operatorNoticeTime(*row.HealthHoldAt) + " から）"
	}
	deadline := "不明"
	if row.CaptureBefore != nil {
		deadline = operatorNoticeTime(*row.CaptureBefore)
	}
	due := operatorNoticeTime(row.DueAt)
	if row.Status == "needs_info" && row.ResubmitBy != nil {
		due = "再提出待ち（再提出期限 " + operatorNoticeTime(*row.ResubmitBy) + "）"
	}
	assigned := "未定"
	if row.CoachID != nil {
		assigned = "あり"
	}
	return operatorInAppNotice{
		Title: authExpiryNoticeSubject,
		Body: strings.Join([]string{
			"返却前の依頼のカードの仮押さえが、もうすぐ期限を迎えます。",
			"期限までに返却されないと Stripe が仮押さえを取り消し、代金を受け取れません。期限が切れた依頼は自動で終了し、選手とコーチに知らせます。",
			"表示停止中なら、解除して期限内に返却できるかを確かめてください。",
			"依頼ID：" + row.RequestID.String(),
			"プラン：" + coachPlanLabel(row.Plan),
			"状態：" + row.Status,
			"担当コーチ：" + assigned,
			"表示停止：" + held,
			"返却の目安：" + due,
			"仮押さえの期限：" + deadline,
		}, "\n"),
		URL: "/admin/coaching/health-review?request=" + row.RequestID.String(),
		Tag: "operator-review-auth-expiry-" + row.RequestID.String(),
	}
}

// settleLapsedReviewPayments は、期限を過ぎても返却前の仮押さえを Stripe で確かめ、失効していれば
// 支払いを canceled にして依頼を終える。まだ取り消されていなければ後ろに回して次の tick で見直す。
func (s *Server) settleLapsedReviewPayments(ctx context.Context) (int, error) {
	rows, err := s.q.ListReviewPaymentsPastCaptureBefore(ctx)
	if err != nil {
		return 0, err
	}
	ended := 0
	for _, pay := range rows {
		auth, err := s.stripe.GetPaymentIntentAuthorization(ctx, *pay.PaymentIntentID)
		if err != nil || auth.ID != *pay.PaymentIntentID || auth.Status != "canceled" {
			if err != nil {
				slog.Warn("read lapsed review payment", "payment", pay.ID, "err", err)
			}
			s.touchReviewPayment(ctx, pay.ID)
			continue
		}
		if _, err := s.q.SyncReviewPaymentIntentCanceled(ctx, auth.ID); err != nil {
			return ended, err
		}
		if pay.RequestID != nil {
			ok, err := s.endLapsedReview(ctx, *pay.RequestID)
			if err != nil {
				return ended, err
			}
			if ok {
				ended++
			}
		}
	}
	return ended, nil
}

// applyStripeAuthCanceled は、Stripe で取り消された（失効した）仮押さえを DB に写し、返却前の依頼なら終える。
// payment_intent.canceled の Webhook と tick の両方から呼ぶ。こちらが取り消したもの（期限切れ・二重払いの解放）は
// 先に DB が canceled になっているので、ここでは行が返らず何もしない。
func (s *Server) applyStripeAuthCanceled(ctx context.Context, paymentIntentID string) error {
	ids, err := s.q.SyncReviewPaymentIntentCanceled(ctx, paymentIntentID)
	if err != nil {
		return err
	}
	for _, id := range ids {
		slog.Info("review payment canceled on stripe", "payment", id)
		var requestID *uuid.UUID
		if err := s.pool.QueryRow(ctx, `SELECT request_id FROM review_payments WHERE id = $1`, id).Scan(&requestID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			return err
		}
		if requestID == nil {
			continue
		}
		if _, err := s.endLapsedReview(ctx, *requestID); err != nil {
			return err
		}
	}
	return nil
}

// endLapsedReview は、代金の仮押さえが切れた返却前の依頼を終え、選手・コーチ・運営者に知らせる。
// 有効な支払いが残っている（二重払いの1本目が生きている等）・返却済み・既に終わった依頼は何もしない。
func (s *Server) endLapsedReview(ctx context.Context, requestID uuid.UUID) (bool, error) {
	row, err := s.q.EndLapsedReviewRequest(ctx, requestID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	slog.Warn("review ended: payment authorization lapsed", "request", row.ID, "old_status", row.OldStatus, "held", row.HealthHoldAt != nil)
	s.notifyLapsedReview(ctx, row)
	return true, nil
}

func (s *Server) notifyLapsedReview(ctx context.Context, row db.EndLapsedReviewRequestRow) {
	s.notify(ctx, row.RequesterID, notifyReview, push.Message{
		Title: reviewLapsedAthleteTitle,
		Body:  reviewLapsedAthleteBody,
		URL:   "/coaching/requests/" + row.ID.String(),
		Tag:   "review-" + row.ID.String(),
	}, 24*time.Hour)
	switch {
	case row.CoachID != nil:
		s.notify(ctx, *row.CoachID, notifyReview, push.Message{
			Title: reviewLapsedCoachTitle,
			Body:  reviewLapsedCoachBody,
			URL:   "/coach",
			Tag:   "review-" + row.ID.String(),
		}, 24*time.Hour)
	case row.RequestedCoachID != nil:
		s.notifyCoachNominationEnded(ctx, *row.RequestedCoachID, row.ID, row.Plan)
	}
	held := "なし"
	if row.HealthHoldAt != nil {
		held = "表示停止中"
	}
	assigned := "未定"
	if row.CoachID != nil {
		assigned = "あり"
	}
	if err := s.notifyOperatorInApp(ctx, operatorInAppNotice{
		Title: authLapsedNoticeSubject,
		Body: strings.Join([]string{
			"返却前の依頼のカードの仮押さえが Stripe で取り消された（期限切れ）ため、依頼を終了しました。",
			"選手とコーチには通知済みです。代金は受け取っていません。",
			"依頼ID：" + row.ID.String(),
			"プラン：" + coachPlanLabel(row.Plan),
			"終了前の状態：" + row.OldStatus,
			"担当コーチ：" + assigned,
			"表示停止：" + held,
		}, "\n"),
		URL: "/admin/coaching/payments?request=" + row.ID.String(),
		Tag: "operator-review-auth-lapsed-" + row.ID.String(),
	}, "review-auth-lapsed-"+row.ID.String(), "review_request_id", row.ID.String()); err != nil {
		slog.Warn("review auth lapsed operator notice", "request", row.ID, "err", err)
	}
}

// noteCaptureFailure は、確定（capture）に失敗した支払いが Stripe で失効していないかを確かめる。
// 確定するのは返却済みの依頼だけ。失効していれば DB を canceled に寄せ（毎 tick 同じ行で失敗し続けない）、
// 管理者へのアプリ内通知で知らせる。失効していなければ false（呼び出し側で後ろに回す）。
func (s *Server) noteCaptureFailure(ctx context.Context, pay db.ReviewPayment) bool {
	if pay.PaymentIntentID == nil {
		return false
	}
	auth, err := s.stripe.GetPaymentIntentAuthorization(ctx, *pay.PaymentIntentID)
	if err != nil || auth.ID != *pay.PaymentIntentID || auth.Status != "canceled" {
		return false
	}
	if _, err := s.q.SyncReviewPaymentIntentCanceled(ctx, auth.ID); err != nil {
		slog.Error("sync lapsed review payment", "payment", pay.ID, "err", err)
		return false
	}
	if pay.RequestID == nil {
		return true
	}
	slog.Error(authLapsedAfterReturnLog, "payment", pay.ID, "request", *pay.RequestID)
	if err := s.notifyOperatorInApp(ctx, operatorInAppNotice{
		Title: authLapsedReturnedNoticeSubject,
		Body: strings.Join([]string{
			"返却済みの依頼のカードの仮押さえが Stripe で取り消されていた（期限切れ）ため、代金を確定できませんでした。",
			"代金は受け取っていません。コーチの報酬も記録されていません。必要なら個別に対応してください。",
			"依頼ID：" + pay.RequestID.String(),
		}, "\n"),
		URL: "/admin/coaching/payments?request=" + pay.RequestID.String(),
		Tag: "operator-review-auth-lapsed-returned-" + pay.RequestID.String(),
	}, "review-auth-lapsed-returned-"+pay.ID.String(), "review_payment_id", pay.ID.String()); err != nil {
		slog.Warn("review auth lapsed after return operator notice", "payment", pay.ID, "err", err)
	}
	return true
}
