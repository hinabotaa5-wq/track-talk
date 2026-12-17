package httpx_test

// 本体 #1982：チャージバック確定時のコーチ報酬差引き・通知・異議・復元。

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

type chargebackFixture struct {
	capturedFixture
	coachToken string
}

// newChargebackFixture は、旧料金 1,500円・報酬 1,050円（先月確定）の添削支払いと、コーチのトークンを用意する。
func newChargebackFixture(t *testing.T) chargebackFixture {
	t.Helper()
	fakeCoachingCloudinary(t)
	h, f := setupStripeConfig(t, nil)
	admin := adminToken(t, h)
	coach, coachToken := onDutyCoach(t, h, admin)
	_, user := demoRequester(t, h, admin)
	intent := "pi_cb_" + uuid.NewString()
	request := paidReview(t, h, user, "card", intent)
	legacyReviewAmount(t, request)
	execSQLArgs(t, `UPDATE review_requests SET coach_id=$2,status='returned',returned_at=now() WHERE id=$1`, request, coach)
	execSQLArgs(t, `UPDATE review_payments SET status='captured',captured_at=now() WHERE request_id=$1`, request)
	var payment string
	queryRowArgs(t, `SELECT id FROM review_payments WHERE request_id=$1`, []any{request}, &payment)
	execSQLArgs(t, `INSERT INTO coach_earnings(id,coach_id,source,review_request_id,gross_yen,share_percent,amount_yen,confirmed_at) VALUES(gen_random_uuid(),$1,'review',$2,1500,70,1050,`+lastMonthJST+`)`, coach, request)
	return chargebackFixture{capturedFixture{h, f, admin, user, coach, payment, request, intent}, coachToken}
}

func (x chargebackFixture) dispute(t *testing.T, status, currency string, amount int) string {
	t.Helper()
	id := "dp_" + uuid.NewString()
	execSQLArgs(t, `INSERT INTO fraud_disputes(dispute_id,payment_intent_id,amount_minor,currency,status,reason) VALUES($1,$2,$3,$4,$5,'fraudulent')`, id, x.intent, amount, currency, status)
	return id
}

func (x chargebackFixture) determine(t *testing.T, dispute string, responsible bool, reason string) (int, map[string]any) {
	t.Helper()
	rec := doJSON(t, x.h, http.MethodPost, "/v1/admin/coaching/fraud/disputes/"+dispute+"/determination", x.admin, map[string]any{"responsible": responsible, "reason": reason})
	var out struct {
		Determination map[string]any `json:"determination"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out.Determination
}

func (x chargebackFixture) transferTotal() int {
	total := 0
	for _, p := range x.f.transferList() {
		var n int
		_, _ = fmt.Sscan(p.Get("amount"), &n)
		total += n
	}
	return total
}

// previousMonth は、この月に作った送金を前の月の分に動かし、同じ月にもう一度送金を回せるようにする（1コーチ1か月1件）。
func previousMonth(t *testing.T, coach uuid.UUID) {
	t.Helper()
	execSQLArgs(t, `UPDATE coach_payouts SET month=month-interval '1 month' WHERE coach_id=$1`, coach)
}

// elapse は判定の通知から7日を過ぎたことにする。
func elapse(t *testing.T, dispute string) {
	t.Helper()
	execSQLArgs(t, `UPDATE dispute_coach_determinations SET notified_at=now()-interval '8 days' WHERE dispute_id=$1`, dispute)
}

func TestChargebackFullOffsetHoldsThenApplies(t *testing.T) {
	x := newChargebackFixture(t)
	d := x.dispute(t, "lost", "JPY", 1500)
	code, det := x.determine(t, d, true, "コーチの回答が届いていなかったため")
	if code != http.StatusCreated || det["offset_yen"].(float64) != 1050 || det["state"] != "hold" {
		t.Fatalf("determine %d %v", code, det)
	}
	// 通知は1回（ベル）。行き先はコーチの報酬画面。
	if scalar(t, `SELECT count(*) FROM notifications WHERE recipient_id=$1 AND url='/coach/payouts' AND title='チャージバックによる報酬の差引きのお知らせ'`, x.coach) != 1 {
		t.Fatal("coach notice")
	}
	// 猶予中は対象の報酬も送金しない。ほかの報酬は通常どおり払う。
	x.addEarning(t, 4000)
	// Wise 手動記録の精算可能額も同じ扱い（猶予中の対象報酬を数えない）。
	rec := doJSON(t, x.h, http.MethodGet, adminPayoutsPath, x.admin, nil)
	var payouts struct {
		Coaches []struct {
			ID         uuid.UUID `json:"profile_id"`
			Settleable *int      `json:"settleable_yen"`
		}
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &payouts)
	for _, c := range payouts.Coaches {
		if c.ID == x.coach && (c.Settleable == nil || *c.Settleable != 4000) {
			t.Fatalf("settleable during hold %v", c.Settleable)
		}
	}
	x.run(t)
	if x.transferTotal() != 4000 {
		t.Fatalf("hold: paid %d", x.transferTotal())
	}
	// 7日後：相殺を適用。対象報酬（1,050）は相殺に充てられ、送金されない。
	elapse(t, d)
	previousMonth(t, x.coach)
	x.addEarning(t, 5000)
	x.run(t)
	if x.transferTotal() != 4000+5000 {
		t.Fatalf("after hold: paid %d", x.transferTotal())
	}
	if scalar(t, `SELECT applied_yen FROM coach_refund_adjustments WHERE kind='chargeback_offset'`) != 1050 {
		t.Fatal("offset not applied")
	}
	// 同じ内容の再送は冪等（相殺・通知が増えない）。違う内容は 409。
	if code, _ := x.determine(t, d, true, "コーチの回答が届いていなかったため"); code != http.StatusOK {
		t.Fatalf("replay %d", code)
	}
	if code, _ := x.determine(t, d, false, "やはりコーチ起因でない"); code != http.StatusConflict {
		t.Fatalf("different %d", code)
	}
	if scalar(t, `SELECT count(*) FROM coach_refund_adjustments WHERE kind='chargeback_offset'`) != 1 ||
		scalar(t, `SELECT count(*) FROM notifications WHERE recipient_id=$1 AND title='チャージバックによる報酬の差引きのお知らせ'`, x.coach) != 1 {
		t.Fatal("replay duplicated")
	}
	// 監査記録
	if scalar(t, `SELECT count(*) FROM admin_actions WHERE action='chargeback.determine' AND target_id=$1`, d) != 1 {
		t.Fatal("audit")
	}
}

func TestChargebackPaidEarningCarriesForward(t *testing.T) {
	x := newChargebackFixture(t)
	x.paid(t)
	d := x.dispute(t, "lost", "JPY", 1500)
	if code, _ := x.determine(t, d, true, "理由"); code != http.StatusCreated {
		t.Fatal(code)
	}
	elapse(t, d)
	x.addEarning(t, 600)
	x.run(t)
	// 既払いの 1,050 を今後の報酬 600 から差し引き、残り 450 は繰越（直接請求しない）。
	if x.transferTotal() != 0 {
		t.Fatalf("paid %d", x.transferTotal())
	}
	if scalar(t, `SELECT amount_yen-applied_yen FROM coach_refund_adjustments WHERE kind='chargeback_offset'`) != 450 {
		t.Fatal("carry")
	}
}

func TestChargebackPartialProRataAndCap(t *testing.T) {
	x := newChargebackFixture(t)
	// 一部の引戻し 700円：floor(1050×700÷1500)=490。手数料は差引きに入れない。
	d := x.dispute(t, "lost", "JPY", 700)
	if code, det := x.determine(t, d, true, "理由"); code != http.StatusCreated || det["offset_yen"].(float64) != 490 || det["dispute_yen"].(float64) != 700 {
		t.Fatalf("%d %v", code, det)
	}
	// 通常返金で 900 を既に差し引いた報酬では、合計が報酬額を超えない。
	y := newChargebackFixture(t)
	execSQLArgs(t, `INSERT INTO captured_payment_refunds(id,source,payment_id,payment_intent_id,amount_yen,reason,origin,status) VALUES(gen_random_uuid(),'review',$1,$2,1300,'先行返金','admin','succeeded')`, y.payment, y.intent)
	execSQLArgs(t, `INSERT INTO coach_refund_adjustments(id,refund_id,earning_id,coach_id,amount_yen) SELECT gen_random_uuid(),f.id,e.id,e.coach_id,900 FROM captured_payment_refunds f, coach_earnings e WHERE f.payment_id=$1 AND e.coach_id=$2`, y.payment, y.coach)
	d2 := y.dispute(t, "lost", "JPY", 1500)
	if code, det := y.determine(t, d2, true, "理由"); code != http.StatusCreated || det["offset_yen"].(float64) != 150 {
		t.Fatalf("cap %d %v", code, det)
	}
}

func TestChargebackNotResponsibleAndRejections(t *testing.T) {
	x := newChargebackFixture(t)
	d := x.dispute(t, "lost", "JPY", 1500)
	if code, det := x.determine(t, d, false, "カード不正利用でコーチに落ち度なし"); code != http.StatusCreated || det["offset_yen"].(float64) != 0 {
		t.Fatalf("%d %v", code, det)
	}
	if scalar(t, `SELECT count(*) FROM coach_refund_adjustments WHERE kind='chargeback_offset'`) != 0 ||
		scalar(t, `SELECT count(*) FROM notifications WHERE recipient_id=$1 AND title='チャージバックによる報酬の差引きのお知らせ'`, x.coach) != 0 {
		t.Fatal("not responsible created offset/notice")
	}
	x.addEarning(t, 3000)
	x.run(t)
	if x.transferTotal() != 4050 {
		t.Fatalf("not responsible must pay normally: %d", x.transferTotal())
	}
	// 申立て中・won は 409、JPY 以外は 422、記録なしは 404、対象外の支払いは 422、非管理者は 403。
	y := newChargebackFixture(t)
	for _, status := range []string{"needs_response", "under_review", "won"} {
		if code, _ := y.determine(t, y.dispute(t, status, "JPY", 1500), true, "理由"); code != http.StatusConflict {
			t.Fatalf("%s %d", status, code)
		}
	}
	if code, _ := y.determine(t, y.dispute(t, "lost", "USD", 1500), true, "理由"); code != http.StatusUnprocessableEntity {
		t.Fatalf("usd %d", code)
	}
	if code, _ := y.determine(t, "dp_missing", true, "理由"); code != http.StatusNotFound {
		t.Fatalf("missing %d", code)
	}
	other := "dp_" + uuid.NewString()
	execSQLArgs(t, `INSERT INTO fraud_disputes(dispute_id,payment_intent_id,amount_minor,currency,status) VALUES($1,'pi_contract_unknown',1500,'JPY','lost')`, other)
	if code, _ := y.determine(t, other, true, "理由"); code != http.StatusUnprocessableEntity {
		t.Fatalf("unsupported payment %d", code)
	}
	if code, _ := y.determine(t, y.dispute(t, "lost", "JPY", 1500), true, ""); code != http.StatusUnprocessableEntity {
		t.Fatalf("empty reason %d", code)
	}
	rec := doJSON(t, y.h, http.MethodPost, "/v1/admin/coaching/fraud/disputes/"+y.dispute(t, "lost", "JPY", 1500)+"/determination", y.user, map[string]any{"responsible": true, "reason": "x"})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("non-admin %d", rec.Code)
	}
	y.addEarning(t, 3000)
	y.run(t)
	if y.transferTotal() != 4050 {
		t.Fatalf("rejected determinations must not hold: %d", y.transferTotal())
	}
}

func TestChargebackObjectionStopsAndResolveResumes(t *testing.T) {
	x := newChargebackFixture(t)
	d := x.dispute(t, "lost", "JPY", 1500)
	_, det := x.determine(t, d, true, "理由")
	id := det["id"].(string)
	path := "/v1/coach/chargeback-determinations/" + id + "/objection"
	if rec := doJSON(t, x.h, http.MethodPost, path, x.coachToken, map[string]any{"objection": ""}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("empty objection %d", rec.Code)
	}
	if rec := doJSON(t, x.h, http.MethodPost, path, x.user, map[string]any{"objection": "他人"}); rec.Code != http.StatusNotFound {
		t.Fatalf("others %d", rec.Code)
	}
	if rec := doJSON(t, x.h, http.MethodPost, path, x.coachToken, map[string]any{"objection": "回答は期限内に返却しています"}); rec.Code != http.StatusOK {
		t.Fatalf("objection %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, x.h, http.MethodPost, path, x.coachToken, map[string]any{"objection": "上書き"}); rec.Code != http.StatusOK {
		t.Fatalf("objection replay %d", rec.Code)
	}
	var objection string
	queryRowArgs(t, `SELECT objection FROM dispute_coach_determinations WHERE id=$1`, []any{id}, &objection)
	if objection != "回答は期限内に返却しています" {
		t.Fatal("objection overwritten")
	}
	// 一覧（本人の分）
	rec := doJSON(t, x.h, http.MethodGet, "/v1/coach/chargeback-determinations", x.coachToken, nil)
	var list struct {
		Determinations []map[string]any `json:"determinations"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	if rec.Code != http.StatusOK || len(list.Determinations) != 1 || list.Determinations[0]["state"] != "objection" {
		t.Fatalf("list %d %s", rec.Code, rec.Body.String())
	}
	// 7日を過ぎても、未解決の異議があれば相殺も対象報酬の送金もしない。
	elapse(t, d)
	x.addEarning(t, 4000)
	x.run(t)
	if x.transferTotal() != 4000 || scalar(t, `SELECT applied_yen FROM coach_refund_adjustments WHERE kind='chargeback_offset'`) != 0 {
		t.Fatal("objection must stop offset")
	}
	// 異議のない判定の解決は 409。維持で答えると相殺を再開する。
	resolve := "/v1/admin/coaching/fraud/disputes/" + d + "/determination/resolve-objection"
	if rec := doJSON(t, x.h, http.MethodPost, resolve, x.admin, map[string]any{"reason": "提出記録を確認し、判断を維持します"}); rec.Code != http.StatusOK {
		t.Fatalf("resolve %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, x.h, http.MethodPost, resolve, x.admin, map[string]any{"reason": "二度目"}); rec.Code != http.StatusConflict {
		t.Fatalf("resolve twice %d", rec.Code)
	}
	previousMonth(t, x.coach)
	x.addEarning(t, 5000)
	x.run(t)
	if x.transferTotal() != 4000+5000 || scalar(t, `SELECT applied_yen FROM coach_refund_adjustments WHERE kind='chargeback_offset'`) != 1050 {
		t.Fatalf("resume: paid %d", x.transferTotal())
	}
	if scalar(t, `SELECT count(*) FROM admin_actions WHERE action='chargeback.resolve_objection' AND target_id=$1`, d) != 1 {
		t.Fatal("audit")
	}
}

func TestChargebackWonWebhookRestores(t *testing.T) {
	x := newChargebackFixture(t)
	d := x.dispute(t, "lost", "JPY", 1500)
	x.determine(t, d, true, "理由")
	elapse(t, d)
	x.addEarning(t, 5000)
	x.run(t)
	// 7日後の送金で相殺を全額適用済み（適用済み分は補償報酬で戻す）。
	applied := scalar(t, `SELECT applied_yen FROM coach_refund_adjustments WHERE kind='chargeback_offset'`)
	won := map[string]any{"id": d, "amount": 1500, "currency": "jpy", "status": "won", "reason": "fraudulent", "payment_intent": x.intent}
	for range 2 {
		if rec := stripeWebhook(t, x.h, testWebhookSecret, "charge.dispute.closed", won); rec.Code != http.StatusOK {
			t.Fatalf("won %d %s", rec.Code, rec.Body.String())
		}
	}
	if scalar(t, `SELECT count(*) FROM dispute_coach_determinations WHERE dispute_id=$1 AND reversed_at IS NOT NULL AND reversal_reason='dispute_won'`, d) != 1 {
		t.Fatal("not restored")
	}
	if applied != 1050 {
		t.Fatalf("applied %d", applied)
	}
	if applied > 0 && scalar(t, `SELECT count(*) FROM coach_refund_compensations WHERE determination_id IS NOT NULL AND amount_yen=$1`, applied) != 1 {
		t.Fatal("compensation")
	}
	if applied < 1050 && scalar(t, `SELECT count(*) FROM coach_refund_cancellations WHERE determination_id IS NOT NULL AND amount_yen=$1`, 1050-applied) != 1 {
		t.Fatal("cancellation")
	}
	if scalar(t, `SELECT count(*) FROM notifications WHERE recipient_id=$1 AND title='チャージバックによる報酬の差引きを取り消しました'`, x.coach) != 1 {
		t.Fatal("restore notice")
	}
}

func TestChargebackAdminReverseAndRedetermine(t *testing.T) {
	x := newChargebackFixture(t)
	d := x.dispute(t, "lost", "JPY", 1500)
	x.determine(t, d, true, "理由")
	reverse := "/v1/admin/coaching/fraud/disputes/" + d + "/determination/reverse"
	if rec := doJSON(t, x.h, http.MethodPost, reverse, x.admin, map[string]any{"reason": "誤判定の訂正"}); rec.Code != http.StatusOK {
		t.Fatalf("reverse %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, x.h, http.MethodPost, reverse, x.admin, map[string]any{"reason": "再取消"}); rec.Code != http.StatusConflict {
		t.Fatalf("reverse twice %d", rec.Code)
	}
	if scalar(t, `SELECT count(*) FROM coach_refund_cancellations WHERE determination_id IS NOT NULL AND amount_yen=1050`) != 1 {
		t.Fatal("cancellation")
	}
	// 取消後は対象報酬を通常どおり払い、再判定もできる。
	x.addEarning(t, 3000)
	x.run(t)
	if x.transferTotal() != 4050 {
		t.Fatalf("paid %d", x.transferTotal())
	}
	if code, det := x.determine(t, d, false, "コーチ起因でない"); code != http.StatusCreated || det["offset_yen"].(float64) != 0 {
		t.Fatalf("redetermine %d", code)
	}
	if scalar(t, `SELECT count(*) FROM admin_actions WHERE action='chargeback.reverse' AND target_id=$1`, d) != 1 {
		t.Fatal("audit")
	}
	// 管理の dispute 一覧に判定（取消済みを含む）が載る。
	rec := doJSON(t, x.h, http.MethodGet, "/v1/admin/coaching/fraud/disputes", x.admin, nil)
	var out struct {
		Determinations []map[string]any `json:"determinations"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if len(out.Determinations) != 2 {
		t.Fatalf("admin list %s", rec.Body.String())
	}
}

func TestChargebackConsultationEarning(t *testing.T) {
	x := newChargebackFixture(t)
	id := uuid.New()
	intent := "pi_cb_consult_" + uuid.NewString()
	execSQLArgs(t, `INSERT INTO coaching_consultations(id,requester_id,coach_id,request_key,review_request_id,minor,funding,price_yen,share_percent,status,payment_state,payment_intent_id,paid_at,answered_at) SELECT $1,payer_id,$2,gen_random_uuid(),request_id,false,'cash',500,70,'answered','paid',$4,now(),now() FROM review_payments WHERE id=$3`, id, x.coach, x.payment, intent)
	execSQLArgs(t, `INSERT INTO coach_earnings(id,coach_id,source,consultation_id,gross_yen,share_percent,amount_yen,confirmed_at) VALUES(gen_random_uuid(),$1,'consultation',$2,500,70,350,`+lastMonthJST+`)`, x.coach, id)
	d := "dp_" + uuid.NewString()
	execSQLArgs(t, `INSERT INTO fraud_disputes(dispute_id,payment_intent_id,amount_minor,currency,status) VALUES($1,$2,500,'JPY','lost')`, d, intent)
	if code, det := x.determine(t, d, true, "追加質問に回答していなかった"); code != http.StatusCreated || det["offset_yen"].(float64) != 350 {
		t.Fatalf("%d %v", code, det)
	}
	// 猶予中：追加質問の報酬だけ止め、添削の報酬 1,050 は払う。
	x.addEarning(t, 3000)
	x.run(t)
	if x.transferTotal() != 4050 {
		t.Fatalf("paid %d", x.transferTotal())
	}
}

func TestChargebackMigrationDownRefusesHistory(t *testing.T) {
	x := newChargebackFixture(t)
	x.determine(t, x.dispute(t, "lost", "JPY", 1500), true, "理由")
	c := migrationConn(t)
	ctx := context.Background()
	tx, err := c.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, migrationSQL(t, "000284_chargeback_offsets.down.sql")); err == nil || !strings.Contains(err.Error(), "chargeback history exists") {
		t.Fatalf("unguarded down: %v", err)
	}
}
