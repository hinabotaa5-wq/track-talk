package httpx_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/hinata/track-talk/apps/api/internal/httpx"
)

// #2088: 新規付与は20%OFF。API定数・文面・DBのgrant既定率が一致すること。
func TestReferralCouponFaceMatchesGrantFunction(t *testing.T) {
	_ = setup(t)
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	var def string
	if err := conn.QueryRow(ctx, `SELECT column_default FROM information_schema.columns
		WHERE table_name='referral_grants' AND column_name='discount_percent'`).Scan(&def); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(def, "20") || int(httpx.ReferralCouponPercentForTest) != 20 {
		t.Fatalf("grant default %q api percent %d", def, httpx.ReferralCouponPercentForTest)
	}
	face := fmt.Sprintf("%d%%OFFクーポン", 20)
	if !strings.HasPrefix(httpx.ReferralRewardTermsForTest, face) {
		t.Fatalf("referralRewardTerms %q が %q で始まらない", httpx.ReferralRewardTermsForTest, face)
	}
}
