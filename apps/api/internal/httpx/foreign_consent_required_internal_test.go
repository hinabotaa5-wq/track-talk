package httpx

import "testing"

// 米国居住×米国コーチだけは特定同意を求めない（2026-12-22 運営者決定）。
func TestForeignConsentRequired(t *testing.T) {
	cases := []struct {
		buyer, coach string
		want         bool
	}{
		{"US", "US", false},
		{"JP", "US", true},
		{"", "US", true},
		{"US", "GB", true},
		{"JP", "GB", true},
		{"US", "JP", false},
		{"JP", "JP", false},
		{"US", "", false},
	}
	for _, c := range cases {
		if got := foreignConsentRequired(c.buyer, c.coach); got != c.want {
			t.Errorf("foreignConsentRequired(%q, %q) = %v, want %v", c.buyer, c.coach, got, c.want)
		}
	}
}
