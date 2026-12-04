package httpx_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// 申込の必須欄「動画の中でどの選手か」（本体 #1175）。T1〜T5 は Issue のテスト項目、T12 は補足2（意味のある文字が1字以上）。

func subjectOf(t *testing.T, raw []byte) any {
	t.Helper()
	var v map[string]any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	value, ok := v["subject_description"]
	if !ok {
		t.Fatalf("subject_description missing: %s", raw)
	}
	return value
}

func TestReviewSubjectDescriptionStandard(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setup(t)
	admin := adminToken(t, h)
	_, coach := onDutyCoach(t, h, admin)
	_, owner := demoRequester(t, h, admin)
	const route = "/v1/coaching/requests"

	// T1・T12：未指定・空・空白だけ・記号だけ・空白と記号だけは 422（fields の subject_description）。
	// T2：101字・連絡先らしき文字列も 422。
	for name, value := range map[string]any{
		"missing": nil, "empty": "", "spaces": "  　 ", "symbols": "！！！", "spaces and symbols": " ・、。!? ",
		"101 chars": strings.Repeat("あ", 101), "contact": "LINE: abc_123 で連絡ください",
	} {
		body := reviewBodyFor(t, h, owner)
		delete(body, "focus")
		body["question"] = "後半に失速します"
		if value == nil {
			delete(body, "subject_description")
		} else {
			body["subject_description"] = value
		}
		rec := doJSON(t, h, http.MethodPost, route, owner, body)
		if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"subject_description"`) {
			t.Fatalf("%s: %d %s", name, rec.Code, rec.Body.String())
		}
	}
	// T3：動画のみ経路（question なし・focus 指定）でも未指定は 422。
	videoOnly := reviewBodyFor(t, h, owner)
	delete(videoOnly, "subject_description")
	if rec := doJSON(t, h, http.MethodPost, route, owner, videoOnly); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"subject_description"`) {
		t.Fatalf("video only: %d %s", rec.Code, rec.Body.String())
	}
	var count int
	queryRowArgs(t, `SELECT count(*) FROM review_requests`, nil, &count)
	if count != 0 {
		t.Fatalf("rejected requests created %d", count)
	}

	// T2・T12：100字ちょうど、記号に囲まれた数字1字は通る。前後の空白は落として保存する。
	for _, value := range []string{strings.Repeat("あ", 100), "！3！"} {
		body := reviewBodyFor(t, h, owner)
		body["subject_description"] = value
		if rec := doJSON(t, h, http.MethodPost, route, owner, body); rec.Code != http.StatusCreated {
			t.Fatalf("%q: %d %s", value, rec.Code, rec.Body.String())
		}
	}

	// T1：正常値は 201 で保存され、依頼者・コーチの両 JSON に返る。
	body := reviewBodyFor(t, h, owner)
	delete(body, "focus")
	body["question"] = "後半に失速します"
	body["subject_description"] = "  3レーン、青いユニフォーム  "
	rec := doJSON(t, h, http.MethodPost, route, owner, body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	const want = "3レーン、青いユニフォーム"
	if got := subjectOf(t, rec.Body.Bytes()); got != want {
		t.Fatalf("created %v", got)
	}
	var created struct{ ID string }
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	var saved string
	queryRowArgs(t, `SELECT subject_description FROM review_requests WHERE id=$1`, []any{created.ID}, &saved)
	if saved != want {
		t.Fatalf("saved %q", saved)
	}
	if got := subjectOf(t, doJSON(t, h, http.MethodGet, route+"/"+created.ID, owner, nil).Body.Bytes()); got != want {
		t.Fatalf("requester detail %v", got)
	}
	coachRec := doJSON(t, h, http.MethodGet, "/v1/coach/requests/"+created.ID, coach, nil)
	if coachRec.Code != http.StatusOK {
		t.Fatalf("coach detail %d %s", coachRec.Code, coachRec.Body.String())
	}
	if got := subjectOf(t, coachRec.Body.Bytes()); got != want {
		t.Fatalf("coach detail %v", got)
	}

	// T5：この欄より前の既存依頼（列が NULL）でも、依頼者・コーチの JSON は壊れず null を返す。
	execSQLArgs(t, `UPDATE review_requests SET subject_description=NULL WHERE id=$1`, created.ID)
	mine := doJSON(t, h, http.MethodGet, route+"/"+created.ID, owner, nil)
	if mine.Code != http.StatusOK || subjectOf(t, mine.Body.Bytes()) != nil {
		t.Fatalf("legacy requester %d %s", mine.Code, mine.Body.String())
	}
	theirs := doJSON(t, h, http.MethodGet, "/v1/coach/requests/"+created.ID, coach, nil)
	if theirs.Code != http.StatusOK || subjectOf(t, theirs.Body.Bytes()) != nil {
		t.Fatalf("legacy coach %d %s", theirs.Code, theirs.Body.String())
	}
}

func TestReviewSubjectDescriptionPremium(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	coach, tc := onDutyCoach(t, h, admin)
	setPremiumPrice(t, coach, 8000)
	_, tu := demoRequester(t, h, admin)

	// T4：6本のうち1本だけ未入力なら 422 で該当動画のキー。レース以外（練習・その他）のグループでも必須。
	// T12：記号だけ・空白と記号だけも同じキーで 422。
	for name, value := range map[string]any{"missing": nil, "empty": "", "symbols": "！！！", "spaces and symbols": " 、。・ "} {
		t.Run(name, func(t *testing.T) {
			body := premiumBody(t, h, tu, coach, g("race", 2), g("practice", 2), g("other", 2))
			video := premiumGroupsOf(body)[1]["videos"].([]map[string]any)[1]
			if value == nil {
				delete(video, "subject_description")
			} else {
				video["subject_description"] = value
			}
			expect422(t, h, tu, body, "groups.1.videos.1.subject_description")
		})
	}
	other := premiumBody(t, h, tu, coach, g("other", 1))
	premiumGroupsOf(other)[0]["videos"].([]map[string]any)[0]["subject_description"] = strings.Repeat("あ", 101)
	expect422(t, h, tu, other, "groups.0.videos.0.subject_description")
	contact := premiumBody(t, h, tu, coach, g("start", 1))
	premiumGroupsOf(contact)[0]["videos"].([]map[string]any)[0]["subject_description"] = "instagram.com/abc で連絡ください"
	expect422(t, h, tu, contact, "groups.0.videos.0.subject_description")
	var count int
	queryRowArgs(t, `SELECT count(*) FROM review_requests WHERE plan='premium'`, nil, &count)
	if count != 0 {
		t.Fatalf("rejected requests created %d", count)
	}

	// T4：全本入力で作成でき、各動画に保存され、依頼者・コーチの JSON に動画ごとに返る（レース以外のグループでも）。
	body := premiumBody(t, h, tu, coach, g("race", 2), g("practice", 2), g("other", 2))
	created := createPremium(t, h, tu, body, "pi_card_premium_subject")
	var rows, filled int
	queryRowArgs(t, `SELECT count(*), count(subject_description) FROM review_request_videos WHERE request_id=$1`, []any{created.ID}, &rows, &filled)
	if rows != 6 || filled != 6 {
		t.Fatalf("rows=%d filled=%d", rows, filled)
	}
	check := func(raw []byte) {
		t.Helper()
		var v struct {
			PremiumGroups []struct {
				Videos []map[string]any `json:"videos"`
			} `json:"premium_groups"`
		}
		if err := json.Unmarshal(raw, &v); err != nil {
			t.Fatal(err)
		}
		got := []any{}
		for _, group := range v.PremiumGroups {
			for _, video := range group.Videos {
				got = append(got, video["subject_description"])
			}
		}
		want := []any{"グループ1の1本目は3レーン", "グループ1の2本目は3レーン", "グループ2の1本目は3レーン", "グループ2の2本目は3レーン", "グループ3の1本目は3レーン", "グループ3の2本目は3レーン"}
		if len(got) != len(want) {
			t.Fatalf("videos %v", got)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("video %d: %v", i, got)
			}
		}
	}
	check(doJSON(t, h, http.MethodGet, "/v1/coaching/requests/"+created.ID, tu, nil).Body.Bytes())
	premiumStart(t, h, tc, created.ID)
	check(doJSON(t, h, http.MethodGet, "/v1/coach/requests/"+created.ID, tc, nil).Body.Bytes())

	// T5：既存依頼（列が NULL）の動画は null で返り、JSON は壊れない。
	execSQLArgs(t, `UPDATE review_request_videos SET subject_description=NULL WHERE request_id=$1`, created.ID)
	rec := doJSON(t, h, http.MethodGet, "/v1/coaching/requests/"+created.ID, tu, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"subject_description":null`) {
		t.Fatalf("legacy premium %d %s", rec.Code, rec.Body.String())
	}
}
