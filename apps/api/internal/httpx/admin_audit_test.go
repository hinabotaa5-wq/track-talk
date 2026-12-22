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
	if rec := doJSON(t, h, http.MethodPatch, "/v1/me", tu, map[string]any{"events": []string{"100m"}, "birth_year": 1995}); rec.Code != http.StatusOK {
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

// adminRequestRowsFor は、ある運営者の source=request の行のうち、指定の操作のものを数える。
func adminRequestRowsFor(t *testing.T, actor uuid.UUID, action string) int {
	t.Helper()
	var n int
	queryRowArgs(t, `SELECT count(*)::int FROM admin_actions WHERE actor_id = $1 AND action = $2 AND source = 'request'`, []any{actor, action}, &n)
	return n
}

// URL に ID を持たない作成系は、作ったものを対象に source=handler で1行だけ残す（本体 #1420 OBS-1）。
func TestAdminActionsCreateRecordsCreatedTarget(t *testing.T) {
	var deleted []string
	fakeInviteCloud(t, &deleted)
	h := setup(t)
	adminID, tadmin := auditAdmin(t, h)

	// 招待コード発行：対象は作ったコード。名前などの文面は残さない。削除は従来どおり URL の対象で残る。
	code := createInvite(t, h, tadmin, inviteBody(signInvitePhoto(t, h, tadmin)))
	// 履歴の対象とコードは伏せ字（穴調査 2-6）。
	masked := maskInviteCode(code)
	got := adminActionsFor(t, masked)
	if len(got) != 1 {
		t.Fatalf("invite history %+v", got)
	}
	wantAdminAction(t, "invite", got[0], adminID, "coach_invite.create", "coach_invite", masked, "handler")
	if got[0].Before != nil || got[0].After["code"] != masked || masked == code || got[0].After["country_code"] != "US" {
		t.Fatalf("invite state %v %v", got[0].Before, got[0].After)
	}
	if _, ok := got[0].After["name"]; ok {
		t.Fatalf("invite name copied to history %v", got[0].After)
	}
	if n := adminRequestRowsFor(t, adminID, "POST /v1/admin/coaching/invite-codes"); n != 0 {
		t.Fatalf("invite recorded twice (request rows %d)", n)
	}
	if rec := doJSON(t, h, http.MethodDelete, "/v1/admin/coaching/invite-codes/"+code, tadmin, nil); rec.Code != http.StatusOK && rec.Code != http.StatusNoContent {
		t.Fatalf("delete invite %d %s", rec.Code, rec.Body.String())
	}
	// 削除は URL の対象（消したコード）で残る。消したコードはもう使えないので伏せ字にしない。
	got = adminActionsFor(t, code)
	if len(got) != 1 {
		t.Fatalf("invite history after delete %+v", got)
	}
	wantAdminAction(t, "invite delete", got[0], adminID, "DELETE /v1/admin/coaching/invite-codes/{code}", "invite-codes", code, "request")

	// デモコード発行（demo_code.create）は本体 #1546 で撤去した。作成系の handler 記録が1回だけになることは、
	// 上のコーチ招待コード（coach_invite.create）で確かめている。

	// 商品作成：対象は作った商品の ID。
	rec := doJSON(t, h, http.MethodPost, "/v1/admin/products", tadmin, map[string]string{"kind": "shoe", "brand": "AuditBrand", "name": uuid.NewString()})
	if rec.Code != http.StatusCreated {
		t.Fatalf("product %d %s", rec.Code, rec.Body.String())
	}
	var product struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &product)
	got = adminActionsFor(t, product.ID)
	if len(got) != 1 {
		t.Fatalf("product history %+v", got)
	}
	wantAdminAction(t, "product", got[0], adminID, "product.create", "product", product.ID, "handler")
	if got[0].After["brand"] != "AuditBrand" {
		t.Fatalf("product state %v", got[0].After)
	}
	if n := adminRequestRowsFor(t, adminID, "POST /v1/admin/products"); n != 0 {
		t.Fatalf("product recorded twice (request rows %d)", n)
	}

	// お知らせ送信：対象は本文の id。題名・本文は残さない。
	annID := uuid.NewString()
	msg := map[string]any{"title": "監査テスト " + annID[:8], "body": "履歴の確認です", "url": "/coaches"}
	testAnnouncementFirst(t, h, tadmin, msg)
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/announcements", tadmin, withAnnouncement(msg, annID, "送信")); rec.Code != http.StatusOK {
		t.Fatalf("announcement %d %s", rec.Code, rec.Body.String())
	}
	got = adminActionsFor(t, annID)
	if len(got) != 1 {
		t.Fatalf("announcement history %+v", got)
	}
	wantAdminAction(t, "announcement", got[0], adminID, "announcement.send", "announcement", annID, "handler")
	if _, ok := got[0].After["in_app_count"]; !ok || got[0].After["push"] != false || len(got[0].After) != 2 {
		t.Fatalf("announcement state %v", got[0].After)
	}
	if n := adminRequestRowsFor(t, adminID, "POST /v1/admin/announcements"); n != 0 {
		t.Fatalf("announcement recorded twice (request rows %d)", n)
	}
}

// 保全ホールドは対象を本文で受けるので、対象・前後の状態つきで source=handler に残す（本体 #1420）。
func TestAdminActionsRetentionHoldRecordsTarget(t *testing.T) {
	h := setup(t)
	adminID, tadmin := auditAdmin(t, h)
	requesterID, coachID := uuid.New(), uuid.New()
	if rec := doJSON(t, h, http.MethodGet, "/v1/me", token(t, requesterID), nil); rec.Code != http.StatusOK {
		t.Fatalf("me %d", rec.Code)
	}
	execSQLArgs(t, `INSERT INTO profiles(id) VALUES ($1)`, coachID)
	rv := seedReview(t, requesterID, coachID, "returned", "1 day", "", "1 day")

	for _, hold := range []bool{true, false} {
		if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/retention-hold", tadmin, map[string]any{"target": "review", "id": rv.id, "hold": hold}); rec.Code != http.StatusOK {
			t.Fatalf("hold %v %d %s", hold, rec.Code, rec.Body.String())
		}
	}
	got := adminActionsFor(t, rv.id)
	if len(got) != 2 {
		t.Fatalf("hold history %+v", got)
	}
	wantAdminAction(t, "hold", got[0], adminID, "review_request.retention_hold", "review_request", rv.id, "handler")
	wantAdminAction(t, "release", got[1], adminID, "review_request.retention_release", "review_request", rv.id, "handler")
	if got[0].Before["retention_hold_at"] != nil || got[0].After["retention_hold_at"] == nil ||
		got[1].Before["retention_hold_at"] == nil || got[1].After["retention_hold_at"] != nil {
		t.Fatalf("hold states %+v", got)
	}
	if n := adminRequestRowsFor(t, adminID, "POST /v1/admin/coaching/retention-hold"); n != 0 {
		t.Fatalf("hold recorded twice (request rows %d)", n)
	}
	// 無い対象は 404 で、何も残さない。
	missing := uuid.NewString()
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/retention-hold", tadmin, map[string]any{"target": "contract", "id": missing, "hold": true}); rec.Code != http.StatusNotFound {
		t.Fatalf("missing contract %d %s", rec.Code, rec.Body.String())
	}
	if got := adminActionsFor(t, missing); len(got) != 0 {
		t.Fatalf("missing history %+v", got)
	}
}

// 作成系で履歴が書けないときは、作成ごと取り消す（招待コードは作られず、お知らせはベルにも入らない）。
func TestAdminActionsCreateWriteFailureRollsBack(t *testing.T) {
	var deleted []string
	fakeInviteCloud(t, &deleted)
	h := setup(t)
	adminID, tadmin := auditAdmin(t, h)
	fn := "admin_actions_fail_" + uuidIdent(adminID)
	execSQL(t, `CREATE FUNCTION `+fn+`() RETURNS trigger AS $$ BEGIN RAISE EXCEPTION 'injected'; END; $$ LANGUAGE plpgsql`)
	execSQL(t, `CREATE TRIGGER `+fn+` BEFORE INSERT ON admin_actions FOR EACH ROW WHEN (NEW.actor_id = '`+adminID.String()+`') EXECUTE FUNCTION `+fn+`()`)
	t.Cleanup(func() {
		execSQL(t, `DROP TRIGGER IF EXISTS `+fn+` ON admin_actions`)
		execSQL(t, `DROP FUNCTION IF EXISTS `+fn+`()`)
	})

	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/invite-codes", tadmin, inviteBody(signInvitePhoto(t, h, tadmin))); rec.Code < 500 {
		t.Fatalf("invite with broken history %d %s", rec.Code, rec.Body.String())
	}
	var n int
	queryRowArgs(t, `SELECT count(*)::int FROM coach_invite_codes WHERE created_by = $1`, []any{adminID}, &n)
	if n != 0 {
		t.Fatalf("invite created without history: %d", n)
	}

	annID := uuid.New()
	msg := map[string]any{"title": "監査失敗 " + annID.String()[:8], "body": "届かないはず", "url": "/coaches"}
	testAnnouncementFirst(t, h, tadmin, msg)
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/announcements", tadmin, withAnnouncement(msg, annID.String(), "送信")); rec.Code < 500 {
		t.Fatalf("announcement with broken history %d %s", rec.Code, rec.Body.String())
	}
	queryRowArgs(t, `SELECT count(*)::int FROM announcements WHERE id = $1`, []any{annID}, &n)
	if n != 0 {
		t.Fatalf("announcement created without history: %d", n)
	}
	queryRowArgs(t, `SELECT count(*)::int FROM notifications WHERE announcement_id = $1`, []any{annID}, &n)
	if n != 0 {
		t.Fatalf("announcement bell without history: %d", n)
	}
}

// 運営の読み取りは、1件の詳細と書き出しだけを source=request で残す（書き出しは、ハンドラが記録を
// 忘れたときの受け皿）。一覧・集計の表示と、見つからなかった詳細（404）は残さない。
// ハンドラが自分で記録する書き出しは二重にしない。
func TestAdminActionsRecordDetailAndExportReads(t *testing.T) {
	h := setup(t)
	adminID, tadmin := auditAdmin(t, h)
	user := uuid.New()
	tuser := token(t, user)
	if rec := doJSON(t, h, http.MethodGet, "/v1/me", tuser, nil); rec.Code != http.StatusOK {
		t.Fatalf("user me %d", rec.Code)
	}
	orderID := "audit-read-order-" + uuid.NewString()
	execSQLArgs(t, `
		INSERT INTO order_records
			(order_id, user_id, coach_id, product, contracted_at, declared_country,
			 declared_state, currency, price_minor, charged_minor, payment_id,
			 checkout_id, status, retain_until)
		VALUES ($1, $2, $3, 'standard', now(), 'US', 'CA', 'USD', 5000, 5000,
		        'pi_audit_read', 'cs_audit_read', 'contracted', '2033-01-01')`,
		orderID, user, uuid.New())

	countBy := func(action string) int {
		t.Helper()
		var n int
		queryRowArgs(t, `SELECT count(*)::int FROM admin_actions WHERE actor_id = $1 AND action = $2`, []any{adminID, action}, &n)
		return n
	}

	// 詳細を開くと、対象の注文つきで残る。
	if rec := doJSON(t, h, http.MethodGet, "/v1/admin/ops/orders/"+orderID, tadmin, nil); rec.Code != http.StatusOK {
		t.Fatalf("detail %d %s", rec.Code, rec.Body.String())
	}
	got := adminActionsFor(t, orderID)
	if len(got) != 1 {
		t.Fatalf("detail history %+v", got)
	}
	wantAdminAction(t, "detail", got[0], adminID, "GET /v1/admin/ops/orders/{id}", "orders", orderID, "request")

	// 見つからない詳細は残らない。
	missing := "audit-read-missing-" + uuid.NewString()
	if rec := doJSON(t, h, http.MethodGet, "/v1/admin/ops/orders/"+missing, tadmin, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("missing detail %d", rec.Code)
	}
	if got := adminActionsFor(t, missing); len(got) != 0 {
		t.Fatalf("missing detail recorded %+v", got)
	}

	// 一覧・検索・監視の表示は残らない。
	for _, path := range []string{"/v1/admin/ops/orders?q=" + orderID, "/v1/admin/ops/monitoring"} {
		if rec := doJSON(t, h, http.MethodGet, path, tadmin, nil); rec.Code != http.StatusOK {
			t.Fatalf("list %s %d", path, rec.Code)
		}
	}
	if n := countBy("GET /v1/admin/ops/orders") + countBy("GET /v1/admin/ops/monitoring"); n != 0 {
		t.Fatalf("list reads recorded %d", n)
	}

	// いまの書き出しはどれもハンドラが自分で記録する。後追いの記録を重ねず、handler の1件だけになる。
	if rec := doJSON(t, h, http.MethodGet, "/v1/admin/ttm-rates/export", tadmin, nil); rec.Code != http.StatusOK {
		t.Fatalf("ttm export %d %s", rec.Code, rec.Body.String())
	}
	if n := countBy("ttm.export") + countBy("GET /v1/admin/ttm-rates/export"); n != 1 {
		t.Fatalf("ttm export recorded %d", n)
	}
	if rec := doJSON(t, h, http.MethodGet, "/v1/admin/ops/orders/export", tadmin, nil); rec.Code != http.StatusOK {
		t.Fatalf("orders export %d", rec.Code)
	}
	if n := countBy("ops.orders_export") + countBy("GET /v1/admin/ops/orders/export"); n != 1 {
		t.Fatalf("orders export recorded %d", n)
	}

	// 一般利用者の読み取りは残らない。
	var n int
	queryRowArgs(t, `SELECT count(*)::int FROM admin_actions WHERE actor_id = $1`, []any{user}, &n)
	if n != 0 {
		t.Fatalf("user read recorded %d", n)
	}
}
