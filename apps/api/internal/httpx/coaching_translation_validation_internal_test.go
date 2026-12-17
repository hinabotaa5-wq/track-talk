package httpx

import (
	"strings"
	"testing"
)

func TestCoachingTranslationPrompt(t *testing.T) {
	jaToEn := coachingTranslationPrompt(toEnglish, writerAthlete, textTranslationFormat, "東京で走る", false)
	for _, want := range []string{
		coachingTranslationToEnglishIntro,
		"Preserve the meaning exactly.",
		"Pain and injury words:",
		"Glossary (Japanese -> English).",
		"スタート局面 -> start phase",
		"出だし [of a block start] -> first steps out of the blocks",
		coachingTranslationInjectionRule,
		textTranslationFormat,
	} {
		if !strings.Contains(jaToEn, want) {
			t.Fatalf("ja->en prompt missing %q:\n%s", want, jaToEn)
		}
	}
	if strings.Contains(jaToEn, "Heading glossary") {
		t.Fatalf("plain prompt has heading glossary:\n%s", jaToEn)
	}
	if order := []string{coachingTranslationToEnglishIntro, "Rules:", "Glossary (Japanese -> English).", textTranslationFormat, coachingTranslationInjectionRule, "<<<\n東京で走る\n>>>"}; !inOrder(jaToEn, order) {
		t.Fatalf("ja->en prompt order:\n%s", jaToEn)
	}

	if !strings.Contains(jaToEn, "Do not convert units and do not round.") {
		t.Fatalf("ja->en prompt lost unit rule:\n%s", jaToEn)
	}

	// 番号表記（#1591）：特定は lane 3 / heat 3、個数は 3 reps のまま。
	for _, want := range []string{
		"3レーン / 第3レーン / レーン3 = lane 3 (never 3 lanes)",
		"第3組 / 予選3組 = heat 3",
		"3着 / 3位 = third place / finished third",
		"ゼッケン5番 = bib number 5",
		"3本目 = the third rep",
		"Counts stay counts: 3本 = 3 reps",
		"レーンが3つある = there are three lanes",
	} {
		if !strings.Contains(jaToEn, want) {
			t.Fatalf("ja->en prompt missing lane-number rule %q:\n%s", want, jaToEn)
		}
	}
	if translationVersion != 5 {
		t.Fatalf("translationVersion = %d, want 5", translationVersion)
	}

	enToJa := coachingTranslationPrompt(toJapanese, writerCoach, textTranslationFormat, "Run fast", true)
	for _, want := range []string{
		coachingTranslationToJapaneseIntro,
		"Keep imperial units as written, and add a metric approximation in parentheses",
		"1 yd = 0.9144 m",
		"10 yd = 10 yd（約9.1m）",
		"Do not annotate metric units",
		"Translate \"@\" used for a pace or a percentage",
		"Glossary (English -> Japanese).",
		"maximum velocity phase / max velocity / max V / top speed -> 中間疾走局面",
		coachingHeadingGlossary,
	} {
		if !strings.Contains(enToJa, want) {
			t.Fatalf("en->ja prompt missing %q:\n%s", want, enToJa)
		}
	}
	if strings.Contains(enToJa, "lane 3 (never 3 lanes)") {
		t.Fatalf("en->ja prompt has ja->en lane-number rule:\n%s", enToJa)
	}
	if strings.Contains(enToJa, "Do not convert units (m, ft, yd, kg, lb, mph stay as they are)") {
		t.Fatalf("en->ja prompt still has old unit rule:\n%s", enToJa)
	}
	if order := []string{coachingTranslationToJapaneseIntro, "Rules:", "Glossary (English -> Japanese).", "Heading glossary:", textTranslationFormat, coachingTranslationInjectionRule, "<<<\nRun fast\n>>>"}; !inOrder(enToJa, order) {
		t.Fatalf("en->ja prompt order:\n%s", enToJa)
	}
}

func inOrder(s string, parts []string) bool {
	offset := 0
	for _, part := range parts {
		i := strings.Index(s[offset:], part)
		if i < 0 {
			return false
		}
		offset += i + len(part)
	}
	return true
}

func TestValidateCoachingTranslation(t *testing.T) {
	tests := []struct {
		name, source, translation string
		dir                       translationDir
		wantErr                   bool
	}{
		{name: "exact english source is rejected", source: "Run 5 reps", translation: "Run 5 reps", dir: toJapanese, wantErr: true},
		{name: "exact japanese source is rejected", source: "スタートの1歩目が大きく出過ぎて、2歩目で詰まる感じがあります。", translation: "スタートの1歩目が大きく出過ぎて、2歩目で詰まる感じがあります。", dir: toEnglish, wantErr: true},
		{name: "exact gibberish is allowed", source: "あああああああ", translation: "Aaaaaaa", dir: toEnglish},
		{name: "exact latin gibberish is allowed", source: "Aaaaaaa", translation: "Aaaaaaa", dir: toEnglish},
		{name: "exact numbers are allowed", source: "11.33", translation: "11.33", dir: toEnglish},
		{name: "exact pb is allowed", source: "PB 11.33", translation: "PB 11.33", dir: toEnglish},
		{name: "exact unit is allowed", source: "10 yd", translation: "10 yd", dir: toJapanese},
		{name: "exact abbreviation is allowed", source: "RPE 8", translation: "RPE 8", dir: toJapanese},
		{name: "exact japanese proper noun is rejected", source: "東京", translation: "東京", dir: toEnglish, wantErr: true},
		{name: "masked marker translation is allowed", source: "私だ[マスキング済み]映っています", translation: "It's me [masked] appearing in it.", dir: toEnglish},
		{name: "mostly japanese remains", source: "接地の瞬間に腰が落ちて地面を前に押してる感じがします", translation: "I feel like 接地の瞬間に腰が落ちて地面を前に押してる感じがします", dir: toEnglish, wantErr: true},
		{name: "japanese term remains", source: "引き付けが遅れます", translation: "The 引き付け (leg recovery) is late", dir: toEnglish},
		{name: "partial english remains", source: "Keep your hips tall and land under your body", translation: "骨盤を立てて land under your body", dir: toJapanese, wantErr: true},
		{name: "signed wind mismatch", source: "風速+1.2、-0.3", translation: "wind +1.2、+0.3", dir: toEnglish, wantErr: true},
		{name: "signed wind match", source: "風速+1.2、-0.3", translation: "wind +1.2、-0.3", dir: toEnglish},
		{name: "decimal missing", source: "11秒20 12.5", translation: "11.20", dir: toEnglish, wantErr: true},
		{name: "time conversion", source: "11秒20 1分58秒3", translation: "11.20 1:58.3", dir: toEnglish},
		{name: "date and symbol", source: "1/12 3' 30\"", translation: "date 1/12, symbols 3' 30\"", dir: toEnglish},
		{name: "integer missing threshold", source: "1 2 3 4 5", translation: "1 2", dir: toEnglish, wantErr: true},
		{name: "integer missing below threshold", source: "1 2 3", translation: "1", dir: toEnglish},
		{name: "proper noun remains", source: "東京で走る", translation: "Run in 東京", dir: toEnglish},
		{name: "unexpected Japanese remains", source: "東京で走る", translation: "Run in 大阪", dir: toEnglish, wantErr: true},
		{name: "English residual", source: "Run fast tempo at 90 percent", translation: "これは run fast tempo at 90 percent", dir: toJapanese, wantErr: true},
		{name: "abbreviation and URL allowed", source: "RPE and https://example.com", translation: "RPEを確認してください。https://example.com", dir: toJapanese},
		{name: "contact added", source: "連絡してください", translation: "Please visit example.com", dir: toEnglish, wantErr: true},
		{name: "competition notation", source: "ペースは@24.5です", translation: "Pace is @24.5", dir: toEnglish},
		{name: "lane number", source: "3レーン、青いユニフォーム、黒いスパイク", translation: "lane 3, blue uniform, black spikes", dir: toEnglish},
		{name: "unit annotation yd mph", source: "Run 10 yd at 20 mph.", translation: "10 yd（約9.1m）を20 mph（約32km/h）で走ってください。", dir: toJapanese},
		{name: "unit annotation ft lb", source: "He is 6 ft and 150 lb.", translation: "6 ft（約1.8m）、150 lb（約68kg）です。", dir: toJapanese},
		{name: "unit annotation in oz", source: "Move 2 in and eat 4 oz.", translation: "2 in（約5.1cm）動かして、4 oz（約113g）食べてください。", dir: toJapanese},
		{name: "number changed with annotation", source: "Run 10.5 yd.", translation: "12.5 yd（約11.4m）を走ってください。", dir: toJapanese, wantErr: true},
		{name: "annotation without yaku not stripped", source: "Run 10 yd.", translation: "10 yd（9.1m）を走ってください。", dir: toJapanese, wantErr: true},
		{name: "annotation not stripped to english", source: "10 yd走ってください。", translation: "Run 10 yd（約9.1m）.", dir: toEnglish, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateCoachingTranslation(tt.dir, tt.source, tt.translation)
			if (err != nil) != tt.wantErr {
				t.Fatalf("validate error=%v, wantErr=%v", err, tt.wantErr)
			}
		})
	}
}

// 逆向き（本体 #1912）の口調：コーチの日本語→英訳はコーチング口調、選手側の英語→和訳は丁寧なです・ます調。
// 既存方向の口調指定は変えない。
func TestCoachingTranslationPromptToneByWriter(t *testing.T) {
	athleteJaToEn := coachingTranslationPrompt(toEnglish, writerAthlete, textTranslationFormat, "質問です", false)
	if !strings.Contains(athleteJaToEn, "Write natural, polite English suitable for a message to a coach.") {
		t.Fatalf("athlete ja->en prompt lost polite tone:\n%s", athleteJaToEn)
	}
	coachJaToEn := coachingTranslationPrompt(toEnglish, writerCoach, textTranslationFormat, "流しをしましょう", true)
	if !strings.Contains(coachJaToEn, "warm, spoken coaching tone") ||
		strings.Contains(coachJaToEn, "suitable for a message to a coach") {
		t.Fatalf("coach ja->en prompt tone wrong:\n%s", coachJaToEn)
	}
	if !strings.Contains(coachJaToEn, "Glossary (Japanese -> English).") || !strings.Contains(coachJaToEn, coachingHeadingGlossary) {
		t.Fatalf("coach ja->en prompt lost glossary:\n%s", coachJaToEn)
	}
	coachEnToJa := coachingTranslationPrompt(toJapanese, writerCoach, textTranslationFormat, "Run fast", false)
	if !strings.Contains(coachEnToJa, "warm, spoken coaching tone") {
		t.Fatalf("coach en->ja prompt lost coaching tone:\n%s", coachEnToJa)
	}
	athleteEnToJa := coachingTranslationPrompt(toJapanese, writerAthlete, textTranslationFormat, "Please check my start", false)
	if !strings.Contains(athleteEnToJa, "polite tone suitable for a message to a coach") ||
		strings.Contains(athleteEnToJa, "warm, spoken coaching tone") {
		t.Fatalf("athlete en->ja prompt tone wrong:\n%s", athleteEnToJa)
	}
	if !strings.Contains(athleteEnToJa, "Glossary (English -> Japanese).") {
		t.Fatalf("athlete en->ja prompt lost glossary:\n%s", athleteEnToJa)
	}
}

// 保存キーは既存方向が従来どおり、逆向きは方向サフィックスで区別する（本体 #1912）。
func TestTranslationStorageKey(t *testing.T) {
	cases := []struct {
		base, writer, want string
		dir                translationDir
	}{
		{"question", writerAthlete, "question", toEnglish},
		{"response.good_point", writerCoach, "response.good_point", toJapanese},
		{"question", writerAthlete, "question@ja", toJapanese},
		{"response.good_point", writerCoach, "response.good_point@en", toEnglish},
		{"body", writerCoach, "body@en", toEnglish},
		{"body", writerAthlete, "body@ja", toJapanese},
		{"menu.title", writerCoach, "menu.title@en", toEnglish},
	}
	for _, tc := range cases {
		if got := storageKey(tc.base, tc.dir, tc.writer); got != tc.want {
			t.Errorf("storageKey(%s) = %s, want %s", tc.base, got, tc.want)
		}
	}
}
