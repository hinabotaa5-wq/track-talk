package httpx_test

import (
	"net/url"
	"testing"

	"github.com/google/uuid"
)

// Issue #1755: Checkout Session と PaymentIntent（Charge に複写される）の両方の
// metadata に、コーチ別売上の合算用 coach_id と割引前基礎額 list_price が入る。

func assertCoachMetadata(t *testing.T, form url.Values, coach, listPrice string) {
	t.Helper()
	for _, prefix := range []string{"metadata", "payment_intent_data[metadata]"} {
		if got := form.Get(prefix + "[coach_id]"); got != coach {
			t.Errorf("%s[coach_id] = %q, want %q", prefix, got, coach)
		}
		if coach == "" && form.Has(prefix+"[coach_id]") {
			t.Errorf("%s[coach_id] must be absent when the coach is not decided", prefix)
		}
		if got := form.Get(prefix + "[list_price]"); got != listPrice {
			t.Errorf("%s[list_price] = %q, want %q", prefix, got, listPrice)
		}
	}
}

// 指名ありの添削依頼：指名コーチの coach_id が入る。既存の kind・ID キーは変わらない。
func TestReviewCheckoutMetadataNamesCoach(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, f := setupStripe(t)
	admin := adminToken(t, h)
	coach, _ := onDutyCoach(t, h, admin)
	_, tu := demoRequester(t, h, admin)
	id := chosenReview(t, h, tu, coach.String(), "card", false)
	form := f.lastSession()
	var base string
	queryRowArgs(t, `SELECT base_price_yen::text FROM review_requests WHERE id=$1`, []any{id}, &base)
	assertCoachMetadata(t, form, coach.String(), base)
	if form.Get("metadata[kind]") != "review" || form.Get("metadata[request_id]") != id || form.Get("metadata[payment_id]") == "" {
		t.Fatalf("existing metadata changed: %v", form)
	}
}

// 指名なしの公開依頼：支払い時点でコーチが決まらないため coach_id は付けない
// （監視側は欠落を対象外として扱い、誤合算しない）。基礎額は入る。
func TestReviewCheckoutMetadataWithoutCoach(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, f := setupStripe(t)
	admin := adminToken(t, h)
	_, _ = onDutyCoach(t, h, admin)
	_, tu := demoRequester(t, h, admin)
	paidReview(t, h, tu, "card", "pi_meta_"+uuid.NewString())
	assertCoachMetadata(t, f.lastSession(), "", "1000")
}

// 追加質問：担当コーチの coach_id と質問の価格が入る。
func TestConsultationCheckoutMetadataNamesCoach(t *testing.T) {
	h, f, owner, _, root := answeredCashReviewRoom(t, nil)
	path := "/v1/coaching/requests/" + root + "/consultations"
	c := consultationDraft(t, h, owner, path, uuid.NewString(), "次はどこを意識しますか")
	consultationAction(t, h, owner, c.ID, "submit", nil)
	var coachID, price string
	queryRowArgs(t, `SELECT coach_id::text, price_yen::text FROM coaching_consultations WHERE id=$1`, []any{c.ID}, &coachID, &price)
	if coachID == "" {
		t.Fatal("consultation has no coach")
	}
	form := f.lastSession()
	assertCoachMetadata(t, form, coachID, price)
	if form.Get("metadata[kind]") != "consultation" || form.Get("metadata[consultation_id]") != c.ID {
		t.Fatalf("existing metadata changed: %v", form)
	}
}

// パーソナル指導（継続プラン）：契約コーチの coach_id と契約価格が入る。
func TestContractCheckoutMetadataNamesCoach(t *testing.T) {
	h, f := setupStripe(t)
	tu, _, id := adultAccepted(t, h)
	checkout(t, h, tu, id)
	var coachID, price string
	queryRowArgs(t, `SELECT coach_id::text, price_yen::text FROM coaching_contracts WHERE id=$1`, []any{id}, &coachID, &price)
	form := f.lastSession()
	assertCoachMetadata(t, form, coachID, price)
	if form.Get("metadata[contract_id]") != id || form.Get("metadata[payment_id]") == "" {
		t.Fatalf("existing metadata changed: %v", form)
	}
}
