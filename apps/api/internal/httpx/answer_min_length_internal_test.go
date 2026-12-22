package httpx

import "testing"

func TestAnswerMinLengthCounting(t *testing.T) {
	if got := answerCharCount("あ い\nう https://example.com/x え"); got != 4 {
		t.Fatalf("char count %d", got)
	}
	if got := answerWordCount("keep your hips tall https://example.com/x — 170cm"); got != 5 {
		t.Fatalf("word count %d", got)
	}
	if !answerIsJapanese([]string{"ミニハードルを170cm間隔で並べて、接地を短くしましょう"}, "en") {
		t.Fatal("mixed Japanese should be Japanese")
	}
	if answerIsJapanese([]string{"Keep your hips tall and strike under your body every step"}, "ja") {
		t.Fatal("English should be English")
	}
	if !answerIsJapanese([]string{""}, "ja") || answerIsJapanese([]string{""}, "en") {
		t.Fatal("fallback locale")
	}
	fields := map[string]string{}
	validateAnswerMinLength(fields, "response_total", "total", "totalEN", standardTotalMinJP, standardTotalMinEN, "ja", []answerMinField{
		{key: "good_point", message: "good", messageEN: "goodEN", value: "あ", minJP: standardGoodMinJP, minEN: standardGoodMinEN},
	})
	if fields["good_point"] != "good" || fields["response_total"] != "total" {
		t.Fatalf("japanese fields %v", fields)
	}
	// 本体 #2287：英語本文では単語数版の文面を返す（表示言語ではなく本文の言語で決める）。
	fields = map[string]string{}
	validateAnswerMinLength(fields, "response_total", "total", "totalEN", standardTotalMinJP, standardTotalMinEN, "ja", []answerMinField{
		{key: "good_point", message: "good", messageEN: "goodEN", value: "keep your hips tall", minJP: standardGoodMinJP, minEN: standardGoodMinEN},
	})
	if fields["good_point"] != "goodEN" || fields["response_total"] != "totalEN" {
		t.Fatalf("english fields %v", fields)
	}
}
