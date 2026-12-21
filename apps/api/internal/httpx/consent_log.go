package httpx

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/consentlog"
	"github.com/hinata/track-talk/apps/api/internal/db"
)

// 同意ログ汎用化と年齢判定記録の分離（CM-04 #1685）。
// 生年月日の実値は判定の瞬間だけ扱い、DB・ログのどこにも残さない。
// 基準未満で止めた場合はアカウントを作らず、メールアドレスも受け取らない。

const ageSessionCookie = "tt_age_session"

type ageAssessmentRequest struct {
	Country     string `json:"country"`
	State       string `json:"state"`
	DateOfBirth string `json:"date_of_birth"`
}

func parseDateOfBirth(v string) (time.Time, bool) {
	dob, err := time.Parse("2006-01-02", strings.TrimSpace(v))
	return dob, err == nil
}

// ageIdentifierHash はセッションCookieとIPアドレスの組のHMACハッシュ。
// 生値は残さず、24時間で削除する（age_assessments.identifier_hash）。
func (s *Server) ageIdentifierHash(w http.ResponseWriter, r *http.Request) (string, bool) {
	if s.cfg.SignupProofSecret == "" {
		return "", false
	}
	session := ""
	if c, err := r.Cookie(ageSessionCookie); err == nil {
		session = c.Value
	}
	if session == "" {
		buf := make([]byte, 16)
		if _, err := rand.Read(buf); err != nil {
			return "", false
		}
		session = hex.EncodeToString(buf)
		http.SetCookie(w, &http.Cookie{
			Name: ageSessionCookie, Value: session, Path: "/v1",
			MaxAge: 24 * 60 * 60, HttpOnly: true, SameSite: http.SameSiteLaxMode,
			Secure: r.TLS != nil || strings.HasPrefix(s.cfg.WebBaseURL, "https://"),
		})
	}
	mac := hmac.New(sha256.New, []byte(s.cfg.SignupProofSecret))
	mac.Write([]byte(session + "|" + clientIP(r)))
	return hex.EncodeToString(mac.Sum(nil)), true
}

func (s *Server) recordAgeAssessment(r *http.Request, userID *uuid.UUID, a consentlog.Assessment, identifierHash string) (int64, error) {
	params := db.RecordAgeAssessmentParams{
		DeclaredCountry: a.Country,
		ThresholdAge:    int32(a.ThresholdAge),
		Result:          string(a.Result),
		Method:          a.Method,
		TermsVersion:    termsDocumentVersion,
	}
	if a.State != "" {
		params.DeclaredState = &a.State
	}
	if identifierHash != "" {
		params.IdentifierHash = &identifierHash
	}
	params.UserID = userID
	return s.q.RecordAgeAssessment(r.Context(), params)
}

// ageAssessment は登録前の年齢判定。基準未満ではアカウントを作らず、
// メールアドレスも受け取らないため残らない。再入力は同一識別子で1回まで。
func (s *Server) ageAssessment(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var in ageAssessmentRequest
	if DecodeJSON(r, &in) != nil {
		Error(w, http.StatusUnprocessableEntity, "validation_error", "入力内容を確認してください")
		return
	}
	residence, ok := consentlog.NormalizeResidence(in.Country, in.State)
	if !ok {
		Error(w, http.StatusUnprocessableEntity, "residence_not_supported", "この居住地からは登録できません")
		return
	}
	dob, ok := parseDateOfBirth(in.DateOfBirth)
	if !ok {
		FieldError(w, map[string]string{"date_of_birth": "生年月日を入力してください"})
		return
	}
	identifierHash, ok := s.ageIdentifierHash(w, r)
	if !ok {
		Error(w, http.StatusServiceUnavailable, "unavailable", authUnavailable)
		return
	}
	now := time.Now()
	recent, err := s.q.CountRecentUnderageAssessments(r.Context(), db.CountRecentUnderageAssessmentsParams{
		IdentifierHash: identifierHash, Since: now.Add(-24 * time.Hour),
	})
	if err != nil {
		MapDBError(w, err)
		return
	}
	if !consentlog.RetryAllowed(recent) {
		Error(w, http.StatusTooManyRequests, "age_assessment_locked", "しばらくしてからもう一度お試しください")
		return
	}
	a, err := consentlog.Assess(dob, residence.Country, residence.State, now)
	if err != nil {
		Error(w, http.StatusUnprocessableEntity, "validation_error", "入力内容を確認してください")
		return
	}
	id, err := s.recordAgeAssessment(r, nil, a, identifierHash)
	if err != nil {
		MapDBError(w, err)
		return
	}
	if a.Result == consentlog.ResultUnderage {
		Error(w, http.StatusUnprocessableEntity, "age_below_threshold", "ご利用いただけません")
		return
	}
	out := map[string]any{"result": string(a.Result), "threshold_age": a.ThresholdAge}
	if a.Country == "US" {
		proof, err := newRegistrationAgeProof(s.cfg.SignupProofSecret, a.State, id, now)
		if err != nil {
			Error(w, http.StatusServiceUnavailable, "unavailable", authUnavailable)
			return
		}
		out["age_proof"] = proof
	}
	JSON(w, http.StatusOK, out)
}

type residenceConsentRequest struct {
	Country     string            `json:"country"`
	State       string            `json:"state"`
	DateOfBirth string            `json:"date_of_birth"`
	Language    string            `json:"language"`
	Versions    map[string]string `json:"versions"`
	USVersions  map[string]string `json:"us_versions"`
}

// residenceConsent は居住国・州の変更時に、変更先の規約・プライバシー同意と
// 年齢判定を新たに取得し、申告居住地を保存して再判定待ちを解く。
// 基準未満・準州・対象外なら同意を記録せず変更を認めない。
// 日本申告では生年月日を聞かない（US-01）。
func (s *Server) residenceConsent(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	var in residenceConsentRequest
	if DecodeJSON(r, &in) != nil {
		Error(w, http.StatusUnprocessableEntity, "validation_error", "入力内容を確認してください")
		return
	}
	residence, ok := consentlog.NormalizeResidence(in.Country, in.State)
	if !ok {
		Error(w, http.StatusUnprocessableEntity, "residence_not_supported", "ご利用いただけません")
		return
	}
	// 米国へ変更する場合は US 規約・プライバシー・CHDPP（英語版が正式）への同意だけを
	// 必須とし、日本語文書への同意は求めない（英語化 R-01）。それ以外は日本語文書の
	// 現行版への同意を必須とする。
	if residence.Country != "US" && (in.Versions["terms"] != termsDocumentVersion || in.Versions["privacy"] != privacyDocumentVersion) {
		Error(w, http.StatusConflict, "consent_version_changed", "説明の内容が更新されています。もう一度確認して同意してください")
		return
	}
	if residence.Country == "US" && !usConsentVersionsCurrent(in.USVersions) {
		Error(w, http.StatusConflict, "consent_version_changed", "説明の内容が更新されています。もう一度確認して同意してください")
		return
	}
	a := consentlog.Assessment{Country: residence.Country, State: residence.State, Result: consentlog.ResultAdult}
	if residence.Country == "US" {
		dob, ok := parseDateOfBirth(in.DateOfBirth)
		if !ok {
			FieldError(w, map[string]string{"date_of_birth": "生年月日を入力してください"})
			return
		}
		// 登録時と同じ強さの再入力制限（#2149）。本人の未成年判定の後24時間は、別の生年月日で再判定しない。
		// 識別子（セッションCookie＋IP）が取れれば、登録と同じ「同一識別子で再入力1回まで」も合算する。
		now := time.Now()
		since := now.Add(-24 * time.Hour)
		identifierHash, _ := s.ageIdentifierHash(w, r)
		userRecent, err := s.q.CountRecentUnderageAssessmentsForUser(r.Context(), p.ID, since)
		if err != nil {
			MapDBError(w, err)
			return
		}
		var idRecent int64
		if identifierHash != "" {
			idRecent, err = s.q.CountRecentUnderageAssessments(r.Context(), db.CountRecentUnderageAssessmentsParams{
				IdentifierHash: identifierHash, Since: since,
			})
			if err != nil {
				MapDBError(w, err)
				return
			}
		}
		if userRecent > 0 || !consentlog.RetryAllowed(idRecent) {
			Error(w, http.StatusTooManyRequests, "age_assessment_locked", "しばらくしてからもう一度お試しください")
			return
		}
		assessed, err := consentlog.Assess(dob, residence.Country, residence.State, now)
		if err != nil {
			Error(w, http.StatusUnprocessableEntity, "validation_error", "入力内容を確認してください")
			return
		}
		a = assessed
		if _, err := s.recordAgeAssessment(r, &p.ID, a, identifierHash); err != nil {
			MapDBError(w, err)
			return
		}
		if a.Result == consentlog.ResultUnderage {
			Error(w, http.StatusUnprocessableEntity, "age_below_threshold", "ご利用いただけません")
			return
		}
	}
	declared, err := json.Marshal(map[string]string{"country": a.Country, "state": a.State})
	if err != nil {
		MapDBError(w, err)
		return
	}
	if in.Language != "ja" && in.Language != "en" {
		Error(w, http.StatusUnprocessableEntity, "validation_error", "入力内容を確認してください")
		return
	}
	var state *string
	if a.State != "" {
		state = &a.State
	}
	ctx := r.Context()
	err = s.tx(ctx, func(q *db.Queries) error {
		result := "consented"
		docs := []struct{ kind, version string }{
			{"terms", termsDocumentVersion},
			{"privacy", privacyDocumentVersion},
		}
		if a.Country == "US" {
			docs = nil
		}
		for _, doc := range docs {
			if err := q.RecordConsentLog(ctx, db.RecordConsentLogParams{
				UserID: p.ID, Kind: doc.kind, Version: doc.version,
				Language: &in.Language, DeclaredValue: declared, JudgmentResult: &result,
			}); err != nil {
				return err
			}
		}
		if a.Country == "US" {
			if err := recordUSConsentsDeclared(ctx, q, p.ID, in.Language, "", declared); err != nil {
				return err
			}
		}
		if _, err := q.UpsertProfileResidence(ctx, db.UpsertProfileResidenceParams{
			UserID: p.ID, Country: a.Country, State: state,
		}); err != nil {
			return err
		}
		// 米国へ変更して成人判定済みなら生まれた年は聞かない。
		// 日本へ変更したら従来どおり生まれた年で判定する。
		if _, err := q.SetUsAdultAssessed(ctx, db.SetUsAdultAssessedParams{
			ID: p.ID, UsAdultAssessed: a.Country == "US",
		}); err != nil {
			return err
		}
		return syncResidenceCouponClocks(ctx, q, p.ID, a.Country)
	})
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{"result": string(a.Result), "threshold_age": a.ThresholdAge})
}

// ageIdentifierHashRetention は識別子ハッシュの保持期間。既存設計（CM-04、
// migration 000239）どおり24時間で、新しい保持期間は発明しない。
const ageIdentifierHashRetention = 24 * time.Hour

// purgeExpiredAgeIdentifierHashes は期限到来分の識別子ハッシュだけを消す
// （US配線 A24）。対象は age_assessments.identifier_hash のみで、判定記録
// 自体（申告州・結果・日時）は残す。税務証拠・取引記録（order_records 等、
// 7年保持）は削除・改変しない。再実行しても安全（冪等）。
// 定期実行は既存 coaching tick（Cloud Scheduler 1分ごと）に組み込む。
// 実環境へのスケジューラ登録はデプロイ時の作業で、ここでは行わない。
func (s *Server) purgeExpiredAgeIdentifierHashes(ctx context.Context, now time.Time) (int, error) {
	deleted, err := s.q.DeleteExpiredAgeAssessmentIdentifiers(ctx, now.Add(-ageIdentifierHashRetention))
	if err != nil {
		return 0, err
	}
	return int(deleted), nil
}
