// 紹介特典のクーポン（本体 #1031、額面は #1623 で ¥1,000×2枚。既存の ¥2,000 もそのまま使える）。使える枚数・いちばん早い有効期限・額面・条件。
export type CouponSummary = { available: number; next_expires_at: string | null; amount_yen: number; terms?: string };

// GET /v1/me/coaching/coupons の応答（本体 #1909 でチケット残高の取得口から分離）。
export type CouponAccount = {
  coupons: CouponSummary | null;
};

// 使えるクーポンの枚数（サマリが取れない・古い API では 0）。
export function couponCount(summary: Pick<CouponAccount, "coupons"> | null | undefined): number {
  return summary?.coupons?.available ?? 0;
}

// クーポンを使ったときの支払額（0円未満にはしない）。API の couponCashPrice と同じ。
export function couponCashPrice(priceYen: number, couponYen: number): number {
  return Math.max(priceYen - couponYen, 0);
}

// 紹介特典クーポン1枚の額面と、クーポンを使える申込金額（割引前の価格）の下限（本体 #1623）。
// API の referralCouponYen・couponMinPriceYen と揃える。残高が取れないときの額面もこの値で出す。
export const referralCouponFaceYen = 1000;
export const couponMinPriceYen = 3000;
export function couponUsableForPrice(priceYen: number) {
  return priceYen >= couponMinPriceYen;
}

// コーチ詳細の入口から申込画面へ渡す支払いの初期値（?pay=）。coupon は紹介特典のクーポン（本体 #1031）。
export type ReviewPayParam = "card" | "coupon";
export function parseReviewPayParam(value: string | null | undefined): ReviewPayParam | null {
  return value === "card" || value === "coupon" ? value : null;
}

// 申込画面の支払い方法の初期値。入口の指定（?pay=）を優先し、クーポンが使えなくなっていたらカードに直す。
// 指定がなければ、クーポンが残っていればクーポン、なければカード。
export function initialReviewPayment(
  summary: Pick<CouponAccount, "coupons"> | null | undefined,
  pay: ReviewPayParam | null,
): "card" | "coupon" {
  const coupons = couponCount(summary);
  if (pay === "card") return "card";
  if (pay === "coupon") return coupons >= 1 ? "coupon" : "card";
  return coupons >= 1 ? "coupon" : "card";
}

export type Referral = {
  code: string;
  // false は終了した周（達成済み、または起点の支払いがなく無効になった周）。
  active: boolean;
  friend_count: number;
  granted_at: string | null;
  expires_at: string | null;
  // 本体 #1031：付与した特典の種類（coupon＝紹介特典のクーポン）。古い API では返らない。
  reward_kind?: "coupon" | null;
};
