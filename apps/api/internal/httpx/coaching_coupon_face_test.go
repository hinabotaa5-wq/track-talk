package httpx_test

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/hinata/track-talk/apps/api/internal/httpx"
)

// 本体 #1468 D-1（監査 S3-07）：紹介特典クーポンの割引率は、付与する DB 関数 coaching_grant_referral（最新は 000273）と、
// 出し直し・未使用への戻し・割引計算・画面の金額に使う API の referralCouponPercent の2か所にある。
// 付与の実体は DB 関数なので、migration を全部当てた DB の関数本体から割引率を読み、API の定数と一致することを確かめる。
// 割引率を変えるときは migration（関数の置き換え）と referralCouponPercent・referralRewardTerms を同じ PR で直す（直さないとこのテストが落ちる）。
func TestReferralCouponFaceMatchesGrantFunction(t *testing.T) {
	_ = setup(t)
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	var src string
	if err := conn.QueryRow(ctx, `SELECT prosrc FROM pg_proc WHERE proname = 'coaching_grant_referral'`).Scan(&src); err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`'referral',\s*0,\s*(\d+),\s*now\(\)`).FindAllStringSubmatch(src, -1)
	if len(m) != 1 {
		t.Fatalf("coaching_grant_referral の割引率が1か所に読めない（%d か所）:\n%s", len(m), src)
	}
	granted, err := strconv.Atoi(m[0][1])
	if err != nil {
		t.Fatal(err)
	}
	if granted != int(httpx.ReferralCouponPercentForTest) {
		t.Fatalf("DB の割引率 %d と API の referralCouponPercent %d が違う", granted, httpx.ReferralCouponPercentForTest)
	}
	face := fmt.Sprintf("%d%%OFFクーポン", granted)
	if !strings.HasPrefix(httpx.ReferralRewardTermsForTest, face) {
		t.Fatalf("referralRewardTerms %q が %q で始まらない", httpx.ReferralRewardTermsForTest, face)
	}
}
