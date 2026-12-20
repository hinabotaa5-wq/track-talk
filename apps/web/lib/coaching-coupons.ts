import { displayCouponAmount } from "./format";
import { L } from "./i18n";

export type CouponItem = {
  id: string | null;
  kind: "fixed" | "percentage";
  amount_yen: number;
  discount_percent: number | null;
  expires_at: string | null;
};

export type CouponSummary = { available: number; next_expires_at: string | null; amount_yen: number; terms?: string; items?: CouponItem[]; pending?: CouponItem[]; offset_yen?: number; offset_usd_cents?: number };

// GET /v1/me/coaching/coupons の応答（本体 #1909 でチケット残高の取得口から分離）。
export type CouponAccount = {
  coupons: CouponSummary | null;
};

// 使えるクーポンの枚数（サマリが取れない・古い API では 0）。
export function couponCount(summary: Pick<CouponAccount, "coupons"> | null | undefined): number {
  return summary?.coupons?.items?.length ?? summary?.coupons?.available ?? 0;
}

// クーポンを使ったときの支払額（0円未満にはしない）。API の couponCashPrice と同じ。
export function couponCashPrice(priceYen: number, couponYen: number): number {
  return Math.max(priceYen - couponYen, 0);
}

// 発行済みの固定額クーポンだけに適用する。
export const legacyCouponMinPriceYen = 3000;

export function couponItems(summary?: CouponSummary | null): CouponItem[] {
  if (summary?.items) return summary.items;
  // API の切り替え前は期限が最も早い固定額1枚だけが分かる。
  if (!summary?.available || summary.amount_yen <= 0) return [];
  return [{ id: null, kind: "fixed", amount_yen: summary.amount_yen, discount_percent: null, expires_at: summary.next_expires_at }];
}

export function couponLabel(coupon: CouponItem) {
  return coupon.kind === "percentage"
    ? L("{v0}%OFFクーポン", { v0: coupon.discount_percent ?? 20 })
    : L("¥{v0}クーポン", { v0: displayCouponAmount(coupon.amount_yen) });
}

export function pricedCouponOptions(summary: CouponSummary | null | undefined, price: number) {
  return couponItems(summary).map((coupon) => ({
    coupon,
    discount: Math.max(0, (coupon.kind === "percentage"
      ? Math.floor(price * (coupon.discount_percent ?? 20) / 100)
      : Math.min(price, coupon.amount_yen)) - (summary?.offset_yen ?? 0)),
    usable: coupon.kind === "percentage" || price >= legacyCouponMinPriceYen,
  })).sort((a, b) => Number(b.usable) - Number(a.usable) || b.discount - a.discount ||
    (a.coupon.expires_at && b.coupon.expires_at ? Date.parse(a.coupon.expires_at) - Date.parse(b.coupon.expires_at) : 0));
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
  discount_percent?: number | null;
  amount_yen?: number | null;
  two_coupons?: boolean;
  pending_count?: number;
  available_count?: number;
  offset_yen?: number;
  offset_usd_cents?: number;
};
