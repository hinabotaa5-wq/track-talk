package httpx

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/commerce"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/jackc/pgx/v5"
)

type healthDetection struct {
	Field string   `json:"field"`
	Terms []string `json:"terms"`
}

type healthScanOutcome struct {
	Level      commerce.FilterLevel
	RedCount   int
	YellowHits int
	Detections []healthDetection
}

// scanHealthFields masks every field and aggregates the verdict. The
// returned masked fields are what may be stored; originals never persist.
func scanHealthFields(fields map[string]*string) healthScanOutcome {
	out := healthScanOutcome{Level: commerce.FilterClear}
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
			out.RedCount += scan.RedCount
			out.YellowHits += scan.YellowHits
			if scan.Level == commerce.FilterRed {
				out.Level = commerce.FilterRed
			} else if out.Level != commerce.FilterRed {
				out.Level = commerce.FilterYellow
			}
		}
	}
	return out
}

func (o healthScanOutcome) detected() bool { return o.Level != commerce.FilterClear }

// scanHealthTextField masks one free-text field in place.
func scanHealthTextField(name string, ptr *string) healthScanOutcome {
	return scanHealthFields(map[string]*string{name: ptr})
}

// mergeHealthOutcomes combines per-field outcomes into one verdict.
func mergeHealthOutcomes(outcomes ...healthScanOutcome) healthScanOutcome {
	out := healthScanOutcome{Level: commerce.FilterClear}
	for _, o := range outcomes {
		if !o.detected() {
			continue
		}
		out.Detections = append(out.Detections, o.Detections...)
		out.RedCount += o.RedCount
		out.YellowHits += o.YellowHits
		if o.Level == commerce.FilterRed {
			out.Level = commerce.FilterRed
		} else if out.Level != commerce.FilterRed {
			out.Level = commerce.FilterYellow
		}
	}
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
	// 動画単位（本体 #2285）：内部のグループ行は動画1本分。検知の欄名は videos.{i}.* で返す。
	for gi := range groups {
		g := &groups[gi]
		outcomes = append(outcomes, scan(map[string]*string{
			fmt.Sprintf("videos.%d.note", gi): g.focusNote,
		}))
		for vi := range g.videos {
			v := &g.videos[vi]
			_ = vi
			prefix := fmt.Sprintf("videos.%d.", gi)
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
