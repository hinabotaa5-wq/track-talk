/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { Header } from "./header";
import { ScreenLoader } from "./screen-loader";
import { clearLinkPending } from "@/lib/pending-link";

// #2102：ヘッダー戻るは、押した瞬間に読み込み表示を出し、コーチ・選手の専用画面では
// 戻り先を空き時間に先読みしておく。戻り先そのものは従来どおり。
const { replace, back, prefetch } = vi.hoisted(() => ({ replace: vi.fn(), back: vi.fn(), prefetch: vi.fn() }));
let pathname = "/coach/reviewing";
vi.mock("next/navigation", () => ({ usePathname: () => pathname, useRouter: () => ({ replace, back, prefetch, push: vi.fn() }) }));
vi.mock("./auth-provider", () => ({ useAuth: () => ({ session: {}, profile: null }) }));
vi.mock("./leave-guard", () => ({ useLeaveGuard: () => ({ confirmLeave: () => false }), useGuardedLinkClick: () => vi.fn() }));

let container: HTMLDivElement;
let root: ReturnType<typeof createRoot>;

beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  vi.useFakeTimers();
  replace.mockReset(); back.mockReset(); prefetch.mockReset();
  container = document.createElement("div");
  document.body.appendChild(container);
  root = createRoot(container);
});

afterEach(async () => {
  await act(async () => root.unmount());
  container.remove();
  clearLinkPending();
  vi.useRealTimers();
});

async function render(path: string) {
  pathname = path;
  await act(async () => root.render(<><Header /><ScreenLoader /></>));
}

const backButton = () => container.querySelector<HTMLButtonElement>('button[aria-label="戻る"]')!;
const loader = () => container.querySelector(".screen-loader")!;

it("コーチ子画面では戻り先 /coach を先読みし、押した瞬間に読み込み表示を出す", async () => {
  window.history.replaceState({}, "", "/coach/reviewing");
  await render("/coach/reviewing");
  expect(prefetch).not.toHaveBeenCalled();
  await act(async () => vi.advanceTimersByTime(1_600));
  expect(prefetch).toHaveBeenCalledWith("/coach");

  expect(loader().className).toContain("hidden");
  await act(async () => backButton().click());
  expect(replace).toHaveBeenCalledWith("/coach");
  expect(back).not.toHaveBeenCalled();
  expect(loader().className).toContain("flex");
  expect(backButton().getAttribute("aria-busy")).toBe("true");
});

it("選手の依頼詳細（入れ子）では戻り先 /coaching を先読みし、読み込み表示を出す", async () => {
  window.history.replaceState({}, "", "/coaching/requests/example");
  await render("/coaching/requests/example");
  await act(async () => vi.advanceTimersByTime(1_600));
  expect(prefetch).toHaveBeenCalledWith("/coaching");

  await act(async () => backButton().click());
  expect(replace).toHaveBeenCalledWith("/coaching");
  expect(loader().className).toContain("flex");
});

it("選手一覧から履歴で戻る画面では、履歴の1つ前を先読みする", async () => {
  window.history.replaceState({}, "", "/player");
  await render("/player");
  window.history.pushState({}, "", "/me/coaching/requests");
  await render("/me/coaching/requests");
  await act(async () => vi.advanceTimersByTime(1_600));
  expect(prefetch).toHaveBeenCalledWith("/player");

  await act(async () => backButton().click());
  expect(back).toHaveBeenCalledOnce();
  expect(loader().className).toContain("flex");
});

it("対象範囲外の画面では先読みを増やさないが、読み込み表示は出す", async () => {
  window.history.replaceState({}, "", "/terms");
  await render("/terms");
  await act(async () => vi.advanceTimersByTime(1_600));
  expect(prefetch).not.toHaveBeenCalled();

  await act(async () => backButton().click());
  expect(replace).toHaveBeenCalledWith("/coaching");
  expect(loader().className).toContain("flex");
});

it("申込みフォームで履歴が切れているときは、指定コーチのスライドへ戻る（本体 #2282）", async () => {
  window.history.replaceState({}, "", "/coaching/new?coach=coach-1&pay=card");
  await render("/coaching/new");
  await act(async () => backButton().click());
  expect(replace).toHaveBeenCalledWith("/coaching?coach=coach-1");
  expect(back).not.toHaveBeenCalled();
});

it("依頼詳細では通知ベルを出す（本体 #2282）", async () => {
  window.history.replaceState({}, "", "/coaching/requests/example");
  await render("/coaching/requests/example");
  expect(container.querySelector('button[aria-label="通知"]')).not.toBeNull();
});
