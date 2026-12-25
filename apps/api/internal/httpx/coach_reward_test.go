package httpx_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/jackc/pgx/v5/pgxpool"
)

// A13: 合意通貨報酬の計上・冪等・プレミアム未確定・送金対象外・
// 送金アダプタ未接続では実送金しないこと・明細・品質減額相殺。
func TestCoachRewardAccrualRemittanceAndStatement(t *testing.T) {
	h := setup(t)
	admin := adminToken(t, h)
	coach, _ := onDutyCoach(t, h, admin)
	order := "ord-a13-" + uuid.NewString()
	accrue := func(body map[string]any) (int, map[string]any) {
		rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/rewards/accrue", admin, body)
		var v map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &v)
		return rec.Code, v
	}
	body := map[string]any{
		"coach_id": coach, "order_id": order, "unit_id": "unit-1",
		"unit_kind": "single", "product": "standard",
		"base_currency": "USD", "base_amount_minor": 5000,
		"outcome": "completed", "completed_at": "2026-12-10T00:00:00Z",
	}
	code, v := accrue(body)
	if code != http.StatusCreated {
		t.Fatalf("accrue %d %v", code, v)
	}
	reward := v["reward"].(map[string]any)
	if reward["reward_amount_minor"] != float64(3500) || reward["closing_date"] != "2026-12-15" ||
		reward["route"] != "wise" || reward["carried_over"] != false {
		t.Fatalf("reward %+v", reward)
	}
	rewardID := reward["id"].(string)
	// Idempotent replay returns the same record; different figures conflict.
	code, v = accrue(body)
	if code != http.StatusCreated || v["reward"].(map[string]any)["id"] != rewardID {
		t.Fatalf("replay %d %v", code, v)
	}
	changed := map[string]any{}
	for k, val := range body {
		changed[k] = val
	}
	changed["base_amount_minor"] = 6000
	if code, _ := accrue(changed); code != http.StatusConflict {
		t.Fatalf("conflict code %d", code)
	}
	// 実在しないコーチには計上しない（穴調査 4-12、本体 #2060）。
	ghost := map[string]any{}
	for k, val := range body {
		ghost[k] = val
	}
	ghost["coach_id"] = uuid.New()
	ghost["unit_id"] = "unit-ghost"
	if code, v := accrue(ghost); code != http.StatusNotFound {
		t.Fatalf("ghost coach %d %v", code, v)
	}
	// Ineligible outcome and unconfirmed premium accrue nothing.
	changed["unit_id"] = "unit-2"
	changed["base_amount_minor"] = 5000
	changed["outcome"] = "declined"
	if code, _ := accrue(changed); code != http.StatusUnprocessableEntity {
		t.Fatalf("declined code %d", code)
	}
	changed["outcome"] = "completed"
	changed["product"] = "premium"
	if code, _ := accrue(changed); code != http.StatusUnprocessableEntity {
		t.Fatalf("premium unconfirmed code %d", code)
	}

	execSQLArgs(t, `INSERT INTO coach_matrix_records (coach_id,work_country,work_state,work_city,tax_status)
		VALUES ($1,'US','FL','Orlando','us_person')`, coach)
	// Unverified coach is never a remittance target (B4/B5).
	remit := func() (int, map[string]any) {
		rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/remittances", admin, map[string]any{
			"coach_id": coach, "currency": "USD", "closing_on_or_before": "2026-12-15",
			"idempotency_key": "remit-a13-" + order,
		})
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	if code, v := remit(); code != http.StatusConflict || !strings.Contains(v["error"].(map[string]any)["code"].(string), "coach_unverified") {
		t.Fatalf("unverified remit %d %v", code, v)
	}
	// Record identity + tax status (operator input only; no outreach).
	rec := doJSON(t, h, http.MethodPut, "/v1/admin/coaching/coaches/"+coach.String()+"/tax-record", admin, map[string]any{
		"work_country": "US", "work_state": "FL", "work_city": "Casselberry",
		"tax_status": "us_person", "identity_verified_at": "2026-12-01T00:00:00Z",
		"confirmed_at": "2026-12-01T00:00:00Z",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("tax record %d %s", rec.Code, rec.Body.String())
	}
	execSQLArgs(t, `DELETE FROM coach_matrix_records WHERE coach_id=$1`, coach)
	checkBlocked := func() {
		t.Helper()
		if code, v := remit(); code != 409 || v["error"].(map[string]any)["code"] != "coach_unverified" {
			t.Fatalf("matrix gate %d %v", code, v)
		}
	}
	checkBlocked()
	execSQLArgs(t, `INSERT INTO coach_matrix_records (coach_id,work_country,work_state,work_city,tax_status)
		VALUES ($1,'US','FL','Orlando','foreign')`, coach)
	checkBlocked()
	// Pending sale judgments must not block earned payouts.
	execSQLArgs(t, `UPDATE coach_matrix_records SET withholding_setup_done=true WHERE coach_id=$1`, coach)
	code, v = remit()
	if code != http.StatusCreated {
		t.Fatalf("remit %d %v", code, v)
	}
	remittance := v["remittance"].(map[string]any)
	if remittance["amount_minor"] != float64(3500) || remittance["status"] != "pending" {
		t.Fatalf("remittance %+v", remittance)
	}
	// Replay with the same key returns the same remittance (no double bundle).
	code, v = remit()
	if code != http.StatusCreated || v["remittance"].(map[string]any)["id"] != remittance["id"] {
		t.Fatalf("remit replay %d %v", code, v)
	}
	sendBlocked := func() {
		t.Helper()
		rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/remittances/"+remittance["id"].(string)+"/send", admin, map[string]any{})
		if rec.Code != 409 || !strings.Contains(rec.Body.String(), "coach_unverified") {
			t.Fatalf("send gate %d %s", rec.Code, rec.Body)
		}
	}
	execSQLArgs(t, `UPDATE coach_matrix_records SET tax_status='unconfirmed' WHERE coach_id=$1`, coach)
	sendBlocked()
	execSQLArgs(t, `DELETE FROM coach_matrix_records WHERE coach_id=$1`, coach)
	sendBlocked()
	execSQLArgs(t, `INSERT INTO coach_matrix_records (coach_id,work_country,work_state,work_city,tax_status)
		VALUES ($1,'US','FL','Orlando','us_person')`, coach)
	// No adapter configured: send is refused and nothing is paid.
	rec = doJSON(t, h, http.MethodPost,
		"/v1/admin/coaching/remittances/"+remittance["id"].(string)+"/send", admin, map[string]any{})
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("send disabled %d %s", rec.Code, rec.Body.String())
	}
	var status string
	queryRowArgs(t, `SELECT status FROM coach_reward_records WHERE id=$1`, []any{rewardID}, &status)
	if status != "accrued" {
		t.Fatalf("reward status after refused send %q", status)
	}

	// Quality reduction cancels proportionally (half of the unit price).
	rec = doJSON(t, h, http.MethodPost,
		"/v1/admin/coaching/rewards/"+rewardID+"/quality-cancel", admin, map[string]any{
			"reduction_minor": 2500, "unit_allocation_minor": 5000,
		})
	if rec.Code != http.StatusOK {
		t.Fatalf("quality cancel %d %s", rec.Code, rec.Body.String())
	}
	var cancelled map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &cancelled)
	r := cancelled["reward"].(map[string]any)
	if r["cancellation_minor"] != float64(1750) || r["net_amount_minor"] != float64(1750) {
		t.Fatalf("cancelled %+v", r)
	}

	// Statement carries every required item and reconciles with A10 events.
	rec = doJSON(t, h, http.MethodGet, "/v1/admin/coaching/rewards?coach_id="+coach.String(), admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("statement %d %s", rec.Code, rec.Body.String())
	}
	var stmt struct {
		Rewards []map[string]any `json:"rewards"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &stmt)
	if len(stmt.Rewards) != 1 {
		t.Fatalf("statement rows %+v", stmt.Rewards)
	}
	line := stmt.Rewards[0]
	for _, key := range []string{"order_id", "unit_id", "base_amount_minor", "rate_bps",
		"reward_amount_minor", "cancellation_minor", "offset_minor",
		"remittance_currency", "remittance_amount_minor", "remittance_date",
		"statement_valid", "order_record_matches"} {
		if _, ok := line[key]; !ok {
			t.Fatalf("statement missing %s: %+v", key, line)
		}
	}
	if line["statement_valid"] != true || line["order_record_matches"] != true {
		t.Fatalf("statement line %+v", line)
	}
	// Non-admin cannot read the admin statement.
	user := uuid.New()
	tok := token(t, user)
	if rec := doJSON(t, h, http.MethodGet, "/v1/admin/coaching/rewards", tok, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("non-admin statement %d", rec.Code)
	}
}

// Domestic JPY rewards carry over once when under ¥3,000.
func TestCoachRewardDomesticCarryOver(t *testing.T) {
	h := setup(t)
	admin := adminToken(t, h)
	coach, _ := onDutyCoach(t, h, admin)
	rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/rewards/accrue", admin, map[string]any{
		"coach_id": coach, "order_id": "ord-a13-jp-" + uuid.NewString(), "unit_id": "unit-1",
		"base_currency": "JPY", "base_amount_minor": 1000,
		"completed_at": "2026-12-10T00:00:00Z",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("accrue %d %s", rec.Code, rec.Body.String())
	}
	var v struct {
		Reward map[string]any `json:"reward"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &v)
	if v.Reward["reward_amount_minor"] != float64(700) || v.Reward["carried_over"] != true ||
		v.Reward["pay_latest"] != "2027-02-15" || v.Reward["route"] != "domestic_stripe" {
		t.Fatalf("domestic reward %+v", v.Reward)
	}

	execSQLArgs(t, `INSERT INTO coach_matrix_records (coach_id) VALUES ($1)`, coach)
	rec = doJSON(t, h, http.MethodPut, "/v1/admin/coaching/coaches/"+coach.String()+"/tax-record", admin, map[string]any{
		"work_country": "JP", "work_state": "Tokyo", "work_city": "Tokyo", "tax_status": "foreign",
		"identity_verified_at": "2026-12-01T00:00:00Z", "confirmed_at": "2026-12-01T00:00:00Z",
	})
	if rec.Code != 200 {
		t.Fatal(rec.Body)
	}
	rec = doJSON(t, h, http.MethodPost, "/v1/admin/coaching/remittances", admin, map[string]any{
		"coach_id": coach, "currency": "JPY", "closing_on_or_before": "2027-02-15",
	})
	var out struct{ Remittance struct{ ID string } }
	if rec.Code != 201 || json.Unmarshal(rec.Body.Bytes(), &out) != nil {
		t.Fatal(rec.Body)
	}
	rec = doJSON(t, h, http.MethodPost, "/v1/admin/coaching/remittances/"+out.Remittance.ID+"/send", admin, map[string]any{})
	if rec.Code != 503 {
		t.Fatal(rec.Body)
	}
}

// 国内未払い額 (CoachRewardUnpaidDomestic) は相殺 (offset_minor) 込みの実額。
// 繰り越し判定 (¥3,000 未満) が実際に払う額と一致するための集計（#2499）。
func TestCoachRewardUnpaidDomesticIncludesOffset(t *testing.T) {
	_ = setup(t)
	pool, err := pgxpool.New(context.Background(), testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	q := db.New(pool)

	seed := func(coachID uuid.UUID, status string, reward, cancellation, offset int64) {
		t.Helper()
		id := uuid.New()
		execSQLArgs(t, `INSERT INTO coach_reward_records (id,coach_id,order_id,unit_id,unit_kind,base_currency,base_amount_minor,
			rate_bps,reward_amount_minor,cancellation_minor,offset_minor,status,route,closing_date,pay_earliest,pay_latest,
			completed_at,idempotency_key)
			VALUES ($1,$2,$3,'u1','single','JPY',5000,7000,$4,$5,$6,$7,'domestic_stripe',
			CURRENT_DATE,CURRENT_DATE,CURRENT_DATE+30,now(),$8)`,
			id, coachID, "ord-"+id.String(), reward, cancellation, offset, status, "reward:"+id.String())
	}
	unpaid := func(coachID uuid.UUID) int64 {
		t.Helper()
		row, err := q.CoachRewardUnpaidDomestic(context.Background(), coachID)
		if err != nil {
			t.Fatal(err)
		}
		return row.UnpaidMinor
	}

	// 相殺がある場合: 3500 - 500 (取消) - 1000 (相殺) = 2000。
	withOffset := uuid.New()
	seed(withOffset, "partially_cancelled", 3500, 500, 1000)
	if got := unpaid(withOffset); got != 2000 {
		t.Fatalf("unpaid with offset = %d, want 2000", got)
	}

	// 相殺がない場合: 従来どおり 3500 - 500 = 3000。
	withoutOffset := uuid.New()
	seed(withoutOffset, "partially_cancelled", 3500, 500, 0)
	if got := unpaid(withoutOffset); got != 3000 {
		t.Fatalf("unpaid without offset = %d, want 3000", got)
	}

	// 相殺が報酬を超える行は 0 として数え、他の行の未払いを減らさない
	// （送金束ねが純額 0 以下の行を対象外にするのと同じ実額）。
	excessOffset := uuid.New()
	seed(excessOffset, "partially_cancelled", 3500, 0, 4000)
	seed(excessOffset, "accrued", 2800, 0, 0)
	if got := unpaid(excessOffset); got != 2800 {
		t.Fatalf("unpaid with excess offset = %d, want 2800", got)
	}
}
