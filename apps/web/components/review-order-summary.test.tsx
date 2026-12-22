/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, expect, it } from "vitest";
import { ReviewOrderSummary } from "./review-order-summary";
import type { ReviewRequest } from "@/lib/types";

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
  const text = await render({ requested_coach_name: "山田コーチ", base_price_yen: 3000, cash_price_yen: 1000, coupon_discount_yen: 2000 });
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
