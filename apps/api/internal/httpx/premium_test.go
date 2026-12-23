package httpx_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// プレミアム（本体 #1053、補足 7231984993・補足2 7231991592 の再設計）のテスト。T1〜T10 は Issue のテスト細目
// （T2・T8・T9 は補足の読み替え）、G1〜G4 は補足 §5 の追加分、S1 は動画保持。

// setPremiumPrice は、コーチのプレミアム有効価格（価格申請制で有効になった価格。本体 #1052）を直接設定する。
// 申請・承認・切り替えの経路は coach_price_test.go で確かめる。
func setPremiumPrice(t *testing.T, coach uuid.UUID, yen int) {
	t.Helper()
	execSQLArgs(t, `INSERT INTO coach_prices (coach_id, plan, price_yen) VALUES ($1, 'premium', $2)
		ON CONFLICT (coach_id, plan) DO UPDATE SET price_yen = EXCLUDED.price_yen`, coach, yen)
}

// premiumGroup は、テスト用のグループ指定。kind のテンプレで n 本。
type premiumGroupSpec struct {
	kind string
	n    int
}

func g(kind string, n int) premiumGroupSpec { return premiumGroupSpec{kind: kind, n: n} }

// premiumBody は、プレミアムの申込の本文（動画単位、本体 #2285）。spec の kind は
// タイム・風速を付けるか（race のときだけ）の指定としてだけ使い、本数は動画の本数になる。
func premiumBody(t *testing.T, h http.Handler, tok string, coach uuid.UUID, specs ...premiumGroupSpec) map[string]any {
	t.Helper()
	videos := []map[string]any{}
	n := 0
	for _, spec := range specs {
		for i := 0; i < spec.n; i++ {
			n++
			v := map[string]any{
				"video_public_id":     signedCoachingVideo(t, h, tok),
				"subject_description": fmt.Sprintf("動画%dは3レーン", n),
				"note":                fmt.Sprintf("動画%dでは接地の位置を意識", n),
			}
			if spec.kind == "race" {
				v["race_time"], v["wind_speed"] = fmt.Sprintf("11秒%02d", i), "+1.2"
			}
			videos = append(videos, v)
		}
	}
	return map[string]any{
		"guardian_email": "parent@example.org", "guardian_permission": true, "plan": "premium", "tier": "coach", "event": "100m",
		"requested_coach_id": coach, "pb": "10秒98", "goal_time": "10秒80",
		"method": "card", "videos": videos,
	}
}

func premiumUnitsOf(body map[string]any) []map[string]any {
	return body["videos"].([]map[string]any)
}

func premiumVideosOf(body map[string]any) []string {
	out := []string{}
	for _, v := range premiumUnitsOf(body) {
		out = append(out, v["video_public_id"].(string))
	}
	return out
}

type premiumView struct {
	ID            string   `json:"id"`
	Plan          string   `json:"plan"`
	Status        string   `json:"status"`
	Event         string   `json:"event"`
	Events        []string `json:"events"`
	UseTickets    bool     `json:"use_tickets"`
	Pb            string   `json:"pb"`
	GoalTime      string   `json:"goal_time"`
	BasePriceYen  int      `json:"base_price_yen"`
	CashPriceYen  int      `json:"cash_price_yen"`
	CheckoutURL   string   `json:"checkout_url"`
	VideoCount    int      `json:"video_count"`
	PremiumFormat string   `json:"premium_format"`
	PremiumGroups []struct {
		Position  int     `json:"position"`
		Kind      string  `json:"kind"`
		Title     string  `json:"title"`
		FocusNote *string `json:"focus_note"`
		Videos    []struct {
			Position      int     `json:"position"`
			VideoURL      *string `json:"video_url"`
			RaceTime      *string `json:"race_time"`
			WindSpeed     *string `json:"wind_speed"`
			BodyCondition *string `json:"body_condition"`
		} `json:"videos"`
	} `json:"premium_groups"`
	Response *struct {
		Hitokoto  *string `json:"hitokoto"`
		Summary   *string `json:"summary"`
		GoodPoint *string `json:"good_point"`
		Sections  []struct {
			GroupPosition int    `json:"group_position"`
			Title         string `json:"title"`
			Body          string `json:"body"`
		} `json:"sections"`
	} `json:"response"`
}

func decodePremium(t *testing.T, body []byte) premiumView {
	t.Helper()
	var v premiumView
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatalf("decode %v %s", err, body)
	}
	return v
}

// createPremium は、プレミアムを申し込んで、カードの仮押さえが届いたところまで進める。
func createPremium(t *testing.T, h http.Handler, tok string, body map[string]any, intent string) premiumView {
	t.Helper()
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tok, body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create premium %d %s", rec.Code, rec.Body.String())
	}
	created := decodePremium(t, rec.Body.Bytes())
	if created.Plan != "premium" || created.Status != "awaiting_payment" || created.CheckoutURL == "" {
		t.Fatalf("created %s", rec.Body.String())
	}
	authorizeReview(t, h, created.ID, intent)
	return created
}

// premiumSections は、位置（動画単位では動画、旧形式ではグループ）ごとの返却の記入。
func premiumSections(positions ...int) []map[string]any {
	out := []map[string]any{}
	for _, p := range positions {
		out = append(out, map[string]any{"group_position": p, "body": longJP(fmt.Sprintf("動画%dについて：接地が前に流れています。", p), 320)})
	}
	return out
}

// premiumSummary はまとめの下限（本体 #1924）を満たす本文。
func premiumSummary() string {
	return longJP("全体のまとめです。", 220)
}

func premiumStart(t *testing.T, h http.Handler, tc, id string) {
	t.Helper()
	if rec := doJSON(t, h, http.MethodPost, "/v1/coach/requests/"+id+"/start", tc, nil); rec.Code != 200 {
		t.Fatalf("start %d %s", rec.Code, rec.Body.String())
	}
}

func expect422(t *testing.T, h http.Handler, tok string, body map[string]any, field string) {
	t.Helper()
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tok, body)
	if rec.Code != 422 || !strings.Contains(rec.Body.String(), `"`+field+`"`) || !strings.Contains(rec.Body.String(), "validation_error") {
		t.Fatalf("want 422 on %s: %d %s", field, rec.Code, rec.Body.String())
	}
}

// T1：プレミアム価格のあるコーチだけがプレミアムタブ（公開一覧の premium_price_yen と、プレミアムの指名候補）に出る。
func TestPremiumListedOnlyForPricedCoaches(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setup(t)
	admin := adminToken(t, h)
	priced, _ := onDutyCoach(t, h, admin)
	plain, _ := onDutyCoach(t, h, admin)
	setPremiumPrice(t, priced, 8000)
	_, tu := demoRequester(t, h, admin)

	rec := doJSON(t, h, http.MethodGet, "/v1/coaches", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("coaches %d %s", rec.Code, rec.Body.String())
	}
	var list struct {
		Coaches []struct {
			ID              uuid.UUID `json:"id"`
			PremiumPriceYen *int      `json:"premium_price_yen"`
		} `json:"coaches"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	seen := map[uuid.UUID]*int{}
	for _, c := range list.Coaches {
		seen[c.ID] = c.PremiumPriceYen
	}
	if p, ok := seen[priced]; !ok || p == nil || *p != 8000 {
		t.Fatalf("priced coach %v", p)
	}
	if p, ok := seen[plain]; !ok || p != nil {
		t.Fatalf("unpriced coach %v", p)
	}

	rec = doJSON(t, h, http.MethodGet, "/v1/coaching/nominees?event=100m&plan=premium", tu, nil)
	var nominees struct {
		Coaches []struct {
			ID              uuid.UUID `json:"id"`
			PremiumPriceYen int       `json:"premium_price_yen"`
		} `json:"coaches"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &nominees)
	if rec.Code != 200 || len(nominees.Coaches) != 1 || nominees.Coaches[0].ID != priced || nominees.Coaches[0].PremiumPriceYen != 8000 {
		t.Fatalf("premium nominees %d %s", rec.Code, rec.Body.String())
	}
	// スタンダードの指名候補は従来どおり両方。
	rec = doJSON(t, h, http.MethodGet, "/v1/coaching/nominees?event=100m", tu, nil)
	if !strings.Contains(rec.Body.String(), priced.String()) || !strings.Contains(rec.Body.String(), plain.String()) || !strings.Contains(rec.Body.String(), `"price_yen":1000`) {
		t.Fatalf("standard nominees %s", rec.Body.String())
	}
}

// 本体 #2285：動画単位で5本まで申し込め、動画ごとの記入欄（500文字まで）とタイム・風速・PB・目標タイムが保存され、
// 選手とコーチの詳細で動画ごとに見える。6本・0本・旧 groups 形式・連絡先・記入欄の未記入や超過は弾く。
func TestPremiumRequestGroupsAndInputs(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	coach, tc := onDutyCoach(t, h, admin)
	setPremiumPrice(t, coach, 8000)
	_, tu := demoRequester(t, h, admin)

	// 0本・6本は弾く。
	expect422(t, h, tu, premiumBody(t, h, tu, coach), "videos")
	expect422(t, h, tu, premiumBody(t, h, tu, coach, g("practice", 3), g("race", 3)), "videos")
	// 旧 groups 形式の新規申込みは欄エラーで弾く（本体 #2285）。
	legacy := premiumBody(t, h, tu, coach, g("race", 1))
	legacy["groups"] = []map[string]any{{"kind": "race", "focus_note": "接地を見てほしい", "videos": []map[string]any{}}}
	expect422(t, h, tu, legacy, "groups")
	// 記入欄に連絡先らしき文字列は書けない（どの動画でも）。
	contact := premiumBody(t, h, tu, coach, g("race", 1), g("second_half", 1))
	premiumUnitsOf(contact)[1]["note"] = "詳しくは example@example.com へ"
	expect422(t, h, tu, contact, "videos.1.note")
	// 記入欄は必須。未送信・空白だけ・記号だけは弾く。
	missing := premiumBody(t, h, tu, coach, g("race", 1), g("second_half", 1))
	delete(premiumUnitsOf(missing)[0], "note")
	expect422(t, h, tu, missing, "videos.0.note")
	blank := premiumBody(t, h, tu, coach, g("race", 1), g("second_half", 1))
	premiumUnitsOf(blank)[1]["note"] = "   "
	expect422(t, h, tu, blank, "videos.1.note")
	symbols := premiumBody(t, h, tu, coach, g("practice", 1))
	premiumUnitsOf(symbols)[0]["note"] = "・・・"
	expect422(t, h, tu, symbols, "videos.0.note")
	// 記入欄は500文字まで。501文字は弾く（500文字ちょうどは下の5本申込みで通す）。
	over := premiumBody(t, h, tu, coach, g("practice", 1))
	premiumUnitsOf(over)[0]["note"] = strings.Repeat("あ", 501)
	expect422(t, h, tu, over, "videos.0.note")
	var count int
	queryRowArgs(t, `SELECT count(*) FROM review_requests WHERE plan='premium'`, nil, &count)
	if count != 0 {
		t.Fatalf("rejected requests created %d", count)
	}

	// 5本ちょうどで申し込める。1本目の記入欄は500文字ちょうど。
	// 旧形式（event のみ）でも申込でき、events は [event] に正規化される。
	five := premiumBody(t, h, tu, coach, g("race", 1), g("start", 1), g("practice", 1), g("second_half", 1), g("practice", 1))
	premiumUnitsOf(five)[0]["note"] = strings.Repeat("あ", 500)
	created := createPremium(t, h, tu, five, "pi_card_premium_groups")
	if created.PremiumFormat != "video" {
		t.Fatalf("premium_format %q", created.PremiumFormat)
	}
	if created.Event != "100m" || !slices.Equal(created.Events, []string{"100m"}) {
		t.Fatalf("legacy single event normalized to %+v", created.Events)
	}
	var groups, notes, rows, raceRows int
	queryRowArgs(t, `SELECT (SELECT count(*) FROM review_request_video_groups WHERE request_id=$1),
		(SELECT count(focus_note) FROM review_request_video_groups WHERE request_id=$1),
		(SELECT count(*) FROM review_request_videos WHERE request_id=$1),
		(SELECT count(*) FROM review_request_videos v
		 WHERE v.request_id=$1 AND v.race_time IS NOT NULL AND v.wind_speed IS NOT NULL)`,
		[]any{created.ID}, &groups, &notes, &rows, &raceRows)
	if groups != 5 || notes != 5 || rows != 5 || raceRows != 1 {
		t.Fatalf("groups=%d notes=%d rows=%d race=%d", groups, notes, rows, raceRows)
	}
	// T5：PB・目標タイムは申込全体に1回。風速・コンディション・意識していることは申込全体には持たない。
	var pb, goal string
	var wind, cond, focus *string
	queryRowArgs(t, `SELECT pb, goal_time, wind_speed, body_condition, focus_note FROM review_requests WHERE id=$1`, []any{created.ID}, &pb, &goal, &wind, &cond, &focus)
	if pb != "10秒98" || goal != "10秒80" || wind != nil || cond != nil || focus != nil {
		t.Fatalf("request inputs %s %s %v %v %v", pb, goal, wind, cond, focus)
	}

	mine := decodePremium(t, doJSON(t, h, http.MethodGet, "/v1/coaching/requests/"+created.ID, tu, nil).Body.Bytes())
	assertPremiumGroups(t, mine)

	// コーチの詳細（着手後）でも動画ごとに表示され、記入欄とタイム・風速、PB・目標タイムが見える。
	premiumStart(t, h, tc, created.ID)
	rec := doJSON(t, h, http.MethodGet, "/v1/coach/requests/"+created.ID, tc, nil)
	theirs := decodePremium(t, rec.Body.Bytes())
	if rec.Code != 200 || theirs.Pb != "10秒98" || theirs.GoalTime != "10秒80" {
		t.Fatalf("coach view %d %s", rec.Code, rec.Body.String())
	}
	assertPremiumGroups(t, theirs)
	if theirs.PremiumGroups[0].Videos[0].VideoURL == nil {
		t.Fatal("coach cannot play premium video")
	}
	if raw := doJSON(t, h, http.MethodGet, "/v1/coach/requests", tc, nil).Body.String(); !strings.Contains(raw, `"plan":"premium"`) {
		t.Fatalf("coach list %s", raw)
	}
	if raw := doJSON(t, h, http.MethodGet, "/v1/me/coaching/requests", tu, nil).Body.String(); !strings.Contains(raw, `"plan":"premium"`) {
		t.Fatalf("my list %s", raw)
	}
}

func assertPremiumGroups(t *testing.T, v premiumView) {
	t.Helper()
	if v.PremiumFormat != "video" {
		t.Fatalf("premium_format %q", v.PremiumFormat)
	}
	titles := []string{}
	for i, g := range v.PremiumGroups {
		titles = append(titles, g.Title)
		// 記入欄は全動画にあり、どの動画でも見える。1本目は500文字ちょうど。
		if g.FocusNote == nil || (i == 0 && len([]rune(*g.FocusNote)) != 500) || (i > 0 && !strings.Contains(*g.FocusNote, "接地の位置を意識")) {
			t.Fatalf("note on %s: %v", g.Title, g.FocusNote)
		}
		if len(g.Videos) != 1 {
			t.Fatalf("videos per unit %s: %d", g.Title, len(g.Videos))
		}
		// タイム・風速は付けた動画（1本目）だけに出る。
		item := g.Videos[0]
		if (i == 0) != (item.RaceTime != nil && item.WindSpeed != nil) {
			t.Fatalf("race inputs on %s: %+v", g.Title, item)
		}
	}
	if !slices.Equal(titles, []string{"動画1", "動画2", "動画3", "動画4", "動画5"}) {
		t.Fatalf("units %v", titles)
	}
	if v.VideoCount != 5 {
		t.Fatalf("count %d", v.VideoCount)
	}
	if v.PremiumGroups[1].Videos[0].Position != 2 || v.PremiumGroups[4].Videos[0].Position != 5 {
		t.Fatalf("order %+v", v.PremiumGroups)
	}
}

// T6：決済額はコーチのプレミアム有効価格。クーポン併用時は割引後を払い、報酬は割引前×70%。
// T9：返却（動画ごとの記入、まとめ無し）が保存・表示される（本体 #2285）。
func TestPremiumPaymentCouponAndReturn(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, f := setupStripe(t)
	admin := adminToken(t, h)
	coach, tc := onDutyCoach(t, h, admin)
	setPremiumPrice(t, coach, 8000)
	userID, tu := demoRequester(t, h, admin)

	coupon := uuid.NewString()
	execSQLArgs(t, `INSERT INTO coaching_coupons (id, owner_id, source, amount_yen, discount_percent, expires_at)
		VALUES ($1, $2, 'referral', 0, 25, now()+interval '6 months')`, coupon, userID)
	body := premiumBody(t, h, tu, coach, g("race", 1), g("practice", 2), g("start", 1))
	body["use_coupon"] = true
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tu, body)
	created := decodePremium(t, rec.Body.Bytes())
	if rec.Code != http.StatusCreated || created.BasePriceYen != 8000 || created.CashPriceYen != 6000 {
		t.Fatalf("coupon create %d %s", rec.Code, rec.Body.String())
	}
	if form := f.lastSession(); form.Get("line_items[0][price_data][unit_amount]") != "6000" ||
		form.Get("line_items[0][price_data][currency]") != "jpy" ||
		form.Get("line_items[0][price_data][product_data][name]") != "プレミアム" {
		// 本体 #2091：クーポン適用時も金額は割引後のまま、商品名はプレミアム。
		t.Fatalf("checkout amount/name %v", form)
	}
	if s := couponStatus(t, coupon); s != "reserved" {
		t.Fatalf("coupon %s", s)
	}
	authorizeReview(t, h, created.ID, "pi_card_premium_coupon")
	premiumStart(t, h, tc, created.ID)
	if raw := doJSON(t, h, http.MethodGet, "/v1/coach/requests/"+created.ID, tc, nil).Body.String(); !strings.Contains(raw, `"coach_reward_yen":5600`) {
		t.Fatalf("reward %s", raw)
	}

	respond := func(body map[string]any) (int, string) {
		rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+created.ID+"/response", tc, body)
		return rec.Code, rec.Body.String()
	}
	// 動画（4本）は全部書く。足りない・無い動画に書く・まとめ付きは弾く（本体 #2285）。
	if code, raw := respond(map[string]any{"sections": premiumSections(1, 3, 4)}); code != 422 || !strings.Contains(raw, `"sections.2"`) {
		t.Fatalf("missing section %d %s", code, raw)
	}
	if code, raw := respond(map[string]any{"sections": premiumSections(1, 2, 3, 4, 5)}); code != 422 || !strings.Contains(raw, `"sections.5"`) {
		t.Fatalf("section without video %d %s", code, raw)
	}
	if code, raw := respond(map[string]any{"summary": premiumSummary(), "sections": premiumSections(1, 2, 3, 4)}); code != 422 || !strings.Contains(raw, `"summary"`) {
		t.Fatalf("summary on video format %d %s", code, raw)
	}
	// 本体 #1153：連絡先そのもの（URL・メール・電話・@ID）は動画ごとの記入でも従来どおり弾く。
	for _, c := range []string{"https://instagram.com/coach_tt", "coach@example.com", "090-1234-5678", "@coach_tt"} {
		sections := premiumSections(1, 2, 3, 4)
		sections[1]["body"] = "続きは " + c + " で見られます"
		if code, raw := respond(map[string]any{"sections": sections}); code != 422 || !strings.Contains(raw, `"sections.2"`) {
			t.Fatalf("#1153 contact section %q: %d %s", c, code, raw)
		}
	}
	// スタンダードの型で送っても、プレミアムには動画ごとの記入が要る。
	if code, raw := respond(responseBody()); code != 422 || !strings.Contains(raw, `"sections.1"`) {
		t.Fatalf("standard form on premium %d %s", code, raw)
	}
	code, raw := respond(map[string]any{"sections": premiumSections(4, 2, 1, 3)})
	if code != 200 {
		t.Fatalf("return %d %s", code, raw)
	}
	if captured, _ := f.calls(); len(captured) != 1 || captured[0] != "pi_card_premium_coupon" {
		t.Fatalf("captured %v", captured)
	}
	if s := couponStatus(t, coupon); s != "used" {
		t.Fatalf("coupon after return %s", s)
	}
	mineRaw := doJSON(t, h, http.MethodGet, "/v1/coaching/requests/"+created.ID, tu, nil).Body.String()
	mine := decodePremium(t, []byte(mineRaw))
	if mine.Response == nil || mine.Response.Summary != nil ||
		mine.Response.Hitokoto != nil || mine.Response.GoodPoint != nil {
		t.Fatalf("response %s", mineRaw)
	}
	got := []string{}
	for _, s := range mine.Response.Sections {
		got = append(got, fmt.Sprintf("%d:%s", s.GroupPosition, s.Title))
	}
	if !slices.Equal(got, []string{"1:動画1", "2:動画2", "3:動画3", "4:動画4"}) {
		t.Fatalf("sections %v", got)
	}
	// 報酬は tick で記録する。割引前 ¥8,000 × 70% = ¥5,600。
	if rec := tick(t, h, "tick-secret"); rec.Code != 200 {
		t.Fatalf("tick %d %s", rec.Code, rec.Body.String())
	}
	var paid, gross, share, subsidy int
	queryRowArgs(t, `SELECT p.amount_yen, e.gross_yen, e.amount_yen, e.platform_subsidy_yen FROM coach_earnings e
		JOIN review_payments p ON p.request_id=e.review_request_id AND p.status='captured'
		WHERE e.review_request_id=$1 AND e.coach_id=$2`, []any{created.ID, coach}, &paid, &gross, &share, &subsidy)
	if paid != 6000 || gross != 8000 || share != 5600 || subsidy != 2000 {
		t.Fatalf("paid=%d gross=%d earnings=%d subsidy=%d", paid, gross, share, subsidy)
	}
}

// 本体 #1453 T4：プレミアムでも ¥3,000 未満の申込みは use_coupon のフィールドエラーで断り、依頼もクーポンも残さない。
// ¥3,000 以上はスタンダードと同じ割引（¥2,000）になる。
func TestPremiumCouponMinimumPrice(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, f := setupStripe(t)
	admin := adminToken(t, h)
	coach, _ := onDutyCoach(t, h, admin)
	userID, tu := demoRequester(t, h, admin)
	coupon := grantTestCoupon(t, userID, "6 months")

	setPremiumPrice(t, coach, 2999)
	body := premiumBody(t, h, tu, coach, g("race", 1))
	body["use_coupon"] = true
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tu, body); rec.Code != http.StatusUnprocessableEntity ||
		!strings.Contains(rec.Body.String(), `"use_coupon":"クーポンは3,000円以上の申込みで使えます"`) {
		t.Fatalf("below minimum %d %s", rec.Code, rec.Body.String())
	}
	var requests int
	queryRowArgs(t, `SELECT count(*) FROM review_requests WHERE requester_id=$1`, []any{userID}, &requests)
	if requests != 0 || couponStatus(t, coupon) != "unused" {
		t.Fatalf("rejected: requests=%d coupon=%s", requests, couponStatus(t, coupon))
	}

	setPremiumPrice(t, coach, 3000)
	body = premiumBody(t, h, tu, coach, g("race", 1))
	body["use_coupon"] = true
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tu, body)
	created := decodePremium(t, rec.Body.Bytes())
	if rec.Code != http.StatusCreated || created.BasePriceYen != 3000 || created.CashPriceYen != 1000 {
		t.Fatalf("at minimum %d %s", rec.Code, rec.Body.String())
	}
	if form := f.lastSession(); form.Get("line_items[0][price_data][unit_amount]") != "1000" {
		t.Fatalf("checkout amount %v", form)
	}
	if s := couponStatus(t, coupon); s != "reserved" {
		t.Fatalf("coupon %s", s)
	}
}

// 練習の動画5本でも申込と返却が成立する（動画ごとに記入欄と回答欄）。
func TestPremiumPracticeOnlySingleGroup(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	coach, tc := onDutyCoach(t, h, admin)
	setPremiumPrice(t, coach, 8000)
	_, tu := demoRequester(t, h, admin)
	body := premiumBody(t, h, tu, coach, g("practice", 5))
	created := createPremium(t, h, tu, body, "pi_card_premium_practice")
	premiumStart(t, h, tc, created.ID)
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+created.ID+"/response", tc,
		map[string]any{"sections": premiumSections(1, 2, 3, 4, 5)})
	if rec.Code != 200 {
		t.Fatalf("return %d %s", rec.Code, rec.Body.String())
	}
	mine := decodePremium(t, doJSON(t, h, http.MethodGet, "/v1/coaching/requests/"+created.ID, tu, nil).Body.Bytes())
	if len(mine.PremiumGroups) != 5 || mine.PremiumGroups[0].Title != "動画1" || len(mine.PremiumGroups[0].Videos) != 1 ||
		mine.Response == nil || mine.Response.Summary != nil || len(mine.Response.Sections) != 5 || mine.Response.Sections[4].Title != "動画5" {
		t.Fatalf("practice only %+v", mine)
	}
}

// T7：プレミアム価格のないコーチへのプレミアム申込は API で弾く（依頼も作らない）。
func TestPremiumRejectedForUnpricedCoach(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	coach, _ := onDutyCoach(t, h, admin)
	_, tu := demoRequester(t, h, admin)
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tu, premiumBody(t, h, tu, coach, g("race", 1)))
	if rec.Code != 422 || !strings.Contains(rec.Body.String(), `"requested_coach_id"`) {
		t.Fatalf("unpriced %d %s", rec.Code, rec.Body.String())
	}
	// コーチの指定なしも弾く（プレミアムはおまかせにしない）。
	body := premiumBody(t, h, tu, coach, g("race", 1))
	delete(body, "requested_coach_id")
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tu, body); rec.Code != 422 || !strings.Contains(rec.Body.String(), `"requested_coach_id"`) {
		t.Fatalf("no coach %d %s", rec.Code, rec.Body.String())
	}
	var count int
	queryRowArgs(t, `SELECT count(*) FROM review_requests WHERE plan='premium'`, nil, &count)
	if count != 0 {
		t.Fatalf("created %d", count)
	}
}

// T10：スタンダードは従来どおり（plan は standard、動画1本・回答の型・¥1,000）。プレミアムの価格があるコーチでも変わらない。
func TestPremiumLeavesStandardUnchanged(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, f := setupStripe(t)
	admin := adminToken(t, h)
	coach, tc := onDutyCoach(t, h, admin)
	setPremiumPrice(t, coach, 8000)
	_, tu := demoRequester(t, h, admin)
	id := paidReview(t, h, tu, "card", "pi_standard_regression")
	if form := f.lastSession(); form.Get("line_items[0][price_data][unit_amount]") != "1000" {
		t.Fatalf("standard checkout %v", form)
	}
	premiumStart(t, h, tc, id)
	// スタンダードにグループの記入とまとめを送っても、回答の型の欄が要る。
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", tc, map[string]any{"summary": premiumSummary(), "sections": premiumSections(1)}); rec.Code != 422 || !strings.Contains(rec.Body.String(), `"good_point"`) {
		t.Fatalf("premium form on standard %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", tc, responseBody()); rec.Code != 200 {
		t.Fatalf("return %d %s", rec.Code, rec.Body.String())
	}
	raw := doJSON(t, h, http.MethodGet, "/v1/coaching/requests/"+id, tu, nil).Body.String()
	if !strings.Contains(raw, `"plan":"standard"`) || !strings.Contains(raw, `"good_point":"1台目までの8歩が安定しています。`) ||
		strings.Contains(raw, `"premium_groups"`) || strings.Contains(raw, `"sections"`) || !strings.Contains(raw, `"summary":null`) || !strings.Contains(raw, `"base_price_yen":1000`) {
		t.Fatalf("standard view %s", raw)
	}
	// プラン名の誤りは弾く。
	body := reviewBodyFor(t, h, tu)
	body["plan"] = "gold"
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tu, body); rec.Code != 422 || !strings.Contains(rec.Body.String(), `"plan"`) {
		t.Fatalf("unknown plan %d %s", rec.Code, rec.Body.String())
	}
}

// S1：プレミアムの動画も、保持期限（返却から30日）で消し、退会でも消す。
func TestPremiumVideosPurgedWithRetentionAndWithdrawal(t *testing.T) {
	_, deleted := retentionCloud(t)
	now := time.Now()
	h, _ := setupStripeConfig(t, func(c *config.Config) {
		c.StorageCleanupSecret = "storage-secret"
		c.Clock = func() time.Time { return now }
	})
	admin := adminToken(t, h)
	coach, tc := onDutyCoach(t, h, admin)
	setPremiumPrice(t, coach, 8000)
	userID, tu := demoRequester(t, h, admin)
	body := premiumBody(t, h, tu, coach, g("race", 1), g("practice", 1))
	created := createPremium(t, h, tu, body, "pi_card_premium_retention")
	videos := premiumVideosOf(body)
	pool, err := pgxpool.New(context.Background(), testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	media, err := db.New(pool).ListAccountMedia(context.Background(), userID)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range videos {
		if !slices.Contains(media, db.ListAccountMediaRow{Resource: "coaching", PublicID: v}) {
			t.Fatalf("withdrawal media misses %s: %+v", v, media)
		}
	}
	premiumStart(t, h, tc, created.ID)
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+created.ID+"/response", tc, map[string]any{"sections": premiumSections(1, 2)}); rec.Code != 200 {
		t.Fatalf("return %d %s", rec.Code, rec.Body.String())
	}
	// 同じ動画は他の申込に使い回せない。
	reuse := premiumBody(t, h, tu, coach, g("start", 1))
	premiumUnitsOf(reuse)[0]["video_public_id"] = videos[0]
	grantUpload(t, h, tu, videos[0])
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tu, reuse); rec.Code != http.StatusConflict {
		t.Fatalf("reuse %d %s", rec.Code, rec.Body.String())
	}

	execSQLArgs(t, `UPDATE review_requests SET returned_at=now()-interval '29 days' WHERE id=$1`, created.ID)
	if rec := cleanupRequest(h, "storage-secret"); rec.Code != 200 {
		t.Fatalf("cleanup %d %s", rec.Code, rec.Body.String())
	}
	if got := deleted(); slices.Contains(got, videos[0]) {
		t.Fatalf("purged early %v", got)
	}
	now = now.Add(2 * 24 * time.Hour)
	if rec := cleanupRequest(h, "storage-secret"); rec.Code != 200 {
		t.Fatalf("cleanup %d %s", rec.Code, rec.Body.String())
	}
	got := deleted()
	for _, v := range videos {
		if !slices.Contains(got, v) {
			t.Fatalf("premium video %s not purged: %v", v, got)
		}
	}
	mine := decodePremium(t, doJSON(t, h, http.MethodGet, "/v1/coaching/requests/"+created.ID, tu, nil).Body.Bytes())
	if mine.PremiumGroups[0].Videos[0].VideoURL != nil {
		t.Fatal("purged video still playable")
	}
}

// migration 000199 の down・up が通る。down ではプレミアムの行が消え、スタンダードは残る。
// up は 000195 の形の行（枠ごと）をグループへ移し、練習の目的はグループの意識・目的に、一言診断はまとめに移す。
func TestPremiumGroupsMigrationRoundTrip(t *testing.T) {
	_ = setup(t)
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
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	run := func(direction string) {
		t.Helper()
		source, err := os.ReadFile("../../migrations/000199_premium_groups." + direction + ".sql")
		if err != nil {
			t.Fatal(err)
		}
		exec(string(source))
	}
	requester, coach := uuid.New(), uuid.New()
	standard, premium := uuid.New(), uuid.New()
	exec(`INSERT INTO profiles (id) VALUES ($1), ($2)`, requester, coach)
	insertRequests := func() {
		exec(`INSERT INTO review_requests (id, requester_id, tier, event, focus, video_public_id, status, due_at, coach_id, returned_at, plan)
			VALUES ($1, $3, 'coach', '100m', ARRAY['start'], $4, 'returned', now(), $5, now(), DEFAULT),
			       ($2, $3, 'coach', '100m', '{}', NULL, 'returned', now(), $5, now(), 'premium')
			ON CONFLICT (id) DO NOTHING`, standard, premium, requester, coachingVideoID(), coach)
	}
	insertRequests()
	exec(`INSERT INTO review_responses (request_id, coach_id, good_point, fix_points, drill) VALUES ($1, $2, '良い', ARRAY['直す'], 'ドリル')`, standard, coach)
	run("down")
	var requests, responses int
	if err := tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM review_requests WHERE requester_id=$1), (SELECT count(*) FROM review_responses WHERE coach_id=$2)`, requester, coach).Scan(&requests, &responses); err != nil {
		t.Fatal(err)
	}
	if requests != 1 || responses != 1 {
		t.Fatalf("after down requests=%d responses=%d", requests, responses)
	}
	// 000195 の形の行を作ってから up で移す。
	insertRequests()
	exec(`INSERT INTO review_request_videos (request_id, position, slot, video_public_id, race_time, practice_purpose) VALUES
		($1, 1, 'practice', $2, NULL, '前傾を保つ'), ($1, 2, 'race', $3, '11秒00', NULL), ($1, 3, 'practice', $4, NULL, NULL)`,
		premium, coachingVideoID(), coachingVideoID(), coachingVideoID())
	exec(`INSERT INTO review_responses (request_id, coach_id, hitokoto) VALUES ($1, $2, '全体')`, premium, coach)
	exec(`INSERT INTO review_response_sections (request_id, slot, body) VALUES ($1, 'race', 'レースについて'), ($1, 'practice', '練習について')`, premium)
	run("up")
	rows, err := tx.Query(ctx, `SELECT g.position, g.kind, g.title, coalesce(g.focus_note, ''), count(v.*), coalesce(max(s.body), '')
		FROM review_request_video_groups g JOIN review_request_videos v ON v.request_id=g.request_id AND v.group_position=g.position
		LEFT JOIN review_response_sections s ON s.request_id=g.request_id AND s.group_position=g.position
		WHERE g.request_id=$1 GROUP BY g.position, g.kind, g.title, g.focus_note ORDER BY g.position`, premium)
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for rows.Next() {
		var pos, n int
		var kind, title, note, body string
		if err := rows.Scan(&pos, &kind, &title, &note, &n, &body); err != nil {
			t.Fatal(err)
		}
		got = append(got, fmt.Sprintf("%d:%s:%s:%s:%d:%s", pos, kind, title, note, n, body))
	}
	rows.Close()
	// 既存データ（000199 で作られた旧テーマ名）は #2053 後も書き換えない。
	if !slices.Equal(got, []string{"1:race:レース全体::1:レースについて", "2:practice:練習:前傾を保つ:2:練習について"}) {
		t.Fatalf("migrated %v", got)
	}
	var summary *string
	var hitokoto *string
	if err := tx.QueryRow(ctx, `SELECT summary, hitokoto FROM review_responses WHERE request_id=$1`, premium).Scan(&summary, &hitokoto); err != nil || summary == nil || *summary != "全体" || hitokoto != nil {
		t.Fatalf("summary %v hitokoto %v err %v", summary, hitokoto, err)
	}
	// 新しい行には6本の上限が効く。
	exec(`SAVEPOINT s`)
	if _, err := tx.Exec(ctx, `INSERT INTO review_request_videos (request_id, position, group_position, video_public_id) VALUES ($1, 7, 1, $2)`, premium, coachingVideoID()); err == nil {
		t.Fatal("7th video accepted")
	}
	exec(`ROLLBACK TO SAVEPOINT s`)
	var plan string
	if err := tx.QueryRow(ctx, `SELECT plan FROM review_requests WHERE id=$1`, standard).Scan(&plan); err != nil || plan != "standard" {
		t.Fatalf("plan %q %v", plan, err)
	}
}

// 本体 #1288：試用期間の一覧（運営用）にプレミアムの返答が入るときは、スタンダードの欄（null）ではなく
// 動画ごとの記入（sections）を返す（まとめは動画単位では null）。管理画面はこれで落ちずに中身を読める。
func TestProbationIncludesPremiumSections(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	coach, tc := onDutyCoach(t, h, admin)
	setPremiumPrice(t, coach, 8000)
	_, tu := demoRequester(t, h, admin)
	body := premiumBody(t, h, tu, coach, g("race", 1), g("start", 1))
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tu, body)
	created := decodePremium(t, rec.Body.Bytes())
	if rec.Code != http.StatusCreated {
		t.Fatalf("create %d %s", rec.Code, rec.Body.String())
	}
	authorizeReview(t, h, created.ID, "pi_card_probation_premium")
	premiumStart(t, h, tc, created.ID)
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+created.ID+"/response", tc, map[string]any{"sections": premiumSections(1, 2)}); rec.Code != 200 {
		t.Fatalf("respond %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodGet, "/v1/admin/coaching/probation", admin, nil)
	if rec.Code != 200 {
		t.Fatalf("probation %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Responses []struct {
			RequestID string   `json:"request_id"`
			Plan      string   `json:"plan"`
			FixPoints []string `json:"fix_points"`
			Summary   *string  `json:"summary"`
			Sections  []struct {
				GroupPosition int    `json:"group_position"`
				Title         string `json:"title"`
				Body          string `json:"body"`
			} `json:"sections"`
		} `json:"responses"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	for _, r := range out.Responses {
		if r.RequestID != created.ID {
			continue
		}
		if r.Plan != "premium" || r.FixPoints != nil {
			t.Fatalf("probation premium row plan=%q fix_points=%v", r.Plan, r.FixPoints)
		}
		if r.Summary != nil {
			t.Fatalf("probation summary %v", r.Summary)
		}
		if len(r.Sections) != 2 || r.Sections[0].Title != "動画1" || r.Sections[1].Title != "動画2" ||
			!strings.Contains(r.Sections[0].Body, "動画1について") || !strings.Contains(r.Sections[1].Body, "動画2について") {
			t.Fatalf("probation sections %+v", r.Sections)
		}
		return
	}
	t.Fatalf("probation is missing the premium response: %s", rec.Body.String())
}

// 本体 #1882：種目を複数選べ、全種目で受け付けているコーチだけに申し込める。
// チケット指定は明示拒否され（本体 #1909）、カード申込みは返却で報酬が価格の70%になる。
// 既存の6本・6グループ依頼（上限変更前の形）は閲覧・回答できる。
func TestPremiumMultiEventAndLegacySix(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	coach, tc := onDutyCoach(t, h, admin)
	setPremiumPrice(t, coach, 8000)
	userID, tu := demoRequester(t, h, admin)

	// 既定のコーチは100mだけ。200mも選ぶと申込できない。
	notAccepted := premiumBody(t, h, tu, coach, g("race", 1))
	notAccepted["events"] = []string{"100m", "200m"}
	expect422(t, h, tu, notAccepted, "events")

	execSQLArgs(t, `UPDATE coach_profiles SET events=ARRAY['100m','200m','400m'] WHERE profile_id=$1`, coach)
	for name, events := range map[string][]string{
		"duplicate": {"100m", "100m"},
		"invalid":   {"100m", "marathon"},
		"too many":  {"100m", "200m", "400m", "100m"},
	} {
		body := premiumBody(t, h, tu, coach, g("race", 1))
		body["events"] = events
		if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tu, body); rec.Code != 422 || !strings.Contains(rec.Body.String(), `"events"`) {
			t.Fatalf("%s events %d %s", name, rec.Code, rec.Body.String())
		}
	}
	zero := premiumBody(t, h, tu, coach, g("race", 1))
	delete(zero, "event")
	zero["events"] = []string{}
	expect422(t, h, tu, zero, "events")

	// チケット指定（クーポン併用含む）は明示拒否し、依頼を残さない（本体 #1909）。
	short := premiumBody(t, h, tu, coach, g("race", 1), g("start", 1))
	short["events"] = []string{"100m", "200m"}
	short["method"], short["use_tickets"], short["ticket_kind"] = "tickets", true, "normal"
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tu, short); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "tickets_abolished") {
		t.Fatalf("ticket premium %d %s", rec.Code, rec.Body.String())
	}
	grantTestCoupon(t, userID, "6 months")
	both := premiumBody(t, h, tu, coach, g("race", 1))
	both["method"], both["use_tickets"], both["use_coupon"] = "tickets", true, true
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tu, both); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "tickets_abolished") {
		t.Fatalf("ticket+coupon premium %d %s", rec.Code, rec.Body.String())
	}
	var requests int
	queryRowArgs(t, `SELECT count(*) FROM review_requests WHERE requester_id=$1`, []any{userID}, &requests)
	if requests != 0 {
		t.Fatalf("rejected ticket requests created %d", requests)
	}

	body := premiumBody(t, h, tu, coach, g("race", 1), g("start", 1))
	body["events"] = []string{"100m", "200m"}
	created := createPremium(t, h, tu, body, "pi_card_premium_multi")
	if created.Event != "100m" || !slices.Equal(created.Events, []string{"100m", "200m"}) ||
		created.UseTickets || created.BasePriceYen != 8000 || created.CashPriceYen != 8000 {
		t.Fatalf("card premium %+v", created)
	}
	var storedEvents string
	queryRowArgs(t, `SELECT array_to_string(events, ',') FROM review_requests WHERE id=$1`, []any{created.ID}, &storedEvents)
	if storedEvents != "100m,200m" {
		t.Fatalf("stored events %q", storedEvents)
	}
	if raw := doJSON(t, h, http.MethodGet, "/v1/me/coaching/requests", tu, nil).Body.String(); !strings.Contains(raw, `"events":["100m","200m"]`) {
		t.Fatalf("my list events %s", raw)
	}
	premiumStart(t, h, tc, created.ID)
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+created.ID+"/response", tc,
		map[string]any{"sections": premiumSections(1, 2)}); rec.Code != 200 {
		t.Fatalf("premium return %d %s", rec.Code, rec.Body.String())
	}
	if rec := tick(t, h, "tick-secret"); rec.Code != 200 {
		t.Fatalf("tick %d %s", rec.Code, rec.Body.String())
	}
	var gross, earnings int
	queryRowArgs(t, `SELECT gross_yen, amount_yen FROM coach_earnings WHERE review_request_id=$1 AND coach_id=$2`,
		[]any{created.ID, coach}, &gross, &earnings)
	if gross != 8000 || earnings != 5600 {
		t.Fatalf("premium earnings gross=%d earnings=%d", gross, earnings)
	}

	// 上限変更前の6本・6グループ依頼は、新規上限に掛からず閲覧・回答できる。
	legacyBody := premiumBody(t, h, tu, coach, g("race", 1), g("start", 1), g("practice", 1), g("second_half", 1), g("practice", 1))
	legacy := createPremium(t, h, tu, legacyBody, "pi_card_premium_legacy_six")
	execSQLArgs(t, `INSERT INTO review_request_video_groups (request_id, position, kind, title, focus_note)
		VALUES ($1, 6, 'other', 'その他', '既存6本目の意識')`, legacy.ID)
	execSQLArgs(t, `INSERT INTO review_request_videos (request_id, position, group_position, video_public_id, subject_description)
		VALUES ($1, 6, 6, $2, '既存6本目は3レーン')`, legacy.ID, coachingVideoID())
	mine := decodePremium(t, doJSON(t, h, http.MethodGet, "/v1/coaching/requests/"+legacy.ID, tu, nil).Body.Bytes())
	if mine.VideoCount != 6 || len(mine.PremiumGroups) != 6 || len(mine.PremiumGroups[5].Videos) != 1 {
		t.Fatalf("legacy six view %+v", mine)
	}
	premiumStart(t, h, tc, legacy.ID)
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+legacy.ID+"/response", tc,
		map[string]any{"sections": premiumSections(1, 2, 3, 4, 5, 6)}); rec.Code != 200 {
		t.Fatalf("legacy six return %d %s", rec.Code, rec.Body.String())
	}
}

// 本体 #2285：既存の旧グループ構造の依頼（版1）は変換せず、グループ表示のまま
// まとめ必須・section最低200文字で回答できる。
func TestPremiumLegacyGroupFormatCompat(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	coach, tc := onDutyCoach(t, h, admin)
	setPremiumPrice(t, coach, 8000)
	_, tu := demoRequester(t, h, admin)
	created := createPremium(t, h, tu, premiumBody(t, h, tu, coach, g("race", 1), g("start", 1)), "pi_card_premium_legacy_group")
	// デプロイ前の旧依頼の形に戻す：版1、グループの kind/title はテーマ名。
	execSQLArgs(t, `UPDATE review_requests SET answer_min_length_version=1 WHERE id=$1`, created.ID)
	execSQLArgs(t, `UPDATE review_request_video_groups SET kind='race', title='レース' WHERE request_id=$1 AND position=1`, created.ID)
	execSQLArgs(t, `UPDATE review_request_video_groups SET kind='start', title='スタート' WHERE request_id=$1 AND position=2`, created.ID)

	mine := decodePremium(t, doJSON(t, h, http.MethodGet, "/v1/coaching/requests/"+created.ID, tu, nil).Body.Bytes())
	if mine.PremiumFormat != "group" || len(mine.PremiumGroups) != 2 ||
		mine.PremiumGroups[0].Title != "レース" || mine.PremiumGroups[1].Title != "スタート" {
		t.Fatalf("legacy view %+v", mine)
	}
	premiumStart(t, h, tc, created.ID)
	respond := func(body map[string]any) (int, string) {
		rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+created.ID+"/response", tc, body)
		return rec.Code, rec.Body.String()
	}
	// まとめ無しは弾く。
	if code, raw := respond(map[string]any{"sections": premiumSections(1, 2)}); code != 422 || !strings.Contains(raw, `"summary"`) {
		t.Fatalf("legacy no summary %d %s", code, raw)
	}
	// section最低は200文字のまま（100文字では足りない）。
	short := []map[string]any{
		{"group_position": 1, "body": longJP("あ", 100)},
		{"group_position": 2, "body": longJP("あ", 320)},
	}
	if code, raw := respond(map[string]any{"summary": premiumSummary(), "sections": short}); code != 422 || !strings.Contains(raw, `"sections.1"`) {
		t.Fatalf("legacy short section %d %s", code, raw)
	}
	if code, raw := respond(map[string]any{"summary": premiumSummary(), "sections": premiumSections(1, 2)}); code != 200 {
		t.Fatalf("legacy return %d %s", code, raw)
	}
	mine = decodePremium(t, doJSON(t, h, http.MethodGet, "/v1/coaching/requests/"+created.ID, tu, nil).Body.Bytes())
	if mine.Response == nil || mine.Response.Summary == nil || !strings.HasPrefix(*mine.Response.Summary, "全体のまとめです") ||
		len(mine.Response.Sections) != 2 || mine.Response.Sections[0].Title != "レース" {
		t.Fatalf("legacy response %+v", mine.Response)
	}
}
