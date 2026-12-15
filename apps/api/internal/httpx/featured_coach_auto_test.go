package httpx_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
)

// 承認で特集の末尾に自動で入る（本体 #1203）。approved への遷移（管理者の承認・招待コードの受理・停止からの復帰）の
// ときだけ、特集でないコーチを末尾（その時点の特集の最大の順番＋1）に入れる。既に特集なら順番を変えない。

// pendingCoachWithPhoto は、顔写真のある審査待ちのコーチを作る（承認できる状態）。
func pendingCoachWithPhoto(t *testing.T, h http.Handler) (uuid.UUID, string) {
	t.Helper()
	id := uuid.New()
	tok := token(t, id)
	if rec := applyCoach(t, h, tok, coachApplicationBody()); rec.Code != http.StatusOK {
		t.Fatalf("apply %d %s", rec.Code, rec.Body.String())
	}
	withCoachPhoto(t, id)
	return id, tok
}

func approveCoachApplication(t *testing.T, h http.Handler, admin string, id uuid.UUID) *httptest.ResponseRecorder {
	t.Helper()
	return doJSON(t, h, http.MethodPost, "/v1/admin/coach-applications/"+id.String()+"/approve", admin, nil)
}

// wantFeatured は、応答（任意）と DB の特集指定が want（0 なら特集でない）と一致することを確かめる。
func wantFeatured(t *testing.T, label string, id uuid.UUID, rec *httptest.ResponseRecorder, want int) {
	t.Helper()
	if rec != nil {
		isF, order, _ := applicationFeatured(t, rec)
		if want == 0 && (isF || order != nil) || want > 0 && (!isF || order == nil || *order != float64(want)) {
			t.Fatalf("%s: response featured %v %v, want %d (%s)", label, isF, order, want, rec.Body.String())
		}
	}
	isF, order := storedFeatured(t, id)
	if want == 0 && (isF || order != nil) || want > 0 && (!isF || order == nil || int(*order) != want) {
		t.Fatalf("%s: stored featured %v %v, want %d", label, isF, order, want)
	}
}

// §5-1：特集が order=1・2 の2人いる状態で承認すると、3番目に入り、公開エンドポイントの末尾に来る。
func TestAutoFeatureOnApprovalAppendsLast(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setup(t)
	admin := adminToken(t, h)
	a, _ := approvedReviewCoach(t, h, admin)
	b, _ := approvedReviewCoach(t, h, admin)
	setFeaturedForTest(t, a, 1)
	setFeaturedForTest(t, b, 2)
	id, _ := pendingCoachWithPhoto(t, h)
	wantFeatured(t, "pending", id, nil, 0)
	rec := approveCoachApplication(t, h, admin, id)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"approved"`) {
		t.Fatalf("approve %d %s", rec.Code, rec.Body.String())
	}
	wantFeatured(t, "approved", id, rec, 3)
	// 公開表示には有効価格が要る（本体 #1895）。
	execSQLArgs(t, `INSERT INTO coach_prices(coach_id,plan,price_yen) VALUES($1,'standard',1000)`, id)
	ids := featuredEndpointIDs(t, h, "")
	if len(ids) != 3 || ids[0] != a.String() || ids[1] != b.String() || ids[2] != id.String() {
		t.Fatalf("featured endpoint %v", ids)
	}
}

// §5-2＋補足1：特集0人なら order=1 で入り、特集モードが ON になって他の承認済み・未特集のコーチは公開一覧から外れる。
func TestAutoFeatureOnApprovalFirstTurnsModeOn(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripeConfig(t, func(c *config.Config) { c.CoachingCoachList = true })
	admin := adminToken(t, h)
	other, _ := onDutyCoach(t, h, admin)
	unsetFeaturedForTest(t, other)
	if ids := featuredEndpointIDs(t, h, ""); len(ids) != 0 {
		t.Fatalf("want no featured, got %v", ids)
	}
	if r := doJSON(t, h, http.MethodGet, "/v1/coaches", "", nil); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), other.String()) {
		t.Fatalf("mode off coaches %d %s", r.Code, r.Body.String())
	}
	id, _ := pendingCoachWithPhoto(t, h)
	rec := approveCoachApplication(t, h, admin, id)
	if rec.Code != http.StatusOK {
		t.Fatalf("approve %d %s", rec.Code, rec.Body.String())
	}
	wantFeatured(t, "first", id, rec, 1)
	// 特集モードは ON になるが、公開エンドポイントに出るのは公開条件を満たすコーチだけ
	// （§5-12・本体 #1289）。このコーチは価格がまだ無く、今は空のはず。
	if ids := featuredEndpointIDs(t, h, ""); len(ids) != 0 {
		t.Fatalf("featured endpoint before price %v", ids)
	}
	// 価格が有効化されれば、受け取り口座が未登録でも表示される（本体 #1895）。
	execSQLArgs(t, `INSERT INTO coach_prices(coach_id,plan,price_yen) VALUES($1,'standard',1000)`, id)
	if ids := featuredEndpointIDs(t, h, ""); len(ids) != 1 || ids[0] != id.String() {
		t.Fatalf("featured endpoint %v", ids)
	}
	if r := doJSON(t, h, http.MethodGet, "/v1/coaches", "", nil); r.Code != http.StatusOK || strings.Contains(r.Body.String(), other.String()) {
		t.Fatalf("mode on coaches %d %s", r.Code, r.Body.String())
	}
}

// §5-4・§5-5：却下では入らない。承認が失敗（写真なしの 409、審査済みへの再承認の 409）したら何も変わらない。
func TestAutoFeatureNotOnRejectOrFailedApproval(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setup(t)
	admin := adminToken(t, h)
	rejected, _ := pendingCoachWithPhoto(t, h)
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coach-applications/"+rejected.String()+"/reject", admin, nil); rec.Code != http.StatusOK {
		t.Fatalf("reject %d %s", rec.Code, rec.Body.String())
	} else {
		wantFeatured(t, "rejected", rejected, rec, 0)
	}

	noPhoto := uuid.New()
	if rec := applyCoach(t, h, token(t, noPhoto), coachApplicationBody()); rec.Code != http.StatusOK {
		t.Fatalf("apply %d %s", rec.Code, rec.Body.String())
	}
	if rec := approveCoachApplication(t, h, admin, noPhoto); rec.Code != http.StatusConflict {
		t.Fatalf("approve without photo %d %s", rec.Code, rec.Body.String())
	}
	wantFeatured(t, "no photo", noPhoto, nil, 0)
	var status string
	queryRowArgs(t, `SELECT status FROM coach_profiles WHERE profile_id=$1`, []any{noPhoto}, &status)
	if status != "pending" {
		t.Fatalf("status after failed approval %s", status)
	}

	approved, _ := pendingCoachWithPhoto(t, h)
	if rec := approveCoachApplication(t, h, admin, approved); rec.Code != http.StatusOK {
		t.Fatalf("approve %d %s", rec.Code, rec.Body.String())
	}
	wantFeatured(t, "approved", approved, nil, 1)
	if rec := approveCoachApplication(t, h, admin, approved); rec.Code != http.StatusConflict {
		t.Fatalf("re-approve %d %s", rec.Code, rec.Body.String())
	}
	wantFeatured(t, "re-approve", approved, nil, 1)
	if rec := approveCoachApplication(t, h, admin, rejected); rec.Code != http.StatusConflict {
		t.Fatalf("approve rejected %d %s", rec.Code, rec.Body.String())
	}
	wantFeatured(t, "approve rejected", rejected, nil, 0)
}

// §5-6：招待コードの受理で新規作成されたコーチは、受理の応答の時点で特集の末尾に入っている。
func TestAutoFeatureOnInviteNewProfile(t *testing.T) {
	var deleted []string
	fakeInviteCloud(t, &deleted)
	h := setup(t)
	admin := adminToken(t, h)
	a, _ := approvedReviewCoach(t, h, admin)
	setFeaturedForTest(t, a, 4)
	code := createInvite(t, h, admin, inviteBody(signInvitePhoto(t, h, admin)))
	user := uuid.New()
	rec := useInvite(t, h, token(t, user), code)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"approved"`) {
		t.Fatalf("use %d %s", rec.Code, rec.Body.String())
	}
	wantFeatured(t, "invite", user, rec, 5)
	// 公開表示には有効価格が要る（本体 #1895）。
	execSQLArgs(t, `INSERT INTO coach_prices(coach_id,plan,price_yen) VALUES($1,'standard',1000)`, user)
	if ids := featuredEndpointIDs(t, h, ""); len(ids) != 2 || ids[0] != a.String() || ids[1] != user.String() {
		t.Fatalf("featured endpoint %v", ids)
	}
}

// §5-7：(a) rejected で特集でないコーチはコード受理で末尾に入る。(b) pending で事前に特集（order=2）なら order=2 のまま。
func TestAutoFeatureOnInviteOverwrite(t *testing.T) {
	var deleted []string
	fakeInviteCloud(t, &deleted)
	h := setup(t)
	admin := adminToken(t, h)
	a, _ := approvedReviewCoach(t, h, admin)
	wantFeatured(t, "first approved", a, nil, 1)

	rejected := uuid.New()
	tr := token(t, rejected)
	if rec := applyCoach(t, h, tr, coachApplicationBody()); rec.Code != http.StatusOK {
		t.Fatalf("apply %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coach-applications/"+rejected.String()+"/reject", admin, nil); rec.Code != http.StatusOK {
		t.Fatalf("reject %d %s", rec.Code, rec.Body.String())
	}
	rec := useInvite(t, h, tr, createInvite(t, h, admin, inviteBody(signInvitePhoto(t, h, admin))))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"approved"`) {
		t.Fatalf("rejected use %d %s", rec.Code, rec.Body.String())
	}
	wantFeatured(t, "rejected -> invite", rejected, rec, 2)

	pending := uuid.New()
	tp := token(t, pending)
	if rec := applyCoach(t, h, tp, coachApplicationBody()); rec.Code != http.StatusOK {
		t.Fatalf("apply %d %s", rec.Code, rec.Body.String())
	}
	setFeaturedForTest(t, pending, 2)
	rec = useInvite(t, h, tp, createInvite(t, h, admin, inviteBody(signInvitePhoto(t, h, admin))))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"approved"`) {
		t.Fatalf("pending use %d %s", rec.Code, rec.Body.String())
	}
	wantFeatured(t, "pending featured -> invite", pending, rec, 2)
}

// §5-8：既に approved で特集でないコーチがコードを使っても、特集指定は変わらず、コードも消費されない。
func TestAutoFeatureNotOnInviteEarlyReturn(t *testing.T) {
	var deleted []string
	fakeInviteCloud(t, &deleted)
	h := setup(t)
	admin := adminToken(t, h)
	coach := uuid.New()
	tc := token(t, coach)
	approveApplicant(t, h, admin, coach, tc)
	unsetFeaturedForTest(t, coach)
	code := createInvite(t, h, admin, inviteBody(signInvitePhoto(t, h, admin)))
	rec := useInvite(t, h, tc, code)
	if rec.Code != http.StatusOK {
		t.Fatalf("use by approved %d %s", rec.Code, rec.Body.String())
	}
	wantFeatured(t, "approved early return", coach, rec, 0)
	if inviteUsedAt(t, code) {
		t.Fatal("code consumed by approved coach")
	}
}

// §5-9＋補足3：(a) 特集コーチ（order=2）は停止しても指定が残り、復帰しても order=2 のまま。
// (b) 特集でない（手動で外した）承認済みコーチは、停止→復帰の時点で末尾に入る。
func TestAutoFeatureOnResume(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setup(t)
	admin := adminToken(t, h)
	first, _ := approvedReviewCoach(t, h, admin)
	featured, _ := approvedReviewCoach(t, h, admin)
	plain, _ := approvedReviewCoach(t, h, admin)
	wantFeatured(t, "featured", featured, nil, 2)
	unsetFeaturedForTest(t, plain)
	_ = first

	suspend := func(id uuid.UUID) {
		t.Helper()
		if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/coaches/"+id.String()+"/suspend", admin, nil); rec.Code != http.StatusOK {
			t.Fatalf("suspend %d %s", rec.Code, rec.Body.String())
		}
	}
	resume := func(id uuid.UUID) *httptest.ResponseRecorder {
		t.Helper()
		rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/coaches/"+id.String()+"/resume", admin, nil)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"approved"`) {
			t.Fatalf("resume %d %s", rec.Code, rec.Body.String())
		}
		return rec
	}

	suspend(featured)
	wantFeatured(t, "suspended featured", featured, nil, 2)
	wantFeatured(t, "resumed featured", featured, resume(featured), 2)

	suspend(plain)
	wantFeatured(t, "suspended plain", plain, nil, 0)
	wantFeatured(t, "resumed plain", plain, resume(plain), 3)

	// 止めていないコーチを戻すのは従来どおり 409 で、何も変えない。
	unsetFeaturedForTest(t, plain)
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/coaches/"+plain.String()+"/resume", admin, nil); rec.Code != http.StatusConflict {
		t.Fatalf("resume approved %d %s", rec.Code, rec.Body.String())
	}
	wantFeatured(t, "resume approved", plain, nil, 0)
}

// §5-10：承認で自動で入ったコーチを管理エンドポイントで外したら、プロフィール編集では戻らない。
func TestAutoFeatureManualUnsetSticks(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setup(t)
	admin := adminToken(t, h)
	id, tok := pendingCoachWithPhoto(t, h)
	if rec := approveCoachApplication(t, h, admin, id); rec.Code != http.StatusOK {
		t.Fatalf("approve %d %s", rec.Code, rec.Body.String())
	}
	wantFeatured(t, "approved", id, nil, 1)
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/coaches/"+id.String()+"/featured", admin, map[string]any{"is_featured": false}); rec.Code != http.StatusOK {
		t.Fatalf("unset %d %s", rec.Code, rec.Body.String())
	}
	rec := doJSON(t, h, http.MethodPut, "/v1/coach/me/profile", tok, profileUpdateBody())
	if rec.Code != http.StatusOK {
		t.Fatalf("update %d %s", rec.Code, rec.Body.String())
	}
	wantFeatured(t, "after edit", id, rec, 0)
	if ids := featuredEndpointIDs(t, h, ""); len(ids) != 0 {
		t.Fatalf("featured endpoint %v", ids)
	}
}

// §5-11：特集が order=1 だけの状態で2人を続けて承認すると、承認した順に 2・3 になる。
// あわせて、同時に承認しても順番が重ならないこと（§2 規則6）を確かめる。
func TestAutoFeatureSequentialAndConcurrentApprovals(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setup(t)
	admin := adminToken(t, h)
	base, _ := approvedReviewCoach(t, h, admin)
	wantFeatured(t, "base", base, nil, 1)
	x, _ := pendingCoachWithPhoto(t, h)
	y, _ := pendingCoachWithPhoto(t, h)
	for i, id := range []uuid.UUID{x, y} {
		rec := approveCoachApplication(t, h, admin, id)
		if rec.Code != http.StatusOK {
			t.Fatalf("approve %d %s", rec.Code, rec.Body.String())
		}
		wantFeatured(t, "sequential", id, rec, i+2)
	}

	const n = 6
	ids := make([]uuid.UUID, n)
	for i := range ids {
		ids[i], _ = pendingCoachWithPhoto(t, h)
	}
	codes := make([]int, n)
	var wg sync.WaitGroup
	for i := range ids {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			codes[i] = doJSON(t, h, http.MethodPost, "/v1/admin/coach-applications/"+ids[i].String()+"/approve", admin, nil).Code
		}(i)
	}
	wg.Wait()
	for i, c := range codes {
		if c != http.StatusOK {
			t.Fatalf("concurrent approve %d: %d", i, c)
		}
	}
	if dup := scalar(t, `SELECT count(*) FROM (SELECT featured_order FROM coach_profiles WHERE is_featured GROUP BY featured_order HAVING count(*) > 1) d`); dup != 0 {
		t.Fatalf("duplicate featured_order: %d", dup)
	}
	if max := scalar(t, `SELECT max(featured_order) FROM coach_profiles WHERE is_featured`); max != 3+n {
		t.Fatalf("max featured_order %d, want %d", max, 3+n)
	}
}

// §5-12：承認で特集に入っても、公開条件（有効価格）を満たさないコーチは公開されない。
// 価格が有効化されれば、受け取り口座が未登録でも表示される（本体 #1895）。
func TestAutoFeatureDoesNotBypassPublicConditions(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripeConfig(t, func(c *config.Config) { c.CoachingCoachList = true })
	admin := adminToken(t, h)
	id, _ := pendingCoachWithPhoto(t, h)
	if rec := approveCoachApplication(t, h, admin, id); rec.Code != http.StatusOK {
		t.Fatalf("approve %d %s", rec.Code, rec.Body.String())
	}
	wantFeatured(t, "approved", id, nil, 1)
	if r := doJSON(t, h, http.MethodGet, "/v1/coaches", "", nil); r.Code != http.StatusOK || strings.Contains(r.Body.String(), id.String()) {
		t.Fatalf("coaches %d %s", r.Code, r.Body.String())
	}
	if r := doJSON(t, h, http.MethodGet, "/v1/coaches/"+id.String(), "", nil); r.Code != http.StatusNotFound || !strings.Contains(r.Body.String(), "coach_not_public") {
		t.Fatalf("detail %d %s", r.Code, r.Body.String())
	}
	if ids := featuredEndpointIDs(t, h, ""); len(ids) != 0 {
		t.Fatalf("featured endpoint without price %v", ids)
	}
	// プレミアム価格のみでも公開表示に出る。受け取り口座は未登録のまま。
	execSQLArgs(t, `INSERT INTO coach_prices(coach_id,plan,price_yen) VALUES($1,'premium',5000)`, id)
	if r := doJSON(t, h, http.MethodGet, "/v1/coaches", "", nil); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), id.String()) {
		t.Fatalf("coaches after premium price %d %s", r.Code, r.Body.String())
	}
	if r := doJSON(t, h, http.MethodGet, "/v1/coaches/"+id.String(), "", nil); r.Code != http.StatusOK {
		t.Fatalf("detail after premium price %d %s", r.Code, r.Body.String())
	}
	if ids := featuredEndpointIDs(t, h, ""); len(ids) != 1 || ids[0] != id.String() {
		t.Fatalf("featured endpoint after premium price %v", ids)
	}
}
