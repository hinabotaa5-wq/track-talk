package httpx_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// #2186：返却済みの依頼について、返却・閲覧・支払いの記録を異議対応の証拠として取り出せる。
// 本文・氏名は入れず、提出用の証拠記録（delivery）は既存の証拠保存の形式でそのまま保存できる。
func TestChargebackEvidencePackForReturnedReview(t *testing.T) {
	h, _ := setupStripeConfig(t, nil)
	tadmin := adminToken(t, h)
	requesterID, coachID := uuid.New(), uuid.New()
	tu := token(t, requesterID)
	if rec := doJSON(t, h, http.MethodGet, "/v1/me", tu, nil); rec.Code != http.StatusOK {
		t.Fatalf("me %d", rec.Code)
	}
	execSQLArgs(t, `INSERT INTO profiles(id) VALUES ($1)`, coachID)
	review := seedReview(t, requesterID, coachID, "returned", "3 days", "", "3 days")
	execSQLArgs(t, `UPDATE review_requests SET athlete_opened_at = returned_at + interval '2 hours' WHERE id=$1`, review.id)
	intent := "pi_evidence_" + uuid.NewString()
	dispute := "dp_evidence_" + uuid.NewString()
	execSQLArgs(t, `INSERT INTO review_payments (id, request_id, payer_id, method, amount_yen, checkout_session_id, checkout_url, session_expires_at, payment_intent_id, status, captured_at)
		VALUES (gen_random_uuid(), $1, $2, 'card', 5000, 'cs_'||gen_random_uuid(), 'https://checkout.example', now(), $3, 'captured', now() - interval '4 days')`, review.id, requesterID, intent)
	execSQLArgs(t, `INSERT INTO fraud_disputes(dispute_id,payment_intent_id,amount_minor,currency,status,reason) VALUES($1,$2,5000,'JPY','needs_response','product_not_received')`, dispute, intent)

	path := "/v1/admin/coaching/fraud/disputes/" + dispute + "/evidence-pack"
	if rec := doJSON(t, h, http.MethodGet, path, tu, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("non-admin %d", rec.Code)
	}
	rec := doJSON(t, h, http.MethodGet, path, tadmin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("pack %d %s", rec.Code, rec.Body.String())
	}
	var pack struct {
		DisputeStatus string `json:"dispute_status"`
		Payments      []struct {
			Source string     `json:"source"`
			Status string     `json:"status"`
			PaidAt *time.Time `json:"paid_at"`
		} `json:"payments"`
		Reviews []struct {
			RequestID       string     `json:"request_id"`
			ReturnedAt      *time.Time `json:"returned_at"`
			AthleteOpenedAt *time.Time `json:"athlete_opened_at"`
		} `json:"reviews"`
		Deliveries []struct {
			Kind        string    `json:"kind"`
			OrderID     string    `json:"order_id"`
			ReferenceID string    `json:"reference_id"`
			Digest      string    `json:"digest"`
			OccurredAt  time.Time `json:"occurred_at"`
		} `json:"delivery_records"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &pack); err != nil {
		t.Fatal(err)
	}
	if pack.DisputeStatus != "needs_response" || len(pack.Payments) != 1 || pack.Payments[0].Source != "review" || pack.Payments[0].Status != "captured" || pack.Payments[0].PaidAt == nil {
		t.Fatalf("payments %+v", pack)
	}
	if len(pack.Reviews) != 1 || pack.Reviews[0].RequestID != review.id || pack.Reviews[0].ReturnedAt == nil || pack.Reviews[0].AthleteOpenedAt == nil {
		t.Fatalf("reviews %+v", pack.Reviews)
	}
	if len(pack.Deliveries) != 1 || pack.Deliveries[0].Kind != "delivery" || pack.Deliveries[0].OrderID != intent ||
		pack.Deliveries[0].ReferenceID != "review_request:"+review.id || len(pack.Deliveries[0].Digest) != 64 {
		t.Fatalf("deliveries %+v", pack.Deliveries)
	}
	for _, banned := range []string{"よいところ", "直すところ", "ドリル"} {
		if strings.Contains(rec.Body.String(), banned) {
			t.Fatalf("pack contains response text %q", banned)
		}
	}
	// 同じ記録からは同じ指紋になる（取り出し直しても変わらない）。
	again := doJSON(t, h, http.MethodGet, path, tadmin, nil)
	var pack2 struct {
		Deliveries []struct {
			Digest string `json:"digest"`
		} `json:"delivery_records"`
	}
	if err := json.Unmarshal(again.Body.Bytes(), &pack2); err != nil || len(pack2.Deliveries) != 1 || pack2.Deliveries[0].Digest != pack.Deliveries[0].Digest {
		t.Fatalf("digest changed: %s", again.Body.String())
	}
	// 既存の証拠保存の形式で、そのまま保存できる。
	d := pack.Deliveries[0]
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/fraud/evidence", tadmin, map[string]any{
		"order_id": d.OrderID, "kind": d.Kind, "reference_id": d.ReferenceID, "digest": d.Digest, "occurred_at": d.OccurredAt,
	}); rec.Code != http.StatusOK {
		t.Fatalf("record %d %s", rec.Code, rec.Body.String())
	}
	var n int
	queryRowArgs(t, `SELECT count(*) FROM admin_actions WHERE action='fraud_evidence.export' AND target_id=$1`, []any{dispute}, &n)
	if n != 2 {
		t.Fatalf("export audit rows = %d", n)
	}
	if rec := doJSON(t, h, http.MethodGet, "/v1/admin/coaching/fraud/disputes/dp_missing/evidence-pack", tadmin, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("missing dispute %d", rec.Code)
	}
}

// #2186：引戻しが確定（lost）した支払いがある利用者は新規の申込みを止める。
// 申立て中（needs_response）・代金が戻った（won）異議では止めない。後から won になれば外れる。
func TestLostChargebackBlocksRepurchase(t *testing.T) {
	h, _ := setupStripeConfig(t, nil)
	requesterID, coachID := uuid.New(), uuid.New()
	tu := token(t, requesterID)
	if rec := doJSON(t, h, http.MethodGet, "/v1/me", tu, nil); rec.Code != http.StatusOK {
		t.Fatalf("me %d", rec.Code)
	}
	execSQLArgs(t, `INSERT INTO profiles(id) VALUES ($1)`, coachID)
	review := seedReview(t, requesterID, coachID, "returned", "3 days", "", "3 days")
	intent := "pi_lost_" + uuid.NewString()
	dispute := "dp_lost_" + uuid.NewString()
	execSQLArgs(t, `INSERT INTO review_payments (id, request_id, payer_id, method, amount_yen, checkout_session_id, checkout_url, session_expires_at, payment_intent_id, status, captured_at)
		VALUES (gen_random_uuid(), $1, $2, 'card', 5000, 'cs_'||gen_random_uuid(), 'https://checkout.example', now(), $3, 'captured', now())`, review.id, requesterID, intent)
	execSQLArgs(t, `INSERT INTO fraud_disputes(dispute_id,payment_intent_id,amount_minor,currency,status) VALUES($1,$2,5000,'JPY','needs_response')`, dispute, intent)

	create := func() string {
		t.Helper()
		rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tu, map[string]any{})
		return errorCode(rec)
	}
	if code := create(); code == "chargeback_lost" {
		t.Fatal("open dispute must not block")
	}
	execSQLArgs(t, `UPDATE fraud_disputes SET status='lost' WHERE dispute_id=$1`, dispute)
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tu, map[string]any{})
	if rec.Code != http.StatusUnprocessableEntity || errorCode(rec) != "chargeback_lost" {
		t.Fatalf("lost dispute: %d %s", rec.Code, rec.Body.String())
	}
	// 依頼が消えて支払いだけ残っても（払った人で結ぶ）止まる。
	execSQLArgs(t, `UPDATE review_payments SET request_id=NULL WHERE payment_intent_id=$1`, intent)
	if code := create(); code != "chargeback_lost" {
		t.Fatalf("payer link: %s", code)
	}
	// ほかの利用者は止めない。
	other := token(t, uuid.New())
	if rec := doJSON(t, h, http.MethodGet, "/v1/me", other, nil); rec.Code != http.StatusOK {
		t.Fatalf("me other %d", rec.Code)
	}
	if code := errorCode(doJSON(t, h, http.MethodPost, "/v1/coaching/requests", other, map[string]any{})); code == "chargeback_lost" {
		t.Fatal("other user blocked")
	}
	execSQLArgs(t, `UPDATE fraud_disputes SET status='won' WHERE dispute_id=$1`, dispute)
	if code := create(); code == "chargeback_lost" {
		t.Fatal("won dispute must not block")
	}
	// 追加相談の支払いの引戻し確定でも止まる。
	consultIntent := "pi_lost_consult_" + uuid.NewString()
	execSQLArgs(t, `INSERT INTO coaching_consultations (id, review_request_id, requester_id, coach_id, request_key, minor, funding, price_yen, share_percent, question, status, payment_state, paid_at, answered_at, closed_at, answer, video_public_id, payment_intent_id)
		VALUES (gen_random_uuid(), $1, $2, $3, gen_random_uuid(), false, 'cash', 600, 70, '質問', 'answered', 'paid', now(), now(), now(), '回答', $4, $5)`, review.id, requesterID, coachID, coachingVideoID(), consultIntent)
	execSQLArgs(t, `INSERT INTO fraud_disputes(dispute_id,payment_intent_id,amount_minor,currency,status) VALUES($1,$2,600,'JPY','lost')`, "dp_lost_consult_"+uuid.NewString(), consultIntent)
	if code := create(); code != "chargeback_lost" {
		t.Fatalf("consultation link: %s", code)
	}
}
