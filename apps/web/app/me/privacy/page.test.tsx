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
