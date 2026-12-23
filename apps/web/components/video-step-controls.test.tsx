/** @vitest-environment jsdom */
// レーンI の再生位置スクラバー（#2383 でコマ送り・再生速度・全画面ボタンは削除）。
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it } from "vitest";
import { installEnglish, setActiveLocale } from "@/lib/i18n";
import { en } from "@/lib/i18n-en";
import { clampVideoTime, VideoStepControls } from "./video-step-controls";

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
function fakeVideo(duration: number) {
  const video = document.createElement("video");
  let time = 0;
  Object.defineProperty(video, "duration", { configurable: true, get: () => duration });
  Object.defineProperty(video, "currentTime", { configurable: true, get: () => time, set: (v: number) => { time = v; } });
  return { video };
}

it("clampVideoTime は 0 未満・長さ超過にならず、長さ不明なら下限だけ守る", () => {
  expect(clampVideoTime(-0.5, 5)).toBe(0);
  expect(clampVideoTime(6, 5)).toBe(5);
  expect(clampVideoTime(1.25, 5)).toBe(1.25);
  expect(clampVideoTime(11, Number.NaN)).toBe(11);
  expect(clampVideoTime(-1, Number.NaN)).toBe(0);
});

// #2383：動画の下の操作ボタン（コマ送り・再生速度・全画面）は出さない。スクラバーだけ残す。
it("コマ送り・再生速度・全画面のボタンを出さない", async () => {
  const { video } = fakeVideo(5);
  await act(async () => root.render(<VideoStepControls video={video} />));
  expect(host.querySelectorAll("button")).toHaveLength(0);
  expect(host.querySelector('[data-testid="video-scrubber"]')).not.toBeNull();
});

it("スクラバーを動かすと再生位置が変わり、再生位置の変化でスクラバーが追従する。長さ不明の間は無効", async () => {
  let duration = Number.NaN;
  const video = document.createElement("video");
  let time = 0;
  Object.defineProperty(video, "duration", { configurable: true, get: () => duration });
  Object.defineProperty(video, "currentTime", { configurable: true, get: () => time, set: (v: number) => { time = v; } });
  await act(async () => root.render(<VideoStepControls video={video} />));
  const slider = host.querySelector('[data-testid="video-scrubber"]') as HTMLInputElement;
  expect(slider.getAttribute("aria-label")).toBe("再生位置");
  expect(slider.disabled).toBe(true);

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
  await act(async () => root.render(<VideoStepControls video={video} />));
  const labels = [...host.querySelectorAll("[aria-label]")].map((el) => el.getAttribute("aria-label") ?? "");
  expect(labels).toEqual(["Playback position"]);
  expect(labels.join(" ")).not.toMatch(/[ぁ-んァ-ヶ一-龠]/);
});
