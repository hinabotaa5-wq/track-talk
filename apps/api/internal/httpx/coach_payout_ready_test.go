package httpx

import (
	"testing"

	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/stripe"
)

func TestPayoutsReady(t *testing.T) {
	for _, tt := range []struct {
		name    string
		secret  string
		country string
		enabled bool
		want    bool
	}{
		{name: "domestic without Stripe", country: "JP", want: true},
		{name: "overseas without Stripe", country: "US", want: true},
		{name: "domestic without a payout account", secret: "sk_test", country: "JP", want: false},
		{name: "domestic with a payout account", secret: "sk_test", country: "JP", enabled: true, want: true},
		{name: "overseas without a payout account", secret: "sk_test", country: "US", want: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := &Server{stripe: stripe.Client{Secret: tt.secret}}
			coach := db.CoachProfile{CountryCode: tt.country, PayoutsEnabled: tt.enabled}
			if got := s.payoutsReady(coach); got != tt.want {
				t.Errorf("payoutsReady = %t, want %t", got, tt.want)
			}
		})
	}
}
