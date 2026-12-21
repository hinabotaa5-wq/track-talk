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

// CurrentDocumentVersionsForTest は currentDocumentVersions（3文書の同意の現行版）。
// 結合テストに版を書き写さず、定数を上げるだけで追随させる（本体 #1977）。
func CurrentDocumentVersionsForTest() map[string]string {
	return currentDocumentVersions()
}

// CloseCoachingForTest は OpenCoachingForTest で開けたゲートを閉じ直す（本番と同じ「提供を閉じている」状態にする）。
// 閉じる前に作られて残っている相談・契約が、閉じたあとに先へ進めないことを確かめるのに使う（本体 #2170）。
func CloseCoachingForTest(id uuid.UUID) {
	testCoachingOpenProfiles.Delete(id)
}
