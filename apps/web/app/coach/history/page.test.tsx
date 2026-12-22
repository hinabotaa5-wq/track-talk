/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { en } from "@/lib/i18n-en";
import { formatDateTime } from "@/lib/format";
import type { CoachReviewRequest } from "@/lib/types";
import CoachHistoryPage from "./page";

const replace = vi.fn();
vi.mock("next/navigation", () => ({ useRouter: () => ({ replace, push: vi.fn() }) }));
const auth = vi.hoisted(() => ({ session: { user: { id: "coach" } } as unknown, token: "token" as string | null, loading: false }));
vi.mock("@/components/auth-provider", () => ({ useAuth: () => auth }));
vi.mock("@/lib/features", async (original) => ({
  ...await original<typeof import("@/lib/features")>(),
  coachingEnabled: true,
}));
// 表示言語は LocaleProvider が決める。ここでは英語のテストだけ "en" にする（件数の行は t(locale, …) で出す。本体 #1233）。
const localeState = vi.hoisted(() => ({ locale: "ja" as "ja" | "en" }));
vi.mock("@/components/locale-provider", () => ({ useLocale: () => localeState.locale }));
const apiFetch = vi.fn();
vi.mock("@/lib/api", async (original) => ({
  ...await original<typeof import("@/lib/api")>(),
  apiFetch: (...args: unknown[]) => apiFetch(...args),
}));

function request(overrides: Partial<CoachReviewRequest>): CoachReviewRequest {
  return {
    id: "r1",
    tier: "coach",
    event: "100m",
    focus: [],
    question: "スタートを見てください",
    status: "returned",
    due_at: "2026-11-24T00:00:00Z",
    created_at: "2026-11-23T00:00:00Z",
    returned_at: "2026-11-24T03:00:00Z",
    video_url: "https://video.example/r1.mp4",
    thumbnail_url: "https://video.example/r1.jpg",
    videos_purged: false,
    ...overrides,
  };
}

// completed_count を渡さなければ、古い API と同じくキー自体を返さない（本体 #1233）。
function mockCompleted(completed: CoachReviewRequest[], completedCount?: number) {
  apiFetch.mockImplementation(async (path: string) => {
    if (path !== "/v1/coach/requests?scope=completed") throw new Error(`Unexpected request: ${path}`);
    return completedCount === undefined
      ? { offers: [], reviewing: [], completed }
      : { offers: [], reviewing: [], completed, completed_count: completedCount };
  });
}

async function renderPage() {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  const container = document.createElement("div");
  document.body.appendChild(container);
  const root = createRoot(container);
  await act(async () => root.render(<CoachHistoryPage />));
  return { container, root };
}

async function teardown(root: Root, container: HTMLDivElement) {
  await act(async () => root.unmount());
  container.remove();
  vi.unstubAllGlobals();
  vi.clearAllMocks();
  auth.session = { user: { id: "coach" } };
  auth.token = "token";
  localeState.locale = "ja";
}

function rows(container: HTMLElement) {
  return [...container.querySelectorAll("li")];
}

// B3：行ごとに種目・区分・プラン印・返却日時、詳細へのリンク。相談文プレビューは出さない（本体 #2094）。
it("添削を1件ずつ、見出し・プラン印・返却日時・詳細へのリンク付きで並べ、相談文は出さない（B3）", async () => {
  mockCompleted([
    request({ id: "r1" }),
    request({ id: "r2", event: "long-jump", question: "踏み切りを見てください", returned_at: "2026-11-23T05:30:00Z" }),
  ]);
  const { container, root } = await renderPage();
  try {
    expect(apiFetch).toHaveBeenCalledWith("/v1/coach/requests?scope=completed", { token: "token" });
    expect(apiFetch).toHaveBeenCalledTimes(1);
    expect(container.querySelector("h1")?.textContent).toBe("履歴");
    const items = rows(container);
    expect(items).toHaveLength(2);
    expect(items[0].textContent).toContain("100m");
    // ティアは1種類だけなので行に出さない（本番点検 12/22）。
    expect(items[0].textContent).not.toContain("· コーチ");
    expect(items[0].querySelector('[data-testid="standard-badge"]')?.textContent).toBe("スタンダード");
    expect(items[0].textContent).not.toContain("スタートを見てください");
    expect(items[0].textContent).toContain(`回答 ${formatDateTime("2026-11-24T03:00:00Z")}`);
    expect(items[1].textContent).not.toContain("踏み切りを見てください");
    expect(items[1].textContent).toContain(`回答 ${formatDateTime("2026-11-23T05:30:00Z")}`);
    expect(items.map((li) => li.querySelector("a")?.getAttribute("href"))).toEqual(["/coach/requests/r1", "/coach/requests/r2"]);
    expect(items[0].querySelector("a")?.textContent).toBe("依頼を開く");
    expect(container.textContent).not.toContain("まだ返却した添削はありません。");
  } finally {
    await teardown(root, container);
  }
});

// B4：0件の案内。
it("0件のときは「まだ返却した添削はありません。」を出し、行は出さない（B4）", async () => {
  mockCompleted([]);
  const { container, root } = await renderPage();
  try {
    expect(container.textContent).toContain("まだ返却した添削はありません。");
    expect(rows(container)).toHaveLength(0);
  } finally {
    await teardown(root, container);
  }
});

// B5：clarifying も同じ形で、状態のバッジは出さない。
it("補足回答待ち（clarifying）の行も同じ形で出し、特別なバッジは付けない（B5）", async () => {
  mockCompleted([request({ id: "r1" }), request({ id: "r2", status: "clarifying" })]);
  const { container, root } = await renderPage();
  try {
    const [returned, clarifying] = rows(container);
    expect(clarifying.querySelector("a")?.getAttribute("href")).toBe("/coach/requests/r2");
    expect(clarifying.querySelector("a")?.textContent).toBe("依頼を開く");
    expect(clarifying.querySelectorAll("span")).toHaveLength(returned.querySelectorAll("span").length);
    expect(clarifying.textContent).not.toMatch(/補足|確認待ち|clarifying/);
  } finally {
    await teardown(root, container);
  }
});

// 本体 #2094：プレミアム行もスタンダード行と同じ形（プラン印だけが違う）。
it("プレミアム行にはプレミアム印を出し、相談文は出さない", async () => {
  mockCompleted([request({ id: "r1", plan: "premium" })]);
  const { container, root } = await renderPage();
  try {
    const [item] = rows(container);
    expect(item.querySelector('[data-testid="premium-badge"]')?.textContent).toBe("プレミアム");
    expect(item.querySelector('[data-testid="standard-badge"]')).toBeNull();
    expect(item.textContent).not.toContain("スタートを見てください");
    expect(item.querySelector("a")?.textContent).toBe("依頼を開く");
  } finally {
    await teardown(root, container);
  }
});

// B6：読み込み失敗。
it("読み込めなかったときはエラーを出す（B6）", async () => {
  apiFetch.mockRejectedValue(new Error("network"));
  const { container, root } = await renderPage();
  try {
    expect(container.querySelector('[role="alert"]')?.textContent).toBe("履歴を読み込めませんでした");
    expect(rows(container)).toHaveLength(0);
  } finally {
    await teardown(root, container);
  }
});

// B7：未ログイン。
it("未ログインのときは /login?next=%2Fcoach%2Fhistory へ送る（B7）", async () => {
  auth.session = null;
  auth.token = null;
  const { container, root } = await renderPage();
  try {
    expect(replace).toHaveBeenCalledWith("/login?next=%2Fcoach%2Fhistory");
    expect(apiFetch).not.toHaveBeenCalled();
  } finally {
    await teardown(root, container);
  }
});

// 一覧には動画を出さない（運営者決定 2026-11-25）。動画の URL があっても、削除済みでも、プレーヤーも注記も出さない。
it("一覧には動画・見本動画・削除済みの注記を出さない", async () => {
  mockCompleted([
    request({ id: "with-video" }),
    request({ id: "purged", video_url: undefined, thumbnail_url: undefined, videos_purged: true }),
  ]);
  const { container, root } = await renderPage();
  try {
    expect(rows(container)).toHaveLength(2);
    expect(container.querySelector("video")).toBeNull();
    expect(container.querySelector("img")).toBeNull();
    expect(container.textContent).not.toContain("見本動画");
    expect(container.textContent).not.toContain("削除しました");
  } finally {
    await teardown(root, container);
  }
});

it("英語では History・Answered・Open request・Standard と出す", async () => {
  const { installEnglish, setActiveLocale } = await import("@/lib/i18n");
  installEnglish(en);
  setActiveLocale("en");
  localeState.locale = "en";
  mockCompleted([request({ id: "r1" })]);
  const { container, root } = await renderPage();
  try {
    expect(container.querySelector("h1")?.textContent).toBe("History");
    expect(container.textContent).toContain("Answered ");
    expect(container.textContent).not.toContain("Returned");
    expect(container.querySelector('[data-testid="standard-badge"]')?.textContent).toBe("Standard");
    expect(container.querySelector("a")?.textContent).toBe("Open request");
  } finally {
    setActiveLocale("ja");
    await teardown(root, container);
  }
});

it("英語で0件のときの案内", async () => {
  const { installEnglish, setActiveLocale } = await import("@/lib/i18n");
  installEnglish(en);
  setActiveLocale("en");
  mockCompleted([]);
  const { container, root } = await renderPage();
  try {
    expect(container.textContent).toContain("You haven't returned any reviews yet.");
  } finally {
    setActiveLocale("ja");
    await teardown(root, container);
  }
});

// 本体 #1233：今までの添削の件数を、タイトルの下・一覧／空表示／エラーより上に出す（コーチ画面の状態カードから移した）。
function countLine(container: HTMLElement) {
  return [...container.querySelectorAll("p")].find((p) => p.textContent?.startsWith("今までの添削") || p.textContent?.startsWith("Reviews completed"));
}

it("件数（completed_count）をタイトルの下、一覧より上に従来の見た目で出す（#1233 W2）", async () => {
  // 一覧は2行でも、件数は API の completed_count（一覧は最大100件なので行数は使わない）。
  mockCompleted([request({ id: "r1" }), request({ id: "r2" })], 135);
  const { container, root } = await renderPage();
  try {
    const line = countLine(container);
    expect(line?.textContent).toBe("今までの添削：135件");
    expect(line?.className).toBe("text-sm text-slate-200");
    const h1 = container.querySelector("h1")!;
    const list = container.querySelector("ul")!;
    expect(h1.compareDocumentPosition(line!) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(line!.compareDocumentPosition(list) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(rows(container)).toHaveLength(2);
  } finally {
    await teardown(root, container);
  }
});

it("0件でも件数の行を出し、空表示と併記する（件数の行が上）（#1233 W2）", async () => {
  mockCompleted([], 0);
  const { container, root } = await renderPage();
  try {
    const line = countLine(container);
    expect(line?.textContent).toBe("今までの添削：0件");
    const empty = [...container.querySelectorAll("p")].find((p) => p.textContent === "まだ返却した添削はありません。")!;
    expect(empty).toBeDefined();
    expect(line!.compareDocumentPosition(empty) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  } finally {
    await teardown(root, container);
  }
});

it("応答に completed_count が無い（古い API）ときは件数の行を出さない（#1233 W3）", async () => {
  mockCompleted([request({ id: "r1" })]);
  const { container, root } = await renderPage();
  try {
    expect(countLine(container)).toBeUndefined();
    expect(container.textContent).not.toContain("今までの添削");
    expect(rows(container)).toHaveLength(1);
  } finally {
    await teardown(root, container);
  }
});

it("取得に失敗したときはエラーだけで、件数の行は出さない（#1233 W3）", async () => {
  apiFetch.mockRejectedValue(new Error("network"));
  const { container, root } = await renderPage();
  try {
    expect(container.querySelector('[role="alert"]')?.textContent).toBe("履歴を読み込めませんでした");
    expect(countLine(container)).toBeUndefined();
  } finally {
    await teardown(root, container);
  }
});

it("英語では Reviews completed so far: {count} と出す（#1233 W2）", async () => {
  const { installEnglish, setActiveLocale } = await import("@/lib/i18n");
  installEnglish(en);
  setActiveLocale("en");
  localeState.locale = "en";
  mockCompleted([], 3);
  const { container, root } = await renderPage();
  try {
    expect(countLine(container)?.textContent).toBe("Reviews completed so far: 3");
    expect(container.textContent).toContain("You haven't returned any reviews yet.");
  } finally {
    setActiveLocale("ja");
    await teardown(root, container);
  }
});

it("読み込みに失敗したら再試行でき、全件数が一覧を超えるときは打ち切りを出す", async () => {
  apiFetch.mockRejectedValueOnce(new Error("network"));
  const { container, root } = await renderPage();
  try {
    const button = Array.from(container.querySelectorAll("button")).find((b) => b.textContent === "もう一度読み込む");
    expect(button).toBeTruthy();
    mockCompleted([request({ id: "r1" })], 120);
    await act(async () => button?.click());
    expect(container.querySelector('[role="alert"]')).toBeNull();
    expect(container.textContent).toContain("最新1件を表示しています（全120件）");
  } finally {
    await teardown(root, container);
  }
});
