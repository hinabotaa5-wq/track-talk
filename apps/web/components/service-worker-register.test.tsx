/** @vitest-environment jsdom */
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ServiceWorkerRegister, serviceWorkerURL } from "./service-worker-register";

const scheduled = vi.hoisted(() => ({ callbacks: [] as Array<() => void> }));
vi.mock("@/lib/after-startup", () => ({
  afterStartup: (callback: () => void) => { scheduled.callbacks.push(callback); return () => {}; },
}));

let root: Root;
let container: HTMLDivElement;
const register = vi.fn(async () => ({}));
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  scheduled.callbacks = [];
  register.mockClear();
  Object.defineProperty(navigator, "serviceWorker", { configurable: true, value: { register } });
  container = document.createElement("div");
  root = createRoot(container);
});
afterEach(async () => {
  await act(async () => root.unmount());
  Reflect.deleteProperty(navigator, "serviceWorker");
});

it("起動が済んでから sw.js を登録する（購読はしない、本体 #1165）", async () => {
  await act(async () => root.render(<ServiceWorkerRegister enabled />));
  expect(register).not.toHaveBeenCalled();
  expect(scheduled.callbacks).toHaveLength(1);
  scheduled.callbacks[0]();
  expect(register).toHaveBeenCalledWith("/sw.js?v=4", { scope: "/" });
});

it("開発サーバーでは登録しない", async () => {
  await act(async () => root.render(<ServiceWorkerRegister enabled={false} />));
  expect(scheduled.callbacks).toHaveLength(0);
  expect(register).not.toHaveBeenCalled();
});

it("登録 URL の版は通知の登録（lib/push.ts）と同じ", () => {
  const push = readFileSync(join(process.cwd(), "lib/push.ts"), "utf8");
  expect(push).toContain(`register("${serviceWorkerURL}", { scope: "/" })`);
  expect(push).not.toContain("/sw.js?v=3");
});
