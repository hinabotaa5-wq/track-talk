package httpx_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// 運営の状態変更操作の実行者と履歴（本体 #1379、防御監査 ACC-FULL-22）。

type adminActionRow struct {
	ActorID    uuid.UUID
	Action     string
	TargetType *string
	TargetID   *string
	Before     map[string]any
	After      map[string]any
	Source     string
}

// adminActionsFor は、対象（target_id）の履歴を古い順に返す。
func adminActionsFor(t *testing.T, targetID string) []adminActionRow {
	t.Helper()
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	rows, err := pool.Query(ctx, `
		SELECT actor_id, action, target_type, target_id, before_state, after_state, source
		FROM admin_actions WHERE target_id = $1 ORDER BY created_at, id`, targetID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []adminActionRow
	for rows.Next() {
		var a adminActionRow
		var before, after []byte
		if err := rows.Scan(&a.ActorID, &a.Action, &a.TargetType, &a.TargetID, &before, &after, &a.Source); err != nil {
			t.Fatal(err)
		}
		if before != nil {
			_ = json.Unmarshal(before, &a.Before)
		}
		if after != nil {
			_ = json.Unmarshal(after, &a.After)
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// auditAdmin は、ID の分かる運営者を作る。
func auditAdmin(t *testing.T, h http.Handler) (uuid.UUID, string) {
	t.Helper()
	id := uuid.New()
	tok := token(t, id)
	if rec := doJSON(t, h, http.MethodGet, "/v1/me", tok, nil); rec.Code != http.StatusOK {
		t.Fatalf("admin me %d", rec.Code)
	}
	setAdmin(t, id)
	return id, tok
}

func wantAdminAction(t *testing.T, label string, got adminActionRow, actor uuid.UUID, action, targetType, targetID, source string) {
	t.Helper()
	if got.ActorID != actor || got.Action != action || got.Source != source ||
		got.TargetType == nil || *got.TargetType != targetType || got.TargetID == nil || *got.TargetID != targetID {
		tt, ti := "<nil>", "<nil>"
		if got.TargetType != nil {
			tt = *got.TargetType
		}
		if got.TargetID != nil {
			ti = *got.TargetID
		}
		t.Fatalf("%s: got actor=%s action=%q target=%s/%s source=%s; want actor=%s action=%q target=%s/%s source=%s",
			label, got.ActorID, got.Action, tt, ti, got.Source, actor, action, targetType, targetID, source)
	}
}

// 止める→戻す→止めると履歴が3件残り、上書きされない。実行者と前後の状態が入る。
// 失敗した操作・運営でない人の操作は残らない。
func TestAdminActionsCoachSuspendToggleKeepsHistory(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setup(t)
	adminID, tadmin := auditAdmin(t, h)
	coach, tc := onDutyCoach(t, h, tadmin)
	cid := coach.String()

	steps := []struct{ action, path, before, after string }{
		{"coach.suspend", "suspend", "approved", "suspended"},
		{"coach.resume", "resume", "suspended", "approved"},
		{"coach.suspend", "suspend", "approved", "suspended"},
	}
	for _, st := range steps {
		if rec := doJSON(t, h, http.MethodPost, coachSuspendPath(coach, st.path), tadmin, nil); rec.Code != http.StatusOK {
			t.Fatalf("%s %d %s", st.path, rec.Code, rec.Body.String())
		}
	}
	// 失敗（二度止める＝409）と、運営でない人（403）は履歴に残らない。
	if rec := doJSON(t, h, http.MethodPost, coachSuspendPath(coach, "suspend"), tadmin, nil); rec.Code != http.StatusConflict {
		t.Fatalf("suspend twice %d", rec.Code)
	}
	if rec := doJSON(t, h, http.MethodPost, coachSuspendPath(coach, "resume"), tc, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("non-admin resume %d", rec.Code)
	}

	got := adminActionsFor(t, cid)
	// 審査（onDutyCoach の承認）の1件のあとに、止める・戻す・止めるの3件。
	if len(got) != 1+len(steps) {
		t.Fatalf("history %d rows: %+v", len(got), got)
	}
	wantAdminAction(t, "approve", got[0], got[0].ActorID, "coach_application.approve", "coach", cid, "handler")
	for i, st := range steps {
		a := got[i+1]
		wantAdminAction(t, st.action, a, adminID, st.action, "coach", cid, "handler")
		if a.Before["status"] != st.before || a.After["status"] != st.after {
			t.Fatalf("%d %s: status %v→%v, want %s→%s", i, st.action, a.Before["status"], a.After["status"], st.before, st.after)
		}
	}
}

// 審査・特集・Wise の印・評価リセットは、それぞれ前後の状態つきで1件ずつ残る。
func TestAdminActionsCoachOperationsRecordState(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setup(t)
	adminID, tadmin := auditAdmin(t, h)

	// 却下
	rejected, _ := pendingCoachWithPhoto(t, h)
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coach-applications/"+rejected.String()+"/reject", tadmin, nil); rec.Code != http.StatusOK {
		t.Fatalf("reject %d %s", rec.Code, rec.Body.String())
	}
	got := adminActionsFor(t, rejected.String())
	if len(got) != 1 {
		t.Fatalf("reject history %+v", got)
	}
	wantAdminAction(t, "reject", got[0], adminID, "coach_application.reject", "coach", rejected.String(), "handler")
	if got[0].Before["status"] != "pending" || got[0].After["status"] != "rejected" {
		t.Fatalf("reject state %v→%v", got[0].Before["status"], got[0].After["status"])
	}

	// 承認
	coach, _ := pendingCoachWithPhoto(t, h)
	cid := coach.String()
	if rec := approveCoachApplication(t, h, tadmin, coach); rec.Code != http.StatusOK {
		t.Fatalf("approve %d %s", rec.Code, rec.Body.String())
	}
	got = adminActionsFor(t, cid)
	if len(got) != 1 {
		t.Fatalf("approve history %+v", got)
	}
	wantAdminAction(t, "approve", got[0], adminID, "coach_application.approve", "coach", cid, "handler")
	if got[0].Before["status"] != "pending" || got[0].After["status"] != "approved" || got[0].After["is_featured"] != true {
		t.Fatalf("approve state %v→%v", got[0].Before, got[0].After)
	}

	// 特集から外す
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/coaches/"+cid+"/featured", tadmin, map[string]any{"is_featured": false}); rec.Code != http.StatusOK {
		t.Fatalf("featured %d %s", rec.Code, rec.Body.String())
	}
	// Wise の印を付ける
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/coaches/"+cid+"/wise-identity", tadmin, map[string]any{"verified": true}); rec.Code != http.StatusOK {
		t.Fatalf("wise %d %s", rec.Code, rec.Body.String())
	}
	// 評価リセット
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/coaches/"+cid+"/reset-rating", tadmin, nil); rec.Code != http.StatusOK {
		t.Fatalf("reset %d %s", rec.Code, rec.Body.String())
	}
	got = adminActionsFor(t, cid)
	if len(got) != 4 {
		t.Fatalf("history %d %+v", len(got), got)
	}
	wantAdminAction(t, "featured", got[1], adminID, "coach.featured", "coach", cid, "handler")
	if got[1].Before["is_featured"] != true || got[1].After["is_featured"] != false || got[1].After["featured_order"] != nil {
		t.Fatalf("featured state %v→%v", got[1].Before, got[1].After)
	}
	wantAdminAction(t, "wise", got[2], adminID, "coach.wise_identity", "coach", cid, "handler")
	if got[2].Before["wise_identity_verified_at"] != nil || got[2].After["wise_identity_verified_at"] == nil {
		t.Fatalf("wise state %v→%v", got[2].Before, got[2].After)
	}
	wantAdminAction(t, "reset", got[3], adminID, "coach.reset_rating", "coach", cid, "handler")
	if got[3].Before["rating_reset_at"] != nil || got[3].After["rating_reset_at"] == nil {
		t.Fatalf("reset state %v→%v", got[3].Before, got[3].After)
	}

	// 存在しないコーチは 404 のまま、履歴は残らない。
	missing := uuid.NewString()
	for p, body := range map[string]any{
		"featured":      map[string]any{"is_featured": false},
		"wise-identity": map[string]any{"verified": true},
		"reset-rating":  nil,
	} {
		if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/coaches/"+missing+"/"+p, tadmin, body); rec.Code != http.StatusNotFound {
			t.Fatalf("%s missing %d %s", p, rec.Code, rec.Body.String())
		}
	}
	if got := adminActionsFor(t, missing); len(got) != 0 {
		t.Fatalf("missing coach history %+v", got)
	}
}

// 契約の停止・再開も、実行者と前後の状態で残る。
func TestAdminActionsContractSuspendResume(t *testing.T) {
	h := setup(t)
	adminID, tadmin := auditAdmin(t, h)
	_, _, id := activeContract(t, h)
	for _, p := range []string{"suspend", "resume"} {
		if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/contracts/"+id+"/"+p, tadmin, nil); rec.Code != http.StatusOK {
			t.Fatalf("%s %d %s", p, rec.Code, rec.Body.String())
		}
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/contracts/"+uuid.NewString()+"/suspend", tadmin, nil); rec.Code != http.StatusConflict {
		t.Fatalf("missing contract %d", rec.Code)
	}
	got := adminActionsFor(t, id)
	if len(got) != 2 {
		t.Fatalf("history %+v", got)
	}
	wantAdminAction(t, "suspend", got[0], adminID, "coaching_contract.suspend", "coaching_contract", id, "handler")
	wantAdminAction(t, "resume", got[1], adminID, "coaching_contract.resume", "coaching_contract", id, "handler")
	if got[0].Before["status"] != "active" || got[0].After["status"] != "suspended" || got[0].After["suspended_at"] == nil ||
		got[1].Before["status"] != "suspended" || got[1].After["status"] != "active" {
		t.Fatalf("contract state %v→%v / %v→%v", got[0].Before, got[0].After, got[1].Before, got[1].After)
	}
}

// ハンドラが自分で記録しない運営の書き込みも、成功したものは実行者・ルート・対象で1件残る（source=request）。
func TestAdminActionsRequestLevelFallback(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setup(t)
	adminID, tadmin := auditAdmin(t, h)
	coach, _ := onDutyCoach(t, h, tadmin)
	cid := coach.String()
	before := len(adminActionsFor(t, cid))
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/coaches/"+cid+"/country", tadmin, map[string]any{"country_code": "US"}); rec.Code != http.StatusOK {
		t.Fatalf("country %d %s", rec.Code, rec.Body.String())
	}
	// 入力エラー（400）は残らない。
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/coaches/"+cid+"/country", tadmin, map[string]any{"country_code": "usa"}); rec.Code < 400 {
		t.Fatalf("bad country %d", rec.Code)
	}
	got := adminActionsFor(t, cid)
	if len(got) != before+1 {
		t.Fatalf("history %+v", got)
	}
	a := got[len(got)-1]
	wantAdminAction(t, "country", a, adminID, "POST /v1/admin/coaching/coaches/{id}/country", "coaches", cid, "request")
	if a.Before != nil || a.After != nil {
		t.Fatalf("request-level row has state %v %v", a.Before, a.After)
	}
	// 本文は残さない。
	var params string
	queryRowArgs(t, `SELECT params::text FROM admin_actions WHERE target_id = $1 AND source = 'request'`, []any{cid}, &params)
	if params != `{"id": "`+cid+`"}` {
		t.Fatalf("params %s", params)
	}

	// 一般利用者の書き込みは残らない（requireAdmin を通らない）。
	user := uuid.New()
	tu := token(t, user)
	if rec := doJSON(t, h, http.MethodPatch, "/v1/me", tu, map[string]any{"nickname": "てすと", "events": []string{"100m"}, "birth_year": 1995}); rec.Code != http.StatusOK {
		t.Fatalf("user patch %d %s", rec.Code, rec.Body.String())
	}
	var n int
	queryRowArgs(t, `SELECT count(*)::int FROM admin_actions WHERE actor_id = $1`, []any{user}, &n)
	if n != 0 {
		t.Fatalf("user write recorded %d", n)
	}
}

// 履歴が書けないとき: 前後の状態つきの操作は操作ごと取り消し、後追い記録の操作は成功のまま（ログに警告）。
func TestAdminActionsWriteFailure(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setup(t)
	_, tadmin := auditAdmin(t, h)
	coach, _ := onDutyCoach(t, h, tadmin)
	cid := coach.String()
	fn := "admin_actions_fail_" + uuidIdent(coach)
	execSQL(t, `CREATE FUNCTION `+fn+`() RETURNS trigger AS $$ BEGIN RAISE EXCEPTION 'injected'; END; $$ LANGUAGE plpgsql`)
	execSQL(t, `CREATE TRIGGER `+fn+` BEFORE INSERT ON admin_actions FOR EACH ROW WHEN (NEW.target_id = '`+cid+`') EXECUTE FUNCTION `+fn+`()`)
	t.Cleanup(func() {
		execSQL(t, `DROP TRIGGER IF EXISTS `+fn+` ON admin_actions`)
		execSQL(t, `DROP FUNCTION IF EXISTS `+fn+`()`)
	})
	before := len(adminActionsFor(t, cid))

	if rec := doJSON(t, h, http.MethodPost, coachSuspendPath(coach, "suspend"), tadmin, nil); rec.Code < 500 {
		t.Fatalf("suspend with broken history %d %s", rec.Code, rec.Body.String())
	}
	var status string
	queryRowArgs(t, `SELECT status FROM coach_profiles WHERE profile_id = $1`, []any{coach}, &status)
	if status != "approved" {
		t.Fatalf("suspend applied without history: %s", status)
	}

	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/coaches/"+cid+"/country", tadmin, map[string]any{"country_code": "US"}); rec.Code != http.StatusOK {
		t.Fatalf("country with broken history %d %s", rec.Code, rec.Body.String())
	}
	var country string
	queryRowArgs(t, `SELECT country_code FROM coach_profiles WHERE profile_id = $1`, []any{coach}, &country)
	if country != "US" {
		t.Fatalf("country %s", country)
	}
	if got := adminActionsFor(t, cid); len(got) != before {
		t.Fatalf("history changed %+v", got)
	}
}

// 履歴は変更・削除できない。
func TestAdminActionsAreAppendOnly(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setup(t)
	_, tadmin := auditAdmin(t, h)
	coach, _ := onDutyCoach(t, h, tadmin)
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := pool.Exec(ctx, `UPDATE admin_actions SET action = 'x' WHERE target_id = $1`, coach.String()); err == nil {
		t.Fatal("admin action updated")
	}
	if _, err := pool.Exec(ctx, `DELETE FROM admin_actions WHERE target_id = $1`, coach.String()); err == nil {
		t.Fatal("admin action deleted")
	}
	var rls bool
	queryRowArgs(t, `SELECT relrowsecurity FROM pg_class WHERE oid = 'admin_actions'::regclass`, nil, &rls)
	if !rls {
		t.Fatal("admin_actions without RLS")
	}
}

func uuidIdent(id uuid.UUID) string {
	b := []byte(id.String())
	out := b[:0]
	for _, c := range b {
		if c != '-' {
			out = append(out, c)
		}
	}
	return string(out)
}
