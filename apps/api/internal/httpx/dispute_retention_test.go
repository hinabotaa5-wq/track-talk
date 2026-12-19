package httpx_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
)

const disputeTitle = "支払いに異議が申し立てられました"

// disputeBodies は、運営に届いたチャージバックの通知の本文（新しい順）。
func disputeBodies(t *testing.T, admin string) []string {
	t.Helper()
	var rows []string
	queryRowArgs(t, `SELECT coalesce(array_agg(body ORDER BY created_at DESC, id), '{}') FROM notifications WHERE recipient_id=$1 AND title=$2`,
		[]any{tokenSubject(t, admin), disputeTitle}, &rows)
	return rows
}

func reviewHoldAt(t *testing.T, id string) *time.Time {
	t.Helper()
	var at *time.Time
	queryRowArgs(t, `SELECT retention_hold_at FROM review_requests WHERE id=$1`, []any{id}, &at)
	return at
}

// 本体 #1471 T1・T3：チャージバックを受けたら、通知に証拠の提出期限（日本時間）を載せ、
// その支払いの依頼（スタンダード・プレミアム・追加相談の元の依頼）と契約に保全ホールドを立てて、期限後の削除から外す。
// ホールドは管理画面の手動と同じもので、同じ操作で外せる。再送されても変わらない。
func TestDisputeHoldsVideosAndShowsEvidenceDue(t *testing.T) {
	_, deleted := retentionCloud(t)
	now := time.Now()
	h, _ := setupStripeConfig(t, func(c *config.Config) {
		c.StorageCleanupSecret = "storage-secret"
		c.Clock = func() time.Time { return now }
	})
	tadmin := adminToken(t, h)

	requesterID, coachID := uuid.New(), uuid.New()
	tu := token(t, requesterID)
	if rec := doJSON(t, h, http.MethodGet, "/v1/me", tu, nil); rec.Code != http.StatusOK {
		t.Fatalf("me %d", rec.Code)
	}
	execSQLArgs(t, `INSERT INTO profiles(id) VALUES ($1)`, coachID)

	// 依頼の支払い（返却から38日で、保持期限を過ぎた依頼）。
	paidReview := seedReview(t, requesterID, coachID, "returned", "38 days", "", "38 days")
	execSQLArgs(t, `INSERT INTO review_payments (id, request_id, payer_id, method, amount_yen, checkout_session_id, checkout_url, session_expires_at, payment_intent_id, status, captured_at)
		VALUES (gen_random_uuid(), $1, $2, 'card', 5000, 'cs_'||gen_random_uuid(), 'https://checkout.example', now(), 'pi_dispute_review', 'captured', now())`, paidReview.id, requesterID)
	// 追加相談の支払い。ホールドは元の依頼に立てる。相談の動画も残る。
	consulted := seedReview(t, requesterID, coachID, "returned", "38 days", "", "38 days")
	consultQ := coachingVideoID()
	execSQLArgs(t, `INSERT INTO coaching_consultations (id, review_request_id, requester_id, coach_id, request_key, minor, funding, price_yen, share_percent, question, status, payment_state, paid_at, answered_at, closed_at, answer, video_public_id, payment_intent_id)
		VALUES (gen_random_uuid(), $1, $2, $3, gen_random_uuid(), false, 'cash', 600, 70, '質問', 'answered', 'paid', now() - interval '20 days', now() - interval '20 days', now() - interval '20 days', '回答', $4, 'pi_dispute_consult')`,
		consulted.id, requesterID, coachID, consultQ)
	// 比べるための、異議のない依頼（消える）。
	control := seedReview(t, requesterID, coachID, "returned", "38 days", "", "38 days")

	// サポートプランの支払い。終わって31日（本来は消える）。
	tuc, _, contractID := adultAccepted(t, h)
	checkout(t, h, tuc, contractID)
	paidSession(t, h, sessionIDFor(t, contractID), "pi_dispute_contract", 8000)
	contractVideo := signedCoachingVideo(t, h, tuc)
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/contracts/"+contractID+"/messages", tuc, map[string]any{"video_public_id": contractVideo}); rec.Code != http.StatusCreated {
		t.Fatalf("send video %d %s", rec.Code, rec.Body.String())
	}
	execSQLArgs(t, `UPDATE coaching_contracts SET status='ended', ends_at=now()-interval '31 days' WHERE id=$1`, contractID)

	// 2026-12-20 00:00 UTC ＝ 日本時間 09:00。
	due := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC).Unix()
	dispute := func(id, intent string) {
		t.Helper()
		rec := stripeWebhook(t, h, testWebhookSecret, "charge.dispute.created", map[string]any{
			"id": id, "amount": 5000, "reason": "fraudulent", "payment_intent": intent,
			"evidence_details": map[string]any{"due_by": due, "has_evidence": false},
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("dispute %s %d %s", intent, rec.Code, rec.Body.String())
		}
	}
	dispute("dp_review", "pi_dispute_review")
	bodies := disputeBodies(t, tadmin)
	if len(bodies) != 1 || !strings.Contains(bodies[0], "2026年12月20日 09:00（日本時間）") ||
		!strings.Contains(bodies[0], "保全ホールドを自動で立てました（動画添削 1件）") {
		t.Fatalf("review dispute body %q", bodies)
	}
	first := reviewHoldAt(t, paidReview.id)
	if first == nil {
		t.Fatal("review not held")
	}
	// 再送されても、ホールドの時刻は変わらない。
	dispute("dp_review", "pi_dispute_review")
	if again := reviewHoldAt(t, paidReview.id); again == nil || !again.Equal(*first) {
		t.Fatalf("hold moved %v %v", first, again)
	}
	if n := len(disputeBodies(t, tadmin)); n != 1 {
		t.Fatalf("retry added a notification %d", n)
	}

	dispute("dp_consult", "pi_dispute_consult")
	if reviewHoldAt(t, consulted.id) == nil {
		t.Fatal("consultation root not held")
	}
	dispute("dp_contract", "pi_dispute_contract")
	// 未読のうちに次の異議が来ても、前の異議の通知（期限）は上書きされない。
	bodies = disputeBodies(t, tadmin)
	if len(bodies) != 3 || !strings.Contains(bodies[0], "保全ホールドを自動で立てました（サポートプラン 1件）") ||
		!strings.Contains(bodies[2], "（動画添削 1件）") {
		t.Fatalf("contract dispute bodies %q", bodies)
	}
	var contractHeld bool
	queryRowArgs(t, `SELECT retention_hold_at IS NOT NULL FROM coaching_contracts WHERE id=$1`, []any{contractID}, &contractHeld)
	if !contractHeld {
		t.Fatal("contract not held")
	}
	if reviewHoldAt(t, control.id) != nil {
		t.Fatal("control held")
	}

	// 保全中は削除を止め、異議のない期限超過の依頼は削除する。
	rec := cleanupRequest(h, "storage-secret")
	if rec.Code != http.StatusOK {
		t.Fatalf("cleanup %d %s", rec.Code, rec.Body.String())
	}
	var out cleanupView
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if out.Videos.Reviews != 1 || out.Videos.Contracts != 0 || out.Videos.Consultations != 0 {
		t.Fatalf("counts %s", rec.Body.String())
	}
	got := deleted()
	if !slices.Contains(got, control.video) {
		t.Error("control not deleted")
	}
	for _, keep := range []string{paidReview.video, paidReview.demo, consulted.video, consultQ, contractVideo} {
		if slices.Contains(got, keep) {
			t.Errorf("deleted %s", keep)
		}
	}

	// 管理画面で保全を外した後、7日の猶予を確認する。
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/retention-hold", tadmin, map[string]any{"target": "review", "id": paidReview.id, "hold": false}); rec.Code != http.StatusOK {
		t.Fatalf("release %d %s", rec.Code, rec.Body.String())
	}
	rec = cleanupRequest(h, "storage-secret")
	out = cleanupView{}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if rec.Code != http.StatusOK || out.Videos.Reviews != 0 || slices.Contains(deleted(), paidReview.video) {
		t.Fatalf("deleted before seven-day grace: %d %s", rec.Code, rec.Body.String())
	}
	now = now.Add(8 * 24 * time.Hour)
	rec = cleanupRequest(h, "storage-secret")
	if rec.Code != http.StatusOK || !slices.Contains(deleted(), paidReview.video) {
		t.Fatalf("after release %d %s", rec.Code, rec.Body.String())
	}
}

// 本体 #1471 T2・T4：期限が無く、対象も特定できない（動画のない支払い・知らない支払い）異議でも落とさず、
// 期限が取れなかったこと・対象を特定できなかったことを通知に書く。
func TestDisputeWithoutDueOrTargetStillAlerts(t *testing.T) {
	h, _ := setupStripe(t)
	tadmin := adminToken(t, h)
	if rec := stripeWebhook(t, h, testWebhookSecret, "charge.dispute.created", map[string]any{
		"id": "dp_unknown", "amount": 1000, "reason": "fraudulent", "payment_intent": "pi_unknown",
	}); rec.Code != http.StatusOK {
		t.Fatalf("dispute %d %s", rec.Code, rec.Body.String())
	}
	// payment_intent も無い知らせ。
	if rec := stripeWebhook(t, h, testWebhookSecret, "charge.dispute.created", map[string]any{"id": "dp_bare"}); rec.Code != http.StatusOK {
		t.Fatalf("bare dispute %d %s", rec.Code, rec.Body.String())
	}
	bodies := disputeBodies(t, tadmin)
	if len(bodies) != 2 {
		t.Fatalf("bodies %q", bodies)
	}
	for _, b := range bodies {
		if !strings.Contains(b, "証拠の提出期限を取得できませんでした") || !strings.Contains(b, "保全ホールドの対象を特定できませんでした") {
			t.Fatalf("body %q", b)
		}
	}
}

// 本体 #2077：米国（USD）の注文の支払いは取引記録（order_records）にあり、依頼の ID は注文 ID と同じ。
// その支払いへの異議でも依頼にホールドを立てる。再送では変わらない。依頼を作らずに返金へ回った注文（依頼なし）は対象なし。
func TestUSDDisputeHoldsReviewVideos(t *testing.T) {
	h, _ := setupStripeConfig(t, nil)
	tadmin := adminToken(t, h)
	requesterID, coachID := uuid.New(), uuid.New()
	tu := token(t, requesterID)
	if rec := doJSON(t, h, http.MethodGet, "/v1/me", tu, nil); rec.Code != http.StatusOK {
		t.Fatalf("me %d", rec.Code)
	}
	execSQLArgs(t, `INSERT INTO profiles(id) VALUES ($1)`, coachID)

	usdOrder := func(orderID, intent string) {
		t.Helper()
		execSQLArgs(t, `INSERT INTO order_records
			(order_id, user_id, coach_id, product, contracted_at, declared_country, declared_state, currency,
			 price_minor, coupon_minor, tax_minor, charged_minor, payment_id, status, retain_until)
			VALUES ($1, $2, $3, 'standard', now(), 'US', 'OR', 'USD', 5000, 0, 0, 5000, $4, 'contracted', '2033-01-01')`,
			orderID, requesterID, coachID, intent)
	}
	review := seedReview(t, requesterID, coachID, "in_review", "", "", "1 hour")
	usdOrder(review.id, "pi_usd_dispute_review")
	// 依頼を作らずに返金へ回った注文（州の不一致など）。
	usdOrder(uuid.NewString(), "pi_usd_dispute_blocked")
	control := seedReview(t, requesterID, coachID, "in_review", "", "", "1 hour")

	dispute := func(id, intent string) {
		t.Helper()
		rec := stripeWebhook(t, h, testWebhookSecret, "charge.dispute.created", map[string]any{
			"id": id, "amount": 5000, "currency": "usd", "reason": "fraudulent", "payment_intent": intent,
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("dispute %s %d %s", intent, rec.Code, rec.Body.String())
		}
	}
	dispute("dp_usd_review", "pi_usd_dispute_review")
	first := reviewHoldAt(t, review.id)
	if first == nil {
		t.Fatal("usd review not held")
	}
	bodies := disputeBodies(t, tadmin)
	if len(bodies) != 1 || !strings.Contains(bodies[0], "保全ホールドを自動で立てました（動画添削 1件）") {
		t.Fatalf("usd dispute body %q", bodies)
	}
	dispute("dp_usd_review", "pi_usd_dispute_review")
	if again := reviewHoldAt(t, review.id); again == nil || !again.Equal(*first) {
		t.Fatalf("hold moved %v %v", first, again)
	}
	dispute("dp_usd_blocked", "pi_usd_dispute_blocked")
	if reviewHoldAt(t, control.id) != nil {
		t.Fatal("control held")
	}
}
