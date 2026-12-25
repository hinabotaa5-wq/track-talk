/** @vitest-environment jsdom */
// 本体 #2052：注釈写真。回答の見本動画・見どころの欄は廃止し、選手動画のコマに描き込んだ写真（任意・2枚まで）を添える。
// 既存の回答の見本動画・見どころは表示に残す。
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ApiRequestError } from "@/lib/api";
import type { CoachReviewRequest } from "@/lib/types";
import CoachReviewRequestPage from "./page";

const apiFetch = vi.fn();
vi.mock("next/navigation", () => ({ useParams: () => ({ id: "r1" }), useRouter: () => ({ replace: vi.fn(), push: vi.fn() }) }));
vi.mock("@/lib/api", async (original) => ({ ...(await original<typeof import("@/lib/api")>()), apiFetch: (...args: unknown[]) => apiFetch(...args) }));
vi.mock("@/lib/features", async (original) => ({ ...(await original<typeof import("@/lib/features")>()), coachingMessagingEnabled: true }));
vi.mock("@/components/auth-provider", () => ({ useAuth: () => ({ session: { user: { id: "u1" } }, token: "t", loading: false }) }));
vi.mock("@/components/confirm-dialog", () => ({ useConfirm: () => async () => true, reportConfirmOptions: {} }));
vi.mock("@/components/locale-provider", () => ({ useLocale: () => "ja" }));

const base = {
  id: "r1",
  video_url: "https://res.cloudinary.example/video/authenticated/v1/track-talk-coaching/a.mp4",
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



let root: Root;
let container: HTMLDivElement;
let posted: Record<string, unknown>[];
let uploads: FormData[];
let drawn: string[];
const restore: (() => void)[] = [];

// jsdom には Canvas の描画が無いので、呼ばれた描画の名前だけ記録する偽の 2D コンテキストに差し替える。
function fakeCanvas() {
  const getContext = HTMLCanvasElement.prototype.getContext;
  const toBlob = HTMLCanvasElement.prototype.toBlob;
  const rect = HTMLCanvasElement.prototype.getBoundingClientRect;
  const makeContext = (canvas: HTMLCanvasElement) =>
    new Proxy({} as Record<string, unknown>, {
      get(target, prop: string) {
        if (prop === "canvas") return canvas;
        if (prop in target) return target[prop];
        if (prop === "getImageData") return () => ({ width: canvas.width, height: canvas.height });
        return (...args: unknown[]) => {
          drawn.push(prop);
          return args.length ? undefined : undefined;
        };
      },
      set(target, prop: string, value) {
        target[prop] = value;
        return true;
      },
    });
  HTMLCanvasElement.prototype.getContext = function (this: HTMLCanvasElement) {
    return makeContext(this);
  } as unknown as typeof HTMLCanvasElement.prototype.getContext;
  HTMLCanvasElement.prototype.toBlob = function (callback: BlobCallback, type?: string) {
    callback(new Blob(["jpeg"], { type: type ?? "image/png" }));
  };
  HTMLCanvasElement.prototype.getBoundingClientRect = () => ({ left: 0, top: 0, width: 160, height: 90, right: 160, bottom: 90, x: 0, y: 0, toJSON: () => ({}) });
  restore.push(() => {
    HTMLCanvasElement.prototype.getContext = getContext;
    HTMLCanvasElement.prototype.toBlob = toBlob;
    HTMLCanvasElement.prototype.getBoundingClientRect = rect;
  });
}

let previousScroll: typeof HTMLElement.prototype.scrollIntoView;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  container = document.createElement("div");
  document.body.appendChild(container);
  root = createRoot(container);
  localStorage.clear();
  apiFetch.mockReset();
  posted = [];
  uploads = [];
  drawn = [];
  fakeCanvas();
  previousScroll = HTMLElement.prototype.scrollIntoView;
  HTMLElement.prototype.scrollIntoView = vi.fn() as unknown as typeof HTMLElement.prototype.scrollIntoView;
});
afterEach(async () => {
  await act(async () => root.unmount());
  container.remove();
  HTMLElement.prototype.scrollIntoView = previousScroll;
  while (restore.length) restore.pop()!();
});

let nextPhoto = 0;
// serve は、依頼の取得・注釈写真の保存・返答の送信に答える。
function serve(request: CoachReviewRequest, onPost: (body: Record<string, unknown>) => unknown = () => responded) {
  apiFetch.mockImplementation(async (path: string, options?: { method?: string; body?: unknown }) => {
    if (!options?.method && path.includes("/consultations")) return emptyRoom;
    if (options?.method === "POST" && path.endsWith("/annotation-photos")) {
      uploads.push(options.body as FormData);
      nextPhoto += 1;
      return { id: `p${nextPhoto}`, url: `https://res.cloudinary.example/image/authenticated/v1/track-talk-coaching-annotation/p${nextPhoto}.jpg` };
    }
    if (options?.method === "POST" && path.endsWith("/response")) {
      const body = JSON.parse(String(options.body ?? "{}"));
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

function button(text: string, scope: ParentNode = container) {
  const found = [...scope.querySelectorAll("button")].find((b) => b.textContent === text);
  if (!found) throw new Error(`button not found: ${text}`);
  return found as HTMLButtonElement;
}

async function click(text: string, scope?: ParentNode) {
  await act(async () => button(text, scope).click());
}

async function fill(textarea: HTMLTextAreaElement | HTMLInputElement, value: string) {
  await act(async () => {
    const proto = textarea instanceof HTMLTextAreaElement ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
    Object.getOwnPropertyDescriptor(proto, "value")!.set!.call(textarea, value);
    textarea.dispatchEvent(new Event("input", { bubbles: true }));
  });
}

async function fillStandard() {
  const areas = [...container.querySelectorAll("form textarea")] as HTMLTextAreaElement[];
  await fill(areas[0], "腕振りが良い");
  await fill(areas[1], "接地を直す");
  await fill(areas[2], "もも上げ");
  await fill(areas[3], "明日から");
}

// 動画を読み込んだことにして、コマを取り込む。
async function captureFrame(editor: Element) {
  const video = editor.querySelector("video") as HTMLVideoElement;
  Object.defineProperty(video, "readyState", { configurable: true, value: 4 });
  Object.defineProperty(video, "videoWidth", { configurable: true, value: 1920 });
  Object.defineProperty(video, "videoHeight", { configurable: true, value: 1080 });
  video.pause = () => {};
  await click("このコマに描き込む", editor);
}

async function stroke(canvas: HTMLCanvasElement, from: [number, number], to: [number, number]) {
  await act(async () => {
    canvas.dispatchEvent(new MouseEvent("pointerdown", { bubbles: true, clientX: from[0], clientY: from[1] }));
    canvas.dispatchEvent(new MouseEvent("pointermove", { bubbles: true, clientX: to[0], clientY: to[1] }));
    canvas.dispatchEvent(new MouseEvent("pointerup", { bubbles: true, clientX: to[0], clientY: to[1] }));
  });
}

it("スタンダード：見本動画の欄・見どころは無く、注釈写真の入口が出る。既存の回答の見本動画と見どころは表示に残る", async () => {
  serve(base);
  await renderPage();
  expect(container.querySelector('form input[type="file"]')).toBeNull();
  expect(container.textContent).not.toContain("見本動画の見どころ");
  expect(container.querySelector('[data-testid="annotation-photo-picker"]')).not.toBeNull();
  await act(async () => root.unmount());
  root = createRoot(container);
  serve(responded);
  await renderPage();
  expect(container.textContent).toContain("見本動画");
  expect(container.textContent).toContain("接地の瞬間を見てください");
});

it("コマを取り込み、ペン・直線・矢印・丸で描け（文字は無い）、1つ戻す・全部消すが効く。保存した写真の ID を回答と一緒に送る", async () => {
  serve(base, (body) => ({ ...responded, response: { ...(responded.response as object), annotation_photos: (body.annotation_photo_ids as string[]).map((id) => ({ id, group_position: null, url: `https://x.example/${id}.jpg`, expired: false })) } }));
  await renderPage();
  await click("動画のコマに描き込んで写真を付ける");
  const editor = container.querySelector('[data-testid="annotation-editor"]')!;
  // Canvas に取り込むため、動画は crossOrigin を付けて読む。
  expect(editor.querySelector("video")?.getAttribute("crossorigin")).toBe("anonymous");
  await captureFrame(editor);
  expect(drawn).toContain("drawImage");
  expect(button("この写真を付ける", editor).disabled).toBe(true);
  const canvas = editor.querySelector('[data-testid="annotation-canvas"]') as HTMLCanvasElement;
  // 長辺1600pxに縮めて取り込む。
  expect([canvas.width, canvas.height]).toEqual([1600, 900]);
  const undo = () => button("1つ戻す", editor);
  expect(undo().disabled).toBe(true);
  for (const tool of ["ペン", "直線", "矢印", "丸"]) {
    await click(tool, editor);
    await stroke(canvas, [10, 10], [80, 60]);
  }
  expect(drawn).toEqual(expect.arrayContaining(["lineTo", "fill", "ellipse", "stroke"]));
  expect(undo().disabled).toBe(false);
  await click("1つ戻す", editor);
  await click("全部消す", editor);
  expect(undo().disabled).toBe(true);
  // 本体 #2092：「文字」道具は無く、ペン・直線・矢印・丸だけが並ぶ。
  const tools = [...editor.querySelectorAll('[role="group"][aria-label="道具"] button')].map((b) => b.textContent);
  expect(tools).toEqual(["ペン", "直線", "矢印", "丸"]);
  expect(editor.querySelector('input[aria-label="入れる文字"]')).toBeNull();
  await click("ペン", editor);
  await stroke(canvas, [20, 20], [40, 40]);
  expect(undo().disabled).toBe(false);
  await click("この写真を付ける", editor);
  expect(uploads).toHaveLength(1);
  expect((uploads[0].get("file") as Blob).type).toBe("image/jpeg");
  const picker = container.querySelector('[data-testid="annotation-photo-picker"]')!;
  expect(picker.querySelectorAll("img")).toHaveLength(1);
  await fillStandard();
  await click("返答を送る");
  expect(posted).toHaveLength(1);
  expect(posted[0].annotation_photo_ids).toEqual(["p1"]);
  expect(posted[0]).not.toHaveProperty("demo_video_public_id");
  expect(posted[0]).not.toHaveProperty("demo_video_note");
});

it("2枚付けると入口が消え、外すとまた出る。API の欄エラーは写真の欄に出る", async () => {
  serve(base, () => {
    throw new ApiRequestError(422, { error: { code: "validation_error", message: "入力内容を確認してください", fields: { annotation_photo_ids: "注釈写真を選び直してください" } } });
  });
  await renderPage();
  for (let i = 0; i < 2; i++) {
    await click("動画のコマに描き込んで写真を付ける");
    const editor = container.querySelector('[data-testid="annotation-editor"]')!;
    await captureFrame(editor);
    await stroke(editor.querySelector("canvas")!, [10,10], [80,60]);
    await click("この写真を付ける", editor);
  }
  const picker = () => container.querySelector('[data-testid="annotation-photo-picker"]')!;
  expect(picker().querySelectorAll("img")).toHaveLength(2);
  expect(picker().textContent).not.toContain("動画のコマに描き込んで写真を付ける");
  await click("この写真を外す", picker());
  expect(picker().querySelectorAll("img")).toHaveLength(1);
  expect(picker().textContent).toContain("動画のコマに描き込んで写真を付ける");
  await fillStandard();
  await click("返答を送る");
  expect(picker().textContent).toContain("注釈写真を選び直してください");
});

it("プレミアム：グループごとに注釈写真を付けて、sections に添えて送る（まとめには付けない）", async () => {
  serve(premiumRequest);
  await renderPage();
  const form = container.querySelector('[data-testid="premium-response-form"]')!;
  const pickers = form.querySelectorAll('[data-testid="annotation-photo-picker"]');
  expect(pickers).toHaveLength(1);
  expect(pickers[0].textContent).toContain("「レース全体」の注釈写真（任意・2枚まで）");
  await click("動画のコマに描き込んで写真を付ける", pickers[0]);
  const editor = form.querySelector('[data-testid="annotation-editor"]')!;
  await captureFrame(editor);
  await stroke(editor.querySelector("canvas")!, [10,10], [80,60]);
  await click("この写真を付ける", editor);
  const areas = [...form.querySelectorAll("textarea")] as HTMLTextAreaElement[];
  await fill(areas[0], "レースの回答");
  await fill(areas[1], "全体のまとめ");
  await click("回答を送る", form);
  expect(posted).toEqual([{ sections: [{ group_position: 1, body: "レースの回答", annotation_photo_ids: ["p" + nextPhoto] }], summary: "全体のまとめ" }]);
});

it("取り込めない動画（CORS で Canvas が汚れる）は、写真を作れないと知らせて送らない", async () => {
  serve(base);
  await renderPage();
  await click("動画のコマに描き込んで写真を付ける");
  const editor = container.querySelector('[data-testid="annotation-editor"]')!;
  HTMLCanvasElement.prototype.getContext = function () {
    return { drawImage: () => { throw new DOMException("tainted", "SecurityError"); } } as unknown as CanvasRenderingContext2D;
  } as unknown as typeof HTMLCanvasElement.prototype.getContext;
  await captureFrame(editor);
  expect(editor.textContent).toContain("この動画からは写真を作れませんでした");
  expect(uploads).toHaveLength(0);
});

// 本体 #2092：付けた注釈写真も下書きに残り、再読み込み後に復元されて送信に添えられる。送信後は下書きが残らない。
it("#2092 注釈写真が下書きで復元され、送信後に下書きが破棄される", async () => {
  serve(base);
  await renderPage();
  await click("動画のコマに描き込んで写真を付ける");
  const editor = container.querySelector('[data-testid="annotation-editor"]')!;
  await captureFrame(editor);
  await stroke(editor.querySelector("canvas")!, [10,10], [80,60]);
  await click("この写真を付ける", editor);
  expect(localStorage.getItem("coach-answer-draft:r1:standard")).toContain("p");
  await act(async () => root.unmount());
  root = createRoot(container);
  serve(base);
  await renderPage();
  const picker = container.querySelector('[data-testid="annotation-photo-picker"]')!;
  expect(picker.querySelectorAll("img")).toHaveLength(1);
  await fillStandard();
  await click("返答を送る");
  expect(posted).toHaveLength(1);
  expect(posted[0].annotation_photo_ids).toHaveLength(1);
  expect(localStorage.getItem("coach-answer-draft:r1:standard")).toBeNull();
});

// レーンI：コマ選びに再生位置スクラバー。#2383 で動画の下の操作ボタン（コマ送り・再生速度・全画面）は削除。
it("コマ選びにスクラバーだけが出て、スクラバーで再生位置が動き、再生に追従する。取り込んだコマはその位置", async () => {
  serve(base);
  await renderPage();
  // コーチが見る選手動画（スタンダード）の下には操作列を出さない。
  expect(container.querySelectorAll('[data-testid="video-step-controls"]')).toHaveLength(0);

  await click("動画のコマに描き込んで写真を付ける");
  const editor = container.querySelector('[data-testid="annotation-editor"]')!;
  const video = editor.querySelector("video") as HTMLVideoElement;
  const slider = editor.querySelector('[data-testid="video-scrubber"]') as HTMLInputElement;
  // 長さが分かるまでは無効。ボタンは出さない。
  expect(slider.disabled).toBe(true);
  expect(editor.querySelector('[data-testid="video-step-controls"] button')).toBeNull();

  let time = 0;
  Object.defineProperty(video, "duration", { configurable: true, get: () => 3 });
  Object.defineProperty(video, "currentTime", { configurable: true, get: () => time, set: (v: number) => { time = v; } });
  video.pause = () => {};
  await act(async () => { video.dispatchEvent(new Event("loadedmetadata")); });
  expect(slider.disabled).toBe(false);

  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(slider, "1.5");
    slider.dispatchEvent(new Event("input", { bubbles: true }));
  });
  expect(time).toBe(1.5);
  time = 2.25;
  await act(async () => { video.dispatchEvent(new Event("timeupdate")); });
  expect(Number(slider.value)).toBeCloseTo(2.25);

  await captureFrame(editor);
  expect(drawn).toContain("drawImage");
});

it("プレミアムの回答欄上の選手動画にも操作列を出さない", async () => {
  serve(premiumRequest);
  await renderPage();
  const context = container.querySelector('[data-testid="premium-form-context-1"]')!;
  expect(context.querySelector("video")).not.toBeNull();
  expect(context.querySelector('[data-testid="video-step-controls"]')).toBeNull();
});
