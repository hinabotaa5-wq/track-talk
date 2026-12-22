package httpx_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/migrations"
)

// 新規コーチの受付デフォルト（本体 #1388、補足1が正本）のテスト。T 番号は Issue の番号。
// 原則：コーチは有効なスタンダード価格が付いた状態で受付中になる。価格未確定の間は自動では受付中にならない。

func coachOnDuty(t *testing.T, id uuid.UUID) bool {
	t.Helper()
	var on bool
	queryRowArgs(t, `SELECT on_duty FROM coach_profiles WHERE profile_id=$1`, []any{id}, &on)
	return on
}

// coachStandardPriceRows は、そのコーチの有効なスタンダード価格の行数。
func coachStandardPriceRows(t *testing.T, id uuid.UUID) int {
	t.Helper()
	var n int
	queryRowArgs(t, `SELECT count(*) FROM coach_prices WHERE coach_id=$1 AND plan='standard'`, []any{id}, &n)
	return n
}

// requestCoachPrice は、承認済みコーチ本人としてプランの価格を申請する。
func requestCoachPrice(t *testing.T, h http.Handler, tc, plan string, yen int) {
	t.Helper()
	if rec := doJSON(t, h, http.MethodPut, "/v1/coach/me/prices/"+plan, tc, map[string]any{"price_yen": yen}); rec.Code != http.StatusOK {
		t.Fatalf("price %s %d: %d %s", plan, yen, rec.Code, rec.Body.String())
	}
}

// T10・T3：価格の無い招待で承認されたコーチは受付停止のまま始まり、有効価格が付くまで公開 API にも出ない（本体 #1895）。
// 価格申請（招待の ¥8,000 相当）は審査待ちとして作られるだけで、承認されるまで受付は変わらない。
func TestDefaultOnDutyInviteWithoutPriceStaysOff(t *testing.T) {
	var deleted []string
	fakeInviteCloud(t, &deleted)
	h := setup(t)
	tadmin := adminToken(t, h)
	body := inviteBody(signInvitePhoto(t, h, tadmin))
	body["desired_standard_price_yen"] = 8000
	code := createInvite(t, h, tadmin, body)
	user := uuid.New()
	if rec := useInvite(t, h, token(t, user), code); rec.Code != http.StatusOK {
		t.Fatalf("use %d %s", rec.Code, rec.Body.String())
	}
	if coachOnDuty(t, user) {
		t.Fatal("invite without an effective standard price must start off duty")
	}
	if coachStandardPriceRows(t, user) != 0 {
		t.Fatal("invite must not create an effective price")
	}
	// 有効価格が無いコーチは公開表示にも出ない（本体 #1895）。
	if rec := doJSON(t, h, http.MethodGet, "/v1/coaches/"+user.String(), "", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("public detail without price = %d %s, want 404", rec.Code, rec.Body.String())
	}
	if _, ok := publicCoachesByID(t, h)[user.String()]; ok {
		t.Fatalf("public list must not contain a coach without an effective price")
	}
}

// T3：承認の時点で有効なスタンダード価格がある人が招待で承認されると、受付中で始まり、公開 API（単体・一覧）でも受付中。
// T4：招待の ON CONFLICT 経路（審査待ちの応募行がある状態で招待を使う）でも同じ。
func TestDefaultOnDutyInviteWithEffectivePrice(t *testing.T) {
	var deleted []string
	fakeInviteCloud(t, &deleted)
	h := setup(t)
	tadmin := adminToken(t, h)

	// T4：審査待ちの応募行に、有効なスタンダード価格が先に付いている状態で招待を使う。
	user := uuid.New()
	tu := token(t, user)
	if rec := applyCoach(t, h, tu, coachApplicationBody()); rec.Code != http.StatusOK {
		t.Fatalf("apply %d %s", rec.Code, rec.Body.String())
	}
	execSQLArgs(t, `INSERT INTO coach_prices (coach_id, plan, price_yen) VALUES ($1, 'standard', 8000)`, user)
	if coachOnDuty(t, user) {
		t.Fatal("pending applicant must stay off duty")
	}
	code := createInvite(t, h, tadmin, inviteBody(signInvitePhoto(t, h, tadmin)))
	if rec := useInvite(t, h, tu, code); rec.Code != http.StatusOK {
		t.Fatalf("use %d %s", rec.Code, rec.Body.String())
	}
	var status string
	queryRowArgs(t, `SELECT status FROM coach_profiles WHERE profile_id=$1`, []any{user}, &status)
	if status != "approved" || !coachOnDuty(t, user) {
		t.Fatalf("on conflict invite: status=%s on_duty=%v", status, coachOnDuty(t, user))
	}
	// T3：公開 API（単体・一覧）で受付中として返る。
	if one := publicCoach(t, h, user); one["on_duty"] != true {
		t.Fatalf("public detail on_duty=%v", one["on_duty"])
	}
	if row, ok := publicCoachesByID(t, h)[user.String()]; !ok || row["on_duty"] != true {
		t.Fatalf("public list row=%v ok=%v", row, ok)
	}

	// T4：価格の無い審査待ちの応募行に招待を使うと、承認されても受付停止のまま。
	other := uuid.New()
	to := token(t, other)
	if rec := applyCoach(t, h, to, coachApplicationBody()); rec.Code != http.StatusOK {
		t.Fatalf("apply %d %s", rec.Code, rec.Body.String())
	}
	code = createInvite(t, h, tadmin, inviteBody(signInvitePhoto(t, h, tadmin)))
	if rec := useInvite(t, h, to, code); rec.Code != http.StatusOK {
		t.Fatalf("use %d %s", rec.Code, rec.Body.String())
	}
	if coachOnDuty(t, other) {
		t.Fatal("on conflict invite without price must stay off duty")
	}
}

// T5・T10・T13：通常応募の承認。価格が無ければ受付停止のまま、有効なスタンダード価格があれば承認と同時に受付中。
// 却下では受付を変えない。審査待ちの新規応募の INSERT は制約違反にならず、受付停止で作られる（列 DEFAULT は false のまま）。
func TestDefaultOnDutyApplicationReview(t *testing.T) {
	h := setup(t)
	tadmin := adminToken(t, h)

	// T5：列の既定値は false のまま。
	var def string
	queryRowArgs(t, `SELECT column_default FROM information_schema.columns WHERE table_name='coach_profiles' AND column_name='on_duty'`, nil, &def)
	if def != "false" {
		t.Fatalf("on_duty default changed: %q", def)
	}

	// T10：価格の無い承認では受付停止のまま。
	noPrice := uuid.New()
	approveApplicant(t, h, tadmin, noPrice, token(t, noPrice))
	if coachOnDuty(t, noPrice) {
		t.Fatal("approval without price must stay off duty")
	}

	// T13：有効なスタンダード価格がある応募を承認すると、承認と同時に受付中。
	priced := uuid.New()
	tp := token(t, priced)
	if rec := applyCoach(t, h, tp, coachApplicationBody()); rec.Code != http.StatusOK {
		t.Fatalf("apply %d %s", rec.Code, rec.Body.String())
	}
	if coachOnDuty(t, priced) {
		t.Fatal("pending applicant must be off duty")
	}
	withCoachPhoto(t, priced)
	execSQLArgs(t, `INSERT INTO coach_prices (coach_id, plan, price_yen) VALUES ($1, 'standard', 3000)`, priced)
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coach-applications/"+priced.String()+"/approve", tadmin, nil); rec.Code != http.StatusOK {
		t.Fatalf("approve %d %s", rec.Code, rec.Body.String())
	}
	if !coachOnDuty(t, priced) {
		t.Fatal("approval with an effective standard price must start on duty")
	}

	// premium だけの有効価格では受付中にしない。
	premiumOnly := uuid.New()
	tpo := token(t, premiumOnly)
	if rec := applyCoach(t, h, tpo, coachApplicationBody()); rec.Code != http.StatusOK {
		t.Fatalf("apply %d %s", rec.Code, rec.Body.String())
	}
	withCoachPhoto(t, premiumOnly)
	execSQLArgs(t, `INSERT INTO coach_prices (coach_id, plan, price_yen) VALUES ($1, 'premium', 5000)`, premiumOnly)
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coach-applications/"+premiumOnly.String()+"/approve", tadmin, nil); rec.Code != http.StatusOK {
		t.Fatalf("approve %d %s", rec.Code, rec.Body.String())
	}
	if coachOnDuty(t, premiumOnly) {
		t.Fatal("premium-only price must not start on duty")
	}

	// T5：却下では受付を変えない（false のまま）。有効なスタンダード価格があっても同じ。
	rejected := uuid.New()
	tr := token(t, rejected)
	if rec := applyCoach(t, h, tr, coachApplicationBody()); rec.Code != http.StatusOK {
		t.Fatalf("apply %d %s", rec.Code, rec.Body.String())
	}
	execSQLArgs(t, `INSERT INTO coach_prices (coach_id, plan, price_yen) VALUES ($1, 'standard', 3000)`, rejected)
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coach-applications/"+rejected.String()+"/reject", tadmin, nil); rec.Code != http.StatusOK {
		t.Fatalf("reject %d %s", rec.Code, rec.Body.String())
	}
	var status string
	queryRowArgs(t, `SELECT status FROM coach_profiles WHERE profile_id=$1`, []any{rejected}, &status)
	if status != "rejected" || coachOnDuty(t, rejected) {
		t.Fatalf("reject: status=%s on_duty=%v", status, coachOnDuty(t, rejected))
	}
}

// T11：承認済み・価格 pending・進行中の依頼なしのコーチ（Glenn／Cravon 相当）は、スタンダード価格の申請を承認すると
// 価格承認の管理操作直後の適用で受付中になる。T12：2回目のスタンダード価格の適用では受付を変えない（OFF のコーチが戻らない）。
func TestDefaultOnDutyFirstStandardPriceStartsDuty(t *testing.T) {
	var deleted []string
	fakeInviteCloud(t, &deleted)
	h := setup(t)
	tadmin := adminToken(t, h)
	body := inviteBody(signInvitePhoto(t, h, tadmin))
	body["desired_standard_price_yen"] = 8000
	code := createInvite(t, h, tadmin, body)
	coach := uuid.New()
	tc := token(t, coach)
	if rec := useInvite(t, h, tc, code); rec.Code != http.StatusOK {
		t.Fatalf("use %d %s", rec.Code, rec.Body.String())
	}
	if coachOnDuty(t, coach) {
		t.Fatal("must start off duty before the price is applied")
	}

	// T11：審査待ちの ¥8,000 を承認すると、その場で有効になり受付中になる。
	approveCoachPrice(t, h, tadmin, pendingPriceID(t, h, tadmin, coach, "standard"))
	if coachStandardPriceRows(t, coach) != 1 {
		t.Fatal("standard price not applied")
	}
	if !coachOnDuty(t, coach) {
		t.Fatal("first standard price must start duty")
	}

	// T12：本人が止めたあと、2回目のスタンダード価格変更が適用されても受付は戻らない。
	if rec := doJSON(t, h, http.MethodPatch, "/v1/coach/me", tc, map[string]any{"on_duty": false}); rec.Code != http.StatusOK {
		t.Fatalf("off %d %s", rec.Code, rec.Body.String())
	}
	requestCoachPrice(t, h, tc, "standard", 9000)
	approveCoachPrice(t, h, tadmin, pendingPriceID(t, h, tadmin, coach, "standard"))
	var price int
	queryRowArgs(t, `SELECT price_yen FROM coach_prices WHERE coach_id=$1 AND plan='standard'`, []any{coach}, &price)
	if price != 9000 {
		t.Fatalf("second price not applied: %d", price)
	}
	if coachOnDuty(t, coach) {
		t.Fatal("second standard price must not restart duty")
	}
}

// T12：premium だけの初回適用では受付を変えない。その後のスタンダードの初回適用では受付中になる。
// tick（coachingTick と同じ applyDueCoachPrices の全体適用）で適用されても同じ結果になる。
func TestDefaultOnDutyPremiumOnlyAndTick(t *testing.T) {
	h := setup(t)
	tadmin := adminToken(t, h)
	coach := uuid.New()
	tc := token(t, coach)
	approveApplicant(t, h, tadmin, coach, tc)

	requestCoachPrice(t, h, tc, "premium", 5000)
	approveCoachPrice(t, h, tadmin, pendingPriceID(t, h, tadmin, coach, "premium"))
	var premium int
	queryRowArgs(t, `SELECT count(*) FROM coach_prices WHERE coach_id=$1 AND plan='premium'`, []any{coach}, &premium)
	if premium != 1 || coachOnDuty(t, coach) {
		t.Fatalf("premium-only first price: rows=%d on_duty=%v", premium, coachOnDuty(t, coach))
	}

	// 承認済みの申請を、管理操作の直後の適用を通さずに残し、全体適用（tick と同じ経路）で有効にする。
	requestCoachPrice(t, h, tc, "standard", 4000)
	id := pendingPriceID(t, h, tadmin, coach, "standard")
	execSQLArgs(t, `UPDATE coach_price_applications SET status='approved', approved_at=now() WHERE id=$1`, id)
	if coachOnDuty(t, coach) {
		t.Fatal("approved but not applied must stay off duty")
	}
	// 運営の価格一覧は、並べる前に全コーチ分の applyDueCoachPrices を回す（tick と同じ全体適用）。
	adminCoachPrices(t, h, tadmin)
	if coachStandardPriceRows(t, coach) != 1 || !coachOnDuty(t, coach) {
		t.Fatalf("tick apply: rows=%d on_duty=%v", coachStandardPriceRows(t, coach), coachOnDuty(t, coach))
	}
}

// 承認前（審査待ち）のコーチにスタンダード価格が初めて適用されても、受付中にはしない（CHECK 制約に触れない）。
// そのあと承認すると、経路A で受付中になる。
func TestDefaultOnDutyPriceAppliedBeforeApproval(t *testing.T) {
	h := setup(t)
	tadmin := adminToken(t, h)
	coach := uuid.New()
	tc := token(t, coach)
	body := coachApplicationBody()
	body["desired_standard_price_yen"] = 2000
	if rec := applyCoach(t, h, tc, body); rec.Code != http.StatusOK {
		t.Fatalf("apply %d %s", rec.Code, rec.Body.String())
	}
	approveCoachPrice(t, h, tadmin, pendingPriceID(t, h, tadmin, coach, "standard"))
	if coachStandardPriceRows(t, coach) != 1 {
		t.Fatal("price before approval not applied")
	}
	if coachOnDuty(t, coach) {
		t.Fatal("pending applicant must not go on duty")
	}
	withCoachPhoto(t, coach)
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coach-applications/"+coach.String()+"/approve", tadmin, nil); rec.Code != http.StatusOK {
		t.Fatalf("approve %d %s", rec.Code, rec.Body.String())
	}
	if !coachOnDuty(t, coach) {
		t.Fatal("approval after the price was applied must start on duty")
	}
}

// T6：運営停止で受付停止になり、復帰しても自動で受付中に戻らない。
// T7：新規コーチにサポート相談の設定は自動で作られない。
func TestDefaultOnDutySuspendResumeAndSupportSettings(t *testing.T) {
	h := setup(t)
	tadmin := adminToken(t, h)
	coach := uuid.New()
	tc := token(t, coach)
	body := coachApplicationBody()
	if rec := applyCoach(t, h, tc, body); rec.Code != http.StatusOK {
		t.Fatalf("apply %d %s", rec.Code, rec.Body.String())
	}
	withCoachPhoto(t, coach)
	execSQLArgs(t, `INSERT INTO coach_prices (coach_id, plan, price_yen) VALUES ($1, 'standard', 3000)`, coach)
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coach-applications/"+coach.String()+"/approve", tadmin, nil); rec.Code != http.StatusOK {
		t.Fatalf("approve %d %s", rec.Code, rec.Body.String())
	}
	if !coachOnDuty(t, coach) {
		t.Fatal("precondition: approved coach with price should be on duty")
	}

	// T7：設定行は作られない。
	var settings int
	queryRowArgs(t, `SELECT count(*) FROM support_consult_settings WHERE coach_id=$1`, []any{coach}, &settings)
	if settings != 0 {
		t.Fatalf("support consult settings auto-created: %d", settings)
	}

	// T6：停止→復帰。
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/coaches/"+coach.String()+"/suspend", tadmin, nil); rec.Code != http.StatusOK {
		t.Fatalf("suspend %d %s", rec.Code, rec.Body.String())
	}
	if coachOnDuty(t, coach) {
		t.Fatal("suspend must stop duty")
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/coaches/"+coach.String()+"/resume", tadmin, nil); rec.Code != http.StatusOK {
		t.Fatalf("resume %d %s", rec.Code, rec.Body.String())
	}
	if coachOnDuty(t, coach) {
		t.Fatal("resume must not restart duty")
	}
}

// T2（後半）：表記統一の migration（000215）で原文が変わったコーチは、source_hash の合わない訳が公開表示に使われず、
// backfill（既存の再生成経路）で新しい原文の hash の訳に置き換わる。
func TestWorldsWordingMigrationTranslationRegenerates(t *testing.T) {
	ai := &fakeClaude{reply: coachTranslationReply}
	h, _ := setupCoachTranslation(t, ai)
	applicant := uuid.New()
	ta := token(t, applicant)
	body := coachApplicationBody()
	body["hitokoto"] = "よろしくお願いします"
	body["achievements"] = "2023年世界選手権 100m 出場"
	if rec := applyCoach(t, h, ta, body); rec.Code != http.StatusOK {
		t.Fatalf("apply %d %s", rec.Code, rec.Body.String())
	}
	withCoachPhoto(t, applicant)
	tadmin := adminToken(t, h)
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coach-applications/"+applicant.String()+"/approve", tadmin, nil); rec.Code != http.StatusOK {
		t.Fatalf("approve %d %s", rec.Code, rec.Body.String())
	}
	// 公開表示には有効価格が条件（#1895）。
	execSQLArgs(t, `INSERT INTO coach_prices(coach_id,plan,price_yen) VALUES($1,'standard',1000) ON CONFLICT DO NOTHING`, applicant)
	before, nameEn, _ := storedTranslation(t, applicant)
	if before != coachTranslationHash("テストコーチ", "よろしくお願いします", "2023年世界選手権 100m 出場", "100m 10秒95（2025年）", "") || nameEn != "Test Coach" {
		t.Fatalf("precondition hash %q name_en %q", before, nameEn)
	}

	src, err := migrations.FS.ReadFile("000215_worlds_wording.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	execSQLArgs(t, string(src))
	var achievements string
	queryRowArgs(t, `SELECT achievements FROM coach_profiles WHERE profile_id=$1`, []any{applicant}, &achievements)
	if achievements != "2023年世界陸上 100m 出場" {
		t.Fatalf("achievements after migration %q", achievements)
	}
	// 訳の行は触らないので古い hash のまま残り、公開表示には使われない。
	if hash, _, count := storedTranslation(t, applicant); count != 1 || hash != before {
		t.Fatalf("translation row touched: hash=%q count=%d", hash, count)
	}
	row := publicCoach(t, h, applicant)
	if row["name_en"] != nil || row["achievements_en"] != nil {
		t.Fatalf("stale translation leaked: %v", row)
	}

	rec := doJSON(t, h, http.MethodPost, "/v1/admin/coach-profile-translations/backfill", tadmin, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"translated":1`) {
		t.Fatalf("backfill %d %s", rec.Code, rec.Body.String())
	}
	want := coachTranslationHash("テストコーチ", "よろしくお願いします", "2023年世界陸上 100m 出場", "100m 10秒95（2025年）", "")
	if hash, _, _ := storedTranslation(t, applicant); hash != want {
		t.Fatalf("hash after backfill %q want %q", hash, want)
	}
	if row := publicCoach(t, h, applicant); row["name_en"] != "Test Coach" {
		t.Fatalf("regenerated translation not public: %v", row)
	}
}

// T6：自動で受付中になったコーチでも、本人がトグルで OFF→ON にし直すときは、口座条件とプッシュの接続テストが従来どおり効く。
func TestDefaultOnDutyManualToggleKeepsGates(t *testing.T) {
	h, f := setupStripe(t)
	tadmin := adminToken(t, h)
	coach := uuid.New()
	tc := token(t, coach)
	if rec := applyCoach(t, h, tc, coachApplicationBody()); rec.Code != http.StatusOK {
		t.Fatalf("apply %d %s", rec.Code, rec.Body.String())
	}
	withCoachPhoto(t, coach)
	execSQLArgs(t, `INSERT INTO coach_prices (coach_id, plan, price_yen) VALUES ($1, 'standard', 3000)`, coach)
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coach-applications/"+coach.String()+"/approve", tadmin, nil); rec.Code != http.StatusOK {
		t.Fatalf("approve %d %s", rec.Code, rec.Body.String())
	}
	if !coachOnDuty(t, coach) {
		t.Fatal("precondition: auto on duty")
	}
	if rec := doJSON(t, h, http.MethodPatch, "/v1/coach/me", tc, map[string]any{"on_duty": false}); rec.Code != http.StatusOK {
		t.Fatalf("off %d %s", rec.Code, rec.Body.String())
	}
	// 口座の登録が済むまでは、自分で受付を始め直せない。
	if rec := doJSON(t, h, http.MethodPatch, "/v1/coach/me", tc, map[string]any{"on_duty": true}); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "payouts_required") {
		t.Fatalf("on without payouts %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coach/stripe/onboarding", tc, nil); rec.Code != http.StatusOK {
		t.Fatalf("onboarding %d %s", rec.Code, rec.Body.String())
	}
	f.enable("acct_" + coach.String())
	// 通知の宛先が無ければ始められない（接続テスト）。
	if rec := doJSON(t, h, http.MethodPatch, "/v1/coach/me", tc, map[string]any{"on_duty": true}); rec.Code != http.StatusUnprocessableEntity || strings.Contains(rec.Body.String(), "payouts_required") {
		t.Fatalf("on without push %d %s", rec.Code, rec.Body.String())
	}
	if coachOnDuty(t, coach) {
		t.Fatal("gates bypassed")
	}
	execSQLArgs(t, `INSERT INTO push_subscriptions (id, profile_id, endpoint, p256dh, auth) VALUES ($1, $2, $3, 'key', 'auth')`,
		uuid.New(), coach, "https://push.example.com/"+uuid.NewString())
	if rec := doJSON(t, h, http.MethodPatch, "/v1/coach/me", tc, map[string]any{"on_duty": true}); rec.Code != http.StatusOK {
		t.Fatalf("on %d %s", rec.Code, rec.Body.String())
	}
}
