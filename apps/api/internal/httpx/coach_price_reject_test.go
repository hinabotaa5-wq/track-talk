package httpx_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// 価格申請の却下（本体 #1551）のテスト。T1〜T9 は Issue の番号。

func rejectCoachPricePath(id string) string {
	return "/v1/admin/coaching/coach-prices/" + id + "/reject"
}

func rejectCoachPrice(t *testing.T, h http.Handler, admin, id string, body any) map[string]any {
	t.Helper()
	rec := doJSON(t, h, http.MethodPost, rejectCoachPricePath(id), admin, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("reject price %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Application map[string]any `json:"application"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return out.Application
}

func applyPrice(t *testing.T, h http.Handler, tc, plan string, yen int) {
	t.Helper()
	if rec := doJSON(t, h, http.MethodPut, "/v1/coach/me/prices/"+plan, tc, map[string]any{"price_yen": yen}); rec.Code != http.StatusOK {
		t.Fatalf("apply %s %d: %d %s", plan, yen, rec.Code, rec.Body.String())
	}
}

type rejectedPriceRow struct {
	Status     string
	RejectedAt *string
	RejectedBy *uuid.UUID
	Reason     *string
}

func rejectedPrice(t *testing.T, id string) rejectedPriceRow {
	t.Helper()
	var r rejectedPriceRow
	queryRowArgs(t, `SELECT status, rejected_at::text, rejected_by, rejection_reason FROM coach_price_applications WHERE id=$1`,
		[]any{id}, &r.Status, &r.RejectedAt, &r.RejectedBy, &r.Reason)
	return r
}

// myRejected は、コーチ本人向けの価格のうち、プランの最新の却下（無ければ nil）。
func myRejected(t *testing.T, h http.Handler, tc, plan string) map[string]any {
	t.Helper()
	rec := doJSON(t, h, http.MethodGet, "/v1/coach/me/prices", tc, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("my prices %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Plans []map[string]any `json:"plans"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	for _, p := range out.Plans {
		if p["plan"] == plan {
			if _, ok := p["rejected"]; !ok {
				t.Fatalf("rejected key missing %v", p)
			}
			r, _ := p["rejected"].(map[string]any)
			return r
		}
	}
	t.Fatalf("plan %s missing", plan)
	return nil
}

func notificationBodies(t *testing.T, recipient uuid.UUID, title string) []string {
	t.Helper()
	var bodies []string
	queryRowArgs(t, `SELECT COALESCE(array_agg(body ORDER BY created_at), '{}') FROM notifications WHERE recipient_id=$1 AND title=$2`,
		[]any{recipient, title}, &bodies)
	return bodies
}

const rejectedTitle = "価格の申請が却下されました"

// readNotifications は、ベルの未読を既読にする。同じ見出しの未読は1件にまとめられる（InsertMessageNotification）ので、
// 却下のたびに既読にして、送った回数を行数で数える。
func readNotifications(t *testing.T, recipient uuid.UUID) {
	t.Helper()
	execSQLArgs(t, `UPDATE notifications SET read_at=now() WHERE recipient_id=$1 AND read_at IS NULL`, recipient)
}

// T1・T2・T6：理由つきで却下でき（理由なしは本体 #1650 で 400）、有効価格・受付状態・切り替え待ちに影響しない。コーチに通知が届く。
func TestCoachPriceReject(t *testing.T) {
	h, _ := setupCoachChoice(t)
	admin := adminToken(t, h)
	coach, tc := onDutyCoach(t, h, admin)

	// 有効価格（スタンダード1,200円）と、切り替え待ちの承認済み（プレミアム）を用意する。
	applyPrice(t, h, tc, "standard", 1200)
	approveCoachPrice(t, h, admin, pendingPriceID(t, h, admin, coach, "standard"))

	// T1：理由つきの却下。切り替え待ちは、一覧を読むと有効化されるので、一覧のあとに直接入れる。
	applyPrice(t, h, tc, "standard", 5000)
	id := pendingPriceID(t, h, admin, coach, "standard")
	approvedPremium := uuid.New()
	execSQLArgs(t, `INSERT INTO coach_price_applications (id, coach_id, plan, price_yen, source, status, approved_at)
		VALUES ($1, $2, 'premium', 30000, 'price', 'approved', now())`, approvedPremium, coach)
	app := rejectCoachPrice(t, h, admin, id, map[string]any{"reason": "  相場から大きく外れています  "})
	if app["status"] != "rejected" || app["rejection_reason"] != "相場から大きく外れています" || app["rejected_at"] == nil {
		t.Fatalf("reject response %v", app)
	}
	if _, ok := app["rejected_by"]; ok {
		t.Fatalf("rejected_by must not be exposed %v", app)
	}
	row := rejectedPrice(t, id)
	if row.Status != "rejected" || row.RejectedAt == nil || row.RejectedBy == nil || row.Reason == nil || *row.Reason != "相場から大きく外れています" {
		t.Fatalf("rejected row %+v", row)
	}
	// 有効価格・受付状態・切り替え待ちは変わらない（却下は切り替えを回さない）。
	var std int
	var onDuty bool
	queryRowArgs(t, `SELECT price_yen FROM coach_prices WHERE coach_id=$1 AND plan='standard'`, []any{coach}, &std)
	queryRowArgs(t, `SELECT on_duty FROM coach_profiles WHERE profile_id=$1`, []any{coach}, &onDuty)
	var premiumStatus string
	queryRowArgs(t, `SELECT status FROM coach_price_applications WHERE id=$1`, []any{approvedPremium}, &premiumStatus)
	if std != 1200 || !onDuty || premiumStatus != "approved" {
		t.Fatalf("side effects std=%d on_duty=%v premium=%s", std, onDuty, premiumStatus)
	}
	// T6：通知は1回、理由入りの本文。
	if bodies := notificationBodies(t, coach, rejectedTitle); len(bodies) != 1 || bodies[0] != "理由：相場から大きく外れています。新しい価格で申請し直すことができます" {
		t.Fatalf("notification %v", bodies)
	}
	readNotifications(t, coach)

	// T2（本体 #1650）：理由の省略・空文字・空白のみ・null は validation_error の 400 で、申請は承認待ちのまま。
	for i, body := range []any{nil, map[string]any{}, map[string]any{"reason": ""}, map[string]any{"reason": " \n\t "}, map[string]any{"reason": nil}} {
		applyPrice(t, h, tc, "standard", 1500+i)
		id := pendingPriceID(t, h, admin, coach, "standard")
		rec := doJSON(t, h, http.MethodPost, rejectCoachPricePath(id), admin, body)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "validation_error") {
			t.Fatalf("body %v: %d %s", body, rec.Code, rec.Body.String())
		}
		if row := rejectedPrice(t, id); row.Status != "pending" || row.Reason != nil {
			t.Fatalf("body %v row %+v", body, row)
		}
		// 承認待ちのまま残るので、次に申請し直せるよう取り下げる。
		if rec := doJSON(t, h, http.MethodPost, "/v1/coach/me/prices/standard/withdraw", tc, nil); rec.Code != http.StatusOK {
			t.Fatalf("withdraw after 400: %d %s", rec.Code, rec.Body.String())
		}
	}
	if bodies := notificationBodies(t, coach, rejectedTitle); len(bodies) != 1 {
		t.Fatalf("notifications after reasonless rejects %v", bodies)
	}

	// T2：500文字ちょうどは通り、501文字は 400。不正な JSON も 400。
	applyPrice(t, h, tc, "standard", 1600)
	id = pendingPriceID(t, h, admin, coach, "standard")
	if rec := doJSON(t, h, http.MethodPost, rejectCoachPricePath(id), admin, map[string]any{"reason": strings.Repeat("あ", 501)}); rec.Code != http.StatusBadRequest ||
		!strings.Contains(rec.Body.String(), "validation_error") {
		t.Fatalf("501 chars %d %s", rec.Code, rec.Body.String())
	}
	req := httptest.NewRequest(http.MethodPost, rejectCoachPricePath(id), strings.NewReader(`{"reason":`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+admin)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("broken json %d %s", rec.Code, rec.Body.String())
	}
	if row := rejectedPrice(t, id); row.Status != "pending" {
		t.Fatalf("rejected by a bad request %+v", row)
	}
	long := strings.Repeat("い", 500)
	if app := rejectCoachPrice(t, h, admin, id, map[string]any{"reason": long}); app["rejection_reason"] != long {
		t.Fatal("500 chars not stored")
	}
	// T6：長い理由は push 本文で100文字に切り詰める。全文は価格画面で読める。
	bodies := notificationBodies(t, coach, rejectedTitle)
	if want := "理由：" + strings.Repeat("い", 100) + "…。新しい価格で申請し直すことができます"; bodies[len(bodies)-1] != want {
		t.Fatalf("long reason body %q", bodies[len(bodies)-1])
	}
	if r := myRejected(t, h, tc, "standard"); r == nil || r["rejection_reason"] != long {
		t.Fatalf("my rejected %v", r)
	}
}

// T3：承認待ち以外は 409、無い ID は 404、運営以外は 403。却下した申請は切り替えの対象にならない。
func TestCoachPriceRejectGuards(t *testing.T) {
	h, _ := setupCoachChoice(t)
	admin := adminToken(t, h)
	coach, tc := onDutyCoach(t, h, admin)

	// applied
	applyPrice(t, h, tc, "standard", 1200)
	applied := pendingPriceID(t, h, admin, coach, "standard")
	approveCoachPrice(t, h, admin, applied)
	// approved（切り替え待ち）
	approved := uuid.New()
	execSQLArgs(t, `INSERT INTO coach_price_applications (id, coach_id, plan, price_yen, source, status, approved_at)
		VALUES ($1, $2, 'premium', 30000, 'price', 'approved', now())`, approved, coach)
	// withdrawn
	applyPrice(t, h, tc, "standard", 1300)
	withdrawn := pendingPriceID(t, h, admin, coach, "standard")
	if rec := doJSON(t, h, http.MethodPost, "/v1/coach/me/prices/standard/withdraw", tc, nil); rec.Code != http.StatusOK {
		t.Fatalf("withdraw %d", rec.Code)
	}
	// rejected
	applyPrice(t, h, tc, "standard", 9000)
	rejected := pendingPriceID(t, h, admin, coach, "standard")
	// 運営以外は 403（却下されない）。
	if rec := doJSON(t, h, http.MethodPost, rejectCoachPricePath(rejected), tc, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("non admin %d", rec.Code)
	}
	rejectCoachPrice(t, h, admin, rejected, map[string]any{"reason": "理由"})

	for name, id := range map[string]string{"applied": applied, "approved": approved.String(), "withdrawn": withdrawn, "rejected": rejected} {
		rec := doJSON(t, h, http.MethodPost, rejectCoachPricePath(id), admin, map[string]any{"reason": "x"})
		if rec.Code != http.StatusConflict {
			t.Fatalf("%s: %d %s", name, rec.Code, rec.Body.String())
		}
	}
	if rec := doJSON(t, h, http.MethodPost, rejectCoachPricePath(uuid.NewString()), admin, map[string]any{"reason": "理由"}); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown %d", rec.Code)
	}
	// 却下した申請は承認もできない。
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/coach-prices/"+rejected+"/approve", admin, nil); rec.Code != http.StatusConflict {
		t.Fatalf("approve rejected %d", rec.Code)
	}
	// 却下した申請は tick（applyDueCoachPrices）で有効にならない。
	if rec := tick(t, h, "tick-secret"); rec.Code != http.StatusOK {
		t.Fatalf("tick %d", rec.Code)
	}
	var std int
	queryRowArgs(t, `SELECT price_yen FROM coach_prices WHERE coach_id=$1 AND plan='standard'`, []any{coach}, &std)
	if row := rejectedPrice(t, rejected); row.Status != "rejected" || std != 1200 {
		t.Fatalf("rejected applied: %+v std=%d", row, std)
	}
}

// T4：却下の直後に同じプランで申請し直せ、承認・切り替えは従来どおり。
// T5：履歴は source=handler の1件だけで、理由の文面を含まない。
func TestCoachPriceRejectReapplyAndAudit(t *testing.T) {
	h, _ := setupCoachChoice(t)
	admin := adminToken(t, h)
	coach, tc := onDutyCoach(t, h, admin)

	applyPrice(t, h, tc, "standard", 7000)
	id := pendingPriceID(t, h, admin, coach, "standard")
	reason := "監査に残らないはずの理由"
	rejectCoachPrice(t, h, admin, id, map[string]any{"reason": reason})

	acts := adminActionsFor(t, id)
	if len(acts) != 1 {
		t.Fatalf("admin actions %+v", acts)
	}
	a := acts[0]
	if a.Source != "handler" || a.Action != "coach_price.reject" || a.TargetType == nil || *a.TargetType != "coach_price_application" ||
		a.Before["status"] != "pending" || a.After["status"] != "rejected" || a.After["plan"] != "standard" || a.After["price_yen"] != float64(7000) {
		t.Fatalf("admin action %+v", a)
	}
	var raw string
	queryRowArgs(t, `SELECT before_state::text || after_state::text || params::text FROM admin_actions WHERE target_id=$1`, []any{id}, &raw)
	if strings.Contains(raw, reason) || strings.Contains(raw, "reason") {
		t.Fatalf("reason copied into history %s", raw)
	}

	// T4：すぐに申請し直せ、承認待ちは1件だけ。
	applyPrice(t, h, tc, "standard", 1800)
	var pendings int
	queryRowArgs(t, `SELECT count(*) FROM coach_price_applications WHERE coach_id=$1 AND plan='standard' AND status='pending'`, []any{coach}, &pendings)
	again := pendingPriceID(t, h, admin, coach, "standard")
	if pendings != 1 || again == id {
		t.Fatalf("reapply pendings=%d id=%s", pendings, again)
	}
	approveCoachPrice(t, h, admin, again)
	if price, pending, approved := planState(t, myCoachPrices(t, h, tc), "standard"); price == nil || *price != 1800 || pending != nil || approved != nil {
		t.Fatal("reapplied price not applied")
	}

	// 履歴が書けなければ却下ごと取り消す。
	applyPrice(t, h, tc, "standard", 2000)
	broken := pendingPriceID(t, h, admin, coach, "standard")
	fn := "coach_price_reject_fail_" + uuidIdent(coach)
	execSQL(t, `CREATE FUNCTION `+fn+`() RETURNS trigger AS $$ BEGIN RAISE EXCEPTION 'injected'; END; $$ LANGUAGE plpgsql`)
	execSQL(t, `CREATE TRIGGER `+fn+` BEFORE INSERT ON admin_actions FOR EACH ROW WHEN (NEW.target_id = '`+broken+`') EXECUTE FUNCTION `+fn+`()`)
	t.Cleanup(func() {
		execSQL(t, `DROP TRIGGER IF EXISTS `+fn+` ON admin_actions`)
		execSQL(t, `DROP FUNCTION IF EXISTS `+fn+`()`)
	})
	if rec := doJSON(t, h, http.MethodPost, rejectCoachPricePath(broken), admin, map[string]any{"reason": "理由"}); rec.Code < 500 {
		t.Fatalf("reject with broken history %d %s", rec.Code, rec.Body.String())
	}
	if row := rejectedPrice(t, broken); row.Status != "pending" {
		t.Fatalf("rejected without history %+v", row)
	}
}

// T7：運営の一覧は却下も含み、承認待ちが先頭・それ以外は新しい順。却下者・理由を返す。
// T8：コーチ本人向けはプランごとの最新の却下だけを返す。
func TestCoachPriceRejectLists(t *testing.T) {
	h, _ := setupCoachChoice(t)
	admin := adminToken(t, h)
	coach, tc := onDutyCoach(t, h, admin)

	applyPrice(t, h, tc, "standard", 1100)
	r1 := pendingPriceID(t, h, admin, coach, "standard")
	rejectCoachPrice(t, h, admin, r1, map[string]any{"reason": "古い却下"})
	applyPrice(t, h, tc, "standard", 1200)
	a := pendingPriceID(t, h, admin, coach, "standard")
	approveCoachPrice(t, h, admin, a)
	applyPrice(t, h, tc, "premium", 30000)
	r2 := pendingPriceID(t, h, admin, coach, "premium")
	rejectCoachPrice(t, h, admin, r2, map[string]any{"reason": "プレミアムの却下"})
	applyPrice(t, h, tc, "standard", 1300)
	p := pendingPriceID(t, h, admin, coach, "standard")

	rec := doJSON(t, h, http.MethodGet, "/v1/admin/coaching/coach-prices", admin, nil)
	var list struct {
		Applications []map[string]any `json:"applications"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	var order []string
	byID := map[string]map[string]any{}
	for _, x := range list.Applications {
		if x["coach_id"] == coach.String() {
			order = append(order, x["id"].(string))
			byID[x["id"].(string)] = x
		}
	}
	if want := []string{p, r2, a, r1}; strings.Join(order, ",") != strings.Join(want, ",") {
		t.Fatalf("order %v want %v", order, want)
	}
	if x := byID[r1]; x["status"] != "rejected" || x["rejection_reason"] != "古い却下" || x["rejected_at"] == nil || x["rejected_by_id"] == nil {
		t.Fatalf("rejected row %v", x)
	}
	if x := byID[r2]; x["rejection_reason"] != "プレミアムの却下" {
		t.Fatalf("reason row %v", x)
	}

	// T8：同じプランで2回目の却下をすると、本人向けは最新の1件だけ。
	rejectCoachPrice(t, h, admin, p, map[string]any{"reason": "新しい却下"})
	if r := myRejected(t, h, tc, "standard"); r == nil || r["id"] != p || r["rejection_reason"] != "新しい却下" {
		t.Fatalf("latest rejected %v", r)
	}
	if r := myRejected(t, h, tc, "premium"); r == nil || r["id"] != r2 {
		t.Fatalf("premium rejected %v", r)
	}
	// 却下のないプランは null。
	other, otc := onDutyCoach(t, h, admin)
	_ = other
	if r := myRejected(t, h, otc, "standard"); r != nil {
		t.Fatalf("no rejection %v", r)
	}
}

// T6・T8：未承認のコーチ（応募フォームの希望価格）の申請も却下できるが、通知は送らない。
// 却下した希望価格は審査画面に出ない。
func TestCoachPriceRejectApplicantDesiredPrice(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupCoachChoice(t)
	admin := adminToken(t, h)

	applicant := uuid.New()
	ta := token(t, applicant)
	body := coachApplicationBody()
	body["desired_standard_price_yen"] = 1500
	if rec := applyCoach(t, h, ta, body); rec.Code != http.StatusOK {
		t.Fatalf("apply %d %s", rec.Code, rec.Body.String())
	}
	id := pendingPriceID(t, h, admin, applicant, "standard")
	rejectCoachPrice(t, h, admin, id, map[string]any{"reason": "希望価格を見直してください"})
	if n := notificationCount(t, applicant, rejectedTitle); n != 0 {
		t.Fatalf("notified unapproved coach %d", n)
	}
	if acts := adminActionsFor(t, id); len(acts) != 1 || acts[0].Action != "coach_price.reject" {
		t.Fatalf("admin actions %+v", acts)
	}
	rec := doJSON(t, h, http.MethodGet, "/v1/admin/coach-applications?status=pending&per_page=100", admin, nil)
	var list struct {
		Applications []struct {
			ProfileID               string `json:"profile_id"`
			DesiredStandardPriceYen *int   `json:"desired_standard_price_yen"`
		} `json:"applications"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	found := false
	for _, a := range list.Applications {
		if a.ProfileID == applicant.String() {
			found = true
			if a.DesiredStandardPriceYen != nil {
				t.Fatalf("rejected desired price still shown %d", *a.DesiredStandardPriceYen)
			}
		}
	}
	if !found {
		t.Fatal("application missing")
	}
}

// T9：migration 000226 の down / up。既存の行（pending / approved / applied / withdrawn / superseded）を壊さず、
// down で却下は取り下げに変わる。CHECK が不正な組み合わせを弾く。トランザクションの中で試して最後に戻す。
func TestCoachPriceRejectionMigrationRoundTrip(t *testing.T) {
	h, _ := setupCoachChoice(t)
	admin := adminToken(t, h)
	coach, _ := onDutyCoach(t, h, admin)
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	exec := func(sql string, args ...any) error {
		_, err := tx.Exec(ctx, "SAVEPOINT s")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = tx.Exec(ctx, sql, args...); err != nil {
			if _, rerr := tx.Exec(ctx, "ROLLBACK TO SAVEPOINT s"); rerr != nil {
				t.Fatal(rerr)
			}
			return err
		}
		_, _ = tx.Exec(ctx, "RELEASE SAVEPOINT s")
		return nil
	}
	file := func(direction string) string {
		src, err := os.ReadFile("../../migrations/000226_coach_price_rejection." + direction + ".sql")
		if err != nil {
			t.Fatal(err)
		}
		return string(src)
	}
	ins := `INSERT INTO coach_price_applications (id, coach_id, plan, price_yen, source, status, approved_at, applied_at, withdrawn_at, rejected_at, rejection_reason)
		VALUES ($1, $2, $3, 1000, 'price', $4, $5, $6, $7, $8, $9)`
	ids := map[string]uuid.UUID{}
	for _, st := range []string{"pending", "approved", "applied", "withdrawn", "superseded", "rejected"} {
		ids[st] = uuid.New()
	}
	plan := map[string]string{"pending": "standard", "approved": "standard", "rejected": "standard", "applied": "premium", "withdrawn": "premium", "superseded": "premium"}
	rows := map[string][]any{
		"pending":    {nil, nil, nil, nil, nil},
		"approved":   {"now", nil, nil, nil, nil},
		"applied":    {"now", "now", nil, nil, nil},
		"withdrawn":  {nil, nil, "now", nil, nil},
		"superseded": {"now", nil, nil, nil, nil},
		"rejected":   {nil, nil, nil, "now", "理由"},
	}
	ts := func(v any) any {
		if v == "now" {
			return "2026-12-10T00:00:00Z"
		}
		return v
	}
	for st, v := range rows {
		if err := exec(ins, ids[st], coach, plan[st], st, ts(v[0]), ts(v[1]), ts(v[2]), ts(v[3]), v[4]); err != nil {
			t.Fatalf("insert %s: %v", st, err)
		}
	}
	// CHECK が弾く組み合わせ。
	for name, v := range map[string][]any{
		"rejected without rejected_at": {"rejected", nil, nil, nil, nil, nil},
		"pending with reason":          {"pending", nil, nil, nil, nil, "理由"},
		"pending with rejected_at":     {"pending", nil, nil, nil, "now", nil},
		"rejected with approved_at":    {"rejected", "now", nil, nil, "now", nil},
		"withdrawn with reason":        {"withdrawn", nil, nil, "now", nil, "理由"},
	} {
		if err := exec(ins, uuid.New(), coach, "premium", v[0], ts(v[1]), ts(v[2]), ts(v[3]), ts(v[4]), v[5]); err == nil {
			t.Fatalf("%s was accepted", name)
		}
	}

	if err := exec(file("down")); err != nil {
		t.Fatalf("down: %v", err)
	}
	var status string
	var withdrawnAt *string
	if err := tx.QueryRow(ctx, `SELECT status, withdrawn_at::text FROM coach_price_applications WHERE id=$1`, ids["rejected"]).Scan(&status, &withdrawnAt); err != nil ||
		status != "withdrawn" || withdrawnAt == nil {
		t.Fatalf("down rejected -> %s %v %v", status, withdrawnAt, err)
	}
	for _, st := range []string{"pending", "approved", "applied", "withdrawn", "superseded"} {
		if err := tx.QueryRow(ctx, `SELECT status FROM coach_price_applications WHERE id=$1`, ids[st]).Scan(&status); err != nil || status != st {
			t.Fatalf("down broke %s: %s %v", st, status, err)
		}
	}
	var cols int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns WHERE table_name='coach_price_applications' AND column_name IN ('rejected_at','rejected_by','rejection_reason')`).Scan(&cols); err != nil || cols != 0 {
		t.Fatalf("down columns %d %v", cols, err)
	}
	if err := exec(`UPDATE coach_price_applications SET status='rejected' WHERE id=$1`, ids["pending"]); err == nil {
		t.Fatal("rejected accepted after down")
	}

	if err := exec(file("up")); err != nil {
		t.Fatalf("up: %v", err)
	}
	for _, st := range []string{"pending", "approved", "applied", "withdrawn", "superseded"} {
		if err := tx.QueryRow(ctx, `SELECT status FROM coach_price_applications WHERE id=$1`, ids[st]).Scan(&status); err != nil || status != st {
			t.Fatalf("up broke %s: %s %v", st, status, err)
		}
	}
	if err := exec(`UPDATE coach_price_applications SET status='rejected', rejected_at=now(), rejection_reason='再' WHERE id=$1`, ids["pending"]); err != nil {
		t.Fatalf("reject after up: %v", err)
	}
}
