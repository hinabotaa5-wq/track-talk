/** @vitest-environment jsdom */
import { act, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";

const mocks = vi.hoisted(() => ({ api: vi.fn() }));

vi.mock("next/navigation", () => ({ useParams: () => ({ id: "order1" }), useRouter: () => ({ replace: vi.fn() }) }));
vi.mock("next/link", () => ({ default: ({ href, children }: { href: string; children: ReactNode }) => <a href={href}>{children}</a> }));
vi.mock("@/components/auth-provider", () => ({ useAuth: () => ({ token: "t", session: { user: { id: "u" } }, sessionLoading: false }) }));
vi.mock("@/components/locale-provider", () => ({ useLocale: () => "ja" }));
vi.mock("@/lib/api", () => ({ apiFetch: mocks.api, apiErrorText: (_err: unknown, fallback: string) => fallback }));

import USDCheckoutStatusPage from "./page";

let container: HTMLDivElement;
let root: Root;
beforeEach(() => {
  (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  container = document.createElement("div");
  document.body.appendChild(container);
  root = createRoot(container);
});
afterEach(() => {
  act(() => root.unmount());
  container.remove();
  vi.useRealTimers();
  mocks.api.mockReset();
});

async function render() {
  await act(async () => root.render(<USDCheckoutStatusPage />));
  await act(async () => {});
}

// 本番点検 12/22：Stripe から戻った「確認中」の画面に次の行き先がなかった。
it("確認中は理由と申込みへの行き先を出し、少し待って取り直す", async () => {
  vi.useFakeTimers();
  mocks.api.mockResolvedValueOnce({ paid_at: null, total_cents: 950, expired: false })
    .mockResolvedValueOnce({ paid_at: "2026-12-22T00:00:00Z", total_cents: 950, expired: false });
  await render();
  expect(container.textContent).toContain("お支払いを確認中です。");
  expect(container.textContent).toContain("支払い画面を閉じた場合は、お支払いは行われていません。");
  expect(container.querySelector('a[href="/coaching"]')?.textContent).toBe("コーチを選んで申し込む");
  await act(async () => { vi.advanceTimersByTime(3000); });
  await act(async () => {});
  expect(mocks.api).toHaveBeenCalledTimes(2);
  expect(container.textContent).toContain("お支払いを確認しました。");
  expect(container.querySelector('a[href="/me/coaching/requests"]')?.textContent).toBe("添削の履歴を見る");
});

it("受付が終わった支払い画面は、支払われていないことと申し込み直す行き先を出す", async () => {
  mocks.api.mockResolvedValue({ paid_at: null, total_cents: 950, expired: true });
  await render();
  expect(container.textContent).toContain("お支払いは行われていません。");
  expect(container.querySelector('a[href="/coaching"]')?.textContent).toBe("コーチを選んで申し込む");
  expect(container.querySelector('a[href="/me/coaching/requests"]')).toBeNull();
});
