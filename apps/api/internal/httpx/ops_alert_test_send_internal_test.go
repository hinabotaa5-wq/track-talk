package httpx

import (
	"strings"
	"testing"
	"time"
)

// 本体 #2177: 試験送信のクールダウンは直近の試行から60秒。
func TestOpsAlertTestGateCooldown(t *testing.T) {
	var g opsAlertTestGate
	t0 := time.Date(2026, 12, 21, 14, 0, 0, 0, time.UTC)
	if ok, _ := g.reserve(t0); !ok {
		t.Fatal("first reserve refused")
	}
	if ok, retry := g.reserve(t0); ok || retry != 60 {
		t.Fatalf("same instant = %v %d, want false 60", ok, retry)
	}
	if ok, retry := g.reserve(t0.Add(59*time.Second + 500*time.Millisecond)); ok || retry != 1 {
		t.Fatalf("59.5s = %v %d, want false 1", ok, retry)
	}
	if ok, _ := g.reserve(t0.Add(60 * time.Second)); !ok {
		t.Fatal("60s refused")
	}
	if ok, retry := g.reserve(t0.Add(61 * time.Second)); ok || retry != 59 {
		t.Fatalf("1s after second = %v %d, want false 59", ok, retry)
	}
}

func TestOpsAlertTestTextIsFixed(t *testing.T) {
	text := opsAlertTestText(time.Date(2026, 12, 21, 15, 4, 5, 0, time.UTC))
	for _, want := range []string{"これは試験送信です。異常は発生していません。", "2026-12-22 00:04:05 (JST)"} {
		if !strings.Contains(text, want) {
			t.Fatalf("text %q lacks %q", text, want)
		}
	}
	if strings.Contains(text, "@") {
		t.Fatalf("text contains an address-like value: %q", text)
	}
}

// 本体 #2192: 1日の区切りは日本時間の0時。
func TestOpsAlertTestDayStart(t *testing.T) {
	for _, tc := range []struct{ now, want time.Time }{
		{time.Date(2026, 12, 21, 14, 59, 59, 0, time.UTC), time.Date(2026, 12, 20, 15, 0, 0, 0, time.UTC)},
		{time.Date(2026, 12, 21, 15, 0, 0, 0, time.UTC), time.Date(2026, 12, 21, 15, 0, 0, 0, time.UTC)},
	} {
		if got := opsAlertTestDayStart(tc.now); !got.Equal(tc.want) {
			t.Fatalf("day start of %v = %v, want %v", tc.now, got, tc.want)
		}
	}
}
