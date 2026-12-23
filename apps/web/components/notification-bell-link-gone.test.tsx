/** @vitest-environment jsdom */
// 契約の相手が退会して行き先の契約が消えた通知（API の link_gone=true）。
// リンクにせず「相手は退会済み」と出し、押しても遷移せず既読にだけする。ほかの通知は従来どおりリンク。
import { act, type ComponentProps } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { NotificationBell } from "./notification-bell";

vi.mock("@/lib/app-badge", () => ({ applyAppBadge: vi.fn(), clearAppBadge: vi.fn() }));
vi.mock("./auth-provider", () => ({ useAuth: () => ({ token: "test-token", session: { user: { id: "user-1" } } }) }));
vi.mock("next/navigation", () => ({ usePathname: () => "/", useRouter: () => ({ replace: () => {} }) }));
vi.mock("next/link", () => ({
  default: ({ href, children, onClick }: ComponentProps<"a"> & { href: string }) => (
    <a href={href} onClick={(event) => { event.preventDefault(); onClick?.(event); }}>{children}</a>
  ),
}));
vi.mock("next/dynamic", () => ({ default: () => () => null }));

const apiFetch = vi.fn();
vi.mock("@/lib/api", () => ({
  apiFetch: (...args: unknown[]) => apiFetch(...args),
  apiErrorText: (_err: unknown, fallback: string) => fallback,
}));

type Item = { id: string; kind: string; title: string; read: boolean; url: string; created_at: string; link_gone?: boolean };
let serverItems: Item[] = [];
const unreadCount = () => serverItems.filter((item) => !item.read).length;

let root: Root;
let container: HTMLDivElement;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  apiFetch.mockReset();
  serverItems = [
    { id: "gone", kind: "message", title: "コーチからメッセージが届きました", read: false, url: "/coaching/personal/11111111-1111-4111-8111-111111111111", created_at: "2026-12-20T00:00:00Z", link_gone: true },
    { id: "alive", kind: "message", title: "パーソナル指導に新しいメッセージ", read: false, url: "/coaching/personal/22222222-2222-4222-8222-222222222222", created_at: "2026-12-19T00:00:00Z", link_gone: false },
    // 旧 API の応答（link_gone なし）は従来どおりリンク。
    { id: "legacy", kind: "message", title: "お知らせ", read: false, url: "/memo", created_at: "2026-12-18T00:00:00Z" },
  ];
  apiFetch.mockImplementation(async (path: string) => {
    if (path.startsWith("/v1/me/notifications/") && path.endsWith("/read")) {
      const id = path.split("/")[4];
      serverItems = serverItems.map((item) => (item.id === id ? { ...item, read: true } : item));
      return {};
    }
    if (path.startsWith("/v1/me/notifications")) {
      return { unread_count: unreadCount(), badge_count: unreadCount(), notifications: serverItems, meta: { page: 1, per_page: 20, total: serverItems.length } };
    }
    return {};
  });
  container = document.createElement("div");
  document.body.appendChild(container);
  root = createRoot(container);
});
afterEach(async () => {
  await act(async () => root.unmount());
  container.remove();
});

async function openBell() {
  await act(async () => root.render(<NotificationBell />));
  await act(async () => (container.querySelector("button") as HTMLElement).click());
  await act(async () => {});
}

describe("相手が退会した契約の通知", () => {
  it("一覧は表示でき、消えた契約の通知だけリンクを外して退会済みと出す", async () => {
    await openBell();
    const items = [...document.querySelectorAll("li")];
    expect(items).toHaveLength(3);
    const gone = document.querySelector('[data-testid="notification-link-gone"]');
    expect(gone?.tagName).toBe("BUTTON");
    expect(gone?.textContent).toContain("相手が退会したため、このページは表示できません");
    expect(gone?.closest("a")).toBeNull();
    expect(items[0].querySelector("a")).toBeNull();
    // 相手が残っている契約・旧 API の行は従来どおりのリンク。
    expect(items[1].querySelector("a")?.getAttribute("href")).toBe("/coaching/personal/22222222-2222-4222-8222-222222222222");
    expect(items[2].querySelector("a")?.getAttribute("href")).toBe("/memo");
    expect(document.querySelectorAll('[data-testid="notification-link-gone"]')).toHaveLength(1);
  });

  it("押しても遷移せず、既読にして未読数を減らす。パネルは開いたまま", async () => {
    await openBell();
    expect(container.querySelector("button")?.getAttribute("aria-label")).toContain("未読3件");
    await act(async () => (document.querySelector('[data-testid="notification-link-gone"]') as HTMLElement).click());
    await act(async () => {});
    expect(apiFetch).toHaveBeenCalledWith("/v1/me/notifications/gone/read", expect.objectContaining({ method: "POST" }));
    expect(container.querySelector("button")?.getAttribute("aria-label")).toContain("未読2件");
    const gone = document.querySelector('[data-testid="notification-link-gone"]');
    expect(gone).not.toBeNull();
    expect(gone?.textContent).toContain("既読");
  });

  it("既読の行をもう一度押しても既読化を送らない", async () => {
    serverItems = serverItems.map((item) => (item.id === "gone" ? { ...item, read: true } : item));
    await openBell();
    apiFetch.mockClear();
    await act(async () => (document.querySelector('[data-testid="notification-link-gone"]') as HTMLElement).click());
    expect(apiFetch).not.toHaveBeenCalled();
  });

  it("相手が残っている契約の通知は従来どおり開いて既読にする", async () => {
    await openBell();
    const alive = [...document.querySelectorAll("li")][1].querySelector("a") as HTMLElement;
    await act(async () => alive.click());
    await act(async () => {});
    expect(apiFetch).toHaveBeenCalledWith("/v1/me/notifications/alive/read", expect.objectContaining({ method: "POST" }));
  });
});
