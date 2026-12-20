import { expect, it, vi } from "vitest";
import EnglishCoachRequestPage from "./page";

const redirect = vi.hoisted(() => vi.fn());
vi.mock("next/navigation", () => ({ redirect }));

// 本体 #2096: 英語の入口 /en/coach/requests/[id] は実体の依頼詳細へ転送する
// （表示言語はブラウザ言語の自動判定で決まる）。
it("/en/coach/requests/[id] は /coach/requests/[id] へ転送する", async () => {
  await EnglishCoachRequestPage({ params: Promise.resolve({ id: "abc-123" }) });
  expect(redirect).toHaveBeenCalledWith("/coach/requests/abc-123");
});
