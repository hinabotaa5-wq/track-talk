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

// #2383：動画の下の操作列（コマ送り・再生速度・全画面）は出さない。標準コントロールはそのまま。
it("動画の下に操作列やボタンを出さず、標準コントロールは残る", async () => {
  const host = document.createElement("div");
  document.body.appendChild(host);
  const root = createRoot(host);
  try {
    await act(() => root.render(<CoachingVideo src="https://example.test/v.mp4" controls />));
    const video = host.querySelector("video")!;
    expect(video.controls).toBe(true);
    expect(host.querySelector('[data-testid="video-step-controls"]')).toBeNull();
    expect(host.querySelectorAll("button")).toHaveLength(0);
    expect(host.children).toHaveLength(1);
    expect(host.firstElementChild).toBe(video);
  } finally {
    await act(async () => root.unmount());
    host.remove();
  }
});
