package config

import "testing"

// 無料コミュニティの提供フラグ（本体 #1962）。既定は停止で、
// 明示的に立てたときだけ開く。
func TestCommunityEnabledFlag(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://tracktalk:tracktalk@localhost:5432/tracktalk?sslmode=disable")
	t.Setenv("SUPABASE_JWT_SECRET", "test")
	t.Setenv("STRIPE_SECRET_KEY", "")
	for _, tc := range []struct {
		value string
		want  bool
	}{
		{"", false},
		{"0", false},
		{"false", false},
		{"1", true},
		{"true", true},
	} {
		t.Run("COMMUNITY_ENABLED="+tc.value, func(t *testing.T) {
			t.Setenv("COMMUNITY_ENABLED", tc.value)
			c, err := Load()
			if err != nil {
				t.Fatal(err)
			}
			if c.CommunityEnabled != tc.want {
				t.Fatalf("CommunityEnabled = %v, want %v", c.CommunityEnabled, tc.want)
			}
		})
	}
}
