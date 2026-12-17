package salestax

import (
	"errors"
	"testing"
)

type stubProvider struct {
	bps    int64
	called bool
}

func (s *stubProvider) RateBps(state string, addr Address, base int64) (int64, error) {
	s.called = true
	return s.bps, nil
}

func addr(state, zip string) Address {
	return Address{Name: "Test User", Line1: "100 Main St", City: "City", State: state, ZIP: zip, Country: "US"}
}

// 確認画面で住所確定後にP・C・T・Aが表示され表示額=請求額であること。
func TestCalculateBuyerTaxableDisplayEqualsCharge(t *testing.T) {
	// KY 州6%（地方なし）。P=$50.00、C=$6.50、基礎$43.50、T=$2.61、A=$46.11。
	p := &stubProvider{bps: 600}
	q, err := Calculate(5000, 650, addr("KY", "40202"), true, p)
	if err != nil {
		t.Fatal(err)
	}
	if q.PriceCents != 5000 || q.CouponCents != 650 || q.TaxCents != 261 || q.TotalCents != 4611 {
		t.Fatalf("unexpected quote %+v", q)
	}
	if q.DisplayCents() != q.TotalCents {
		t.Fatalf("display %d != total %d", q.DisplayCents(), q.TotalCents)
	}
	if err := q.EnsureChargeMatches(4611); err != nil {
		t.Fatal(err)
	}
	if err := q.EnsureChargeMatches(4612); !errors.Is(err, ErrChargeMismatch) {
		t.Fatalf("want ErrChargeMismatch, got %v", err)
	}
	// SD Sioux Falls 6.2%。P=$100、C=$13、基礎$87、T=$5.39（539.4 half-up）、A=$92.39。
	q, err = Calculate(10000, 1300, addr("SD", "57103"), true, &stubProvider{bps: 620})
	if err != nil {
		t.Fatal(err)
	}
	if q.TaxCents != 539 || q.TotalCents != 9239 {
		t.Fatalf("unexpected SD quote %+v", q)
	}
}

// Stripe Taxコードで50州＋DCの期待結果表と一致すること。
func TestStripeExpectationTable(t *testing.T) {
	if got := len(AllRules()); got != 51 {
		t.Fatalf("rules = %d, want 51", got)
	}
	for _, rule := range AllRules() {
		for _, code := range CandidateCodes {
			want, ok := ExpectedStripeTaxCents(rule.Code, code)
			if !ok {
				t.Fatalf("no expectation for %s %s", rule.Code, code)
			}
			if err := VerifyStripeMeasurement(rule.Code, code, want); err != nil {
				t.Fatal(err)
			}
		}
	}
	// 実測の要点：一般役務はKYを取りこぼし、指導コードはNYでも課税される。
	if v, _ := ExpectedStripeTaxCents("KY", CodeGeneralServices); v != 0 {
		t.Fatalf("KY general = %d, want 0", v)
	}
	if v, _ := ExpectedStripeTaxCents("KY", CodeSportInstruction); v != 600 {
		t.Fatalf("KY sport = %d, want 600", v)
	}
	if v, _ := ExpectedStripeTaxCents("NY", CodeSportInstruction); v != 450 {
		t.Fatalf("NY sport = %d, want 450", v)
	}
	if CodeReproducesBuyerTaxable(CodeGeneralServices) {
		t.Fatal("general services must not reproduce SD+KY")
	}
	if !CodeReproducesBuyerTaxable(CodeSportInstruction) {
		t.Fatal("sport instruction must reproduce SD+KY")
	}
	if err := VerifyStripeMeasurement("KY", CodeSportInstruction, 0); err == nil {
		t.Fatal("mismatch must be reported")
	}
}

// 課税州で課税され非課税州・売主課税州で買主課税に混入しないこと。
func TestNoBuyerTaxLeakIntoSellerAndNonTaxableStates(t *testing.T) {
	for _, state := range []string{"HI", "NM", "AZ", "CA", "NY", "FL", "DE", "OR"} {
		p := &stubProvider{bps: 1000}
		q, err := Calculate(5000, 0, addr(state, "10001"), true, p)
		if err != nil {
			t.Fatalf("%s: %v", state, err)
		}
		if q.TaxCents != 0 || q.TotalCents != 5000 {
			t.Fatalf("%s: tax leaked into buyer tax: %+v", state, q)
		}
		if p.called {
			t.Fatalf("%s: rate provider must not be called (T=0 fixed by own table)", state)
		}
	}
	if len(UndeterminedStates()) == 0 {
		t.Fatal("undetermined states must remain until determination")
	}
}

// 未確定4州（WA・CT・AK・CO）は販売停止で、それぞれ購入不可。PA・WV は閾値未満で販売可。
// 判定表の分類が確定側へ更新されても、運営者の再開決定（販売停止一覧からの
// 除外）があるまで販売可能に切り替わらない。
func TestSuspendedStatesCannotPurchase(t *testing.T) {
	suspended := []string{"WA", "CT", "AK", "CO"}
	if got := SuspendedStates(); len(got) != len(suspended) {
		t.Fatalf("SuspendedStates = %v, want the 4 suspended states", got)
	}
	for _, state := range suspended {
		if !IsSuspended(state) {
			t.Fatalf("%s must be suspended", state)
		}
		if err := CheckSaleAllowed(state); !errors.Is(err, ErrStateSuspended) {
			t.Fatalf("%s: want ErrStateSuspended, got %v", state, err)
		}
		p := &stubProvider{bps: 600}
		if _, err := Calculate(5000, 0, addr(state, "10001"), true, p); !errors.Is(err, ErrStateSuspended) {
			t.Fatalf("%s: want ErrStateSuspended, got %v", state, err)
		}
		if p.called {
			t.Fatalf("%s: rate provider must not be called for a suspended state", state)
		}
	}
	// 判定表だけが確定（非課税）へ差し替わっても停止が優先する。
	orig := stateRules["WA"]
	updated := orig
	updated.Classification = ClassNonTaxable
	stateRules["WA"] = updated
	defer func() { stateRules["WA"] = orig }()
	if _, err := Calculate(5000, 0, addr("WA", "98101"), true, &stubProvider{bps: 0}); !errors.Is(err, ErrStateSuspended) {
		t.Fatalf("WA after table update: want ErrStateSuspended, got %v", err)
	}
	// 判定済み州だけが販売計算を通る。
	for _, state := range []string{"SD", "KY", "HI", "NM", "AZ", "CA", "DC", "FL", "IL", "NJ", "NY", "DE", "MT", "NH", "OR"} {
		if err := CheckSaleAllowed(state); err != nil {
			t.Fatalf("%s (determined) must be sale-allowed: %v", state, err)
		}
	}
	// PA（当局回答では課税、徴収開始前）・WV（課税該当性未確定）は閾値未満で販売可、税額0で率取得もしない。
	for _, state := range []string{"PA", "WV"} {
		if IsSuspended(state) {
			t.Fatalf("%s must not be suspended", state)
		}
		if err := CheckSaleAllowed(state); err != nil {
			t.Fatalf("%s (open under threshold) must be sale-allowed: %v", state, err)
		}
		p := &stubProvider{bps: 600}
		q, err := Calculate(5000, 0, addr(state, "10001"), true, p)
		if err != nil || q.TaxCents != 0 || q.TotalCents != 5000 {
			t.Fatalf("%s quote = %+v, err = %v; want tax 0 total 5000", state, q, err)
		}
		if p.called {
			t.Fatalf("rate provider must not be called for %s under threshold", state)
		}
	}
	if err := CheckSaleAllowed("XX"); !errors.Is(err, ErrUndeterminedState) {
		t.Fatalf("unknown state: want ErrUndeterminedState, got %v", err)
	}
}

// 税別注記が米国向け表示の価格の隣に付くこと。
func TestTaxNote(t *testing.T) {
	if got := TaxNote("US", "USD"); got != "+ tax" {
		t.Fatalf("US declared: %q", got)
	}
	if got := TaxNote("", "USD"); got != "+ tax" {
		t.Fatalf("undeclared USD: %q", got)
	}
	if got := TaxNote("JP", "JPY"); got != "" {
		t.Fatalf("JP: %q, want empty", got)
	}
	if got := TaxNote("", "JPY"); got != "" {
		t.Fatalf("undeclared JPY: %q, want empty", got)
	}
}

func TestAddressValidationAndNexus(t *testing.T) {
	if err := addr("KY", "40202-1234").Validate(); err != nil {
		t.Fatal(err)
	}
	for _, a := range []Address{
		{Name: "", Line1: "x", City: "y", State: "KY", ZIP: "40202", Country: "US"},
		addr("XX", "40202"),
		addr("KY", "4020"),
		{Name: "x", Line1: "y", City: "z", State: "KY", ZIP: "40202", Country: "JP"},
	} {
		if err := a.Validate(); !errors.Is(err, ErrInvalidAddress) {
			t.Fatalf("want ErrInvalidAddress for %+v, got %v", a, err)
		}
	}
	// KY 閾値$100,000。80%で登録着手通知、到達で超過。
	a, err := AssessNexus("KY", 8000000, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !a.Notify50 || !a.Notify80 || a.Exceeded || !a.RegisterAtThreshold {
		t.Fatalf("unexpected nexus assessment %+v", a)
	}
	// PA は当局回答で課税として扱い、閾値到達時は登録・徴収（止めない）。
	pa, err := AssessNexus("PA", 8000000, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !pa.Notify80 || pa.Exceeded || !pa.RegisterAtThreshold {
		t.Fatalf("unexpected PA nexus assessment %+v", pa)
	}
	a, err = AssessNexus("KY", 10000000, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !a.Exceeded {
		t.Fatalf("want exceeded at threshold: %+v", a)
	}
	// CT は金額かつ200取引（AND）。
	a, err = AssessNexus("CT", 10000000, 199)
	if err != nil {
		t.Fatal(err)
	}
	if a.Exceeded {
		t.Fatalf("CT AND threshold must not exceed on amount alone: %+v", a)
	}
}

func TestOpenUnderThreshold(t *testing.T) {
	open, pending := 0, 0
	for _, r := range AllRules() {
		switch r.Code {
		case "AK", "CT", "CO", "WA", "NV":
			continue
		}
		open++
		if r.ExpectedNonTaxable {
			pending++
			if !r.RegisterAtThreshold || !r.OpenUnderThreshold || r.Classification != ClassUndetermined {
				t.Fatal(r)
			}
		}
		p := &stubProvider{bps: 600}
		q, err := Calculate(5000, 0, addr(r.Code, "10001"), false, p)
		if err != nil || q.TaxCents != 0 || p.called || CheckSaleAllowed(r.Code) != nil {
			t.Fatal(r.Code, q, err)
		}
		if r.Classification == ClassBuyerTaxable {
			if _, err := Calculate(5000, 0, addr(r.Code, "10001"), true, nil); !errors.Is(err, ErrRateRequired) {
				t.Fatal(r.Code, err)
			}
		}
	}
	if open != 46 || pending != 29 {
		t.Fatal(open, pending)
	}
}
