package httpx

import (
	"strconv"

	"github.com/google/uuid"
)

// withCoachMetadata は、Checkout Session の metadata にコーチ別売上の合算に使う
// 識別子を足す（Issue #1755）。CreateCheckoutSession は metadata を
// payment_intent_data[metadata] にも同じく入れるため、PaymentIntent と、
// そこから作られる Charge にも残る。
//
//   - coach_id: 担当（未確定なら指名）コーチの UUID。支払い時点でコーチが
//     決まっていない依頼（指名なしの公開依頼）では付けない。監視側は欠落を
//     「対象外」として扱い、誤って誰かに合算しない。
//   - list_price: クーポン割引前の基礎額（請求通貨の最小単位。JPY は円、
//     USD はセント）。報酬相当額（基礎額×70%）はこの値から出す。割引分は
//     運営負担のため、Charge の amount（割引後）からは復元しない。
//
// 既存の kind・各種 ID キーは変えない（Webhook の振り分けと冪等性はそのまま）。
func withCoachMetadata(base map[string]string, coach *uuid.UUID, listPrice int64) map[string]string {
	out := make(map[string]string, len(base)+2)
	for k, v := range base {
		out[k] = v
	}
	if coach != nil && *coach != uuid.Nil {
		out["coach_id"] = coach.String()
	}
	out["list_price"] = strconv.FormatInt(listPrice, 10)
	return out
}

// paymentCoach は、支払い時点で報酬を受けるコーチを返す。担当が決まって
// いればそのコーチ、まだなら指名先、どちらもなければ nil。
func paymentCoach(assigned, requested *uuid.UUID) *uuid.UUID {
	if assigned != nil {
		return assigned
	}
	return requested
}
