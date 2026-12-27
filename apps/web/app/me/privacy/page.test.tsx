/** @vitest-environment jsdom */
import { createElement } from "react";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { beforeEach, describe, expect, it, vi } from "vitest";
import PrivacyPage from "./page";

const { apiFetch } = vi.hoisted(() => ({ apiFetch: vi.fn() }));

vi.mock("next/navigation", () => ({
  useRouter: () => ({ replace: vi.fn() }),
}));
vi.mock("@/components/auth-provider", () => ({
  useAuth: () => ({ session: { user: {} }, token: "token", sessionLoading: false }),
}));
vi.mock("@/lib/api", () => ({
  apiFetch: (...args: unknown[]) => apiFetch(...args),
  apiErrorText: (_err: unknown, fallback: string) => fallback,
}));

async function renderPage() {
  const div = document.createElement("div");
  document.body.appendChild(div);
  let root: Root;
  await act(async () => {
    root = createRoot(div);
    root.render(createElement(PrivacyPage));
  });
  await act(async () => {});
  return {
    div,
    async unmount() {
      await act(async () => {
        root.unmount();
      });
      div.remove();
    },
  };
}

describe("PrivacyPage（M-13）", () => {
  beforeEach(() => {
    apiFetch.mockReset();
  });

  it("配信停止中ならその表示を出す", async () => {
    apiFetch.mockImplementation((path: string) =>
      Promise.resolve(path.includes("promotional") ? { opted_out: true } : { requests: [] }),
    );
    const view = await renderPage();
    try {
      expect(view.div.textContent).toContain("販促メールは配信停止中です");
    } finally {
      await view.unmount();
    }
  });

  it("請求一覧を読める言葉で出し、却下にだけ異議ボタンを出す", async () => {
    const denied = { id: "req-1", kind: "access", status: "denied", received_at: "2026-12-01T00:00:00Z", deadline: "2027-01-15T00:00:00Z", extended: true, appeal_received_at: null };
    const received = { id: "req-2", kind: "deletion", status: "received", received_at: "2026-12-02T00:00:00Z" };
    apiFetch.mockImplementation((path: string) =>
      Promise.resolve(path.includes("appeal") ? { ...denied, status: "appealed" } : path.includes("promotional") ? { opted_out: false } : { requests: [denied, received] }),
    );
    const view = await renderPage();
    try {
      expect(view.div.textContent).toContain("開示 / 却下");
      expect(view.div.textContent).toContain("期限延長済み");
      expect(view.div.textContent).toContain("回答期限");
      expect(view.div.textContent).toContain("削除 / 受付済み");
      expect(view.div.textContent).not.toContain("access / denied");
      const buttons = Array.from(view.div.querySelectorAll("button")).filter((b) => b.textContent?.includes("異議を申し立てる"));
      expect(buttons).toHaveLength(1);
      await act(async () => { buttons[0].click(); });
      await act(async () => {});
      expect(apiFetch).toHaveBeenCalledWith("/v1/me/privacy-requests/req-1/appeal", expect.objectContaining({ method: "POST" }));
      expect(view.div.textContent).toContain("開示 / 異議受付済み");
    } finally {
      await view.unmount();
    }
  });

  it("読込失敗を配信中と同じ表示にせず、再試行できる", async () => {
    apiFetch.mockRejectedValue(new Error("network"));
    const view = await renderPage();
    try {
      expect(view.div.textContent).toContain("読み込めませんでした");
      expect(view.div.textContent).not.toContain("販促メールは配信停止中です");
      apiFetch.mockImplementation((path: string) =>
        Promise.resolve(path.includes("promotional") ? { opted_out: true } : { requests: [] }),
      );
      const retry = Array.from(view.div.querySelectorAll("button")).find((b) =>
        b.textContent?.includes("もう一度読み込む"),
      );
      expect(retry).toBeTruthy();
      await act(async () => {
        retry!.click();
      });
      await act(async () => {});
      expect(view.div.textContent).toContain("販促メールは配信停止中です");
    } finally {
      await view.unmount();
    }
  });
});
