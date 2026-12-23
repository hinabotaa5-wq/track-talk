package httpx_test

// 本体 #2344（同種バグ調査 B-2）：退会でチャージバック（異議の申立て）の証拠が消えないようにする。
// (a) 未解決の異議・保全ホールドがあるあいだは退会を止め、解決・解除後は退会できる。
// (b) 退会時に確定済みの支払いへ最小限の納品要約を写し、退会後の証拠パックの納品の記録を要約から組み立てる。

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/hinata/track-talk/apps/api/internal/db"
)

const disputeWithdrawMessage = "お支払いへの異議の申立てなど、運営が記録を保全して対応しているあいだは退会できません。対応が終わってから退会するか、お問い合わせからご連絡ください"

type withdrawnSummaryRow struct {
	requestID       uuid.UUID
	product         string
	requestedAt     time.Time
	deliveredAt     *time.Time
	athleteOpenedAt *time.Time
	coachID         *uuid.UUID
	withdrawnAt     time.Time
}

func withdrawnSummaryFor(t *testing.T, where string, arg any) (withdrawnSummaryRow, bool) {
	t.Helper()
	var n int
	queryRowArgs(t, `SELECT count(*) FROM withdraw_delivery_summaries WHERE `+where, []any{arg}, &n)
	if n == 0 {
		return withdrawnSummaryRow{}, false
	}
	var s withdrawnSummaryRow
	queryRowArgs(t, `SELECT request_id, product, requested_at, delivered_at, athlete_opened_at, coach_id, withdrawn_at FROM withdraw_delivery_summaries WHERE `+where,
		[]any{arg}, &s.requestID, &s.product, &s.requestedAt, &s.deliveredAt, &s.athleteOpenedAt, &s.coachID, &s.withdrawnAt)
	return s, true
}

func withdrawMe(t *testing.T, h http.Handler, tok string) (int, string) {
	t.Helper()
	rec := doJSON(t, h, http.MethodDelete, "/v1/me", tok, map[string]string{"confirm": "退会する"})
	return rec.Code, rec.Body.String()
}

func expectDisputeBlocked(t *testing.T, what string, code int, body string) {
	t.Helper()
	if code != http.StatusConflict || errorCodeOf(body) != "dispute_in_progress" || !strings.Contains(body, disputeWithdrawMessage) {
		t.Fatalf("%s: %d %s, want 409 dispute_in_progress", what, code, body)
	}
}

func errorCodeOf(body string) string {
	var out struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal([]byte(body), &out)
	return out.Error.Code
}

type evidencePackView struct {
	Reviews []struct {
		RequestID string `json:"request_id"`
	} `json:"reviews"`
	Summaries []struct {
		RequestID       string     `json:"request_id"`
		Product         string     `json:"product"`
		DeliveredAt     *time.Time `json:"delivered_at"`
		AthleteOpenedAt *time.Time `json:"athlete_opened_at"`
		CoachID         *string    `json:"coach_id"`
	} `json:"withdrawn_delivery_summaries"`
	Deliveries []struct {
		Kind        string    `json:"kind"`
		OrderID     string    `json:"order_id"`
		ReferenceID string    `json:"reference_id"`
		Digest      string    `json:"digest"`
		OccurredAt  time.Time `json:"occurred_at"`
	} `json:"delivery_records"`
}

func evidencePack(t *testing.T, h http.Handler, admin, dispute string) (evidencePackView, string) {
	t.Helper()
	rec := doJSON(t, h, http.MethodGet, "/v1/admin/coaching/fraud/disputes/"+dispute+"/evidence-pack", admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("pack %d %s", rec.Code, rec.Body.String())
	}
	var v evidencePackView
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	return v, rec.Body.String()
}

func withdrawQueries(t *testing.T) (*db.Queries, func()) {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	return db.New(conn), func() { conn.Close(ctx) }
}

// テスト1〜5・10：異議の申立て中・保全ホールド中は退会が止まり、依頼・回答・支払いは消えない。
// 解決・解除後は退会でき、確定済みの支払いに納品要約が写る（文章・氏名・連絡先は入らない）。
// 退会後に証拠パックを取り出すと、納品の記録が要約から組み立てられる。
func TestWithdrawKeepsChargebackEvidence(t *testing.T) {
	h := setup(t)
	tadmin := adminToken(t, h)
	requesterID, coachID := uuid.New(), uuid.New()
	tu := token(t, requesterID)
	if rec := doJSON(t, h, http.MethodGet, "/v1/me", tu, nil); rec.Code != http.StatusOK {
		t.Fatalf("me %d", rec.Code)
	}
	execSQLArgs(t, `INSERT INTO profiles(id) VALUES ($1)`, coachID)
	review := seedReview(t, requesterID, coachID, "returned", "3 days", "", "3 days")
	execSQLArgs(t, `UPDATE review_requests SET athlete_opened_at = returned_at + interval '2 hours', plan='standard' WHERE id=$1`, review.id)
	var returnedAt, createdAt time.Time
	queryRowArgs(t, `SELECT returned_at, created_at FROM review_requests WHERE id=$1`, []any{review.id}, &returnedAt, &createdAt)
	intent := "pi_wd_" + uuid.NewString()
	dispute := "dp_wd_" + uuid.NewString()
	execSQLArgs(t, `INSERT INTO review_payments (id, request_id, payer_id, method, amount_yen, checkout_session_id, checkout_url, session_expires_at, payment_intent_id, status, captured_at)
		VALUES (gen_random_uuid(), $1, $2, 'card', 5000, 'cs_'||gen_random_uuid(), 'https://checkout.example', now(), $3, 'captured', now() - interval '4 days')`, review.id, requesterID, intent)
	var paymentID uuid.UUID
	queryRowArgs(t, `SELECT id FROM review_payments WHERE payment_intent_id=$1`, []any{intent}, &paymentID)
	execSQLArgs(t, `INSERT INTO fraud_disputes(dispute_id,payment_intent_id,amount_minor,currency,status,reason) VALUES($1,$2,5000,'JPY','needs_response','product_not_received')`, dispute, intent)

	kept := func(what string) {
		t.Helper()
		for _, c := range []struct{ q, id string }{
			{`SELECT count(*) FROM profiles WHERE id=$1`, requesterID.String()},
			{`SELECT count(*) FROM review_requests WHERE id=$1`, review.id},
			{`SELECT count(*) FROM review_responses WHERE request_id=$1`, review.id},
			{`SELECT count(*) FROM review_payments WHERE request_id=$1`, review.id},
		} {
			if n := scalar(t, c.q, c.id); n != 1 {
				t.Fatalf("%s: %q = %d", what, c.q, n)
			}
		}
		if _, ok := withdrawnSummaryFor(t, `review_payment_id=$1`, paymentID); ok {
			t.Fatalf("%s: summary written on a blocked withdraw", what)
		}
	}

	// 1. 未解決の異議（Stripe の未解決の状態はどれも）があると止まる。
	for _, status := range []string{"needs_response", "under_review", "warning_needs_response", "warning_under_review"} {
		execSQLArgs(t, `UPDATE fraud_disputes SET status=$2 WHERE dispute_id=$1`, dispute, status)
		code, body := withdrawMe(t, h, tu)
		expectDisputeBlocked(t, "dispute "+status, code, body)
		kept("dispute " + status)
	}
	// 依頼が消えて支払いだけ残っていても、払った人で結んで止める（ブロッカーのクエリで確かめる）。
	q, done := withdrawQueries(t)
	defer done()
	ctx := context.Background()
	b, err := q.WithdrawBlockers(ctx, requesterID)
	if err != nil || !b.OpenDispute || b.RetentionHold {
		t.Fatalf("blockers %+v %v", b, err)
	}
	// ほかの利用者（担当コーチ）は、添削の依頼が退会で消えないので止めない。
	if b, err := q.WithdrawBlockers(ctx, coachID); err != nil || b.OpenDispute || b.RetentionHold {
		t.Fatalf("coach blockers %+v %v", b, err)
	}

	// 2. 異議が解決しても、保全ホールドが立っていれば止まる。
	execSQLArgs(t, `UPDATE fraud_disputes SET status='won' WHERE dispute_id=$1`, dispute)
	execSQLArgs(t, `UPDATE review_requests SET retention_hold_at=now() WHERE id=$1`, review.id)
	code, body := withdrawMe(t, h, tu)
	expectDisputeBlocked(t, "retention hold", code, body)
	kept("retention hold")

	// 3. 解決・解除後は退会できる。
	execSQLArgs(t, `UPDATE review_requests SET retention_hold_at=NULL WHERE id=$1`, review.id)
	if code, body := withdrawMe(t, h, tu); code != http.StatusOK {
		t.Fatalf("withdraw after resolution %d %s", code, body)
	}
	if n := scalar(t, `SELECT count(*) FROM review_requests WHERE id=$1`, review.id); n != 0 {
		t.Fatal("request kept after withdraw")
	}

	// 4. 支払い行に最小限の納品要約が写る。
	s, ok := withdrawnSummaryFor(t, `review_payment_id=$1`, paymentID)
	if !ok {
		t.Fatal("no summary")
	}
	if s.requestID.String() != review.id || s.product != "standard" || !s.requestedAt.Equal(createdAt) ||
		s.deliveredAt == nil || !s.deliveredAt.Equal(returnedAt) || s.athleteOpenedAt == nil || !s.athleteOpenedAt.Equal(returnedAt.Add(2*time.Hour)) ||
		s.coachID == nil || *s.coachID != coachID || time.Since(s.withdrawnAt) > time.Minute {
		t.Fatalf("summary %+v", s)
	}
	// 要約の表には、ID・区分・時刻の列しかない（文章・氏名・連絡先を入れる列が無い）。
	var cols []string
	queryRowArgs(t, `SELECT array_agg(column_name::text ORDER BY ordinal_position) FROM information_schema.columns WHERE table_name='withdraw_delivery_summaries'`, nil, &cols)
	if strings.Join(cols, ",") != "id,review_payment_id,order_id,request_id,product,requested_at,delivered_at,athlete_opened_at,coach_id,withdrawn_at" {
		t.Fatalf("summary columns %v", cols)
	}

	// 5. 退会後に証拠パックを取り出すと、要約から納品の記録が組み立てられる。
	execSQLArgs(t, `UPDATE fraud_disputes SET status='needs_response' WHERE dispute_id=$1`, dispute)
	pack, raw := evidencePack(t, h, tadmin, dispute)
	if len(pack.Reviews) != 0 || len(pack.Summaries) != 1 || pack.Summaries[0].RequestID != review.id || pack.Summaries[0].Product != "standard" ||
		pack.Summaries[0].DeliveredAt == nil || pack.Summaries[0].AthleteOpenedAt == nil || pack.Summaries[0].CoachID == nil || *pack.Summaries[0].CoachID != coachID.String() {
		t.Fatalf("pack summaries %s", raw)
	}
	if len(pack.Deliveries) != 1 || pack.Deliveries[0].Kind != "delivery" || pack.Deliveries[0].OrderID != intent ||
		pack.Deliveries[0].ReferenceID != "review_request:"+review.id || len(pack.Deliveries[0].Digest) != 64 ||
		!pack.Deliveries[0].OccurredAt.Equal(returnedAt) {
		t.Fatalf("pack deliveries %s", raw)
	}
	for _, banned := range []string{"よいところ", "直すところ", "ドリル", requesterID.String()} {
		if strings.Contains(raw, banned) {
			t.Fatalf("pack contains %q", banned)
		}
	}
	// 取り出し直しても指紋は変わらず、既存の証拠保存の形式でそのまま保存できる。
	again, _ := evidencePack(t, h, tadmin, dispute)
	if again.Deliveries[0].Digest != pack.Deliveries[0].Digest {
		t.Fatal("digest changed")
	}
	d := pack.Deliveries[0]
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/fraud/evidence", tadmin, map[string]any{
		"order_id": d.OrderID, "kind": d.Kind, "reference_id": d.ReferenceID, "digest": d.Digest, "occurred_at": d.OccurredAt,
	}); rec.Code != http.StatusOK {
		t.Fatalf("record %d %s", rec.Code, rec.Body.String())
	}
}

// テスト6・8（コーチ）：コーチの退会では添削の依頼は消えない（担当が外れるだけ）ので、保全中の依頼があっても止めず、
// 外れるコーチ ID を要約に写す。依頼行が残る間の証拠パックは従来どおり実物から組み立て、要約で変わらない。
// あとで選手が退会しても、先に写したコーチ ID・返却日時は上書きされない。
func TestCoachWithdrawCopiesSummaryWithoutBlockingHeldReview(t *testing.T) {
	h := setup(t)
	tadmin := adminToken(t, h)
	requesterID, coachID := uuid.New(), uuid.New()
	tu, tc := token(t, requesterID), token(t, coachID)
	for _, tok := range []string{tu, tc} {
		if rec := doJSON(t, h, http.MethodGet, "/v1/me", tok, nil); rec.Code != http.StatusOK {
			t.Fatalf("me %d", rec.Code)
		}
	}
	review := seedReview(t, requesterID, coachID, "returned", "3 days", "", "3 days")
	execSQLArgs(t, `UPDATE review_requests SET retention_hold_at=now(), plan='premium' WHERE id=$1`, review.id)
	intent := "pi_wdc_" + uuid.NewString()
	dispute := "dp_wdc_" + uuid.NewString()
	execSQLArgs(t, `INSERT INTO review_payments (id, request_id, payer_id, method, amount_yen, checkout_session_id, checkout_url, session_expires_at, payment_intent_id, status, captured_at)
		VALUES (gen_random_uuid(), $1, $2, 'card', 5000, 'cs_'||gen_random_uuid(), 'https://checkout.example', now(), $3, 'captured', now() - interval '4 days')`, review.id, requesterID, intent)
	var paymentID uuid.UUID
	queryRowArgs(t, `SELECT id FROM review_payments WHERE payment_intent_id=$1`, []any{intent}, &paymentID)
	execSQLArgs(t, `INSERT INTO fraud_disputes(dispute_id,payment_intent_id,amount_minor,currency,status,reason) VALUES($1,$2,5000,'JPY','needs_response','fraudulent')`, dispute, intent)

	before, _ := evidencePack(t, h, tadmin, dispute)
	if len(before.Reviews) != 1 || len(before.Deliveries) != 1 || len(before.Summaries) != 0 {
		t.Fatalf("before %+v", before)
	}
	if code, body := withdrawMe(t, h, tc); code != http.StatusOK {
		t.Fatalf("coach withdraw %d %s", code, body)
	}
	var coachLeft *uuid.UUID
	queryRowArgs(t, `SELECT coach_id FROM review_requests WHERE id=$1`, []any{review.id}, &coachLeft)
	if coachLeft != nil {
		t.Fatal("coach still attached")
	}
	s, ok := withdrawnSummaryFor(t, `review_payment_id=$1`, paymentID)
	if !ok || s.coachID == nil || *s.coachID != coachID || s.product != "premium" || s.deliveredAt == nil {
		t.Fatalf("coach summary %+v %v", s, ok)
	}
	// 6. 依頼行が残っている間は、要約があっても証拠パックは変わらない。
	after, raw := evidencePack(t, h, tadmin, dispute)
	if len(after.Reviews) != 1 || len(after.Summaries) != 0 || len(after.Deliveries) != 1 ||
		after.Deliveries[0].Digest != before.Deliveries[0].Digest || after.Deliveries[0].ReferenceID != before.Deliveries[0].ReferenceID {
		t.Fatalf("pack changed by summary: %s", raw)
	}

	// 選手は保全中・異議中なので止まる。解決・解除後に退会すると、先に写したコーチ ID と退会日時は残る。
	code, body := withdrawMe(t, h, tu)
	expectDisputeBlocked(t, "requester", code, body)
	execSQLArgs(t, `UPDATE fraud_disputes SET status='lost' WHERE dispute_id=$1`, dispute)
	execSQLArgs(t, `UPDATE review_requests SET retention_hold_at=NULL WHERE id=$1`, review.id)
	if code, body := withdrawMe(t, h, tu); code != http.StatusOK {
		t.Fatalf("requester withdraw %d %s", code, body)
	}
	s2, _ := withdrawnSummaryFor(t, `review_payment_id=$1`, paymentID)
	if s2.coachID == nil || *s2.coachID != coachID || !s2.withdrawnAt.Equal(s.withdrawnAt) || s2.deliveredAt == nil || !s2.deliveredAt.Equal(*s.deliveredAt) {
		t.Fatalf("summary overwritten %+v -> %+v", s, s2)
	}
	pack, raw := evidencePack(t, h, tadmin, dispute)
	if len(pack.Reviews) != 0 || len(pack.Summaries) != 1 || len(pack.Deliveries) != 1 || pack.Summaries[0].CoachID == nil {
		t.Fatalf("pack after both withdrew %s", raw)
	}
}

// テスト8（契約）：サポートプランの契約は、選手・コーチのどちらの退会でも消えるので、
// 契約に保全ホールドが立っているか、契約の支払いに未解決の異議があれば、コーチも止める。
func TestWithdrawBlockersForHeldOrDisputedContract(t *testing.T) {
	h, _ := setupStripe(t)
	tu, _, contractID := adultAccepted(t, h)
	_ = tu
	checkout(t, h, tu, contractID)
	intent := "pi_wd_contract_" + uuid.NewString()
	paidSession(t, h, sessionIDFor(t, contractID), intent, 8000)
	var coachID, requesterID uuid.UUID
	queryRowArgs(t, `SELECT coach_id, requester_id FROM coaching_contracts WHERE id=$1`, []any{contractID}, &coachID, &requesterID)
	q, done := withdrawQueries(t)
	defer done()
	ctx := context.Background()
	check := func(what string, wantDispute, wantHold bool) {
		t.Helper()
		for _, uid := range []uuid.UUID{coachID, requesterID} {
			b, err := q.WithdrawBlockers(ctx, uid)
			if err != nil || b.OpenDispute != wantDispute || b.RetentionHold != wantHold {
				t.Fatalf("%s (%s): %+v %v", what, uid, b, err)
			}
		}
	}
	check("none", false, false)
	execSQLArgs(t, `UPDATE coaching_contracts SET retention_hold_at=now() WHERE id=$1`, contractID)
	check("held", false, true)
	execSQLArgs(t, `UPDATE coaching_contracts SET retention_hold_at=NULL WHERE id=$1`, contractID)
	dispute := "dp_wd_contract_" + uuid.NewString()
	execSQLArgs(t, `INSERT INTO fraud_disputes(dispute_id,payment_intent_id,amount_minor,currency,status) VALUES($1,$2,8000,'JPY','under_review')`, dispute, intent)
	check("disputed", true, false)
	execSQLArgs(t, `UPDATE fraud_disputes SET status='warning_closed' WHERE dispute_id=$1`, dispute)
	check("closed", false, false)
}

// テスト4・5（USD）：米国の注文は取引記録が退会後も残るので、そちらに要約を写し、証拠パックの納品の記録に使う。
func TestWithdrawCopiesUSDOrderSummary(t *testing.T) {
	h := setup(t)
	tadmin := adminToken(t, h)
	requesterID, coachID := uuid.New(), uuid.New()
	tu := token(t, requesterID)
	if rec := doJSON(t, h, http.MethodGet, "/v1/me", tu, nil); rec.Code != http.StatusOK {
		t.Fatalf("me %d", rec.Code)
	}
	execSQLArgs(t, `INSERT INTO profiles(id) VALUES ($1)`, coachID)
	review := seedReview(t, requesterID, coachID, "returned", "2 days", "", "2 days")
	intent := "pi_wd_usd_" + uuid.NewString()
	execSQLArgs(t, `INSERT INTO order_records (order_id, user_id, coach_id, product, contracted_at, declared_country, declared_state, currency, price_minor, charged_minor, payment_id, retain_until)
		VALUES ($1, $2, $3, 'standard', now() - interval '3 days', 'US', 'KY', 'USD', 5000, 5000, $4, (now() + interval '7 years')::date)`, review.id, requesterID, coachID, intent)
	dispute := "dp_wd_usd_" + uuid.NewString()
	execSQLArgs(t, `INSERT INTO fraud_disputes(dispute_id,order_id,payment_intent_id,amount_minor,currency,status) VALUES($1,$2,$3,5000,'USD','needs_response')`, dispute, review.id, intent)
	code, body := withdrawMe(t, h, tu)
	expectDisputeBlocked(t, "usd dispute", code, body)
	execSQLArgs(t, `UPDATE fraud_disputes SET status='won' WHERE dispute_id=$1`, dispute)
	if code, body := withdrawMe(t, h, tu); code != http.StatusOK {
		t.Fatalf("withdraw %d %s", code, body)
	}
	s, ok := withdrawnSummaryFor(t, `order_id=$1`, review.id)
	if !ok || s.requestID.String() != review.id || s.deliveredAt == nil || s.coachID == nil || *s.coachID != coachID {
		t.Fatalf("usd summary %+v %v", s, ok)
	}
	pack, raw := evidencePack(t, h, tadmin, dispute)
	if len(pack.Summaries) != 1 || len(pack.Deliveries) != 1 || pack.Deliveries[0].OrderID != review.id ||
		pack.Deliveries[0].ReferenceID != "review_request:"+review.id {
		t.Fatalf("usd pack %s", raw)
	}
}

// テスト7：依頼行が消えた支払いでは、保全の対象を「対象なし」として引き、エラーにしない。
// 追加相談の元の依頼が消えていても、無い依頼にホールドを立てにいかず、異議の受信は成功する。
// 証拠パックには、残っている相談の回答日時を納品の記録として載せる。
func TestDisputeRetentionTargetsSkipWithdrawnRoots(t *testing.T) {
	h, _ := setupStripe(t)
	tadmin := adminToken(t, h)
	requesterID, coachID := uuid.New(), uuid.New()
	tu := token(t, requesterID)
	if rec := doJSON(t, h, http.MethodGet, "/v1/me", tu, nil); rec.Code != http.StatusOK {
		t.Fatalf("me %d", rec.Code)
	}
	execSQLArgs(t, `INSERT INTO profiles(id) VALUES ($1)`, coachID)
	review := seedReview(t, requesterID, coachID, "returned", "3 days", "", "3 days")
	reviewIntent := "pi_gone_review_" + uuid.NewString()
	consultIntent := "pi_gone_consult_" + uuid.NewString()
	execSQLArgs(t, `INSERT INTO review_payments (id, request_id, payer_id, method, amount_yen, checkout_session_id, checkout_url, session_expires_at, payment_intent_id, status, captured_at)
		VALUES (gen_random_uuid(), $1, $2, 'card', 5000, 'cs_'||gen_random_uuid(), 'https://checkout.example', now(), $3, 'captured', now())`, review.id, requesterID, reviewIntent)
	var consultID uuid.UUID
	queryRowArgs(t, `INSERT INTO coaching_consultations (id, review_request_id, requester_id, coach_id, request_key, minor, funding, price_yen, share_percent, question, status, payment_state, paid_at, answered_at, closed_at, answer, video_public_id, payment_intent_id)
		VALUES (gen_random_uuid(), $1, $2, $3, gen_random_uuid(), false, 'cash', 600, 70, '質問', 'answered', 'paid', now() - interval '2 days', now() - interval '1 day', now() - interval '1 day', '回答', $4, $5) RETURNING id`,
		[]any{review.id, requesterID, coachID, coachingVideoID(), consultIntent}, &consultID)

	q, done := withdrawQueries(t)
	defer done()
	ctx := context.Background()
	for _, intent := range []string{reviewIntent, consultIntent} {
		if targets, err := q.ListDisputeRetentionTargets(ctx, intent); err != nil || len(targets) != 1 {
			t.Fatalf("targets before %s: %+v %v", intent, targets, err)
		}
	}
	// 退会で依頼行が消えた状態（支払いは request_id が NULL、相談は元の依頼の ID だけが残る）。
	execSQLArgs(t, `DELETE FROM review_requests WHERE id=$1`, review.id)
	for _, intent := range []string{reviewIntent, consultIntent} {
		if targets, err := q.ListDisputeRetentionTargets(ctx, intent); err != nil || len(targets) != 0 {
			t.Fatalf("targets after %s: %+v %v", intent, targets, err)
		}
	}
	dispute := "dp_gone_consult_" + uuid.NewString()
	rec := stripeWebhook(t, h, testWebhookSecret, "charge.dispute.created", map[string]any{
		"id": dispute, "amount": 600, "reason": "fraudulent", "payment_intent": consultIntent,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("dispute webhook %d %s", rec.Code, rec.Body.String())
	}
	pack, raw := evidencePack(t, h, tadmin, dispute)
	if len(pack.Reviews) != 0 || len(pack.Deliveries) != 1 || pack.Deliveries[0].ReferenceID != "coaching_consultation:"+consultID.String() || len(pack.Deliveries[0].Digest) != 64 {
		t.Fatalf("consultation pack %s", raw)
	}
	if strings.Contains(raw, "回答") || strings.Contains(raw, "質問") {
		t.Fatalf("pack contains consultation text: %s", raw)
	}
}
