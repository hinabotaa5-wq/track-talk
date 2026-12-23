package httpx_test

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/jst"
)

type workOrderTermsView struct {
	Items []struct {
		Label string `json:"label"`
		Value string `json:"value"`
	} `json:"items"`
	ConsignedAt time.Time `json:"consigned_at"`
	AmountYen   int       `json:"amount_yen"`
	DeliverBy   string    `json:"deliver_by"`
	PaymentDue  string    `json:"payment_due"`
}

// 割当時に取引条件（8行・版14）を保存し、同じ内容を再表示する。
func TestReviewOfferShowsAndRecordsWorkOrderTerms(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripeConfig(t, nil)
	admin := adminToken(t, h)
	coachID, coach := onDutyCoach(t, h, admin)
	_, owner := demoRequester(t, h, admin)
	request := chosenReview(t, h, owner, coachID.String(), "card")
	execSQLArgs(t, `UPDATE review_requests SET created_at=now()-interval '2 hours' WHERE id=$1`, request)
	payChosenReview(t, h, request, "card")
	var assigned, deadline time.Time
	var name string
	queryRowArgs(t, `SELECT r.assigned_at,r.due_at,c.name FROM review_requests r JOIN coach_profiles c ON c.profile_id=r.coach_id WHERE r.id=$1`, []any{request}, &assigned, &deadline, &name)

	rec := doJSON(t, h, http.MethodGet, "/v1/coach/requests/"+request, coach, nil)
	var accepted struct {
		WorkOrder struct {
			TermsVersion int                `json:"terms_version"`
			Terms        workOrderTermsView `json:"terms"`
		} `json:"work_order"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &accepted); err != nil || rec.Code != 200 {
		t.Fatalf("accept %d %s", rec.Code, rec.Body.String())
	}
	if accepted.WorkOrder.TermsVersion != 14 || accepted.WorkOrder.Terms.AmountYen != 700 || len(accepted.WorkOrder.Terms.Items) != 8 {
		t.Fatalf("work order after accept: %s", rec.Body.String())
	}

	terms := accepted.WorkOrder.Terms
	if name == "" || terms.Items[0].Value != "中窪日向（TrackTalk運営者）／受託: "+name {
		t.Fatal(terms.Items[0])
	}
	if !terms.ConsignedAt.Equal(assigned) || terms.Items[1].Value != assigned.In(jst.Zone).Format("2006年1月2日 15:04") {
		t.Fatal(terms)
	}
	checkTermsText(t, terms.Items[2].Value, "スタンダード", "100m", "動画1本", "330文字", "170語")
	checkTermsText(t, terms.Items[4].Value, "TrackTalk内のこの依頼画面へ回答を送信")
	checkTermsText(t, terms.Items[6].Value, "¥700", "料金¥1000", "税込", "70%", "1円未満切り捨て", "割引前", "源泉徴収なし")
	checkDomesticDates(t, terms.Items[7].Value, deadline)
	execSQLArgs(t, `UPDATE coach_prices SET price_yen=2000 WHERE coach_id=$1 AND plan='standard'`, coachID)
	// 後から依頼の画面で見返せる。
	rec = doJSON(t, h, http.MethodGet, "/v1/coach/requests/"+request, coach, nil)
	var detail struct {
		WorkOrder *struct {
			Terms workOrderTermsView `json:"terms"`
		} `json:"work_order"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil || detail.WorkOrder == nil || !reflect.DeepEqual(detail.WorkOrder.Terms, terms) {
		t.Fatalf("detail %d %s", rec.Code, rec.Body.String())
	}
	assertWorkOrderDelivered(t, h, coach, "review_request_id", request, "/coach/requests/"+request+"#work-order", "スタンダードの依頼が届きました")
	if !strings.Contains(rec.Body.String(), `"delivered_at"`) {
		t.Fatalf("detail has no delivered_at: %s", rec.Body.String())
	}

	// 交付済みの旧版は、現在の文面から作り直さず、保存時の版と内容を返す。
	execSQLArgs(t, `UPDATE coach_work_orders SET terms_version=1, terms=jsonb_set(terms, '{items,7,value}', to_jsonb('旧版の支払期日'::text)) WHERE review_request_id=$1`, request)
	rec = doJSON(t, h, http.MethodGet, "/v1/coach/requests/"+request, coach, nil)
	if err := json.Unmarshal(rec.Body.Bytes(), &accepted); err != nil || rec.Code != 200 || accepted.WorkOrder.TermsVersion != 1 || accepted.WorkOrder.Terms.Items[7].Value != "旧版の支払期日" {
		t.Fatalf("stored version 1 must remain unchanged: %d %s", rec.Code, rec.Body.String())
	}
}

// assertWorkOrderDelivered は、取引条件がコーチのお知らせに宛先付きで1回だけ届き、届けた記録が残ったことを確かめる。
// お知らせの文面は「届いた」の1行だけで本文は空。極短8行の全文は開く先の依頼の画面に出す（本体 #609・#625）。
func assertWorkOrderDelivered(t *testing.T, h http.Handler, coach, column, id, url, wantTitle string) {
	t.Helper()
	var count int
	var title, body, gotURL, channel string
	queryRowArgs(t, `SELECT count(*), max(d.title), max(d.body), max(d.url), max(d.channel)
		FROM coach_work_order_deliveries d JOIN coach_work_orders w ON w.id = d.work_order_id
		WHERE w.`+column+`=$1 AND d.recipient_id = w.coach_id AND d.terms_version = w.terms_version`, []any{id}, &count, &title, &body, &gotURL, &channel)
	if count != 1 || gotURL != url || channel != "in_app" || title != wantTitle || body != "" {
		t.Fatalf("delivery %d %q %q %q %q", count, title, body, gotURL, channel)
	}
	items := coachingNotifications(t, h, coach)
	found := 0
	for _, n := range items {
		if n.URL == url && n.Title == title && n.Body == body {
			var role string
			queryRowArgs(t, `SELECT COALESCE(coaching_role,'') FROM notifications WHERE id=$1`, []any{n.ID}, &role)
			if role != "coach" {
				t.Fatalf("work order coaching role: %q", role)
			}
			found++
		}
	}
	if found != 1 {
		t.Fatalf("notification for %s: %d in %+v", url, found, items)
	}
}

// フォーム添削の追加質問も、引き受ける前に取引条件を見せ、引き受けたら書き留める。
func TestReviewConsultationShowsAndRecordsWorkOrderTerms(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	owner, coach, root := answeredReviewRoom(t, h)
	path := "/v1/coaching/requests/" + root + "/consultations"
	c := consultationDraft(t, h, owner, path, uuid.NewString(), "次の大会ではどこを意識しますか")
	consultationAction(t, h, owner, c.ID, "submit", nil)
	if code := payConsultation(t, h, c.ID, 500); code != 200 {
		t.Fatalf("pay %d", code)
	}

	room := func() map[string]json.RawMessage {
		rec := doJSON(t, h, http.MethodGet, path, coach, nil)
		var out struct {
			Consultations []map[string]json.RawMessage `json:"consultations"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || len(out.Consultations) != 1 {
			t.Fatalf("room %d %s", rec.Code, rec.Body.String())
		}
		return out.Consultations[0]
	}
	var terms workOrderTermsView
	if err := json.Unmarshal(room()["terms"], &terms); err != nil || terms.AmountYen != 350 || len(terms.Items) != 8 {
		t.Fatalf("terms before accept: %+v %v", terms, err)
	}
	if got := terms.Items[0]; got.Label != "委託" || !strings.Contains(got.Value, "中窪日向") {
		t.Fatalf("consultation parties: %+v", got)
	}
	if got := terms.Items[2]; got.Label != "内容" || strings.Contains(got.Value, "補足1回") {
		t.Fatalf("consultation content must keep its own diff: %+v", got)
	}
	// 本体 #1007 D4：内容行の表示名はスタンダード。
	if got := terms.Items[2]; got.Value != "スタンダードの追加質問。利用者の質問1件に、文章（実践動画は任意）で1回答える" {
		t.Fatalf("consultation content must use the Standard name: %+v", got)
	}
	consultationAction(t, h, coach, c.ID, "accept", nil)
	var wo struct {
		Terms workOrderTermsView `json:"terms"`
	}
	if err := json.Unmarshal(room()["work_order"], &wo); err != nil || wo.Terms.AmountYen != 350 {
		t.Fatalf("work order after accept: %+v %v", wo, err)
	}
	var count int
	queryRowArgs(t, `SELECT count(*) FROM coach_work_orders WHERE consultation_id=$1`, []any{c.ID}, &count)
	if count != 1 {
		t.Fatalf("work orders %d", count)
	}
	// 本体 #1007 D4・#1018・#1501：書き留める版は現行版（14）で、保存される委託内容はスタンダード表記（旧「1回プラン」を含まない）。
	var version int
	var saved string
	queryRowArgs(t, `SELECT terms_version, terms::text FROM coach_work_orders WHERE consultation_id=$1`, []any{c.ID}, &version, &saved)
	if version != 14 || !strings.Contains(saved, "スタンダードの追加質問") || strings.Contains(saved, "1回プラン") || strings.Contains(saved, "補足") {
		t.Fatalf("saved work order version %d terms %s", version, saved)
	}
	assertWorkOrderDelivered(t, h, coach, "consultation_id", c.ID, "/coach/requests/"+root+"#work-order", "追加質問が届きました")
	if !strings.Contains(string(room()["work_order"]), `"delivered_at"`) {
		t.Fatalf("room work order has no delivered_at")
	}
}

// お知らせ(ベル)を切っているコーチにも、取引条件の通知は届ける(法律上の明示なので設定に従わない)。
func TestWorkOrderDeliveredEvenWhenNotificationsOff(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripeConfig(t, nil)
	admin := adminToken(t, h)
	_, coach := onDutyCoach(t, h, admin)
	_, owner := demoRequester(t, h, admin)
	for _, category := range []string{"review", "coaching"} {
		if rec := doJSON(t, h, http.MethodPut, "/v1/me/notification-settings/"+category, coach, map[string]any{"in_app": false, "push": false}); rec.Code != 200 && rec.Code != 204 {
			t.Fatalf("setting %s %d %s", category, rec.Code, rec.Body.String())
		}
	}
	request := cardReview(t, h, owner)
	assertWorkOrderDelivered(t, h, coach, "review_request_id", request, "/coach/requests/"+request+"#work-order", "スタンダードの依頼が届きました")
}

func checkTermsText(t *testing.T, got string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !strings.Contains(got, part) {
			t.Fatalf("%q missing %q", got, part)
		}
	}
}

func checkDomesticDates(t *testing.T, text string, deadline time.Time) {
	t.Helper()
	d := deadline.In(jst.Zone)
	normal := time.Date(d.Year(), d.Month()+1, 15, 0, 0, 0, 0, jst.Zone)
	checkTermsText(t, text, normal.Format("2006年1月2日"), normal.AddDate(0, 1, 0).Format("2006年1月2日"), "¥3,000未満", "繰越1回まで")
}

func readReviewTerms(t *testing.T, h http.Handler, coach, id string) workOrderTermsView {
	t.Helper()
	r := doJSON(t, h, "GET", "/v1/coach/requests/"+id, coach, nil)
	var view struct {
		Order struct {
			Version int                `json:"terms_version"`
			Terms   workOrderTermsView `json:"terms"`
		} `json:"work_order"`
	}
	if err := json.Unmarshal(r.Body.Bytes(), &view); err != nil || r.Code != 200 || view.Order.Version != 14 || len(view.Order.Terms.Items) < 8 {
		t.Fatalf("work order: %d %s", r.Code, r.Body)
	}
	return view.Order.Terms
}

func TestWorkOrderUSDStandard(t *testing.T) {
	x := usdStandardFixture(t, "GB", 5005)
	x.complete(t, map[string]any{"country": "US", "state": "KY"})
	terms := readReviewTerms(t, x.h, x.coachTok, x.orderID)
	checkTermsText(t, terms.Items[2].Value, "330 Japanese characters", "170 English words")
	checkTermsText(t, terms.Items[6].Value, "US$35.04", "list price US$50.05", "70%", "nearest cent", "No deductions")
	checkTermsText(t, terms.Items[7].Value, "in USD")
	if strings.Contains(terms.Items[6].Value, "¥") || terms.AmountYen <= 0 {
		t.Fatal(terms)
	}
}

func TestWorkOrderUSDPremium(t *testing.T) {
	// 10001 × 67.5% rounds to 6751 twice. Rounding the whole order gives 13501.
	x := usdPremiumFixture(t, "GB", 20002, 6750)
	terms := readReviewTerms(t, x.h, x.coachTok, x.orderID)
	checkTermsText(t, terms.Items[2].Value, "2 video", "100 Japanese characters", "50 English words", "2 annotated photos per video")
	checkTermsText(t, terms.Items[6].Value, "US$135.02", "list price US$200.02", "premium reward rate 67.5%", "per unit")
	checkTermsText(t, terms.Items[7].Value, "in USD")
	x.respond(t)
	rows := rewardRows(t, x.orderID)
	if len(rows) != 2 || rows[0].reward+rows[1].reward != 13502 {
		t.Fatalf("rewards %+v", rows)
	}
}

func TestWorkOrderUSDPremiumMissingRate(t *testing.T) {
	logs := captureLogs(t)
	x := usdPremiumFixture(t, "GB", 20000, 0)
	terms := readReviewTerms(t, x.h, x.coachTok, x.orderID)
	fee := terms.Items[6].Value
	checkTermsText(t, fee, "¥", "approx. £", "Wise")
	checkTermsText(t, terms.Items[7].Value, "in USD")
	if strings.Contains(fee, "%") {
		t.Fatal(fee)
	}
	checkTermsText(t, logs.String(), "work_order_usd_fallback reason=rate_unavailable")
}

func TestWorkOrderPremiumFormats(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		fakeCoachingCloudinary(t)
		h, _ := setupStripe(t)
		admin := adminToken(t, h)
		coach, tc := onDutyCoach(t, h, admin)
		setPremiumPrice(t, coach, 8000)
		_, tu := demoRequester(t, h, admin)
		body := premiumBody(t, h, tu, coach, g("race", 1), g("start", 1))
		rec := doJSON(t, h, "POST", "/v1/coaching/requests", tu, body)
		if rec.Code != 201 {
			t.Fatal(rec.Body)
		}
		id := decodePremium(t, rec.Body.Bytes()).ID
		if legacy {
			execSQLArgs(t, `UPDATE review_requests SET answer_min_length_version=1 WHERE id=$1`, id)
		}
		authorizeReview(t, h, id, "pi_card_"+uuid.NewString())
		terms := readReviewTerms(t, h, tc, id)
		work := terms.Items[2].Value
		checkTermsText(t, work, "プレミアム", "動画2本")
		checkTermsText(t, terms.Items[6].Value, "¥5600", "¥8000", "70%")
		if legacy {
			checkTermsText(t, work, "2グループ", "200文字", "100語", "まとめ", "100文字", "50語")
			if strings.Contains(work, "注釈写真") {
				t.Fatal(work)
			}
		} else {
			checkTermsText(t, work, "動画ごとの回答", "100文字", "50語", "注釈写真は動画ごとに2枚まで")
		}
	}
}

func TestWorkOrderResubmission(t *testing.T) {
	for _, foreign := range []bool{false, true} {
		fakeCoachingCloudinary(t)
		h, _ := setupCoachChoice(t)
		admin := adminToken(t, h)
		var coach uuid.UUID
		var tc, tu, id string
		if foreign {
			coach, tc, tu, id = assignedForeignReview(t, h, admin)
		} else {
			coach, tc = onDutyCoach(t, h, admin)
			_, tu = demoRequester(t, h, admin)
			id = chosenReview(t, h, tu, coach.String(), "card")
			payChosenReview(t, h, id, "card")
		}
		original := readReviewTerms(t, h, tc, id)
		if foreign {
			checkTermsText(t, original.Items[6].Value, "70%", "rounded down", "pre-discount", "tax included", "Wise")
			checkTermsText(t, original.Items[4].Value, "this request screen")
		}
		if rec := doJSON(t, h, "PUT", "/v1/me/notification-settings/review", tc, map[string]bool{"in_app": false, "push": false}); rec.Code != 200 {
			t.Fatal(rec.Body)
		}
		askInfo(t, h, tc, id, map[string]any{"body": infoQuestion}, 200)
		if r := doJSON(t, h, "POST", "/v1/coaching/requests/"+id+"/resubmit", tu, map[string]string{"question": "スタートから30mまでです"}); r.Code != 200 {
			t.Fatal(r.Body)
		}
		var body, url string
		var deadline time.Time
		queryRowArgs(t, `SELECT n.body,n.url,r.due_at FROM notifications n JOIN review_requests r ON r.id=n.review_request_id WHERE n.review_request_id=$1 AND n.recipient_id=$2 AND n.kind='review_resubmitted_after_accept'`, []any{id, coach}, &body, &url, &deadline)
		d := deadline.In(jst.Zone)
		if foreign {
			due := time.Date(d.Year(), d.Month()+1, 15, 0, 0, 0, 0, jst.Zone)
			if limit := d.AddDate(0, 0, 30); limit.Before(due) {
				due = limit
			}
			checkTermsText(t, body, d.Format("2006-01-02 15:04 JST"), "Payment no later than "+due.Format("2006-01-02"))
		} else {
			checkTermsText(t, body, d.Format("2006年1月2日 15:04"))
			checkDomesticDates(t, body, d)
		}
		if url != "/coach/requests/"+id+"#work-order" || !reflect.DeepEqual(original, readReviewTerms(t, h, tc, id)) {
			t.Fatal(url, body)
		}
		if n := scalar(t, `SELECT count(*) FROM coach_work_order_deliveries d JOIN coach_work_orders w ON w.id=d.work_order_id WHERE w.review_request_id=$1`, id); n != 1 {
			t.Fatal(n)
		}
	}
}
