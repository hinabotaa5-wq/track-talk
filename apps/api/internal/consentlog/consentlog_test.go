package consentlog

import (
	"testing"
	"time"
)

func TestThresholdAge(t *testing.T) {
	cases := []struct {
		country, state string
		want           int
		ok             bool
	}{
		{"JP", "", 18, true},
		{"US", "CA", 18, true},
		{"US", "AL", 19, true},
		{"US", "NE", 19, true},
		{"US", "MS", 21, true},
		{"US", "", 0, false},
		{"GB", "", 0, false},
	}
	for _, c := range cases {
		got, ok := ThresholdAge(c.country, c.state)
		if got != c.want || ok != c.ok {
			t.Fatalf("%s/%s: got %d,%v want %d,%v", c.country, c.state, got, ok, c.want, c.ok)
		}
	}
}

func TestAssessBoundary(t *testing.T) {
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	// 18歳の誕生日当日は成人、前日は基準未満。
	a, err := Assess(time.Date(2008, 12, 13, 0, 0, 0, 0, time.UTC), "US", "CA", now)
	if err != nil || a.Result != ResultAdult || a.ThresholdAge != 18 {
		t.Fatalf("birthday: %+v %v", a, err)
	}
	a, err = Assess(time.Date(2008, 12, 14, 0, 0, 0, 0, time.UTC), "US", "CA", now)
	if err != nil || a.Result != ResultUnderage {
		t.Fatalf("day before: %+v %v", a, err)
	}
	// MSは21歳基準。20歳は基準未満。
	a, err = Assess(time.Date(2006, 1, 1, 0, 0, 0, 0, time.UTC), "US", "MS", now)
	if err != nil || a.Result != ResultUnderage || a.ThresholdAge != 21 {
		t.Fatalf("MS: %+v %v", a, err)
	}
	if _, err = Assess(now.AddDate(1, 0, 0), "US", "CA", now); err == nil {
		t.Fatal("future dob accepted")
	}
	if _, err = Assess(time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC), "GB", "", now); err == nil {
		t.Fatal("unsupported country accepted")
	}
}

func TestRetryAllowed(t *testing.T) {
	if !RetryAllowed(0) || !RetryAllowed(1) || RetryAllowed(2) || RetryAllowed(3) {
		t.Fatal("retry limit wrong")
	}
}

func TestRecordValidate(t *testing.T) {
	if err := (Record{Kind: "terms", Version: "terms-1", Language: "en", JudgmentResult: "consented"}).Validate(); err != nil {
		t.Fatal(err)
	}
	for _, r := range []Record{
		{Kind: "Terms", Version: "v", Language: "ja"},
		{Kind: "terms", Version: "", Language: "ja"},
		{Kind: "terms", Version: "v", Language: "fr"},
		{Kind: "terms", Version: "v", Language: "ja", JudgmentResult: "maybe"},
	} {
		if err := r.Validate(); err == nil {
			t.Fatalf("accepted %+v", r)
		}
	}
}

func TestRequiresReconsent(t *testing.T) {
	if RequiresReconsent(Residence{"JP", ""}, Residence{"jp", ""}) {
		t.Fatal("same residence")
	}
	if !RequiresReconsent(Residence{"JP", ""}, Residence{"US", "CA"}) {
		t.Fatal("country change")
	}
	if !RequiresReconsent(Residence{"US", "CA"}, Residence{"US", "MS"}) {
		t.Fatal("state change")
	}
}
