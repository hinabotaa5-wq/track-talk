package httpx_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/httpx"
)

// acceptedReview は、コーチが引き受けて添削中になった依頼を1つ作る。
func acceptedReview(t *testing.T, h http.Handler, tadmin, tc, tu string) string {
	t.Helper()
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tu, reviewBodyFor(t, h, tu))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create %d %s", rec.Code, rec.Body.String())
	}
	var created reviewRequestView
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	offers := coachRequests(t, h, tc).Reviewing
	if len(offers) == 0 {
		t.Fatal("no offer")
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coach/requests/"+offers[0].ID+"/start", tc, nil); rec.Code != http.StatusOK {
		t.Fatalf("accept %d %s", rec.Code, rec.Body.String())
	}
	return created.ID
}

// demoRequester は、生まれた年月を登録してスタンダードの申込みを開けた利用者を作る。
// 3つ目の引数（運営のトークン）はデモコード発行に使っていた名残で、いまは使わない（本体 #1546）。
func demoRequester(t *testing.T, h http.Handler, _ string) (uuid.UUID, string) {
	t.Helper()
	id := uuid.New()
	tu := token(t, id)
	if rec := doJSON(t, h, http.MethodGet, "/v1/me", tu, nil); rec.Code != http.StatusOK {
		t.Fatalf("me %d", rec.Code)
	}
	acceptPurchaseConsents(t, h, tu)
	// 撤去したデモ参加フラグの代わりに、テストだけのゲートで申込みを開ける（本体 #1546）。
	httpx.OpenCoachingForTest(id)
	if rec := doJSON(t, h, http.MethodPut, "/v1/me/birth-month", tu, map[string]any{"birth_month": "1995-04"}); rec.Code != http.StatusOK {
		t.Fatalf("birth month %d", rec.Code)
	}
	return id, tu
}

// longJP は文字数下限（本体 #1924）を満たす日本語の本文を作る。
func longJP(prefix string, n int) string {
	body := prefix
	for len([]rune(body)) < n {
		body += "接地は体の真下に置き、腰の位置を高く保ちながら、腕振りと脚の切り替えを合わせて前に進みましょう。"
	}
	return string([]rune(body)[:n])
}

func responseBody() map[string]any {
	return map[string]any{
		"good_point": longJP("1台目までの8歩が安定しています。", 120),
		"fix_points": []string{longJP("踏切が近いので、半足ぶん手前で踏み切りましょう。", 160), " ", "抜き脚の膝を高く"},
		"drill":      longJP("ミニハードル5台を1.5m間隔で並べて、3セット行いましょう。", 120),
		"hitokoto":   longJP("次は抜き脚だけ意識してみましょう。", 120),
	}
}

// legacyResponseBody は、2026-11-25 の型（本体 #1013）の旧 Web が送る形。キュー・成功の目安・次に撮る動画も入る。
func legacyResponseBody() map[string]any {
	body := responseBody()
	body["cue"] = "地面を真下に押す"
	body["success_criteria"] = "接地の瞬間に膝が足首の真上にそろって見える"
	body["next_video"] = "真横・5m離れて、1台目から3台目まで"
	return body
}

func TestReviewResponseFlow(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setupConfig(t, func(cfg *config.Config) { cfg.CoachingTickSecret = "tick-secret" })
	tadmin := adminToken(t, h)
	_, tc := onDutyCoach(t, h, tadmin)
	_, tother := onDutyCoach(t, h, tadmin)
	_, tu := demoRequester(t, h, tadmin)
	id := acceptedReview(t, h, tadmin, tc, tu)

	// 連絡先らしき文字列があると止める。
	bad := responseBody()
	bad["good_point"] = "続きは coach@example.com に送ります"
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", tc, bad)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"good_point"`) {
		t.Fatalf("contact %d %s", rec.Code, rec.Body.String())
	}
	bad = responseBody()
	bad["fix_points"] = []string{"a", "b", "c"}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", tc, bad); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("3 fixes %d", rec.Code)
	}
	// コーチなら明日から何をするか（hitokoto）が無い・空・長すぎ・連絡先らしき内容だと止める（本体 #1067）。
	bad = responseBody()
	delete(bad, "hitokoto")
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", tc, bad); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"hitokoto"`) {
		t.Fatalf("missing hitokoto %d %s", rec.Code, rec.Body.String())
	}
	bad = responseBody()
	bad["hitokoto"] = "   "
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", tc, bad); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"hitokoto"`) {
		t.Fatalf("empty hitokoto %d %s", rec.Code, rec.Body.String())
	}
	bad = responseBody()
	bad["hitokoto"] = strings.Repeat("あ", 1001)
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", tc, bad); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"hitokoto"`) {
		t.Fatalf("long hitokoto %d %s", rec.Code, rec.Body.String())
	}
	bad = responseBody()
	bad["hitokoto"] = "続きは coach@example.com に送ります"
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", tc, bad); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"hitokoto"`) {
		t.Fatalf("hitokoto contact %d %s", rec.Code, rec.Body.String())
	}
	// 引き受けていないコーチは返答できない。
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", tother, responseBody()); rec.Code != http.StatusConflict {
		t.Fatalf("other coach %d", rec.Code)
	}
	// 返答の前は★をつけられない。
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/rating", tu, map[string]any{"stars": 4}); rec.Code != http.StatusConflict {
		t.Fatalf("rate before response %d", rec.Code)
	}

	rec = doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", tc, responseBody())
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"returned"`) {
		t.Fatalf("response %d %s", rec.Code, rec.Body.String())
	}
	// 改善点2つ（空の3つ目は捨てる）でも保存できる。
	var saved map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &saved); err != nil {
		t.Fatalf("response json %v", err)
	}
	resp, _ := saved["response"].(map[string]any)
	fixes, _ := resp["fix_points"].([]any)
	if len(fixes) != 2 {
		t.Fatalf("fix_points len %d, want 2 (%s)", len(fixes), rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", tc, responseBody()); rec.Code != http.StatusConflict {
		t.Fatalf("second response %d", rec.Code)
	}
	rec = doJSON(t, h, http.MethodGet, "/v1/coaching/requests/"+id, tu, nil)
	body := rec.Body.String()
	if !strings.Contains(body, `"status":"returned"`) || !strings.Contains(body, "抜き脚の膝を高く") || strings.Contains(body, `" "`) {
		t.Fatalf("requester view %s", body)
	}
	if !strings.Contains(body, `"hitokoto":"次は抜き脚だけ意識してみましょう`) {
		t.Fatalf("requester hitokoto %s", body)
	}
	// 返答と一緒にコーチのプロフィールが届く。
	if !strings.Contains(body, `"best_record":"100m 10秒95（2025年）"`) || !strings.Contains(body, `"achievements":"インターハイ 100m 準決勝"`) {
		t.Fatalf("coach profile %s", body)
	}
	foundReturned := false
	for _, note := range coachingNotifications(t, h, tu) {
		if note.Kind == "review_returned" {
			foundReturned = true
		}
	}
	if !foundReturned {
		t.Fatal("no returned coaching notification")
	}

	// ★は1〜5でつけ直せる。
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/rating", tu, map[string]any{"stars": 6}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("stars 6 %d", rec.Code)
	}
	doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/rating", tu, map[string]any{"stars": 3})
	rec = doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/rating", tu, map[string]any{"stars": 4})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"stars":4`) {
		t.Fatalf("stars %d %s", rec.Code, rec.Body.String())
	}
	if body := doJSON(t, h, http.MethodGet, "/v1/coach/me", tc, nil).Body.String(); !strings.Contains(body, `"rating":{"average":4,"count":1,"paused":false}`) {
		t.Fatalf("coach rating %s", body)
	}

	// 返却後の無料の確認質問（本体 #1181）は #1883 で新規受付を廃止した。
	// 詳細に clarify_available は出ず、新規質問は誰が送っても 404 になる。
	if strings.Contains(doJSON(t, h, http.MethodGet, "/v1/coaching/requests/"+id, tu, nil).Body.String(), `"clarify_available"`) {
		t.Fatal("clarify_available should be removed")
	}
	for _, sender := range []string{tu, tc, tother} {
		if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/clarify", sender, map[string]any{"body": "質問"}); rec.Code != http.StatusNotFound {
			t.Fatalf("new clarify %d %s", rec.Code, rec.Body.String())
		}
	}
	if got := reviewStatus(t, h, tu, id); got != "returned" {
		t.Fatalf("status after removed clarify %s", got)
	}
	// 既存の確認質問が来る前は補足を返せない。
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/clarification", tc, map[string]any{"clarification": "補足"}); rec.Code != http.StatusConflict {
		t.Fatalf("clarification before clarify %d %s", rec.Code, rec.Body.String())
	}
	// 廃止前に質問済みの既存分（clarifying）は、過去の質問を表示したまま補足を受け付ける。
	question := strings.Repeat("ド", 499) + "？"
	seedExistingClarify(t, id, question)
	body = doJSON(t, h, http.MethodGet, "/v1/coaching/requests/"+id, tu, nil).Body.String()
	if !strings.Contains(body, `"status":"clarifying"`) || !strings.Contains(body, question) ||
		!strings.Contains(body, `"clarify_reason":null`) || strings.Contains(body, `"clarify_available"`) {
		t.Fatalf("existing clarify %s", body)
	}
	var stored string
	queryRowArgs(t, `SELECT clarify_body FROM review_responses WHERE request_id=$1`, []any{id}, &stored)
	if stored != question {
		t.Fatalf("stored clarify body %q", stored)
	}
	// 新規質問の通知はもう作られない。
	for _, note := range coachingNotifications(t, h, tc) {
		if note.Kind == "review_clarify" {
			t.Fatal("clarify notification should not be created")
		}
	}
	// コーチの対応中一覧に、補足待ちとして出る。
	reviewing := coachRequests(t, h, tc).Reviewing
	if len(reviewing) != 1 || reviewing[0].Status != "clarifying" {
		t.Fatalf("coach reviewing %+v", reviewing)
	}
	// 補足待ちのあいだも★はつけ直せる（感想・評価の併用は従来どおり）。
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/rating", tu, map[string]any{"stars": 4}); rec.Code != http.StatusOK {
		t.Fatalf("rate while clarifying %d", rec.Code)
	}
	// T4：空・1001字・連絡先は不可。担当外のコーチと依頼者本人は返せない。
	for _, bad := range []string{"", strings.Repeat("あ", 1001), "動画は youtube.com で"} {
		if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/clarification", tc, map[string]any{"clarification": bad}); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"clarification"`) {
			t.Fatalf("bad clarification %d %s", rec.Code, rec.Body.String())
		}
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/clarification", tother, map[string]any{"clarification": "担当外"}); rec.Code != http.StatusConflict {
		t.Fatalf("other coach clarification %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/clarification", tu, map[string]any{"clarification": "本人"}); rec.Code != http.StatusForbidden {
		t.Fatalf("requester clarification %d %s", rec.Code, rec.Body.String())
	}
	answer := strings.Repeat("抜", 999) + "。"
	rec = doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/clarification", tc, map[string]any{"clarification": answer})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"returned"`) || !strings.Contains(rec.Body.String(), answer) {
		t.Fatalf("clarification %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/clarification", tc, map[string]any{"clarification": "もう一度"}); rec.Code != http.StatusConflict {
		t.Fatalf("second clarification %d", rec.Code)
	}
	body = doJSON(t, h, http.MethodGet, "/v1/coaching/requests/"+id, tu, nil).Body.String()
	if !strings.Contains(body, answer) || !strings.Contains(body, question) || strings.Contains(body, `"clarify_available"`) {
		t.Fatalf("clarification not shown %s", body)
	}
	foundClarified := false
	for _, note := range coachingNotifications(t, h, tu) {
		if note.Kind == "review_clarified" {
			foundClarified = true
		}
	}
	if !foundClarified {
		t.Fatal("no clarified notification")
	}
	if reviewing := coachRequests(t, h, tc).Reviewing; len(reviewing) != 0 {
		t.Fatalf("coach reviewing after clarification %+v", reviewing)
	}

	// T5：廃止前に保存された理由付きのやりとりも、双方の詳細画面で読める。
	execSQLArgs(t, `UPDATE review_responses SET clarify_reason='drill', clarify_body='ドリルの確認', clarify_requested_at=now(), clarification='抜き脚だけを意識', clarified_at=now() WHERE request_id=$1`, id)
	for _, viewer := range []struct{ path, token string }{
		{"/v1/coaching/requests/" + id, tu},
		{"/v1/coach/requests/" + id, tc},
	} {
		rec := doJSON(t, h, http.MethodGet, viewer.path, viewer.token, nil)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "ドリルの確認") || !strings.Contains(rec.Body.String(), "抜き脚だけを意識") || !strings.Contains(rec.Body.String(), `"clarify_reason":"drill"`) {
			t.Fatalf("historical clarification %d %s", rec.Code, rec.Body.String())
		}
	}

	// 7日たつと「役に立ちましたか」を一度だけ聞く。
	execSQLArgs(t, `UPDATE review_requests SET returned_at = now() - interval '8 days' WHERE id = $1`, id)
	if rec := tick(t, h, "tick-secret"); !strings.Contains(rec.Body.String(), `"helpful_ask":1`) {
		t.Fatalf("tick %s", rec.Body.String())
	}
	if rec := tick(t, h, "tick-secret"); !strings.Contains(rec.Body.String(), `"helpful_ask":0`) {
		t.Fatalf("tick again %s", rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/helpful", tu, map[string]any{"helpful": "maybe"}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad helpful %d", rec.Code)
	}
	rec = doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/helpful", tu, map[string]any{"helpful": "yes"})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"helpful":"yes"`) || !strings.Contains(rec.Body.String(), `"helpful_asked":true`) {
		t.Fatalf("helpful %d %s", rec.Code, rec.Body.String())
	}
}

func TestReviewResponseReportAndProbation(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setup(t)
	tadmin := adminToken(t, h)
	coach, tc := onDutyCoach(t, h, tadmin)
	requester, tu := demoRequester(t, h, tadmin)
	id := acceptedReview(t, h, tadmin, tc, tu)
	assertReported := func(want bool) {
		t.Helper()
		rec := doJSON(t, h, http.MethodGet, "/v1/coaching/requests/"+id, tu, nil)
		var detail struct {
			Reported *bool `json:"response_reported"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
			t.Fatal(err)
		}
		if rec.Code != http.StatusOK || detail.Reported == nil || *detail.Reported != want {
			t.Fatalf("response_reported want %v: %d %s", want, rec.Code, rec.Body.String())
		}
	}
	// 返答がない依頼もキーを返す。
	assertReported(false)
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", tc, responseBody()); rec.Code != http.StatusOK {
		t.Fatalf("response %d", rec.Code)
	}
	assertReported(false)
	// 保護者の通報は DB 制約でも message/consultation に限られる。
	// 実際に許可される種別で、同じ reporter/target の本人・保護者を区別する。
	execSQLArgs(t, `INSERT INTO reports (id, reporter_id, by_guardian, target_type, target_id, reason, detail)
		VALUES ($1, $2, true, 'coaching_message', $3, 'harassment', '')`, uuid.New(), requester, id)
	q := db.New(openPool(t))
	for _, guardian := range []bool{false, true} {
		exists, err := q.ReportExists(context.Background(), db.ReportExistsParams{
			ReporterID: requester,
			ByGuardian: guardian,
			TargetType: "coaching_message",
			TargetID:   uuid.MustParse(id),
		})
		if err != nil || exists != guardian {
			t.Fatalf("guardian=%v ReportExists=%v err=%v", guardian, exists, err)
		}
	}
	assertReported(false)

	for reason, detail := range map[string]string{"invalid": "", "child_safety": strings.Repeat("あ", 501)} {
		if r := doJSON(t, h, "POST", "/v1/reports", tu, map[string]any{"target_type": "review_response", "target_id": id, "reason": reason, "detail": detail}); r.Code != 422 {
			t.Fatal(r.Body.String())
		}
	}
	coachNotices := func() int {
		var n int
		queryRowArgs(t, "SELECT count(*) FROM notifications WHERE recipient_id=$1", []any{coach}, &n)
		return n
	}
	before := coachNotices()
	report := map[string]any{"target_type": "review_response", "target_id": id, "reason": "off_platform_contact", "detail": "SNSのDMが届いた"}
	// 通報できるのは依頼した本人だけ。
	if rec := doJSON(t, h, http.MethodPost, "/v1/reports", token(t, uuid.New()), report); rec.Code != http.StatusNotFound {
		t.Fatalf("other report %d", rec.Code)
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/reports", tu, report); rec.Code != http.StatusCreated {
		t.Fatalf("report %d %s", rec.Code, rec.Body.String())
	}
	assertReported(true)
	if rec := doJSON(t, h, http.MethodPost, "/v1/reports", tu, report); rec.Code != http.StatusConflict {
		t.Fatalf("duplicate report %d %s", rec.Code, rec.Body.String())
	}
	var count int
	queryRowArgs(t, `SELECT count(*) FROM reports WHERE reporter_id=$1 AND target_type='review_response' AND target_id=$2`, []any{requester, id}, &count)
	if count != 1 {
		t.Fatalf("report count %d, want 1", count)
	}
	assertReported(true)
	rec := doJSON(t, h, http.MethodGet, "/v1/admin/reports", tadmin, nil)
	if before != coachNotices() || !strings.Contains(rec.Body.String(), "off_platform_contact") || !strings.Contains(rec.Body.String(), "SNSのDMが届いた") {
		t.Fatal(rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"target_type":"review_response"`) || !strings.Contains(rec.Body.String(), "1台目までの8歩") {
		t.Fatalf("admin reports %s", rec.Body.String())
	}

	rec = doJSON(t, h, http.MethodGet, "/v1/admin/coaching/probation", tadmin, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), coach.String()) || !strings.Contains(rec.Body.String(), `"nth":1`) {
		t.Fatalf("probation %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodGet, "/v1/admin/coaching/probation", tu, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("probation non-admin %d", rec.Code)
	}

	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/responses/"+id+"/hide", tadmin, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("hide %d", rec.Code)
	}
	body := doJSON(t, h, http.MethodGet, "/v1/coaching/requests/"+id, tu, nil).Body.String()
	if !strings.Contains(body, `"hidden":true`) || strings.Contains(body, "1台目までの8歩") {
		t.Fatalf("hidden response shown %s", body)
	}
}

// 本体 #1545：試用期間は各コーチの最初の10本。11本目以降は出ず、コーチごとに独立して数える。
func TestProbationFirstTenPerCoach(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setup(t)
	tadmin := adminToken(t, h)
	coachA, ta := onDutyCoach(t, h, tadmin)
	_, tu := demoRequester(t, h, tadmin)
	first := acceptedReview(t, h, tadmin, ta, tu)
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+first+"/response", ta, responseBody()); rec.Code != http.StatusOK {
		t.Fatalf("response %d %s", rec.Code, rec.Body.String())
	}
	// 同じコーチの返却済み依頼をあと11本足し、合計12本にする。作成時刻をずらして順番を決める。
	nthByID := map[string]int{first: 1}
	for i := 2; i <= 12; i++ {
		copied := uuid.New()
		execSQLArgs(t, `INSERT INTO review_requests (id, requester_id, tier, event, focus, video_public_id, status, due_at, coach_id)
			SELECT $1::uuid, requester_id, tier, event, focus, video_public_id || $1::text, 'returned', due_at, coach_id FROM review_requests WHERE id = $2`, copied, first)
		execSQLArgs(t, `INSERT INTO review_responses (request_id, coach_id, good_point, fix_points, drill, created_at)
			SELECT $1, coach_id, good_point, fix_points, drill, created_at + make_interval(mins => $3) FROM review_responses WHERE request_id = $2`, copied, first, i)
		nthByID[copied.String()] = i
	}
	// 別のコーチの1本目は、A の本数と関係なく1本目として入る。
	coachB, tb := onDutyCoach(t, h, tadmin)
	_, tu2 := demoRequester(t, h, tadmin)
	other := acceptedReview(t, h, tadmin, tb, tu2)
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+other+"/response", tb, responseBody()); rec.Code != http.StatusOK {
		t.Fatalf("response B %d %s", rec.Code, rec.Body.String())
	}

	rec := doJSON(t, h, http.MethodGet, "/v1/admin/coaching/probation", tadmin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("probation %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Responses []struct {
			RequestID string `json:"request_id"`
			CoachID   string `json:"coach_id"`
			Nth       int    `json:"nth"`
		} `json:"responses"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	gotA := map[int]bool{}
	gotB := 0
	for _, r := range out.Responses {
		switch r.CoachID {
		case coachA.String():
			if want, ok := nthByID[r.RequestID]; !ok || want != r.Nth {
				t.Fatalf("coach A row %s nth=%d want %d", r.RequestID, r.Nth, want)
			}
			if r.Nth > 10 {
				t.Fatalf("coach A nth %d listed", r.Nth)
			}
			gotA[r.Nth] = true
		case coachB.String():
			if r.RequestID != other || r.Nth != 1 {
				t.Fatalf("coach B row %s nth=%d", r.RequestID, r.Nth)
			}
			gotB++
		}
	}
	if len(gotA) != 10 {
		t.Fatalf("coach A rows %v, want nth 1..10", gotA)
	}
	for n := 1; n <= 10; n++ {
		if !gotA[n] {
			t.Fatalf("coach A nth %d missing", n)
		}
	}
	if gotB != 1 {
		t.Fatalf("coach B rows %d, want 1", gotB)
	}
	if rec := doJSON(t, h, http.MethodGet, "/v1/admin/coaching/probation", tu, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("probation non-admin %d", rec.Code)
	}
}

func TestLowRatedCoachNotExcluded(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setupConfig(t, func(cfg *config.Config) { cfg.CoachingTickSecret = "tick-secret" })
	tadmin := adminToken(t, h)
	aID, ta := onDutyCoach(t, h, tadmin)
	if rec := doJSON(t, h, http.MethodPatch, "/v1/coach/me", ta, map[string]any{"daily_cap": 10}); rec.Code != http.StatusOK {
		t.Fatalf("daily cap %d", rec.Code)
	}

	// ★1 を5件受けても除外されない（評価制度は廃止）。
	_, tu1 := demoRequester(t, h, tadmin)
	id := acceptedReview(t, h, tadmin, ta, tu1)
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", ta, responseBody()); rec.Code != http.StatusOK {
		t.Fatalf("response %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/rating", tu1, map[string]any{"stars": 1}); rec.Code != http.StatusOK {
		t.Fatalf("rating %d", rec.Code)
	}
	// 同じような返却済みの依頼をあと4件足し、★1 を合わせて5件にする。
	for i := 0; i < 4; i++ {
		copied := uuid.New()
		execSQLArgs(t, `INSERT INTO review_requests (id, requester_id, tier, event, focus, video_public_id, status, due_at, coach_id)
			SELECT $1::uuid, requester_id, tier, event, focus, video_public_id || $1::text, 'returned', due_at, coach_id FROM review_requests WHERE id = $2`, copied, id)
		execSQLArgs(t, `INSERT INTO review_responses (request_id, coach_id, good_point, fix_points, drill)
			SELECT $1, coach_id, good_point, fix_points, drill FROM review_responses WHERE request_id = $2`, copied, id)
		execSQLArgs(t, `INSERT INTO review_ratings (request_id, stars, rated_at) VALUES ($1, 1, now())`, copied)
	}
	// /v1/coach/me の paused は評価内容にかかわらず false（形状は維持）。
	if body := doJSON(t, h, http.MethodGet, "/v1/coach/me", ta, nil).Body.String(); !strings.Contains(body, `"paused":false`) {
		t.Fatalf("paused %s", body)
	}

	// 候補に残り、稼働数に数えられる。
	_, tu := demoRequester(t, h, tadmin)
	if body := doJSON(t, h, http.MethodGet, "/v1/coaching/nominees?event=100m", tu, nil).Body.String(); !strings.Contains(body, aID.String()) {
		t.Fatalf("nominees %s", body)
	}
	if body := doJSON(t, h, http.MethodGet, "/v1/coaching/estimate?tier=coach&event=100m", tu, nil).Body.String(); !strings.Contains(body, `"coaches_on_duty":true`) {
		t.Fatalf("estimate %s", body)
	}
	// 低評価のコーチを指名しても、評価を理由に拒否されない。
	nominated := reviewBodyFor(t, h, tu)
	nominated["requested_coach_id"] = aID.String()
	rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tu, nominated)
	var created reviewRequestView
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create %d %s", rec.Code, rec.Body.String())
	}

	// 運営の一覧の rating_paused も常に false。reset-rating 自体は残り、待っていた依頼を回せる。
	if body := doJSON(t, h, http.MethodGet, "/v1/admin/coach-applications?status=approved", tadmin, nil).Body.String(); !strings.Contains(body, `"rating_paused":false`) {
		t.Fatalf("admin list %s", body)
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/coaches/"+uuid.NewString()+"/reset-rating", tadmin, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("reset unknown %d", rec.Code)
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/coaches/"+aID.String()+"/reset-rating", ta, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("reset by coach %d", rec.Code)
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/coaches/"+aID.String()+"/reset-rating", tadmin, nil); rec.Code != http.StatusOK {
		t.Fatalf("reset %d %s", rec.Code, rec.Body.String())
	}
	if offers := coachRequests(t, h, ta).Reviewing; len(offers) != 1 || offers[0].ID != created.ID {
		t.Fatalf("offers after reset %+v", offers)
	}
}

// Keep authorization probes separate from the long happy-path flow so rate limits
// cannot mask either the authorization checks or the legitimate coach operations.
func TestReviewAuthorization(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setupConfig(t, nil)
	tadmin := adminToken(t, h)
	_, tc := onDutyCoach(t, h, tadmin)
	_, tother := onDutyCoach(t, h, tadmin)
	_, tu := demoRequester(t, h, tadmin)
	id := acceptedReview(t, h, tadmin, tc, tu)
	// These routes must reject unauthenticated callers before inspecting request data.
	for _, route := range []struct{ method, path string }{
		{http.MethodGet, "/v1/coach/requests"},
		{http.MethodGet, "/v1/coach/requests/" + id},
		{http.MethodPost, "/v1/coaching/requests/" + id + "/response"},
		{http.MethodPost, "/v1/coach/requests/" + id + "/start"},
		{http.MethodPost, "/v1/coach/requests/" + id + "/withdraw"},
	} {
		if rec := doJSON(t, h, route.method, route.path, "", nil); rec.Code != http.StatusUnauthorized {
			t.Fatalf("unauthenticated %s: %d", route.path, rec.Code)
		}
	}
	for _, unauthorized := range []string{tother, tu} {
		want := http.StatusNotFound
		if unauthorized == tu {
			want = http.StatusForbidden
		}
		if rec := doJSON(t, h, http.MethodGet, "/v1/coach/requests/"+id, unauthorized, nil); rec.Code != want {
			t.Fatalf("unauthorized request read %d %s", rec.Code, rec.Body.String())
		}
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", tu, responseBody()); rec.Code != http.StatusForbidden {
		t.Fatalf("requester submits response %d", rec.Code)
	}

	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", tc, responseBody()); rec.Code != http.StatusOK {
		t.Fatalf("coach response %d %s", rec.Code, rec.Body.String())
	}
}

// Approval must be checked on every request, even when an assignment still
// belongs to the caller and their authentication token remains valid.
func TestReviewRevokedCoachAuthorization(t *testing.T) {
	for _, operation := range []string{"list_offer", "list_review", "read", "response", "decline"} {
		t.Run(operation, func(t *testing.T) {
			fakeCoachingCloudinary(t)
			h := setup(t)
			tadmin := adminToken(t, h)
			coach, tc := onDutyCoach(t, h, tadmin)
			_, tu := demoRequester(t, h, tadmin)
			rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tu, reviewBodyFor(t, h, tu))
			if rec.Code != http.StatusCreated {
				t.Fatalf("create %d %s", rec.Code, rec.Body.String())
			}
			offers := coachRequests(t, h, tc).Reviewing
			if len(offers) != 1 {
				t.Fatalf("offers %+v", offers)
			}
			offer := offers[0]
			id := offer.ID
			if operation != "list_offer" && operation != "decline" {
				if rec := doJSON(t, h, http.MethodPost, "/v1/coach/requests/"+offer.ID+"/start", tc, nil); rec.Code != http.StatusOK {
					t.Fatalf("accept %d %s", rec.Code, rec.Body.String())
				}
			}
			execSQLArgs(t, `UPDATE coach_profiles SET status = 'suspended', on_duty = false WHERE profile_id = $1`, coach)
			before := reviewStatus(t, h, tu, id)
			method, path := http.MethodGet, "/v1/coach/requests"
			var body any
			switch operation {
			case "read":
				path += "/" + id
			case "response":
				method, path, body = http.MethodPost, "/v1/coaching/requests/"+id+"/response", responseBody()
			case "decline":
				method, path = http.MethodPost, "/v1/coach/requests/"+offer.ID+"/withdraw"
			}
			rec = doJSON(t, h, method, path, tc, body)
			if rec.Code != http.StatusForbidden {
				t.Errorf("suspended coach: got %d, want 403", rec.Code)
			}
			if after := reviewStatus(t, h, tu, id); after != before {
				t.Errorf("suspended coach changed request: %s -> %s", before, after)
			}
		})
	}
}

// TestReviewResponseFormV3 は、回答の型の4項目化（本体 #1067）を確かめる。
// 必須は良い点・改善点・ドリル・コーチなら明日から何をするか（hitokoto）の4項目で、キュー・成功の目安・次に撮る動画は任意。
func TestReviewResponseFormV3(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setup(t)
	tadmin := adminToken(t, h)
	_, tc := onDutyCoach(t, h, tadmin)
	type responseView struct {
		Response struct {
			Hitokoto        *string `json:"hitokoto"`
			Cue             *string `json:"cue"`
			SuccessCriteria *string `json:"success_criteria"`
			NextVideo       *string `json:"next_video"`
		} `json:"response"`
	}
	newRequest := func() (string, string) {
		_, tu := demoRequester(t, h, tadmin)
		return acceptedReview(t, h, tadmin, tc, tu), tu
	}
	post := func(id string, body map[string]any) *httptest.ResponseRecorder {
		t.Helper()
		return doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", tc, body)
	}
	// views は、選手・コーチの GET で返る返答を読む。
	views := func(id, tu string) []responseView {
		t.Helper()
		out := []responseView{}
		for _, path := range []struct{ url, tok string }{
			{"/v1/coaching/requests/" + id, tu},
			{"/v1/coach/requests/" + id, tc},
		} {
			rec := doJSON(t, h, http.MethodGet, path.url, path.tok, nil)
			var got responseView
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK {
				t.Fatalf("get %s %d %v %s", path.url, rec.Code, err, rec.Body.String())
			}
			out = append(out, got)
		}
		return out
	}

	id, tu := newRequest()

	// A2: 4項目のいずれかが欠ける・空だと、その項目の名前と新しいラベルつきで validation_error。
	for _, c := range []struct{ field, label string }{
		{"good_point", "良い点"},
		{"fix_points", "改善点"},
		{"drill", "ドリル"},
		{"hitokoto", "コーチなら明日から何をするか"},
	} {
		bad := responseBody()
		delete(bad, c.field)
		rec := post(id, bad)
		body := rec.Body.String()
		if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(body, `"validation_error"`) || !strings.Contains(body, `"`+c.field+`"`) || !strings.Contains(body, c.label+"を入力してください") {
			t.Fatalf("A2 missing %s: %d %s", c.field, rec.Code, body)
		}
		if strings.Contains(body, "直す点") || strings.Contains(body, "ひとこと") {
			t.Fatalf("A2 old label %s: %s", c.field, body)
		}
		bad = responseBody()
		if c.field == "fix_points" {
			bad[c.field] = []string{"   "}
		} else {
			bad[c.field] = "   "
		}
		if rec := post(id, bad); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), c.label+"を入力してください") {
			t.Fatalf("A2 empty %s: %d %s", c.field, rec.Code, rec.Body.String())
		}
	}
	bad := responseBody()
	bad["fix_points"] = []string{"a", "b", "c"}
	if rec := post(id, bad); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "改善点は2つまでです") {
		t.Fatalf("A2 3 fixes %d %s", rec.Code, rec.Body.String())
	}
	bad = responseBody()
	bad["fix_points"] = []string{strings.Repeat("あ", 1001)}
	if rec := post(id, bad); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "改善点は1000文字以内で入力してください") {
		t.Fatalf("A2 long fix %d %s", rec.Code, rec.Body.String())
	}

	// A4: hitokoto が1001字（本体 #1924 で上限1000字）・連絡先らしき文字列だと従来どおり止める。
	bad = responseBody()
	bad["hitokoto"] = strings.Repeat("あ", 1001)
	if rec := post(id, bad); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "コーチなら明日から何をするかは1000文字以内で入力してください") {
		t.Fatalf("A4 long hitokoto %d %s", rec.Code, rec.Body.String())
	}
	bad = responseBody()
	bad["hitokoto"] = "続きは coach@example.com に送ります"
	if rec := post(id, bad); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"hitokoto"`) || !strings.Contains(rec.Body.String(), "連絡先") {
		t.Fatalf("A4 hitokoto contact %d %s", rec.Code, rec.Body.String())
	}
	// 任意の3欄も、値があるときは従来どおり長さ・連絡先を確かめる。
	for _, f := range []string{"cue", "success_criteria", "next_video"} {
		bad := legacyResponseBody()
		bad[f] = strings.Repeat("あ", 301)
		if rec := post(id, bad); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"`+f+`"`) {
			t.Fatalf("A3 long %s: %d %s", f, rec.Code, rec.Body.String())
		}
		bad = legacyResponseBody()
		bad[f] = "続きは coach@example.com に送ります"
		if rec := post(id, bad); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"`+f+`"`) {
			t.Fatalf("A3 contact %s: %d %s", f, rec.Code, rec.Body.String())
		}
	}

	// A1: 4項目だけで送れ、cue・success_criteria・next_video は null で返る。
	rec := post(id, responseBody())
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"returned"`) || !strings.Contains(rec.Body.String(), `"cue":null`) || !strings.Contains(rec.Body.String(), `"success_criteria":null`) || !strings.Contains(rec.Body.String(), `"next_video":null`) {
		t.Fatalf("A1 response %d %s", rec.Code, rec.Body.String())
	}
	for _, got := range views(id, tu) {
		r := got.Response
		if r.Cue != nil || r.SuccessCriteria != nil || r.NextVideo != nil || r.Hitokoto == nil || !strings.HasPrefix(*r.Hitokoto, "次は抜き脚だけ意識してみましょう") {
			t.Fatalf("A1 get %+v", r)
		}
	}
	if n := scalar(t, `SELECT count(*) FROM review_responses WHERE request_id = $1 AND cue IS NULL AND success_criteria IS NULL AND next_video IS NULL`, id); n != 1 {
		t.Fatalf("A1 stored null %d", n)
	}

	// A3: 旧 Web の形（3欄に値あり）は従来どおり保存・返却される。
	id2, tu2 := newRequest()
	full := legacyResponseBody()
	full["next_video"] = strings.Repeat("い", 300)
	if rec := post(id2, full); rec.Code != http.StatusOK {
		t.Fatalf("A3 legacy %d %s", rec.Code, rec.Body.String())
	}
	for _, got := range views(id2, tu2) {
		r := got.Response
		if r.Cue == nil || *r.Cue != "地面を真下に押す" || r.SuccessCriteria == nil || *r.SuccessCriteria != "接地の瞬間に膝が足首の真上にそろって見える" || r.NextVideo == nil || *r.NextVideo != strings.Repeat("い", 300) {
			t.Fatalf("A3 legacy get %+v", r)
		}
	}
	// 運営の試用期間リストにも3欄が入る。
	if body := doJSON(t, h, http.MethodGet, "/v1/admin/coaching/probation", tadmin, nil).Body.String(); !strings.Contains(body, `"cue":"地面を真下に押す"`) || !strings.Contains(body, `"success_criteria":"接地の瞬間に膝が足首の真上にそろって見える"`) || !strings.Contains(body, `"next_video":"`) {
		t.Fatalf("A3 probation %s", body)
	}

	// A3: 3欄を空文字（空白だけを含む）で送ると、null として保存・返却される。
	id3, tu3 := newRequest()
	empty := responseBody()
	empty["cue"], empty["success_criteria"], empty["next_video"] = "", "  ", ""
	if rec := post(id3, empty); rec.Code != http.StatusOK {
		t.Fatalf("A3 empty %d %s", rec.Code, rec.Body.String())
	}
	for _, got := range views(id3, tu3) {
		r := got.Response
		if r.Cue != nil || r.SuccessCriteria != nil || r.NextVideo != nil {
			t.Fatalf("A3 empty get %+v", r)
		}
	}
	if n := scalar(t, `SELECT count(*) FROM review_responses WHERE request_id = $1 AND cue IS NULL AND success_criteria IS NULL AND next_video IS NULL`, id3); n != 1 {
		t.Fatalf("A3 stored null %d", n)
	}

	// 000191 適用前の形の過去の返答（3欄 NULL）も null で返り、エラーにならない。
	_, tu4 := demoRequester(t, h, tadmin)
	old := acceptedReview(t, h, tadmin, tc, tu4)
	execSQLArgs(t, `UPDATE review_requests SET status = 'returned', returned_at = now() WHERE id = $1`, old)
	execSQLArgs(t, `INSERT INTO review_responses (request_id, coach_id, good_point, fix_points, drill, hitokoto)
		SELECT id, coach_id, '良い点', ARRAY['直す点'], 'ドリル', 'ひとこと' FROM review_requests WHERE id = $1`, old)
	for _, got := range views(old, tu4) {
		r := got.Response
		if r.Cue != nil || r.SuccessCriteria != nil || r.NextVideo != nil || r.Hitokoto == nil || *r.Hitokoto != "ひとこと" {
			t.Fatalf("old get %+v", r)
		}
	}
}

// 選手側の依頼詳細の coach に、コーチの SNS・ホームページ（sns_urls）が返却時に入る（本体 #1124）。
// coach を出す条件（返答あり・非表示でない・コーチがいる）は変えない。
func TestReviewCoachSnsUrls(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setup(t)
	tadmin := adminToken(t, h)
	coach, tc := onDutyCoach(t, h, tadmin)
	execSQLArgs(t, `UPDATE coach_profiles SET sns_urls = $2 WHERE profile_id = $1`,
		coach, []string{"https://www.instagram.com/tt_coach_sns/", "https://example-club.jp/lesson", "@tt_coach"})
	_, tu := demoRequester(t, h, tadmin)
	id := acceptedReview(t, h, tadmin, tc, tu)

	detail := func() map[string]any {
		t.Helper()
		rec := doJSON(t, h, http.MethodGet, "/v1/coaching/requests/"+id, tu, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("detail %d %s", rec.Code, rec.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	// 未返却（返答なし）では coach 自体を出さない。
	if out := detail(); out["coach"] != nil {
		t.Fatalf("coach before response %v", out["coach"])
	}

	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", tc, responseBody()); rec.Code != http.StatusOK {
		t.Fatalf("response %d %s", rec.Code, rec.Body.String())
	}
	out := detail()
	c, _ := out["coach"].(map[string]any)
	if c == nil {
		t.Fatalf("coach missing %v", out)
	}
	got, _ := json.Marshal(c["sns_urls"])
	if string(got) != `["https://www.instagram.com/tt_coach_sns/","https://example-club.jp/lesson","@tt_coach"]` {
		t.Fatalf("sns_urls %s", got)
	}

	// ライブ参照：コーチが後から変えれば返却済みの画面にも反映される。空なら空配列（null にしない）。
	execSQLArgs(t, `UPDATE coach_profiles SET sns_urls = '{}' WHERE profile_id = $1`, coach)
	c, _ = detail()["coach"].(map[string]any)
	if got, _ := json.Marshal(c["sns_urls"]); string(got) != `[]` {
		t.Fatalf("empty sns_urls %s", got)
	}

	// コーチ側の依頼詳細には coach（sns_urls）を足さない。
	if body := doJSON(t, h, http.MethodGet, "/v1/coach/requests/"+id, tc, nil).Body.String(); strings.Contains(body, `"sns_urls"`) {
		t.Fatalf("coach view has sns_urls %s", body)
	}

	// 運営が返答を隠すと coach ごと出さない。
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/coaching/responses/"+id+"/hide", tadmin, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("hide %d", rec.Code)
	}
	if out := detail(); out["coach"] != nil {
		t.Fatalf("coach after hide %v", out["coach"])
	}
}

// コーチのプロフィールが無くなった依頼は、返答があっても coach（sns_urls）を出さない。
func TestReviewCoachMissingProfile(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setup(t)
	tadmin := adminToken(t, h)
	coach, tc := onDutyCoach(t, h, tadmin)
	execSQLArgs(t, `UPDATE coach_profiles SET sns_urls = $2 WHERE profile_id = $1`, coach, []string{"https://example-club.jp/"})
	_, tu := demoRequester(t, h, tadmin)
	id := acceptedReview(t, h, tadmin, tc, tu)
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", tc, responseBody()); rec.Code != http.StatusOK {
		t.Fatalf("response %d %s", rec.Code, rec.Body.String())
	}
	execSQLArgs(t, `DELETE FROM coach_profiles WHERE profile_id = $1`, coach)
	rec := doJSON(t, h, http.MethodGet, "/v1/coaching/requests/"+id, tu, nil)
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("detail %d %s", rec.Code, rec.Body.String())
	}
	if out["coach"] != nil || strings.Contains(rec.Body.String(), "example-club.jp") {
		t.Fatalf("coach without profile %s", rec.Body.String())
	}
}

// 本体 #1153：公開先の案内（自分のレッスン・公開 SNS の言及）は送れる。連絡先そのもの（URL・ドメイン・メール・電話・@ID）は
// 公開先の案内文と一緒でも、従来どおり送信できない（警告の線引きだけを変え、ハードブロックは変えない）。
func TestReviewResponsePublicReferralKeepsContactBlock(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setup(t)
	tadmin := adminToken(t, h)
	_, tc := onDutyCoach(t, h, tadmin)
	_, tu := demoRequester(t, h, tadmin)
	id := acceptedReview(t, h, tadmin, tc, tu)
	post := func(body map[string]any) *httptest.ResponseRecorder {
		t.Helper()
		return doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", tc, body)
	}
	for _, c := range []string{"https://instagram.com/coach_tt", "coach.jp", "coach@example.com", "090-1234-5678", "@coach_tt"} {
		bad := responseBody()
		bad["hitokoto"] = "個人レッスンもやっています。" + c
		if rec := post(bad); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"hitokoto"`) {
			t.Fatalf("contact %q: %d %s", c, rec.Code, rec.Body.String())
		}
	}
	ok := responseBody()
	ok["hitokoto"] = "個人レッスンもやっています。Instagramで練習動画を公開しています。プロフィールのリンクを見てください。明日からは、まず接地の瞬間に腰が落ちないよう、短い距離の流しで姿勢を確かめながら、地面を真下へ押す感覚を毎回の練習で繰り返してほしいです"
	if rec := post(ok); rec.Code != http.StatusOK && rec.Code != http.StatusCreated {
		t.Fatalf("public referral %d %s", rec.Code, rec.Body.String())
	}
}
