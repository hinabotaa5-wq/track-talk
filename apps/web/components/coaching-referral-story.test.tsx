/** @vitest-environment jsdom */
// 紹介カードの「インスタ共有用」ボタン（本体 #2541）。
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { installEnglish, setActiveLocale } from "@/lib/i18n";
import { en } from "@/lib/i18n-en";
import { LoadedReferralCard } from "./coaching-referral";

const mocks = vi.hoisted(() => ({ api: vi.fn(), create: vi.fn(), track: vi.fn() }));
vi.mock("@/lib/api", async (original) => ({ ...await original<typeof import("@/lib/api")>(), apiFetch: (...args: unknown[]) => mocks.api(...args) }));
vi.mock("@/lib/referral-story-image", async (original) => ({
  ...await original<typeof import("@/lib/referral-story-image")>(),
  createReferralStoryImage: (...args: unknown[]) => mocks.create(...args),
}));
vi.mock("@/lib/analytics", async (original) => ({ ...await original<typeof import("@/lib/analytics")>(), trackEvent: (...args: unknown[]) => mocks.track(...args) }));

const activeReferral = { code: "K7M3QX", active: true, friend_count: 0, granted_at: null, expires_at: null };
const mention = "インスタ共有用の画像では、右下の点線の枠に @tracktalk.office をメンションしてね";

let container: HTMLDivElement;
let root: Root;
let createObjectURL: ReturnType<typeof vi.fn>;
let revokeObjectURL: ReturnType<typeof vi.fn>;
let anchorClick: ReturnType<typeof vi.spyOn>;
let downloads: string[];
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  mocks.api.mockReset(); mocks.create.mockReset(); mocks.track.mockReset();
  mocks.create.mockResolvedValue(new Blob(["png"], { type: "image/png" }));
  container = document.createElement("div"); document.body.appendChild(container); root = createRoot(container);
  createObjectURL = vi.fn(() => "blob:story");
  revokeObjectURL = vi.fn();
  Object.defineProperty(URL, "createObjectURL", { configurable: true, writable: true, value: createObjectURL });
  Object.defineProperty(URL, "revokeObjectURL", { configurable: true, writable: true, value: revokeObjectURL });
  downloads = [];
  anchorClick = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (this: HTMLAnchorElement) { downloads.push(this.download); });
});
afterEach(async () => {
  await act(async () => root.unmount()); container.remove();
  anchorClick.mockRestore();
  stubShare(undefined, undefined);
  setActiveLocale("ja");
  vi.useRealTimers();
});

function stubShare(share: ((data: ShareData) => Promise<void>) | undefined, canShare: ((data: ShareData) => boolean) | undefined) {
  Object.defineProperty(navigator, "share", { configurable: true, writable: true, value: share });
  Object.defineProperty(navigator, "canShare", { configurable: true, writable: true, value: canShare });
}

async function render(referral: unknown = activeReferral, variant: "full" | "compact" = "full") {
  mocks.api.mockResolvedValue({ referral });
  await act(async () => root.render(<LoadedReferralCard token="test" variant={variant} />));
}
const button = (label = "インスタ共有用") => [...container.querySelectorAll("button")].find((b) => b.textContent === label);
const status = () => container.querySelector('[role="status"]');
const click = async () => { await act(async () => button()!.click()); };

it.each(["full", "compact"] as const)("有効な紹介コード（%s）にはコピー・共有と同じ列に「インスタ共有用」とメンション案内を出す", async (variant) => {
  await render(activeReferral, variant);
  const story = button();
  expect(story).toBeDefined();
  expect(story!.previousElementSibling?.textContent).toBe("共有");
  for (const c of ["shrink-0", "whitespace-nowrap", "px-3"]) expect(story!.classList).toContain(c);
  expect(story!.parentElement?.classList).toContain("flex-wrap");
  expect(container.textContent).toContain(mention);
});

it.each(["full", "compact"] as const)("終了した紹介コード（%s）にはボタンも案内も出さない", async (variant) => {
  await render({ ...activeReferral, active: false }, variant);
  expect(button()).toBeUndefined();
  expect(container.textContent).not.toContain(mention);
});

it("英語表示ではボタンと案内が英語になり、英語版の画像を作る", async () => {
  installEnglish(en);
  setActiveLocale("en");
  await render();
  expect(button("Instagram image")).toBeDefined();
  expect(container.textContent).toContain("On the Instagram image, mention @tracktalk.office in the dotted box at the bottom right");
  await act(async () => button("Instagram image")!.click());
  expect(mocks.create).toHaveBeenCalledWith("K7M3QX", "en");
});

it("ファイル共有に対応した環境では画像ファイルを共有シートへ渡し、story_image_shared を送る", async () => {
  const share = vi.fn<(data: ShareData) => Promise<void>>(async () => {});
  const canShare = vi.fn<(data: ShareData) => boolean>(() => true);
  stubShare(share, canShare);
  await render();
  await click();
  expect(mocks.create).toHaveBeenCalledWith("K7M3QX", "ja");
  expect(share).toHaveBeenCalledTimes(1);
  const files = share.mock.calls[0][0].files!;
  expect(files).toHaveLength(1);
  expect(files[0].name).toBe("tracktalk-story.png");
  expect(files[0].type).toBe("image/png");
  expect(canShare.mock.calls[0][0].files![0]).toBe(files[0]);
  expect(mocks.track).toHaveBeenCalledWith("story_image_shared");
  expect(mocks.track).toHaveBeenCalledTimes(1);
  expect(downloads).toEqual([]);
  expect(status()).toBeNull();
});

type ShareCase = { name: string; share: ((data: ShareData) => Promise<void>) | undefined; canShare: ((data: ShareData) => boolean) | undefined };
it.each<ShareCase>([
  { name: "canShare が無い", share: vi.fn(async () => {}), canShare: undefined },
  { name: "canShare が偽", share: vi.fn(async () => {}), canShare: () => false },
  { name: "share が無い", share: undefined, canShare: () => true },
])("ファイル共有に未対応（$name）ならダウンロードにし、story_image_downloaded を送る", async ({ share, canShare }) => {
  vi.useFakeTimers({ toFake: ["setTimeout"] });
  stubShare(share, canShare);
  await render();
  await click();
  if (share) expect(share).not.toHaveBeenCalled();
  expect(downloads).toEqual(["tracktalk-story.png"]);
  expect(createObjectURL).toHaveBeenCalledTimes(1);
  expect(mocks.track).toHaveBeenCalledWith("story_image_downloaded");
  expect(mocks.track).toHaveBeenCalledTimes(1);
  expect(revokeObjectURL).not.toHaveBeenCalled();
  vi.runAllTimers();
  expect(revokeObjectURL).toHaveBeenCalledWith("blob:story");
});

it("共有が AbortError 以外で失敗したらダウンロードに切り替える", async () => {
  stubShare(vi.fn(async () => { throw new DOMException("denied", "NotAllowedError"); }), () => true);
  await render();
  await click();
  expect(downloads).toEqual(["tracktalk-story.png"]);
  expect(mocks.track).toHaveBeenCalledWith("story_image_downloaded");
  expect(mocks.track).not.toHaveBeenCalledWith("story_image_shared");
});

it("共有シートのキャンセル（AbortError）では何も出さず、ダウンロードも計測もしない", async () => {
  const share = vi.fn(async () => { throw new DOMException("cancelled", "AbortError"); });
  stubShare(share, () => true);
  await render();
  await click();
  expect(share).toHaveBeenCalledTimes(1);
  expect(downloads).toEqual([]);
  expect(mocks.track).not.toHaveBeenCalled();
  expect(status()).toBeNull();
  expect(button()!.disabled).toBe(false);
});

it("生成に失敗したら「画像を作れませんでした」を出し、共有もダウンロードもしない", async () => {
  const share = vi.fn(async () => {});
  stubShare(share, () => true);
  mocks.create.mockRejectedValue(new Error("no canvas"));
  await render();
  await click();
  expect(status()?.textContent).toBe("画像を作れませんでした");
  expect(share).not.toHaveBeenCalled();
  expect(downloads).toEqual([]);
  expect(mocks.track).not.toHaveBeenCalled();
  expect(button()!.disabled).toBe(false);
});

it("生成中はボタンを無効にし、二重押下で共有シートを二重に開かない", async () => {
  let resolve!: (blob: Blob) => void;
  mocks.create.mockReturnValue(new Promise<Blob>((res) => { resolve = res; }));
  const share = vi.fn(async () => {});
  stubShare(share, () => true);
  await render();
  const story = button()!;
  await act(async () => { story.click(); story.click(); });
  expect(story.disabled).toBe(true);
  await act(async () => story.click());
  expect(mocks.create).toHaveBeenCalledTimes(1);
  await act(async () => { resolve(new Blob(["png"], { type: "image/png" })); });
  expect(share).toHaveBeenCalledTimes(1);
  expect(story.disabled).toBe(false);
});

it("IntersectionObserver が無い環境では表示後に画像を先に作っておき、押したときは待たずに共有シートを開く（Safari のユーザー操作の制限、再監査 U-1）", async () => {
  vi.useFakeTimers({ toFake: ["setTimeout"] });
  const share = vi.fn<(data: ShareData) => Promise<void>>(async () => {});
  stubShare(share, () => true);
  await render();
  expect(mocks.create).not.toHaveBeenCalled();
  await act(async () => { vi.runAllTimers(); });
  expect(mocks.create).toHaveBeenCalledTimes(1);
  expect(mocks.create).toHaveBeenCalledWith("K7M3QX", "ja");
  // クリックの同期部分のうちに navigator.share が呼ばれている（await を挟まない）。
  act(() => { button()!.click(); });
  expect(share).toHaveBeenCalledTimes(1);
  await act(async () => {});
  expect(mocks.create).toHaveBeenCalledTimes(1);
  expect(mocks.track).toHaveBeenCalledWith("story_image_shared");
});

it("終了した紹介コードでは画像を先に作らない", async () => {
  vi.useFakeTimers({ toFake: ["setTimeout"] });
  await render({ ...activeReferral, active: false });
  await act(async () => { vi.runAllTimers(); });
  expect(mocks.create).not.toHaveBeenCalled();
});

// IntersectionObserver の差し替え（jsdom には無い）。observe された要素を見える／見えないにできる。
function stubIntersectionObserver() {
  const observers: { callback: IntersectionObserverCallback; targets: Element[]; disconnected: boolean }[] = [];
  class FakeObserver {
    entry: { callback: IntersectionObserverCallback; targets: Element[]; disconnected: boolean };
    constructor(callback: IntersectionObserverCallback) {
      this.entry = { callback, targets: [], disconnected: false };
      observers.push(this.entry);
    }
    observe(target: Element) { this.entry.targets.push(target); }
    disconnect() { this.entry.disconnected = true; }
    unobserve() {}
    takeRecords() { return []; }
  }
  vi.stubGlobal("IntersectionObserver", FakeObserver);
  const show = () => {
    for (const o of observers) {
      if (o.disconnected) continue;
      o.callback(o.targets.map((target) => ({ target, isIntersecting: true }) as IntersectionObserverEntry), {} as IntersectionObserver);
    }
  };
  return { observers, show };
}

it("ボタンが画面に入るまでは画像を作らず、入ったら空き時間に先に作る（再監査 P-1）", async () => {
  vi.useFakeTimers({ toFake: ["setTimeout"] });
  const io = stubIntersectionObserver();
  const share = vi.fn<(data: ShareData) => Promise<void>>(async () => {});
  stubShare(share, () => true);
  try {
    await render();
    await act(async () => { vi.runAllTimers(); });
    expect(mocks.create).not.toHaveBeenCalled();
    expect(io.observers.some((o) => o.targets.includes(button()!))).toBe(true);
    await act(async () => { io.show(); });
    await act(async () => { vi.runAllTimers(); });
    expect(mocks.create).toHaveBeenCalledTimes(1);
    // 見えたあとは監視をやめる。
    expect(io.observers.every((o) => o.disconnected)).toBe(true);
    // 作り済みなら、クリックの同期部分のうちに共有シートを開く（U-1 を維持）。
    act(() => { button()!.click(); });
    expect(share).toHaveBeenCalledTimes(1);
    await act(async () => {});
    expect(mocks.create).toHaveBeenCalledTimes(1);
  } finally {
    vi.unstubAllGlobals();
  }
});

it("画面に入る前でも、ボタンに触れた時点で画像を作り始める", async () => {
  vi.useFakeTimers({ toFake: ["setTimeout"] });
  stubIntersectionObserver();
  try {
    await render();
    expect(mocks.create).not.toHaveBeenCalled();
    await act(async () => { button()!.dispatchEvent(new Event("pointerdown", { bubbles: true })); });
    expect(mocks.create).toHaveBeenCalledTimes(1);
    await act(async () => { vi.runAllTimers(); });
    expect(mocks.create).toHaveBeenCalledTimes(1);
  } finally {
    vi.unstubAllGlobals();
  }
});
