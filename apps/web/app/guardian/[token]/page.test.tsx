/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import GuardianPage from "./page";

const api = vi.hoisted(() => vi.fn());
vi.mock("next/navigation", () => ({ useParams: () => ({ token: "consent-token" }) }));
vi.mock("@/lib/api", async (original) => ({
  ...(await original<typeof import("@/lib/api")>()),
  apiFetch: (...args: unknown[]) => api(...args),
}));

it("shows the proposal start date and inclusive 30-day period in the guardian consent notice", async () => {
  api.mockReset().mockResolvedValue({ status: "pending", can_consent: true, allow_publish: false });
  const container = document.createElement("div");
  const root = createRoot(container);
  try {
    await act(async () => root.render(<GuardianPage />));

    const text = container.textContent;
    expect(text).toContain("コーチの提案に記載された開始日から始まります");
    expect(text).toContain("開始日と終了日は契約に記録され、期間は開始日と終了日を含む30日間です");
    expect(text).not.toContain("お支払いが済んだ時から期間が始まります");
    expect(text).toContain("同意後に保護者の方がクレジットカードでお支払い");
    const planConsent = container.querySelector("section ol li:first-child")?.textContent;
    expect(planConsent).toContain("コーチによる1ヶ月間の継続サポート）を利用することに同意します");
    expect(planConsent).toContain("質問や動画のやりとりは、プランの料金に含まれます");
    expect(planConsent).toContain("別料金の追加相談はありません");
    expect(planConsent).not.toContain("と、その追加相談");
    expect(container.querySelector('button[type="submit"]')?.textContent).toBe("同意する");
    // リンクの期限と、期限切れのときの送り直し手順をページにも書く。
    expect(text).toContain("このページのリンクは発行から30日間有効です");
    expect(text).toContain("/me/coaching");
  } finally {
    await act(async () => root.unmount());
  }
});

it("失効したリンクでは、期限と送り直しの手順と再読み込みを出す", async () => {
  const { ApiRequestError } = await import("@/lib/api");
  api.mockReset().mockRejectedValue(
    new ApiRequestError(404, { error: { code: "not_found", message: "このリンクは使えません（リンクの有効期限は発行から30日です）。お子さまにTrackTalkへログインしてもらい、「継続プランの準備」ページ（/me/coaching）から新しいリンクをメールで送ってもらってください" } }),
  );
  const container = document.createElement("div");
  const root = createRoot(container);
  try {
    await act(async () => root.render(<GuardianPage />));
    const text = container.textContent;
    expect(text).toContain("このリンクは使えません");
    expect(text).toContain("リンクの有効期限（発行から30日）が過ぎている場合");
    expect(text).toContain("/me/coaching");
    expect([...container.querySelectorAll("button")].some((b) => b.textContent === "再読み込み")).toBe(true);
  } finally {
    await act(async () => root.unmount());
  }
});
