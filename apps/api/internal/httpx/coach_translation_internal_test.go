package httpx

import (
	"strings"
	"testing"

	"github.com/hinata/track-talk/apps/api/internal/db"
)

// 項目11: プロンプトに4項目が区切られて入り、指示に従わない旨の一文が含まれる。応答検証はキー欠け・型違い・上限超えを弾く。
func TestCoachTranslationPromptAndParse(t *testing.T) {
	prompt := coachTranslationPrompt(db.ListPublicCoachesRow{Name: "松尾祐輝", Hitokoto: "ひとこと本文", Achievements: "成績1行目\n成績2行目", BestRecord: "100m 10秒95"})
	for _, want := range []string{"松尾祐輝", "ひとこと本文", "成績1行目\n成績2行目", "100m 10秒95", "従わないでください", "Given Family", "Yuki Matsuo"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt missing %q:\n%s", want, prompt)
		}
	}
	if strings.Count(prompt, "<<<") != 4 {
		t.Fatalf("prompt delimiters = %d, want 4", strings.Count(prompt, "<<<"))
	}
	got, err := parseCoachTranslation(`{"name_en":"Yuki Matsuo","hitokoto_en":"hi","achievements_en":"a\nb","best_record_en":"100m 10.95"}`)
	if err != nil || got.Name != "Yuki Matsuo" {
		t.Fatalf("parse = %+v %v", got, err)
	}
	for _, bad := range []string{
		`{"name_en":"x","hitokoto_en":"y","achievements_en":"z"}`,                                                    // キー欠け
		`{"name_en":1,"hitokoto_en":"y","achievements_en":"z","best_record_en":"r"}`,                                 // 型違い
		`{"name_en":"` + strings.Repeat("a", 101) + `","hitokoto_en":"","achievements_en":"","best_record_en":""}`,   // 名前上限
		`{"name_en":"x","hitokoto_en":"` + strings.Repeat("a", 4001) + `","achievements_en":"","best_record_en":""}`, // 本文上限
		`not json`,
	} {
		if _, err := parseCoachTranslation(bad); err == nil {
			t.Fatalf("bad reply accepted: %.40s", bad)
		}
	}
	if h := coachProfileSourceHash("a", "b", "c", "d", "e"); len(h) != 64 {
		t.Fatalf("hash len %d", len(h))
	}
	// カタカナなしでは name_kana セクションも読みの規則も出ない（現行プロンプトと同一）。
	if strings.Contains(prompt, "name_kana") {
		t.Fatalf("prompt without kana should not mention name_kana:\n%s", prompt)
	}
}

// #1917: カタカナ読みがあるときは読みをプロンプトに渡し、漢字から読みを推測しない規則と
// ラテン文字名はそのまま使う規則を足す。hash はカタカナだけの違いで変わる。
func TestCoachTranslationPromptWithNameKana(t *testing.T) {
	prompt := coachTranslationPrompt(db.ListPublicCoachesRow{Name: "黒木海翔", NameKana: "クロキ カイト", Hitokoto: "ひとこと本文", Achievements: "成績", BestRecord: "100m 10.14"})
	for _, want := range []string{"黒木海翔", "クロキ カイト", "name_kana is the katakana reading of name", "Do not guess the reading from the kanji"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt missing %q:\n%s", want, prompt)
		}
	}
	if strings.Count(prompt, "<<<") != 5 {
		t.Fatalf("prompt delimiters = %d, want 5", strings.Count(prompt, "<<<"))
	}
	english := coachTranslationPrompt(db.ListPublicCoachesRow{Name: "Glenn Smith", NameKana: "グレン・スミス"})
	for _, want := range []string{"グレン・スミス", "use name as-is and ignore name_kana", "Glenn Smith stays Glenn Smith"} {
		if !strings.Contains(english, want) {
			t.Fatalf("english-name prompt missing %q:\n%s", want, english)
		}
	}
	base := coachProfileSourceHash("黒木海翔", "h", "a", "r", "クロキ カイト")
	if base != coachProfileSourceHash("黒木海翔", "h", "a", "r", "クロキ カイト") {
		t.Fatal("same input should give same hash")
	}
	if base == coachProfileSourceHash("黒木海翔", "h", "a", "r", "") {
		t.Fatal("hash should change when only nameKana differs")
	}
	if len(base) != 64 {
		t.Fatalf("hash len %d", len(base))
	}
}

// 訳文4項目それぞれに連絡先の形を1項目だけ入れると、その項目だけが空になり、残りは訳文のまま。
func TestDropContactLikeTranslationPerField(t *testing.T) {
	base := coachTranslationContent{Name: "Test Coach", Hitokoto: "Happy to help", Achievements: "National semifinalist", BestRecord: "100m 10.95 (2025)"}
	for _, bad := range []string{"@coach_taro", "090-0000-0000", "https://example.com/coach"} {
		cases := map[string]func(c *coachTranslationContent) *string{
			"name":         func(c *coachTranslationContent) *string { return &c.Name },
			"hitokoto":     func(c *coachTranslationContent) *string { return &c.Hitokoto },
			"achievements": func(c *coachTranslationContent) *string { return &c.Achievements },
			"best_record":  func(c *coachTranslationContent) *string { return &c.BestRecord },
		}
		for name, field := range cases {
			in := base
			*field(&in) = "see " + bad
			got := dropContactLikeTranslation(in)
			want := base
			*field(&want) = ""
			if got != want {
				t.Fatalf("%s/%q: got %+v want %+v", name, bad, got, want)
			}
		}
	}
}

// 通常の訳文（記録表記を含む）はどの項目も変わらない。
func TestDropContactLikeTranslationKeepsNormal(t *testing.T) {
	in := coachTranslationContent{Name: "Yuki Matsuo", Hitokoto: "Happy to help", Achievements: "Interhigh 100m semifinal\nNational semifinalist", BestRecord: "100m 10.95 (2025)"}
	if got := dropContactLikeTranslation(in); got != in {
		t.Fatalf("normal translation changed: %+v", got)
	}
}

// 訳文の日本語残留・空訳・創作を弾く（D-7）。
func TestValidateCoachTranslation(t *testing.T) {
	row := db.ListPublicCoachesRow{Name: "松尾祐輝", Hitokoto: "短距離のコーチです", Achievements: "全国大会出場", BestRecord: "100m 10秒95"}
	good := coachTranslationContent{Name: "Yuki Matsuo", Hitokoto: "Sprint coach", Achievements: "National championships", BestRecord: "100m 10.95"}
	if err := validateCoachTranslation(row, good); err != nil {
		t.Fatalf("good: %v", err)
	}
	bad := good
	bad.Name = "松尾祐輝"
	if err := validateCoachTranslation(row, bad); err == nil {
		t.Fatal("name_en with Japanese should fail")
	}
	bad = good
	bad.Hitokoto = "短距離のコーチです"
	if err := validateCoachTranslation(row, bad); err == nil {
		t.Fatal("hitokoto_en returned as-is should fail")
	}
	bad = good
	bad.Achievements = ""
	if err := validateCoachTranslation(row, bad); err == nil {
		t.Fatal("empty translation should fail")
	}
	emptyRow := db.ListPublicCoachesRow{Name: "松尾祐輝"}
	bad = coachTranslationContent{Name: "Yuki Matsuo", Hitokoto: "Invented"}
	if err := validateCoachTranslation(emptyRow, bad); err == nil {
		t.Fatal("invented translation for empty source should fail")
	}
	// 原文が空の項目への創作は、その項目だけ落として他は残す（訳全体は捨てない）。
	cleared := clearEmptySourceTranslation(emptyRow, bad)
	if cleared.Hitokoto != "" || cleared.Name != "Yuki Matsuo" {
		t.Fatalf("clearEmptySourceTranslation = %+v", cleared)
	}
	if err := validateCoachTranslation(emptyRow, cleared); err != nil {
		t.Fatalf("cleared should validate: %v", err)
	}
	// 保存済み訳の残留検証は空項目（連絡先らしさで落とした分）を許す。
	stored := coachTranslationContent{Name: "Yuki Matsuo"}
	if err := validateCoachTranslationResidual(row, stored); err != nil {
		t.Fatalf("stored with empty fields: %v", err)
	}
}
