package httpx

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/auth"
	"github.com/hinata/track-talk/apps/api/internal/db"
)

var errAuthDelete = errors.New("auth delete")

const (
	withdrawConfirm             = "退会する"
	withdrawAuthDeleteFailedLog = "auth user remains after account purge"
)

type deleteAccountReq struct {
	Confirm string `json:"confirm"`
}

func (s *Server) deleteAccount(w http.ResponseWriter, r *http.Request) {
	uid, ok := UserID(r.Context())
	if !ok {
		Error(w, http.StatusUnauthorized, "unauthorized", "ログインが必要です")
		return
	}
	var req deleteAccountReq
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	if req.Confirm != withdrawConfirm {
		FieldError(w, map[string]string{"confirm": "確認のため「退会する」と入力してください"})
		return
	}
	if !s.requireActiveSession(w, r) {
		return
	}

	tx, err := s.pool.Begin(r.Context())
	if err != nil {
		MapDBError(w, err)
		return
	}
	defer tx.Rollback(r.Context())
	if err := s.q.WithTx(tx).LockCoachPayouts(r.Context()); err != nil {
		MapDBError(w, err)
		return
	}

	if err := s.q.WithTx(tx).LockReviewRequester(r.Context(), uid); err != nil {
		MapDBError(w, err)
		return
	}
	consultationsOpen, err := s.q.WithTx(tx).HasOpenConsultationAccount(r.Context(), &uid)
	if err != nil {
		MapDBError(w, err)
		return
	}
	if consultationsOpen {
		Error(w, 409, "consultations_open", "対応中の追加相談・確認質問・返金があります。完了後に退会できます")
		return
	}
	ticketsOpen, err := s.q.WithTx(tx).HasOpenTicketAccount(r.Context(), &uid)
	if err != nil {
		MapDBError(w, err)
		return
	}
	if ticketsOpen {
		Error(w, http.StatusConflict, "tickets_remaining", "未使用・予約中のチケットや処理中の購入・返金があります。利用を終えるか、お問い合わせから返金をご相談ください")
		return
	}
	// 契約は退会でまとめて消えるので、進行中の指導や未解決の通報（運営が読む証拠）を消させない。
	blockers, err := s.q.WithTx(tx).WithdrawBlockers(r.Context(), uid)
	if err != nil {
		MapDBError(w, err)
		return
	}
	if blockers.OpenContract {
		Error(w, http.StatusConflict, "coaching_in_progress", "進行中のパーソナル指導があるあいだは退会できません。終わってから退会するか、お問い合わせからご連絡ください")
		return
	}
	if blockers.OpenReviewPayment {
		Error(w, http.StatusConflict, "review_in_progress", "支払いが確定していないスタンダードの依頼があるあいだは退会できません。返却されてから退会するか、お問い合わせからご連絡ください")
		return
	}
	// コーチとして対応中の依頼は、退会で担当不在になるので、返却・終了まで退会させない。
	if blockers.OpenReview {
		Error(w, http.StatusConflict, "review_in_progress", "添削中の依頼があるあいだは退会できません。返却してから退会するか、お問い合わせからご連絡ください")
		return
	}
	if blockers.OpenReport {
		Error(w, http.StatusConflict, "report_in_progress", "パーソナル指導のやりとりへの通報を運営が確認しているあいだは退会できません。お問い合わせからご連絡ください")
		return
	}

	// 依頼や契約は退会で消えるので、tick がまだ記録していないコーチの報酬を先に記録する。
	// 記録は一度に100件までなので、残りがなくなるまでくり返す(返却・終了したものは退会を止めないため)。
	for {
		n, err := recordCoachEarningsWith(r.Context(), s.q.WithTx(tx))
		if err != nil {
			MapDBError(w, err)
			return
		}
		if n == 0 {
			break
		}
	}
	// 退会すると報酬の行からコーチが外れて、まだ送金していない報酬を送れなくなる。
	// 先に「コーチをやめる」で残りを最低額に関係なく送金し、送金が済んでから退会してもらう（支払いのないデモ版は除く）。
	if s.stripe.Configured() {
		summary, err := s.q.WithTx(tx).GetCoachEarningsSummary(r.Context(), &uid)
		if err != nil {
			MapDBError(w, err)
			return
		}
		var payoutOpen bool
		if err := tx.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM coach_payouts WHERE coach_id=$1 AND status IN ('pending','failed'))`, uid).Scan(&payoutOpen); err != nil {
			MapDBError(w, err)
			return
		}
		if summary.UnpaidYen > 0 || payoutOpen {
			Error(w, http.StatusConflict, "coach_earnings_unpaid", "まだ送金していないコーチの報酬があります。コーチとして活動中なら先に「コーチをやめる」を手続きしてください。残りの報酬は最低額に届かなくても次の月次の送金でお送りします。送金が済んでから退会してください")
			return
		}
	}

	// 消える行が使っている写真・動画は、コミットしたあとで Cloudinary からも消す。
	mediaRows, err := s.q.WithTx(tx).ListAccountMedia(r.Context(), uid)
	if err != nil {
		MapDBError(w, err)
		return
	}
	if err := purgeAccount(r.Context(), s.q.WithTx(tx), uid); err != nil {
		MapDBError(w, err)
		return
	}

	// 同一資産を共有する書き込みと直列化して、退会で参照が消えたものだけ再利用を止める。
	// 複数資産のロックは一定の順序で取り、重複は一度だけ台帳に書く。
	mediaIDs := make([]string, 0, len(mediaRows))
	for _, row := range mediaRows {
		if row.PublicID != "" {
			mediaIDs = append(mediaIDs, row.PublicID)
		}
	}
	slices.Sort(mediaIDs)
	for _, id := range slices.Compact(mediaIDs) {
		if _, err := retireMediaIfUnused(r.Context(), tx, id); err != nil {
			MapDBError(w, err)
			return
		}
	}

	var deleteAuth func() error
	if s.authAdmin.Enabled() {
		deleteAuth = func() error {
			return s.authAdmin.DeleteUser(r.Context(), uid)
		}
	} else {
		slog.Warn("supabase service role key is not set; auth user was not deleted", "user_id", uid.String())
	}

	authDeleted, err := finishWithdraw(func() error {
		return tx.Commit(r.Context())
	}, deleteAuth)
	if err != nil && !errors.Is(err, errAuthDelete) {
		slog.Error("account delete commit failed", "err", err, "user_id", uid.String())
		MapDBError(w, err)
		return
	}
	var media postMedia
	var coachingVideos []string
	for _, m := range mediaRows {
		switch m.Resource {
		case "image":
			media.Images = append(media.Images, m.PublicID)
		case "video":
			media.Videos = append(media.Videos, m.PublicID)
		case "coaching":
			coachingVideos = append(coachingVideos, m.PublicID)
		}
	}
	s.purgeMedia(media)
	s.purgeCoachingVideos(coachingVideos)
	if errors.Is(err, errAuthDelete) {
		slog.Error(withdrawAuthDeleteFailedLog, "err", err, "user_id", uid.String())
	}
	JSON(w, http.StatusOK, map[string]bool{"auth_deleted": authDeleted})
}

// requireActiveSession は、トークンのセッションが Supabase Auth でまだ有効かを確かめる。
// API の認証は JWT の検証だけで、セッションの失効や Ban は有効期限まで届かない。
// 退会は取り消せないので、ここだけは Auth に確かめ、確かめられないときも進めない。
// 有効でなければ応答を書いて false を返す。
func (s *Server) requireActiveSession(w http.ResponseWriter, r *http.Request) bool {
	if s.authAdmin.Misconfigured() {
		slog.Error("supabase service role key is not set; withdraw rejected")
		Error(w, http.StatusServiceUnavailable, "unavailable", "いまは確認できません。しばらくしてからもう一度試してください")
		return false
	}
	if !s.authAdmin.Enabled() {
		slog.Warn("supabase service role key is not set; session was not checked")
		return true
	}
	identity, ok := userIdentity(r.Context())
	if !ok || identity.SessionID == "" {
		slog.Warn("withdraw rejected: token has no session", "user_id", identity.UserID.String())
		Error(w, http.StatusUnauthorized, "session_inactive", "ログインし直してから、もう一度お試しください")
		return false
	}
	err := s.authAdmin.CheckSession(r.Context(), bearer(r))
	switch {
	case err == nil:
		return true
	case errors.Is(err, auth.ErrSessionInactive):
		slog.Warn("withdraw rejected: session is not active", "err", err, "user_id", identity.UserID.String())
		Error(w, http.StatusUnauthorized, "session_inactive", "ログインし直してから、もう一度お試しください")
	default:
		slog.Error("withdraw session check failed", "err", err, "user_id", identity.UserID.String())
		Error(w, http.StatusServiceUnavailable, "unavailable", "いまは確認できません。しばらくしてからもう一度試してください")
	}
	return false
}

// finishWithdraw は、Auth のユーザーを消す前に、データの削除をコミットする。コミットに失敗したら Auth のユーザーは残す。
// コミットのあとで Auth の削除に失敗したら errAuthDelete を返し、呼び出し側がその削除だけをやり直せるようにする。
func finishWithdraw(commit func() error, deleteAuth func() error) (bool, error) {
	if err := commit(); err != nil {
		return false, err
	}
	if deleteAuth == nil {
		return false, nil
	}
	if err := deleteAuth(); err != nil {
		return false, fmt.Errorf("%w: %w", errAuthDelete, err)
	}
	return true, nil
}

func purgeAccount(ctx context.Context, q *db.Queries, userID uuid.UUID) error {
	steps := []func(context.Context, uuid.UUID) error{
		q.ReleaseCommentThreadsForUser,
		q.ReleaseCommentReplyTosForUser,
		q.DecrementCommentCountsForUser,
		q.DecrementLikeCountsForUser,
		q.DeletePracticeRatingsForUser,
		q.DeletePracticeApplicationsForUser,
		q.DeleteReportsForUser,
		q.DeleteCommentsForUser,
		q.DeletePostsForUser,
		// 保護者同意の証跡と購入の記録は、本人が23歳になる月の終わりまで退会しても残す（storage cleanup が消す）。
		q.KeepGuardianRecordsOnWithdraw,
		q.KeepDocumentConsentsOnWithdraw,
		// 未成年の購入のたびの宣言も、同じく本人が23歳になる月の終わりまで残す。
		q.KeepMinorPurchaseDeclarationsOnWithdraw,
		q.RememberDeletedAccount,
		// コーチの契約が残っていると、DeleteCoachProfileForUser からの coaching_plans の
		// CASCADE 削除が coaching_contracts.plan_id の ON DELETE RESTRICT に当たる（#730）。
		// 契約は DeleteProfile 時の coach_id の CASCADE でも消えるものなので、消す順番だけを
		// 前に倒す。最終状態（契約・プラン・プロフィールが消え、精算記録4表と
		// coaching_payments が SET NULL で残る）は変えない。
		// その前に RetireCoachProfileForWithdraw で status を終了側へ動かし、契約がまだある
		// 状態で identity_retirement_status に保持スナップショットを記録させる（中間 status は
		// 同一トランザクション内だけで確定しない。epoch 付け替えも行削除で消える）。
		q.RetireCoachProfileForWithdraw,
		q.DeleteCoachingContractsForCoach,
		// コーチ行は profiles への ON DELETE CASCADE でも消えるが、CASCADE 任せにせず
		// DeleteProfile の直前で明示的に消す（退会したコーチが一覧に残らないようにする）。
		q.DeleteCoachProfileForUser,
		q.DeleteProfile,
	}
	for _, step := range steps {
		if err := step(ctx, userID); err != nil {
			return err
		}
	}
	return nil
}
