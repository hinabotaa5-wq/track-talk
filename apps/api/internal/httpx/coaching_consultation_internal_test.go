package httpx

import (
	"strings"
	"testing"
	"time"

	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/jst"
)

func TestConsultationDeliveryIndependentOfDeadlineGeneration(t *testing.T) {
	delivered := time.Date(2026, 11, 18, 0, 0, 0, 0, time.UTC)
	for _, window := range []time.Duration{48 * time.Hour, 24 * time.Hour} {
		for _, funding := range []string{"cash", "ticket"} {
			for _, elapsed := range []time.Duration{time.Hour, window + time.Minute} {
				respond, closed := delivered.Add(window), delivered.Add(elapsed)
				c := db.CoachingConsultation{Status: "expired", Funding: funding, RespondBy: &respond, ClosedAt: &closed}
				if funding == "cash" {
					c.PaidAt = &delivered
				}
				before := c
				// The one-hour case is early expiry after coach suspension, before the response deadline.
				oldResult := closed.After(respond.Add(-window))
				if got := reviewConsultationAttempted(c); !got || got != oldResult || !consultationReachedCoach(c) {
					t.Errorf("window=%v funding=%s elapsed=%v: attempt=%v old=%v", window, funding, elapsed, got, oldResult)
				}
				if c != before {
					t.Fatal("saved consultation changed")
				}
			}
		}
		respond, closed := delivered.Add(window), delivered
		late := db.CoachingConsultation{Status: "expired", Funding: "cash", RespondBy: &respond, ClosedAt: &closed, PaidAt: &delivered}
		if reviewConsultationAttempted(late) || consultationReachedCoach(late) {
			t.Errorf("late payment counted or visible with window %v", window)
		}
	}
	for _, c := range []db.CoachingConsultation{
		{Status: "expired", Funding: "cash"},
		{Status: "cancelled", Funding: "cash"},
		{Status: "draft", Funding: "ticket"},
		{Status: "awaiting_payment", Funding: "cash"},
	} {
		if reviewConsultationAttempted(c) {
			t.Errorf("unsent consultation counted: %+v", c)
		}
	}
}

func TestConsultationWorkOrderTwelveHoursAndSavedDeadline(t *testing.T) {
	now := time.Date(2026, 11, 18, 0, 0, 0, 0, time.UTC)
	c := db.CoachingConsultation{PriceYen: 500, SharePercent: 70}
	if got := consultationWorkOrderTerms(c, now).DeliverBy; !got.Equal(now.Add(12 * time.Hour)) {
		t.Fatalf("preview deadline %v", got)
	}
	legacy := now.Add(72 * time.Hour)
	c.AnswerBy = &legacy
	if got := consultationWorkOrderTerms(c, now).DeliverBy; !got.Equal(legacy) {
		t.Fatalf("saved legacy deadline changed: %v", got)
	}
}

func TestOverseasWorkOrderPaymentDeadlineBoundaries(t *testing.T) {
	tests := []struct {
		deliverBy time.Time
		wantDay   int
		wantMonth time.Month
	}{
		{time.Date(2026, time.January, 1, 0, 0, 0, 0, jst.Zone), 31, time.January},
		{time.Date(2026, time.January, 15, 0, 0, 0, 0, jst.Zone), 14, time.February},
		{time.Date(2026, time.January, 31, 0, 0, 0, 0, jst.Zone), 15, time.February},
	}
	for _, tt := range tests {
		got := overseasPayoutDate(tt.deliverBy)
		if got.Day() != tt.wantDay || got.Month() != tt.wantMonth {
			t.Errorf("deliverBy=%v got=%v want %v/%d", tt.deliverBy, got, tt.wantMonth, tt.wantDay)
		}
	}
}

func TestOverseasWorkOrderTermsCurrencyAndParty(t *testing.T) {
	now := time.Date(2026, time.December, 10, 13, 45, 0, 0, jst.Zone)
	deliverBy := time.Date(2026, time.December, 20, 12, 0, 0, 0, jst.Zone)
	for _, tt := range []struct {
		country  string
		currency string
	}{
		{"US", "USD"},
		{"GB", "GBP"},
	} {
		terms := buildOverseasWorkOrderTerms("Standard (100m). Answer the athlete's question in writing.", workFee{priceYen: 1000, share: 70}, deliverBy, now, tt.country, "Coach Alex")
		if len(terms.Items) != 9 {
			t.Fatalf("country=%s items=%d", tt.country, len(terms.Items))
		}
		parties := terms.Items[0].Value
		payment := terms.Items[7].Value
		if !strings.Contains(parties, "Hinata Nakakubo (中窪日向)") || !strings.Contains(parties, "Coach Alex") {
			t.Fatalf("country=%s parties=%q", tt.country, parties)
		}
		if !strings.Contains(payment, "in "+tt.currency) || !strings.Contains(payment, "earlier of") || !strings.Contains(payment, "30 days") || !strings.Contains(payment, "No minimum payout") || !strings.Contains(payment, "no carry-over") {
			t.Fatalf("country=%s payment=%q", tt.country, payment)
		}
		termsItem := terms.Items[8].Value
		if terms.Items[8].Label != "Terms" || !strings.Contains(termsItem, coachTermsVersion) || !strings.Contains(termsItem, usCoachAddendumVersion) {
			t.Fatalf("country=%s terms=%q", tt.country, termsItem)
		}
		if strings.Contains(payment, "Stripe") || strings.Contains(payment, "¥3,000") || strings.Contains(payment, "繰り越し") {
			t.Fatalf("country=%s leaked domestic payment text: %q", tt.country, payment)
		}
	}
}

func TestWorkOrderCalendarAndFallbackName(t *testing.T) {
	for _, tc := range []struct{ utc, normal, carry, overseas string }{
		{"2026-12-31T14:59:00Z", "2027年1月15日", "2027年2月15日", "2027-01-15"},
		{"2026-12-31T15:00:00Z", "2027年2月15日", "2027年3月15日", "2027-01-31"},
		{"2028-02-29T01:00:00Z", "2028年3月15日", "2028年4月15日", "2028-03-15"},
	} {
		deadline, err := time.Parse(time.RFC3339, tc.utc)
		if err != nil {
			t.Fatal(err)
		}
		fee := workFee{priceYen: 1000, share: 70}
		jp := buildWorkOrderTerms("test", fee, deadline, deadline.Add(-48*time.Hour), "  ")
		if jp.Items[0].Value != "中窪日向（TrackTalk運営者）／受託: 担当コーチ" || jp.PaymentDue.Format("2006年1月2日") != tc.normal || !strings.Contains(jp.Items[7].Value, tc.normal) || !strings.Contains(jp.Items[7].Value, tc.carry) {
			t.Fatal(jp)
		}
		en := buildOverseasWorkOrderTerms("test", fee, deadline, deadline.Add(-48*time.Hour), "GB", "Alex")
		if en.PaymentDue.Format("2006-01-02") != tc.overseas || !strings.Contains(en.Items[7].Value, "no later than "+tc.overseas) {
			t.Fatal(en)
		}
	}
}

func TestWorkOrderConsultationSavedShare(t *testing.T) {
	c := db.CoachingConsultation{PriceYen: 501, SharePercent: 65}
	for _, country := range []string{"JP", "US"} {
		terms := consultationTerms(c, time.Now(), country, "Alex")
		if terms.AmountYen != 325 || !strings.Contains(terms.Items[6].Value, "65%") || strings.Contains(terms.Items[6].Value, "70%") || strings.Contains(terms.Items[2].Value, "330") {
			t.Fatal(terms)
		}
	}
}

func TestWorkOrderLegacyEnglish(t *testing.T) {
	work := reviewServices(db.ReviewRequest{Plan: planPremium, AnswerMinLengthVersion: 1, Event: "100m"}, true, 2, 3)
	for _, part := range []string{"2 group", "3 video", "200 Japanese characters", "100 English words", "summary", "100 Japanese characters", "50 English words"} {
		if !strings.Contains(work, part) || strings.Contains(work, "photos") {
			t.Fatal(work)
		}
	}
}
