package httpx

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/auth"
	"github.com/hinata/track-talk/apps/api/internal/config"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/migrate"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestEmailRegistrationResidenceAndAge(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("local test PostgreSQL not configured")
	}
	if err := config.RequireLocalDatabase(dsn); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := pool.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	if err := migrate.Up(dsn); err != nil {
		t.Fatal(err)
	}

	s := passwordTestServer()
	s.pool = pool
	s.q = db.New(pool)
	passwordChecks := 0
	testPasswordCheck(s, 0, &passwordChecks)
	var relayCalls int
	var signupProof string
	var relayedMetadata map[string]any
	var userID uuid.UUID
	s.passwordAPI.HTTP = passwordTestHTTP(func(req *http.Request) (*http.Response, error) {
		relayCalls++
		var in auth.SignupParams
		if err := json.NewDecoder(req.Body).Decode(&in); err != nil {
			return nil, err
		}
		signupProof = in.Data[auth.SignupProofMetadataKey].(string)
		relayedMetadata = in.Data
		status := passwordTestHookForUser(http.HandlerFunc(s.beforeUserCreated), userID, "email", signupProof, true)
		return passwordTestResponse(status, "{}")
	})

	signup := func(country, state, proof string, acceptedVersions map[string]string) int {
		t.Helper()
		userID = uuid.New()
		input := map[string]any{"email": "runner@example.test", "password": "synthetic-password", "country": country, "state": state, "age_proof": proof}
		if acceptedVersions != nil {
			input["data"] = map[string]any{signupUSConsentMetadataKey: acceptedVersions}
		}
		body, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		return passwordTestRequest(http.HandlerFunc(s.signup), signupPath, string(body)).Code
	}
	if status := signup("JP", "", "", nil); status != 200 {
		t.Fatalf("JP signup: %d", status)
	}
	jp, err := s.q.GetProfileResidence(ctx, userID)
	if err != nil || jp.Country != "JP" || jp.State != nil {
		t.Fatalf("JP residence: %+v; %v", jp, err)
	}

	assess := func(state string, dob time.Time, want int) string {
		t.Helper()
		body := fmt.Sprintf(`{"country":"US","state":%q,"date_of_birth":%q}`, state, dob.Format("2006-01-02"))
		rec := passwordTestRequest(http.HandlerFunc(s.ageAssessment), "/v1/age-assessments", body)
		var reply struct {
			AgeProof string `json:"age_proof"`
		}
		if rec.Code != want || json.Unmarshal(rec.Body.Bytes(), &reply) != nil {
			t.Fatalf("age assessment for %s: status %d; want %d", state, rec.Code, want)
		}
		if (reply.AgeProof != "") != (want == 200) {
			t.Fatal("only adult assessments may issue a proof")
		}
		return reply.AgeProof
	}
	now := time.Now()
	dcBirthday := now.AddDate(-18, 0, 0)
	assess("DC", dcBirthday.AddDate(0, 0, 1), 422)
	assess("MS", dcBirthday, 422)
	assess("PR", now.AddDate(-30, 0, 0), 422)
	proof := assess("DC", dcBirthday, 200)

	if code := signup("US", "CA", proof, usConsentVersions()); code != 422 || relayCalls != 1 {
		t.Fatalf("mismatched state reached signup: status %d, calls %d", code, relayCalls)
	}
	if code := signup("US", "DC", proof, nil); code != 422 || relayCalls != 1 {
		t.Fatalf("missing US consent reached signup: status %d, calls %d", code, relayCalls)
	}
	staleVersions := usConsentVersions()
	staleVersions["consumerHealthData"] = "stale"
	if code := signup("US", "DC", proof, staleVersions); code != 422 || relayCalls != 1 {
		t.Fatalf("stale US consent reached signup: status %d, calls %d", code, relayCalls)
	}
	if code := signup("US", "DC", proof, usConsentVersions()); code != 200 {
		t.Fatalf("US signup: %d", code)
	}
	if versions, ok := relayedMetadata[signupUSConsentMetadataKey].(map[string]any); !ok ||
		versions["terms"] != usTermsVersion || versions["privacy"] != usPrivacyVersion ||
		versions["consumerHealthData"] != usCHDPPVersion {
		t.Fatalf("US consent versions missing from signup metadata")
	}
	usUser := userID
	us, err := s.q.GetProfileResidence(ctx, usUser)
	if err != nil || us.Country != "US" || us.State == nil || *us.State != "DC" {
		t.Fatalf("US residence: %+v; %v", us, err)
	}
	assessment, err := s.q.LatestAdultAgeAssessment(ctx, db.LatestAdultAgeAssessmentParams{
		UserID: usUser, Country: "US", State: us.State,
	})
	if err != nil || assessment != 1 {
		t.Fatalf("attached adult assessment: %d; %v", assessment, err)
	}
	if decision, err := s.purchaseDecision(ctx, usUser, false); err != nil || decision.Allowed || decision.Reason != "us_purchase_disabled" {
		t.Fatalf("switch-off purchase decision: %+v; %v", decision, err)
	}

	if code := signup("US", "DC", proof, usConsentVersions()); code != 422 {
		t.Fatalf("reused age proof: %d", code)
	}
	var residenceRows, consentRows int
	err = pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM profile_residences WHERE user_id=$1),
		(SELECT count(*) FROM consent_logs WHERE user_id=$2)`, userID, usUser).Scan(&residenceRows, &consentRows)
	if err != nil || residenceRows != 0 || consentRows != 0 {
		t.Fatalf("unexpected residence or consent rows: %d, %d; %v", residenceRows, consentRows, err)
	}
	var storedAssessment string
	err = pool.QueryRow(ctx, `SELECT to_jsonb(a)::text FROM age_assessments a WHERE user_id=$1`, usUser).Scan(&storedAssessment)
	if err != nil || strings.Contains(storedAssessment, dcBirthday.Format("2006-01-02")) {
		t.Fatal("DOB in persisted assessment or record unavailable")
	}
}
