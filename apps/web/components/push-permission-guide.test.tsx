/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { PushPermissionGuide } from "./push-permission-guide";

const push = vi.hoisted(() => ({
  readPushSubscription: vi.fn(),
  registerPushSubscription: vi.fn(),
}));
vi.mock("@/lib/push", () => ({ ...push, pushSupported: () => true }));
vi.mock("@/lib/analytics", () => ({ trackEvent: vi.fn() }));
vi.mock("@/lib/after-startup", () => ({
  afterStartup: (callback: () => void) => {
    queueMicrotask(callback);
    return () => {};
  },
}));

const requestPermission = vi.fn();
let container: HTMLDivElement;
let root: Root;

beforeEach(() => {
  // jsdom は dialog のトップレイヤーを実装していない。
  Object.defineProperties(HTMLDialogElement.prototype, {
    showModal: { configurable: true, value(this: HTMLDialogElement) { this.open = true; } },
    close: { configurable: true, value(this: HTMLDialogElement) { this.open = false; } },
  });
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.stubGlobal("Notification", { permission: "default", requestPermission });
  requestPermission.mockReset().mockResolvedValue("granted");
  push.readPushSubscription.mockReset().mockResolvedValue(null);
  push.registerPushSubscription.mockReset().mockResolvedValue(undefined);
  localStorage.clear();
  container = document.createElement("div");
  document.body.appendChild(container);
  root = createRoot(container);
});

afterEach(async () => {
  await act(async () => root.unmount());
  container.remove();
  document.querySelector('[aria-modal="true"]')?.remove();
  Reflect.deleteProperty(HTMLDialogElement.prototype, "showModal");
  Reflect.deleteProperty(HTMLDialogElement.prototype, "close");
  // iOS ケースで差し替えた UA・タッチ点数・matchMedia を後続テストへ残さない。
  Reflect.deleteProperty(window.navigator, "userAgent");
  Reflect.deleteProperty(window.navigator, "maxTouchPoints");
  Reflect.deleteProperty(window, "matchMedia");
  vi.unstubAllGlobals();
});

function render(home = false, completedReviewId?: string) {
  return act(async () => root.render(
    <PushPermissionGuide
      home={home}
      completedReviewId={completedReviewId}
      userId="fixture"
      renderControl={home ? undefined : (_, open) => <button onClick={open}>通知設定</button>}
    />,
  ));
}

async function click(label: string) {
  const button = [...container.querySelectorAll("button")].find((item) => item.textContent === label)!;
  await act(async () => button.click());
}

it("waits for the active modal and only requests permission from the sheet", async () => {
  const otherModal = document.createElement("div");
  otherModal.setAttribute("aria-modal", "true");
  document.body.appendChild(otherModal);

  await render(true);
  expect(container.querySelector("dialog")).toBeNull();
  await act(async () => otherModal.remove());
  expect(container.querySelector("dialog[open]")).not.toBeNull();
  expect(requestPermission).not.toHaveBeenCalled();

  await click("通知を受け取る");
  expect(requestPermission).toHaveBeenCalledTimes(1);
  expect(push.registerPushSubscription).toHaveBeenCalledExactlyOnceWith("fixture");
  expect(container.querySelector("dialog")).toBeNull();
});

it("does not show an automatic sheet when this browser already has a subscription", async () => {
  push.readPushSubscription.mockResolvedValue({ endpoint: "fixture" });
  await render(true);
  expect(container.querySelector("dialog")).toBeNull();
  expect(requestPermission).not.toHaveBeenCalled();
});

it("lets the user open the sheet manually during the seven-day deferral and enable notifications", async () => {
  const clock = vi.spyOn(Date, "now").mockReturnValue(1_000_000);
  try {
    await render();
    await click("通知設定");
    await click("あとで");
    expect(requestPermission).not.toHaveBeenCalled();

    // 「あとで」は自動表示だけを止める。自分で開けば期間中でもその場でオンにできる。
    clock.mockReturnValue(1_000_000 + 60 * 1000);
    await click("通知設定");
    expect(container.querySelector("dialog[open]")).not.toBeNull();
    await click("通知を受け取る");
    expect(requestPermission).toHaveBeenCalledTimes(1);
    expect(push.registerPushSubscription).toHaveBeenCalledExactlyOnceWith("fixture");
    expect(container.querySelector("dialog")).toBeNull();
  } finally {
    clock.mockRestore();
  }
});

it("shows the home sheet again after seven days instead of only once ever", async () => {
  const clock = vi.spyOn(Date, "now").mockReturnValue(1_000_000);
  try {
    await render(true);
    expect(container.querySelector("dialog[open]")).not.toBeNull();
    await click("あとで");

    // 7日以内は自動で出ない。
    clock.mockReturnValue(1_000_000 + 7 * 24 * 60 * 60 * 1000 - 1);
    await act(async () => root.unmount());
    root = createRoot(container);
    await render(true);
    expect(container.querySelector("dialog")).toBeNull();

    // 7日過ぎればまた自動で出る。
    clock.mockReturnValue(1_000_000 + 7 * 24 * 60 * 60 * 1000);
    await act(async () => root.unmount());
    root = createRoot(container);
    await render(true);
    expect(container.querySelector("dialog[open]")).not.toBeNull();
  } finally {
    clock.mockRestore();
  }
});

it("offers the review-specific sheet once per completed checkout, but not during the deferral", async () => {
  vi.useFakeTimers();
  try {
  const key = "tracktalk:push-guide:default:fixture:snoozed-until";
  localStorage.setItem(key, String(Date.now() + 60_000));

  // 「あとで」の期間中は、申込み完了でも自動では出さない。
  await render(false, "first-review");
  await act(async () => { await vi.advanceTimersByTimeAsync(3_000); });
  expect(container.querySelector("dialog")).toBeNull();
  expect(requestPermission).not.toHaveBeenCalled();

  localStorage.removeItem(key);
  await render();
  await render(false, "first-review");
  // 完了直後は完了内容を読めるよう遅らせて出す（本体 #2282）。
  expect(container.querySelector("dialog")).toBeNull();
  await act(async () => { await vi.advanceTimersByTimeAsync(3_000); });
  expect(container.querySelector("dialog[open]")?.textContent).toContain("コーチが添削を返したら通知します。");
  await click("あとで");
  expect(Number(localStorage.getItem(key))).toBeGreaterThan(Date.now() + 6 * 24 * 60 * 60 * 1000);

  // 同じ申込みでは二度出ない。期間が過ぎれば次の申込みで出る。
  localStorage.removeItem(key);
  await render();
  await render(false, "first-review");
  await act(async () => { await vi.advanceTimersByTimeAsync(3_000); });
  expect(container.querySelector("dialog[open]")).toBeNull();
  await render(false, "second-review");
  await act(async () => { await vi.advanceTimersByTimeAsync(3_000); });
  expect(container.querySelector("dialog[open]")).not.toBeNull();
  } finally {
    vi.useRealTimers();
  }
});

it.each([
  [
    "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1",
    "Safari で、アドレスバー左の「≡」から「共有」を開く",
  ],
  [
    "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) CriOS/130.0 Mobile/15E148 Safari/604.1",
    "Safari で TrackTalk を開き、アドレスバー左の「≡」から「共有」を開く",
  ],
])("shows the corrected install steps on iOS (%s)", async (userAgent, firstStep) => {
  Object.defineProperty(window.navigator, "userAgent", { configurable: true, get: () => userAgent });
  Object.defineProperty(window.navigator, "maxTouchPoints", { configurable: true, get: () => 5 });
  window.matchMedia = vi.fn().mockReturnValue({ matches: false }) as typeof window.matchMedia;
  await render(true);
  const text = container.querySelector("dialog[open]")?.textContent ?? "";
  expect(text).toContain(firstStep);
  expect(text).toContain("「ホーム画面に追加」を選び、「追加」をタップ");
  expect(text).toContain("ホーム画面の TrackTalk を開く");
  expect(text).not.toContain("Safari の共有ボタンをタップ");
  // 未追加の iPhone ではこの場で許可できないので、理由を出して追加案内だけにする。
  expect(text).toContain("ホーム画面に追加したアプリからだけ通知を許可できます");
  const labels = [...container.querySelectorAll("dialog button")].map((item) => item.textContent);
  expect(labels).not.toContain("通知を受け取る");
});

it("shows the Android app-settings step in an Android in-app browser when permission is denied", async () => {
  vi.stubGlobal("Notification", { permission: "denied", requestPermission });
  Object.defineProperty(window.navigator, "userAgent", {
    configurable: true,
    get: () => "Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0 Mobile Safari/537.36 Instagram 314.0.0.46.101 Android (34/14; 420dpi; 1080x2400; Google/google; Pixel 8; shiba; shiba; ja_JP; 548907732)",
  });
  Object.defineProperty(window.navigator, "maxTouchPoints", { configurable: true, get: () => 5 });
  await render();
  await click("通知設定");
  expect(container.querySelector("dialog[open]")?.textContent).toContain("「アプリ」から TrackTalk を選ぶ");
  // シートで終わらせず、通知のトグル画面への入口も出す。
  expect(container.querySelector('dialog a[href="/me/push"]')?.textContent).toContain("通知設定を開く");
});

it.each(["granted", "denied"])("does not prompt on review completion when permission is %s", async (permission) => {
  vi.stubGlobal("Notification", { permission, requestPermission });
  await render(false, "first-review");
  expect(container.querySelector("dialog[open]")).toBeNull();
  expect(requestPermission).not.toHaveBeenCalled();
});
