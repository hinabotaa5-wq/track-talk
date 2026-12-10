package httpx

import "testing"

// 本体 #1501：1ヶ月プランの仮払い・確定分の支払期日の文は、累積型の長文から「翌月へ繰越」の短文形に戻す。
func TestSupportPayoutDayTextCarriesOverToNextMonth(t *testing.T) {
	const want = "前の月の末日までの仮払い・確定分を、翌月15日（日本時間）にまとめて送金します（合計3000円未満は翌月へ繰越）"
	if got := supportPayoutDayText(); got != want {
		t.Fatalf("supportPayoutDayText = %q, want %q", got, want)
	}
}
