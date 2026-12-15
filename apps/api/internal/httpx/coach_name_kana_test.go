package httpx_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// コーチ名のカタカナ読み（本体 #1888）。
// 読みは運営だけが管理用 API で設定し、コーチ本人は変更できない。公開 API に name_kana を出す。

func coachNameKana(t *testing.T, id uuid.UUID) string {
	t.Helper()
	var s string
	queryRowArgs(t, `SELECT name_kana FROM coach_profiles WHERE profile_id = $1`, []any{id}, &s)
	return s
}

func TestCoachNameKanaAdminOnly(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setup(t)
	tadmin := adminToken(t, h)
	onID, ton := onDutyCoach(t, h, tadmin)
	offID, _ := approvedReviewCoach(t, h, tadmin)

	// 初期値は空（読みなし）で、公開一覧・単体にキーが出る。
	list := publicCoachesByID(t, h)
	for _, id := range []uuid.UUID{onID, offID} {
		row, ok := list[id.String()]
		if !ok {
			t.Fatalf("coach %s not listed", id)
		}
		if row["name_kana"] != "" {
			t.Fatalf("list row %s: name_kana=%v", id, row["name_kana"])
		}
		if got := publicCoach(t, h, id)["name_kana"]; got != "" {
			t.Fatalf("detail %s: name_kana=%v", id, got)
		}
	}

	url := "/v1/admin/coaching/coaches/" + offID.String() + "/name-kana"

	// 不正な読み（漢字・英字・改行・51文字）は 400（フィールドエラーの形）で、値は変わらない。
	for _, bad := range []string{"ナイジェルGreen", "漢字", "ナイジェル\nグリーン", strings.Repeat("ア", 51)} {
		rec := doJSON(t, h, http.MethodPost, url, tadmin, map[string]any{"name_kana": bad})
		var body struct {
			Error struct {
				Code   string            `json:"code"`
				Fields map[string]string `json:"fields"`
			} `json:"error"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		if rec.Code != http.StatusBadRequest || body.Error.Code != "validation_error" || body.Error.Fields["name_kana"] == "" {
			t.Fatalf("bad %q: %d %s", bad, rec.Code, rec.Body.String())
		}
		if got := coachNameKana(t, offID); got != "" {
			t.Fatalf("changed by invalid %q: %s", bad, got)
		}
	}
	// 存在しないコーチは 404。
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/coaches/"+uuid.NewString()+"/name-kana", tadmin, map[string]any{"name_kana": "テスト"}); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown coach %d %s", rec.Code, rec.Body.String())
	}
	// 管理者でなければ設定できない（コーチ本人は 403、未ログインは 401）。
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/coaches/"+onID.String()+"/name-kana", ton, map[string]any{"name_kana": "テスト"}); rec.Code != http.StatusForbidden {
		t.Fatalf("coach self %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, url, "", map[string]any{"name_kana": "テスト"}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous %d %s", rec.Code, rec.Body.String())
	}
	if coachNameKana(t, onID) != "" || coachNameKana(t, offID) != "" {
		t.Fatal("changed by non-admin")
	}

	// 管理者は設定できる。前後の空白は取り除く。
	rec := doJSON(t, h, http.MethodPost, url, tadmin, map[string]any{"name_kana": " ナイジェル・グリーン "})
	if rec.Code != http.StatusOK {
		t.Fatalf("set %d %s", rec.Code, rec.Body.String())
	}
	var set struct {
		Application map[string]any `json:"application"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &set); err != nil || set.Application["name_kana"] != "ナイジェル・グリーン" {
		t.Fatalf("set body %s", rec.Body.String())
	}
	list = publicCoachesByID(t, h)
	if list[offID.String()]["name_kana"] != "ナイジェル・グリーン" || list[onID.String()]["name_kana"] != "" {
		t.Fatalf("list after set: off=%v on=%v", list[offID.String()]["name_kana"], list[onID.String()]["name_kana"])
	}
	if got := publicCoach(t, h, offID)["name_kana"]; got != "ナイジェル・グリーン" {
		t.Fatalf("detail after set %v", got)
	}

	// 管理画面の応募一覧の各行に name_kana が出る。
	rec = doJSON(t, h, http.MethodGet, "/v1/admin/coach-applications?status=approved&per_page=100", tadmin, nil)
	var apps struct {
		Applications []map[string]any `json:"applications"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &apps) != nil {
		t.Fatalf("applications %d %s", rec.Code, rec.Body.String())
	}
	adminKana := map[string]any{}
	for _, a := range apps.Applications {
		v, ok := a["name_kana"]
		if !ok {
			t.Fatalf("name_kana missing in application %v", a)
		}
		adminKana[a["profile_id"].(string)] = v
	}
	if adminKana[offID.String()] != "ナイジェル・グリーン" || adminKana[onID.String()] != "" {
		t.Fatalf("admin list kana %v", adminKana)
	}

	// 状態は問わない：承認前の応募者にも設定できる。
	pending := uuid.New()
	if rec := applyCoach(t, h, token(t, pending), coachApplicationBody()); rec.Code != http.StatusOK {
		t.Fatalf("apply %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/coaches/"+pending.String()+"/name-kana", tadmin, map[string]any{"name_kana": "テスト・タロウ"}); rec.Code != http.StatusOK {
		t.Fatalf("pending %d %s", rec.Code, rec.Body.String())
	}
	if got := coachNameKana(t, pending); got != "テスト・タロウ" {
		t.Fatalf("pending kana %s", got)
	}
	// 応募の再提出でも読みは保持される。
	if rec := applyCoach(t, h, token(t, pending), coachApplicationBody()); rec.Code != http.StatusOK {
		t.Fatalf("reapply %d %s", rec.Code, rec.Body.String())
	}
	if got := coachNameKana(t, pending); got != "テスト・タロウ" {
		t.Fatalf("kana after reapply %s", got)
	}

	// コーチ本人は GET /coach/me で読めるが、応募・プロフィール更新では変えられない。
	toff := token(t, offID)
	me := doJSON(t, h, http.MethodGet, "/v1/coach/me", toff, nil)
	var meOut struct {
		Application map[string]any `json:"application"`
	}
	if err := json.Unmarshal(me.Body.Bytes(), &meOut); err != nil || me.Code != http.StatusOK || meOut.Application["name_kana"] != "ナイジェル・グリーン" {
		t.Fatalf("coach me %d %s", me.Code, me.Body.String())
	}
	upd := profileUpdateBody()
	upd["name_kana"] = "カエタ・ヨミ"
	if rec := doJSON(t, h, http.MethodPut, "/v1/coach/me/profile", toff, upd); rec.Code != http.StatusBadRequest {
		t.Fatalf("profile update with name_kana %d %s", rec.Code, rec.Body.String())
	}
	app := coachApplicationBody()
	app["name_kana"] = "カエタ・ヨミ"
	if rec := applyCoach(t, h, token(t, uuid.New()), app); rec.Code != http.StatusBadRequest {
		t.Fatalf("application with name_kana %d %s", rec.Code, rec.Body.String())
	}
	// 通常のプロフィール更新でも読みは保持される。
	if rec := doJSON(t, h, http.MethodPut, "/v1/coach/me/profile", toff, profileUpdateBody()); rec.Code != http.StatusOK {
		t.Fatalf("profile update %d %s", rec.Code, rec.Body.String())
	}
	if got := coachNameKana(t, offID); got != "ナイジェル・グリーン" {
		t.Fatalf("kana after self edits %s", got)
	}

	// 空文字で解除できる。
	if rec := doJSON(t, h, http.MethodPost, url, tadmin, map[string]any{"name_kana": ""}); rec.Code != http.StatusOK {
		t.Fatalf("clear %d %s", rec.Code, rec.Body.String())
	}
	if got := coachNameKana(t, offID); got != "" {
		t.Fatalf("kana after clear %s", got)
	}
	if got := publicCoach(t, h, offID)["name_kana"]; got != "" {
		t.Fatalf("detail after clear %v", got)
	}
}

// migration 000267：列の既定値・CHECK 制約・既存の読みの初期投入（名前の完全一致）。
func TestCoachNameKanaMigration(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setup(t)
	tadmin := adminToken(t, h)
	id, _ := approvedReviewCoach(t, h, tadmin)

	if n := scalar(t, `SELECT count(*) FROM information_schema.columns WHERE table_name = 'coach_profiles' AND column_name = 'name_kana' AND is_nullable = 'NO' AND column_default LIKE '''''%'`); n != 1 {
		t.Fatalf("column definition mismatch: %d", n)
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	for _, bad := range []string{"漢字", "abc", strings.Repeat("ア", 51)} {
		if _, err := pool.Exec(ctx, `UPDATE coach_profiles SET name_kana = $2 WHERE profile_id = $1`, id, bad); err == nil {
			t.Fatalf("CHECK accepted %q", bad)
		}
	}
	// 初期投入は名前の完全一致でのみ入る。migration は setup の時点で適用済みのため、
	// ここでは投入対象の対応が制約を通る形であることと、名前を変えても読みが自動では付かないことを見る。
	if _, err := pool.Exec(ctx, `UPDATE coach_profiles SET name = 'Nigel Green' WHERE profile_id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if got := coachNameKana(t, id); got != "" {
		t.Fatalf("kana auto-filled by name change: %s", got)
	}
}
