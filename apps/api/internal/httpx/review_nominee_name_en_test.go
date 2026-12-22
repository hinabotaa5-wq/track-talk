package httpx_test

import (
	"encoding/json"
	"net/http"
	"testing"
)

// 本番点検 12/22：英語表示の申込み画面でコーチ名が日本語のままだった。
// 指名候補（スタンダード・プレミアム）にも特集・一覧と同じ name_en を載せる。
func TestReviewNomineesIncludeNameEn(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	admin := adminToken(t, h)
	coach, _ := onDutyCoach(t, h, admin)
	setPremiumPrice(t, coach, 8000)
	_, tu := demoRequester(t, h, admin)

	nameEn := func(path string) any {
		t.Helper()
		rec := doJSON(t, h, http.MethodGet, path, tu, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s %d %s", path, rec.Code, rec.Body.String())
		}
		var body struct {
			Coaches []map[string]any `json:"coaches"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		for _, c := range body.Coaches {
			if c["id"] == coach.String() {
				v, ok := c["name_en"]
				if !ok {
					t.Fatalf("%s: name_en がない %v", path, c)
				}
				return v
			}
		}
		t.Fatalf("%s: coach がいない %s", path, rec.Body.String())
		return nil
	}
	paths := []string{"/v1/coaching/nominees?event=100m", "/v1/coaching/nominees?event=100m&plan=premium"}
	// 訳がまだ無いときは null。
	for _, path := range paths {
		if v := nameEn(path); v != nil {
			t.Fatalf("%s: 訳なしの name_en = %v", path, v)
		}
	}

	// 原文と一致する訳を入れると、英訳の名前を返す。
	var name, hitokoto, achievements, bestRecord, kana string
	queryRowArgs(t, `SELECT coalesce(c.name,''), coalesce(c.hitokoto,''), coalesce(c.achievements,''), coalesce(c.best_record,''), coalesce(c.name_kana,'') FROM coach_profiles c WHERE c.profile_id=$1`, []any{coach}, &name, &hitokoto, &achievements, &bestRecord, &kana)
	execSQLArgs(t, `INSERT INTO coach_profile_translations (coach_id, source_hash, name_en, hitokoto_en, achievements_en, best_record_en) VALUES ($1,$2,'Test Coach','','','')`,
		coach, coachTranslationHash(name, hitokoto, achievements, bestRecord, kana))
	for _, path := range paths {
		if v := nameEn(path); v != "Test Coach" {
			t.Fatalf("%s: name_en = %v, want Test Coach", path, v)
		}
	}
}
