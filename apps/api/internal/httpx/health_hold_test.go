package httpx_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

const holdPath = "/v1/admin/coaching/health-hold"
const holdMarker = "（運営により削除されました）"

func holdAction(t *testing.T, h http.Handler, admin, id, action string, want int) string {
	t.Helper()
	body := map[string]string{"request_id": id, "action": action}
	if action == "hold" {
		body["reason_code"] = "detection_leak"
	}
	rec := doJSON(t, h, "POST", holdPath, admin, body)
	if rec.Code != want {
		t.Fatalf("%s: status %d, want %d", action, rec.Code, want)
	}
	return rec.Body.String()
}

func assertSuspended(t *testing.T, h http.Handler, owner, coach, admin, id string) {
	t.Helper()
	for path, tok := range map[string]string{
		"/v1/coach/requests/" + id: coach, "/v1/coach/requests": coach,
		"/v1/coaching/requests/" + id: owner, "/v1/me/coaching/requests": owner,
		holdPath + "/" + id: admin} {
		rec := doJSON(t, h, "GET", path, tok, nil)
		body := rec.Body.String()
		if rec.Code != 200 || !strings.Contains(body, id) || (!strings.Contains(body, `"health_hold":true`) && !strings.Contains(body, `"held":true`)) {
			t.Fatalf("%s: expected hold, status %d", path, rec.Code)
		}
		for _, s := range []string{"fixture2330", translationQuestion, fakeEnglishTranslation(translationQuestion), `"video_url":"`, `"thumbnail_url":"`, "premium_groups", "question_en", "video_public_id"} {
			if strings.Contains(body, s) {
				t.Fatalf("content leaked via %s", path)
			}
		}
	}
}

func TestHealthHoldStandard(t *testing.T) {
	fakeCoachingCloudinary(t)
	ai := &fakeTranslator{}
	h := setupTranslationStripe(t, ai, nil)
	admin := adminToken(t, h)
	owner, coach, _, id := translationReview(t, h, "en")
	waitForItem(t, trReview, id, "question", trDone)
	waitForItem(t, trReview, id, "subject_description", trDone)
	for _, tok := range []string{"", owner, coach} {
		for _, rec := range []int{doJSON(t, h, "GET", holdPath+"/"+id, tok, nil).Code, doJSON(t, h, "POST", holdPath, tok, map[string]string{"request_id": id, "action": "hold", "reason_code": "athlete_request"}).Code} {
			if rec != 401 && rec != 403 {
				t.Fatalf("unexpected access: %d", rec)
			}
		}
	}
	holdAction(t, h, admin, uuid.NewString(), "hold", 404)
	holdAction(t, h, admin, id, "mask", 409)
	if rec := doJSON(t, h, "POST", holdPath, admin, map[string]string{"request_id": id, "action": "hold", "reason_code": "fixture2330"}); rec.Code != 400 {
		t.Fatal(rec.Code)
	}
	if got := doJSON(t, h, "GET", holdPath+"/"+id, admin, nil); !strings.Contains(got.Body.String(), `"held":false`) {
		t.Fatal("invalid hold changed state")
	}
	first := holdAction(t, h, admin, id, "hold", 200)
	if holdAction(t, h, admin, id, "hold", 200) != first {
		t.Fatal("hold restarted")
	}
	execSQLArgs(t, `UPDATE review_requests SET health_hold_at=now()-interval '2 hours',due_at=now()-interval '1 hour',focus_note='fixture2330' WHERE id=$1`, id)
	execSQLArgs(t, `UPDATE review_payments SET authorized_at=now()-interval '5 minutes' WHERE request_id=$1`, id)
	paymentBefore := reviewPaymentStatus(t, id)
	calls := ai.calls()
	assertSuspended(t, h, owner, coach, admin, id)
	runBackfill(t, h, admin)
	if ai.calls() != calls {
		t.Fatal("translator called")
	}
	if r := doJSON(t, h, "POST", "/v1/coaching/requests/"+id+"/response", coach, translationResponseBody()); r.Code != 409 {
		t.Fatal(r.Code)
	}
	askInfo(t, h, coach, id, map[string]any{"body": infoQuestion}, 409)
	if r := tick(t, h, "tick-secret"); r.Code != 200 || reviewPaymentStatus(t, id) != paymentBefore || reviewStatus(t, h, owner, id) != "in_review" {
		t.Fatal("held request expired or payment released")
	}
	released := holdAction(t, h, admin, id, "release", 200)
	if holdAction(t, h, admin, id, "release", 200) != released {
		t.Fatal("release changed deadline twice")
	}
	var due time.Time
	queryRowArgs(t, "SELECT due_at FROM review_requests WHERE id=$1", []any{id}, &due)
	if !within(due, time.Now().Add(time.Hour), time.Minute) {
		t.Fatal("wrong deadline")
	}
	rec := doJSON(t, h, "GET", "/v1/coach/requests/"+id, coach, nil)
	if !strings.Contains(rec.Body.String(), translationQuestion) || !strings.Contains(rec.Body.String(), `"video_url":"`) {
		t.Fatal("not restored")
	}
	if r := doJSON(t, h, "POST", "/v1/coaching/requests/"+id+"/response", coach, translationResponseBody()); r.Code != 200 {
		t.Fatal(r.Code)
	}
	waitForCondition(t, "answers translated", func() bool { return countItems(t, trReview, id, "response.%", trDone) >= 8 })
	seedExistingClarify(t, id, "fixture2330")
	holdAction(t, h, admin, id, "hold", 200)
	execSQLArgs(t, `UPDATE review_requests SET health_hold_at=now()-interval '2 hours' WHERE id=$1`, id)
	execSQLArgs(t, `UPDATE review_responses SET clarify_requested_at=now()-interval '169 hours' WHERE request_id=$1`, id)
	path := "/v1/coaching/requests/" + id + "/clarification"
	if r := doJSON(t, h, "POST", path, coach, map[string]string{"clarification": "More details"}); r.Code != 409 {
		t.Fatal(r.Code)
	}
	holdAction(t, h, admin, id, "release", 200)
	if r := doJSON(t, h, "POST", path, coach, map[string]string{"clarification": "More details"}); r.Code != 200 {
		t.Fatal(r.Code)
	}
}

func TestHealthHoldMask(t *testing.T) {
	for _, premium := range []bool{false, true} {
		t.Run(map[bool]string{false: "standard", true: "premium"}[premium], func(t *testing.T) {
			fakeCoachingCloudinary(t)
			h, _ := setupStripe(t)
			adminID, admin := auditAdmin(t, h)
			cid, coach := onDutyCoach(t, h, admin)
			_, owner := demoRequester(t, h, admin)
			var id string
			if premium {
				setPremiumPrice(t, cid, 8000)
				id = createPremium(t, h, owner, premiumBody(t, h, owner, cid, g("race", 2)), "pi_hold").ID
				execSQLArgs(t, "UPDATE review_request_video_groups SET title='fixture2330',focus_note='fixture2330' WHERE request_id=$1", id)
				execSQLArgs(t, "UPDATE review_request_videos SET subject_description='fixture2330',race_time='fixture2330',wind_speed='fixture2330',body_condition='fixture2330' WHERE request_id=$1", id)
			} else {
				id = chosenReview(t, h, owner, cid.String(), "card")
				payChosenReview(t, h, id, "card")
			}
			premiumStart(t, h, coach, id)
			execSQLArgs(t, `UPDATE review_requests SET question='fixture2330',original_question='fixture2330',pb='fixture2330',goal_time='fixture2330',wind_speed='fixture2330',body_condition='fixture2330',subject_description='fixture2330',focus_note='fixture2330' WHERE id=$1`, id)
			execSQLArgs(t, `INSERT INTO review_translations(request_id,question_en) VALUES($1,'fixture2330')`, id)
			execSQLArgs(t, `INSERT INTO coaching_translation_items(ref_type,ref_id,item_key,source_hash,state,translation_version,translation) VALUES('review',$1,'question','abc','done',1,'fixture2330')`, id)
			// 依頼に紐づく追加質問（本文4欄・訳）と、別の依頼の追加質問（消えてはいけない）。
			consult, emptied, other := uuid.New(), uuid.New(), uuid.New()
			execSQLArgs(t, `INSERT INTO coaching_consultations(id,requester_id,coach_id,request_key,review_request_id,minor,funding,price_yen,share_percent,status,answered_at,question,answer,clarify_body,clarification,video_public_id)
 SELECT $1::uuid,requester_id,coach_id,gen_random_uuid(),id,false,'ticket',500,70,'answered',now(),'fixture2330','fixture2330','fixture2330','fixture2330','consult-video-'||$1::text FROM review_requests WHERE id=$2`, consult, id)
			execSQLArgs(t, `INSERT INTO coaching_consultations(id,requester_id,coach_id,request_key,review_request_id,minor,funding,price_yen,share_percent,status,purged_at)
 SELECT $1,requester_id,coach_id,gen_random_uuid(),id,false,'ticket',500,70,'expired',now() FROM review_requests WHERE id=$2`, emptied, id)
			execSQLArgs(t, `INSERT INTO coaching_consultations(id,requester_id,coach_id,request_key,review_request_id,minor,funding,price_yen,share_percent,status,answered_at,question,answer)
 SELECT $1,requester_id,coach_id,gen_random_uuid(),gen_random_uuid(),false,'ticket',500,70,'answered',now(),'keep2330','keep2330' FROM review_requests WHERE id=$2`, other, id)
			for _, c := range []uuid.UUID{consult, other} {
				execSQLArgs(t, `INSERT INTO coaching_translation_items(ref_type,ref_id,item_key,source_hash,state,translation_version,translation) VALUES('consultation',$1,'question','abc','done',1,'fixture2330')`, c)
				execSQLArgs(t, `INSERT INTO consultation_translations(consultation_id,question_en,answer_ja) VALUES($1,'fixture2330','fixture2330')`, c)
			}
			if !premium {
				askInfo(t, h, coach, id, map[string]any{"body": infoQuestion}, 200)
			}
			holdAction(t, h, admin, id, "hold", 200)
			if !premium {
				execSQLArgs(t, `UPDATE review_requests SET health_hold_at=now()-interval '2 hours',resubmit_by=now()-interval '1 hour' WHERE id=$1`, id)
			}
			assertSuspended(t, h, owner, coach, admin, id)
			// API 切り替え中の旧版の書き込みも成功し、写しは残らない。
			var returned string
			queryRowArgs(t, `INSERT INTO health_review_items
 (id,source_kind,source_id,author_id,level,masked_text,review_deadline_at)
 VALUES (gen_random_uuid(),'clarification',$1,$2,'yellow','fixture2330',now())
 ON CONFLICT (source_kind,source_id) DO UPDATE SET updated_at=now() RETURNING source_id`, []any{id, cid}, &returned)
			if returned != id {
				t.Fatal("legacy insert did not return the request ID")
			}
			masked := holdAction(t, h, admin, id, "mask", 200)
			if masked != holdAction(t, h, admin, id, "mask", 200) {
				t.Fatal("mask changed on retry")
			}
			assertSuspended(t, h, owner, coach, admin, id)
			var clean bool
			queryRowArgs(t, `SELECT health_masked_by=$2 AND health_hold_by=$2 AND $3=ALL(ARRAY[question,original_question,pb,goal_time,wind_speed,body_condition,subject_description,focus_note,coalesce(info_request,$3)])
 AND NOT EXISTS(SELECT FROM review_translations WHERE request_id=$1)
 AND NOT EXISTS(SELECT FROM coaching_translation_items WHERE ref_id=$1)
 AND NOT EXISTS(SELECT FROM review_request_video_groups WHERE request_id=$1 AND (title<>$3 OR focus_note<>$3))
 AND NOT EXISTS(SELECT FROM review_request_videos WHERE request_id=$1 AND NOT ($3=ALL(ARRAY[subject_description,race_time,wind_speed,body_condition])))
 AND NOT EXISTS(SELECT FROM health_review_items WHERE masked_text LIKE '%fixture2330%')
 FROM review_requests WHERE id=$1`, []any{id, adminID, holdMarker}, &clean)
			if !clean {
				t.Fatal("incomplete mask")
			}
			var consultClean bool
			queryRowArgs(t, `SELECT
 EXISTS(SELECT FROM coaching_consultations WHERE id=$1 AND $4=ALL(ARRAY[question,answer,clarify_body,clarification]) AND video_public_id IS NOT NULL)
 AND EXISTS(SELECT FROM coaching_consultations WHERE id=$2 AND question='' AND answer='' AND clarify_body IS NULL AND clarification IS NULL)
 AND EXISTS(SELECT FROM coaching_consultations WHERE id=$3 AND question='keep2330' AND answer='keep2330')
 AND NOT EXISTS(SELECT FROM coaching_translation_items WHERE ref_type='consultation' AND ref_id=$1)
 AND NOT EXISTS(SELECT FROM consultation_translations WHERE consultation_id=$1)
 AND EXISTS(SELECT FROM coaching_translation_items WHERE ref_type='consultation' AND ref_id=$3)
 AND EXISTS(SELECT FROM consultation_translations WHERE consultation_id=$3)`, []any{consult, emptied, other, holdMarker}, &consultClean)
			if !consultClean {
				t.Fatal("consultation text not masked, or another review's consultation changed")
			}
			holdAction(t, h, admin, id, "release", 200)
			rows := adminActionsFor(t, id)
			audit, _ := json.Marshal(rows)
			if len(rows) < 4 || strings.Contains(string(audit), "fixture2330") {
				t.Fatal("invalid audit")
			}
			view := doJSON(t, h, "GET", "/v1/coach/requests/"+id, coach, nil).Body.String()
			if !strings.Contains(view, holdMarker) || strings.Contains(view, "fixture2330") || !strings.Contains(view, `"health_masked":true`) {
				t.Fatal("masked content not preserved")
			}
			if !premium {
				var deadline time.Time
				queryRowArgs(t, "SELECT resubmit_by FROM review_requests WHERE id=$1", []any{id}, &deadline)
				if !within(deadline, time.Now().Add(time.Hour), time.Minute) {
					t.Fatal("resubmission deadline")
				}
			}
		})
	}
}

func TestHealthHoldAwaitingPayment(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	cid, _ := onDutyCoach(t, h, admin)
	_, owner := demoRequester(t, h, admin)
	id := chosenReview(t, h, owner, cid.String(), "card")
	holdAction(t, h, admin, id, "hold", 200)
	execSQLArgs(t, `UPDATE review_requests SET created_at=now()-interval '3 hours',health_hold_at=now()-interval '2 hours',due_at=now()-interval '1 hour' WHERE id=$1`, id)
	if code, _ := reopenReviewCheckout(t, h, owner, id); code != 409 {
		t.Fatal(code)
	}
	if r := tick(t, h, "tick-secret"); r.Code != 200 || reviewStatus(t, h, owner, id) != "awaiting_payment" {
		t.Fatal("unpaid review deleted during hold")
	}
	holdAction(t, h, admin, id, "release", 200)
	if code, _ := reopenReviewCheckout(t, h, owner, id); code != 200 {
		t.Fatal(code)
	}
}
