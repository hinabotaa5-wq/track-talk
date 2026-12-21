package httpx

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/auth"
	"github.com/hinata/track-talk/apps/api/internal/consentlog"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/jackc/pgx/v5"
)

const registrationAgeMaxAge = 10 * time.Minute // Same lifetime as the signup proof.

type registrationResidence struct {
	consentlog.Residence
	assessmentID int64
}

func registrationAgeScope(state, id string) string {
	return "registration-age:" + state + ":" + id
}

func newRegistrationAgeProof(secret, state string, assessmentID int64, now time.Time) (string, error) {
	id := strconv.FormatInt(assessmentID, 10)
	proof, err := auth.NewSignupProof(secret, registrationAgeScope(state, id), now)
	return id + "." + proof, err
}

func (s *Server) validateSignupResidence(w http.ResponseWriter, in signupRequest, now time.Time) (registrationResidence, bool) {
	residence, ok := consentlog.NormalizeResidence(in.Country, in.State)
	if !ok {
		Error(w, http.StatusUnprocessableEntity, "residence_not_supported", "この居住地からは登録できません")
		return registrationResidence{}, false
	}
	declaration := registrationResidence{Residence: residence}
	if residence.Country == "JP" {
		return declaration, true
	}
	id, proof, _ := strings.Cut(in.AgeProof, ".")
	assessmentID, err := strconv.ParseInt(id, 10, 64)
	_, _, verified := auth.VerifySignupProof(s.cfg.SignupProofSecret, registrationAgeScope(residence.State, id), proof, now)
	if err != nil || assessmentID <= 0 || !verified {
		Error(w, http.StatusUnprocessableEntity, "age_assessment_required", "年齢確認をもう一度行ってください")
		return registrationResidence{}, false
	}
	declaration.assessmentID = assessmentID
	return declaration, true
}

func (r registrationResidence) newSignupProof(secret, email string, now time.Time) (string, error) {
	scope := "v2." + r.Country + "." + r.State + "." + strconv.FormatInt(r.assessmentID, 10)
	proof, err := auth.NewSignupProof(secret, email+"\x00"+scope, now)
	return scope + "." + proof, err
}

func (s *Server) consumeEmailSignup(ctx context.Context, userID uuid.UUID, email, token string, now time.Time) (bool, error) {
	if strings.HasPrefix(token, "v1.") {
		// A proof issued by the old API can still be in flight during a rolling update.
		digest, expiry, ok := auth.VerifySignupProof(s.cfg.SignupProofSecret, email, token, now)
		if !ok {
			return false, nil
		}
		return s.consumeSignupProof(ctx, digest, expiry)
	}
	fields := strings.SplitN(token, ".", 5)
	if userID == uuid.Nil || len(fields) != 5 || fields[0] != "v2" {
		return false, nil
	}
	country, state := fields[1], fields[2]
	id, err := strconv.ParseInt(fields[3], 10, 64)
	residence, valid := consentlog.NormalizeResidence(country, state)
	if err != nil || !valid || (residence.Country == "US" && id <= 0) || (residence.Country == "JP" && id != 0) {
		return false, nil
	}
	scope := "v2." + residence.Country + "." + residence.State + "." + strconv.FormatInt(id, 10)
	digest, expiry, ok := auth.VerifySignupProof(s.cfg.SignupProofSecret, auth.NormalizeSignupEmail(email)+"\x00"+scope, fields[4], now)
	if !ok {
		return false, nil
	}
	return s.storeRegistrationResidence(ctx, userID, registrationResidence{residence, id}, digest, expiry, now)
}

var errRegistrationProofUsed = errors.New("registration proof is unavailable")

func (s *Server) storeRegistrationResidence(ctx context.Context, userID uuid.UUID, r registrationResidence, digest [32]byte, expiry, now time.Time) (bool, error) {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		consumed, err := insertSignupProofConsumption(ctx, tx, digest, expiry)
		if err != nil {
			return err
		}
		if !consumed {
			return errRegistrationProofUsed
		}
		q := s.q.WithTx(tx)
		var state *string
		if r.Country == "US" {
			state = &r.State
			claimed, err := q.ClaimRegistrationAgeAssessment(ctx, db.ClaimRegistrationAgeAssessmentParams{
				UserID: userID, ID: r.assessmentID, State: r.State,
				TermsVersion: termsDocumentVersion, Since: now.Add(-registrationAgeMaxAge),
			})
			if err != nil {
				return err
			}
			if claimed != 1 {
				return errRegistrationProofUsed
			}
		}
		if err := q.RecordRegistrationResidence(ctx, db.RecordRegistrationResidenceParams{
			UserID: userID, Country: r.Country, State: state,
		}); err != nil {
			return err
		}
		if r.Country == "US" {
			// 成人判定済みとして写す。初期設定で生まれた年を聞かないため。
			_, err := tx.Exec(ctx, `INSERT INTO profiles (id, us_adult_assessed) SELECT $1, true WHERE NOT EXISTS (SELECT 1 FROM deleted_accounts d WHERE d.id = $1) ON CONFLICT (id) DO UPDATE SET us_adult_assessed = true`, userID)
			return err
		}
		return nil
	})
	if errors.Is(err, errRegistrationProofUsed) {
		return false, nil
	}
	return err == nil, err
}

// googleJapanRegistration records the JP declaration made on the registration screen.
// The regular Google sign-in flow never invokes this handler.
func (s *Server) googleJapanRegistration(w http.ResponseWriter, r *http.Request) {
	identity, _ := userIdentity(r.Context())
	if identity.Provider != "google" {
		Error(w, http.StatusForbidden, "forbidden", "権限がありません")
		return
	}
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	if err := s.q.RecordRegistrationResidence(r.Context(), db.RecordRegistrationResidenceParams{
		UserID: p.ID, Country: "JP",
	}); err != nil {
		MapDBError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
