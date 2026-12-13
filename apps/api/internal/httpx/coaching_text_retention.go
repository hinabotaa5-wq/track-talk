package httpx

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/hinata/track-talk/apps/api/internal/db"
)

func (s *Server) endedTextVisible(ctx context.Context, policy string, endedAt *time.Time) (bool, error) {
	if policy == "until_withdrawal" {
		return true, nil
	}
	if endedAt == nil {
		return false, nil
	}
	startedAt, err := s.q.TextRetentionTransitionStartedAt(ctx)
	return !endedAt.Before(startedAt.AddDate(0, 0, -30)), err
}

func (s *Server) coachingTextExportAllowed(ctx context.Context, ct db.CoachingContract, role string) (bool, error) {
	switch role {
	case "requester":
		return true, nil
	case "coach":
		_, country, err := coachDisplayNameFor(ctx, s.q, ct.CoachID)
		return err == nil && !isForeignCoach(country), err
	default:
		return false, nil
	}
}

func (s *Server) listArchivedContractTextHistory(w http.ResponseWriter, r *http.Request) {
	me, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	rows, err := s.q.ListArchivedContractTextHistory(r.Context(), me.ID)
	if err != nil {
		MapDBError(w, err)
		return
	}
	if rows == nil {
		rows = []db.ListArchivedContractTextHistoryRow{}
	}
	w.Header().Set("Cache-Control", "no-store")
	JSON(w, http.StatusOK, map[string]any{"contracts": rows})
}

func (s *Server) getArchivedContractTextHistory(w http.ResponseWriter, r *http.Request) {
	me, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	h, err := s.q.GetArchivedContractTextHistory(r.Context(), db.GetArchivedContractTextHistoryParams{ID: id, RequesterID: me.ID})
	if err != nil {
		MapDBError(w, err)
		return
	}
	visible, err := s.endedTextVisible(r.Context(), h.TextRetentionPolicy, &h.EndsAt)
	if err != nil {
		MapDBError(w, err)
		return
	}
	messages := json.RawMessage("[]")
	if visible {
		messages = json.RawMessage(h.Messages)
	}
	eligible, err := s.contractTextConsultations(r.Context(), id, h.RequesterID, &h.EndsAt, true, "requester")
	if err != nil {
		MapDBError(w, err)
		return
	}
	consultations := make([]map[string]any, 0, len(eligible))
	for _, c := range eligible {
		consultations = append(consultations, s.consultationTextJSON(c, "requester"))
	}
	s.withConsultationTranslations(r.Context(), eligible, consultations)
	if string(messages) == "[]" && len(consultations) == 0 {
		Error(w, http.StatusNotFound, "not_found", "見つかりませんでした")
		return
	}
	if r.URL.Query().Get("format") == "text" {
		var archived []struct {
			SenderRole string          `json:"sender_role"`
			Body       string          `json:"body"`
			Menu       json.RawMessage `json:"menu"`
			CreatedAt  time.Time       `json:"created_at"`
		}
		if err := json.Unmarshal(messages, &archived); err != nil {
			MapDBError(w, err)
			return
		}
		exported := make([]db.CoachingMessage, 0, len(archived))
		for _, m := range archived {
			if string(m.Menu) == "null" {
				m.Menu = nil
			}
			exported = append(exported, db.CoachingMessage{
				SenderRole: m.SenderRole, Body: m.Body, Menu: m.Menu, CreatedAt: m.CreatedAt,
			})
		}
		for _, c := range eligible {
			exported = appendConsultationText(exported, c)
		}
		writeCoachingTextExport(w, r, h.ID, h.PlanTitle, &h.EndsAt, exported)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	JSON(w, http.StatusOK, map[string]any{"id": h.ID, "plan_title": h.PlanTitle, "ends_at": h.EndsAt, "messages": messages, "consultations": consultations})
}

func appendConsultationText(messages []db.CoachingMessage, c db.CoachingConsultation) []db.CoachingMessage {
	if c.Question != "" {
		messages = append(messages, db.CoachingMessage{Body: c.Question, SenderRole: "requester", CreatedAt: c.CreatedAt})
	}
	if c.Answer != "" && c.AnsweredAt != nil {
		messages = append(messages, db.CoachingMessage{Body: c.Answer, SenderRole: "coach", CreatedAt: *c.AnsweredAt})
	}
	if c.ClarifyBody != nil && c.ClarifyRequestedAt != nil {
		messages = append(messages, db.CoachingMessage{Body: *c.ClarifyBody, SenderRole: "requester", CreatedAt: *c.ClarifyRequestedAt})
	}
	if c.Clarification != nil && c.ClarifiedAt != nil {
		messages = append(messages, db.CoachingMessage{Body: *c.Clarification, SenderRole: "coach", CreatedAt: *c.ClarifiedAt})
	}
	return messages
}

func (s *Server) consultationTextJSON(c db.CoachingConsultation, role string) map[string]any {
	c.VideoPublicID = nil
	c.AnswerVideoPublicID = nil
	return s.consultationJSONFor(c, role)
}

func (s *Server) contractTextConsultations(ctx context.Context, id, requesterID uuid.UUID, endedAt *time.Time, ended bool, role string) ([]db.CoachingConsultation, error) {
	rows, err := s.q.ListRoomConsultations(ctx, db.ListRoomConsultationsParams{ContractID: &id})
	if err != nil {
		return nil, err
	}
	eligible := rows[:0]
	for _, c := range rows {
		if c.RequesterID == nil || *c.RequesterID != requesterID || c.HiddenAt != nil || c.PurgedAt != nil || !consultationReachedCoach(c) {
			continue
		}
		if role == "coach" && c.CoachID == nil {
			continue
		}
		if ended {
			visible, err := s.endedTextVisible(ctx, c.TextRetentionPolicy, endedAt)
			if err != nil {
				return nil, err
			}
			if !visible {
				continue
			}
		}
		eligible = append(eligible, c)
	}
	return eligible, nil
}

func (s *Server) getTextRetentionConsentDeadline(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	affected, err := s.q.HasCoachingTextRetentionConsentTarget(r.Context(), p.ID)
	if err != nil {
		MapDBError(w, err)
		return
	}
	var deadline *time.Time
	if affected {
		startedAt, err := s.q.TextRetentionTransitionStartedAt(r.Context())
		if err != nil {
			MapDBError(w, err)
			return
		}
		at := startedAt.AddDate(0, 0, 30)
		deadline = &at
	}
	JSON(w, http.StatusOK, map[string]any{"deadline": deadline})
}
