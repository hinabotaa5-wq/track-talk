/** @vitest-environment jsdom */
// 本体 #1177：見本動画の「見どころ」欄（T6・T7）。ファイルを選んだときだけ必須欄が出て、動画を送るときだけ demo_video_note を送る。
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ApiRequestError } from "@/lib/api";
import type { CoachReviewRequest } from "@/lib/types";
import CoachReviewRequestPage from "./page";

const apiFetch = vi.fn();
const uploadVideoToCloudinary = vi.fn();
vi.mock("next/navigation", () => ({ useParams: () => ({ id: "r1" }), useRouter: () => ({ replace: vi.fn(), push: vi.fn() }) }));
vi.mock("@/lib/api", async (original) => ({ ...(await original<typeof import("@/lib/api")>()), apiFetch: (...args: unknown[]) => apiFetch(...args) }));
vi.mock("@/lib/features", async (original) => ({ ...(await original<typeof import("@/lib/features")>()), coachingMessagingEnabled: true }));
vi.mock("@/components/auth-provider", () => ({ useAuth: () => ({ session: { user: { id: "u1" } }, token: "t", loading: false }) }));
vi.mock("@/components/confirm-dialog", () => ({ useConfirm: () => async () => true, reportConfirmOptions: {} }));
vi.mock("@/components/locale-provider", () => ({ useLocale: () => "ja" }));
vi.mock("@/lib/review", async (original) => ({ ...(await original<typeof import("@/lib/review")>()), videoDuration: async () => 10 }));
vi.mock("@/lib/cloudinary-upload", async (original) => ({
  ...(await original<typeof import("@/lib/cloudinary-upload")>()),
  uploadVideoToCloudinary: (...args: unknown[]) => uploadVideoToCloudinary(...args),
}));

const base = {
  id: "r1",
  tier: "coach",
  event: "100m",
  focus: [],
  question: "スタートが遅いです",
  status: "in_review",
  started_at: "2026-11-13T12:01:00+09:00",
  due_at: "2026-11-14T12:00:00+09:00",
  created_at: "2026-11-13T12:00:00+09:00",
  info_request: null,
  withdrawal: null,
  response: null,
} as unknown as CoachReviewRequest;

const premiumRequest = {
  ...base,
  plan: "premium",
  question: "",
  video_count: 1,
  premium_groups: [
    { position: 1, kind: "race", title: "レース全体", focus_note: null, videos: [{ position: 1, video_url: "https://example.test/1.mp4", thumbnail_url: null }] },
  ],
} as unknown as CoachReviewRequest;

const responded = {
  ...base,
  status: "returned",
  response: {
    hidden: false,
    good_point: "腕振りが良い",
    fix_points: ["接地を直す"],
    drill: "もも上げ",
    hitokoto: "明日から",
    demo_video_url: "https://example.test/demo.mp4",
    demo_video_note: "接地の瞬間を見てください",
    created_at: "2026-11-13T13:00:00+09:00",
    clarify_reason: null,
    clarify_body: null,
    clarify_requested_at: null,
    clarification: null,
    clarified_at: null,
    helpful_asked: false,
  },
} as unknown as CoachReviewRequest;

const emptyRoom = { consultations: [], role: "coach", funding: "cash", price_yen: 500, can_purchase: false, block_reason: "", requires_video: false };

const noteLabel = "見本動画の見どころ（必須）";

let root: Root;
let container: HTMLDivElement;
let posted: Record<string, unknown>[];
let previousScroll: typeof HTMLElement.prototype.scrollIntoView;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  container = document.createElement("div");
  document.body.appendChild(container);
  root = createRoot(container);
  apiFetch.mockReset();
  uploadVideoToCloudinary.mockReset();
  uploadVideoToCloudinary.mockImplementation(async (_file: File, signed: { public_id: string }) => ({ public_id: signed.public_id }));
  posted = [];
  previousScroll = HTMLElement.prototype.scrollIntoView;
  HTMLElement.prototype.scrollIntoView = vi.fn() as unknown as typeof HTMLElement.prototype.scrollIntoView;
});
afterEach(async () => {
  await act(async () => root.unmount());
  container.remove();
  HTMLElement.prototype.scrollIntoView = previousScroll;
});

// serve は、依頼の取得・署名・返答の送信に答える。返答の送信は onPost に任せる。
function serve(request: CoachReviewRequest, onPost: (body: Record<string, unknown>) => unknown = () => responded) {
  apiFetch.mockImplementation(async (path: string, options?: { method?: string; body?: string }) => {
    if (!options?.method && path.includes("/consultations")) return emptyRoom;
    if (options?.method === "POST" && path.startsWith("/v1/uploads/coaching-video")) return { public_id: "track-talk-coaching/demo1" };
    if (options?.method === "POST" && path.endsWith("/response")) {
      const body = JSON.parse(options.body ?? "{}");
      posted.push(body);
      return onPost(body);
    }
    return request;
  });
}

async function renderPage() {
  await act(async () => root.render(<CoachReviewRequestPage />));
  for (let i = 0; i < 3; i++) {
    await act(async () => {
      await Promise.resolve();
    });
  }
}

function form(): HTMLFormElement {
  const found = [...container.querySelectorAll("form")].find((f) => f.querySelector('input[type="file"]'));
  if (!found) throw new Error("response form not found");
  return found as HTMLFormElement;
}

function submit(text: string) {
  const button = [...form().querySelectorAll("button")].find((b) => b.textContent === text);
  if (!button) throw new Error(`button not found: ${text}`);
  return act(async () => (button as HTMLButtonElement).click());
}

async function pick(file: File | null) {
  const input = form().querySelector('input[type="file"]') as HTMLInputElement;
  Object.defineProperty(input, "files", { configurable: true, value: file ? [file] : [] });
  await act(async () => {
    input.dispatchEvent(new Event("change", { bubbles: true }));
  });
}

async function fill(textarea: HTMLTextAreaElement, value: string) {
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(textarea, value);
    textarea.dispatchEvent(new Event("input", { bubbles: true }));
  });
}

function noteField(): HTMLLabelElement | undefined {
  return [...form().querySelectorAll("label")].find((l) => l.querySelector("span.font-semibold")?.textContent === noteLabel) as HTMLLabelElement | undefined;
}

async function fillStandard() {
  const areas = [...form().querySelectorAll("textarea")] as HTMLTextAreaElement[];
  await fill(areas[0], "腕振りが良い");
  await fill(areas[1], "接地を直す");
  await fill(areas[2], "もも上げ");
  await fill(areas[3], "明日から");
}

const video = () => new File(["x"], "demo.mp4", { type: "video/mp4" });

it("T6: ファイル未選択では見どころ欄が出ず、選ぶと placeholder・補助文つきの必須欄が出る", async () => {
  serve(base);
  await renderPage();
  expect(noteField()).toBeUndefined();
  expect(form().querySelectorAll("textarea")).toHaveLength(4);
  await pick(video());
  const field = noteField();
  expect(field).toBeDefined();
  const area = field!.querySelector("textarea")!;
  expect(area.getAttribute("placeholder")).toBe("例：接地の瞬間の足の向きと、腕の振り出しを見てください");
  expect(field!.textContent).toContain("動画を付けるときは、どこを見てほしいかを必ず書いてください");
  expect(field!.textContent).toContain("0/300");
});

it("T6: 動画を選んで見どころが空なら、アップロードも送信もせずに欄へ指摘を出す", async () => {
  serve(base);
  await renderPage();
  await fillStandard();
  await pick(video());
  await submit("返答を送る");
  expect(uploadVideoToCloudinary).not.toHaveBeenCalled();
  expect(posted).toHaveLength(0);
  expect(noteField()!.textContent).toContain("見本動画の見どころを入力してください");
});

it("T6: 動画と見どころを送り、API のフィールドエラーはその欄に出る", async () => {
  serve(base, (body) => {
    if (String(body.demo_video_note).includes("LINE")) {
      throw new ApiRequestError(422, {
        error: { code: "validation_error", message: "入力を確認してください", fields: { demo_video_note: "URL・メールアドレス・電話番号・SNS の ID など、連絡先らしきものは書けません" } },
      });
    }
    return responded;
  });
  await renderPage();
  await fillStandard();
  await pick(video());
  await fill(noteField()!.querySelector("textarea")!, "LINE で送ります");
  await submit("返答を送る");
  // 私的な誘導の警告で一度止まるので、もう一度押して送る。
  if (posted.length === 0) await submit("返答を送る");
  expect(posted.at(-1)).toMatchObject({ demo_video_public_id: "track-talk-coaching/demo1", demo_video_note: "LINE で送ります" });
  expect(noteField()!.textContent).toContain("連絡先らしきものは書けません");
  await fill(noteField()!.querySelector("textarea")!, "接地の瞬間を見てください");
  await submit("返答を送る");
  // 上げ済みの動画を使い回し、見どころだけ直して送る。
  expect(uploadVideoToCloudinary).toHaveBeenCalledTimes(1);
  expect(posted.at(-1)).toMatchObject({ demo_video_public_id: "track-talk-coaching/demo1", demo_video_note: "接地の瞬間を見てください" });
});

it("T7: ファイルを取り消すと欄が消え、残った見どころは送らない", async () => {
  serve(base);
  await renderPage();
  await fillStandard();
  await pick(video());
  await fill(noteField()!.querySelector("textarea")!, "接地の瞬間を見てください");
  await pick(null);
  expect(noteField()).toBeUndefined();
  await submit("返答を送る");
  expect(posted).toHaveLength(1);
  expect(posted[0].demo_video_public_id).toBe("");
  expect("demo_video_note" in posted[0]).toBe(false);
});

it("T6・T7: プレミアムでも、選ぶと必須欄が出て動画と一緒に送り、未選択では送らない", async () => {
  serve(premiumRequest, () => ({ ...premiumRequest, status: "returned", response: { ...responded.response, good_point: null, fix_points: null, drill: null, hitokoto: null, summary: "まとめ", sections: [] } }));
  await renderPage();
  expect(noteField()).toBeUndefined();
  const areas = [...form().querySelectorAll("textarea")] as HTMLTextAreaElement[];
  await fill(areas[0], "レースの回答");
  await fill(areas[1], "まとめ");
  await pick(video());
  await submit("回答を送る");
  expect(posted).toHaveLength(0);
  expect(noteField()!.textContent).toContain("見本動画の見どころを入力してください");
  await fill(noteField()!.querySelector("textarea")!, "腕振りを見てください");
  await submit("回答を送る");
  expect(posted).toHaveLength(1);
  expect(posted[0]).toMatchObject({ summary: "まとめ", demo_video_public_id: "track-talk-coaching/demo1", demo_video_note: "腕振りを見てください" });
});
