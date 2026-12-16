import { expect, it } from "vitest";
import { couponCashPrice, couponCount, initialReviewPayment, parseReviewPayParam } from "./coaching-coupons";

// 本体 #1031：クーポンの支払額と、入口の指定（?pay=coupon）。
it("クーポンの支払額は価格から額面を引き、0円未満にしない", () => {
  expect(couponCashPrice(1000, 500)).toBe(500);
  expect(couponCashPrice(2000, 500)).toBe(1500);
  expect(couponCashPrice(500, 500)).toBe(0);
  expect(couponCashPrice(300, 500)).toBe(0);
});

it("?pay=coupon はクーポンがあるときだけクーポンにし、なければカードに直す", () => {
  const withCoupons = (n: number) => ({ coupons: { available: n, next_expires_at: null, amount_yen: 2000 } });
  expect(parseReviewPayParam("coupon")).toBe("coupon");
  expect(initialReviewPayment(withCoupons(1), "coupon")).toBe("coupon");
  expect(initialReviewPayment(withCoupons(0), "coupon")).toBe("card");
  expect(initialReviewPayment(withCoupons(1), "card")).toBe("card");
  // 指定がなく、クーポンがあればクーポン。
  expect(initialReviewPayment(withCoupons(1), null)).toBe("coupon");
  expect(initialReviewPayment(withCoupons(0), null)).toBe("card");
  // 取得に失敗したらカード。
  expect(initialReviewPayment(null, null)).toBe("card");
  expect(initialReviewPayment(null, "coupon")).toBe("card");
});

it("入口の指定は card / coupon だけを受け取る", () => {
  expect(parseReviewPayParam("card")).toBe("card");
  for (const v of [null, undefined, "", "tickets", "normal", "reward", "paypay", "COUPON"]) expect(parseReviewPayParam(v)).toBeNull();
});

it("クーポンの枚数はサマリが取れないとき 0", () => {
  expect(couponCount(null)).toBe(0);
  expect(couponCount(undefined)).toBe(0);
  expect(couponCount({ coupons: null })).toBe(0);
  expect(couponCount({ coupons: { available: 2, next_expires_at: null, amount_yen: 1000 } })).toBe(2);
});
