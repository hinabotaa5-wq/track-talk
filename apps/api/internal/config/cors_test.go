package config

import "testing"

func TestParseCORSOrigins(t *testing.T) {
	ok := []struct {
		name string
		raw  string
		want []string
	}{
		{"single", "https://track-talk.netlify.app", []string{"https://track-talk.netlify.app"}},
		{"multiple with spaces", "https://a.example, https://b.example", []string{"https://a.example", "https://b.example"}},
		{"localhost with port", "http://localhost:3000", []string{"http://localhost:3000"}},
		{"trailing slash kept as-is", "https://a.example/", []string{"https://a.example/"}},
		{"empty entries skipped", "https://a.example,, ", []string{"https://a.example"}},
		{"empty string", "", nil},
	}
	for _, tc := range ok {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseCORSOrigins(tc.raw)
			if err != nil {
				t.Fatalf("parseCORSOrigins(%q) error: %v", tc.raw, err)
			}
			if len(got) != len(tc.want) {
				t.Fatalf("parseCORSOrigins(%q) = %v, want %v", tc.raw, got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("parseCORSOrigins(%q) = %v, want %v", tc.raw, got, tc.want)
				}
			}
		})
	}

	bad := []string{
		"*",
		"https://*",
		"https://a.example, *",
		"example.com",
		"ftp://a.example",
		"https://",
		"//a.example",
	}
	for _, raw := range bad {
		t.Run("reject "+raw, func(t *testing.T) {
			if _, err := parseCORSOrigins(raw); err == nil {
				t.Fatalf("parseCORSOrigins(%q) should error", raw)
			}
		})
	}
}
