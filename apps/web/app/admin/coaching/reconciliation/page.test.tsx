/** @vitest-environment jsdom */
import { act, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import Page from "./page";

const mocks = vi.hoisted(() => ({ api: vi.fn() }));
vi.mock("next/link", () => ({ default: ({ href, children, className }: { href: string; children: ReactNode; className?: string }) => <a href={href} className={className}>{children}</a> }));
vi.mock("@/components/auth-provider", () => ({ useAuth: () => ({ token: "admin" }) }));
vi.mock("@/components/coaching-gate", () => ({ CoachingGate: ({ children }: { children: ReactNode }) => children }));
vi.mock("@/lib/api", async (original) => ({ ...await original<typeof import("@/lib/api")>(), apiFetch: (...args: unknown[]) => mocks.api(...args) }));
const healthy = {
  pending_consultation_refunds: 0, pending_support_refunds: 0, unpaid_coach_earnings: 3,
};
let container: HTMLDivElement;
let root: Root;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  mocks.api.mockReset();
  container = document.createElement("div"); document.body.appendChild(container); root = createRoot(container);
});
afterEach(async () => { await act(async () => root.unmount()); container.remove(); });

it("通常の送金待ち・返金待ちを会計の不一致として警告しない", async () => {
  mocks.api.mockResolvedValue(healthy);
  await act(async () => root.render(<Page />));
  expect(mocks.api).toHaveBeenCalledWith("/v1/admin/coaching/reconciliation", expect.objectContaining({ token: "admin" }));
  expect(container.querySelector('[role="alert"]')).toBeNull();
  expect(container.textContent).toContain("コーチへの送金待ち3件");
  expect(container.textContent).not.toContain("チケット");
});

it("再照合の失敗時は古い結果を表示し続けない", async () => {
  mocks.api.mockResolvedValueOnce(healthy);
  await act(async () => root.render(<Page />));
  expect(container.textContent).toContain("確認日時");
  mocks.api.mockRejectedValueOnce(new Error("offline"));
  await act(async () => container.querySelector("button")!.click());
  expect(container.querySelector('[role="alert"]')?.textContent).toContain("照合できませんでした");
  expect(container.textContent).not.toContain("確認日時");
});

// 本体 #1278 T3: 見た目を表の共通デザインにそろえる。
it("見出しは text-2xl、section は glass カード、末尾の導線は下線なしの行リンク", async () => {
  mocks.api.mockResolvedValue(healthy);
  await act(async () => root.render(<Page />));
  expect(container.querySelector("h1")!.className).toContain("text-2xl");
  const sections = Array.from(container.querySelectorAll("section"));
  expect(sections.length).toBe(1);
  for (const section of sections) expect(section.className).toContain("glass");
  const navLinks = Array.from(container.querySelectorAll("nav a"));
  expect(navLinks.length).toBe(1);
  for (const link of navLinks) {
    expect(link.className).not.toContain("underline");
    expect(link.className).toContain("rounded-xl");
    expect(link.querySelector("svg")).not.toBeNull();
  }
  expect(container.querySelector("nav")!.className).not.toContain("underline");
});
