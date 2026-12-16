package httpx

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/commerce"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/push"
	"github.com/jackc/pgx/v5"
)

// A14 (CM-08): 健康情報フィルタの実経路接続。
//   - 判定は既存 commerce.ScanHealthText そのまま。語彙・閾値は発明しない (B10)。
//   - 検知時は原文を保存・ログ出力せず、マスキング後テキストだけを
//     審査キュー (health_review_items) と元の保存先の両方に残す。
//   - 隔離の対象は原文。マスキング後テキストの共有は審査前でも行うが、
//     翻訳へ渡すのもマスキング後のみで、コーチへの通知は審査解除まで送らない。
//     割当・期限など既存 JP 経路の進行は壊さない (推奨判断。B10 の基準確定時に再判定)。
//   - 審査判断は運営のみ。停止・返金はフィルタ単独では決めず、運営の
//     stop_and_refund 判断で返金要求として記録する (実行は A12)。

type healthDetection struct {
	Field string   `json:"field"`
	Terms []string `json:"terms"`
}

type healthScanOutcome struct {
	Level      commerce.FilterLevel
	RedCount   int
	YellowHits int
	MaskedText string
	Detections []healthDetection
}

// scanHealthFields masks every field and aggregates the verdict. The
// returned masked fields are what may be stored; originals never persist.
func scanHealthFields(fields map[string]*string) healthScanOutcome {
	out := healthScanOutcome{Level: commerce.FilterClear}
	var masked []string
	names := []string{"question", "body", "focus_note", "body_condition", "subject_description", "title", "pb", "goal_time", "wind_speed", "race_time"}
	seen := map[string]bool{}
	for _, name := range names {
		seen[name] = true
	}
	var extra []string
	for name := range fields {
		if !seen[name] {
			extra = append(extra, name)
		}
	}
	sort.Strings(extra)
	for _, name := range append(names, extra...) {
		ptr, ok := fields[name]
		if !ok || ptr == nil || *ptr == "" {
			continue
		}
		scan := commerce.ScanHealthText(*ptr)
		*ptr = scan.MaskedText
		if scan.Level != commerce.FilterClear {
			out.Detections = append(out.Detections, healthDetection{Field: name, Terms: scan.Terms})
			masked = append(masked, name+": "+scan.MaskedText)
			out.RedCount += scan.RedCount
			out.YellowHits += scan.YellowHits
			if scan.Level == commerce.FilterRed {
				out.Level = commerce.FilterRed
			} else if out.Level != commerce.FilterRed {
				out.Level = commerce.FilterYellow
			}
		}
	}
	out.MaskedText = strings.Join(masked, "\n")
	return out
}

func (o healthScanOutcome) detected() bool { return o.Level != commerce.FilterClear }

// scanHealthTextField masks one free-text field in place.
func scanHealthTextField(name string, ptr *string) healthScanOutcome {
	return scanHealthFields(map[string]*string{name: ptr})
}

// mergeHealthOutcomes combines per-field outcomes into one queue verdict.
func mergeHealthOutcomes(outcomes ...healthScanOutcome) healthScanOutcome {
	out := healthScanOutcome{Level: commerce.FilterClear}
	var masked []string
	for _, o := range outcomes {
		if !o.detected() {
			continue
		}
		out.Detections = append(out.Detections, o.Detections...)
		masked = append(masked, o.MaskedText)
		out.RedCount += o.RedCount
		out.YellowHits += o.YellowHits
		if o.Level == commerce.FilterRed {
			out.Level = commerce.FilterRed
		} else if out.Level != commerce.FilterRed {
			out.Level = commerce.FilterYellow
		}
	}
	out.MaskedText = strings.Join(masked, "\n")
	return out
}

// scanPremiumHealth masks premium group/video free text in place.
func scanPremiumHealth(groups []premiumGroup, pb, goalTime *string) healthScanOutcome {
	return scanPremiumHealthMode(groups, pb, goalTime, true)
}

// detectPremiumHealth reports detections without mutating the text (#1891).
func detectPremiumHealth(groups []premiumGroup, pb, goalTime *string) healthScanOutcome {
	return scanPremiumHealthMode(groups, pb, goalTime, false)
}

func scanPremiumHealthMode(groups []premiumGroup, pb, goalTime *string, mask bool) healthScanOutcome {
	scan := scanHealthFields
	if !mask {
		scan = detectHealthFields
	}
	outcomes := []healthScanOutcome{
		scan(map[string]*string{"pb": pb, "goal_time": goalTime}),
	}
	for gi := range groups {
		g := &groups[gi]
		outcomes = append(outcomes, scan(map[string]*string{
			fmt.Sprintf("groups.%d.title", gi):      &g.title,
			fmt.Sprintf("groups.%d.focus_note", gi): g.focusNote,
		}))
		for vi := range g.videos {
			v := &g.videos[vi]
			prefix := fmt.Sprintf("groups.%d.videos.%d.", gi, vi)
			outcomes = append(outcomes, scan(map[string]*string{
				prefix + "subject_description": v.subjectDescription,
				prefix + "race_time":           v.raceTime,
				prefix + "wind_speed":          v.windSpeed,
				prefix + "body_condition":      v.bodyCondition,
			}))
		}
	}
	return mergeHealthOutcomes(outcomes...)
}

// detectHealthFields reports detections without mutating the fields (#1891:
// application text is rewritten by the author, not masked and stored).
func detectHealthFields(fields map[string]*string) healthScanOutcome {
	copies := make(map[string]*string, len(fields))
	for name, ptr := range fields {
		if ptr == nil {
			continue
		}
		v := *ptr
		copies[name] = &v
	}
	return scanHealthFields(copies)
}

// writeHealthDetectedError rejects an application whose text contains
// detected health terms, naming the field and terms for the author (#1891).
func writeHealthDetectedError(w http.ResponseWriter, outcome healthScanOutcome) {
	JSON(w, http.StatusBadRequest, map[string]any{"error": map[string]any{
		"code":       "health_information_detected",
		"message":    "医療情報は書かないでください。修正してください。",
		"detections": outcome.Detections,
	}})
}

type healthCheckReq struct {
	Fields []struct {
		Field string `json:"field"`
		Text  string `json:"text"`
	} `json:"fields"`
}

// healthCheck is the pre-confirmation check (#1891): it stores and logs
// nothing and returns per-field detections so the form can show the field
// and the matched terms before the confirmation screen.
func (s *Server) healthCheck(w http.ResponseWriter, r *http.Request) {
	var req healthCheckReq
	if err := DecodeJSON(r, &req); err != nil || len(req.Fields) == 0 || len(req.Fields) > 64 {
		FieldError(w, map[string]string{"fields": "入力内容を確認してください"})
		return
	}
	detections := []healthDetection{}
	for _, f := range req.Fields {
		if f.Field == "" || len(f.Field) > 128 || len([]rune(f.Text)) > 4000 {
			FieldError(w, map[string]string{"fields": "入力内容を確認してください"})
			return
		}
		scan := commerce.ScanHealthText(f.Text)
		if scan.Level != commerce.FilterClear {
			detections = append(detections, healthDetection{Field: f.Field, Terms: scan.Terms})
		}
	}
	JSON(w, http.StatusOK, map[string]any{"detections": detections})
}

// quarantineHealthText records a detected submission in the review queue.
// Only masked text is stored. Clear text records nothing.
func quarantineHealthText(ctx context.Context, q *db.Queries, sourceKind, sourceID, orderID string, authorID uuid.UUID, outcome healthScanOutcome, uploadedAt time.Time) (db.HealthReviewItem, error) {
	if !outcome.detected() {
		return db.HealthReviewItem{}, nil
	}
	var orderPtr *string
	if orderID != "" {
		orderPtr = &orderID
	}
	return q.InsertHealthReviewItem(ctx, db.InsertHealthReviewItemParams{
		ID: uuid.New(), SourceKind: sourceKind, SourceID: sourceID, OrderID: orderPtr,
		AuthorID: authorID, Level: string(outcome.Level),
		RedCount: int32(outcome.RedCount), YellowCount: int32(outcome.YellowHits),
		MaskedText: outcome.MaskedText, UploadedAt: uploadedAt,
		ReviewDeadlineAt: uploadedAt.Add(commerce.ReviewDeadline),
	})
}

// notifyAdminsHealthReview tells operators a review item arrived.
// The content is never included.
func (s *Server) notifyAdminsHealthReview(ctx context.Context, level commerce.FilterLevel) {
	ids, err := s.q.ListAdminProfileIDs(ctx)
	if err != nil {
		return
	}
	msg := push.Message{
		Title: "健康情報の審査待ちがあります",
		Body:  "審査キューを開いて確認してください（" + string(level) + "）",
		URL:   "/admin/coaching/health-review",
		Tag:   "health-review",
	}
	for _, id := range ids {
		s.notify(ctx, id, notifyImportant, msg, 7*24*time.Hour)
	}
}

func healthReviewItemJSON(item db.HealthReviewItem, now time.Time) map[string]any {
	quarantine := commerce.QuarantineReleased
	if item.Status == "quarantined" {
		quarantine = commerce.Quarantined
	}
	sub := commerce.Submission{
		ID: item.ID.String(), UploadedAt: item.UploadedAt,
		Quarantine: quarantine,
		Scan:       commerce.ScanResult{Level: commerce.FilterLevel(item.Level), MaskedText: item.MaskedText},
	}
	return map[string]any{
		"id": item.ID, "source_kind": item.SourceKind, "source_id": item.SourceID,
		"order_id": item.OrderID, "author_id": item.AuthorID, "level": item.Level,
		"red_count": item.RedCount, "yellow_count": item.YellowCount,
		"masked_text": item.MaskedText, "status": item.Status,
		"refund_state": item.RefundState, "uploaded_at": item.UploadedAt,
		"review_deadline_at": item.ReviewDeadlineAt,
		"review_expired":     sub.ReviewExpired(now),
		"auto_refund_due":    sub.AutoRefundDue(now),
		"decided_by":         item.DecidedBy, "decided_at": item.DecidedAt,
		"decision": item.Decision,
	}
}

func (s *Server) adminHealthReviewQueue(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	var rows []db.HealthReviewItem
	var err error
	if r.URL.Query().Get("all") == "1" {
		rows, err = s.q.ListHealthReviewItems(r.Context())
	} else {
		rows, err = s.q.ListHealthReviewQueue(r.Context())
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	now := time.Now()
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		out = append(out, healthReviewItemJSON(row, now))
	}
	JSON(w, http.StatusOK, map[string]any{"items": out})
}

type healthReviewDecideReq struct {
	Decision string `json:"decision"`
}

// adminDecideHealthReview records the operator's final judgment.
// release_masked / release_as_is lift the quarantine; stop_and_refund
// keeps the material quarantined, requests a refund (executed by A12)
// and leaves deletion to the purge endpoint / account deletion cascade.
func (s *Server) adminDecideHealthReview(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	var req healthReviewDecideReq
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	decision := commerce.ReviewDecision(req.Decision)
	var status, refundState string
	switch decision {
	case commerce.ReleaseMasked:
		status, refundState = "released_masked", "none"
	case commerce.ReleaseAsIs:
		status, refundState = "released_as_is", "none"
	case commerce.StopAndRefund:
		status, refundState = "stop_and_refund", "requested"
	default:
		FieldError(w, map[string]string{"decision": "審査判断を選んでください"})
		return
	}
	var item db.HealthReviewItem
	err := s.tx(r.Context(), func(q *db.Queries) error {
		current, err := q.GetHealthReviewItem(r.Context(), id)
		if err != nil {
			return err
		}
		// Domain guard: only an operator may decide a quarantined item.
		sub, err := commerce.NewSubmission(current.ID.String(),
			derefString(current.OrderID), current.SourceID, current.UploadedAt,
			commerce.ScanResult{Level: commerce.FilterLevel(current.Level), MaskedText: current.MaskedText})
		if err != nil {
			// order_id may be empty for chat items; the guard only needs
			// a non-empty placeholder to validate the transition.
			sub, err = commerce.NewSubmission(current.ID.String(), current.SourceID,
				current.SourceID, current.UploadedAt,
				commerce.ScanResult{Level: commerce.FilterLevel(current.Level), MaskedText: current.MaskedText})
			if err != nil {
				return err
			}
		}
		if current.Status != "quarantined" {
			sub.Quarantine = commerce.QuarantineReleased
		}
		if _, err := sub.ApplyReview(decision, commerce.Record{
			ID: uuid.NewString(), IdempotencyKey: "health-review:" + id.String(),
			ReasonCode: string(decision), ActorKind: commerce.ActorOperator,
			ActorID: admin.ID.String(), At: time.Now(),
		}); err != nil {
			return err
		}
		item, err = q.DecideHealthReviewItem(r.Context(), db.DecideHealthReviewItemParams{
			Status: status, Decision: req.Decision, RefundState: refundState,
			DecidedBy: admin.ID, DecidedAt: time.Now(), ID: id,
		})
		if err != nil {
			return err
		}
		return recordAdminAction(r.Context(), q, r, admin.ID, "health_review.decide",
			"health_review_item", item.ID,
			map[string]any{"status": current.Status, "level": current.Level},
			map[string]any{"status": item.Status, "decision": req.Decision, "refund_state": refundState})
	})
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusNotFound, "not_found", "審査項目が見つかりません")
		return
	}
	if errors.Is(err, commerce.ErrConflict) {
		Error(w, http.StatusConflict, "already_decided", "審査済みです")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	// Tell the author the review finished, without any content.
	s.notify(r.Context(), item.AuthorID, notifyImportant, push.Message{
		Title: "内容確認が終わりました",
		Body:  "TrackTalk を開いて確認してください",
		URL:   "/me",
		Tag:   "health-review-decided-" + item.ID.String(),
	}, 7*24*time.Hour)
	JSON(w, http.StatusOK, map[string]any{"item": healthReviewItemJSON(item, time.Now())})
}

// adminPurgeHealthReview propagates deletion to the review queue: even
// the masked text is erased, leaving only the status record.
func (s *Server) adminPurgeHealthReview(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	var item db.HealthReviewItem
	err := s.tx(r.Context(), func(q *db.Queries) error {
		var err error
		item, err = q.PurgeHealthReviewItem(r.Context(), id)
		if err != nil {
			return err
		}
		return recordAdminAction(r.Context(), q, r, admin.ID, "health_review.purge",
			"health_review_item", item.ID, nil,
			map[string]any{"status": item.Status})
	})
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusNotFound, "not_found", "審査項目が見つかりません")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{"item": healthReviewItemJSON(item, time.Now())})
}

// --- Separate health consent (collection / sharing) ---

const (
	healthCollectionConsentKind = "health_collection"
	healthSharingConsentKind    = "health_sharing"
)

type healthConsentReq struct {
	Collection bool   `json:"collection"`
	Sharing    bool   `json:"sharing"`
	Language   string `json:"language"`
}

// myHealthConsent records collection and sharing as separate consent-log
// kinds, distinct from the terms/privacy/CHDPP kinds. The document
// version is the existing consumer-health-data policy version; no new
// legal text is drafted here.
func (s *Server) myHealthConsent(w http.ResponseWriter, r *http.Request) {
	profile, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	var req healthConsentReq
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	if req.Language != "ja" && req.Language != "en" {
		req.Language = "ja"
	}
	result := "consented"
	err := s.tx(r.Context(), func(q *db.Queries) error {
		for _, entry := range []struct {
			kind    string
			granted bool
		}{{healthCollectionConsentKind, req.Collection}, {healthSharingConsentKind, req.Sharing}} {
			if !entry.granted {
				continue
			}
			if err := q.RecordConsentLog(r.Context(), db.RecordConsentLogParams{
				UserID: profile.ID, Kind: entry.kind, Version: usCHDPPVersion,
				Language: &req.Language, JudgmentResult: &result,
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		MapDBError(w, err)
		return
	}
	s.writeHealthConsent(w, r, profile.ID)
}

func (s *Server) getMyHealthConsent(w http.ResponseWriter, r *http.Request) {
	profile, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	s.writeHealthConsent(w, r, profile.ID)
}

func (s *Server) writeHealthConsent(w http.ResponseWriter, r *http.Request, userID uuid.UUID) {
	consent, err := s.healthConsentOf(r.Context(), userID)
	if err != nil {
		MapDBError(w, err)
		return
	}
	now := time.Now()
	JSON(w, http.StatusOK, map[string]any{
		"collection_granted":   consent.CollectionGranted,
		"sharing_granted":      consent.SharingGranted,
		"version":              consent.Version,
		"granted_at":           consent.GrantedAt,
		"can_collect":          consent.CanCollect(now),
		"can_share":            consent.CanShare(now),
		"needs_reacquisition":  consent.NeedsReacquisition(now),
		"deterrence_notice":    commerce.DeterrenceNotice,
		"deterrence_notice_en": commerce.DeterrenceNoticeEN,
	})
}

func (s *Server) healthConsentOf(ctx context.Context, userID uuid.UUID) (commerce.HealthConsent, error) {
	var consent commerce.HealthConsent
	for _, entry := range []struct {
		kind string
		set  func(time.Time, string)
	}{
		{healthCollectionConsentKind, func(at time.Time, v string) {
			consent.CollectionGranted = true
			consent.GrantedAt = at
			consent.Version = v
		}},
		{healthSharingConsentKind, func(at time.Time, v string) {
			consent.SharingGranted = true
			if consent.GrantedAt.IsZero() || at.Before(consent.GrantedAt) {
				consent.GrantedAt = at
			}
			if consent.Version == "" {
				consent.Version = v
			}
		}},
	} {
		latest, err := s.q.LatestConsentLog(ctx, db.LatestConsentLogParams{
			UserID: userID, Kind: entry.kind,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return consent, err
		}
		entry.set(latest.ConsentedAt, latest.Version)
	}
	return consent, nil
}
