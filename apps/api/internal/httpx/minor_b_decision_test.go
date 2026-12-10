package httpx

import (
	"testing"
	"time"

	"github.com/hinata/track-talk/apps/api/internal/db"
)

func TestMinorPurchaseAmountLimitBoundary(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.FixedZone("JST", 9*60*60))
	minorBirth := time.Date(2015, 1, 1, 0, 0, 0, 0, time.UTC)
	p := db.Profile{BirthMonth: &minorBirth}
	if err := requireMinorPurchaseAmount(p, 10000, now); err != nil {
		t.Fatalf("¥10,000 must be allowed: %v", err)
	}
	if err := requireMinorPurchaseAmount(p, 10001, now); err == nil {
		t.Fatal("¥10,001 must be rejected")
	}
	adults := db.Profile{BirthMonth: func() *time.Time { v := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC); return &v }()}
	if err := requireMinorPurchaseAmount(adults, 10001, now); err != nil {
		t.Fatalf("adult must not be limited: %v", err)
	}
}

func TestMinorUnder16Boundary(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.FixedZone("JST", 9*60*60))
	age15 := time.Date(2011, 6, 1, 0, 0, 0, 0, time.UTC)
	age16 := time.Date(2010, 1, 1, 0, 0, 0, 0, time.UTC)
	if !minorUnder16Required(db.Profile{BirthMonth: &age15}, now) {
		t.Fatal("birth_month under 16 must be required")
	}
	if minorUnder16Required(db.Profile{BirthMonth: &age16}, now) {
		t.Fatal("16-year-old must not be required")
	}
	year2010 := int32(2010)
	year2009 := int32(2009)
	if !minorUnder16Required(db.Profile{BirthYear: &year2010}, now) {
		t.Fatal("birth_year 16/possibly-under-16 must be required")
	}
	if minorUnder16Required(db.Profile{BirthYear: &year2009}, now) {
		t.Fatal("birth_year 17 must not be required")
	}
	if !minorUnder16Required(db.Profile{}, now) {
		t.Fatal("missing age must be safe-side required")
	}
}
