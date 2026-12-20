package httpx_test

import (
	"net/http"
	"strings"
	"testing"
)

// 文字数下限（本体 #1924・#2093）の境界値・言語判定・経過措置。
// スタンダード：合計330文字／170 words、各項目50・100・50・50文字／30・55・30・30 words。
// プレミアム：各グループ200文字／100 words、まとめ100文字／50 words（空欄不可）。
func TestAnswerMinLengthStandard(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setup(t)
	admin := adminToken(t, h)
	_, tc := onDutyCoach(t, h, admin)
	_, tu := demoRequester(t, h, admin)
	id := acceptedReview(t, h, admin, tc, tu)
	respond := func(body map[string]any) (int, string) {
		rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", tc, body)
		return rec.Code, rec.Body.String()
	}
	exact := map[string]any{
		"good_point": longJP("あ", 50),
		"fix_points": []string{longJP("い", 100)},
		"drill":      longJP("う", 50),
		"hitokoto":   longJP("え", 130),
	}
	short := map[string]any{
		"good_point": longJP("あ", 49),
		"fix_points": []string{longJP("い", 100)},
		"drill":      longJP("う", 50),
		"hitokoto":   longJP("え", 131),
	}
	if code, raw := respond(short); code != 422 || !strings.Contains(raw, `"good_point"`) {
		t.Fatalf("49 chars should fail: %d %s", code, raw)
	}
	totalShort := map[string]any{
		"good_point": longJP("あ", 50),
		"fix_points": []string{longJP("い", 100)},
		"drill":      longJP("う", 50),
		"hitokoto":   longJP("え", 50),
	}
	if code, raw := respond(totalShort); code != 422 || !strings.Contains(raw, `"response_total"`) {
		t.Fatalf("total 250 should fail: %d %s", code, raw)
	}
	words := func(n int) string { return strings.TrimSpace(strings.Repeat("word ", n)) }
	englishShort := map[string]any{
		"good_point": words(30),
		"fix_points": []string{words(54)},
		"drill":      words(30),
		"hitokoto":   words(56),
	}
	if code, raw := respond(englishShort); code != 422 || !strings.Contains(raw, `"fix_points"`) {
		t.Fatalf("english 54 words should fail: %d %s", code, raw)
	}
	if code, raw := respond(exact); code != 200 {
		t.Fatalf("exact 330 should pass: %d %s", code, raw)
	}
}

func TestAnswerMinLengthEnglishAndLegacyVersion(t *testing.T) {
	fakeCoachingCloudinary(t)
	h := setup(t)
	admin := adminToken(t, h)
	_, tc := onDutyCoach(t, h, admin)
	_, tu := demoRequester(t, h, admin)
	words := func(n int) string { return strings.TrimSpace(strings.Repeat("word ", n)) }
	id := acceptedReview(t, h, admin, tc, tu)
	englishTotalShort := map[string]any{
		"good_point": words(30),
		"fix_points": []string{words(55)},
		"drill":      words(30),
		"hitokoto":   words(54),
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", tc, englishTotalShort); rec.Code != 422 || !strings.Contains(rec.Body.String(), `"response_total"`) {
		t.Fatalf("english total 169 should fail: %d %s", rec.Code, rec.Body.String())
	}
	english := map[string]any{
		"good_point": words(30),
		"fix_points": []string{words(55)},
		"drill":      words(30),
		"hitokoto":   words(55),
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", tc, english); rec.Code != 200 {
		t.Fatalf("english exact 170 should pass: %d %s", rec.Code, rec.Body.String())
	}
	// 版0（デプロイ前の既存依頼）は短い回答でも従来どおり送れる。
	legacyID := acceptedReview(t, h, admin, tc, tu)
	execSQLArgs(t, `UPDATE review_requests SET answer_min_length_version = 0 WHERE id = $1`, legacyID)
	short := map[string]any{
		"good_point": "良いです",
		"fix_points": []string{"直しましょう"},
		"drill":      "ドリルです",
		"hitokoto":   "明日から意識しましょう",
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+legacyID+"/response", tc, short); rec.Code != 200 {
		t.Fatalf("legacy version should pass: %d %s", rec.Code, rec.Body.String())
	}
}

func TestAnswerMinLengthPremium(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	coach, tc := onDutyCoach(t, h, admin)
	setPremiumPrice(t, coach, 8000)
	_, tu := demoRequester(t, h, admin)
	created := createPremium(t, h, tu, premiumBody(t, h, tu, coach, g("practice", 1)), "pi_card_min_length")
	premiumStart(t, h, tc, created.ID)
	respond := func(body map[string]any) (int, string) {
		rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+created.ID+"/response", tc, body)
		return rec.Code, rec.Body.String()
	}
	words := func(n int) string { return strings.TrimSpace(strings.Repeat("word ", n)) }
	englishShortSection := []map[string]any{{"group_position": 1, "body": words(99)}}
	if code, raw := respond(map[string]any{"summary": words(50), "sections": englishShortSection}); code != 422 || !strings.Contains(raw, `"sections.1"`) {
		t.Fatalf("section 99 words should fail: %d %s", code, raw)
	}
	englishExactSection := []map[string]any{{"group_position": 1, "body": words(100)}}
	if code, raw := respond(map[string]any{"summary": words(49), "sections": englishExactSection}); code != 422 || !strings.Contains(raw, `"summary"`) {
		t.Fatalf("summary 49 words should fail: %d %s", code, raw)
	}
	shortSection := []map[string]any{{"group_position": 1, "body": longJP("あ", 199)}}
	if code, raw := respond(map[string]any{"summary": longJP("ま", 100), "sections": shortSection}); code != 422 || !strings.Contains(raw, `"sections.1"`) {
		t.Fatalf("section 199 should fail: %d %s", code, raw)
	}
	exactSection := []map[string]any{{"group_position": 1, "body": longJP("あ", 200)}}
	if code, raw := respond(map[string]any{"summary": longJP("ま", 99), "sections": exactSection}); code != 422 || !strings.Contains(raw, `"summary"`) {
		t.Fatalf("summary 99 should fail: %d %s", code, raw)
	}
	// まとめは空欄不可（本体 #2093）。
	if code, raw := respond(map[string]any{"summary": "", "sections": exactSection}); code != 422 || !strings.Contains(raw, `"summary"`) {
		t.Fatalf("empty summary should fail: %d %s", code, raw)
	}
	if code, raw := respond(map[string]any{"summary": longJP("ま", 100), "sections": exactSection}); code != 200 {
		t.Fatalf("premium exact should pass: %d %s", code, raw)
	}
}
