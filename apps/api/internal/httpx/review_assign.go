package httpx

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/jst"
	"github.com/hinata/track-talk/apps/api/internal/push"
	"github.com/jackc/pgx/v5"
)

// dayStart は日本時間の今日の0時。1日の上限本数はこの時刻から数える。
func dayStart(now time.Time) time.Time {
	local := now.In(jst.Zone)
	return time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, jst.Zone)
}

// estimateReviewDue は返却期限の見込み。いつ送っても、送った時刻から48時間後。
// 2つ目の戻り値は、いま受付中のコーチがいるかどうか。
func (s *Server) estimateReviewDue(ctx context.Context, requester uuid.UUID, tier, event string, now time.Time) (time.Time, bool, error) {
	coaches, err := s.q.CountOnDutyCoaches(ctx, db.CountOnDutyCoachesParams{
		Tier:        tier,
		Event:       event,
		RequesterID: requester,
	})
	if err != nil {
		return time.Time{}, false, err
	}
	return reviewDueAt(now), coaches > 0, nil
}

// assignReview makes the paid request visible and records the work order in the same transaction.
func (s *Server) assignReview(ctx context.Context, q *db.Queries, rr db.ReviewRequest) (db.ReviewRequest, error) {
	coachID := uuid.Nil
	if rr.RequestedCoachID != nil {
		coachID = *rr.RequestedCoachID
	} else {
		if !s.cfg.ReviewRandomAssign {
			return rr, nil
		}
		var err error
		coachID, err = q.PickCoachForRequest(ctx, db.PickCoachForRequestParams{
			Tier: rr.Tier, Event: rr.Event, RequesterID: rr.RequesterID,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return rr, nil
		}
		if err != nil {
			return rr, err
		}
		// 特集モードでは、おまかせでも特集コーチ以外には割り当てない（本体 #985）。
		featured, err := loadFeaturedSetWith(ctx, q)
		if err != nil {
			return rr, err
		}
		if featured.hidden(coachID) {
			return rr, nil
		}
	}
	// 海外コーチへは、その申込×そのコーチの特定同意の記録があるときだけ割り当てる（本体 #1557）。
	// 同意が無い・対象外の国・（フラグ有効時に）身元未登録の場合は割り当てず、依頼は未割当のまま
	// 既存の期限切れ・返金等の流れに委ねる。同意していない海外コーチへ読み替えて割り当てない。
	coachProfile, err := q.GetCoachProfile(ctx, coachID)
	if errors.Is(err, pgx.ErrNoRows) {
		return rr, nil
	}
	if err != nil {
		return rr, err
	}
	if isForeignCoach(coachProfile.CountryCode) {
		if !foreignCoachCountryGateAllows(coachProfile.CountryCode) {
			return rr, nil
		}
		consented, err := hasForeignProvisionConsent(ctx, q, "review", rr.ID, coachID)
		if err != nil {
			return rr, err
		}
		if !consented {
			return rr, nil
		}
	}
	assigned, err := q.AssignReviewRequest(ctx, db.AssignReviewRequestParams{ID: rr.ID, CoachID: coachID})
	if errors.Is(err, pgx.ErrNoRows) {
		return rr, nil
	}
	if err != nil {
		return rr, err
	}
	// コーチが見られるようになった時刻を提供開始として記録する（国内コーチでは記録が無いので何もしない）。
	if err := q.MarkForeignProvisionProvided(ctx, db.MarkForeignProvisionProvidedParams{
		RefType: "review", RefID: rr.ID, CoachID: coachID,
	}); err != nil {
		return rr, err
	}
	terms, err := reviewWorkOrderTerms(ctx, q, assigned, coachProfile)
	if err != nil {
		return rr, err
	}
	if err = saveWorkOrder(ctx, q, "review", &rr.ID, nil, coachID, rr.ID, terms); err != nil {
		return rr, err
	}
	if err = q.TouchCoachOffered(ctx, coachID); err != nil {
		return rr, err
	}
	err = s.recordReviewArrivalPush(ctx, q, coachID, "review_offer", push.Message{
		Title: reviewPlanLabel(rr.Plan) + "の依頼が届きました",
		URL:   "/coach/requests/" + rr.ID.String(),
	}, assigned.DueAt, "review_assigned:"+rr.ID.String())
	return assigned, err
}

// recordReviewArrivalPush は、割当の到着知らせのプッシュだけを送る。ベルは取引条件
// （saveWorkOrder → deliverWorkOrder）側の1件に一本化するため、ここでは書かない。
// 文面・URL・DedupKey・TTL は従来どおり変えない。
// 到着プッシュはコーチのレビュー通知設定に従う（本体 #745 項目6、2026-11-15 運営者判断）。
// kind review_offer → important の扱いは他通知と共用のため変えず、この経路だけで
// レビュー設定を見て積む／積まないを分ける。取引条件ベルと交付記録は設定に関わらず残る。
func (s *Server) recordReviewArrivalPush(ctx context.Context, q *db.Queries, to uuid.UUID, kind string, msg push.Message, expires time.Time, key string) error {
	if !s.push.Configured() {
		return nil
	}
	category := kindCategory(kind)
	if ok, err := notificationWanted(ctx, q, to, notifyReview, false); err != nil || !ok {
		return err
	}
	return q.EnqueuePushOutbox(ctx, db.EnqueuePushOutboxParams{
		ID: uuid.New(), ProfileID: to, Title: msg.Title, Body: msg.Body, Url: msg.URL,
		Tag: key, Category: category, TtlSeconds: int32(max(1, time.Until(expires).Seconds())),
		DedupKey: key, ExpiresAt: expires,
	})
}

func (s *Server) recordReviewNotice(ctx context.Context, q *db.Queries, to, id uuid.UUID, kind string, msg push.Message, expires time.Time, key string) error {
	if err := insertReviewNotificationWithURL(ctx, q, to, kind, id, &msg.URL); err != nil {
		return err
	}
	if !s.push.Configured() {
		return nil
	}
	category := kindCategory(kind)
	ok, err := notificationWanted(ctx, q, to, category, false)
	if err != nil || !ok {
		return err
	}
	return q.EnqueuePushOutbox(ctx, db.EnqueuePushOutboxParams{
		ID: uuid.New(), ProfileID: to, Title: msg.Title, Body: msg.Body, Url: msg.URL,
		Tag: key, Category: category, TtlSeconds: int32(max(1, time.Until(expires).Seconds())),
		DedupKey: key, ExpiresAt: expires,
	})
}

// offerReview retries assignment for paid work still in the queue.
func (s *Server) offerReview(ctx context.Context, id uuid.UUID) (bool, error) {
	var assigned bool
	err := s.tx(ctx, func(q *db.Queries) error {
		if err := q.LockReviewAssignment(ctx); err != nil {
			return err
		}
		rr, err := q.LockQueuedReviewRequest(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		rr, err = s.assignReview(ctx, q, rr)
		assigned = err == nil && rr.Status == "in_review"
		return err
	})
	// コーチが決まったら相談文を訳す（海外コーチのときだけ。失敗しても割り当ては成功のまま）。
	if err == nil && assigned {
		s.translateReviewByID(ctx, id)
	}
	return assigned, err
}

func (s *Server) remindReviews(ctx context.Context) error {
	return s.tx(ctx, func(q *db.Queries) error {
		for _, hours := range []int32{24, 4} {
			requests, err := q.ClaimReviewDueReminders(ctx, hours)
			if err != nil {
				return err
			}
			for _, rr := range requests {
				msg := push.Message{
					Title: fmt.Sprintf("%sの返却期限まであと%d時間", reviewPlanLabel(rr.Plan), hours),
					Body:  reviewDeadlineText(rr.DueAt) + "までに添削を返却してください。",
					URL:   "/coach/requests/" + rr.ID.String(),
				}
				key := fmt.Sprintf("review_due:%s:%d:%d", rr.ID, hours, rr.DueAt.UnixMicro())
				if err := s.recordReviewNotice(ctx, q, *rr.CoachID, rr.ID, "review_offer_reminder", msg, rr.DueAt, key); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// dispatchQueuedReviews は、待機中の依頼を古い順に割り当てる。
// 依頼1件の割当に失敗しても他の依頼の割当は続け、失敗は集約して返す（本体 #1979）。
func (s *Server) dispatchQueuedReviews(ctx context.Context) (int, error) {
	ids, err := s.q.ListQueuedReviewRequests(ctx)
	if err != nil {
		return 0, fmt.Errorf("list queued: %w", err)
	}
	offered := 0
	var errs []error
	for _, id := range ids {
		ok, err := s.offerReview(ctx, id)
		if err != nil {
			slog.Warn("review dispatch: offer", "request", id, "err", err)
			errs = append(errs, err)
			continue
		}
		if ok {
			offered++
		}
	}
	return offered, errors.Join(errs...)
}

// pushQuietly は Web プッシュを送る。その種類のプッシュを本人がオフにしていたら送らない。
// 届かなくても画面で見られるので、失敗は記録だけする。
func (s *Server) pushQuietly(ctx context.Context, to uuid.UUID, category string, msg push.Message, ttl time.Duration) {
	if !s.push.Configured() {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if ok, err := notificationWanted(ctx, s.q, to, category, false); err != nil || !ok {
		if err != nil {
			slog.Warn("notification setting", "err", err)
		}
		return
	}
	if _, err := s.sendPush(ctx, to, msg, ttl); err != nil {
		slog.Warn("review push", "err", err)
	}
}

type coachingTickResult struct {
	SupportSettled       int `json:"support_settled"`
	InPersonSettled      int `json:"in_person_settled"`
	ConsultationsExpired int `json:"consultations_expired"`
	ConsultationRefunds  int `json:"consultation_refunds"`
	ConsultationsPurged  int `json:"consultations_purged"`
	CouponsReleased      int `json:"coupons_released"`
	CouponsExpired       int `json:"coupons_expired"`
	Expired              int `json:"expired"`
	// 再提出期限までに再提出がなく終わった差し戻し。
	Unresubmitted int `json:"unresubmitted"`
	Requeued      int `json:"requeued"`
	Offered       int `json:"offered"`
	HelpfulAsk    int `json:"helpful_ask"`
	// 表示開始（送信から7日）を過ぎ、担当コーチに知らせた匿名の感想（本体 #911）。
	FeedbackNotified int `json:"feedback_notified"`
	// パーソナル指導: 返事のないまま期限が過ぎた申し込みと、期間が終わったもの。
	ContractsExpired       int `json:"contracts_expired"`
	SupportConsultsExpired int `json:"support_consults_expired"`
	ContractsEnded         int `json:"contracts_ended"`
	// 支払い: 自動で返金したもの（コーチが72時間書かなかった、始まらなかった）。
	PaymentsRefunded int `json:"payments_refunded"`
	// 添削の支払い: 目安を過ぎたなどで取り消し・返金したもの。
	ReviewPaymentsReleased int `json:"review_payments_released"`
	// 添削の支払い: カードの仮押さえが切れて終えた返却前の依頼（本体 B-1）。
	ReviewAuthLapsedEnded int `json:"review_auth_lapsed_ended"`
	// コーチの報酬として記録したもの（返却した添削、終わったパーソナル指導）。
	EarningsRecorded int `json:"earnings_recorded"`
	// 期間が終わって1年たち、やりとりを消した契約。
	MessagesPurged int `json:"messages_purged"`
	// 送り直した、保護者への購入の通知。
	GuardianNoticesSent int `json:"guardian_notices_sent"`
	// 待ちに入れていた Push のうち、送り直して届いたもの（本体 #421 F04）。
	PushResent int `json:"push_resent"`
	// 承認の時点で対応中だった依頼が終わり、有効にしたコーチの価格（本体 #1052）。
	CoachPricesApplied int `json:"coach_prices_applied"`
	// 承認の時点で対応中だった依頼が終わり、有効にしたコーチの添削項目・見本動画（本体 #1086）。
	CoachOffersApplied int `json:"coach_offers_applied"`
	// commerce 状態機械の失効タイマー・自動遷移 (A05)。
	CommerceReservationsExpired int `json:"commerce_reservations_expired"`
	CommerceOrdersCanceled      int `json:"commerce_orders_canceled"`
	CommerceUnitsTransitioned   int `json:"commerce_units_transitioned"`
	// commerce クーポンの仮確保解放・失効・期限前通知 (A06)。
	CommerceCouponReservationsReleased int `json:"commerce_coupon_reservations_released"`
	CommerceCouponsExpired             int `json:"commerce_coupons_expired"`
	CommerceCouponReminders            int `json:"commerce_coupon_reminders"`
	// 異議に勝ったあとの紹介特典の復元を復元し直して、成功した件数（本体 #2489）。
	ReferralRestoresRetried int `json:"referral_restores_retried"`
	// 同意ログ識別子ハッシュの期限削除 (A24)。
	AgeIdentifierHashesPurged int `json:"age_identifier_hashes_purged"`
	// 特集掲載の JST 日次スナップショット (A15)。
	CoachListingSnapshots int `json:"coach_listing_snapshots"`
	// 運営者通知メール: 申請から10分たった価格申請と、申込から1時間たち支払いが完了した依頼。
	OperatorPriceNoticesSent  int `json:"operator_price_notices_sent"`
	OperatorReviewNoticesSent int `json:"operator_review_notices_sent"`
	// 送れなかったチャージバック・口座登録完了の運営者通知の再送と、72時間での打ち切り（本体 #1992）。
	OperatorDisputeNoticesSent       int `json:"operator_dispute_notices_sent"`
	OperatorPayoutAccountNoticesSent int `json:"operator_payout_account_notices_sent"`
	OperatorNoticeRetriesAbandoned   int `json:"operator_notice_retries_abandoned"`
	// 問い合わせ・通報の集約運営者通知（本体 #1963）。
	OperatorAggregatedNoticesSent int `json:"operator_aggregated_notices_sent"`
	// 失敗した段の名前（本体 #1979）。全段成功なら空の配列。エラー本文はログにだけ残す。
	FailedStages []string `json:"failed_stages"`
}

// runCoachingTick は、返却期限の処理・リマインド・決済の再試行を行う。
// 返却から7日たった返答には「役に立ちましたか」を聞く。パーソナル指導の申し込みの期限切れと、期間の終わりも片付ける。
// 各段は独立に実行し、1段の失敗で後続段を止めない（本体 #1979）。失敗した段名を返す（全段成功なら空の配列）。
func (s *Server) runCoachingTick(ctx context.Context) (coachingTickResult, []string) {
	var out coachingTickResult
	stages := []jobStage{
		{"expire_overdue_reviews", func(ctx context.Context) error {
			overdue, err := s.expireOverdueReviews(ctx)
			if err != nil {
				return err
			}
			out.Expired = len(overdue)
			for _, rr := range overdue {
				s.notifyReviewExpired(ctx, rr)
			}
			return nil
		}},
		{"expire_unresubmitted_reviews", func(ctx context.Context) (err error) {
			out.Unresubmitted, err = s.expireUnresubmittedReviews(ctx)
			return err
		}},
		{"dispatch_queued_reviews", func(ctx context.Context) (err error) {
			out.Offered, err = s.dispatchQueuedReviews(ctx)
			return err
		}},
		{"remind_reviews", func(ctx context.Context) error {
			err := s.remindReviews(ctx)
			// 送れなかった Push を送り直す（本体 #421 F04）。期限切れの待ちは送らない。失敗は内部でログに残す。
			out.PushResent = s.sendPendingOutbox(ctx, pushOutboxBatch)
			return err
		}},
		{"ask_helpful", func(ctx context.Context) (err error) {
			out.HelpfulAsk, err = s.askHelpful(ctx)
			return err
		}},
		{"notify_visible_feedbacks", func(ctx context.Context) (err error) {
			out.FeedbackNotified, err = s.notifyVisibleFeedbacks(ctx)
			return err
		}},
		{"close_coaching_contracts", func(ctx context.Context) (err error) {
			out.ContractsExpired, out.ContractsEnded, err = s.closeCoachingContracts(ctx)
			return err
		}},
		{"expire_support_consults", func(ctx context.Context) (err error) {
			out.SupportConsultsExpired, err = s.expireSupportConsults(ctx)
			return err
		}},
		{"refund_coaching_payments", func(ctx context.Context) (err error) {
			out.PaymentsRefunded, err = s.refundCoachingPayments(ctx)
			return err
		}},
		{"release_ended_coupons", func(ctx context.Context) (err error) {
			out.CouponsReleased, err = s.releaseEndedCoupons(ctx)
			return err
		}},
		{"expire_coupons", func(ctx context.Context) (err error) {
			out.CouponsExpired, err = s.expireCoupons(ctx)
			return err
		}},
		{"activate_referral_grants", func(ctx context.Context) error {
			return s.activateReferralGrants(ctx, uuid.Nil)
		}},
		// 異議に勝ったあとの紹介特典の復元に失敗した分を復元し直す（本体 #2489）。
		{"retry_referral_restores", func(ctx context.Context) (err error) {
			out.ReferralRestoresRetried, err = s.retryReferralRestores(ctx)
			return err
		}},
		// 承認済みの価格のうち、承認の時点で対応中だった依頼が終わったものを有効にする（本体 #1052）。
		{"apply_due_coach_prices", func(ctx context.Context) (err error) {
			out.CoachPricesApplied, err = s.applyDueCoachPrices(ctx)
			return err
		}},
		// 添削項目・見本動画の申請も同じ条件で有効にする（本体 #1086）。
		{"apply_due_coach_offers", func(ctx context.Context) (err error) {
			out.CoachOffersApplied, err = s.applyDueCoachOffers(ctx)
			return err
		}},
		// 円のカード払いの仮押さえの期限を見張る（本体 B-1）。期限が近い依頼は運営者に知らせ、切れた依頼は終える。
		{"review_auth_expiry", func(ctx context.Context) (err error) {
			out.ReviewAuthLapsedEnded, err = s.checkReviewAuthExpiry(ctx)
			return err
		}},
		{"settle_review_payments", func(ctx context.Context) (err error) {
			out.ReviewPaymentsReleased, err = s.settleReviewPayments(ctx)
			return err
		}},
		{"privacy_deadlines", func(ctx context.Context) error { return s.notifyPrivacyDeadlines(ctx, time.Now()) }},
		{"settle_support_contracts", func(ctx context.Context) (err error) {
			out.SupportSettled, err = s.settleSupportContracts(ctx)
			return err
		}},
		{"settle_in_person_contracts", func(ctx context.Context) (err error) {
			out.InPersonSettled, err = s.settleInPersonContracts(ctx)
			return err
		}},
		{"record_coach_earnings", func(ctx context.Context) (err error) {
			out.EarningsRecorded, err = s.recordCoachEarnings(ctx)
			return err
		}},
		{"expire_consultations", func(ctx context.Context) (err error) {
			out.ConsultationsExpired, err = s.expireConsultations(ctx)
			return err
		}},
		{"settle_consultation_refunds", func(ctx context.Context) (err error) {
			out.ConsultationRefunds, err = s.settleConsultationRefunds(ctx)
			// 返金完了の通知の再試行は失敗を返さない（内部でログに残す）。
			s.retryRefundCompletionNotices(ctx)
			return err
		}},
		{"purge_consultations", func(ctx context.Context) (err error) {
			out.ConsultationsPurged, err = s.purgeConsultations(ctx)
			return err
		}},
		{"purge_coaching_messages", func(ctx context.Context) (err error) {
			out.MessagesPurged, err = s.purgeCoachingMessages(ctx)
			return err
		}},
		{"retry_guardian_notices", func(ctx context.Context) (err error) {
			out.GuardianNoticesSent, err = s.retryGuardianNotices(ctx)
			return err
		}},
		{"commerce_tick", func(ctx context.Context) error {
			commerceTick, err := s.runCommerceTick(ctx, time.Now())
			if err != nil {
				return err
			}
			out.CommerceReservationsExpired = commerceTick.ReservationsExpired
			out.CommerceOrdersCanceled = commerceTick.OrdersCanceled
			out.CommerceUnitsTransitioned = commerceTick.UnitsTransitioned
			return nil
		}},
		{"commerce_coupon_tick", func(ctx context.Context) error {
			couponTick, err := s.runCommerceCouponTick(ctx, time.Now())
			// 1件失敗でも他の件は処理済みなので、件数はエラー時も残す（#2494）。
			out.CommerceCouponReservationsReleased = couponTick.ReservationsReleased
			out.CommerceCouponsExpired = couponTick.CouponsExpired
			out.CommerceCouponReminders = couponTick.RemindersSent
			return err
		}},
		{"purge_age_identifier_hashes", func(ctx context.Context) (err error) {
			out.AgeIdentifierHashesPurged, err = s.purgeExpiredAgeIdentifierHashes(ctx, time.Now())
			return err
		}},
		{"coach_listing_snapshots", func(ctx context.Context) (err error) {
			out.CoachListingSnapshots, err = s.ensureCoachListingSnapshots(ctx, time.Now())
			return err
		}},
		// 運営者通知メール。72時間たっても送れていないものを先に打ち切り（本体 #1992）、
		// 価格申請は申請から10分後を毎tick判定し、
		// 支払い完了は申込から1時間後を30分ごと（分が00/30のtickだけ）判定する。
		{"operator_notice_abandon", func(ctx context.Context) (err error) {
			out.OperatorNoticeRetriesAbandoned, err = s.abandonOperatorNoticeRetries(ctx)
			return err
		}},
		// 送信に失敗して印を戻したチャージバック・口座登録完了は、記録から5分後に送り直す（本体 #1992）。
		{"operator_dispute_notices", func(ctx context.Context) (err error) {
			out.OperatorDisputeNoticesSent, err = s.sendDueDisputeOperatorNotices(ctx)
			return err
		}},
		{"operator_payout_account_notices", func(ctx context.Context) (err error) {
			out.OperatorPayoutAccountNoticesSent, err = s.sendDueCoachPayoutOperatorNotices(ctx)
			return err
		}},
		{"operator_price_notices", func(ctx context.Context) (err error) {
			out.OperatorPriceNoticesSent, err = s.sendDueCoachPriceOperatorNotices(ctx)
			return err
		}},
	}
	if s.now().Minute()%30 == 0 {
		stages = append(stages, jobStage{"operator_review_notices", func(ctx context.Context) (err error) {
			out.OperatorReviewNoticesSent, err = s.sendDueReviewOperatorNotices(ctx)
			return err
		}})
	}
	// 問い合わせ・通報の集約通知は、集約窓（15分）を過ぎた保留分を毎tick送る（本体 #1963）。
	// 送信の失敗は関数の中でログに残し、段の失敗にはしない（エラーを返さない関数のため）。
	stages = append(stages, jobStage{"operator_aggregated_notices", func(ctx context.Context) error {
		out.OperatorAggregatedNoticesSent = s.flushAggregatedOperatorNotices(ctx)
		return nil
	}})
	stages = append(stages, jobStage{"ny_aggregate", s.monitorNY})
	failed := runJobStages(ctx, "coaching tick stage failed", stages)
	out.FailedStages = failed
	return out, failed
}

func (s *Server) notifyReviewExpired(ctx context.Context, rr db.ExpireOverdueReviewRequestsRow) {
	if err := insertReviewNotification(ctx, s.q, rr.RequesterID, "review_expired", rr.ID); err != nil {
		slog.Warn("review expired notification", "err", err)
	}
	// 期限切れ系の通知は1通に統合する（本体 #573）。取り消しの別通知は出さない。
	// 文面は表題1行だけにし、取り消し・返金は依頼の画面で見せる（本体 #609）。
	s.pushQuietly(ctx, rr.RequesterID, notifyReview, push.Message{
		Title: reviewExpiredTitle(rr.Plan),
		URL:   "/coaching/requests/" + rr.ID.String(),
		Tag:   "review-" + rr.ID.String(),
	}, 24*time.Hour)
	if rr.OldStatus == "in_review" && rr.CoachID != nil {
		s.notify(ctx, *rr.CoachID, notifyReview, push.Message{
			Title: "添削中の依頼が期限を過ぎました",
			Body:  "返却期限を過ぎたため依頼を終了し、新規受付をオフにしました",
			URL:   "/coach",
			Tag:   "review-" + rr.ID.String(),
		}, 24*time.Hour)
	}
	if rr.OldStatus != "in_review" && rr.RequestedCoachID != nil {
		s.notifyCoachNominationEnded(ctx, *rr.RequestedCoachID, rr.ID, rr.Plan)
	}
}

func (s *Server) notifyCoachNominationEnded(ctx context.Context, coachID, requestID uuid.UUID, plan string) {
	if err := insertReviewNotification(ctx, s.q, coachID, "review_nomination_ended", requestID); err != nil {
		slog.Warn("coach nomination ended notification", "err", err)
	}
	s.pushQuietly(ctx, coachID, notifyReview, push.Message{
		Title: reviewNominationEndedTitle(plan),
		URL:   "/coach",
		Tag:   "review-ended-" + requestID.String(),
	}, 24*time.Hour)
}

// notifyNominationEnded は、コーチを選んだ依頼が辞退・打診の時間切れで終わったら依頼した人に知らせる。
// 選んだコーチの依頼は別のコーチへ回さないので、ここで終わる。代金は tick が戻す。
func (s *Server) notifyNominationEnded(ctx context.Context, id uuid.UUID, notifyCoach bool) {
	rr, err := s.q.GetReviewRequest(ctx, id)
	if err != nil || rr.RequestedCoachID == nil || rr.Status != "expired" {
		return
	}
	if err := insertReviewNotification(ctx, s.q, rr.RequesterID, "review_expired", rr.ID); err != nil {
		slog.Warn("nomination ended notification", "err", err)
	}
	s.pushQuietly(ctx, rr.RequesterID, notifyReview, push.Message{
		Title: "選んだコーチが依頼を引き受けられませんでした",
		URL:   "/coaching/requests/" + rr.ID.String(),
		Tag:   "review-" + rr.ID.String(),
	}, 24*time.Hour)
	if notifyCoach {
		s.notifyCoachNominationEnded(ctx, *rr.RequestedCoachID, rr.ID, rr.Plan)
	}
}

// coachingTick は Cloud Scheduler から1分ごとに呼ばれる。共有の秘密のヘッダーがないと受け付けない。
func (s *Server) coachingTick(w http.ResponseWriter, r *http.Request) {
	secret := s.cfg.CoachingTickSecret
	got := r.Header.Get("X-Coaching-Tick-Secret")
	if secret == "" || subtle.ConstantTimeCompare([]byte(got), []byte(secret)) != 1 {
		Error(w, http.StatusNotFound, "not_found", "見つかりませんでした")
		return
	}
	s.startJobHeartbeat(r.Context(), jobCoachingTick)
	s.retryNotificationJobs(r.Context())
	out, failed := s.runCoachingTick(r.Context())
	s.finishJobHeartbeat(r.Context(), jobCoachingTick, failed)
	if len(failed) > 0 {
		// Scheduler に失敗として記録させる。応答には件数と失敗段名だけを入れる。
		JSON(w, http.StatusInternalServerError, out)
		return
	}
	slog.Info("coaching tick completed", "result", out)
	JSON(w, http.StatusOK, out)
}

// reviewEstimate は、送る画面に出す返却の目安。
func (s *Server) reviewEstimate(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	tier := r.URL.Query().Get("tier")
	event := r.URL.Query().Get("event")
	if !validCoachTier(tier) || !validReviewEvent(event) {
		FieldError(w, map[string]string{"event": "枠と種目を選んでください"})
		return
	}
	due, onDuty, err := s.estimateReviewDue(r.Context(), p.ID, tier, event, time.Now())
	if err != nil {
		MapDBError(w, err)
		return
	}
	// coach を付けたら、そのコーチのいま有効な価格を返す（本体 #1052）。付けなければ未設定のコーチの価格。
	price := reviewPriceYen
	if raw := r.URL.Query().Get("coach"); raw != "" {
		if coach, err := uuid.Parse(raw); err == nil {
			// 公開していないコーチの価格と存在を出さない（穴調査 1-3、本体 #2060）。詳細（coach_not_public）と同じ応答にする。
			if public, err := s.coachIsPublic(r.Context(), coach); err != nil {
				MapDBError(w, err)
				return
			} else if !public {
				publicCoachNotFound(w)
				return
			}
			if price, err = s.coachStandardPriceYen(r.Context(), s.q, &coach); err != nil {
				MapDBError(w, err)
				return
			}
		}
	}
	JSON(w, http.StatusOK, map[string]any{
		"due_at": due, "coaches_on_duty": onDuty,
		// payments が false のあいだは支払いなしのデモ版。
		"payments": s.stripe.Configured(), "price_yen": price,
	})
}

// coachRequestJSON は、コーチに見せる依頼。依頼した人がわかる情報は出さない。
// 動画は引き受けたあとにだけ見られる。
func (s *Server) coachRequestJSON(rr db.ReviewRequest, withVideo bool) map[string]any {
	if rr.HealthHoldAt != nil {
		return heldReviewJSON(rr)
	}
	out := map[string]any{
		"id":                 rr.ID,
		"plan":               rr.Plan, // standard／premium（本体 #1053）
		"tier":               rr.Tier,
		"event":              rr.Event,
		"focus":              rr.Focus,
		"question":           rr.Question,
		"status":             rr.Status,
		"started_at":         rr.StartedAt,
		"due_at":             rr.DueAt,
		"created_at":         rr.CreatedAt,
		"returned_at":        rr.ReturnedAt, // 返却した時刻（本体 #1014）。返却前の状態では null。
		"requested_coach_id": rr.RequestedCoachID,
		"coach_reward_yen":   rr.BasePriceYen * reviewSharePercent / 100,
		// 依頼の作成時に固定した追加項目のタイトル（本体 #1086）。回答フォームの追加の欄になる。
		"offer_items": nonNilStrings(rr.OfferItems),
		// 回答の文字数下限の版（本体 #1924）。版1以上の依頼でだけフォームに下限を出す。
		"answer_min_length_version": rr.AnswerMinLengthVersion,
		"info_request":              infoRequestJSON(rr),
		"withdrawal":                withdrawalJSON(rr),
		// 海外コーチとのやり取りの訳（本体 #916）。詳細の応答でだけ withReviewTranslations が入れ、それ以外は null。
		"question_en":     nil,
		"info_request_ja": nil,
	}
	out["videos_purged"] = rr.VideosPurgedAt != nil
	if withVideo {
		out["video_url"] = reviewVideoURL(rr, s.coachingPlaybackURL)
		out["thumbnail_url"] = reviewVideoURL(rr, s.coachingThumbnailURL)
	}
	return reviewVisibility(out, rr)
}

// listCoachRequests は、コーチの対応中一覧と履歴。
// scope=reviewing なら対応中だけ、scope=completed なら履歴だけを取り、もう片方は空配列で返す（本体 #1071）。
// scope なし・未知の値は従来どおり両方（ダッシュボードの件数表示が使う）。各行の形はどの場合も同じで、
// scope=completed のときだけトップレベルに completed_count（返却済みの件数、本体 #1233）を足す。
func (s *Server) listCoachRequests(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireApprovedReviewCoach(w, r)
	if !ok {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	scope := r.URL.Query().Get("scope")
	wantReviewing := scope != "completed"
	wantCompleted := scope != "reviewing"
	reviewOut := make([]map[string]any, 0)
	if wantReviewing {
		reviewing, err := s.q.ListCoachReviewing(r.Context(), p.ID)
		if err != nil {
			MapDBError(w, err)
			return
		}
		for _, rr := range reviewing {
			item := s.coachRequestJSON(rr, coachSeesVideo(rr))
			if err := s.filterReviewPlayback(r.Context(), item, rr.ID, "coach"); err != nil {
				MapDBError(w, err)
				return
			}
			reviewOut = append(reviewOut, item)
		}
	}
	completedOut := make([]map[string]any, 0)
	if wantCompleted {
		// 履歴（本体 #1014）：返却済み・補足回答待ちを、返却の新しい順に最大100件。
		completed, err := s.q.ListCoachCompleted(r.Context(), p.ID)
		if err != nil {
			MapDBError(w, err)
			return
		}
		// 一覧では動画を出さない（動画と自分の返答は詳細を開いたときに見る。運営者決定 2026-11-25）。
		for _, rr := range completed {
			completedOut = append(completedOut, s.coachRequestJSON(rr, false))
		}
	}
	// ドルの依頼は円の報酬を外し、ドル建ての報酬記録の額を出す（本体 #2487）。
	if err := s.attachCoachUSDReward(r.Context(), s.q, append(append([]map[string]any{}, reviewOut...), completedOut...)...); err != nil {
		MapDBError(w, err)
		return
	}
	out := map[string]any{"offers": []any{}, "reviewing": reviewOut, "completed": completedOut}
	// 履歴ページ（scope=completed）だけに、今までに返却した件数を足す（本体 #1233）。
	// 一覧は最大100件なので、行数ではなく CountCoachReturnedReviews（/v1/coach/me の completed_review_count と同じ定義）を使う。
	if scope == "completed" {
		count, err := s.q.CountCoachReturnedReviews(r.Context(), &p.ID)
		if err != nil {
			MapDBError(w, err)
			return
		}
		out["completed_count"] = count
	}
	JSON(w, http.StatusOK, out)
}
