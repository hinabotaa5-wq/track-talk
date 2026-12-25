/** @vitest-environment jsdom */
// コーチの対応中一覧（/coach/reviewing）。両プランとも同じ形で、相談文・動画・削除注記は出さない（本体 #2094）。
import { act, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { CoachRequestsSection } from "./coach-requests";
import { installEnglish, setActiveLocale } from "@/lib/i18n";
import { en } from "@/lib/i18n-en";
import type { CoachRequests } from "@/lib/types";

const apiFetch = vi.fn();
vi.mock("@/lib/api", async (original) => ({
  ...await original<typeof import("@/lib/api")>(),
  apiFetch: (...args: unknown[]) => apiFetch(...args),
}));
vi.mock("next/link", () => ({
  default: ({ href, children, ...props }: { href: string; children: ReactNode }) => (
    <a href={href} {...props}>{children}</a>
  ),
}));

const purged: CoachRequests = {
  offers: [],
  reviewing: [
    {
      id: "r1",
      tier: "coach",
      event: "100m",
      focus: [],
      question: "スタートの姿勢について",
      status: "in_review",
      due_at: "2026-11-18T03:00:00Z",
      created_at: "2026-11-17T03:00:00Z",
      videos_purged: true,
      coach_reward_yen: 350,
    },
  ],
};

let container: HTMLDivElement;
let root: Root;

beforeEach(() => {
  (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  container = document.createElement("div");
  document.body.appendChild(container);
  root = createRoot(container);
  apiFetch.mockResolvedValue(purged);
});

afterEach(() => {
  act(() => root.unmount());
  container.remove();
  apiFetch.mockReset();
  setActiveLocale("ja");
});

it("スタンダード行は種目・プラン印・返却期限・「依頼を開く」だけを出し、相談文と削除注記は出さない", async () => {
  setActiveLocale("ja");
  await act(async () => root.render(<CoachRequestsSection token="t" locale="ja" />));
  expect(container.querySelector('[data-testid="standard-badge"]')?.textContent).toBe("スタンダード");
  expect(container.textContent).toContain("100m");
  expect(container.textContent).toContain("返却期限:");
  // 本体 #2286：Start前は「未開始」、報酬額も出す。
  expect(container.textContent).toContain("状態: 未開始");
  expect(container.textContent).toContain("この依頼の報酬: 350円");
  expect(container.querySelector("a")?.textContent).toBe("依頼を開く");
  expect(container.textContent).not.toContain("スタートの姿勢について");
  expect(container.textContent).not.toContain("動画は削除済みです");
  expect(container.querySelector("video")).toBeNull();
});

it("英語では Standard・Reply deadline・Open request と出し、日本語を残さない", async () => {
  installEnglish(en);
  setActiveLocale("en");
  await act(async () => root.render(<CoachRequestsSection token="t" locale="en" />));
  expect(container.querySelector('[data-testid="standard-badge"]')?.textContent).toBe("Standard");
  expect(container.textContent).toContain("Reply deadline:");
  expect(container.textContent).toContain("Status: Not started");
  expect(container.textContent).toContain("Your earnings for this request: ¥350");
  expect(container.querySelector("a")?.textContent).toBe("Open request");
  expect(container.textContent).not.toContain("スタートの姿勢について");
});

// 本体 #1071 A4：対応中だけを scope=reviewing で取る。大きいサムネイル（動画）は出さない（本体 #2094）。
it("対応中だけを scope=reviewing で取り、動画URLがあっても一覧に動画を出さない", async () => {
  apiFetch.mockResolvedValue({
    offers: [],
    reviewing: [{
      ...purged.reviewing[0],
      videos_purged: false,
      video_url: "https://video.example/r1.mp4",
      thumbnail_url: "https://video.example/r1.jpg",
    }],
  } satisfies CoachRequests);
  setActiveLocale("ja");
  await act(async () => root.render(<CoachRequestsSection token="t" locale="ja" />));
  expect(apiFetch).toHaveBeenCalledWith("/v1/coach/requests?scope=reviewing", { token: "t" });
  expect(apiFetch.mock.calls.every(([path]) => path === "/v1/coach/requests?scope=reviewing")).toBe(true);
  expect(container.querySelector("video")).toBeNull();
  expect(container.querySelector("img")).toBeNull();
});

it("プレミアム行も同じ形で、プラン印だけがプレミアムになる", async () => {
  apiFetch.mockResolvedValue({
    offers: [],
    reviewing: [{ ...purged.reviewing[0], plan: "premium", videos_purged: false }],
  } satisfies CoachRequests);
  setActiveLocale("ja");
  await act(async () => root.render(<CoachRequestsSection token="t" locale="ja" />));
  expect(container.querySelector('[data-testid="premium-badge"]')?.textContent).toBe("プレミアム");
  expect(container.querySelector('[data-testid="standard-badge"]')).toBeNull();
  expect(container.textContent).toContain("返却期限:");
  expect(container.querySelector("a")?.textContent).toBe("依頼を開く");
  expect(container.textContent).not.toContain("スタートの姿勢について");
});

it("読み込みに失敗したらエラーと再試行を出し、再試行で一覧を取り直す", async () => {
  setActiveLocale("ja");
  apiFetch.mockRejectedValueOnce(new Error("network"));
  await act(async () => root.render(<CoachRequestsSection token="<redacted>" locale="ja" />));
  expect(container.querySelector('[role="alert"]')?.textContent).toBe("依頼を読み込めませんでした");
  const button = Array.from(container.querySelectorAll("button")).find((b) => b.textContent === "もう一度読み込む");
  expect(button).toBeTruthy();
  await act(async () => button?.click());
  expect(apiFetch).toHaveBeenCalledTimes(2);
  expect(container.querySelector("a")?.textContent).toBe("依頼を開く");
});

// #2487：ドルの依頼は円価格×70%を出さず、ドル建ての報酬記録の額を出す。記録が無ければ見込み額を出さない。
it("米国の依頼の報酬はドル建ての記録の額で出し、記録が無ければ円の見込み額を出さない（本体 #2487）", async () => {
  setActiveLocale("ja");
  const usd = (reward: { currency: "USD"; amount_minor: number } | null): CoachRequests => ({
    offers: [],
    reviewing: [{ ...purged.reviewing[0], id: "u1", coach_reward_yen: null, usd_order: true, coach_reward: reward }],
  });
  apiFetch.mockResolvedValue(usd({ currency: "USD", amount_minor: 5600 }));
  await act(async () => root.render(<CoachRequestsSection token="t" locale="ja" />));
  expect(container.textContent).toContain("この依頼の報酬: $56.00");
  expect(container.textContent).not.toContain("円");

  act(() => root.unmount());
  root = createRoot(container);
  apiFetch.mockResolvedValue(usd(null));
  await act(async () => root.render(<CoachRequestsSection token="t" locale="ja" />));
  expect(container.textContent).toContain("この依頼の報酬: ドル建てで別途確定します");
  expect(container.textContent).not.toContain("円");
});
