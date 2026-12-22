/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it } from "vitest";
import { installEnglish, setActiveLocale } from "@/lib/i18n";
import { en } from "@/lib/i18n-en";
import { CoachingVideo, expiredVideoLink } from "./coaching-video";

it("only marks an expired token after a playback error and accepts a reissued URL", async () => {
  const src = "https://example.test/demo/video/authenticated/video.mp4?__cld_token__=exp=100~acl=example~hmac=test";
  expect(expiredVideoLink(src, 99999)).toBe(false);
  expect(expiredVideoLink(src, 100000)).toBe(true);
  expect(expiredVideoLink("https://example.test/s--example--/video.mp4")).toBe(false);
  const host = document.createElement("div");
  const root = createRoot(host);
  installEnglish(en);
  try {
    for (const locale of ["ja", "en"] as const) {
      setActiveLocale(locale);
      await act(() => root.render(<CoachingVideo key={locale} src={src} />));
      await act(() => { host.querySelector("video")!.dispatchEvent(new Event("error")); });
      expect(host.querySelector("[role=alert]")?.textContent).toContain(locale === "en" ? "expired" : "有効期限");
      expect(host.querySelector("button")?.type).toBe("button");
      const fresh = src.replace("exp=100", "exp=4102444800");
      await act(() => root.render(<CoachingVideo key={locale} src={fresh} />));
      expect(host.querySelector("video")?.src).toBe(fresh);
    }
  } finally {
    await act(() => root.unmount());
    setActiveLocale("ja");
  }
});

// 本体 #2092：ダブルタップ／ダブルクリックで10秒スキップしない。
it("double tap and double click are swallowed so playback does not skip", async () => {
  const host = document.createElement("div");
  document.body.appendChild(host);
  const root = createRoot(host);
  try {
    await act(() => root.render(<CoachingVideo src="https://example.test/v.mp4" controls playsInline />));
    const video = host.querySelector("video")!;
    Object.defineProperty(video, "getBoundingClientRect", {
      configurable: true,
      value: () => ({ left: 0, top: 0, width: 180, height: 220, right: 180, bottom: 220, x: 0, y: 0, toJSON: () => ({}) }),
    });
    const tap = (x: number, y: number) => {
      const event = new Event("touchend", { bubbles: true, cancelable: true });
      Object.defineProperty(event, "changedTouches", { value: [{ clientX: x, clientY: y }] });
      video.dispatchEvent(event);
      return event;
    };
    // 1回目は通常のタップ、すぐの2回目は止める。
    expect(tap(40, 60).defaultPrevented).toBe(false);
    expect(tap(44, 62).defaultPrevented).toBe(true);
    // 下端のコントロール帯は通常操作のまま。
    expect(tap(40, 210).defaultPrevented).toBe(false);
    expect(tap(40, 210).defaultPrevented).toBe(false);
    const dbl = new MouseEvent("dblclick", { bubbles: true, cancelable: true });
    video.dispatchEvent(dbl);
    expect(dbl.defaultPrevented).toBe(true);
  } finally {
    await act(async () => root.unmount());
    host.remove();
  }
});

// レーンI：stepControls を付けた画面だけスロー再生・コマ送りを出す。ダブルタップ抑止・期限切れ表示はそのまま。
it("stepControls を付けた時だけ動画の下に操作を出し、期限切れ表示とダブルタップ抑止は変わらない", async () => {
  const host = document.createElement("div");
  document.body.appendChild(host);
  const root = createRoot(host);
  try {
    await act(() => root.render(<CoachingVideo src="https://example.test/v.mp4" controls />));
    expect(host.querySelector('[data-testid="video-step-controls"]')).toBeNull();

    await act(() => root.render(<CoachingVideo src="https://example.test/v.mp4" controls stepControls wrapperClassName="w-[150px]" />));
    const video = host.querySelector("video")!;
    const controls = host.querySelector('[data-testid="video-step-controls"]')!;
    expect(controls).not.toBeNull();
    // 標準コントロールは残し、操作は動画の後（下）に置く。
    expect(video.controls).toBe(true);
    expect(video.compareDocumentPosition(controls) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(video.parentElement?.className).toContain("w-[150px]");
    host.querySelector<HTMLButtonElement>('button[aria-label="再生速度0.5倍"]')!.click();
    expect(video.playbackRate).toBe(0.5);

    const dbl = new MouseEvent("dblclick", { bubbles: true, cancelable: true });
    video.dispatchEvent(dbl);
    expect(dbl.defaultPrevented).toBe(true);

    const src = "https://example.test/demo/video/authenticated/video.mp4?__cld_token__=exp=100~acl=example~hmac=test";
    await act(() => root.render(<CoachingVideo src={src} controls stepControls />));
    await act(() => { host.querySelector("video")!.dispatchEvent(new Event("error")); });
    expect(host.querySelector("[role=alert]")?.textContent).toContain("有効期限");
    expect(host.querySelector('[data-testid="video-step-controls"]')).toBeNull();
  } finally {
    await act(async () => root.unmount());
    host.remove();
  }
});
