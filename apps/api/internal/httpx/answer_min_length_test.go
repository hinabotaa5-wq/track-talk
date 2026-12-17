package httpx_test

import (
	"net/http"
	"strings"
	"testing"
)

// 文字数下限（本体 #1924）の境界値・言語判定・経過措置。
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
		"good_point": longJP("あ", 80),
		"fix_points": []string{longJP("い", 150)},
		"drill":      longJP("う", 80),
		"hitokoto":   longJP("え", 190),
	}
	short := map[string]any{
		"good_point": longJP("あ", 79),
		"fix_points": []string{longJP("い", 150)},
		"drill":      longJP("う", 80),
		"hitokoto":   longJP("え", 191),
	}
	if code, raw := respond(short); code != 422 || !strings.Contains(raw, `"good_point"`) {
		t.Fatalf("79 chars should fail: %d %s", code, raw)
	}
	totalShort := map[string]any{
		"good_point": longJP("あ", 80),
		"fix_points": []string{longJP("い", 150)},
		"drill":      longJP("う", 80),
		"hitokoto":   longJP("え", 80),
	}
	if code, raw := respond(totalShort); code != 422 || !strings.Contains(raw, `"response_total"`) {
		t.Fatalf("total 390 should fail: %d %s", code, raw)
	}
	words := func(n int) string { return strings.TrimSpace(strings.Repeat("word ", n)) }
	englishShort := map[string]any{
		"good_point": words(45),
		"fix_points": []string{words(79)},
		"drill":      words(45),
		"hitokoto":   words(81),
	}
	if code, raw := respond(englishShort); code != 422 || !strings.Contains(raw, `"fix_points"`) {
		t.Fatalf("english 79 words should fail: %d %s", code, raw)
	}
	if code, raw := respond(exact); code != 200 {
		t.Fatalf("exact 500 should pass: %d %s", code, raw)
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
	english := map[string]any{
		"good_point": words(45),
		"fix_points": []string{words(80)},
		"drill":      words(45),
		"hitokoto":   words(80),
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", tc, english); rec.Code != 200 {
		t.Fatalf("english exact 250 should pass: %d %s", rec.Code, rec.Body.String())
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
	shortSection := []map[string]any{{"group_position": 1, "body": longJP("あ", 299)}}
	if code, raw := respond(map[string]any{"summary": longJP("ま", 200), "sections": shortSection}); code != 422 || !strings.Contains(raw, `"sections.1"`) {
		t.Fatalf("section 299 should fail: %d %s", code, raw)
	}
	exactSection := []map[string]any{{"group_position": 1, "body": longJP("あ", 300)}}
	if code, raw := respond(map[string]any{"summary": longJP("ま", 199), "sections": exactSection}); code != 422 || !strings.Contains(raw, `"summary"`) {
		t.Fatalf("summary 199 should fail: %d %s", code, raw)
	}
	if code, raw := respond(map[string]any{"summary": longJP("ま", 200), "sections": exactSection}); code != 200 {
		t.Fatalf("premium exact should pass: %d %s", code, raw)
	}
}
