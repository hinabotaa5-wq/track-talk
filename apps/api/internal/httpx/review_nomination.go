package httpx

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/jackc/pgx/v5"
)

func reviewCashPrice(rr db.ReviewRequest) int32 {
	if rr.UseTickets {
		return 0
	}
	return couponCashPrice(rr.BasePriceYen, rr.CouponDiscountYen)
}

// 指名候補の一覧と、申込み時の指名の確認の両方がここを通る。特集モードでは特集コーチ以外を候補から外す（本体 #985）。
func (s *Server) reviewNominees(ctx context.Context, q *db.Queries, requester uuid.UUID, event string, coach *uuid.UUID) ([]db.ListReviewNomineesRow, error) {
	rows, err := q.ListReviewNominees(ctx, db.ListReviewNomineesParams{
		Payments: s.stripe.Configured(), Tier: "coach", Event: event, RequesterID: requester,
		RequestedCoachID: coach, DayStart: dayStart(time.Now()),
	})
	if err != nil {
		return nil, err
	}
	featured, err := loadFeaturedSetWith(ctx, q)
	if err != nil {
		return nil, err
	}
	// テスト用コーチは特集に入らない（本体 #2101）。運営の指名候補にだけ出る行は特集モードでも外さない。
	rows = slices.DeleteFunc(rows, func(c db.ListReviewNomineesRow) bool { return !c.IsTest && featured.hidden(c.ProfileID) })
	return rows, nil
}

// coachUnavailableReason は、指定コーチが候補に入らない理由を機械可読な値で返す（本体 #2090）。
// 候補に入る場合は空文字。理由は self（自分自身）／premium_not_offered／standard_not_offered
// （そのプランの価格が未設定）／event_not_offered（選んだ種目を受け付けていない）／
// not_accepting（受付停止・特集外・未承認など、その他の受付外）。
// 管理者でも自己申込みは候補から外れる（ListReviewNominees の requester 除外）ため、
// 「受け付けていません」とだけ出すと原因を取り違える。画面はこの理由で文言を出し分ける。
func (s *Server) coachUnavailableReason(ctx context.Context, requester, coachID uuid.UUID, event, plan string, available bool) (string, error) {
	if available {
		return "", nil
	}
	if coachID == requester {
		return "self", nil
	}
	coach, err := s.q.GetCoachProfile(ctx, coachID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "not_accepting", nil
	}
	if err != nil {
		return "", err
	}
	featured, err := s.loadFeaturedSet(ctx)
	if err != nil {
		return "", err
	}
	if coach.Status != "approved" || !coach.OnDuty || coach.Tier != "coach" || featured.hidden(coachID) ||
		!foreignCoachCountryGateAllows(coach.CountryCode) ||
		(s.stripe.Configured() && coach.CountryCode == "JP" && !coach.PayoutsEnabled) {
		return "not_accepting", nil
	}
	prices, err := s.effectiveCoachPrices(ctx, s.q, []uuid.UUID{coachID})
	if err != nil {
		return "", err
	}
	if plan == planPremium && prices[coachID].Premium == nil {
		return "premium_not_offered", nil
	}
	if plan != planPremium && !prices[coachID].StandardSet {
		return "standard_not_offered", nil
	}
	if !slices.Contains(coach.Events, event) {
		return "event_not_offered", nil
	}
	return "not_accepting", nil
}

// listReviewNominees は、申込フォームで選べるコーチ。
// coach クエリで指定コーチを渡すと、そのコーチが候補に入らない理由
// （coach_unavailable_reason。入る場合は空文字）も一緒に返す（本体 #2090）。
func (s *Server) listReviewNominees(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	event := r.URL.Query().Get("event")
	if !validReviewEvent(event) {
		FieldError(w, map[string]string{"event": "対応している種目を選んでください"})
		return
	}
	rows, err := s.reviewNominees(r.Context(), s.q, p.ID, event, nil)
	if err != nil {
		MapDBError(w, err)
		return
	}
	plan := r.URL.Query().Get("plan")
	// 指定コーチの不可理由（本体 #2090）。coach が無い・不正な ID のときは付けない。
	var requestedCoach *uuid.UUID
	if raw := r.URL.Query().Get("coach"); raw != "" {
		if id, err := uuid.Parse(raw); err == nil {
			requestedCoach = &id
		}
	}
	reasonFor := func(out []map[string]any) (string, bool, error) {
		if requestedCoach == nil {
			return "", false, nil
		}
		available := slices.ContainsFunc(out, func(c map[string]any) bool { return c["id"] == *requestedCoach })
		reason, err := s.coachUnavailableReason(r.Context(), p.ID, *requestedCoach, event, plan, available)
		return reason, true, err
	}
	// プレミアム（本体 #1053）は、プレミアム価格があるコーチだけを、その価格と一緒に返す。
	if plan == planPremium {
		out, err := s.premiumNomineesJSON(r.Context(), rows)
		if err != nil {
			MapDBError(w, err)
			return
		}
		resp := map[string]any{"coaches": out}
		if reason, ok, err := reasonFor(out); err != nil {
			MapDBError(w, err)
			return
		} else if ok {
			resp["coach_unavailable_reason"] = reason
		}
		JSON(w, http.StatusOK, resp)
		return
	}
	ids := make([]uuid.UUID, 0, len(rows))
	for _, c := range rows {
		ids = append(ids, c.ProfileID)
	}
	// 申込価格はコーチのいま有効なスタンダード価格（本体 #1052）。price_yen（全体）は未設定のコーチの価格。
	prices, err := s.effectiveCoachPrices(r.Context(), s.q, ids)
	if err != nil {
		MapDBError(w, err)
		return
	}
	// 申込確認の「得られるもの」に使う、コーチのいま有効な追加項目（本体 #1086）。依頼の作成時に固定するものと同じ。
	offers, err := s.effectiveCoachOffers(r.Context(), s.q, ids)
	if err != nil {
		MapDBError(w, err)
		return
	}
	out := make([]map[string]any, 0, len(rows))
	for _, c := range rows {
		if !prices[c.ProfileID].StandardSet {
			continue
		}
		// 選ぶ材料は種目・経験年数・記録・紹介文だけ。添削の件数・評価・売上などの人気の指標は出さない。
		out = append(out, map[string]any{"id": c.ProfileID, "name": c.Name, "photo_url": s.coachPhotoURL(c.PhotoPublicID),
			"events": c.Events, "years": c.Years, "best_record": c.BestRecord, "achievements": c.Achievements,
			"price_yen": prices[c.ProfileID].Standard, "prices": prices[c.ProfileID].Quotes, "offer_items": offers[c.ProfileID].Items, "country_code": c.CountryCode,
			// 英語表示で名前を英訳で出す（本番点検 12/22。特集・一覧と同じ name_en、無ければ null）。
			"name_en": s.coachNameEnFor(r.Context(), c.ProfileID),
			// 翻訳同意の黄色枠を出すかの判定材料（本体 #2023）。
			"locale": s.coachLocaleValue(r.Context(), c.ProfileID)})
	}
	resp := map[string]any{"coaches": out, "price_yen": reviewPriceYen}
	if reason, ok, err := reasonFor(out); err != nil {
		MapDBError(w, err)
		return
	} else if ok {
		resp["coach_unavailable_reason"] = reason
	}
	JSON(w, http.StatusOK, resp)
}
