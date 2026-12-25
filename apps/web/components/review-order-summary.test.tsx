/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, expect, it } from "vitest";
import { ReviewOrderSummary } from "./review-order-summary";
import type { ReviewRequest } from "@/lib/types";
import { installEnglish, setActiveLocale } from "@/lib/i18n";
import { en } from "@/lib/i18n-en";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
let container: HTMLDivElement | null = null;
afterEach(() => { container?.remove(); container = null; });

async function render(request: Partial<ReviewRequest>) {
  container = document.createElement("div");
  document.body.appendChild(container);
  const root = createRoot(container);
  await act(async () => root.render(<ReviewOrderSummary request={{ id: "r1", status: "awaiting_payment", ...request } as ReviewRequest} />));
  return container.textContent ?? "";
}

it("未払いの依頼に支払額・支払状態を出し、コーチ名は出さない（穴調査 13-3・本体 #984）", async () => {
  const text = await render({ requested_coach_name: "山田コーチ", base_price_yen: 3000, cash_price_yen: 1000, coupon_discount_yen: 2000, discount_kind: "coupon" });
  expect(text).not.toContain("山田コーチ");
  expect(text).toContain("お支払い額: 1,000円（税込）");
  expect(text).toContain("（クーポンで2,000円引き）");
  expect(text).toContain("お支払い: まだです");
});

it("確定済みの依頼は「確定済み」、仮押さえ中はその旨を出す（本体 #2282）", async () => {
  const text = await render({ status: "in_review", base_price_yen: 1500, cash_price_yen: 1500, payment: { status: "captured" } as ReviewRequest["payment"] });
  expect(text).toContain("お支払い額: 1,500円（税込）");
  expect(text).toContain("お支払い: 確定済み");
  const held = await render({ status: "in_review", base_price_yen: 1500, cash_price_yen: 1500, payment: { status: "authorized" } as ReviewRequest["payment"] });
  expect(held).toContain("お支払い: 仮押さえ中（回答が返った時に確定）");
});

it("返金・取消済みの支払いを区別する", async () => {
  const text = await render({ status: "expired", cash_price_yen: 1500, payment: { status: "refunded" } as ReviewRequest["payment"] });
  expect(text).toContain("お支払い: 取り消し・返金済み");
});

// #2492：紹介コードの20%引きは「紹介コード割引（20%OFF）」、クーポンは従来どおり、種類が分からない古い依頼は「割引」とだけ出す。
it("割引の種類で注記を出し分け、紹介コード割引をクーポンと書かない（本体 #2492）", async () => {
  const referral = await render({ status: "in_review", base_price_yen: 5000, cash_price_yen: 4000, coupon_discount_yen: 1000, discount_kind: "referral_code" });
  expect(referral).toContain("（紹介コード割引（20%OFF）で1,000円引き）");
  expect(referral).not.toContain("クーポン");
  const coupon = await render({ status: "in_review", base_price_yen: 5000, cash_price_yen: 3000, coupon_discount_yen: 2000, discount_kind: "coupon" });
  expect(coupon).toContain("（クーポンで2,000円引き）");
  const unknown = await render({ status: "in_review", base_price_yen: 5000, cash_price_yen: 3000, coupon_discount_yen: 2000, discount_kind: null });
  expect(unknown).toContain("（割引2,000円）");
  expect(unknown).not.toContain("クーポン");
  expect(unknown).not.toContain("紹介コード");
  const none = await render({ status: "in_review", base_price_yen: 5000, cash_price_yen: 5000, coupon_discount_yen: 0, discount_kind: null });
  expect(none).not.toContain("引き");
  expect(none).not.toContain("割引");
});

it("英語表示でも割引の種類どおりに出す（本体 #2492）", async () => {
  installEnglish(en);
  setActiveLocale("en");
  try {
    const referral = await render({ status: "in_review", base_price_yen: 5000, cash_price_yen: 4000, coupon_discount_yen: 1000, discount_kind: "referral_code" });
    expect(referral).toContain("off with referral code discount (20% OFF)");
    expect(referral).not.toContain("coupon");
    const coupon = await render({ status: "in_review", base_price_yen: 5000, cash_price_yen: 3000, coupon_discount_yen: 2000, discount_kind: "coupon" });
    expect(coupon).toContain("off with coupon");
  } finally {
    setActiveLocale("ja");
  }
});

// #2487：米国（ドル払い）の依頼は、実際の請求（ドルの税込み総額・割引）と支払い状態を出し、円の金額と「なし」は出さない。
it("米国の依頼はドルの税込み総額と割引・支払い状態を出し、円の金額と「なし」を出さない（本体 #2487）", async () => {
  const usd = (p: Partial<NonNullable<ReviewRequest["usd_payment"]>>) => ({
    currency: "USD", price_cents: 5000, discount_cents: 0, discount_kind: null, tax_cents: 300, total_cents: 5300, status: "paid", ...p,
  }) as NonNullable<ReviewRequest["usd_payment"]>;
  const plain = await render({ status: "in_review", base_price_yen: undefined, payment: null, usd_payment: usd({}) });
  expect(plain).toContain("お支払い額: $53.00（税込）");
  expect(plain).toContain("お支払い: 支払い済み");
  expect(plain).not.toContain("円");
  expect(plain).not.toContain("なし");
  expect(plain).not.toContain("引き");

  const referral = await render({ status: "in_review", usd_payment: usd({ discount_cents: 1000, discount_kind: "referral_code", total_cents: 4240, tax_cents: 240 }) });
  expect(referral).toContain("お支払い額: $42.40（税込）");
  expect(referral).toContain("（紹介コード割引（20%OFF）で$10.00引き）");

  const coupon = await render({ status: "in_review", usd_payment: usd({ discount_cents: 650, discount_kind: "coupon", total_cents: 4671, tax_cents: 321 }) });
  expect(coupon).toContain("（クーポンで$6.50引き）");

  expect(await render({ status: "expired", usd_payment: usd({ status: "refunded" }) })).toContain("お支払い: 返金済み");
  expect(await render({ status: "expired", usd_payment: usd({ status: "refund_pending" }) })).toContain("お支払い: 返金手続き中");
  expect(await render({ status: "returned", usd_payment: usd({ status: "partially_refunded" }) })).toContain("お支払い: 一部返金済み");
});
