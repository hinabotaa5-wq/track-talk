package httpx

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/auth"
)

// 本体 #2283：連絡先メールの事前入力は、支払う本人でログインしているときだけ。
func TestCheckoutContactEmail(t *testing.T) {
	payer := uuid.New()
	other := uuid.New()
	cases := []struct {
		name string
		ctx  context.Context
		want string
	}{
		{"本人", withUser(context.Background(), auth.Identity{UserID: payer, Email: " athlete@example.com "}), "athlete@example.com"},
		{"別人", withUser(context.Background(), auth.Identity{UserID: other, Email: "other@example.com"}), ""},
		{"メール無し", withUser(context.Background(), auth.Identity{UserID: payer}), ""},
		{"未ログイン", context.Background(), ""},
	}
	for _, tc := range cases {
		if got := checkoutContactEmail(tc.ctx, payer); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}
