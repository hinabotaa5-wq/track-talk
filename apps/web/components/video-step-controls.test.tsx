/** @vitest-environment jsdom */
// レーンI：スロー再生・コマ送り・再生位置スクラバー。
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it } from "vitest";
import { installEnglish, setActiveLocale } from "@/lib/i18n";
import { en } from "@/lib/i18n-en";
import { frameStepSeconds, stepVideoTime, VideoStepControls } from "./video-step-controls";

let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});

afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
  setActiveLocale("ja");
});

// jsdom の video は長さ・再生位置を持たないので、テスト用に差し替える。
function fakeVideo(duration: number, currentTime = 0) {
  const video = document.createElement("video");
  let time = currentTime;
  let paused = 0;
  Object.defineProperty(video, "duration", { configurable: true, get: () => duration });
  Object.defineProperty(video, "currentTime", { configurable: true, get: () => time, set: (v: number) => { time = v; } });
  video.pause = () => { paused += 1; };
  return { video, paused: () => paused, setTime: (v: number) => { time = v; } };
}

function button(label: string) {
  const found = host.querySelector(`button[aria-label="${label}"]`) as HTMLButtonElement | null;
  if (!found) throw new Error(`button not found: ${label}`);
  return found;
}

async function click(label: string) {
  await act(async () => button(label).click());
}

it("stepVideoTime は 0 未満・長さ超過にならず、長さ不明なら下限だけ守る", () => {
  expect(stepVideoTime(0.01, -frameStepSeconds, 5)).toBe(0);
  expect(stepVideoTime(4.99, frameStepSeconds, 5)).toBe(5);
  expect(stepVideoTime(1, frameStepSeconds, 5)).toBeCloseTo(1 + 1 / 30);
  expect(stepVideoTime(10, 1, Number.NaN)).toBe(11);
  expect(stepVideoTime(0, -1, Number.NaN)).toBe(0);
  expect(frameStepSeconds).toBeLessThanOrEqual(0.04);
});

it("スロー切替で playbackRate が変わり、1倍に戻せる", async () => {
  const { video } = fakeVideo(5);
  await act(async () => root.render(<VideoStepControls video={video} />));
  expect(button("再生速度1倍").getAttribute("aria-pressed")).toBe("true");
  await click("再生速度0.25倍");
  expect(video.playbackRate).toBe(0.25);
  expect(video.defaultPlaybackRate).toBe(0.25);
  expect(button("再生速度0.25倍").getAttribute("aria-pressed")).toBe("true");
  await click("再生速度0.5倍");
  expect(video.playbackRate).toBe(0.5);
  await click("再生速度1倍");
  expect(video.playbackRate).toBe(1);
  expect(button("再生速度1倍").getAttribute("aria-pressed")).toBe("true");
  // 標準メニュー側で速度を変えても表示が追従する。
  await act(async () => { video.playbackRate = 0.5; video.dispatchEvent(new Event("ratechange")); });
  expect(button("再生速度0.5倍").getAttribute("aria-pressed")).toBe("true");
});

it("コマ送りで再生位置が前後に動き、0未満・長さ超過にならない。押すと一時停止する", async () => {
  const fake = fakeVideo(1, 0.5);
  await act(async () => root.render(<VideoStepControls video={fake.video} />));
  await click("1コマ進む");
  expect(fake.video.currentTime).toBeCloseTo(0.5 + 1 / 30);
  expect(fake.paused()).toBe(1);
  await click("1コマ戻す");
  await click("1コマ戻す");
  expect(fake.video.currentTime).toBeCloseTo(0.5 - 1 / 30);
  fake.setTime(0.01);
  await click("1コマ戻す");
  expect(fake.video.currentTime).toBe(0);
  fake.setTime(0.99);
  await click("1コマ進む");
  expect(fake.video.currentTime).toBe(1);
});

it("スクラバーを動かすと再生位置が変わり、再生位置の変化でスクラバーが追従する。長さ不明の間は無効", async () => {
  let duration = Number.NaN;
  const video = document.createElement("video");
  let time = 0;
  Object.defineProperty(video, "duration", { configurable: true, get: () => duration });
  Object.defineProperty(video, "currentTime", { configurable: true, get: () => time, set: (v: number) => { time = v; } });
  await act(async () => root.render(<VideoStepControls video={video} speed={false} scrubber />));
  const slider = host.querySelector('[data-testid="video-scrubber"]') as HTMLInputElement;
  expect(slider.getAttribute("aria-label")).toBe("再生位置");
  expect(slider.disabled).toBe(true);
  expect(host.querySelector('button[aria-label="再生速度1倍"]')).toBeNull();

  duration = 4;
  await act(async () => { video.dispatchEvent(new Event("loadedmetadata")); });
  expect(slider.disabled).toBe(false);
  expect(slider.max).toBe("4");

  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(slider, "2.5");
    slider.dispatchEvent(new Event("input", { bubbles: true }));
  });
  expect(video.currentTime).toBe(2.5);

  time = 3.2;
  await act(async () => { video.dispatchEvent(new Event("timeupdate")); });
  expect(Number(slider.value)).toBeCloseTo(3.2);
});

it("英語表示で日本語が残らない", async () => {
  installEnglish(en);
  setActiveLocale("en");
  const { video } = fakeVideo(5);
  await act(async () => root.render(<VideoStepControls video={video} scrubber />));
  const labels = [...host.querySelectorAll("[aria-label]")].map((el) => el.getAttribute("aria-label") ?? "");
  expect(labels).toEqual(expect.arrayContaining(["Playback position", "Back one frame", "Forward one frame", "Playback speed", "Playback speed 0.25x", "Full screen"]));
  expect(labels.join(" ")).not.toMatch(/[ぁ-んァ-ヶ一-龠]/);
});

it("全画面ボタンで requestFullscreen を呼び、無ければ webkitEnterFullscreen に落ちる", async () => {
  const { video } = fakeVideo(5);
  let standard = 0;
  let webkit = 0;
  Object.defineProperty(video, "requestFullscreen", { configurable: true, value: () => { standard += 1; return Promise.resolve(); } });
  Object.defineProperty(video, "webkitEnterFullscreen", { configurable: true, value: () => { webkit += 1; } });
  await act(async () => root.render(<VideoStepControls video={video} />));
  await click("全画面表示");
  expect(standard).toBe(1);
  expect(webkit).toBe(0);

  // 標準APIが無い環境（iPhone Safari相当）では webkit 側を使う。
  Object.defineProperty(video, "requestFullscreen", { configurable: true, value: undefined });
  await click("全画面表示");
  expect(webkit).toBe(1);

  // 標準APIが拒否されても落ちず、webkit 側を試す。
  Object.defineProperty(video, "requestFullscreen", { configurable: true, value: () => Promise.reject(new Error("denied")) });
  await click("全画面表示");
  await act(async () => {});
  expect(webkit).toBe(2);
});
