package httpx

import "github.com/google/uuid"

// テスト（package httpx_test）から非公開の値を参照するための別名。テストのビルドにだけ入る。

// ReferralCouponPercentForTest は referralCouponPercent（紹介特典クーポンの割引率）。
const ReferralCouponPercentForTest = referralCouponPercent

// ReferralRewardTermsForTest は referralRewardTerms（紹介特典クーポンの条件の文言）。
const ReferralRewardTermsForTest = referralRewardTerms

// OpenCoachingForTest は、その利用者にだけ Stripe 未設定でのスタンダード申込みとパーソナル指導のゲートを開ける
// （撤去したデモ参加フラグの代わり、本体 #1546）。本番のビルドには入らない。
func OpenCoachingForTest(id uuid.UUID) {
	testCoachingOpenProfiles.Store(id, struct{}{})
}
