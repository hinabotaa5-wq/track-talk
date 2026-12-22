package httpx

import (
	"regexp"
	"strings"
	"unicode"
)

// コーチ回答の文字数下限（本体 #1924）。版1以上の依頼にだけ掛ける。
// 日本語は空白・改行・URLを除いた文字数、英語はURLを除いた単語数で数える。
// 言語は回答本文で判定する（日本語文字の割合20%以上で日本語）。

// 下限の値（本体 #2093、本体 #2285）。旧プレミアム各グループ200文字／100 words、まとめ100文字／50 words。
// 動画単位プレミアム（版2）は動画ごと100文字／50 wordsで、まとめは無い。
// スタンダードは各グループと同じ2/3の比例で下げ、切りよく丸めた：
// 合計500→330文字／250→170 words、各項目80→50・150→100文字／45→30・80→55 words。
// Web（lib/answer-min-length.ts の定数）と必ず揃える。
// エラー文は判定言語で出し分ける（本体 #2287）：日本語判定は文字数版、英語判定は単語数版の文面キーを返し、
// Web の英語辞書（i18n-en.ts）でそれぞれ訳す。表示言語ではなく本文の言語に合わせる。
const (
	premiumSectionMinJP = 200
	premiumSectionMinEN = 100
	premiumSummaryMinJP = 100
	premiumSummaryMinEN = 50
	premiumVideoMinJP   = 100
	premiumVideoMinEN   = 50
	standardTotalMinJP  = 330
	standardTotalMinEN  = 170
	standardGoodMinJP   = 50
	standardGoodMinEN   = 30
	standardFixMinJP    = 100
	standardFixMinEN    = 55
	standardDrillMinJP  = 50
	standardDrillMinEN  = 30
	standardNextMinJP   = 50
	standardNextMinEN   = 30
)

var answerURLPattern = regexp.MustCompile(`(?i)(https?://|www\.)\S+`)

func stripAnswerURLs(s string) string {
	return answerURLPattern.ReplaceAllString(s, " ")
}

// answerCharCount は日本語の数え方。空白と改行は数えない。
func answerCharCount(s string) int {
	n := 0
	for _, r := range stripAnswerURLs(s) {
		if !unicode.IsSpace(r) {
			n++
		}
	}
	return n
}

// answerWordCount は英語の数え方。文字か数字を含む空白区切りのトークンを数える。
func answerWordCount(s string) int {
	n := 0
	for _, tok := range strings.Fields(stripAnswerURLs(s)) {
		for _, r := range tok {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				n++
				break
			}
		}
	}
	return n
}

func isJapaneseRune(r rune) bool {
	return unicode.In(r, unicode.Hiragana, unicode.Katakana, unicode.Han)
}

func isLatinRune(r rune) bool {
	return unicode.In(r, unicode.Latin)
}

// answerIsJapanese は本文の言語判定。判定材料が無ければ fallbackLocale で決める。
func answerIsJapanese(texts []string, fallbackLocale string) bool {
	jp, latin := 0, 0
	for _, s := range texts {
		for _, r := range stripAnswerURLs(s) {
			switch {
			case isJapaneseRune(r):
				jp++
			case isLatinRune(r):
				latin++
			}
		}
	}
	if jp+latin == 0 {
		return !strings.HasPrefix(strings.ToLower(fallbackLocale), "en")
	}
	return jp*5 >= (jp + latin) // 20%以上
}

type answerMinField struct {
	key       string
	message   string // 日本語判定（文字数）の下限未達の固定文（英語辞書で訳す）
	messageEN string // 英語判定（単語数）の下限未達の固定文（英語辞書で訳す）
	value     string
	minJP     int
	minEN     int
}

// validateAnswerMinLength は欄ごとの下限と、totalKey が空でなければ合計の下限を fields へ入れる。
// 既にエラーがある欄は上書きしない。文面は判定言語で出し分ける（本体 #2287）。
func validateAnswerMinLength(fields map[string]string, totalKey, totalMessage, totalMessageEN string, totalMinJP, totalMinEN int, fallbackLocale string, items []answerMinField) {
	texts := make([]string, 0, len(items))
	for _, it := range items {
		texts = append(texts, it.value)
	}
	japanese := answerIsJapanese(texts, fallbackLocale)
	total := 0
	for _, it := range items {
		count, min := answerWordCount(it.value), it.minEN
		if japanese {
			count, min = answerCharCount(it.value), it.minJP
		}
		total += count
		if count < min {
			if _, bad := fields[it.key]; !bad {
				if japanese {
					fields[it.key] = it.message
				} else {
					fields[it.key] = it.messageEN
				}
			}
		}
	}
	if totalKey != "" {
		min := totalMinEN
		if japanese {
			min = totalMinJP
		}
		if total < min {
			if _, bad := fields[totalKey]; !bad {
				if japanese {
					fields[totalKey] = totalMessage
				} else {
					fields[totalKey] = totalMessageEN
				}
			}
		}
	}
}
