/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { StartupSplash } from "./startup-splash";

type TestProfile = { nickname: string | null; birth_year_known: boolean; overseas_consent?: boolean } | null;
// loading はプロフィール取得の完了まで、sessionLoading はセッション確定まで（本体 #1165 で起動画面は後者で閉じる）。
const auth = vi.hoisted(() => ({ loading: true, sessionLoading: true, profile: null as TestProfile }));
const nav = vi.hoisted(() => ({ pathname: "/" }));
vi.mock("@/components/auth-provider", () => ({ useAuth: () => auth }));
vi.mock("next/navigation", () => ({ usePathname: () => nav.pathname }));

let root: Root;
let container: HTMLDivElement;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  vi.useFakeTimers();
  auth.loading = true;
  auth.sessionLoading = true;
  auth.profile = null;
  nav.pathname = "/";
  container = document.createElement("div");
  root = createRoot(container);
});
afterEach(async () => {
  await act(async () => root.unmount());
  vi.useRealTimers();
});

it("JavaScriptの実行前から白い背景の中央にインラインロゴを描ける", () => {
  const html = renderToStaticMarkup(<StartupSplash />);
  container.innerHTML = html;
  const splash = container.querySelector<HTMLElement>("#startup-splash")!;
  expect(splash.style.position).toBe("fixed");
  // 背景はテーマ(--background)に連動しない固定の白(本体 #1280)。
  expect(splash.style.background).not.toContain("var(");
  expect(splash.style.background).toBe("rgb(255, 255, 255)");
  const logo = splash.querySelector<HTMLElement>("#startup-splash-logo")!;
  expect(logo.querySelectorAll("svg path")).toHaveLength(3);
  expect(splash.querySelector("img")).toBeNull();
});

it("ダーク表示(data-theme=\"dark\")のときも起動画面の背景は白のまま変わらない", async () => {
  document.documentElement.setAttribute("data-theme", "dark");
  try {
    await act(async () => root.render(<StartupSplash />));
    const splash = container.querySelector<HTMLElement>("#startup-splash")!;
    expect(splash.style.background).not.toContain("var(");
    expect(splash.style.background).toBe("rgb(255, 255, 255)");
  } finally {
    document.documentElement.removeAttribute("data-theme");
  }
});

it("ロゴは容器の高さではなく小さい側の画面高さを基準に中央に置く(ツールバーの出入りで動かない)", () => {
  const html = renderToStaticMarkup(<StartupSplash />);
  container.innerHTML = html;
  const splash = container.querySelector<HTMLElement>("#startup-splash")!;
  // 容器側の中央寄せは使わない。容器の高さはツールバーの出入りで変わるため。
  expect(splash.style.placeItems).toBe("");
  const logo = splash.querySelector<HTMLElement>("#startup-splash-logo")!;
  expect(logo.style.position).toBe("absolute");
  expect(logo.style.top).toBe("50svh");
  expect(logo.style.left).toBe("50%");
});

it("準備が済んだらフェードしてから閉じ、その後の再読み込み状態では再表示しない", async () => {
  await act(async () => root.render(<StartupSplash />));
  expect(container.querySelector("#startup-splash")).not.toBeNull();
  await act(async () => vi.advanceTimersByTimeAsync(500));
  expect(container.querySelector("#startup-splash")).not.toBeNull();
  auth.sessionLoading = false;
  await act(async () => root.render(<StartupSplash />));
  await act(async () => vi.advanceTimersByTimeAsync(20));
  // 急に消さず、フェード中の状態を経由する。
  expect(container.querySelector("#startup-splash")?.getAttribute("data-state")).toBe("leaving");
  await act(async () => vi.advanceTimersByTimeAsync(400));
  expect(container.querySelector("#startup-splash")).toBeNull();
  auth.sessionLoading = true;
  await act(async () => root.render(<StartupSplash />));
  expect(container.querySelector("#startup-splash")).toBeNull();
});

it("認証の応答がない場合もロゴを表示したまま閉じ込めない", async () => {
  await act(async () => root.render(<StartupSplash />));
  await act(async () => vi.advanceTimersByTimeAsync(10000));
  expect(container.querySelector("#startup-splash")?.getAttribute("data-state")).toBe("leaving");
  await act(async () => vi.advanceTimersByTimeAsync(400));
  expect(container.querySelector("#startup-splash")).toBeNull();
});

it("ニックネームを決める前の人は、決める画面に移るまでホームを見せずにロゴを出し続ける", async () => {
  await act(async () => root.render(<StartupSplash />));
  auth.sessionLoading = false;
  auth.profile = { nickname: null, birth_year_known: false, overseas_consent: true };
  await act(async () => root.render(<StartupSplash />));
  await act(async () => vi.advanceTimersByTimeAsync(1000));
  expect(container.querySelector("#startup-splash")?.getAttribute("data-state")).toBe("shown");
  nav.pathname = "/me/profile";
  await act(async () => root.render(<StartupSplash />));
  await act(async () => vi.advanceTimersByTimeAsync(20));
  expect(container.querySelector("#startup-splash")?.getAttribute("data-state")).toBe("leaving");
  await act(async () => vi.advanceTimersByTimeAsync(400));
  expect(container.querySelector("#startup-splash")).toBeNull();
});

it("同意を記録するあいだも、ホームを見せずにロゴを出し続ける", async () => {
  await act(async () => root.render(<StartupSplash />));
  auth.sessionLoading = false;
  auth.profile = { nickname: null, birth_year_known: false, overseas_consent: false };
  nav.pathname = "/me/profile";
  await act(async () => root.render(<StartupSplash />));
  await act(async () => vi.advanceTimersByTimeAsync(1000));
  expect(container.querySelector("#startup-splash")?.getAttribute("data-state")).toBe("shown");
  // 記録できてプロフィールを読み直すと、決める画面のまま閉じる。
  auth.profile = { nickname: null, birth_year_known: false, overseas_consent: true };
  await act(async () => root.render(<StartupSplash />));
  await act(async () => vi.advanceTimersByTimeAsync(20));
  expect(container.querySelector("#startup-splash")?.getAttribute("data-state")).toBe("leaving");
});

it("決める画面に移れないままでも、10秒で閉じて閉じ込めない", async () => {
  auth.sessionLoading = false;
  auth.profile = { nickname: null, birth_year_known: false, overseas_consent: true };
  await act(async () => root.render(<StartupSplash />));
  await act(async () => vi.advanceTimersByTimeAsync(10000));
  expect(container.querySelector("#startup-splash")?.getAttribute("data-state")).toBe("leaving");
});

it("セッションが確定したら、プロフィールの取得を待たずに閉じる（本体 #1165）", async () => {
  await act(async () => root.render(<StartupSplash />));
  auth.sessionLoading = false;
  auth.loading = true; // /v1/me はまだ届いていない
  auth.profile = null;
  await act(async () => root.render(<StartupSplash />));
  await act(async () => vi.advanceTimersByTimeAsync(20));
  expect(container.querySelector("#startup-splash")?.getAttribute("data-state")).toBe("leaving");
  await act(async () => vi.advanceTimersByTimeAsync(400));
  expect(container.querySelector("#startup-splash")).toBeNull();
});

it("セッションが確定しても、届いたプロフィールで決める画面へ移す前提の間は閉じない（本体 #1165）", async () => {
  await act(async () => root.render(<StartupSplash />));
  auth.sessionLoading = false;
  auth.loading = true;
  auth.profile = { nickname: null, birth_year_known: false, overseas_consent: true };
  await act(async () => root.render(<StartupSplash />));
  await act(async () => vi.advanceTimersByTimeAsync(1000));
  expect(container.querySelector("#startup-splash")?.getAttribute("data-state")).toBe("shown");
  // 移し終えなくても10秒で閉じる。
  await act(async () => vi.advanceTimersByTimeAsync(9000));
  expect(container.querySelector("#startup-splash")?.getAttribute("data-state")).toBe("leaving");
});
