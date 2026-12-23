package httpx_test

import (
	"net/http"
	"testing"

	"github.com/hinata/track-talk/apps/api/internal/config"
)

// 実行プロンプト C：コーチが退会したら、そのコーチ宛ての感想の本文を消す。
// 感想を読めるのは宛先のコーチ本人だけで、コーチの退会では依頼が残る（coach_id は SET NULL）ため、
// 依頼の CASCADE に任せると読む人のいない本文が無期限に残っていた。
// 行は残し（選手側の「感想を送りました」表示と1添削1件の制限のため）、本文だけを NULL にする。
func TestCoachWithdrawPurgesFeedbackBodies(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setupConfig(t, func(cfg *config.Config) { cfg.CoachingTickSecret = "tick-secret" })
	tadmin := adminToken(t, h)
	leaverID, tleaver := onDutyCoach(t, h, tadmin)
	stayerID, tstayer := onDutyCoach(t, h, tadmin)
	_, tu := demoRequester(t, h, tadmin)

	returnedWithFeedback := func(tc, body string) string {
		t.Helper()
		id := acceptedReview(t, h, tadmin, tc, tu)
		if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", tc, responseBody()); rec.Code != http.StatusOK {
			t.Fatalf("response %d %s", rec.Code, rec.Body.String())
		}
		if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/feedback", tu, map[string]any{"body": body}); rec.Code != http.StatusCreated {
			t.Fatalf("feedback %d %s", rec.Code, rec.Body.String())
		}
		return id
	}
	leaverReq := returnedWithFeedback(tleaver, "退会するコーチへの感想です")
	stayerReq := returnedWithFeedback(tstayer, "残るコーチへの感想です")

	bodyOf := func(requestID string) (present bool, body *string) {
		t.Helper()
		queryRowArgs(t, `SELECT count(*) > 0, max(body) FROM review_feedbacks WHERE request_id = $1`, []any{requestID}, &present, &body)
		return present, body
	}

	// 3. コーチ存続中は従来どおり、宛先のコーチが本文を読める（回帰）。
	items, raw := coachFeedbacks(t, h, tleaver)
	if len(items) != 1 || items[0]["body"] != "退会するコーチへの感想です" {
		t.Fatalf("leaver feedback before withdraw: %s", raw)
	}

	// 退会を止める未送金報酬だけを片づける（このテストの対象外）。
	execSQLArgs(t, `DELETE FROM coach_earnings WHERE coach_id = $1`, leaverID)
	if rec := doJSON(t, h, http.MethodDelete, "/v1/me", tleaver, map[string]string{"confirm": "退会する"}); rec.Code != http.StatusOK {
		t.Fatalf("withdraw %d %s", rec.Code, rec.Body.String())
	}
	if n := scalar(t, `SELECT count(*) FROM profiles WHERE id = $1`, leaverID); n != 0 {
		t.Fatalf("leaver profile still present: %d", n)
	}

	// 1. 退会したコーチ宛ての感想の本文は消えている。行（メタデータ）は残る。
	if present, body := bodyOf(leaverReq); !present || body != nil {
		t.Fatalf("leaver feedback after withdraw: present=%v body=%v (want row kept, body NULL)", present, body)
	}
	if n := scalar(t, `SELECT count(*) FROM review_feedbacks WHERE request_id = $1 AND coach_id = $2 AND body IS NULL`, leaverReq, leaverID); n != 1 {
		t.Fatalf("leaver feedback metadata: %d", n)
	}

	// 2. 他のコーチ宛ての感想には影響しない。
	if present, body := bodyOf(stayerReq); !present || body == nil || *body != "残るコーチへの感想です" {
		t.Fatalf("stayer feedback changed: present=%v body=%v", present, body)
	}
	if n := scalar(t, `SELECT count(*) FROM review_feedbacks WHERE coach_id = $1 AND body IS NOT NULL`, stayerID); n != 1 {
		t.Fatalf("stayer feedback rows with body: %d", n)
	}
	items, raw = coachFeedbacks(t, h, tstayer)
	if len(items) != 1 || items[0]["body"] != "残るコーチへの感想です" {
		t.Fatalf("stayer feedback list: %s", raw)
	}

	// 5. 選手側の「感想を送りました」表示は壊れず、本文を消した依頼にもう一度送ることもできない。
	if !feedbackSubmitted(t, h, tu, leaverReq) {
		t.Fatal("feedback_submitted turned false after coach withdraw")
	}
	if !feedbackSubmitted(t, h, tu, stayerReq) {
		t.Fatal("stayer feedback_submitted false")
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+leaverReq+"/feedback", tu, map[string]any{"body": "もう一度"}); rec.Code != http.StatusConflict {
		t.Fatalf("resubmit after coach withdraw %d %s", rec.Code, rec.Body.String())
	}
	if n := feedbackCount(t, leaverReq); n != 1 {
		t.Fatalf("feedback rows for leaver request: %d", n)
	}
}
