/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { en } from "@/lib/i18n-en";
import { installEnglish, setActiveLocale } from "@/lib/i18n";
import CoachFeedbackPage from "./page";

const replace = vi.fn();
const flags = vi.hoisted(() => ({ locale: "ja" as "ja" | "en" }));
vi.mock("next/navigation", () => ({ useRouter: () => ({ replace, push: vi.fn() }) }));
vi.mock("@/components/locale-provider", () => ({ useLocale: () => flags.locale }));
vi.mock("@/components/auth-provider", () => ({
  useAuth: () => ({ session: { user: { id: "coach" } }, token: "token", loading: false }),
}));
vi.mock("@/lib/features", async (original) => ({
  ...await original<typeof import("@/lib/features")>(),
  coachingEnabled: true,
}));
const apiFetch = vi.fn();
vi.mock("@/lib/api", async (original) => ({
  ...await original<typeof import("@/lib/api")>(),
  apiFetch: (...args: unknown[]) => apiFetch(...args),
}));

async function renderPage() {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  const container = document.createElement("div");
  document.body.appendChild(container);
  const root = createRoot(container);
  await act(async () => root.render(<CoachFeedbackPage />));
  return { container, root };
}

async function teardown(root: Root, container: HTMLDivElement) {
  await act(async () => root.unmount());
  container.remove();
  vi.unstubAllGlobals();
  vi.clearAllMocks();
  flags.locale = "ja";
  setActiveLocale("ja");
}

// C1 (#1883): 非匿名分は依頼リンク・種目・日付付き、匿名分（既存）は本文だけ。
it("非匿名分は依頼へのリンクと日付を出し、匿名分は本文だけを出す", async () => {
  apiFetch.mockImplementation(async (path: string) => {
    if (path !== "/v1/coach/feedback") throw new Error(`Unexpected request: ${path}`);
    return { feedbacks: [
      { id: "f1", body: "とても分かりやすかったです", anonymous: false, request_id: "review-1", event: "100m", created_at: "2026-12-15T01:00:00Z" },
      { id: "f2", body: "ドリルを続けます\n2行目", anonymous: true },
    ] };
  });
  const { container, root } = await renderPage();
  try {
    expect(apiFetch).toHaveBeenCalledWith("/v1/coach/feedback", { token: "token" });
    expect(container.querySelector("h1")?.textContent).toBe("感想");
    const items = Array.from(container.querySelectorAll("li"));
    expect(items[0].textContent).toContain("100m");
    expect(items[0].textContent).toContain("とても分かりやすかったです");
    expect(items[0].querySelector("a")?.getAttribute("href")).toBe("/coach/requests/review-1");
    expect(items[1].textContent).toBe("ドリルを続けます\n2行目");
    expect(items[1].querySelector("a")).toBeNull();
    expect(container.textContent).not.toContain("まだ感想はありません。");
  } finally {
    await teardown(root, container);
  }
});

// C2: 0件のときの案内。
it("0件のときは「まだ感想はありません。」を出す", async () => {
  apiFetch.mockResolvedValue({ feedbacks: [] });
  const { container, root } = await renderPage();
  try {
    expect(container.textContent).toContain("まだ感想はありません。");
    expect(container.querySelectorAll("li")).toHaveLength(0);
  } finally {
    await teardown(root, container);
  }
});

it("読み込めなかったときはエラーを出す", async () => {
  apiFetch.mockRejectedValue(new Error("network"));
  const { container, root } = await renderPage();
  try {
    expect(container.querySelector('[role="alert"]')?.textContent).toBe("感想を読み込めませんでした");
  } finally {
    await teardown(root, container);
  }
});

it("英語では見出しが Feedback になる", async () => {
  flags.locale = "en";
  installEnglish(en);
  setActiveLocale("en");
  apiFetch.mockResolvedValue({ feedbacks: [] });
  const { container, root } = await renderPage();
  try {
    expect(container.querySelector("h1")?.textContent).toBe("Feedback");
  } finally {
    await teardown(root, container);
  }
});

it("新しい文言には英訳がある", () => {
  for (const key of ["まだ感想はありません。", "感想を読み込めませんでした", "添削への感想"]) {
    expect(en[key]).toBeTruthy();
  }
});

it("読み込みに失敗したら再試行でき、上限200件に達したら打ち切りを出す", async () => {
  apiFetch.mockRejectedValueOnce(new Error("network"));
  const { container, root } = await renderPage();
  try {
    const button = Array.from(container.querySelectorAll("button")).find((b) => b.textContent === "もう一度読み込む");
    expect(button).toBeTruthy();
    apiFetch.mockResolvedValue({
      feedbacks: Array.from({ length: 200 }, (_, i) => ({ id: `f${i}`, body: `感想${i}`, anonymous: true })),
    });
    await act(async () => button?.click());
    expect(container.querySelector('[role="alert"]')).toBeNull();
    expect(container.textContent).toContain("最新200件を表示しています");
  } finally {
    await teardown(root, container);
  }
});
