/** @vitest-environment jsdom */
import { act, type ComponentProps } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { NotificationBell } from "./notification-bell";

// お知らせ通知の行き先（#1866）。規約改定は /terms へ、行き先の無い旧データは /posts/null にしない。

vi.mock("@/lib/app-badge", () => ({ applyAppBadge: () => {}, clearAppBadge: () => {} }));
vi.mock("./auth-provider", () => ({ useAuth: () => ({ token: "test-token" }) }));
vi.mock("next/navigation", () => ({ usePathname: () => "/", useRouter: () => ({ replace: () => {} }) }));
vi.mock("next/link", () => ({
  default: ({ href, children, onClick }: ComponentProps<"a"> & { href: string }) => (
    <a href={href} onClick={onClick}>{children}</a>
  ),
}));
vi.mock("next/dynamic", () => ({ default: () => () => null }));
vi.mock("@/components/locale-provider", () => ({ useLocale: () => "ja" }));

vi.mock("@/lib/api", () => ({
  apiFetch: async (path: string) => {
    if (path.startsWith("/v1/me/notifications") && !path.endsWith("/read")) {
      return {
        unread_count: 2,
        notifications: [
          { id: "n1", kind: "message", title: "規約改定のお知らせ", url: "/terms", post_id: null, review_request_id: null, read: false, created_at: "2026-12-15T00:00:00Z" },
          { id: "n2", kind: "message", title: "お知らせ", url: null, post_id: null, review_request_id: null, read: false, created_at: "2026-12-15T00:00:00Z" },
        ],
      };
    }
    return {};
  },
  apiErrorText: (_err: unknown, fallback: string) => fallback,
}));

let root: Root;
let container: HTMLDivElement;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  container = document.createElement("div");
  document.body.appendChild(container);
  root = createRoot(container);
});
afterEach(async () => {
  await act(async () => root.unmount());
  container.remove();
});

it("url が /terms の通知は /terms を指し、行き先の無い通知は / を指す", async () => {
  await act(async () => root.render(<NotificationBell />));
  await act(async () => (container.querySelector("button") as HTMLButtonElement).click());
  await act(async () => {});
  const hrefs = [...document.querySelectorAll("li a")].map((a) => a.getAttribute("href"));
  expect(hrefs).toEqual(["/terms", "/"]);
});
