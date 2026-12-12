package consentlog

import (
	"testing"
	"time"
)

// US-01: AL/NE 19歳未満、MS 21歳未満、その他18歳未満は登録できない。
func TestAssessStateThresholds(t *testing.T) {
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		state string
		dob   time.Time
		want  Result
	}{
		{"AL", time.Date(2008, 1, 1, 0, 0, 0, 0, time.UTC), ResultUnderage}, // 18歳
		{"AL", time.Date(2007, 12, 13, 0, 0, 0, 0, time.UTC), ResultAdult},  // 19歳当日
		{"NE", time.Date(2008, 1, 1, 0, 0, 0, 0, time.UTC), ResultUnderage},
		{"NE", time.Date(2007, 1, 1, 0, 0, 0, 0, time.UTC), ResultAdult},
		{"MS", time.Date(2006, 1, 1, 0, 0, 0, 0, time.UTC), ResultUnderage}, // 20歳
		{"MS", time.Date(2005, 12, 13, 0, 0, 0, 0, time.UTC), ResultAdult},  // 21歳当日
		{"CA", time.Date(2009, 1, 1, 0, 0, 0, 0, time.UTC), ResultUnderage}, // 17歳
		{"DC", time.Date(2008, 12, 13, 0, 0, 0, 0, time.UTC), ResultAdult},  // 18歳当日
	}
	for _, c := range cases {
		a, err := Assess(c.dob, "US", c.state, now)
		if err != nil || a.Result != c.want {
			t.Fatalf("%s: got %+v err %v want %s", c.state, a, err, c.want)
		}
	}
}

// US-01: 準州・米国外申告で登録・購入が止まる。
func TestTerritoryAndOutsideStopped(t *testing.T) {
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	adult := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, state := range []string{"PR", "GU", "VI", "AS", "MP", "XX", ""} {
		if _, err := Assess(adult, "US", state, now); err == nil {
			t.Fatalf("territory/unknown state %q accepted", state)
		}
	}
	for _, country := range []string{"GB", "CA", "AU", "DE", ""} {
		if _, err := Assess(adult, country, "", now); err == nil {
			t.Fatalf("outside country %q accepted", country)
		}
	}
	d := DecidePurchase(PurchaseGate{
		USPurchaseEnabled: true, AdultAssessed: true,
		Residence: Residence{Country: "US", State: "PR"},
	})
	if d.Allowed || d.Reason != "us_territory_not_supported" {
		t.Fatalf("territory purchase: %+v", d)
	}
	d = DecidePurchase(PurchaseGate{
		USPurchaseEnabled: true, AdultAssessed: true,
		Residence: Residence{Country: "GB"},
	})
	if d.Allowed {
		t.Fatalf("outside purchase allowed: %+v", d)
	}
}

// US-01: 米国購入スイッチ既定OFFで新規購入は止まり、既存注文履行は止まらない。
// 日本申告はスイッチによらず従来どおり。日本人のみ制限は置かない。
func TestPurchaseGateSwitch(t *testing.T) {
	us := Residence{Country: "US", State: "CA"}
	if d := DecidePurchase(PurchaseGate{Residence: us, AdultAssessed: true}); d.Allowed {
		t.Fatalf("switch off allowed: %+v", d)
	}
	if d := DecidePurchase(PurchaseGate{Residence: us, AdultAssessed: true, ExistingOrder: true}); !d.Allowed {
		t.Fatalf("existing order stopped: %+v", d)
	}
	if d := DecidePurchase(PurchaseGate{USPurchaseEnabled: true, Residence: us}); d.Allowed {
		t.Fatalf("unassessed allowed: %+v", d)
	}
	if d := DecidePurchase(PurchaseGate{USPurchaseEnabled: true, Residence: us, AdultAssessed: true}); !d.Allowed {
		t.Fatalf("assessed US adult stopped: %+v", d)
	}
	if d := DecidePurchase(PurchaseGate{Residence: Residence{Country: "JP"}}); !d.Allowed {
		t.Fatalf("JP stopped: %+v", d)
	}
	if d := DecidePurchase(PurchaseGate{}); d.Allowed {
		t.Fatalf("undeclared allowed: %+v", d)
	}
}

// US-01: 州変更の再判定完了まで購入資格が停止する。
func TestPurchaseGateReassessmentPending(t *testing.T) {
	d := DecidePurchase(PurchaseGate{
		USPurchaseEnabled: true, AdultAssessed: true, ReassessmentPending: true,
		Residence: Residence{Country: "US", State: "CA"},
	})
	if d.Allowed || d.Reason != "residence_reassessment_pending" {
		t.Fatalf("pending allowed: %+v", d)
	}
	// 進行中注文自体は履行する。
	d.ExistingOrder = true
	if got := DecidePurchase(PurchaseGate{
		USPurchaseEnabled: true, AdultAssessed: true, ReassessmentPending: true,
		ExistingOrder: true, Residence: Residence{Country: "US", State: "CA"},
	}); !got.Allowed {
		t.Fatalf("existing order during reassessment stopped: %+v", got)
	}
}
