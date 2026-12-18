package httpx

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/push"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// パーソナル指導の申し込みと、コーチの承諾・辞退。
// 利用者は申し込みで、コーチは承諾で、それぞれ「通報時に運営が読む」「連絡先の自動検出」に同意する。

// 契約開始時の同意の文面の版。文面（web の lib/coaching-plan.ts）を変えたら上げる。
const contractConsentVersion = 1

// コーチが返事をする期限。過ぎたら申し込みは閉じる。
const contractRespondWindow = 48 * time.Hour

type contractConsentReq struct {
	AgreeReport    bool `json:"agree_report"`
	AgreeDetection bool `json:"agree_detection"`
}

func (c contractConsentReq) fields() map[string]string {
	fields := map[string]string{}
	if !c.AgreeReport {
		fields["agree_report"] = "通報があったときに運営が読むことへの同意が必要です"
	}
	if !c.AgreeDetection {
		fields["agree_detection"] = "連絡先の自動検出への同意が必要です"
	}
	return fields
}

// getPublicCoachingPlan は、申し込む前に見るプランとコーチ。ログインしなくても見られる。
func (s *Server) getPublicCoachingPlan(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	p, err := s.q.GetPublicCoachingPlan(r.Context(), db.GetPublicCoachingPlanParams{ID: id, PledgeVersion: coachPledgeListedVersion})
	// 特集モードで外したコーチのプランは、申し込めないプランと同じ 404 にする（本体 #985）。
	hidden := false
	if err == nil {
		var featured featuredSet
		featured, err = s.loadFeaturedSet(r.Context())
		if err == nil {
			hidden = featured.hidden(p.CoachID)
		}
	}
	if errors.Is(err, pgx.ErrNoRows) || hidden {
		Error(w, http.StatusNotFound, "not_found", "このプランはいま申し込めません")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	plan := publicCoachingPlanJSON(db.CoachingPlan{
		ID: p.ID, CoachID: p.CoachID, Kind: p.Kind, Title: p.Title, Description: p.Description,
		DurationDays: p.DurationDays, PriceYen: p.PriceYen, Capacity: p.Capacity, Published: p.Published,
		VideoReviews: p.VideoReviews, MenuUpdates: p.MenuUpdates, ReplyFormats: p.ReplyFormats,
		StartOnFirstVideo: p.StartOnFirstVideo,
		CompetitionName:   p.CompetitionName, CompetitionDate: p.CompetitionDate, SupportStartDate: p.SupportStartDate, CallCount: p.CallCount, CallMinutes: p.CallMinutes,
		ServiceType: p.ServiceType, AdditionalConsultationPriceYen: p.AdditionalConsultationPriceYen,
	})
	commerce, approved, err := s.identity.disclosure(r.Context(), p.ID)
	if err != nil {
		identityServiceError(w)
		return
	}
	if !approved {
		Error(w, http.StatusNotFound, "not_found", "このプランはいま申し込めません")
		return
	}
	JSON(w, http.StatusOK, map[string]any{
		"commerce": commerce,
		// payments が false のあいだは、支払いなしのデモ版。
		"payments": s.stripe.Configured(),
		"plan":     plan,
		"coach": map[string]any{
			"id":           p.CoachID,
			"name":         p.CoachName,
			"name_en":      s.coachNameEnFor(r.Context(), p.CoachID),
			"photo_url":    s.coachPhotoURL(p.CoachPhotoPublicID),
			"tier":         p.CoachTier,
			"events":       p.CoachEvents,
			"country_code": p.CoachCountryCode,
			// 翻訳同意の黄色枠を出すかの判定材料（本体 #2023）。
			"locale": s.coachLocaleValue(r.Context(), p.CoachID),
		},
	})
}

type coachingContractReq struct {
	PreferredDates []string  `json:"preferred_dates"`
	PlanID         uuid.UUID `json:"plan_id"`
	Event          string    `json:"event"`
	Goal           string    `json:"goal"`
	CurrentRecord  string    `json:"current_record"`
	Message        string    `json:"message"`
	contractConsentReq
	// 海外コーチのプランのときの特定同意（foreign_provision.go、本体 #1557）。
	foreignCoachConsentReq
	// 言語が異なるコーチのときの翻訳同意（translation_consent.go、本体 #2023）。
	translationConsentReq
}

func (s *Server) createCoachingContract(w http.ResponseWriter, r *http.Request) {
	me, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	if !personalCoachingOpenTo(me) {
		Error(w, http.StatusForbidden, "forbidden", "パーソナル指導は準備中です")
		return
	}
	if err := s.requirePurchaseEligible(r.Context(), me.ID); err != nil {
		writeCheckoutError(w, err)
		return
	}
	var req coachingContractReq
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	plan, err := s.q.GetPublicCoachingPlan(r.Context(), db.GetPublicCoachingPlanParams{ID: req.PlanID, PledgeVersion: coachPledgeListedVersion})
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusNotFound, "not_found", "このプランはいま申し込めません")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	if plan.CoachID == me.ID {
		Error(w, http.StatusUnprocessableEntity, "validation_error", "自分のプランには申し込めません")
		return
	}
	if _, approved, err := s.identity.disclosure(r.Context(), plan.ID); err != nil {
		identityServiceError(w)
		return
	} else if !approved {
		Error(w, http.StatusConflict, "commerce_unregistered", "このプランはいま申し込めません")
		return
	}
	// 対象外の国のコーチへは新規提供しない（本体 #1557、fail closed）。
	if isForeignCoach(plan.CoachCountryCode) && !foreignCoachCountrySupported(plan.CoachCountryCode) {
		Error(w, http.StatusConflict, "coach_country_unsupported", "このプランはいま申し込めません")
		return
	}
	req.Goal = strings.TrimSpace(req.Goal)
	req.CurrentRecord = strings.TrimSpace(req.CurrentRecord)
	req.Message = strings.TrimSpace(req.Message)
	fields := req.fields()
	// 海外コーチのプランでは担当コーチを特定した同意が必須（本体 #1557）。
	validateForeignCoachConsent(fields, plan.CoachCountryCode, req.foreignCoachConsentReq)
	// 言語が異なるコーチのプランでは、この申込みの翻訳同意チェックが必須（本体 #2023）。
	s.validateTranslationConsent(r.Context(), fields, me.ID, plan.CoachID, req.translationConsentReq)
	preferredDates := make([]time.Time, 0, len(req.PreferredDates))
	today := availabilityToday(time.Now())
	seenDates := map[string]bool{}
	if len(req.PreferredDates) > 3 || (len(req.PreferredDates) > 0 && (plan.ServiceType == nil || (*plan.ServiceType != "in_person" && *plan.ServiceType != "competition_support"))) {
		fields["preferred_dates"] = "希望日は対面指導・大会サポートで3つまで選べます"
	}
	for _, value := range req.PreferredDates {
		day, valid := availabilityDate(value, today)
		if !valid || seenDates[value] {
			fields["preferred_dates"] = "今日から21日以内の日を重複せず選んでください"
		}
		seenDates[value] = true
		preferredDates = append(preferredDates, day)
	}
	if !slices.Contains(plan.CoachEvents, req.Event) {
		fields["event"] = "このコーチが見る種目から選んでください"
	}
	if e := coachTextError("目標", req.Goal, 200); e != "" {
		fields["goal"] = e
	}
	if e := coachTextError("いまの記録", req.CurrentRecord, 100); e != "" {
		fields["current_record"] = e
	}
	if e := coachTextError("相談したいこと", req.Message, 1000); e != "" {
		fields["message"] = e
	}
	for key, text := range map[string]string{"goal": req.Goal, "current_record": req.CurrentRecord, "message": req.Message} {
		if fields[key] == "" && looksLikeContact(text) {
			fields[key] = "連絡先（URL・メールアドレス・SNS の ID・電話番号など）は書けません"
		}
	}
	if len(fields) > 0 {
		FieldError(w, fields)
		return
	}
	if plan.ActiveCount >= int32(plan.Capacity) {
		Error(w, http.StatusConflict, "plan_full", "このプランはいま満員です")
		return
	}
	if me.BirthMonth == nil {
		Error(w, http.StatusUnprocessableEntity, "birth_month_required", "先に生まれた年月を登録してください")
		return
	}
	// お試しプランは、このコーチの指導をはじめて受ける人だけ。
	// 返事待ちか期間中の申し込みは同じコーチに1つまでなので、確かめてから作るまでのあいだに指導が始まることはない。
	if plan.Kind == "trial" {
		started, err := s.q.HasCoachingStarted(r.Context(), db.HasCoachingStartedParams{RequesterID: me.ID, CoachID: plan.CoachID})
		if err != nil {
			MapDBError(w, err)
			return
		}
		if started {
			Error(w, http.StatusConflict, "trial_used", "お試しプランは、このコーチの指導をはじめて受ける人だけが申し込めます")
			return
		}
	}
	if err := requireNotUnder13(me, time.Now()); err != nil {
		writeTicketRuleError(w, err)
		return
	}
	minor := possiblyMinor(me, time.Now())
	// 18歳未満でも、申し込みの時点では保護者のメールアドレスは聞かない。
	// コーチが承諾したあとに本人が保護者へリンクを送り、保護者がそのリンクから同意とお支払いをする。
	var ct db.CoachingContract
	err = s.tx(r.Context(), func(q *db.Queries) error {
		if err := q.LockCoachingPlans(r.Context(), plan.CoachID); err != nil {
			return err
		}
		var err error
		plan, err = q.GetPublicCoachingPlan(r.Context(), db.GetPublicCoachingPlanParams{ID: req.PlanID, PledgeVersion: coachPledgeListedVersion})
		if err != nil {
			return err
		}
		if len(preferredDates) > 0 {
			if plan.ServiceType == nil || (*plan.ServiceType != "in_person" && *plan.ServiceType != "competition_support") {
				return errPreferredDates
			}
			rows, err := q.ListCoachAvailability(r.Context(), db.ListCoachAvailabilityParams{CoachID: plan.CoachID, Today: availabilityToday(time.Now())})
			if err != nil {
				return err
			}
			for _, day := range preferredDates {
				if !slices.ContainsFunc(rows, func(row db.CoachAvailability) bool {
					return row.Day.Equal(day) && (row.Status == "available" || row.Status == "consult")
				}) {
					return errPreferredDates
				}
			}
		}
		ct, err = q.CreateCoachingContract(r.Context(), db.CreateCoachingContractParams{
			PreferredDates:                 preferredDates,
			ID:                             uuid.New(),
			PlanID:                         plan.ID,
			CoachID:                        plan.CoachID,
			RequesterID:                    me.ID,
			PlanKind:                       plan.Kind,
			PlanTitle:                      plan.Title,
			DurationDays:                   plan.DurationDays,
			PriceYen:                       plan.PriceYen,
			Event:                          req.Event,
			Goal:                           req.Goal,
			CurrentRecord:                  req.CurrentRecord,
			Message:                        req.Message,
			Minor:                          minor,
			RespondBy:                      time.Now().Add(contractRespondWindow),
			VideoReviews:                   plan.VideoReviews,
			MenuUpdates:                    plan.MenuUpdates,
			ReplyFormats:                   nonNilStrings(plan.ReplyFormats),
			StartOnFirstVideo:              plan.StartOnFirstVideo,
			ServiceType:                    plan.ServiceType,
			PlanDescription:                &plan.Description,
			AdditionalConsultationPriceYen: plan.AdditionalConsultationPriceYen,
		})
		if err != nil {
			return err
		}
		if plan.ServiceType != nil && *plan.ServiceType == "in_person" {
			ct, err = q.SnapshotInPersonContract(r.Context(), ct.ID)
			if err != nil {
				return err
			}
		}
		if plan.ServiceType != nil && *plan.ServiceType == "competition_support" {
			ct, err = q.SnapshotSupportContract(r.Context(), ct.ID)
			if err != nil {
				return err
			}
		}
		if err := q.InsertContractConsent(r.Context(), db.InsertContractConsentParams{
			ContractID: ct.ID, Party: "requester", ProfileID: &me.ID, Version: contractConsentVersion,
		}); err != nil {
			return err
		}
		// 契約作成時点でコーチが申込内容を見られるため、同意記録と提供開始を同じ
		// トランザクションで記録する（国内コーチでは何もしない。本体 #1557）。
		if err := recordForeignProvisionConsent(r.Context(), q, me.ID, me.ID, plan.CoachID, plan.CoachName, plan.CoachCountryCode, "contract", ct.ID, foreignProvisionContractItems); err != nil {
			return err
		}
		// 翻訳同意の申込単位の記録も同一トランザクションで作る（同じ言語では何もしない）。
		if err := s.recordTranslationConsent(r.Context(), q, me.ID, plan.CoachID, translationConsentRef{translationRefContract, ct.ID}, req.translationConsentReq); err != nil {
			return err
		}
		return q.MarkForeignProvisionProvided(r.Context(), db.MarkForeignProvisionProvidedParams{
			RefType: "contract", RefID: ct.ID, CoachID: plan.CoachID,
		})
	})
	if errors.Is(err, errPreferredDates) {
		FieldError(w, map[string]string{"preferred_dates": "空き状況が変わりました。○か△の日を選び直してください"})
		return
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		Error(w, http.StatusConflict, "conflict", "このコーチには、返事待ちか期間中の申し込みがあります")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	s.notify(r.Context(), ct.CoachID, notifyCoaching, push.Message{
		Title: "パーソナル指導の申し込みが届きました",
		URL:   "/coach/contracts",
		Tag:   "contract-" + ct.ID.String(),
	}, 24*time.Hour)
	JSON(w, http.StatusCreated, map[string]any{"contract": s.contractJSON(ct)})
}

// contractJSON は、申し込みの中身。相手の名前などは呼ぶ側で足す。
func (s *Server) contractJSON(ct db.CoachingContract) map[string]any {
	return map[string]any{
		"preferred_dates": preferredDatesJSON(ct.PreferredDates),
		"id":              ct.ID,
		"absence_days":    ct.AbsenceDays, "absence_from": dateString(ct.AbsenceFrom), "absence_return_on": dateString(ct.AbsenceReturnOn),
		"competition_name": ct.CompetitionName, "competition_date": dateString(ct.CompetitionDate), "support_start_date": dateString(ct.SupportStartDate), "call_count": ct.CallCount, "call_minutes": ct.CallMinutes, "venue_area": ct.VenueArea, "venue_name": ct.VenueName, "session_count": ct.SessionCount, "session_minutes": ct.SessionMinutes, "travel_fee_yen": ct.TravelFeeYen, "max_participants": ct.MaxParticipants, "fulfillment_version": ct.FulfillmentVersion, "fulfillment_state": ct.FulfillmentState,
		"plan_id":                           ct.PlanID,
		"plan_kind":                         ct.PlanKind,
		"plan_title":                        ct.PlanTitle,
		"plan_description":                  ct.PlanDescription,
		"service_type":                      ct.ServiceType,
		"additional_consultation_price_yen": ct.AdditionalConsultationPriceYen,
		"duration_days":                     ct.DurationDays,
		"price_yen":                         ct.PriceYen,
		"event":                             ct.Event,
		"goal":                              ct.Goal,
		"current_record":                    ct.CurrentRecord,
		"message":                           ct.Message,
		"minor":                             ct.Minor,
		"payment_required":                  ct.PaymentRequired,
		"status":                            ct.Status,
		"respond_by":                        ct.RespondBy,
		"start_by":                          ct.StartBy,
		"suspended_at":                      ct.SuspendedAt,
		"responded_at":                      ct.RespondedAt,
		"starts_at":                         ct.StartsAt,
		"ends_at":                           ct.EndsAt,
		"created_at":                        ct.CreatedAt,
		// 旧条件に従って文章とメニューを削除した日時。
		"messages_purged_at": ct.MessagesPurgedAt,
		// 従来の API フィールド名で契約の終了時刻を返す。
		"messages_view_until": chatClosesAt(ct),
		// やりとり欄に添付された動画ファイルの削除が完了した日時。
		"videos_purged_at": ct.VideosPurgedAt,
		// 申し込んだ時点で、プランに書いてあった「何が返ってくるか」。
		"video_reviews": ct.VideoReviews,
		"menu_updates":  ct.MenuUpdates,
		"reply_formats": nonNilStrings(ct.ReplyFormats),
		// 最初の動画から数えるプランか。clock_started_at は、動画が届いて数え始めた時刻。
		"start_on_first_video": ct.StartOnFirstVideo,
		"clock_started_at":     ct.ClockStartedAt,
	}
}

func (s *Server) listMyCoachingContracts(w http.ResponseWriter, r *http.Request) {
	me, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	rows, err := s.q.ListMyCoachingContracts(r.Context(), me.ID)
	if err != nil {
		MapDBError(w, err)
		return
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		c := s.contractJSON(db.CoachingContract{
			PreferredDates: row.PreferredDates,
			ID:             row.ID, PlanID: row.PlanID, CoachID: row.CoachID, RequesterID: row.RequesterID, PlanKind: row.PlanKind,
			PlanTitle: row.PlanTitle, DurationDays: row.DurationDays, PriceYen: row.PriceYen, Event: row.Event, Goal: row.Goal,
			CurrentRecord: row.CurrentRecord, Message: row.Message, Minor: row.Minor, Status: row.Status, RespondBy: row.RespondBy,
			RespondedAt: row.RespondedAt, StartsAt: row.StartsAt, EndsAt: row.EndsAt, CreatedAt: row.CreatedAt,
			StartBy: row.StartBy, SuspendedAt: row.SuspendedAt, PaymentRequired: row.PaymentRequired, MessagesPurgedAt: row.MessagesPurgedAt, UpdatedAt: row.UpdatedAt, VideosPurgedAt: row.VideosPurgedAt, RetentionHoldAt: row.RetentionHoldAt,
			VideoReviews: row.VideoReviews, MenuUpdates: row.MenuUpdates, ReplyFormats: row.ReplyFormats,
			StartOnFirstVideo: row.StartOnFirstVideo, ClockStartedAt: row.ClockStartedAt,
			CompetitionName: row.CompetitionName, CompetitionDate: row.CompetitionDate, SupportStartDate: row.SupportStartDate, CallCount: row.CallCount, CallMinutes: row.CallMinutes, VenueArea: row.VenueArea, VenueName: row.VenueName, SessionCount: row.SessionCount, SessionMinutes: row.SessionMinutes, TravelFeeYen: row.TravelFeeYen, MaxParticipants: row.MaxParticipants, DeliveredSessionCount: row.DeliveredSessionCount, FulfillmentVersion: row.FulfillmentVersion, FulfillmentState: row.FulfillmentState,
			ServiceType: row.ServiceType, PlanDescription: row.PlanDescription, AdditionalConsultationPriceYen: row.AdditionalConsultationPriceYen,
		})
		c["coach"] = map[string]any{"id": row.CoachID, "name": row.CoachName, "photo_url": s.coachPhotoURL(row.CoachPhotoPublicID)}
		out = append(out, c)
	}
	JSON(w, http.StatusOK, map[string]any{"contracts": out})
}

func (s *Server) listCoachContracts(w http.ResponseWriter, r *http.Request) {
	coach, ok := s.approvedCoach(w, r)
	if !ok {
		return
	}
	rows, err := s.q.ListCoachContracts(r.Context(), coach.ProfileID)
	if err != nil {
		MapDBError(w, err)
		return
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		c := s.contractJSON(db.CoachingContract{
			PreferredDates: row.PreferredDates,
			ID:             row.ID, PlanID: row.PlanID, CoachID: row.CoachID, RequesterID: row.RequesterID, PlanKind: row.PlanKind,
			PlanTitle: row.PlanTitle, DurationDays: row.DurationDays, PriceYen: row.PriceYen, Event: row.Event, Goal: row.Goal,
			CurrentRecord: row.CurrentRecord, Message: row.Message, Minor: row.Minor, Status: row.Status, RespondBy: row.RespondBy,
			RespondedAt: row.RespondedAt, StartsAt: row.StartsAt, EndsAt: row.EndsAt, CreatedAt: row.CreatedAt,
			StartBy: row.StartBy, SuspendedAt: row.SuspendedAt, PaymentRequired: row.PaymentRequired, MessagesPurgedAt: row.MessagesPurgedAt, UpdatedAt: row.UpdatedAt, VideosPurgedAt: row.VideosPurgedAt, RetentionHoldAt: row.RetentionHoldAt,
			VideoReviews: row.VideoReviews, MenuUpdates: row.MenuUpdates, ReplyFormats: row.ReplyFormats,
			StartOnFirstVideo: row.StartOnFirstVideo, ClockStartedAt: row.ClockStartedAt,
			CompetitionName: row.CompetitionName, CompetitionDate: row.CompetitionDate, SupportStartDate: row.SupportStartDate, CallCount: row.CallCount, CallMinutes: row.CallMinutes, VenueArea: row.VenueArea, VenueName: row.VenueName, SessionCount: row.SessionCount, SessionMinutes: row.SessionMinutes, TravelFeeYen: row.TravelFeeYen, MaxParticipants: row.MaxParticipants, DeliveredSessionCount: row.DeliveredSessionCount, FulfillmentVersion: row.FulfillmentVersion, FulfillmentState: row.FulfillmentState,
			ServiceType: row.ServiceType, PlanDescription: row.PlanDescription, AdditionalConsultationPriceYen: row.AdditionalConsultationPriceYen,
		})
		out = append(out, c)
	}
	JSON(w, http.StatusOK, map[string]any{"contracts": out})
}

// getCoachingContract は、申し込んだ人か、そのコーチだけが見られる。
func (s *Server) getCoachingContract(w http.ResponseWriter, r *http.Request) {
	me, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	row, err := s.q.GetCoachingContractDetail(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && row.RequesterID != me.ID && row.CoachID != me.ID) {
		Error(w, http.StatusNotFound, "not_found", "見つかりませんでした")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	if row.CoachID == me.ID && !s.requireCurrentCoach(w, r, me.ID, contractCoachForbidden) {
		return
	}
	c := s.contractJSON(db.CoachingContract{
		PreferredDates: row.PreferredDates,
		ID:             row.ID, PlanID: row.PlanID, CoachID: row.CoachID, RequesterID: row.RequesterID, PlanKind: row.PlanKind,
		PlanTitle: row.PlanTitle, DurationDays: row.DurationDays, PriceYen: row.PriceYen, Event: row.Event, Goal: row.Goal,
		CurrentRecord: row.CurrentRecord, Message: row.Message, Minor: row.Minor, Status: row.Status, RespondBy: row.RespondBy,
		RespondedAt: row.RespondedAt, StartsAt: row.StartsAt, EndsAt: row.EndsAt, CreatedAt: row.CreatedAt,
		StartBy: row.StartBy, SuspendedAt: row.SuspendedAt, PaymentRequired: row.PaymentRequired, MessagesPurgedAt: row.MessagesPurgedAt, UpdatedAt: row.UpdatedAt, VideosPurgedAt: row.VideosPurgedAt, RetentionHoldAt: row.RetentionHoldAt,
		VideoReviews: row.VideoReviews, MenuUpdates: row.MenuUpdates, ReplyFormats: row.ReplyFormats,
		StartOnFirstVideo: row.StartOnFirstVideo, ClockStartedAt: row.ClockStartedAt,
		CompetitionName: row.CompetitionName, CompetitionDate: row.CompetitionDate, SupportStartDate: row.SupportStartDate, CallCount: row.CallCount, CallMinutes: row.CallMinutes, VenueArea: row.VenueArea, VenueName: row.VenueName, SessionCount: row.SessionCount, SessionMinutes: row.SessionMinutes, TravelFeeYen: row.TravelFeeYen, MaxParticipants: row.MaxParticipants, DeliveredSessionCount: row.DeliveredSessionCount, FulfillmentVersion: row.FulfillmentVersion, FulfillmentState: row.FulfillmentState,
		ServiceType: row.ServiceType, PlanDescription: row.PlanDescription, AdditionalConsultationPriceYen: row.AdditionalConsultationPriceYen,
	})
	role := "requester"
	if row.CoachID == me.ID {
		role = "coach"
	}
	c["role"] = role
	c["coach"] = map[string]any{"id": row.CoachID, "name": row.CoachName, "photo_url": s.coachPhotoURL(row.CoachPhotoPublicID)}
	// 進行中で翻訳同意の記録が無い契約への同意取得口（本体 #2023）。選手本人にだけ出す。
	c["translation_consent_prompt"] = nil
	if prompt := s.translationConsentPrompt(r.Context(), me.ID, &row.RequesterID, &row.CoachID, row.Status,
		translationConsentRef{translationRefContract, row.ID}, contractConsentRefs(row.ID)); prompt != nil {
		c["translation_consent_prompt"] = prompt
	}
	if err := s.attachPayment(r.Context(), c, row.ID); err != nil {
		MapDBError(w, err)
		return
	}
	c["rating"] = nil
	if rt, err := s.q.GetCoachingContractRating(r.Context(), row.ID); err == nil {
		c["rating"] = map[string]any{"stars": rt.Stars, "rated_at": rt.RatedAt}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		MapDBError(w, err)
		return
	}
	notificationRole := "player"
	if row.CoachID == me.ID {
		notificationRole = "coach"
	}
	w, read := s.coachingReadOnSuccess(w, r, me.ID, notificationRole, nil, "/coaching/personal/"+id.String())
	defer read()
	JSON(w, http.StatusOK, map[string]any{"contract": c})
}

func (s *Server) acceptCoachingContract(w http.ResponseWriter, r *http.Request) {
	coach, ok := s.approvedCoach(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	var req contractConsentReq
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	if fields := req.fields(); len(fields) > 0 {
		FieldError(w, fields)
		return
	}
	if !s.payoutsReady(s.refreshPayoutsEnabled(r.Context(), coach)) {
		Error(w, http.StatusUnprocessableEntity, "payouts_required", payoutsNotReadyMessage)
		return
	}
	var ct db.CoachingContract
	err := s.tx(r.Context(), func(q *db.Queries) error {
		// 同じプランの承諾が重なっても定員を超えないよう、プランの行をロックしてから数える。
		if err := q.LockContractPlan(r.Context(), id); err != nil {
			return err
		}
		var err error
		// Stripe の鍵があるときは、支払いが済んでから始まる。
		ct, err = q.AcceptCoachingContract(r.Context(), db.AcceptCoachingContractParams{
			ID: id, CoachID: coach.ProfileID, PaymentRequired: s.stripe.Configured(),
		})
		if err != nil {
			return err
		}
		return q.InsertContractConsent(r.Context(), db.InsertContractConsentParams{
			ContractID: ct.ID, Party: "coach", ProfileID: &coach.ProfileID, Version: contractConsentVersion,
		})
	})
	if errors.Is(err, pgx.ErrNoRows) {
		s.contractConflict(w, r, id, coach.ProfileID)
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	msg := push.Message{
		Title: "パーソナル指導が始まりました",
		Body:  "コーチが「" + ct.PlanTitle + "」の申し込みを承諾しました",
		URL:   "/coaching/personal/" + ct.ID.String(),
		Tag:   "contract-" + ct.ID.String(),
	}
	if ct.Status == "accepted" {
		// 始まるまでにすること（保護者の同意・お支払いと期限）は契約の画面で見せる（本体 #609）。
		msg.Title = "コーチが申し込みを承諾しました"
		msg.Body = ""
	}
	s.notify(r.Context(), ct.RequesterID, notifyCoaching, msg, 24*time.Hour)
	JSON(w, http.StatusOK, map[string]any{"contract": s.contractJSON(ct)})
}

func (s *Server) declineCoachingContract(w http.ResponseWriter, r *http.Request) {
	coach, ok := s.approvedCoach(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	ct, err := s.q.DeclineCoachingContract(r.Context(), db.DeclineCoachingContractParams{ID: id, CoachID: coach.ProfileID})
	if errors.Is(err, pgx.ErrNoRows) {
		s.contractConflict(w, r, id, coach.ProfileID)
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	s.notify(r.Context(), ct.RequesterID, notifyCoaching, push.Message{
		Title: "パーソナル指導の申し込みの結果",
		URL:   "/coaching/personal/" + ct.ID.String(),
		Tag:   "contract-" + ct.ID.String(),
	}, 24*time.Hour)
	JSON(w, http.StatusOK, map[string]any{"contract": s.contractJSON(ct)})
}

// contractConflict は、承諾・辞退できなかった理由を返す。
func (s *Server) contractConflict(w http.ResponseWriter, r *http.Request, id, coachID uuid.UUID) {
	ct, err := s.q.GetCoachingContract(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && ct.CoachID != coachID) {
		Error(w, http.StatusNotFound, "not_found", "見つかりませんでした")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	switch {
	case ct.Status != "applied":
		Error(w, http.StatusConflict, "conflict", "この申し込みは返事が済んでいます")
	case !ct.RespondBy.After(time.Now()):
		Error(w, http.StatusConflict, "conflict", "返事の期限を過ぎました")
	default:
		Error(w, http.StatusConflict, "plan_full", "このプランは同時に受ける人数の上限に届いています。プランの人数を増やすか、断ってください")
	}
}

func (s *Server) cancelCoachingContract(w http.ResponseWriter, r *http.Request) {
	me, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	ct, err := s.q.CancelCoachingContract(r.Context(), db.CancelCoachingContractParams{ID: id, RequesterID: me.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusConflict, "conflict", "返事待ちの申し込みだけ取り下げられます")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{"contract": s.contractJSON(ct)})
}

// contractCloseNoticeBody は、期間が終わる3日前の知らせの本文。通知の本文を空にする原則の例外（本体 #609）。
const contractCloseNoticeBody = "終了後は新しいメッセージを送れません。対象の文章とメニューは履歴で閲覧・ダウンロードできます。"

// closeCoachingContracts は、返事のないまま48時間たった申し込み、保護者が72時間同意しなかったもの、
// 期間が終わったものを閉じる。
func (s *Server) closeCoachingContracts(ctx context.Context) (expired, ended int, err error) {
	ex, err := s.q.ExpireCoachingApplications(ctx)
	if err != nil {
		return 0, 0, err
	}
	starts, err := s.q.ExpireCoachingStarts(ctx)
	if err != nil {
		return len(ex), 0, err
	}
	for _, ct := range starts {
		// 理由（同意なし・支払いなし・両方）は契約の画面では「期限が過ぎました」としか見えないので、
		// 本文の1行を残す（本体 #609 の停止条件）。
		body := "72時間のうちに保護者の同意がありませんでした"
		switch {
		case ct.Minor && ct.PaymentRequired:
			body = "72時間のうちに保護者の同意とお支払いがありませんでした"
		case ct.PaymentRequired:
			body = "72時間のうちにお支払いがありませんでした"
		}
		msg := push.Message{Title: "パーソナル指導は始まりませんでした", Body: body, Tag: "contract-" + ct.ID.String()}
		msg.URL = "/coaching/personal/" + ct.ID.String()
		s.notify(ctx, ct.RequesterID, notifyCoaching, msg, 24*time.Hour)
		msg.URL = "/coach"
		s.notify(ctx, ct.CoachID, notifyCoaching, msg, 24*time.Hour)
	}
	for _, ct := range ex {
		s.notify(ctx, ct.RequesterID, notifyCoaching, push.Message{
			Title: "パーソナル指導の申し込みの期限が過ぎました",
			URL:   "/coaching/personal/" + ct.ID.String(),
			Tag:   "contract-" + ct.ID.String(),
		}, 24*time.Hour)
	}
	// 終わる3日前に、文章とメニューのダウンロードを案内する（保護者はダウンロードできないので送らない）。
	// 本文はダウンロードの案内1行だけにし、プラン名・終了日時は契約の画面で見せる（本体 #609）。
	notices, err := s.q.ClaimContractCloseNotices(ctx)
	if err != nil {
		return len(ex) + len(starts), 0, err
	}
	for _, ct := range notices {
		msg := push.Message{Title: "パーソナル指導の期間がもうすぐ終わります", Body: contractCloseNoticeBody, Tag: "contract-close-" + ct.ID.String()}
		msg.URL = "/coaching/personal/" + ct.ID.String()
		s.notify(ctx, ct.RequesterID, notifyCoaching, msg, 24*time.Hour)
		msg.URL = "/coach"
		s.notify(ctx, ct.CoachID, notifyCoaching, msg, 24*time.Hour)
	}
	en, err := s.q.EndCoachingContracts(ctx)
	if err != nil {
		return len(ex) + len(starts), 0, err
	}
	for _, ct := range en {
		msg := push.Message{Title: "パーソナル指導の期間が終わりました", Body: "「" + ct.PlanTitle + "」の期間が終わりました。対象の文章とメニューは履歴から見返せます。選手は動画の保持期限と操作を注文画面で確認できます。", Tag: "contract-" + ct.ID.String()}
		msg.URL = "/coaching/personal/" + ct.ID.String()
		s.notify(ctx, ct.RequesterID, notifyCoaching, msg, 24*time.Hour)
		msg.URL = "/coach"
		s.notify(ctx, ct.CoachID, notifyCoaching, msg, 24*time.Hour)
	}
	return len(ex) + len(starts), len(en), nil
}

// tx は、fn を1つのトランザクションで行う。fn がエラーを返したら巻き戻す。
func (s *Server) tx(ctx context.Context, fn func(q *db.Queries) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := fn(s.q.WithTx(tx)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// txRaw は tx と同じだが、生の SQL（集計など）も同じトランザクションで実行できるよう tx も渡す。
func (s *Server) txRaw(ctx context.Context, fn func(q *db.Queries, tx pgx.Tx) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := fn(s.q.WithTx(tx), tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
