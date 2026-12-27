package httpx_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/jackc/pgx/v5/pgxpool"
)

// 特集指定の DB 化（本体 #1193）。管理エンドポイント・公開エンドポイント・指定の保持・migration 000212 を確かめる。

func storedFeatured(t *testing.T, id uuid.UUID) (bool, *int32) {
	t.Helper()
	var isFeatured bool
	var order *int32
	queryRowArgs(t, `SELECT is_featured, featured_order FROM coach_profiles WHERE profile_id = $1`, []any{id}, &isFeatured, &order)
	return isFeatured, order
}

func featuredEndpointIDs(t *testing.T, h http.Handler, tok string) []string {
	t.Helper()
	rec := doJSON(t, h, http.MethodGet, "/v1/coaching/featured-coaches", tok, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("featured endpoint %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		CoachIDs []string `json:"coach_ids"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.CoachIDs == nil {
		t.Fatalf("coach_ids is null: %s", rec.Body.String())
	}
	return out.CoachIDs
}

func applicationFeatured(t *testing.T, rec *httptest.ResponseRecorder) (bool, *float64, bool) {
	t.Helper()
	var out struct {
		Application map[string]any `json:"application"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	isFeatured, _ := out.Application["is_featured"].(bool)
	rawOrder, hasOrder := out.Application["featured_order"]
	if !hasOrder {
		t.Fatalf("featured_order missing in %s", rec.Body.String())
	}
	if rawOrder == nil {
		return isFeatured, nil, true
	}
	n, _ := rawOrder.(float64)
	return isFeatured, &n, true
}

// §6-9：公開エンドポイントは認証なしで 200、特集0人なら空の配列、変更が即時に反映され、並びは featured_order 順（同順なら ID 順）。
func TestFeaturedPublicEndpoint(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripeConfig(t, func(c *config.Config) { c.CoachingCoachList = true })
	admin := adminToken(t, h)
	if ids := featuredEndpointIDs(t, h, ""); len(ids) != 0 {
		t.Fatalf("want empty, got %v", ids)
	}
	a, _ := onDutyCoach(t, h, admin)
	b, _ := onDutyCoach(t, h, admin)
	// 並び順は登録順と逆に入れる。返るのは featured_order 昇順。
	setFeaturedForTest(t, a, 2)
	setFeaturedForTest(t, b, 1)
	ids := featuredEndpointIDs(t, h, "")
	if len(ids) != 2 || ids[0] != b.String() || ids[1] != a.String() {
		t.Fatalf("order %v", ids)
	}
	// 管理エンドポイントでの変更が即時に反映される。
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/coaches/"+a.String()+"/featured", admin, map[string]any{"is_featured": false}); rec.Code != http.StatusOK {
		t.Fatalf("unset %d %s", rec.Code, rec.Body.String())
	}
	ids = featuredEndpointIDs(t, h, "")
	if len(ids) != 1 || ids[0] != b.String() {
		t.Fatalf("after unset %v", ids)
	}
}

// §6-7：管理エンドポイント。設定・解除・並び順の変更、本人・選手・未認証の拒否、存在しないコーチ、検証エラー。
func TestFeaturedAdminEndpoint(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setup(t)
	tadmin := adminToken(t, h)
	id, tc := approvedReviewCoach(t, h, tadmin)
	url := "/v1/admin/coaching/coaches/" + id.String() + "/featured"

	rec := doJSON(t, h, http.MethodPost, url, tadmin, map[string]any{"is_featured": true, "featured_order": 3})
	if rec.Code != http.StatusOK {
		t.Fatalf("set %d %s", rec.Code, rec.Body.String())
	}
	if isF, order, _ := applicationFeatured(t, rec); !isF || order == nil || *order != 3 {
		t.Fatalf("response featured %v %v", isF, order)
	}
	if isF, order := storedFeatured(t, id); !isF || order == nil || *order != 3 {
		t.Fatalf("stored %v %v", isF, order)
	}
	// 並び順の変更。
	if rec := doJSON(t, h, http.MethodPost, url, tadmin, map[string]any{"is_featured": true, "featured_order": 1}); rec.Code != http.StatusOK {
		t.Fatalf("reorder %d %s", rec.Code, rec.Body.String())
	}
	if _, order := storedFeatured(t, id); order == nil || *order != 1 {
		t.Fatalf("stored order %v", order)
	}
	// 解除。featured_order を付けても無視され、保存値は NULL。
	rec = doJSON(t, h, http.MethodPost, url, tadmin, map[string]any{"is_featured": false, "featured_order": 5})
	if rec.Code != http.StatusOK {
		t.Fatalf("unset %d %s", rec.Code, rec.Body.String())
	}
	if isF, order, _ := applicationFeatured(t, rec); isF || order != nil {
		t.Fatalf("response after unset %v %v", isF, order)
	}
	if isF, order := storedFeatured(t, id); isF || order != nil {
		t.Fatalf("stored after unset %v %v", isF, order)
	}
	// 検証エラー（true で order が0・負数・文字列・小数）は 400＋フィールドエラー。
	// order 欠落・null は空欄として末尾に入る（本体 #2101。test_coach_setup_test.go）。
	for _, body := range []map[string]any{
		{"is_featured": true, "featured_order": 0},
		{"is_featured": true, "featured_order": -2},
		{"is_featured": true, "featured_order": "1"},
		{"is_featured": true, "featured_order": 1.5},
		{"featured_order": 1},
		{"is_featured": "yes", "featured_order": 1},
	} {
		rec := doJSON(t, h, http.MethodPost, url, tadmin, body)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"fields"`) {
			t.Fatalf("validation %v -> %d %s", body, rec.Code, rec.Body.String())
		}
	}
	// 存在しないコーチは 404、本人は 403、未認証は 401。
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/coaches/"+uuid.NewString()+"/featured", tadmin, map[string]any{"is_featured": false}); rec.Code != http.StatusNotFound {
		t.Fatalf("missing coach %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, url, tc, map[string]any{"is_featured": false}); rec.Code != http.StatusForbidden {
		t.Fatalf("self %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, url, "", map[string]any{"is_featured": false}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anon %d %s", rec.Code, rec.Body.String())
	}
}

// §6-8：再応募・承認・プロフィール編集を経ても特集指定が保持される。
func TestFeaturedPreservedAcrossWrites(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setup(t)
	tadmin := adminToken(t, h)
	id := uuid.New()
	tok := token(t, id)
	if rec := applyCoach(t, h, tok, coachApplicationBody()); rec.Code != http.StatusOK {
		t.Fatalf("apply %d %s", rec.Code, rec.Body.String())
	}
	url := "/v1/admin/coaching/coaches/" + id.String() + "/featured"
	if rec := doJSON(t, h, http.MethodPost, url, tadmin, map[string]any{"is_featured": true, "featured_order": 2}); rec.Code != http.StatusOK {
		t.Fatalf("set %d %s", rec.Code, rec.Body.String())
	}
	// 審査待ちの再応募（SubmitCoachApplication の書き直し）で消えない。
	if rec := applyCoach(t, h, tok, coachApplicationBody()); rec.Code != http.StatusOK {
		t.Fatalf("reapply %d %s", rec.Code, rec.Body.String())
	}
	if isF, order := storedFeatured(t, id); !isF || order == nil || *order != 2 {
		t.Fatalf("after reapply %v %v", isF, order)
	}
	// 承認で消えない。
	withCoachPhoto(t, id)
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coach-applications/"+id.String()+"/approve", tadmin, nil); rec.Code != http.StatusOK {
		t.Fatalf("approve %d %s", rec.Code, rec.Body.String())
	}
	if isF, order := storedFeatured(t, id); !isF || order == nil || *order != 2 {
		t.Fatalf("after approve %v %v", isF, order)
	}
	// プロフィール編集（UpdateCoachProfile）で消えず、本人の読み戻しにキーが常に出る。
	rec := doJSON(t, h, http.MethodPut, "/v1/coach/me/profile", tok, profileUpdateBody())
	if rec.Code != http.StatusOK {
		t.Fatalf("update %d %s", rec.Code, rec.Body.String())
	}
	if isF, order, _ := applicationFeatured(t, rec); !isF || order == nil || *order != 2 {
		t.Fatalf("update response %v %v", isF, order)
	}
	if isF, order := storedFeatured(t, id); !isF || order == nil || *order != 2 {
		t.Fatalf("after update %v %v", isF, order)
	}
}

// §6-10：migration 000212 の列の既定と CHECK をテスト DB で確かめ、up／down が往復できること。
// backfill の対象 ID が migration に含まれることはファイル内容で確かめる（テスト DB に本番 ID の行は無い）。
func TestFeaturedMigration212(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setup(t)
	// 承認すると特集の末尾に自動で入る（本体 #1203）ので、列の既定は応募しただけのコーチで確かめる。
	id := uuid.New()
	if rec := applyCoach(t, h, token(t, id), coachApplicationBody()); rec.Code != http.StatusOK {
		t.Fatalf("apply %d %s", rec.Code, rec.Body.String())
	}
	if isF, order := storedFeatured(t, id); isF || order != nil {
		t.Fatalf("defaults %v %v", isF, order)
	}
	if n := scalar(t, `SELECT count(*) FROM information_schema.columns WHERE table_name = 'coach_profiles' AND column_name = 'is_featured' AND is_nullable = 'NO' AND column_default LIKE 'false%'`); n != 1 {
		t.Fatalf("is_featured column definition mismatch: %d", n)
	}
	if n := scalar(t, `SELECT count(*) FROM information_schema.columns WHERE table_name = 'coach_profiles' AND column_name = 'featured_order' AND is_nullable = 'YES'`); n != 1 {
		t.Fatalf("featured_order column definition mismatch: %d", n)
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	// CHECK：並び順は1以上、特集のときだけ並び順を持つ。
	for _, sql := range []string{
		`UPDATE coach_profiles SET featured_order = 0 WHERE profile_id = $1`,
		`UPDATE coach_profiles SET is_featured = true WHERE profile_id = $1`,
		`UPDATE coach_profiles SET featured_order = 1 WHERE profile_id = $1`,
	} {
		if _, err := pool.Exec(ctx, sql, id); err == nil {
			t.Fatalf("CHECK accepted: %s", sql)
		}
	}
	if isF, order := storedFeatured(t, id); isF || order != nil {
		t.Fatalf("after CHECK failures %v %v", isF, order)
	}
	// up／down の往復（トランザクション内で戻す）。
	up, err := os.ReadFile(filepath.Join("..", "..", "migrations", "000212_coach_featured.up.sql"))
	if err != nil {
		t.Fatal(err)
	}
	down, err := os.ReadFile(filepath.Join("..", "..", "migrations", "000212_coach_featured.down.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(up), "15c6e322-d24e-45ee-85c9-3c332627b25f") {
		t.Fatal("backfill target ID missing in migration 000212 up")
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, string(down)); err != nil {
		t.Fatalf("down: %v", err)
	}
	if _, err := tx.Exec(ctx, string(up)); err != nil {
		t.Fatalf("up after down: %v", err)
	}
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name = 'coach_profiles' AND column_name = 'is_featured')`).Scan(&exists); err != nil || !exists {
		t.Fatalf("column after round trip: exists=%v err=%v", exists, err)
	}
}

// 本体 #1289：公開エンドポイントは、公開条件（詳細と同じ ListPublicCoaches）を満たさない
// 特集コーチ（登録終了など）を返さない。特集モードのゲート（特集外を出さない）は従来どおり効く。
func TestFeaturedPublicEndpointFiltersNonPublic(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripeConfig(t, func(c *config.Config) { c.CoachingCoachList = true })
	admin := adminToken(t, h)
	live, _ := onDutyCoach(t, h, admin)
	ended, _ := onDutyCoach(t, h, admin)
	other, _ := onDutyCoach(t, h, admin)
	// 承認で特集の末尾に自動で入る（本体 #1203）ので、このテストの3人は明示的に揃える。
	unsetFeaturedForTest(t, other)
	setFeaturedForTest(t, live, 1)
	setFeaturedForTest(t, ended, 2)
	execSQLArgs(t, `UPDATE coach_profiles SET status = 'ended', on_duty = false WHERE profile_id = $1`, ended)
	ids := featuredEndpointIDs(t, h, "")
	contains := func(want uuid.UUID) bool {
		for _, id := range ids {
			if id == want.String() {
				return true
			}
		}
		return false
	}
	if !contains(live) || contains(ended) {
		t.Fatalf("want the public featured coach in and the ended one out, got %v", ids)
	}
	// ゲートは不変：特集外のコーチの詳細は 404 のまま。
	rec := doJSON(t, h, http.MethodGet, "/v1/coaches/"+other.String(), "", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("non-featured coach detail: want 404, got %d", rec.Code)
	}
	// 公開条件を満たす特集コーチの詳細は出る。
	rec = doJSON(t, h, http.MethodGet, "/v1/coaches/"+live.String(), "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("featured public coach detail: want 200, got %d %s", rec.Code, rec.Body.String())
	}
	// 公開条件を満たさなくなった特集コーチは、その時点で一覧から消える。
	execSQLArgs(t, `UPDATE coach_profiles SET status = 'ended', on_duty = false WHERE profile_id = $1`, live)
	ids = featuredEndpointIDs(t, h, "")
	if contains(live) || contains(ended) {
		t.Fatalf("want both ended coaches out, got %v", ids)
	}
}

// 点検 2026-12-22 M2：特集の一覧は、各コーチの詳細（GET /v1/coaches/{id}）と同じ内容を並び順で coaches に入れて返す。
// Web はこれで1往復で特集ページを描く。詳細が 404 になるコーチは coaches に入れない。
func TestFeaturedPublicEndpointIncludesCoachDetails(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripeConfig(t, func(c *config.Config) { c.CoachingCoachList = true })
	admin := adminToken(t, h)
	a, _ := onDutyCoach(t, h, admin)
	b, _ := onDutyCoach(t, h, admin)
	ended, _ := onDutyCoach(t, h, admin)
	setFeaturedForTest(t, a, 2)
	setFeaturedForTest(t, b, 1)
	setFeaturedForTest(t, ended, 3)
	execSQLArgs(t, `UPDATE coach_profiles SET status = 'ended', on_duty = false WHERE profile_id = $1`, ended)
	rec := doJSON(t, h, http.MethodGet, "/v1/coaching/featured-coaches", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("featured endpoint %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		CoachIDs []string          `json:"coach_ids"`
		Coaches  []json.RawMessage `json:"coaches"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Coaches) != 2 {
		t.Fatalf("want 2 coaches (ended excluded), got %d: %s", len(out.Coaches), rec.Body.String())
	}
	for i, want := range []uuid.UUID{b, a} {
		detail := doJSON(t, h, http.MethodGet, "/v1/coaches/"+want.String(), "", nil)
		if detail.Code != http.StatusOK {
			t.Fatalf("detail %d %s", detail.Code, detail.Body.String())
		}
		var got, exp map[string]any
		if err := json.Unmarshal(out.Coaches[i], &got); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(detail.Body.Bytes(), &exp); err != nil {
			t.Fatal(err)
		}
		gotJSON, _ := json.Marshal(got)
		expJSON, _ := json.Marshal(exp)
		if string(gotJSON) != string(expJSON) {
			t.Fatalf("coaches[%d] differs from detail:\n got %s\nwant %s", i, gotJSON, expJSON)
		}
	}
}

// 点検 2026-12-22 M3：添削を受け付ける種目（100m・200m・400m）を1つも担当していないコーチは、
// 申し込めないので特集・一覧・詳細に出さない。短距離を1つでも含めば出る。
func TestPublicCoachesExcludeCoachesWithoutReviewEvent(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripeConfig(t, func(c *config.Config) { c.CoachingCoachList = true })
	admin := adminToken(t, h)
	jumper, _ := onDutyCoach(t, h, admin)
	mixed, _ := onDutyCoach(t, h, admin)
	setFeaturedForTest(t, jumper, 1)
	setFeaturedForTest(t, mixed, 2)
	execSQLArgs(t, `UPDATE coach_profiles SET events = ARRAY['long-jump'] WHERE profile_id = $1`, jumper)
	execSQLArgs(t, `UPDATE coach_profiles SET events = ARRAY['long-jump','400m'] WHERE profile_id = $1`, mixed)
	ids := featuredEndpointIDs(t, h, "")
	has := func(want uuid.UUID) bool {
		for _, id := range ids {
			if id == want.String() {
				return true
			}
		}
		return false
	}
	if has(jumper) || !has(mixed) {
		t.Fatalf("want long-jump-only coach out and 400m coach in, got %v", ids)
	}
	if rec := doJSON(t, h, http.MethodGet, "/v1/coaches/"+jumper.String(), "", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("long-jump-only coach detail: want 404, got %d", rec.Code)
	}
	if rec := doJSON(t, h, http.MethodGet, "/v1/coaches/"+mixed.String(), "", nil); rec.Code != http.StatusOK {
		t.Fatalf("400m coach detail: want 200, got %d %s", rec.Code, rec.Body.String())
	}
	rec := doJSON(t, h, http.MethodGet, "/v1/coaches", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), jumper.String()) {
		t.Fatalf("long-jump-only coach is listed: %s", rec.Body.String())
	}
}

func TestFeaturedUSAppendsAfterSnapshot(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripeConfig(t, func(c *config.Config) { c.CoachingCoachList = true })
	admin := adminToken(t, h)
	a, _ := onDutyCoach(t, h, admin)
	b, _ := onDutyCoach(t, h, admin)
	setFeaturedForTest(t, a, 1)
	setFeaturedForTest(t, b, 2)
	us := func() []string {
		rec := doJSON(t, h, http.MethodGet, "/v1/coaching/featured-coaches?country=US", "", nil)
		var out struct {
			IDs []string `json:"coach_ids"`
		}
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &out) != nil {
			t.Fatalf("US %d", rec.Code)
		}
		return out.IDs
	}
	if ids := us(); len(ids) != 2 || ids[0] == ids[1] {
		t.Fatalf("no snapshot %v", ids)
	}
	execSQLArgs(t, `INSERT INTO coach_listing_snapshots(snapshot_date,country,coach_id,position,sellable,capacity_full,active_singles)
 VALUES ((now() AT TIME ZONE 'Asia/Tokyo')::date,'US',$1,1,true,false,0),
 ((now() AT TIME ZONE 'Asia/Tokyo')::date,'US',$2,2,true,false,0)`, b, a)
	c, _ := onDutyCoach(t, h, admin)
	setFeaturedForTest(t, c, 3)
	if ids := us(); len(ids) != 3 || ids[0] != b.String() || ids[1] != a.String() || ids[2] != c.String() {
		t.Fatalf("US %v", ids)
	}
	if ids := featuredEndpointIDs(t, h, ""); len(ids) != 3 || ids[0] != a.String() || ids[1] != b.String() || ids[2] != c.String() {
		t.Fatalf("JP %v", ids)
	}
}

func TestActiveSinglesIncludesNeedsInfo(t *testing.T) {
	setup(t)
	coach, pending := uuid.New(), uuid.New()
	execSQLArgs(t, "INSERT INTO profiles(id) VALUES ($1)", coach)
	seedStatsCoach(t, coach, false)
	execSQLArgs(t, "UPDATE coach_profiles SET is_featured=true, featured_order=1 WHERE profile_id=$1", coach)
	seedStatsReview(t, pending, &coach, nil, false)
	execSQLArgs(t, `UPDATE review_requests SET status='needs_info', info_requested_at=now(),
        info_request='補足してください', info_from_status='in_review', resubmit_by=now()+interval '1 day'
        WHERE id=$1`, pending)
	seedStatsReview(t, uuid.New(), &coach, nil, true)
	q := db.New(openPool(t))
	public, err := q.ListPublicCoaches(t.Context(), &coach)
	if err != nil || len(public) != 1 || public[0].ActiveSingles != 1 {
		t.Fatalf("public: %+v %v", public, err)
	}
	candidates, err := q.ListCoachListingCandidates(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range candidates {
		if c.ProfileID == coach {
			if c.ActiveSingles != 1 {
				t.Errorf("active singles = %d", c.ActiveSingles)
			}
			return
		}
	}
	t.Fatal("featured coach missing")
}
