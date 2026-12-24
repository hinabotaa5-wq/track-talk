package httpx

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/auth"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/jackc/pgx/v5"
)

var errAuthDelete = errors.New("auth delete")

// withdrawAuthOrphanEvent は、退会でデータを消したあと認証ユーザーの削除に失敗したときのログの目印。
// ログベースのアラート（docs/runbooks/withdraw-auth-orphan.md）がこの文字列で拾うので変えない。
const withdrawAuthOrphanEvent = "withdraw_auth_orphan"

const withdrawConfirm = "退会する"

// returnedReviewUncapturedMessage は、返却済みの担当依頼の代金が未確定のあいだ退会を止めるときの文面（B-3、英語は Web の辞書 i18n-en.ts）。
const returnedReviewUncapturedMessage = "返却した依頼の代金の確定が済んでいないあいだは退会できません。確定するまで数日お待ちいただくか、お問い合わせからご連絡ください"

// withdrawDisputeMessage は、異議の申立て・保全ホールドの対応中に退会を止めるときの文面（英語は Web の辞書 i18n-en.ts）。
const withdrawDisputeMessage = "お支払いへの異議の申立てなど、運営が記録を保全して対応しているあいだは退会できません。対応が終わってから退会するか、お問い合わせからご連絡ください"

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
	// 返却したのに代金の確定（capture）が Stripe の失敗で残っている担当の依頼（B-3）。退会で担当が外れると、あとで確定しても
	// 報酬が作られず、依頼者も退会すると精算が孤児になる。確定（報酬の記録）か仮押さえの取り消し・失効で終わるまで止める。
	if blockers.ReturnedReviewUncaptured {
		Error(w, http.StatusConflict, "review_payment_unsettled", returnedReviewUncapturedMessage)
		return
	}
	// 支払い済みで回答前の USD 申込み（#2156）。JPY の open_review_payment と同じコード・文言で止める。
	if blockers.OpenUsdOrder {
		Error(w, http.StatusConflict, "review_in_progress", "支払いが確定していないスタンダードの依頼があるあいだは退会できません。返却されてから退会するか、お問い合わせからご連絡ください")
		return
	}
	// 支払い画面を開いたままの USD 注文（本体 #1989）。退会後の支払いで提供も返金もされない注文を残さない。
	if blockers.OpenUsdCheckout {
		Error(w, http.StatusConflict, "open_usd_checkout", "お支払い画面を開いたままのお申し込みがあります。お支払い画面の有効期限（最大約30分）が過ぎてから、もう一度お試しください")
		return
	}
	// 支払い画面を開いたままの円の依頼（#2345）。退会後に払われて親のない仮押さえが残らないよう、USD と同じ文言で止める。
	if blockers.OpenReviewCheckout {
		Error(w, http.StatusConflict, "open_review_checkout", "お支払い画面を開いたままのお申し込みがあります。お支払い画面の有効期限（最大約30分）が過ぎてから、もう一度お試しください")
		return
	}
	if blockers.OpenReport {
		Error(w, http.StatusConflict, "report_in_progress", "パーソナル指導のやりとりへの通報を運営が確認しているあいだは退会できません。お問い合わせからご連絡ください")
		return
	}
	// 未解決の異議の申立て（チャージバック）と保全ホールド（本体 #2344）。依頼・回答・動画は異議への対応の証拠なので、
	// 対応が終わってホールドが外れるまで退会で消させない。解決・解除されれば退会できる（恒久的には止めない）。
	if blockers.OpenDispute || blockers.RetentionHold {
		Error(w, http.StatusConflict, "dispute_in_progress", withdrawDisputeMessage)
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
	// 送金が済んでから退会してもらう（支払いのないデモ版は除く）。
	if s.stripe.Configured() {
		q := s.q.WithTx(tx)
		summary, err := q.GetCoachEarningsSummary(r.Context(), &uid)
		if err != nil {
			MapDBError(w, err)
			return
		}
		payoutOpen, err := q.HasOpenCoachPayout(r.Context(), &uid)
		if err != nil {
			MapDBError(w, err)
			return
		}
		// USD などの合意通貨の報酬は coach_reward_records、送金は coach_remittances にあり、
		// どちらも退会後も残る（coach_id に FK なし、000248）。円と同じく送金が済むまで退会させない（本体 #2347）。
		rewardOpen, err := q.HasUnpaidCoachRewardForWithdraw(r.Context(), uid)
		if err != nil {
			MapDBError(w, err)
			return
		}
		if summary.UnpaidYen > 0 || payoutOpen || rewardOpen {
			coach, err := q.GetCoachProfile(r.Context(), uid)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				MapDBError(w, err)
				return
			}
			writeUnpaidCoachWithdrawal(w, coach)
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
	// 消えた行が使っていたファイルを、同じトランザクションで回収テーブルに削除待ちとして積む（本体 #1422）。
	// 応答後の削除が失敗・打ち切りになっても、日次 storage cleanup が削除待ちから消す。
	purgeIDs, err := queueWithdrawnMedia(r.Context(), tx, mediaRows)
	if err != nil {
		MapDBError(w, err)
		return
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
	s.purgeQueuedMediaSoon(purgeIDs)
	if errors.Is(err, errAuthDelete) {
		// データは消えて認証ユーザーだけが残った（孤児）。自動では消さず、このログをログベースのアラートで検知して
		// 運営者が手動で回収する（本体 #1422、手順は docs/runbooks/withdraw-auth-orphan.md）。event の値は変えない。
		slog.Error("auth user remains after account purge", "event", withdrawAuthOrphanEvent, "err", err, "user_id", uid.String())
	}
	JSON(w, http.StatusOK, map[string]bool{"auth_deleted": authDeleted})
}

func writeUnpaidCoachWithdrawal(w http.ResponseWriter, coach db.CoachProfile) {
	const code = "coach_earnings_unpaid"
	overseas := coach.CountryCode != "JP"
	ended := coach.Status == "withdrawn" || coach.Status == "ended"
	switch {
	case coach.Status == "suspended" && overseas:
		Error(w, http.StatusConflict, code, "まだ送金していないコーチの報酬があります。コーチの活動を停止していますが、成立済みの依頼の報酬は運営が Wise で送金します。送金が済んでから退会してください。期限を過ぎても届かない場合はお問い合わせください")
	case coach.Status == "suspended":
		Error(w, http.StatusConflict, code, "まだ送金していないコーチの報酬があります。コーチの活動を停止しているあいだは送金と退会ができません。詳しくはお問い合わせください")
	case ended && overseas:
		Error(w, http.StatusConflict, code, "まだ送金していないコーチの報酬があります。残りの報酬は運営が Wise で送金します。送金が済んでから退会してください。期限を過ぎても届かない場合はお問い合わせください")
	case ended && coach.PayoutsEnabled && coach.StripeAccountID != nil:
		Error(w, http.StatusConflict, code, "まだ送金していないコーチの報酬があります。コーチの手続きは終わっているので、残りの報酬は最低額に届かなくても次の月次の送金でお送りします。送金が済んでから退会してください")
	case ended:
		Error(w, http.StatusConflict, code, "まだ送金していないコーチの報酬がありますが、受け取り口座の登録が済んでいません。報酬・口座の画面から受け取り口座を登録してください。登録が済めば、残りの報酬は最低額に届かなくても次の月次の送金でお送りします。送金が済んでから退会してください")
	default:
		Error(w, http.StatusConflict, code, "まだ送金していないコーチの報酬があります。コーチとして活動中なら先に「コーチをやめる」を手続きしてください。残りの報酬は最低額に届かなくても次の月次の送金でお送りします。送金が済んでから退会してください")
	}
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
		q.ClearUSCheckoutApplicationsForUser,
		q.DeleteAccountTranslationItems,
		q.DeletePracticeRatingsForUser,
		q.DeletePracticeApplicationsForUser,
		q.KeepOpenReportsOnWithdraw,
		q.DeleteReportsForUser,
		q.DeleteCommentsForUser,
		q.DeletePostsForUser,
		// 保護者同意の証跡と購入の記録は、本人が23歳になる月の終わりまで退会しても残す（storage cleanup が消す）。
		q.KeepGuardianRecordsOnWithdraw,
		q.KeepDocumentConsentsOnWithdraw,
		// 未成年の購入のたびの宣言も、同じく本人が23歳になる月の終わりまで残す。
		q.KeepMinorPurchaseDeclarationsOnWithdraw,
		// 海外コーチへの提供記録は退会後も最後の提供から3年残し、退会の印だけ付ける（本体 #1557）。
		q.MarkForeignProvisionAccountDeleted,
		// 退会後に届く異議の申立て（チャージバック）に備え、依頼行が消える・担当が外れる前に、確定済みの支払いへ
		// 最小限の納品要約（依頼 ID・区分・時刻・コーチ ID）を写す（本体 #2344）。文章・動画・氏名・連絡先は写さない。
		q.CopyReviewPaymentDeliverySummaries,
		q.CopyOrderDeliverySummaries,
		q.RememberDeletedAccount,
		// 居住国・州の申告は退会後に使い道がないので、退会の記録と同じトランザクションで消す（#2349）。
		q.DeleteProfileResidenceForUser,
		// コーチの契約が残っていると、DeleteCoachProfileForUser からの coaching_plans の
		// CASCADE 削除が coaching_contracts.plan_id の ON DELETE RESTRICT に当たる（#730）。
		// 契約は DeleteProfile 時の coach_id の CASCADE でも消えるものなので、消す順番だけを
		// 前に倒す。最終状態（契約・プラン・プロフィールが消え、精算記録4表と
		// coaching_payments が SET NULL で残る）は変えない。
		// その前に RetireCoachProfileForWithdraw で status を終了側へ動かし、契約がまだある
		// 状態で identity_retirement_status に保持スナップショットを記録させる（中間 status は
		// 同一トランザクション内だけで確定しない。epoch 付け替えも行削除で消える）。
		q.RetireCoachProfileForWithdraw,
		q.ArchiveWithdrawnCoachContractText,
		q.EndWithdrawnAthleteConsultationTextRetention,
		q.AnonymizeWithdrawnReviewCoachName,
		// 退会するコーチ宛ての感想の本文を消す（実行プロンプト C）。依頼はコーチの退会では消えない
		// （coach_id は SET NULL）ので、依頼の CASCADE に任せると読む人のいない本文が無期限に残る。
		// 行は残す（選手側の「感想を送りました」表示と1添削1件の制限のため）。
		q.ClearWithdrawnCoachFeedbackBodies,
		// 報酬・送金の行は税務のため退会後も残る（coach_id だけ外れる）。誰の分か辿れるよう、コーチ行が消える前に
		// 元のコーチの ID と表示名・登録国を写す（本体 #2406。ID はトリガーでも残る）。
		q.RememberWithdrawnCoachPayoutIdentity,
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
