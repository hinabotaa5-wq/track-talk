/** @vitest-environment jsdom */
import { createElement, act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { beforeEach, describe, expect, it, vi } from "vitest";
import AdminPrivacyPage from "./page";

const { apiFetch, confirm } = vi.hoisted(() => ({ apiFetch: vi.fn(), confirm: vi.fn() }));
vi.mock("@/components/auth-provider", () => ({ useAuth: () => ({ token: "token", sessionLoading: false }) }));
vi.mock("@/components/confirm-dialog", () => ({ useConfirm: () => confirm }));
vi.mock("@/lib/api", () => ({
  apiFetch: (...args: unknown[]) => apiFetch(...args),
  apiErrorText: (_err: unknown, fallback: string) => fallback,
}));

describe("AdminPrivacyPage", () => {
  beforeEach(() => { apiFetch.mockReset(); confirm.mockReset(); confirm.mockResolvedValue(true); });

  it("対応中と延長のボタンを対象状態にだけ出す", async () => {
    const received = { id: "req-1", user_id: "u1", kind: "access", status: "received", received_at: "2026-12-01T00:00:00Z", deadline: "2027-01-15T00:00:00Z", extended: false };
    const completed = { ...received, id: "req-2", status: "completed" };
    apiFetch.mockImplementation((path: string) => Promise.resolve(
      path.endsWith("/processing") ? { ...received, status: "processing" } : { requests: [received, completed] },
    ));
    const div = document.createElement("div");
    document.body.appendChild(div);
    let root: Root;
    await act(async () => { root = createRoot(div); root.render(createElement(AdminPrivacyPage)); });
    await act(async () => {});
    try {
      const buttons = Array.from(div.querySelectorAll("button"));
      expect(buttons.filter((b) => b.textContent?.includes("対応中にする"))).toHaveLength(1);
      expect(buttons.filter((b) => b.textContent?.includes("期限を90日に延長する"))).toHaveLength(1);
      await act(async () => { buttons.find((b) => b.textContent?.includes("対応中にする"))!.click(); });
      await act(async () => {});
      expect(apiFetch).toHaveBeenCalledWith("/v1/admin/privacy-requests/req-1/processing", expect.objectContaining({ method: "POST" }));
      expect(div.textContent).toContain("processing");
    } finally {
      await act(async () => { root!.unmount(); });
      div.remove();
    }
  });
});
