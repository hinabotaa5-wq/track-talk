package httpx_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
)

func TestGuardianReviewPurchase(t *testing.T) {
	for _, failure := range []bool{false, true} {
		t.Run(map[bool]string{false: "success", true: "retry"}[failure], func(t *testing.T) {
			fakeCoachingCloudinary(t)
			h, _ := setupCoachChoice(t)
			admin := adminToken(t, h)
			coach, tc := onDutyCoach(t, h, admin)
			uid, tu := demoUser(t, h, time.Date(time.Now().Year()-15, 2, 1, 0, 0, 0, 0, time.UTC))
			tu = tokenWithEmail(t, uid, "player@example.org")
			body := reviewBodyFor(t, h, tu)
			body["requested_coach_id"] = coach.String()
			body["method"] = "card"
			for address, code := range map[string]string{"": "required", "bad": "invalid", " PLAYER@example.org ": "same"} {
				body["guardian_email"] = address
				rec := doJSON(t, h, "POST", "/v1/coaching/requests", tu, body)
				if rec.Code != 422 || !strings.Contains(rec.Body.String(), "guardian_email_"+code) {
					t.Fatalf("%s %d %s", code, rec.Code, rec.Body.String())
				}
			}
			id := chosenReview(t, h, tu, coach.String(), "card")
			email := guardianEmail()
			path := "/v1/coaching/requests/" + id
			if r := doJSON(t, h, "POST", path+"/checkout", tu, map[string]any{"method": "card", "guardian_permission": true, "guardian_email": email}); r.Code != 200 {
				t.Fatal(r.Body.String())
			}
			testMailDown.Store(failure)
			defer testMailDown.Store(false)
			payChosenReview(t, h, id, "card")
			testMailDown.Store(false)
			payChosenReview(t, h, id, "card")
			if reviewPaymentStatus(t, id) != "authorized" || mailsTo(email) != map[bool]int{false: 1, true: 0}[failure] {
				t.Fatalf("payment or notice: %d", mailsTo(email))
			}
			var payment, coachName string
			queryRowArgs(t, "SELECT p.id::text,r.requested_coach_name FROM review_payments p JOIN review_requests r ON r.id=p.request_id WHERE r.id=$1", []any{id}, &payment, &coachName)
			endpoint := "/v1/admin/coaching/payments/" + payment + "/guardian"
			for _, method := range []string{"GET", "POST", "POST"} {
				if rec := doJSON(t, h, method, endpoint, tc, nil); rec.Code == 200 || strings.Contains(rec.Body.String(), email) {
					t.Fatal("coach accessed guardian")
				}
				rec := doJSON(t, h, method, endpoint, admin, nil)
				if rec.Code != 200 || !strings.Contains(rec.Body.String(), email) || !strings.Contains(rec.Body.String(), id) {
					t.Fatal(rec.Body.String())
				}
			}
			if mailsTo(email) != 1 {
				t.Fatal("notice not sent exactly once")
			}
			m := lastMailTo(t, email)
			for _, v := range []string{"1000円", coachName, "購入日時", "/contact", "tracktalk.office@gmail.com", "サービス外"} {
				if v == "" || !strings.Contains(m.Text, v) {
					t.Errorf("missing %q in %s", v, m.Text)
				}
			}
			for _, v := range []string{"青いユニフォーム", "相談文", "回答文", "cloudinary", id} {
				if strings.Contains(m.Text, v) {
					t.Errorf("unexpected %q", v)
				}
			}

			for _, v := range []struct{ path, tok string }{{"/v1/coach/requests/" + id, tc}, {path, tu}, {"/v1/coaches/" + coach.String(), tu}} {
				rec := doJSON(t, h, "GET", v.path, v.tok, nil)
				out := rec.Body.String()
				if rec.Code != 200 || strings.Contains(out, email) || strings.Contains(out, "guardian_email") || strings.Contains(out, `"athlete_minor":true`) != (v.tok == tc) {
					t.Fatalf("%s %d %s", v.path, rec.Code, out)
				}
				if v.tok == tc && (strings.Contains(out, "birth_") || strings.Contains(out, `"age"`)) {
					t.Fatal("age exposed")
				}
			}
			execSQLArgs(t, "UPDATE profiles SET birth_month='1995-01-01' WHERE id=$1", uid)
			if r := doJSON(t, h, "GET", "/v1/coach/requests/"+id, tc, nil); !strings.Contains(r.Body.String(), `"athlete_minor":false`) {
				t.Fatal("adult")
			}
		})
	}
}

func TestGuardianEmailExpiry(t *testing.T) {
	h := setup(t)
	uid, _ := demoUser(t, h, time.Date(2010, 2, 1, 0, 0, 0, 0, time.UTC))
	q := db.New(openPool(t))
	for _, withdrawn := range []bool{false, true} {
		id := uuid.New()
		execSQLArgs(t, `INSERT INTO minor_purchase_declarations(id,minor_id,ref_type,ref_id,text_version,guardian_email,birth_month,account_deleted_at)
 VALUES($1,$2,'review',$1,'purchase-notice-2026-12-10','parent@example.org',CASE WHEN $3 THEN DATE '2010-02-01' END,CASE WHEN $3 THEN now() END)`, id, uid, withdrawn)
		at := time.Date(2033, 3, 1, 0, 0, 0, 0, time.FixedZone("JST", 9*3600))
		for i, instant := range []time.Time{at.Add(-time.Second), at} {
			_, err := q.ClearExpiredGuardianEmails(context.Background(), instant)
			if err != nil {
				t.Fatal(err)
			}
			var present bool
			queryRowArgs(t, "SELECT guardian_email IS NOT NULL FROM minor_purchase_declarations WHERE id=$1", []any{id}, &present)
			if present != (i == 0) {
				t.Fatal("wrong expiry")
			}
		}
	}
}

func TestGuardianPremiumPurchase(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	coach, tc := onDutyCoach(t, h, admin)
	setPremiumPrice(t, coach, 8000)
	_, tu := demoUser(t, h, time.Date(time.Now().Year()-15, 1, 1, 0, 0, 0, 0, time.UTC))
	body := premiumBody(t, h, tu, coach, g("practice", 5))
	delete(body, "guardian_email")
	if r := doJSON(t, h, "POST", "/v1/coaching/requests", tu, body); r.Code != 422 || !strings.Contains(r.Body.String(), "guardian_email_required") {
		t.Fatal(r.Body.String())
	}
	email := guardianEmail()
	body["guardian_email"] = email
	created := createPremium(t, h, tu, body, "pi_card_guardian_premium")
	if mailsTo(email) != 1 {
		t.Fatal("missing premium purchase notice")
	}
	for _, v := range []struct{ path, tok string }{{"/v1/admin/coaching/payments/" + created.ID + "/guardian", admin}, {"/v1/coach/requests/" + created.ID, tc}} {
		r := doJSON(t, h, "GET", v.path, v.tok, nil)
		if r.Code != 200 || strings.Contains(r.Body.String(), email) != (v.tok == admin) || strings.Contains(r.Body.String(), `"athlete_minor":true`) != (v.tok == tc) {
			t.Fatal(r.Body.String())
		}
	}
}

func TestGuardianEmailYearOnlyExpiry(t *testing.T) {
	h := setup(t)
	uid, _ := demoRequester(t, h, adminToken(t, h))
	execSQLArgs(t, "UPDATE profiles SET birth_month=NULL,birth_year=2011 WHERE id=$1", uid)
	id := uuid.New()
	execSQLArgs(t, `INSERT INTO minor_purchase_declarations(id,minor_id,ref_type,ref_id,text_version,guardian_email)
 VALUES($1,$2,'review',$1,'purchase-notice-2026-12-10','parent@example.org')`, id, uid)
	q := db.New(openPool(t))
	boundary := time.Date(2035, 1, 1, 0, 0, 0, 0, time.FixedZone("JST", 9*3600))
	for i, at := range []time.Time{boundary.Add(-time.Second), boundary} {
		if _, err := q.ClearExpiredGuardianEmails(context.Background(), at); err != nil {
			t.Fatal(err)
		}
		var present bool
		queryRowArgs(t, "SELECT guardian_email IS NOT NULL FROM minor_purchase_declarations WHERE id=$1", []any{id}, &present)
		if present != (i == 0) {
			t.Fatal("wrong year-only expiry")
		}
	}
}
