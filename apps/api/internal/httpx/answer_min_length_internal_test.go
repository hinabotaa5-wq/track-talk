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
	validateAnswerMinLength(fields, "response_total", "total", standardTotalMinJP, standardTotalMinEN, "ja", []answerMinField{
		{key: "good_point", message: "good", value: "あ", minJP: standardGoodMinJP, minEN: standardGoodMinEN},
	})
	if fields["good_point"] == "" || fields["response_total"] == "" {
		t.Fatalf("fields %v", fields)
	}
}
