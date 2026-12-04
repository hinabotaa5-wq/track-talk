package httpx_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
)

// 本体 #1182：申込フォームの指名候補（nominees）と目安（estimate）は、未ログインでも認証時と同じ形で返す。
// 作成・署名・残高系の認証は変えない。

type guestNominees struct {
	PriceYen *int             `json:"price_yen"`
	Coaches  []map[string]any `json:"coaches"`
}

func decodeNominees(t *testing.T, body []byte) guestNominees {
	t.Helper()
	var out guestNominees
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode %v %s", err, body)
	}
	return out
}

func coachIDs(list []map[string]any) []string {
	ids := make([]string, 0, len(list))
	for _, c := range list {
		ids = append(ids, c["id"].(string))
	}
	return ids
}

func keySet(m map[string]any) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	// 並びを揃えて比べる。
	for i := range keys {
		for j := i + 1; j < len(keys); j++ {
			if keys[j] < keys[i] {
				keys[i], keys[j] = keys[j], keys[i]
			}
		}
	}
	return strings.Join(keys, ",")
}

// テスト11・14・24：未認証（空・不正トークン）でも nominees は 200 で、認証時と同じ形（price_yen・offer_items）。
// 認証付きの自己除外は従来どおり。
func TestGuestNomineesSameShapeAsAuthenticated(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripeConfig(t, func(c *config.Config) {
		c.ReviewRandomAssign = false
		c.CoachingCoachList = true
	})
	admin := adminToken(t, h)
	coach, tcoach := onDutyCoach(t, h, admin)
	other, _ := onDutyCoach(t, h, admin)
	_, tu := demoRequester(t, h, admin)

	authed := doJSON(t, h, http.MethodGet, "/v1/coaching/nominees?event=100m", tu, nil)
	if authed.Code != http.StatusOK {
		t.Fatalf("authed %d %s", authed.Code, authed.Body.String())
	}
	want := decodeNominees(t, authed.Body.Bytes())
	if want.PriceYen == nil || len(want.Coaches) != 2 {
		t.Fatalf("authed body %s", authed.Body.String())
	}
	for _, tok := range []string{"", "not-a-jwt"} {
		r := doJSON(t, h, http.MethodGet, "/v1/coaching/nominees?event=100m", tok, nil)
		if r.Code != http.StatusOK {
			t.Fatalf("guest token=%q %d %s", tok, r.Code, r.Body.String())
		}
		got := decodeNominees(t, r.Body.Bytes())
		if got.PriceYen == nil || *got.PriceYen != *want.PriceYen || len(got.Coaches) != len(want.Coaches) {
			t.Fatalf("guest token=%q %s want %s", tok, r.Body.String(), authed.Body.String())
		}
		for i := range got.Coaches {
			if keySet(got.Coaches[i]) != keySet(want.Coaches[i]) {
				t.Fatalf("keys %s want %s", keySet(got.Coaches[i]), keySet(want.Coaches[i]))
			}
			for _, k := range []string{"price_yen", "offer_items"} {
				if _, ok := got.Coaches[i][k]; !ok {
					t.Fatalf("%s missing %v", k, got.Coaches[i])
				}
			}
		}
		if strings.Join(coachIDs(got.Coaches), ",") != strings.Join(coachIDs(want.Coaches), ",") {
			t.Fatalf("order %v want %v", coachIDs(got.Coaches), coachIDs(want.Coaches))
		}
	}
	// 認証付きでは、コーチ本人は自分を候補に見ない（従来どおり）。
	r := doJSON(t, h, http.MethodGet, "/v1/coaching/nominees?event=100m", tcoach, nil)
	if r.Code != http.StatusOK || strings.Contains(r.Body.String(), coach.String()) || !strings.Contains(r.Body.String(), other.String()) {
		t.Fatalf("coach self %d %s", r.Code, r.Body.String())
	}
	// 未ログインでは自己除外の相手がいないので、本人も出る（送信時はサーバーが実 requester で弾く）。
	if r := doJSON(t, h, http.MethodGet, "/v1/coaching/nominees?event=100m", "", nil); !strings.Contains(r.Body.String(), coach.String()) {
		t.Fatalf("guest list %s", r.Body.String())
	}
	// 種目の検証は未ログインでも同じ項目エラー。
	if r := doJSON(t, h, http.MethodGet, "/v1/coaching/nominees?event=800m", "", nil); r.Code != http.StatusUnprocessableEntity {
		t.Fatalf("guest bad event %d %s", r.Code, r.Body.String())
	}
}

// テスト20：profile 行が未作成のログイン済みユーザーでも 200 で、自己除外は認証の ID で行う。
// 読むだけの API なので、profile 行を作らない。
func TestNomineesRequesterFromIdentity(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripeConfig(t, func(c *config.Config) {
		c.ReviewRandomAssign = false
		c.CoachingCoachList = true
	})
	admin := adminToken(t, h)
	coach, _ := onDutyCoach(t, h, admin)

	fresh := uuid.New()
	for _, path := range []string{"/v1/coaching/nominees?event=100m", "/v1/coaching/estimate?tier=coach&event=100m"} {
		if r := doJSON(t, h, http.MethodGet, path, token(t, fresh), nil); r.Code != http.StatusOK {
			t.Fatalf("%s fresh %d %s", path, r.Code, r.Body.String())
		}
	}
	var profiles int
	queryRowArgs(t, `SELECT count(*) FROM profiles WHERE id=$1`, []any{fresh}, &profiles)
	if profiles != 0 {
		t.Fatalf("profile created for read-only call: %d", profiles)
	}
	// コーチの profile 行を参照せずに外していることを、ID だけを持つトークン（ニックネームなし）で確かめる。
	if r := doJSON(t, h, http.MethodGet, "/v1/coaching/nominees?event=100m", token(t, coach), nil); r.Code != http.StatusOK || strings.Contains(r.Body.String(), coach.String()) {
		t.Fatalf("self by identity %d %s", r.Code, r.Body.String())
	}
}

// テスト19：plan=premium も未ログインで認証時と同じ形（premium_price_yen を含む）。
func TestGuestPremiumNominees(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripeConfig(t, func(c *config.Config) {
		c.ReviewRandomAssign = false
		c.CoachingCoachList = true
	})
	admin := adminToken(t, h)
	coach, _ := onDutyCoach(t, h, admin)
	setPremiumPrice(t, coach, 20000)
	_, tu := demoRequester(t, h, admin)

	authed := doJSON(t, h, http.MethodGet, "/v1/coaching/nominees?event=100m&plan=premium", tu, nil)
	guest := doJSON(t, h, http.MethodGet, "/v1/coaching/nominees?event=100m&plan=premium", "", nil)
	if authed.Code != http.StatusOK || guest.Code != http.StatusOK {
		t.Fatalf("authed %d guest %d %s", authed.Code, guest.Code, guest.Body.String())
	}
	if authed.Body.String() != guest.Body.String() || !strings.Contains(guest.Body.String(), `"premium_price_yen":20000`) {
		t.Fatalf("guest %s want %s", guest.Body.String(), authed.Body.String())
	}
}

// テスト12・14・24：未認証でも estimate は 200 で due_at・coaches_on_duty・payments・price_yen（coach 指定時はコーチ価格）。
func TestGuestEstimate(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripeConfig(t, func(c *config.Config) {
		c.ReviewRandomAssign = false
		c.CoachingCoachList = true
	})
	admin := adminToken(t, h)
	coach, _ := onDutyCoach(t, h, admin)
	_, tu := demoRequester(t, h, admin)
	execSQLArgs(t, `INSERT INTO coach_prices (coach_id, plan, price_yen) VALUES ($1, 'standard', 2500)
		ON CONFLICT (coach_id, plan) DO UPDATE SET price_yen = EXCLUDED.price_yen`, coach)

	for _, tok := range []string{"", "not-a-jwt", tu} {
		for _, c := range []struct {
			query string
			price int
		}{{"", 1000}, {"&coach=" + coach.String(), 2500}} {
			r := doJSON(t, h, http.MethodGet, "/v1/coaching/estimate?tier=coach&event=100m"+c.query, tok, nil)
			if r.Code != http.StatusOK {
				t.Fatalf("token=%q %s %d %s", tok, c.query, r.Code, r.Body.String())
			}
			var out map[string]any
			_ = json.Unmarshal(r.Body.Bytes(), &out)
			if keySet(out) != "coaches_on_duty,due_at,payments,price_yen" || out["coaches_on_duty"] != true || out["payments"] != true || out["price_yen"] != float64(c.price) {
				t.Fatalf("token=%q %s %s", tok, c.query, r.Body.String())
			}
		}
	}
	if r := doJSON(t, h, http.MethodGet, "/v1/coaching/estimate?tier=coach&event=800m", "", nil); r.Code != http.StatusUnprocessableEntity {
		t.Fatalf("guest bad event %d %s", r.Code, r.Body.String())
	}
}

// テスト13：特集モードの除外は未認証でも効く。コーチングを閉じた環境では未認証でも 404。
func TestGuestNomineesFeatureAndFlags(t *testing.T) {
	fakeCoachingCloudinary(t)
	featured := uuid.New()
	h, _ := setupStripeConfig(t, func(c *config.Config) {
		c.ReviewRandomAssign = false
		c.CoachingCoachList = true
	})
	admin := adminToken(t, h)
	onDutyCoachID(t, h, admin, featured)
	setFeaturedForTest(t, featured, 1)
	other, _ := onDutyCoach(t, h, admin)
	unsetFeaturedForTest(t, other)
	r := doJSON(t, h, http.MethodGet, "/v1/coaching/nominees?event=100m", "", nil)
	if r.Code != http.StatusOK || !strings.Contains(r.Body.String(), featured.String()) || strings.Contains(r.Body.String(), other.String()) {
		t.Fatalf("guest featured %d %s", r.Code, r.Body.String())
	}

	closed := setupConfig(t, func(c *config.Config) { c.CoachingEnabled = false })
	for _, path := range []string{"/v1/coaching/nominees?event=100m", "/v1/coaching/estimate?tier=coach&event=100m"} {
		if r := doJSON(t, closed, http.MethodGet, path, "", nil); r.Code != http.StatusNotFound {
			t.Fatalf("closed %s %d %s", path, r.Code, r.Body.String())
		}
	}
	listClosed := setupConfig(t, func(c *config.Config) { c.CoachingCoachList = false })
	if r := doJSON(t, listClosed, http.MethodGet, "/v1/coaching/nominees?event=100m", "", nil); r.Code != http.StatusNotFound {
		t.Fatalf("list closed nominees %d %s", r.Code, r.Body.String())
	}
}

// テスト14：作成・署名は未認証で従来どおり 401。
func TestGuestCannotCreateOrSign(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripeConfig(t, func(c *config.Config) {
		c.ReviewRandomAssign = false
		c.CoachingCoachList = true
	})
	admin := adminToken(t, h)
	coach, _ := onDutyCoach(t, h, admin)
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{http.MethodPost, "/v1/coaching/requests", map[string]any{"method": "card", "requested_coach_id": coach.String(), "event": "100m"}},
		{http.MethodPost, "/v1/uploads/coaching-video", nil},
		{http.MethodGet, "/v1/me/coaching", nil},
		{http.MethodGet, "/v1/me/coaching/tickets", nil},
	} {
		for _, tok := range []string{"", "not-a-jwt"} {
			if r := doJSON(t, h, c.method, c.path, tok, c.body); r.Code != http.StatusUnauthorized {
				t.Fatalf("%s %s token=%q %d %s", c.method, c.path, tok, r.Code, r.Body.String())
			}
		}
	}
}
