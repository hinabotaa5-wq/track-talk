/** @vitest-environment jsdom */
import { act, createElement } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";

// 特集モード（本体 #985）では、特集コーチ以外の詳細を直URLで開いても特集ページ（/coaching）へ戻す。
// 指定は API の DB が正本（本体 #1193）なので、クライアント側で並びを解決してから判定する。
const replace = vi.fn();
const nav = vi.hoisted(() => ({ id: "c-other" }));
const featuredMock = vi.hoisted(() => ({ ids: [] as string[] }));
vi.mock("next/navigation", () => ({
  useParams: () => ({ id: nav.id }),
  useRouter: () => ({ replace }),
}));
vi.mock("@/lib/featured-coaches", () => ({ loadFeaturedCoachIDs: () => Promise.resolve(featuredMock.ids) }));
import Layout from "./layout";

let root: Root;
let container: HTMLDivElement;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  container = document.createElement("div"); document.body.appendChild(container); root = createRoot(container);
  replace.mockClear();
  nav.id = "c-other";
  featuredMock.ids = [];
});
afterEach(async () => { await act(async () => root.unmount()); container.remove(); });

const render = async () => {
  await act(async () => root.render(createElement(Layout, null, createElement("div", null, "detail"))));
  // 解決が終わって落ち着くまで待つ。上限は約2秒。
  let last = "";
  for (let i = 0, stable = 0; i < 200 && stable < 3; i++) {
    await act(async () => { await new Promise((resolve) => setTimeout(resolve, 10)); });
    const html = container.innerHTML;
    stable = html !== "" && html === last ? stable + 1 : 0;
    last = html;
  }
};

it("特集モードでは、特集コーチ以外の詳細を解決後に /coaching へ送る", async () => {
  featuredMock.ids = ["c-featured"];
  await render();
  expect(replace).toHaveBeenCalledWith("/coaching");
  // 解決が終わるまでは子要素をそのまま出す。
  expect(container.textContent).toContain("detail");
});

it("特集コーチの詳細は送らない", async () => {
  featuredMock.ids = ["c-featured"];
  nav.id = "c-featured";
  await render();
  expect(replace).not.toHaveBeenCalled();
  expect(container.textContent).toContain("detail");
});

it("特集モードを切ると、どのコーチの詳細もそのまま開ける", async () => {
  await render();
  expect(replace).not.toHaveBeenCalled();
  expect(container.textContent).toContain("detail");
});

it("特集コーチが複数なら、並びに含まれる詳細は開け、含まれない詳細は /coaching へ送る（本体 #1063）", async () => {
  featuredMock.ids = ["c-featured", "c-second"];
  nav.id = "c-second";
  await render();
  expect(replace).not.toHaveBeenCalled();
  nav.id = "c-other";
  await act(async () => root.render(createElement(Layout, null, createElement("div", null, "detail"))));
  for (let i = 0; i < 50 && replace.mock.calls.length === 0; i++) {
    await act(async () => { await new Promise((resolve) => setTimeout(resolve, 10)); });
  }
  expect(replace).toHaveBeenCalledWith("/coaching");
});
