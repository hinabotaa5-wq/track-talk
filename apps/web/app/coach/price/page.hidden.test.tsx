/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { CoachPrices } from "@/lib/coach-price";
import CoachPricePage from "./page";

// 本体 #1234：添削項目・見本動画は当面すべて非表示。価格ページでは申請セクションを出さず、offers の取得も起きない。
// （フラグを戻したときの節の挙動は page.test.tsx がフラグを外して検証している。）
const replace = vi.fn();
vi.mock("next/navigation", () => ({ useRouter: () => ({ replace, push: vi.fn() }) }));
const auth = vi.hoisted(() => ({ session: { user: { id: "coach" } } as unknown, token: "token" as string | null, loading: false }));
vi.mock("@/components/auth-provider", () => ({ useAuth: () => auth }));
vi.mock("@/lib/features", async (original) => ({ ...await original<typeof import("@/lib/features")>(), coachingEnabled: true }));
const apiFetch = vi.fn();
const offersFetch = vi.fn();
vi.mock("@/lib/api", async (original) => ({
  ...await original<typeof import("@/lib/api")>(),
  apiFetch: (...args: unknown[]) => (String(args[0]).startsWith("/v1/coach/me/offers") ? offersFetch(...args) : apiFetch(...args)),
}));

function prices(): CoachPrices {
  return {
    min_price_yen: 500,
    default_price_yen: 1000,
    plans: [
      { plan: "standard", price_yen: 1000, is_default: true, pending: null, approved: null },
      { plan: "premium", price_yen: null, is_default: false, pending: null, approved: null },
    ],
  };
}

let root: Root;
let container: HTMLDivElement;
beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  container = document.createElement("div");
  document.body.appendChild(container);
  root = createRoot(container);
  apiFetch.mockReset();
  offersFetch.mockReset();
});
afterEach(async () => {
  await act(async () => root.unmount());
  container.remove();
});

it("価格の節は出すが、添削項目・見本動画の節は出さず、offers を取りに行かない（本体 #1234 W1）", async () => {
  apiFetch.mockResolvedValue(prices());
  await act(async () => root.render(<CoachPricePage />));
  expect(container.querySelector('section[aria-label="スタンダード"]')).not.toBeNull();
  expect(container.querySelector('section[aria-label="プレミアム"]')).not.toBeNull();
  expect(container.querySelector('section[aria-label="添削項目・見本動画"]')).toBeNull();
  expect(container.textContent).not.toContain("この内容で申請する");
  expect(offersFetch).not.toHaveBeenCalled();
});
