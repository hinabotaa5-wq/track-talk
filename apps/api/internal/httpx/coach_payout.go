package httpx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/jst"
	"github.com/hinata/track-talk/apps/api/internal/push"
	"github.com/hinata/track-talk/apps/api/internal/stripe"

	"github.com/jackc/pgx/v5"
)

// コーチへの報酬。支払いは TrackTalk が受け取り、返却や期間の終わりごとに取り分を記録して、
// 月に1回、運営が前の月までの分をまとめて Stripe Connect でコーチのアカウントへ送金する。
const (
	// 添削の代金のうちコーチの取り分（%）。
	reviewSharePercent = 70
	// 国内サポートプランの運営手数料（%）。2026-11-11 の運営者決定（ops #64）で 20% から 25% に改訂。
	// 動画添削のコーチ取り分 70%（reviewSharePercent）とは別のもの。海外スタンダードは手動運用で既に 75/25 のため対象外。
	personalFeePercent = 25
	// 1回に送金する最低額（円）。送金のたびに Stripe の費用（月200円と入金ごとの250円+0.25%）がかかるので、
	// 届かない分は翌月に繰り越す。繰り越しは1回までで、翌月は届かなくても送る。
	// コーチとの取引が終わった（承認済みでなくなった）ときは、届かなくても終了月の翌月に残りを全額送る。
	minPayoutYen = 3000
)

// payoutsReady は、コーチが報酬を受け取れる状態か。Stripe の鍵がないデモ版では、いつでも受け取れる扱いにする。
// 海外コーチの報酬は運営が Wise で手動送金するため、Stripe の口座状態を条件にしない（本体 #1155）。
func (s *Server) payoutsReady(c db.CoachProfile) bool {
	return !s.stripe.Configured() || c.PayoutsEnabled || c.CountryCode != "JP"
}

const payoutsNotReadyMessage = "報酬の受け取り口座を登録してから使えます（コーチの画面の「報酬」から登録できます）"

var errCoachStripeAttemptExpired = errors.New("unresolved Stripe account creation is outside the retry window")

// startCoachOnboarding は、コーチの受け取り用のアカウントを作り（まだなければ）、口座登録の画面の URL を返す。
func (s *Server) startCoachOnboarding(w http.ResponseWriter, r *http.Request) {
	profile, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	coach, err := s.q.GetCoachProfile(ctx, profile.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusForbidden, "forbidden", "承認されたコーチだけが使えます")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	hasUnpaid := false
	if canSettleAfterCoaching(coach.Status) && coach.StripeAccountID == nil {
		summary, err := s.q.GetCoachEarningsSummary(ctx, &coach.ProfileID)
		if err != nil {
			MapDBError(w, err)
			return
		}
		hasUnpaid = summary.UnpaidYen > 0
		if !hasUnpaid {
			hasUnpaid, err = s.q.HasOpenCoachPayout(ctx, &coach.ProfileID)
			if err != nil {
				MapDBError(w, err)
				return
			}
		}
	}
	if !coachOnboardingEligible(coach, hasUnpaid) {
		Error(w, http.StatusForbidden, "forbidden", "承認されたコーチだけが使えます")
		return
	}
	if coach.CountryCode != "JP" && coach.StripeAccountID == nil {
		Error(w, http.StatusConflict, "wise_payout", "海外コーチの報酬は運営が Wise で送金するため、Stripe の口座登録は不要です")
		return
	}
	if !s.stripe.Configured() {
		Error(w, http.StatusConflict, "payments_disabled", "いまは支払いのないデモ版なので、口座の登録はいりません")
		return
	}
	account := ""
	if coach.StripeAccountID != nil {
		account = *coach.StripeAccountID
	} else {
		var err error
		account, err = s.createCoachStripeAccount(ctx, coach.ProfileID)
		if errors.Is(err, errCoachStripeAttemptExpired) {
			slog.Warn("stripe account creation needs reconciliation", "profile_id", coach.ProfileID)
			Error(w, http.StatusConflict, "stripe_account_pending", "以前の口座登録の結果を確認する必要があります。運営にお問い合わせください")
			return
		}
		if err != nil {
			writeCheckoutError(w, err)
			return
		}
	}
	page := s.cfg.WebBaseURL + "/coach"
	if coach.Status != "approved" {
		page += "/payouts"
	}
	link, err := s.stripe.CreateAccountLink(ctx, account, page+"?stripe=refresh", page+"?stripe=return")
	if err != nil {
		writeCheckoutError(w, fmt.Errorf("%w: %w", errStripe, err))
		return
	}
	JSON(w, http.StatusOK, map[string]any{"url": link})
}

func canSettleAfterCoaching(status string) bool {
	return status == "suspended" || status == "ended" || status == "withdrawn"
}

func coachOnboardingEligible(coach db.CoachProfile, hasUnpaid bool) bool {
	return coach.Status == "approved" || (canSettleAfterCoaching(coach.Status) && (hasUnpaid || coach.StripeAccountID != nil))
}

func (s *Server) createCoachStripeAccount(ctx context.Context, profileID uuid.UUID) (string, error) {
	// Stripe に送る前に試行を確定する。デプロイ前の試行も同じキーで再送できる。
	err := s.q.StartCoachStripeAccountAttempt(ctx, db.StartCoachStripeAccountAttemptParams{
		ProfileID: profileID, IdempotencyKey: "account-" + profileID.String(),
	})
	if err != nil {
		return "", err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(context.WithoutCancel(ctx))
	q := s.q.WithTx(tx)
	// 口座の保存とキーの更新を直列化し、同時リクエストによる二重作成を防ぐ。
	attempt, err := q.LockCoachStripeAccountAttempt(ctx, profileID)
	if err != nil {
		return "", err
	}
	if attempt.StripeAccountID != nil {
		return *attempt.StripeAccountID, nil
	}
	if attempt.StartedAt == nil {
		// ロックを待つ間に別のリクエストが失敗し、次のキーに切り替えた。
		return "", fmt.Errorf("%w: Stripe account creation was rejected by a concurrent request", errStripe)
	}
	// Stripe がキーを削除できる24時間までに、HTTP の再送を含めて終わらせる。
	if time.Since(*attempt.StartedAt) >= 23*time.Hour+58*time.Minute {
		return "", errCoachStripeAttemptExpired
	}

	a, err := s.stripe.CreateAccount(ctx, map[string]string{"profile_id": profileID.String()}, attempt.IdempotencyKey)
	if err != nil {
		// Stripe が口座作成を明示的に拒否した場合だけ、次の試行に新しいキーを割り当てる。
		// 通信断・5xx・べき等キーの競合では、すでに作成された可能性がある。
		var apiErr *stripe.APIError
		if errors.As(err, &apiErr) && apiErr.Status == http.StatusBadRequest &&
			apiErr.Type == "invalid_request_error" && apiErr.Code != "idempotency_key_in_use" {
			if rotateErr := q.RotateCoachStripeAccountAttempt(ctx, db.RotateCoachStripeAccountAttemptParams{
				ProfileID: profileID, IdempotencyKey: "account-" + uuid.NewString(),
			}); rotateErr != nil {
				return "", rotateErr
			}
			if commitErr := tx.Commit(ctx); commitErr != nil {
				return "", commitErr
			}
		}
		return "", fmt.Errorf("%w: %w", errStripe, err)
	}
	if a.ID == "" {
		return "", fmt.Errorf("%w: missing Stripe account ID", errStripe)
	}
	coach, err := q.SetCoachStripeAccount(ctx, db.SetCoachStripeAccountParams{StripeAccountID: &a.ID, ProfileID: profileID})
	if err != nil {
		return "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", err
	}
	return *coach.StripeAccountID, nil
}

// refreshPayoutsEnabled は、口座登録が済んだかを Stripe に聞いて記録する。
// トランザクションの中では refreshPayoutsEnabledQ にその q を渡すこと
// （プールから別の接続を取りに行くと、接続が尽きたときに止まる）。
func (s *Server) refreshPayoutsEnabled(ctx context.Context, c db.CoachProfile) db.CoachProfile {
	updated := s.refreshPayoutsEnabledQ(ctx, s.q, c)
	if updated.PayoutsEnabled {
		// 受け取り可能になった瞬間（またはトランザクション内で遷移して未通知のまま
		// 残っていた場合）に運営者へ知らせる。claim 方式で二重に送らない。
		s.notifyCoachPayoutReady(ctx, updated.ProfileID)
	}
	return updated
}

func (s *Server) refreshPayoutsEnabledQ(ctx context.Context, q *db.Queries, c db.CoachProfile) db.CoachProfile {
	if !s.stripe.Configured() || c.StripeAccountID == nil || c.PayoutsEnabled {
		return c
	}
	a, err := s.stripe.GetAccount(ctx, *c.StripeAccountID)
	if err != nil {
		slog.Warn("stripe get account", "err", err)
		return c
	}
	if !a.PayoutsEnabled {
		return c
	}
	updated, err := q.SetCoachPayoutsEnabled(ctx, db.SetCoachPayoutsEnabledParams{PayoutsEnabled: true, ProfileID: c.ProfileID})
	if err != nil {
		slog.Warn("set payouts enabled", "err", err)
		return c
	}
	return updated
}

func payoutJSON(p db.CoachPayout) map[string]any {
	return map[string]any{
		"id": p.ID, "month": p.Month.Format("2006-01"), "amount_yen": p.AmountYen,
		"status": p.Status, "paid_at": p.PaidAt,
	}
}

// coachEarnings は、コーチの画面の「報酬」。口座登録の状態、今月と未送金の報酬、送金の記録。
func (s *Server) coachEarnings(w http.ResponseWriter, r *http.Request) {
	profile, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	coach, err := s.q.GetCoachProfile(ctx, profile.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusForbidden, "forbidden", "承認されたコーチだけが使えます")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	coach = s.refreshPayoutsEnabled(ctx, coach)
	// 後段の4つの読み取りは互いに独立で、確定した coach だけに依存するので並行に読む（#1073）。
	// 全部の完了を待ってから、従来の直列の順（preview → summary → payouts → recent）で最初のエラーを返す。
	var (
		date                                        *string
		yen                                         *int32
		summary                                     db.GetCoachEarningsSummaryRow
		payouts                                     []db.CoachPayout
		earnings                                    []db.CoachEarning
		previewErr, summaryErr, payoutsErr, listErr error
		wg                                          sync.WaitGroup
	)
	wg.Add(4)
	go func() {
		defer wg.Done()
		date, yen, previewErr = s.previewCoachPayout(ctx, coach)
	}()
	go func() {
		defer wg.Done()
		summary, summaryErr = s.q.GetCoachEarningsSummary(ctx, &coach.ProfileID)
	}()
	go func() {
		defer wg.Done()
		payouts, payoutsErr = s.q.ListCoachPayouts(ctx, &coach.ProfileID)
	}()
	go func() {
		defer wg.Done()
		earnings, listErr = s.q.ListRecentCoachEarnings(ctx, &coach.ProfileID)
	}()
	wg.Wait()
	for _, err := range []error{previewErr, summaryErr, payoutsErr, listErr} {
		if err != nil {
			MapDBError(w, err)
			return
		}
	}
	outPayouts := make([]map[string]any, 0, len(payouts))
	hasUnpaid := summary.UnpaidYen > 0
	for _, p := range payouts {
		outPayouts = append(outPayouts, payoutJSON(p))
	}
	// 画面に表示する履歴には上限があるため、古い未完了送金も別途確認する。
	if !hasUnpaid && canSettleAfterCoaching(coach.Status) && coach.StripeAccountID == nil && coach.CountryCode == "JP" {
		hasUnpaid, err = s.q.HasOpenCoachPayout(ctx, &coach.ProfileID)
		if err != nil {
			MapDBError(w, err)
			return
		}
	}
	outEarnings := make([]map[string]any, 0, len(earnings))
	for _, e := range earnings {
		outEarnings = append(outEarnings, map[string]any{
			"id": e.ID, "source": e.Source, "gross_yen": e.GrossYen, "share_percent": e.SharePercent,
			"amount_yen": e.AmountYen, "paid": e.PayoutID != nil, "created_at": e.CreatedAt, "confirmed_at": e.ConfirmedAt,
		})
	}
	JSON(w, http.StatusOK, map[string]any{
		// payments が false のあいだは支払いなしのデモ版。
		"payments":        s.stripe.Configured(),
		"stripe_linked":   coach.StripeAccountID != nil,
		"payouts_enabled": coach.PayoutsEnabled,
		"country_code":    coach.CountryCode,
		"status":          coach.Status,
		"onboarding_allowed": s.stripe.Configured() && coachOnboardingEligible(coach, hasUnpaid) &&
			(coach.CountryCode == "JP" || coach.StripeAccountID != nil),
		"review_share":     reviewSharePercent,
		"personal_fee":     personalFeePercent,
		"min_payout_yen":   minPayoutYen,
		"this_month_yen":   summary.ThisMonthYen,
		"unpaid_yen":       summary.UnpaidYen,
		"next_payout_date": date,
		"next_payout_yen":  yen,
		"payouts":          outPayouts,
		"earnings":         outEarnings,
	})
}

// previewCoachPayout uses a consistent snapshot for the offset plan and payout query.
func (s *Server) previewCoachPayout(ctx context.Context, coach db.CoachProfile) (*string, *int32, error) {
	if !s.stripe.Configured() || coach.Status == "suspended" || !coach.PayoutsEnabled || coach.StripeAccountID == nil {
		return nil, nil, nil
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback(context.Background())

	plan, err := planCoachRefundOffsets(ctx, tx, &coach.ProfileID, false, false)
	if err != nil {
		return nil, nil, err
	}
	offsets := make(map[string]int)
	for _, offset := range plan {
		offsets[offset.earningID.String()] += offset.amount
	}
	projected, err := json.Marshal(offsets)
	if err != nil {
		return nil, nil, err
	}
	rows, err := db.New(tx).ListPayableCoachEarnings(ctx, db.ListPayableCoachEarningsParams{
		CoachID: &coach.ProfileID, MinYen: minPayoutYen, IncludeDeferred: true, ProjectedOffsets: projected,
	})
	if err != nil || len(rows) == 0 {
		return nil, nil, err
	}
	row := rows[0]
	date := nextCoachPayoutDate(row.EvaluatedAt, row.PayableNow && !row.BatchAlreadyPaid)
	return &date, &row.AmountYen, nil
}

func nextCoachPayoutDate(now time.Time, payableThisMonth bool) string {
	now = now.In(jst.Zone)
	month := now.Month()
	if !payableThisMonth || now.Day() > stripe.PayoutMonthlyAnchor {
		month++
	}
	return time.Date(now.Year(), month, stripe.PayoutMonthlyAnchor, 0, 0, 0, 0, jst.Zone).Format(time.DateOnly)
}

// recordCoachEarnings は、返却した添削と、終わったパーソナル指導の報酬を記録する（tick から）。
func (s *Server) recordCoachEarnings(ctx context.Context) (int, error) {
	var n int
	err := s.refundTx(ctx, func(tx pgx.Tx) error { var err error; n, err = recordCoachEarningsWith(ctx, db.New(tx)); return err })
	return n, err
}

// recordCoachEarningsWith は recordCoachEarnings を q(トランザクションの中など)で行う。
func recordCoachEarningsWith(ctx context.Context, q *db.Queries) (int, error) {
	if err := q.LockCoachPayouts(ctx); err != nil {
		return 0, err
	}
	reviews, err := q.InsertReviewEarnings(ctx, reviewSharePercent)
	if err != nil {
		return 0, err
	}
	personal, err := q.InsertPersonalEarnings(ctx, personalFeePercent)
	if err != nil {
		return len(reviews), err
	}
	// 無料相談から成立した1ヶ月プラン：期間中は月次の仮払い、終わったら日割りで確定して差額を精算する。
	advances, err := recordSupportAdvances(ctx, q, time.Now())
	if err != nil {
		return len(reviews) + len(personal), err
	}
	finals, err := finalizeSupportEarnings(ctx, q)
	if err != nil {
		return len(reviews) + len(personal) + advances, err
	}
	return len(reviews) + len(personal) + advances + finals, nil
}

type payoutRunResult struct {
	// 新しくまとめた送金と、送金できたもの・失敗したもの（失敗は次に押したときにやり直す）。
	Created int `json:"created"`
	Paid    int `json:"paid"`
	Failed  int `json:"failed"`
}

// runCoachPayouts は、前の月までの報酬をコーチごとにまとめ、まだ送っていない送金を Stripe で送る。
// 合計が minPayoutYen に届かないコーチの分は、1回だけ送金にまとめずに残しておく。
func (s *Server) runCoachPayouts(ctx context.Context) (payoutRunResult, error) {
	var out payoutRunResult
	// 送金する前に、記録し損ねた報酬を拾う。
	if _, err := s.recordCoachEarnings(ctx); err != nil {
		return out, err
	}
	err := s.refundTx(ctx, func(tx pgx.Tx) error {
		q := db.New(tx)
		if err := applyCoachRefundOffsets(ctx, tx, nil, false); err != nil {
			return err
		}
		rows, err := q.ListPayableCoachEarnings(ctx, db.ListPayableCoachEarningsParams{MinYen: minPayoutYen})
		if err != nil {
			return err
		}
		for _, row := range rows {
			if row.AmountYen <= 0 {
				continue
			}
			p, err := q.UpsertCoachPayout(ctx, db.UpsertCoachPayoutParams{ID: uuid.New(), CoachID: &row.CoachID, AmountYen: row.AmountYen})
			if errors.Is(err, pgx.ErrNoRows) {
				// その月の送金はもう済んでいる。残りは次の月にまとめる。
				continue
			}
			if err != nil {
				return err
			}
			if _, err := q.AttachEarningsToPayout(ctx, db.AttachEarningsToPayoutParams{PayoutID: &p.ID, CoachID: &row.CoachID}); err != nil {
				return err
			}
			if err := q.AttachCoachRefundApplicationsToPayout(ctx, &p.ID); err != nil {
				return err
			}
			out.Created++
		}
		return nil
	})
	if err != nil {
		return out, err
	}
	var notices []db.ListUnpaidCoachPayoutsRow
	err = s.refundTx(ctx, func(tx pgx.Tx) error {
		q := db.New(tx)
		unpaid, err := q.ListUnpaidCoachPayouts(ctx)
		if err != nil {
			return err
		}
		for _, p := range unpaid {
			group := "payout-" + p.ID.String()
			// 前の送金が Stripe 側では成功していた（通信エラーや DB の更新失敗で failed/pending のまま残った）ら、
			// 送り直さずにその送金で済ませる。Idempotency-Key は約24時間で切れるので、それだけでは二重送金を防げない。
			sent, err := s.stripe.FindTransfers(ctx, group)
			if err != nil {
				slog.Warn("stripe find transfers", "payout", p.ID, "err", err)
				msg := err.Error()
				if dbErr := q.MarkCoachPayoutFailed(ctx, db.MarkCoachPayoutFailedParams{ID: p.ID, Failure: &msg}); dbErr != nil {
					return dbErr
				}
				out.Failed++
				continue
			}
			if len(sent) > 0 {
				if sent[0].Amount != int(p.AmountYen) {
					// 金額の違う送金がすでにある。差額をどうするかは運営が確かめる。
					msg := fmt.Sprintf("金額の違う送金 %s（%d円）がすでにあります", sent[0].ID, sent[0].Amount)
					if dbErr := q.MarkCoachPayoutFailed(ctx, db.MarkCoachPayoutFailedParams{ID: p.ID, Failure: &msg}); dbErr != nil {
						return dbErr
					}
					out.Failed++
					continue
				}
				if _, err := q.MarkCoachPayoutPaid(ctx, db.MarkCoachPayoutPaidParams{ID: p.ID, StripeTransferID: &sent[0].ID}); err != nil && !errors.Is(err, pgx.ErrNoRows) {
					return err
				}
				out.Paid++
				continue
			}
			t, err := s.stripe.CreateTransfer(ctx, p.StripeAccountID, int(p.AmountYen), group,
				map[string]string{"payout_id": p.ID.String(), "month": p.Month.Format("2006-01")},
				fmt.Sprintf("payout-%s-%d", p.ID, p.AmountYen))
			if err != nil {
				slog.Warn("stripe transfer", "payout", p.ID, "err", err)
				msg := err.Error()
				if dbErr := q.MarkCoachPayoutFailed(ctx, db.MarkCoachPayoutFailedParams{ID: p.ID, Failure: &msg}); dbErr != nil {
					return dbErr
				}
				out.Failed++
				continue
			}
			if _, err := q.MarkCoachPayoutPaid(ctx, db.MarkCoachPayoutPaidParams{ID: p.ID, StripeTransferID: &t.ID}); err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			out.Paid++
			notices = append(notices, p)
		}
		return nil
	})
	if err != nil {
		return out, err
	}
	for _, p := range notices {
		if p.CoachID != nil {
			s.notify(ctx, *p.CoachID, notifyImportant, push.Message{Title: "報酬を送金しました", URL: "/coach/payouts", Tag: "payout-" + p.ID.String()}, 24*time.Hour)
		}
	}
	return out, nil
}

// adminCoachPayouts は、運営の送金の画面。コーチごとの口座登録と未送金の報酬、これまでの送金。
func (s *Server) adminCoachPayouts(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	coaches, err := s.q.AdminListPayoutCoaches(r.Context())
	if err != nil {
		MapDBError(w, err)
		return
	}
	payouts, err := s.q.AdminListCoachPayouts(r.Context())
	if err != nil {
		MapDBError(w, err)
		return
	}
	withdrawn, err := s.q.AdminWithdrawnUnpaidSummary(r.Context())
	if err != nil {
		MapDBError(w, err)
		return
	}
	withdrawnByCoach, err := s.q.AdminWithdrawnUnpaidByCoach(r.Context())
	if err != nil {
		MapDBError(w, err)
		return
	}
	type payoutCoach struct {
		db.AdminListPayoutCoachesRow
		Blockers []string `json:"payout_blockers"`
	}
	list := make([]payoutCoach, 0, len(coaches))
	for _, c := range coaches {
		reasons := []string{}
		if c.CountryCode != "JP" {
			reasons, err = wisePayoutBlockers(r.Context(), s.q, c.ProfileID)
			if err != nil {
				MapDBError(w, err)
				return
			}
		}
		list = append(list, payoutCoach{c, reasons})
	}
	outPayouts := make([]map[string]any, 0, len(payouts))
	for _, p := range payouts {
		var name *string
		if p.Name != "" {
			name = &p.Name
		}
		outPayouts = append(outPayouts, map[string]any{
			"id": p.ID, "coach_id": p.CoachID, "name": name, "month": p.Month.Format("2006-01"),
			"amount_yen": p.AmountYen, "status": p.Status, "failure": p.Failure, "paid_at": p.PaidAt, "created_at": p.CreatedAt, "method": p.Method,
		})
	}
	oldestDate := func(t time.Time) *string {
		if t.Year() <= 1970 {
			return nil
		}
		v := t.In(jst.Zone).Format("2006-01-02")
		return &v
	}
	withdrawnOldest := oldestDate(withdrawn.Oldest)
	// 退会済み未送金の人別の内訳（本体 #2406）。former_coach_id が null の行は帰属未特定で、unattributed=true の記録でまとめてだけ精算できる。
	byCoach := make([]map[string]any, 0, len(withdrawnByCoach))
	for _, c := range withdrawnByCoach {
		var name, country *string
		if c.Name != "" {
			name = &c.Name
		}
		if c.CountryCode != "" {
			country = &c.CountryCode
		}
		byCoach = append(byCoach, map[string]any{
			"former_coach_id": c.FormerCoachID, "name": name, "country_code": country,
			"earnings": c.Earnings, "unpaid_yen": c.UnpaidYen, "settleable_yen": c.SettleableYen,
			"open_payout_yen": c.OpenPayoutYen, "oldest": oldestDate(c.Oldest),
		})
	}
	JSON(w, http.StatusOK, map[string]any{"payments": s.stripe.Configured(), "coaches": list, "payouts": outPayouts,
		"withdrawn_unpaid": map[string]any{
			"earnings": withdrawn.Earnings, "unpaid_yen": withdrawn.UnpaidYen,
			"settleable_yen": withdrawn.SettleableYen, "open_payout_yen": withdrawn.OpenPayoutYen,
			"oldest": withdrawnOldest,
		},
		"withdrawn_unpaid_by_coach": byCoach})
}

var errDomesticManualPayout = errors.New("manual payout requires an overseas coach")
var errWisePayoutAmountChanged = errors.New("Wise payout amount changed or is zero")
var errManualPayoutReferenceUsed = errors.New("manual payout reference already used")

var errWiseConfirmation = errors.New("wise payout confirmation required")

func wisePayoutBlockers(ctx context.Context, q *db.Queries, id uuid.UUID) ([]string, error) {
	row, err := q.GetCoachMatrix(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return []string{"coach_matrix_missing"}, nil
	}
	if err != nil {
		return nil, err
	}
	reasons := append([]string{}, coachMatrixDomain(row, "").PaymentOnlyReasons()...)
	profile, err := q.GetCoachProfile(ctx, id)
	if err != nil {
		return nil, err
	}
	if profile.WiseIdentityVerifiedAt == nil {
		reasons = append(reasons, "wise_identity_unverified")
	}
	return reasons, nil
}

// adminRecordWiseCoachPayout records a transfer the operator already made in Wise.
func (s *Server) adminRecordWiseCoachPayout(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	var in struct {
		CoachID           uuid.UUID `json:"coach_id"`
		ExpectedUnpaidYen int32     `json:"expected_unpaid_yen"`
		ExternalReference *string   `json:"external_reference"`
	}
	if err := DecodeJSON(r, &in); err != nil || in.CoachID == uuid.Nil || in.ExpectedUnpaidYen <= 0 {
		Error(w, http.StatusBadRequest, "bad_request", "コーチと、0円より大きい精算金額を指定してください")
		return
	}
	// Wise の送金番号は必須（穴調査 4-7）。送った証跡なしに精算済みにしない。
	if in.ExternalReference != nil {
		trimmed := strings.TrimSpace(*in.ExternalReference)
		in.ExternalReference = &trimmed
	}
	if in.ExternalReference == nil || *in.ExternalReference == "" {
		Error(w, http.StatusBadRequest, "bad_request", "Wise の送金番号（参照番号）を入力してください")
		return
	}
	if utf8.RuneCountInString(*in.ExternalReference) > 200 {
		Error(w, http.StatusBadRequest, "bad_request", "送金の参照番号は200文字以内で入力してください")
		return
	}

	ctx := r.Context()
	var payoutID uuid.UUID
	var blockers []string
	err := s.refundTx(ctx, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		country, err := q.LockCoachPayoutCountry(ctx, in.CoachID)
		if err != nil {
			return err
		}
		if country == "JP" {
			return errDomesticManualPayout
		}
		blockers, err = wisePayoutBlockers(ctx, q, in.CoachID)
		if err != nil {
			return err
		}
		if len(blockers) > 0 {
			return errWiseConfirmation
		}
		if err := applyCoachRefundOffsets(ctx, tx, &in.CoachID, true); err != nil {
			return err
		}
		payoutID, err = q.RecordWiseCoachPayout(ctx, db.RecordWiseCoachPayoutParams{
			ID: uuid.New(), CoachID: &in.CoachID, ExpectedUnpaidYen: in.ExpectedUnpaidYen, ExternalReference: in.ExternalReference,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return errWisePayoutAmountChanged
		}
		if err != nil {
			return err
		}
		if err := q.AttachCoachRefundApplicationsToPayout(ctx, &payoutID); err != nil {
			return err
		}
		return recordAdminAction(ctx, q, r, admin.ID, "record_wise_coach_payout", "coach", in.CoachID, nil,
			map[string]any{"payout_id": payoutID, "amount_yen": in.ExpectedUnpaidYen, "method": "wise"})
	})
	switch {
	case errors.Is(err, errDomesticManualPayout):
		Error(w, http.StatusConflict, "wise_payout_overseas_only", "国内コーチへの報酬は Stripe で送金してください")
	case errors.Is(err, errWiseConfirmation):
		JSON(w, http.StatusConflict, map[string]any{"error": map[string]any{"code": "payout_confirmation_required", "message": "税務上の身分・就労地・本人確認が済んでいないため、報酬を記録できません。判定表と本人確認を更新してから記録してください", "reasons": blockers}})
	case errors.Is(err, errWisePayoutAmountChanged):
		Error(w, http.StatusConflict, "payout_amount_changed", "精算できる金額が変わったか、精算できる報酬がありません。一覧で最新の金額を確認してください")
	case err != nil:
		MapDBError(w, err)
	default:
		JSON(w, http.StatusCreated, map[string]any{"id": payoutID})
	}
}

// adminRecordWithdrawnManualPayout records an external transfer to one coach whose
// account was deleted (coach_id detached, payout destination gone). The coach is named by
// former_coach_id (#2406): only that coach's unpaid rewards and open payouts are settled. Rewards
// without a known coach (detached before 000321) can only be settled together, by asking for them
// explicitly with unattributed=true; they are never mixed with a known coach's. The reference is
// required and may not be reused, so unpaid rewards are never marked settled without evidence.
func (s *Server) adminRecordWithdrawnManualPayout(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	var in struct {
		FormerCoachID     *uuid.UUID `json:"former_coach_id"`
		Unattributed      bool       `json:"unattributed"`
		ExpectedUnpaidYen int64      `json:"expected_unpaid_yen"`
		ExternalReference *string    `json:"external_reference"`
	}
	if err := DecodeJSON(r, &in); err != nil || in.ExpectedUnpaidYen <= 0 {
		Error(w, http.StatusBadRequest, "bad_request", "0円より大きい精算金額を指定してください")
		return
	}
	if in.FormerCoachID != nil && *in.FormerCoachID == uuid.Nil {
		in.FormerCoachID = nil
	}
	// 人を指定するか、帰属未特定の分をまとめて精算すると明示するか、どちらか一方だけ。
	// 何も指定しない送信で帰属未特定の分が精算されてしまわないよう、unattributed は明示を求める。
	if (in.FormerCoachID == nil) != in.Unattributed {
		Error(w, http.StatusBadRequest, "bad_request", "精算する退会済みコーチを指定してください")
		return
	}
	if in.ExternalReference != nil {
		trimmed := strings.TrimSpace(*in.ExternalReference)
		in.ExternalReference = &trimmed
	}
	if in.ExternalReference == nil || *in.ExternalReference == "" {
		Error(w, http.StatusBadRequest, "bad_request", "送金の参照番号を入力してください")
		return
	}
	if utf8.RuneCountInString(*in.ExternalReference) > 200 {
		Error(w, http.StatusBadRequest, "bad_request", "送金の参照番号は200文字以内で入力してください")
		return
	}
	ctx := r.Context()
	coach := in.FormerCoachID // nil は帰属未特定の分
	var payoutID *uuid.UUID
	err := s.refundTx(ctx, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if err := q.LockCoachPayouts(ctx); err != nil {
			return err
		}
		// 同じ参照番号の使い回しは、別の人でも同じ人でも受け付けない（二重送信・二重記録の防止）。
		// 1人の open payout を複数まとめて paid にするときは同じ番号が複数行に付くため、DB の一意制約ではなく、
		// 記録をすべて直列にする LockCoachPayouts の下でここで確かめる。
		used, err := q.ManualPayoutReferenceUsed(ctx, *in.ExternalReference)
		if err != nil {
			return err
		}
		if used {
			return errManualPayoutReferenceUsed
		}
		summary, err := q.AdminWithdrawnUnpaidForCoach(ctx, coach)
		if err != nil {
			return err
		}
		if summary.SettleableYen+summary.OpenPayoutYen != in.ExpectedUnpaidYen {
			return errWisePayoutAmountChanged
		}
		if summary.SettleableYen > 0 {
			id, err := q.RecordWithdrawnManualPayout(ctx, db.RecordWithdrawnManualPayoutParams{
				FormerCoachID: coach, ID: uuid.New(), ExpectedUnpaidYen: int32(summary.SettleableYen), ExternalReference: in.ExternalReference,
			})
			if errors.Is(err, pgx.ErrNoRows) {
				return errWisePayoutAmountChanged
			}
			if err != nil {
				return err
			}
			payoutID = &id
			if err := q.AttachCoachRefundApplicationsToPayout(ctx, &id); err != nil {
				return err
			}
		}
		if summary.OpenPayoutYen > 0 {
			if _, err := q.MarkWithdrawnOpenPayoutsPaid(ctx, db.MarkWithdrawnOpenPayoutsPaidParams{
				ExternalReference: in.ExternalReference, FormerCoachID: coach,
			}); err != nil {
				return err
			}
		}
		return recordAdminAction(ctx, q, r, admin.ID, "record_withdrawn_manual_payout", "coach_payout", uuid.Nil, nil,
			map[string]any{"payout_id": payoutID, "former_coach_id": coach, "unattributed": in.Unattributed, "amount_yen": in.ExpectedUnpaidYen, "method": "manual"})
	})
	switch {
	case errors.Is(err, errManualPayoutReferenceUsed):
		Error(w, http.StatusConflict, "payout_reference_used", "この送金の参照番号は既に記録に使われています。送金ごとに別の番号を入力してください")
	case errors.Is(err, errWisePayoutAmountChanged):
		Error(w, http.StatusConflict, "payout_amount_changed", "精算できる金額が変わったか、精算できる報酬がありません。一覧で最新の金額を確認してください")
	case err != nil:
		MapDBError(w, err)
	default:
		JSON(w, http.StatusCreated, map[string]any{"id": payoutID})
	}
}

// adminRunCoachPayouts は、運営が月に1回押して、前の月までの報酬を送金する。失敗した送金もやり直す。
func (s *Server) adminRunCoachPayouts(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	if !s.stripe.Configured() {
		Error(w, http.StatusConflict, "payments_disabled", "いまは支払いのないデモ版なので、送金はありません")
		return
	}
	out, err := s.runCoachPayouts(r.Context())
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, out)
}

// setCoachTestFlag は、運営がコーチのテスト用フラグを付け外しする（#1814）。
// true のコーチは実送金対象（Stripe 一括・Wise 記録・未送金再送）から外れる。
// 状態は問わない。setCoachFeatured と同じ形で、変更は監査履歴に残す。
func (s *Server) setCoachTestFlag(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	var raw map[string]json.RawMessage
	if err := DecodeJSON(r, &raw); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	var isTest bool
	rawIsTest, present := raw["is_test"]
	if !present || string(rawIsTest) == "null" || json.Unmarshal(rawIsTest, &isTest) != nil {
		JSON(w, http.StatusBadRequest, errorBody{Error: errDetail{
			Code:    "validation_error",
			Message: "入力内容を確認してください",
			Fields:  map[string]string{"is_test": "テスト用かどうかを指定してください"},
		}})
		return
	}
	c, err := s.withAdminCoachTx(r, admin.ID, "coach.test_flag", id, func(q *db.Queries) (db.CoachProfile, error) {
		return q.SetCoachIsTest(r.Context(), db.SetCoachIsTestParams{IsTest: isTest, ProfileID: id})
	})
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusNotFound, "not_found", "コーチが見つかりません")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{"application": s.coachProfileJSON(c)})
}
