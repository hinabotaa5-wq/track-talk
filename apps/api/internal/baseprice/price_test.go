package baseprice

import "testing"

var initial = Rates{160 * RateScale, 210 * RateScale}

func TestBaseCurrencyUnchangedAndUnifiedMinimum(t *testing.T) {
	for _, plan := range []string{"standard", "premium"} {
		for _, tc := range []struct {
			currency, country string
			amount            int64
		}{{"JPY", "JP", 5251}, {"USD", "US", 501}} {
			p := Price{tc.currency, tc.amount}
			q, err := Calculate(plan, &p, tc.country, Rates{}, false)
			if err != nil || !q.Available || q.Amount != tc.amount {
				t.Fatal(plan, tc, q, err)
			}
		}
		for _, currency := range []string{"JPY", "USD", "GBP"} {
			for _, amount := range []int64{0, 1, 6, 499, 500, 700, 3500} {
				err := Validate(plan, Price{currency, amount})
				if (err == nil) != (amount >= 500) {
					t.Fatal(plan, currency, amount, err)
				}
			}
		}
	}
}

func TestExactConversionBandsAndHalfUp(t *testing.T) {
	tests := []struct {
		currency string
		amount   int64
		country  string
		want     int64
	}{
		{"JPY", 1000, "US", 650},  // 6.25 tie, not binary/bankers rounding
		{"JPY", 1599, "US", 1000}, // <10 band rounds to10, never rounds again
		{"JPY", 1600, "US", 1000},
		{"JPY", 1679, "US", 1000}, {"JPY", 1680, "US", 1100},
		{"JPY", 15999, "US", 10000}, {"JPY", 16000, "US", 10000},
		{"JPY", 16400, "US", 10500},
		{"USD", 1874, "JP", 3000}, // 2998.4 is the lower band
		{"USD", 1875, "JP", 3000}, {"USD", 1906, "JP", 3000}, {"USD", 1907, "JP", 3100},
		{"USD", 6249, "JP", 10000}, {"USD", 6250, "JP", 10000}, {"USD", 6407, "JP", 10500},
		{"GBP", 2500, "US", 3300}, {"GBP", 2500, "JP", 5300},
	}
	for _, tc := range tests {
		p := Price{tc.currency, tc.amount}
		q, err := Calculate("standard", &p, tc.country, initial, false)
		if err != nil || q.Amount != tc.want {
			t.Errorf("%+v -> %+v (%v)", tc, q, err)
		}
	}
	// Exact micro-yen rates and a nonterminating cross-currency quotient. The
	// result is computed from the original ratio, without rounding GBP to yen.
	rates := Rates{160_000_001, 210_000_003}
	p := Price{"GBP", 2500}
	q, err := Calculate("standard", &p, "US", rates, false)
	if err != nil || q.Amount != 3300 {
		t.Fatal(q, err)
	}
}

func TestConvertedFloorAndPremiumGrossUnits(t *testing.T) {
	for _, plan := range []string{"standard", "premium"} {
		for _, tc := range []struct {
			p       Price
			country string
			want    int64
		}{{Price{"JPY", 500}, "US", 500}, {Price{"USD", 500}, "JP", 800}, {Price{"USD", 500}, "JP", 500}} {
			rates := initial
			if tc.want == 500 && tc.country == "JP" {
				rates.USDJPY = RateScale
			}
			q, err := Calculate(plan, &tc.p, tc.country, rates, false)
			if err != nil || q.Amount != tc.want {
				t.Fatal(plan, tc, q, err)
			}
			// At most six video units plus one summary, even if split maximally.
			if plan == "premium" && q.Amount/7 == 0 {
				t.Fatal("zero gross allocation", q)
			}
		}
	}
}

func TestUnavailableAndJapanOnlyException(t *testing.T) {
	q, err := Calculate("standard", nil, "US", initial, false)
	if err != nil || q.Available || q.Reason != "price_unconfirmed" {
		t.Fatal(q, err)
	}
	p := Price{"GBP", 2500}
	for _, tc := range []struct {
		country string
		active  bool
		want    int64
	}{{"JP", true, 5250}, {"US", true, 3300}, {"JP", false, 5300}} {
		q, err := Calculate("standard", &p, tc.country, initial, tc.active)
		if err != nil || q.Amount != tc.want {
			t.Fatal(tc, q, err)
		}
	}
	q, err = Calculate("standard", &p, "GB", initial, true)
	if err != nil || q.Available {
		t.Fatal("UK must not be opened", q, err)
	}
	p.Amount = 2600
	q, err = Calculate("standard", &p, "JP", initial, true)
	if err != nil || q.Amount != 5500 {
		t.Fatal("exception must match exact price", q, err)
	}
}

func TestDecimalInputAndInvalidData(t *testing.T) {
	for _, tc := range []struct {
		currency, amount string
		want             int64
	}{{"USD", "5.01", 501}, {"GBP", "25", 2500}, {"JPY", "1000", 1000}} {
		p, err := Parse(tc.currency, tc.amount)
		if err != nil || p.Amount != tc.want {
			t.Fatal(tc, p, err)
		}
	}
	for _, tc := range []struct{ currency, amount string }{{"JPY", "500.00"}, {"USD", "5.001"}, {"USD", "NaN"}, {"USD", "-5"}, {"CAD", "50"}, {"GBP", "0"}, {"USD", "1e8"}, {"USD", "99999999999999999"}} {
		if _, err := Parse(tc.currency, tc.amount); err == nil {
			t.Fatal(tc)
		}
	}
	p := Price{"USD", 1000}
	if _, err := Calculate("standard", &p, "JP", Rates{}, false); err == nil {
		t.Fatal("missing rate accepted")
	}
	for _, p := range []Price{{"CAD", 500}, {"JPY", 0}, {"JPY", 200_000_000_001}} {
		if Validate("standard", p) == nil {
			t.Fatal(p)
		}
	}
	if Validate("unknown", Price{"JPY", 500}) == nil {
		t.Fatal("unknown product")
	}
}
