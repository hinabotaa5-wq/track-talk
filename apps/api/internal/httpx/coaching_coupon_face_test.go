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

// 本体 #1468 D-1（監査 S3-07）：紹介特典クーポンの額面は、付与する DB 関数 coaching_grant_referral（最新は 000222）と、
// 出し直し・未使用への戻し・割引計算・画面の金額に使う API の referralCouponYen の2か所にある。
// 付与の実体は DB 関数なので、migration を全部当てた DB の関数本体から付与額を読み、API の定数と一致することを確かめる。
// 額面を変えるときは migration（関数の置き換え）と referralCouponYen・referralRewardTerms を同じ PR で直す（直さないとこのテストが落ちる）。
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
	m := regexp.MustCompile(`'referral',\s*(\d+),\s*now\(\)`).FindAllStringSubmatch(src, -1)
	if len(m) != 1 {
		t.Fatalf("coaching_grant_referral の付与額が1か所に読めない（%d か所）:\n%s", len(m), src)
	}
	granted, err := strconv.Atoi(m[0][1])
	if err != nil {
		t.Fatal(err)
	}
	if granted != int(httpx.ReferralCouponYenForTest) {
		t.Fatalf("DB の付与額 %d と API の referralCouponYen %d が違う", granted, httpx.ReferralCouponYenForTest)
	}
	// 付与の通知と画面に出す条件の文言も同じ額面を書く（例：¥2,000クーポン）。
	face := fmt.Sprintf("¥%d,%03dクーポン", granted/1000, granted%1000)
	if granted < 1000 {
		face = fmt.Sprintf("¥%dクーポン", granted)
	}
	if !strings.HasPrefix(httpx.ReferralRewardTermsForTest, face) {
		t.Fatalf("referralRewardTerms %q が %q で始まらない", httpx.ReferralRewardTermsForTest, face)
	}
}
