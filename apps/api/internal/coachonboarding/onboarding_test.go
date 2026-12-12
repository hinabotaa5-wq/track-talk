package coachonboarding

import (
	"testing"
	"time"

	"github.com/hinata/track-talk/apps/api/internal/baseprice"
)

var testRates = baseprice.Rates{USDJPY: 160 * baseprice.RateScale, GBPJPY: 210 * baseprice.RateScale}

func qualifiedCoach(id string, approvedAt time.Time) Coach {
	return Coach{
		ID: id, ApprovedAt: &approvedAt, Registered: true, StandardPriceSet: true,
		Consent: true, ReceptionOn: true, PayoutReady: true, TaxDetermined: true,
	}
}

// 価格申請・承認後の新規注文のみに新価格が適用されること。
func TestApprovedPriceAppliesOnlyToNewOrders(t *testing.T) {
	current := baseprice.Price{Currency: "JPY", Amount: 1000}
	approvedAt := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	approved := &PriceApplication{
		Plan: PlanStandard, Price: baseprice.Price{Currency: "USD", Amount: 5000},
		Status: StatusApproved, ApprovedAt: &approvedAt,
	}
	// An order placed before approval keeps its snapshot forever.
	placed := baseprice.Quote{Currency: "USD", Amount: 650, Available: true}

	// While an order in progress at approval time remains, new orders
	// still use the current price.
	quote, err := NewOrderQuote(PlanStandard, &current, approved, 1, "US", testRates, false)
	if err != nil {
		t.Fatal(err)
	}
	if quote.Amount != 650 {
		t.Fatalf("before switching, new order = %d, want 650", quote.Amount)
	}

	// Once it finishes, new orders use the approved price.
	quote, err = NewOrderQuote(PlanStandard, &current, approved, 0, "US", testRates, false)
	if err != nil {
		t.Fatal(err)
	}
	if quote.Amount != 5000 {
		t.Fatalf("after switching, new order = %d, want 5000", quote.Amount)
	}
	if placed.Amount != 650 {
		t.Fatalf("placed order repriced to %d, want 650", placed.Amount)
	}

	// Pending, rejected, withdrawn, and superseded applications never
	// change the price, even with nothing in progress.
	for _, status := range []ApplicationStatus{StatusPending, StatusRejected, StatusWithdrawn, StatusSuperseded} {
		other := *approved
		other.Status = status
		if got := EffectiveBasePrice(&current, &other, 0); got == nil || *got != current {
			t.Fatalf("status %s changed effective price to %+v", status, got)
		}
	}

	// Approval procedure: only the operator approves or rejects a
	// pending application; the coach withdraws only while pending.
	if err := ValidateTransition(StatusPending, StatusApproved, ActorCoach); err == nil {
		t.Fatal("coach approved own application")
	}
	if err := ValidateTransition(StatusPending, StatusApproved, ActorAdmin); err != nil {
		t.Fatal(err)
	}
	if err := ValidateTransition(StatusApproved, StatusWithdrawn, ActorCoach); err == nil {
		t.Fatal("approved application withdrawn")
	}
	if err := ValidateTransition(StatusApproved, StatusApplied, ActorSystem); err != nil {
		t.Fatal(err)
	}
}

// 他通貨プレビューが月次レート換算と一致すること。
func TestPreviewMatchesMonthlyRateConversion(t *testing.T) {
	cases := []struct {
		name  string
		price baseprice.Price
		jp    int64
		us    int64
	}{
		{"JPY base", baseprice.Price{Currency: "JPY", Amount: 1000}, 1000, 650},
		{"USD base", baseprice.Price{Currency: "USD", Amount: 5000}, 8000, 5000},
		{"GBP base", baseprice.Price{Currency: "GBP", Amount: 2500}, 5300, 3300},
	}
	for _, tc := range cases {
		preview, err := Preview(PlanStandard, tc.price, testRates, false)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if preview["JP"].Amount != tc.jp || preview["US"].Amount != tc.us {
			t.Fatalf("%s preview = JP %d US %d, want JP %d US %d",
				tc.name, preview["JP"].Amount, preview["US"].Amount, tc.jp, tc.us)
		}
		// The preview is the same calculation a new order is quoted with.
		for _, country := range []string{"JP", "US"} {
			quote, err := baseprice.Calculate("standard", &tc.price, country, testRates, false)
			if err != nil {
				t.Fatal(err)
			}
			if preview[country] != quote {
				t.Fatalf("%s %s preview %+v != quote %+v", tc.name, country, preview[country], quote)
			}
		}
	}

	// The unified floor (JPY 500 / USD 5 / GBP 5) applies to both plans.
	for _, plan := range []Plan{PlanStandard, PlanPremium} {
		if _, err := Preview(plan, baseprice.Price{Currency: "USD", Amount: 499}, testRates, false); err == nil {
			t.Fatalf("%s preview accepted a price below the floor", plan)
		}
		if _, err := Preview(plan, baseprice.Price{Currency: "USD", Amount: 500}, testRates, false); err != nil {
			t.Fatalf("%s preview rejected the floor price: %v", plan, err)
		}
	}
}

// 容量満杯で購入ボタンが無効化され表示が実態と一致すること。
func TestCapacityFullDisablesStandardPurchase(t *testing.T) {
	coach := qualifiedCoach("a", time.Unix(1, 0))
	coach.CapacityLimit = 2
	coach.ActiveSingles = 1
	if entry := Display(coach); !entry.StandardPurchasable || entry.CapacityFull {
		t.Fatalf("below capacity: %+v", entry)
	}

	coach.ActiveSingles = 2
	entry := Display(coach)
	if entry.StandardPurchasable || !entry.CapacityFull || entry.Reason != "capacity_full" {
		t.Fatalf("at capacity: %+v", entry)
	}
	if !entry.Sellable {
		t.Fatalf("capacity full must not remove qualification: %+v", entry)
	}

	// No configured limit never fills.
	coach.CapacityLimit = 0
	coach.ActiveSingles = 100
	if entry := Display(coach); !entry.StandardPurchasable || entry.CapacityFull {
		t.Fatalf("unlimited capacity: %+v", entry)
	}
}

// 米国掲載順が承認順日次ローテーション（JST 0:00スナップショット）であること。
func TestUSListingDailyRotation(t *testing.T) {
	jst := time.FixedZone("JST", 9*60*60)
	launch := time.Date(2026, 12, 20, 15, 0, 0, 0, jst)
	base := time.Date(2026, 11, 14, 0, 0, 0, 0, time.UTC)
	var coaches []Coach
	for i, id := range []string{"c1", "c2", "c3", "c4", "c5", "c6", "c7"} {
		coaches = append(coaches, qualifiedCoach(id, base.Add(time.Duration(i)*24*time.Hour)))
	}
	// A capacity-full coach still counts in the rotation population.
	coaches[0].CapacityLimit = 1
	coaches[0].ActiveSingles = 1
	// An unqualified coach is not in the population.
	unqualified := qualifiedCoach("c8", base)
	unqualified.StandardPriceSet = false
	coaches = append(coaches, unqualified)

	ids := func(list []Coach) []string {
		out := make([]string, len(list))
		for i, c := range list {
			out[i] = c.ID
		}
		return out
	}
	day0 := ids(RotateUSOrder(coaches, launch, launch))
	if len(day0) != 7 || day0[0] != "c1" || day0[6] != "c7" {
		t.Fatalf("launch day order = %v", day0)
	}
	// The next JST day rotates left by one, whatever the time of day.
	next := time.Date(2026, 12, 21, 23, 59, 0, 0, jst)
	day1 := ids(RotateUSOrder(coaches, launch, next))
	if day1[0] != "c2" || day1[6] != "c1" {
		t.Fatalf("next day order = %v", day1)
	}
	// Seven days later the order returns to the approval order.
	week := ids(RotateUSOrder(coaches, launch, launch.AddDate(0, 0, 7)))
	if week[0] != "c1" {
		t.Fatalf("after one cycle order = %v", week)
	}
	// Same approval time ties break by coach ID.
	tied := []Coach{qualifiedCoach("b", base), qualifiedCoach("a", base)}
	if got := ids(RotateUSOrder(tied, launch, launch)); got[0] != "a" || got[1] != "b" {
		t.Fatalf("tie order = %v", got)
	}
	// No qualified coach means an empty listing.
	if got := RotateUSOrder([]Coach{unqualified}, launch, launch); len(got) != 0 {
		t.Fatalf("unqualified listing = %v", got)
	}

	// Intraday changes: the snapshot fixes membership and order. A coach
	// who turns reception off keeps their place but becomes
	// unpurchasable at once; a newly qualified coach waits for tomorrow.
	snapshot := coaches[:7]
	current := make([]Coach, len(snapshot))
	copy(current, snapshot)
	current[0].ReceptionOn = false
	current = append(current, qualifiedCoach("c9", base))
	entries := BuildUSListing(snapshot, current, launch, launch)
	if len(entries) != 7 {
		t.Fatalf("intraday listing has %d entries, want 7", len(entries))
	}
	if entries[0].CoachID != "c1" || entries[0].Sellable || entries[0].StandardPurchasable {
		t.Fatalf("intraday qualification loss: %+v", entries[0])
	}
	for _, entry := range entries {
		if entry.CoachID == "c9" {
			t.Fatal("newly qualified coach appeared before the next snapshot")
		}
	}
}

// 販売資格ありと現在購入可能が分離表示されること。
func TestSellableAndPurchasableAreSeparate(t *testing.T) {
	coach := qualifiedCoach("a", time.Unix(1, 0))
	coach.PremiumPriceSet = true
	coach.PremiumRewardRateSet = true
	coach.CapacityLimit = 1
	coach.ActiveSingles = 1

	// Qualified but capacity full: listed, single purchase disabled,
	// premium still purchasable with a queue notice.
	entry := Display(coach)
	if !entry.Sellable || entry.StandardPurchasable {
		t.Fatalf("qualified/full separation: %+v", entry)
	}
	if !entry.PremiumListed || !entry.PremiumPurchasable || !entry.PremiumQueueNotice {
		t.Fatalf("premium at capacity: %+v", entry)
	}

	// Undecided price: not qualified, reason shown, nothing purchasable.
	coach.ActiveSingles = 0
	coach.StandardPriceSet = false
	entry = Display(coach)
	if entry.Sellable || entry.StandardPurchasable || entry.PremiumListed || entry.Reason != "standard_price" {
		t.Fatalf("price undecided: %+v", entry)
	}

	// Undecided premium is not listed, but single reviews still sell.
	coach.StandardPriceSet = true
	coach.PremiumRewardRateSet = false
	entry = Display(coach)
	if !entry.StandardPurchasable || entry.PremiumListed || entry.PremiumPurchasable {
		t.Fatalf("premium undecided: %+v", entry)
	}

	// Reception off is a qualification gap, distinct from capacity.
	coach.ReceptionOn = false
	entry = Display(coach)
	if entry.Sellable || entry.Reason != "reception_off" || entry.CapacityFull {
		t.Fatalf("reception off: %+v", entry)
	}
}

// コーチ価格とプレミアム準備は開放ゲートにしない。
func TestLaunchGateExcludesCoachPriceAndPremium(t *testing.T) {
	required := []string{"a", "b"}
	a := qualifiedCoach("a", time.Unix(1, 0))
	b := qualifiedCoach("b", time.Unix(2, 0))
	// Price undecided, premium undecided, reception still off: the
	// launch is not blocked; the coach is just not purchasable yet.
	b.StandardPriceSet = false
	b.ReceptionOn = false
	if ready, missing := LaunchReady([]Coach{a, b}, required); !ready || len(missing) != 0 {
		t.Fatalf("launch blocked by price/premium/reception: %v", missing)
	}
	if Sellable(b) {
		t.Fatal("price-undecided coach must not be sellable")
	}

	// Tax determination still blocks, as does a missing coach.
	b.TaxDetermined = false
	ready, missing := LaunchReady([]Coach{a, b}, required)
	if ready || len(missing["b"]) != 1 || missing["b"][0] != "tax" {
		t.Fatalf("tax gate: ready=%v missing=%v", ready, missing)
	}
	if ready, _ := LaunchReady([]Coach{a}, required); ready {
		t.Fatal("missing required coach did not block launch")
	}
}
