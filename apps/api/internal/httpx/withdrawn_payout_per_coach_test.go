package httpx_test

import (
	"encoding/json"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

// 本体 #2406：退会コーチの手動精算を人別に記録する。
// 退会で coach_id が外れた報酬・送金に残した元のコーチのキー（former_coach_id）で、集計・記録・open payout の
// 精算を1人分に絞る。帰属未特定（キーなし）の分は別に表示し、人別の精算では触らない。

type withdrawnCoachRow struct {
	FormerCoachID *uuid.UUID `json:"former_coach_id"`
	Name          *string    `json:"name"`
	CountryCode   *string    `json:"country_code"`
	Earnings      int64      `json:"earnings"`
	UnpaidYen     int64      `json:"unpaid_yen"`
	SettleableYen int64      `json:"settleable_yen"`
	OpenPayoutYen int64      `json:"open_payout_yen"`
	Oldest        *string    `json:"oldest"`
}

// sameRow は値で比べる（ポインタの番地ではなく中身）。
func sameRow(x, y withdrawnCoachRow) bool {
	a, _ := json.Marshal(x)
	b, _ := json.Marshal(y)
	return string(a) == string(b)
}

func withdrawnByCoach(t *testing.T, h http.Handler, admin string) map[string]withdrawnCoachRow {
	t.Helper()
	rec := doJSON(t, h, http.MethodGet, adminPayoutsPath, admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin payouts %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Rows []withdrawnCoachRow `json:"withdrawn_unpaid_by_coach"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	m := map[string]withdrawnCoachRow{}
	for _, r := range out.Rows {
		key := "unattributed"
		if r.FormerCoachID != nil {
			key = r.FormerCoachID.String()
		}
		if _, dup := m[key]; dup {
			t.Fatalf("duplicate row %s in %+v", key, out.Rows)
		}
		m[key] = r
	}
	return m
}

// withdrawnEarning は退会後の状態（coach_id が外れ、元のコーチのキーとスナップショットが残る）の報酬を入れる。
// former が uuid.Nil なら帰属未特定（000321 より前に外れた分）。
func withdrawnEarning(t *testing.T, former uuid.UUID, name string, amount int, confirmed time.Time, payout *uuid.UUID) uuid.UUID {
	t.Helper()
	id := uuid.New()
	execSQLArgs(t, `INSERT INTO coach_earnings (id,coach_id,source,gross_yen,share_percent,amount_yen,confirmed_at,payout_id,
			former_coach_id,former_coach_name,former_coach_country)
		VALUES ($1,NULL,'refund_compensation',$2,100,$2,$3,$4,NULLIF($5,'00000000-0000-0000-0000-000000000000'::uuid),NULLIF($6,''),
			CASE WHEN $5 = '00000000-0000-0000-0000-000000000000'::uuid THEN NULL ELSE 'JP' END)`,
		id, amount, confirmed, payout, former, name)
	return id
}

func withdrawnOpenPayout(t *testing.T, former uuid.UUID, amount int, status string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	execSQLArgs(t, `INSERT INTO coach_payouts (id,coach_id,month,amount_yen,status,failure,former_coach_id)
		VALUES ($1,NULL,CURRENT_DATE - (random()*1000)::int,$2,$3,CASE WHEN $3='failed' THEN 'account gone' END,
			NULLIF($4,'00000000-0000-0000-0000-000000000000'::uuid))`, id, amount, status, former)
	return id
}

func recordWithdrawn(t *testing.T, h http.Handler, admin string, former uuid.UUID, amount int64, ref string) int {
	t.Helper()
	body := map[string]any{"former_coach_id": former, "expected_unpaid_yen": amount, "external_reference": ref}
	return doJSON(t, h, http.MethodPost, adminPayoutsPath+"/withdrawn-manual", admin, body).Code
}

func TestWithdrawnPayoutPerCoach(t *testing.T) {
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	execSQLArgs(t, `DELETE FROM coach_earnings`)
	execSQLArgs(t, `DELETE FROM coach_payouts`)
	now := time.Now()
	a, b := uuid.New(), uuid.New()

	// A：未払い 1000＋800（うち 800 は返金 300 を適用済みで純額 500）、保留中 400、失敗した送金 600 に紐づく分。
	aPlain := withdrawnEarning(t, a, "コーチA", 1000, now.AddDate(0, 0, -40), nil)
	aNet := withdrawnEarning(t, a, "コーチA", 800, now.AddDate(0, 0, -20), nil)
	refund := settlementRefund(t, aPlain, "succeeded")
	execSQLArgs(t, `UPDATE coach_earnings SET source='refund_compensation', consultation_id=NULL WHERE id=$1`, aPlain)
	execSQLArgs(t, `INSERT INTO coach_refund_adjustments (id,refund_id,earning_id,coach_id,amount_yen,applied_yen)
		VALUES (gen_random_uuid(),$1,$2,NULL,300,300)`, refund, aNet)
	execSQLArgs(t, `INSERT INTO coach_refund_applications (id,adjustment_id,earning_id,amount_yen)
		SELECT gen_random_uuid(),id,$2,300 FROM coach_refund_adjustments WHERE refund_id=$1`, refund, aNet)
	aHeld := withdrawnEarning(t, a, "コーチA", 400, now.AddDate(0, 0, -10), nil)
	settlementRefund(t, aHeld, "pending")
	aOpen := withdrawnOpenPayout(t, a, 600, "failed")
	withdrawnEarning(t, a, "コーチA", 600, now.AddDate(0, 0, -50), &aOpen)

	// B：未払い 2000、送金待ちの送金 700。
	withdrawnEarning(t, b, "コーチB", 2000, now.AddDate(0, 0, -35), nil)
	bOpen := withdrawnOpenPayout(t, b, 700, "pending")
	withdrawnEarning(t, b, "コーチB", 700, now.AddDate(0, 0, -45), &bOpen)

	// 帰属未特定：未払い 3000、失敗した送金 900。
	uEarning := withdrawnEarning(t, uuid.Nil, "", 3000, now.AddDate(0, 0, -60), nil)
	uOpen := withdrawnOpenPayout(t, uuid.Nil, 900, "failed")
	withdrawnEarning(t, uuid.Nil, "", 900, now.AddDate(0, 0, -70), &uOpen)

	// 1・6：人別の行と、帰属未特定の行に分かれる。
	rows := withdrawnByCoach(t, h, admin)
	if len(rows) != 3 {
		t.Fatalf("rows %+v", rows)
	}
	ra, rb, ru := rows[a.String()], rows[b.String()], rows["unattributed"]
	if ra.Earnings != 3 || ra.UnpaidYen != 1900 || ra.SettleableYen != 1500 || ra.OpenPayoutYen != 600 || ra.Name == nil || *ra.Name != "コーチA" ||
		ra.CountryCode == nil || *ra.CountryCode != "JP" || ra.Oldest == nil || *ra.Oldest != now.AddDate(0, 0, -50).In(time.FixedZone("JST", 9*3600)).Format("2006-01-02") {
		t.Fatalf("A row %+v", ra)
	}
	if rb.Earnings != 1 || rb.UnpaidYen != 2000 || rb.SettleableYen != 2000 || rb.OpenPayoutYen != 700 {
		t.Fatalf("B row %+v", rb)
	}
	if ru.Earnings != 1 || ru.UnpaidYen != 3000 || ru.SettleableYen != 3000 || ru.OpenPayoutYen != 900 || ru.Name != nil {
		t.Fatalf("unattributed row %+v", ru)
	}

	// 3：A の金額違いでは何も変わらない。
	if code := recordWithdrawn(t, h, admin, a, 2000, "bank-a-1"); code != http.StatusConflict {
		t.Fatalf("amount mismatch %d", code)
	}
	// 帰属未特定は人別の精算の対象にならない（former_coach_id なし・ゼロ値は 400）。
	if rec := doJSON(t, h, http.MethodPost, adminPayoutsPath+"/withdrawn-manual", admin,
		map[string]any{"expected_unpaid_yen": 3900, "external_reference": "bank-u"}); rec.Code != http.StatusBadRequest {
		t.Fatalf("no coach %d %s", rec.Code, rec.Body.String())
	}
	if code := recordWithdrawn(t, h, admin, uuid.Nil, 3900, "bank-u"); code != http.StatusBadRequest {
		t.Fatalf("nil coach %d", code)
	}
	if got := withdrawnByCoach(t, h, admin); !sameRow(got[a.String()], ra) || !sameRow(got[b.String()], rb) || !sameRow(got["unattributed"], ru) {
		t.Fatalf("rows changed after rejected records %+v", got)
	}

	// 2・4・5：A 分（精算可 1500＋open 600＝2100）だけを記録する。
	if code := recordWithdrawn(t, h, admin, a, 2100, "bank-a-1"); code != http.StatusCreated {
		t.Fatalf("record A %d", code)
	}
	var payoutID uuid.UUID
	var amount int
	var former *uuid.UUID
	var name, ref *string
	queryRowArgs(t, `SELECT id, amount_yen, former_coach_id, former_coach_name, external_reference FROM coach_payouts
		WHERE method='manual' AND status='paid' AND id NOT IN ($1,$2,$3)`, []any{aOpen, bOpen, uOpen}, &payoutID, &amount, &former, &name, &ref)
	if amount != 1500 || former == nil || *former != a || name == nil || *name != "コーチA" || ref == nil || *ref != "bank-a-1" {
		t.Fatalf("A payout amount=%d former=%v name=%v ref=%v", amount, former, name, ref)
	}
	var linked int
	queryRowArgs(t, `SELECT count(*) FROM coach_earnings WHERE payout_id=$1`, []any{payoutID}, &linked)
	if linked != 2 {
		t.Fatalf("A linked earnings %d, want 2 (held stays unlinked)", linked)
	}
	var heldPayout *uuid.UUID
	queryRowArgs(t, `SELECT payout_id FROM coach_earnings WHERE id=$1`, []any{aHeld}, &heldPayout)
	if heldPayout != nil {
		t.Fatalf("held earning linked to %v", heldPayout)
	}
	var appPayout *uuid.UUID
	queryRowArgs(t, `SELECT payout_id FROM coach_refund_applications WHERE earning_id=$1`, []any{aNet}, &appPayout)
	if appPayout == nil || *appPayout != payoutID {
		t.Fatalf("refund application payout %v", appPayout)
	}
	for _, p := range []struct {
		id     uuid.UUID
		status string
		ref    *string
	}{{aOpen, "paid", ref}, {bOpen, "pending", nil}, {uOpen, "failed", nil}} {
		var status string
		var got *string
		queryRowArgs(t, `SELECT status, external_reference FROM coach_payouts WHERE id=$1`, []any{p.id}, &status, &got)
		if status != p.status || (p.ref == nil) != (got == nil) || (got != nil && *got != *p.ref) {
			t.Fatalf("payout %s status=%s ref=%v, want %s %v", p.id, status, got, p.status, p.ref)
		}
	}
	rows = withdrawnByCoach(t, h, admin)
	if r := rows[a.String()]; r.Earnings != 1 || r.UnpaidYen != 400 || r.SettleableYen != 0 || r.OpenPayoutYen != 0 {
		t.Fatalf("A after record %+v", r)
	}
	if !sameRow(rows[b.String()], rb) || !sameRow(rows["unattributed"], ru) {
		t.Fatalf("others changed %+v", rows)
	}
	var uPayout *uuid.UUID
	queryRowArgs(t, `SELECT payout_id FROM coach_earnings WHERE id=$1`, []any{uEarning}, &uPayout)
	if uPayout != nil {
		t.Fatalf("unattributed earning linked")
	}

	// 7：同じ参照番号は別の人にも使えない。9：A は精算可 0 円なので再実行できない。
	if code := recordWithdrawn(t, h, admin, b, 2700, "bank-a-1"); code != http.StatusConflict {
		t.Fatalf("reused reference %d", code)
	}
	if code := recordWithdrawn(t, h, admin, a, 400, "bank-a-2"); code != http.StatusConflict {
		t.Fatalf("held-only coach %d", code)
	}
	var manual int
	queryRowArgs(t, `SELECT count(*) FROM coach_payouts WHERE method='manual' AND status='paid'`, nil, &manual)
	if manual != 2 { // A の新しい送金行と、paid にした A の open payout
		t.Fatalf("manual paid payouts %d, want 2", manual)
	}

	// 10：管理者以外は使えない。
	user := token(t, uuid.New())
	if rec := doJSON(t, h, http.MethodGet, adminPayoutsPath, user, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("non-admin list %d", rec.Code)
	}
	if rec := doJSON(t, h, http.MethodPost, adminPayoutsPath+"/withdrawn-manual", user,
		map[string]any{"former_coach_id": b, "expected_unpaid_yen": 2700, "external_reference": "bank-b-1"}); rec.Code != http.StatusForbidden {
		t.Fatalf("non-admin record %d", rec.Code)
	}

	// 12：同じ人を同時に記録しても、1件だけが通る（LockCoachPayouts）。
	codes := make([]int, 2)
	var wg sync.WaitGroup
	for i, r := range []string{"bank-b-1", "bank-b-2"} {
		wg.Add(1)
		go func(i int, r string) {
			defer wg.Done()
			body := map[string]any{"former_coach_id": b, "expected_unpaid_yen": 2700, "external_reference": r}
			codes[i] = doJSON(t, h, http.MethodPost, adminPayoutsPath+"/withdrawn-manual", admin, body).Code
		}(i, r)
	}
	wg.Wait()
	if !(codes[0] == http.StatusCreated && codes[1] == http.StatusConflict) && !(codes[1] == http.StatusCreated && codes[0] == http.StatusConflict) {
		t.Fatalf("concurrent records %v", codes)
	}
	queryRowArgs(t, `SELECT count(*) FROM coach_payouts WHERE former_coach_id=$1 AND method='manual' AND status='paid' AND id <> $2`, []any{b, bOpen}, &manual)
	if manual != 1 {
		t.Fatalf("B manual payouts %d, want 1", manual)
	}
	if rows := withdrawnByCoach(t, h, admin); !sameRow(rows["unattributed"], ru) {
		t.Fatalf("unattributed changed %+v", rows["unattributed"])
	}

	// 帰属未特定の分は unattributed=true と明示したときだけ、まとめて精算できる。人の指定と同時は 400。
	if rec := doJSON(t, h, http.MethodPost, adminPayoutsPath+"/withdrawn-manual", admin,
		map[string]any{"former_coach_id": a, "unattributed": true, "expected_unpaid_yen": 3900, "external_reference": "bank-u"}); rec.Code != http.StatusBadRequest {
		t.Fatalf("coach and unattributed %d %s", rec.Code, rec.Body.String())
	}
	before := withdrawnByCoach(t, h, admin)
	if rec := doJSON(t, h, http.MethodPost, adminPayoutsPath+"/withdrawn-manual", admin,
		map[string]any{"unattributed": true, "expected_unpaid_yen": 3000, "external_reference": "bank-u"}); rec.Code != http.StatusConflict {
		t.Fatalf("unattributed amount mismatch %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, adminPayoutsPath+"/withdrawn-manual", admin,
		map[string]any{"unattributed": true, "expected_unpaid_yen": 3900, "external_reference": "bank-u"}); rec.Code != http.StatusCreated {
		t.Fatalf("unattributed record %d %s", rec.Code, rec.Body.String())
	}
	var uLinked *uuid.UUID
	queryRowArgs(t, `SELECT payout_id FROM coach_earnings WHERE id=$1`, []any{uEarning}, &uLinked)
	var uFormer *uuid.UUID
	var uAmount int
	if uLinked == nil {
		t.Fatalf("unattributed earning not linked")
	}
	queryRowArgs(t, `SELECT former_coach_id, amount_yen FROM coach_payouts WHERE id=$1`, []any{*uLinked}, &uFormer, &uAmount)
	if uFormer != nil || uAmount != 3000 {
		t.Fatalf("unattributed payout former=%v amount=%d", uFormer, uAmount)
	}
	var uStatus, uRef string
	queryRowArgs(t, `SELECT status, external_reference FROM coach_payouts WHERE id=$1`, []any{uOpen}, &uStatus, &uRef)
	if uStatus != "paid" || uRef != "bank-u" {
		t.Fatalf("unattributed open payout %s %s", uStatus, uRef)
	}
	after := withdrawnByCoach(t, h, admin)
	if _, ok := after["unattributed"]; ok {
		t.Fatalf("unattributed row remains %+v", after["unattributed"])
	}
	if !sameRow(after[a.String()], before[a.String()]) || !sameRow(after[b.String()], before[b.String()]) {
		t.Fatalf("coach rows changed by unattributed record %+v", after)
	}
}

// 12：記録と open payout の paid 化は同じトランザクション。途中で失敗したら、どちらも進んでいない。
func TestWithdrawnPayoutPerCoachAtomic(t *testing.T) {
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	execSQLArgs(t, `DELETE FROM coach_earnings`)
	execSQLArgs(t, `DELETE FROM coach_payouts`)
	a := uuid.New()
	earning := withdrawnEarning(t, a, "コーチA", 1000, time.Now().AddDate(0, 0, -40), nil)
	open := withdrawnOpenPayout(t, a, 500, "failed")
	withdrawnEarning(t, a, "コーチA", 500, time.Now().AddDate(0, 0, -40), &open)
	execSQLArgs(t, `CREATE FUNCTION test_fail_withdrawn_paid() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN RAISE EXCEPTION 'injected failure'; END $$`)
	execSQLArgs(t, `CREATE TRIGGER test_fail_withdrawn_paid BEFORE UPDATE ON coach_payouts FOR EACH ROW
		WHEN (OLD.status = 'failed' AND NEW.status = 'paid') EXECUTE FUNCTION test_fail_withdrawn_paid()`)
	t.Cleanup(func() {
		execSQLArgs(t, `DROP TRIGGER IF EXISTS test_fail_withdrawn_paid ON coach_payouts`)
		execSQLArgs(t, `DROP FUNCTION IF EXISTS test_fail_withdrawn_paid()`)
	})
	if code := recordWithdrawn(t, h, admin, a, 1500, "bank-a-1"); code != http.StatusInternalServerError {
		t.Fatalf("injected failure %d", code)
	}
	var payouts int
	queryRowArgs(t, `SELECT count(*) FROM coach_payouts`, nil, &payouts)
	var linked *uuid.UUID
	queryRowArgs(t, `SELECT payout_id FROM coach_earnings WHERE id=$1`, []any{earning}, &linked)
	var status string
	queryRowArgs(t, `SELECT status FROM coach_payouts WHERE id=$1`, []any{open}, &status)
	if payouts != 1 || linked != nil || status != "failed" {
		t.Fatalf("partial progress: payouts=%d linked=%v status=%s", payouts, linked, status)
	}
	// 失敗を外せば、同じ参照番号で記録できる（失敗した記録は番号を消費しない）。
	execSQLArgs(t, `DROP TRIGGER test_fail_withdrawn_paid ON coach_payouts`)
	if code := recordWithdrawn(t, h, admin, a, 1500, "bank-a-1"); code != http.StatusCreated {
		t.Fatalf("record after failure removed %d", code)
	}
}

// 8：退会で coach_id が外れるとき、報酬・送金（支払い済みを含む）に元のコーチのキーとスナップショットが残る。
// 退会していないコーチの報酬・送金は変わらない。
func TestWithdrawRemembersFormerCoachOnEarningsAndPayouts(t *testing.T) {
	h, _ := setupStripe(t)
	leaving, tok := settlementCoach(t, h, "ended", "GB")
	execSQLArgs(t, `UPDATE coach_profiles SET name='去るコーチ' WHERE profile_id=$1`, leaving)
	staying, _ := settlementCoach(t, h, "approved", "JP")
	paid, stayingPayout := uuid.New(), uuid.New()
	execSQLArgs(t, `INSERT INTO coach_payouts (id,coach_id,month,amount_yen,status,stripe_transfer_id,paid_at,method)
		VALUES ($1,$2,'2026-11-01',1200,'paid',$3,now(),'stripe'),($4,$5,'2026-11-01',300,'pending',NULL,NULL,'stripe')`,
		paid, leaving, "tr_"+paid.String(), stayingPayout, staying)
	leavingEarning := settlementEarning(t, leaving, 1200)
	execSQLArgs(t, `UPDATE coach_earnings SET payout_id=$2 WHERE id=$1`, leavingEarning, paid)
	stayingEarning := settlementEarning(t, staying, 300)

	if rec := deleteSettlementAccount(t, h, tok); rec.Code != http.StatusOK {
		t.Fatalf("withdraw %d %s", rec.Code, rec.Body.String())
	}
	for _, row := range []struct{ table, id string }{{"coach_earnings", leavingEarning.String()}, {"coach_payouts", paid.String()}} {
		var coach, former *uuid.UUID
		var name, country *string
		queryRowArgs(t, `SELECT coach_id, former_coach_id, former_coach_name, former_coach_country FROM `+row.table+` WHERE id=$1`,
			[]any{row.id}, &coach, &former, &name, &country)
		if coach != nil || former == nil || *former != leaving || name == nil || *name != "去るコーチ" || country == nil || *country != "GB" {
			t.Fatalf("%s: coach=%v former=%v name=%v country=%v", row.table, coach, former, name, country)
		}
	}
	for _, row := range []struct{ table, id string }{{"coach_earnings", stayingEarning.String()}, {"coach_payouts", stayingPayout.String()}} {
		var coach, former *uuid.UUID
		queryRowArgs(t, `SELECT coach_id, former_coach_id FROM `+row.table+` WHERE id=$1`, []any{row.id}, &coach, &former)
		if coach == nil || *coach != staying || former != nil {
			t.Fatalf("%s staying: coach=%v former=%v", row.table, coach, former)
		}
	}
	// 安全網：退会の手順の外で coach_id が外れても、元のコーチの ID は残る。
	other := settlementEarning(t, staying, 100)
	execSQLArgs(t, `UPDATE coach_earnings SET coach_id=NULL WHERE id=$1`, other)
	var former *uuid.UUID
	queryRowArgs(t, `SELECT former_coach_id FROM coach_earnings WHERE id=$1`, []any{other}, &former)
	if former == nil || *former != staying {
		t.Fatalf("trigger former=%v", former)
	}
}
