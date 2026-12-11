package httpx

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/push"
	"github.com/jackc/pgx/v5"
)

// 運営のパーソナル指導の画面。契約の一覧には会話の中身を出さない。
// 会話は、その契約のやりとり欄に通報があるときだけ、通報を指定して開ける。開くたびに記録を残す。

// notifyAdminsMinorReport は、18歳未満が絡むやりとり欄の通報を、運営にすぐ知らせる。中身は載せない。
func (s *Server) notifyAdminsMinorReport(ctx context.Context) {
	ids, err := s.q.ListAdminProfileIDs(ctx)
	if err != nil {
		return
	}
	for _, id := range ids {
		s.notify(ctx, id, notifyImportant, push.Message{
			Title: "18歳未満のパーソナル指導に通報",
			URL:   "/admin",
			Tag:   "coaching-minor-report",
		}, 24*time.Hour)
	}
}

func (s *Server) adminListCoachingContracts(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	rows, err := s.q.AdminListCoachingContracts(r.Context())
	if err != nil {
		MapDBError(w, err)
		return
	}
	blocked, err := s.q.ListCoachingBlockedAccounts(r.Context())
	if err != nil {
		MapDBError(w, err)
		return
	}
	if rows == nil {
		rows = []db.AdminListCoachingContractsRow{}
	}
	if blocked == nil {
		blocked = []db.ListCoachingBlockedAccountsRow{}
	}
	JSON(w, http.StatusOK, map[string]any{"contracts": rows, "blocked_accounts": blocked})
}

// adminOpenCoachingContract は、通報のある契約の会話を開く。report にその契約のやりとり欄への通報の ID が要る。
func (s *Server) adminOpenCoachingContract(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	reportID, err := uuid.Parse(r.URL.Query().Get("report"))
	if err != nil {
		Error(w, http.StatusForbidden, "report_required", "通報があるときだけ開けます")
		return
	}
	reported, err := s.q.CoachingReportOnContract(r.Context(), db.CoachingReportOnContractParams{ReportID: reportID, ContractID: id})
	if err != nil {
		MapDBError(w, err)
		return
	}
	if !reported {
		Error(w, http.StatusForbidden, "report_required", "通報があるときだけ開けます")
		return
	}
	row, err := s.q.GetCoachingContractDetail(r.Context(), id)
	if err != nil {
		MapDBError(w, err)
		return
	}
	// 記録が残せないときは開かない。
	if err := s.q.InsertCoachingAccessLog(r.Context(), db.InsertCoachingAccessLogParams{
		ID: uuid.New(), AdminID: admin.ID, ContractID: id, ReportID: reportID,
	}); err != nil {
		MapDBError(w, err)
		return
	}
	msgs, err := s.q.ListCoachingMessages(r.Context(), id)
	if err != nil {
		MapDBError(w, err)
		return
	}
	logs, err := s.q.ListCoachingAccessLogs(r.Context(), id)
	if err != nil {
		MapDBError(w, err)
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
		CompetitionName: row.CompetitionName, CompetitionDate: row.CompetitionDate, SupportStartDate: row.SupportStartDate, CallCount: row.CallCount, CallMinutes: row.CallMinutes, FulfillmentVersion: row.FulfillmentVersion, FulfillmentState: row.FulfillmentState,
		ServiceType: row.ServiceType, PlanDescription: row.PlanDescription, AdditionalConsultationPriceYen: row.AdditionalConsultationPriceYen,
	})
	c["coach"] = map[string]any{"id": row.CoachID, "name": row.CoachName, "photo_url": s.coachPhotoURL(row.CoachPhotoPublicID)}
	// 運営画面では選手をユーザーIDで識別する（本体 #1577）。コーチ・選手本人・保護者向けには出さない。
	c["requester_id"] = row.RequesterID
	out := make([]map[string]any, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, withoutPurgedVideo(s.coachingMessageJSON(m, uuid.Nil, "admin"), row.VideosPurgedAt != nil))
	}
	if logs == nil {
		logs = []db.ListCoachingAccessLogsRow{}
	}
	var support any
	if row.FulfillmentVersion == 1 {
		ct, e := s.q.GetCoachingContract(r.Context(), id)
		if e != nil {
			MapDBError(w, e)
			return
		}
		support, e = s.supportJSON(r.Context(), s.q, ct)
		if e != nil {
			MapDBError(w, e)
			return
		}
	}
	JSON(w, http.StatusOK, map[string]any{"contract": c, "messages": out, "access_logs": logs, "support": support})
}

func (s *Server) adminSuspendCoachingContract(w http.ResponseWriter, r *http.Request) {
	s.adminSetCoachingContract(w, r, true)
}

func (s *Server) adminResumeCoachingContract(w http.ResponseWriter, r *http.Request) {
	s.adminSetCoachingContract(w, r, false)
}

// adminSetCoachingContract は、期間中のやりとりを止めるか、止めていたものを再開する。両方に知らせる。
func (s *Server) adminSetCoachingContract(w http.ResponseWriter, r *http.Request, suspend bool) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	var ct db.CoachingContract
	msg := push.Message{Title: "パーソナル指導のやりとりを再開しました", Body: "止めていた日数の分、期間を延ばしました"}
	action := "coaching_contract.resume"
	if suspend {
		msg = push.Message{Title: "パーソナル指導のやりとりを止めました", Body: "運営が確認しています。終わるまで送れません"}
		action = "coaching_contract.suspend"
	}
	// 変更前の読み取り（行ロック）・変更・履歴を1つのトランザクションにする（本体 #1379）。
	// 契約が無いときは、以前と同じく変更できなかった扱い（409）にする。
	tx, err := s.pool.Begin(r.Context())
	if err != nil {
		MapDBError(w, err)
		return
	}
	defer tx.Rollback(r.Context())
	q := s.q.WithTx(tx)
	before, err := q.LockCoachingContract(r.Context(), id)
	if err == nil {
		if suspend {
			ct, err = q.SuspendCoachingContract(r.Context(), id)
		} else {
			ct, err = q.ResumeCoachingContract(r.Context(), id)
		}
	}
	if err == nil {
		err = recordAdminAction(r.Context(), q, r, admin.ID, action, "coaching_contract", id, contractAuditState(before), contractAuditState(ct))
	}
	if err == nil {
		err = tx.Commit(r.Context())
	}
	if errors.Is(err, pgx.ErrNoRows) {
		if suspend {
			Error(w, http.StatusConflict, "conflict", "期間中のものだけ止められます")
		} else {
			Error(w, http.StatusConflict, "conflict", "止めているものだけ再開できます")
		}
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	msg.Tag = "contract-" + ct.ID.String()
	msg.URL = "/coaching/personal/" + ct.ID.String()
	s.notify(r.Context(), ct.RequesterID, notifyImportant, msg, 24*time.Hour)
	s.notify(r.Context(), ct.CoachID, notifyImportant, msg, 24*time.Hour)
	JSON(w, http.StatusOK, map[string]any{"contract": s.contractJSON(ct)})
}
