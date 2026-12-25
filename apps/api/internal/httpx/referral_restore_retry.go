package httpx

// 本体 #2489 異議（チャージバック）に勝ったあとの紹介特典の復元を、失敗しても握り潰さない。
// Webhook の処理で失敗したら referral_restore_retries に残し、毎分の処理で成功するまで復元し直す。
// 上限の回数を超えても直らなければ、運営へ1回だけ知らせる（その後も1時間おきに試す）。

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/hinata/track-talk/apps/api/internal/db"
)

// maxReferralRestoreAttempts は、毎分の処理で続けて試す回数。超えたら運営へ知らせ、間隔をあける。
const maxReferralRestoreAttempts = 10

// referralRestoreBatch は1回の処理で試す件数の上限。
const referralRestoreBatch = 50

// restoreReferralGrants は1つの支払いの紹介特典を復元する（冪等。何度呼んでも二重に付かない）。
func (s *Server) restoreReferralGrants(ctx context.Context, intent string) error {
	return s.tx(ctx, func(q *db.Queries) error {
		return q.RestoreReferralGrantsByPaymentIntent(ctx, intent)
	})
}

// restoreReferralGrantsForDispute は、異議に勝った Webhook から紹介特典を復元する。
// 失敗は記録して後で復元し直す。成功したら、前に残っていた失敗の行を消す。
func (s *Server) restoreReferralGrantsForDispute(ctx context.Context, intent, dispute string) {
	if err := s.restoreReferralGrants(ctx, intent); err != nil {
		slog.Warn("referral restore after won dispute failed", "dispute", dispute, "err", err)
		if _, rerr := s.q.RecordReferralRestoreFailure(ctx, intent, dispute, err.Error()); rerr != nil {
			slog.Error("referral restore failure not recorded", "dispute", dispute, "err", rerr)
		}
		return
	}
	if err := s.q.ClearReferralRestoreRetry(ctx, intent); err != nil {
		slog.Warn("referral restore retry not cleared", "dispute", dispute, "err", err)
	}
}

// retryReferralRestores は、失敗が残っている支払いの紹介特典を復元し直し、成功した件数を返す。
func (s *Server) retryReferralRestores(ctx context.Context) (int, error) {
	rows, err := s.q.ListDueReferralRestoreRetries(ctx, maxReferralRestoreAttempts, referralRestoreBatch)
	if err != nil {
		return 0, err
	}
	restored := 0
	for _, r := range rows {
		err := s.restoreReferralGrants(ctx, r.PaymentIntentID)
		if err == nil {
			if err := s.q.ClearReferralRestoreRetry(ctx, r.PaymentIntentID); err != nil {
				return restored, err
			}
			restored++
			slog.Info("referral restore retried", "dispute", r.DisputeID, "attempts", r.Attempts)
			continue
		}
		attempts, rerr := s.q.RecordReferralRestoreFailure(ctx, r.PaymentIntentID, r.DisputeID, err.Error())
		if rerr != nil {
			return restored, rerr
		}
		slog.Warn("referral restore retry failed", "dispute", r.DisputeID, "attempts", attempts, "err", err)
		if attempts >= maxReferralRestoreAttempts {
			s.alertReferralRestoreFailure(ctx, r.PaymentIntentID, r.DisputeID, attempts)
		}
	}
	return restored, nil
}

// alertReferralRestoreFailure は、上限を超えても復元できない支払いを運営へ1回だけ知らせる。
// 本文は支払いを特定できる ID だけにし、個人の情報は入れない。
func (s *Server) alertReferralRestoreFailure(ctx context.Context, intent, dispute string, attempts int32) {
	first, err := s.q.MarkReferralRestoreAlerted(ctx, intent)
	if err != nil || !first {
		return
	}
	s.alertOps(ctx, "異議に勝ったあとの紹介特典を戻せていません",
		fmt.Sprintf("チャージバックの異議に勝った支払いの紹介特典（クーポン・相殺）の復元が %d 回続けて失敗しました。"+
			"1時間おきに試し続けます。サーバのログ（referral restore retry failed）で原因を確認してください。\n\n"+
			"payment_intent: %s\ndispute: %s", attempts, intent, dispute),
		"referral-restore-failed-"+intent)
}
