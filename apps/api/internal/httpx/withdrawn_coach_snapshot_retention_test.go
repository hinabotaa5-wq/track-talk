package httpx_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
)

// 差分監査 2026-12-25 D-1：退会したコーチの名前・登録国のスナップショット（#2406 で報酬・送金の行に写したもの）は、
// 精算記録と同じ税務期限（作成した年の8年後の3月16日 00:00 日本時間）を過ぎたら消す。
// 金額と元のコーチの ID は残す。在籍中のコーチの行と、期限前の行には触らない。
func TestWithdrawnCoachSnapshotRetention(t *testing.T) {
	h, clock := retentionCleanupHarness(t, false)
	former := uuid.New()
	active := uuid.New()
	execSQLArgs(t, `INSERT INTO profiles(id) VALUES($1)`, active)

	earning := func(coach *uuid.UUID, confirmed time.Time) uuid.UUID {
		id := uuid.New()
		execSQLArgs(t, `INSERT INTO coach_earnings(id,coach_id,source,gross_yen,share_percent,amount_yen,confirmed_at,former_coach_id,former_coach_name,former_coach_country)
VALUES($1,$2,'review',1000,70,700,$3,$4,'元コーチ','JP')`, id, coach, confirmed, former)
		return id
	}
	payout := func(paidAt *time.Time, created time.Time, month string) uuid.UUID {
		id := uuid.New()
		status, transfer := "pending", (*string)(nil)
		if paidAt != nil {
			status, transfer = "paid", strp("tr_snapshot_"+id.String())
		}
		execSQLArgs(t, `INSERT INTO coach_payouts(id,coach_id,month,amount_yen,status,stripe_transfer_id,paid_at,created_at,former_coach_id,former_coach_name,former_coach_country)
VALUES($1,NULL,$2::date,700,$3,$4,$5,$6,$7,'元コーチ','JP')`, id, month, status, transfer, paidAt, created, former)
		return id
	}

	old := earning(nil, atJST(2026, 6, 1, 12, 0, 0))
	// 暦年は日本時間：1/1 早朝（UTC ではまだ前年）の確定は 2035-03-16 から。
	jan1 := earning(nil, atJST(2027, 1, 1, 0, 30, 0))
	// 在籍中のコーチの行（coach_id がある）は、スナップショットがあっても消さない。
	live := earning(&active, atJST(2026, 6, 1, 12, 0, 0))
	paid2026 := atJST(2026, 12, 15, 10, 0, 0)
	paidOld := payout(&paid2026, atJST(2026, 12, 1, 0, 0, 0), "2026-11-01")
	// 未払いの送金は作成日で数える。
	pendingNew := payout(nil, atJST(2027, 2, 1, 0, 0, 0), "2027-01-01")

	run := func(at time.Time) (int64, int64) {
		t.Helper()
		*clock = at
		rec := cleanupRequest(h, "retention-cleanup")
		if rec.Code != http.StatusOK {
			t.Fatalf("cleanup at %s: %d %s", at, rec.Code, rec.Body.String())
		}
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		e, ok1 := body["withdrawn_coach_earning_snapshots_cleared"].(float64)
		p, ok2 := body["withdrawn_coach_payout_snapshots_cleared"].(float64)
		if !ok1 || !ok2 {
			t.Fatalf("result lacks snapshot counts: %s", rec.Body.String())
		}
		return int64(e), int64(p)
	}
	snapshot := func(table string, id uuid.UUID) (name, country *string, formerID *uuid.UUID) {
		t.Helper()
		queryRowArgs(t, `SELECT former_coach_name, former_coach_country, former_coach_id FROM `+table+` WHERE id=$1`, []any{id}, &name, &country, &formerID)
		return
	}
	expect := func(label, table string, id uuid.UUID, cleared bool) {
		t.Helper()
		name, country, formerID := snapshot(table, id)
		if cleared && (name != nil || country != nil) {
			t.Fatalf("%s: %s %s not cleared (%v %v)", label, table, id, name, country)
		}
		if !cleared && (name == nil || country == nil) {
			t.Fatalf("%s: %s %s cleared too early", label, table, id)
		}
		if formerID == nil || *formerID != former {
			t.Fatalf("%s: %s %s lost former_coach_id", label, table, id)
		}
	}

	if e, p := run(atJST(2034, 3, 15, 23, 59, 59)); e != 0 || p != 0 {
		t.Fatalf("before deadline cleared %d earnings %d payouts", e, p)
	}
	expect("2034-03-15", "coach_earnings", old, false)
	expect("2034-03-15", "coach_payouts", paidOld, false)

	if e, p := run(atJST(2034, 3, 16, 0, 0, 0)); e != 1 || p != 1 {
		t.Fatalf("2034-03-16 cleared %d earnings %d payouts, want 1 and 1", e, p)
	}
	expect("2034-03-16", "coach_earnings", old, true)
	expect("2034-03-16", "coach_payouts", paidOld, true)
	expect("2034-03-16", "coach_earnings", jan1, false)
	expect("2034-03-16", "coach_payouts", pendingNew, false)
	// 2回目は何も変えない。
	if e, p := run(atJST(2034, 3, 17, 0, 0, 0)); e != 0 || p != 0 {
		t.Fatalf("second run cleared %d earnings %d payouts", e, p)
	}

	if e, p := run(atJST(2035, 3, 16, 0, 0, 0)); e != 1 || p != 1 {
		t.Fatalf("2035-03-16 cleared %d earnings %d payouts, want 1 and 1", e, p)
	}
	expect("2035-03-16", "coach_earnings", jan1, true)
	expect("2035-03-16", "coach_payouts", pendingNew, true)

	name, _, _ := snapshot("coach_earnings", live)
	if name == nil {
		t.Fatal("active coach's earning snapshot cleared")
	}
	var amount int
	queryRowArgs(t, `SELECT amount_yen FROM coach_earnings WHERE id=$1`, []any{old}, &amount)
	if amount != 700 {
		t.Fatalf("earning amount changed: %d", amount)
	}
}
