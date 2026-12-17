package httpx

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/commerce"
	"github.com/hinata/track-talk/apps/api/internal/db"
)

func TestUSDCheckoutApplicationRetention(t *testing.T) {
	s := commerceTestServer(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	owner, other := uuid.New(), uuid.New()
	for _, tc := range []struct {
		id           string
		user         uuid.UUID
		hours        int
		closed, paid bool
	}{
		{"expired", owner, -24, false, false}, {"recent", owner, -23, false, false}, {"open", other, 1, false, false}, {"closed", other, 1, true, false}, {"paid", owner, -30, true, true},
	} {
		var paid *time.Time
		if tc.paid {
			paid = &now
		}
		if _, err := s.createCommerceOrder(ctx, commerceOrderInput{OrderID: tc.id, CoachID: uuid.New(), UserID: tc.user, Product: "standard", IsTest: commerce.No, State: commerce.OrderInProgress, PaidAt: paid}); err != nil {
			t.Fatal(err)
		}
		exp := now.Add(time.Duration(tc.hours) * time.Hour)
		if _, err := s.q.CreateUSDCheckout(ctx, db.CreateUSDCheckoutParams{OrderID: tc.id, RequestDigest: make([]byte, 32), Application: []byte(`{"question":"test"}`), VideoPublicIds: []string{"video"}, BillingState: "KY", BillingZip: "40001", DeclaredState: "KY", PriceCents: 100, TotalCents: 100, Language: "en", ReservedUntil: exp, StripeExpiresAt: exp}); err != nil {
			t.Fatal(err)
		}
		if tc.closed {
			if err := s.q.CloseUSDCheckout(ctx, tc.id); err != nil {
				t.Fatal(err)
			}
		}
	}
	check := func(id string, empty bool) {
		t.Helper()
		row, err := s.q.GetUSDCheckoutForUpdate(ctx, id)
		if err != nil || (string(row.Application) == "{}") != empty || row.BillingZip != "40001" || len(row.VideoPublicIds) != 1 || row.TotalCents != 100 {
			t.Fatalf("order=%s expected empty=%t err=%v", id, empty, err)
		}
	}
	for _, want := range []int64{2, 0} {
		n, err := s.q.ClearExpiredUSCheckoutApplications(ctx, now)
		if err != nil || n != want {
			t.Fatalf("cleanup=%d want=%d err=%v", n, want, err)
		}
	}
	check("expired", true)
	check("closed", true)
	check("recent", false)
	check("paid", false)
	check("open", false)
	if err := s.tx(ctx, func(q *db.Queries) error { return purgeAccount(ctx, q, owner) }); err != nil {
		t.Fatal(err)
	}
	check("recent", true)
	check("paid", true)
	check("open", false)
}
