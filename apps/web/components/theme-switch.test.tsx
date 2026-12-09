/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it } from "vitest";
import { ThemeSwitch } from "./theme-switch";

let container: HTMLDivElement;
let root: Root;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  container = document.createElement("div");
  document.body.appendChild(container);
  root = createRoot(container);
});
afterEach(async () => { await act(async () => root.unmount()); container.remove(); });

// 本体 #1473：360px で「端末の設定」が切れないよう、狭い画面は等幅の3列をやめてラベルの長さで分ける。
// 実際の幅（360px で3ラベルとも scrollWidth ≤ clientWidth）は PR 本文の Playwright 実測で確認する。jsdom はレイアウトしないので、ここでは組み方だけを固定する。
it("狭い画面は flex で並べ、sm 以上だけ3等分のグリッドにする（本体 #1473）", async () => {
  await act(async () => root.render(<ThemeSwitch />));
  const group = container.querySelector('[role="radiogroup"]');
  const classes = group?.className.split(/\s+/) ?? [];
  expect(classes).toContain("flex");
  expect(classes).toContain("sm:grid");
  expect(classes).toContain("sm:grid-cols-3");
  expect(classes).not.toContain("grid");
  expect(classes).not.toContain("grid-cols-3");
});

it("3つとも flex-auto で、縮むのは「端末の設定」だけ。ラベルと切り替えの役割は変わらない（本体 #1473）", async () => {
  await act(async () => root.render(<ThemeSwitch />));
  const radios = [...container.querySelectorAll('[role="radio"]')];
  expect(radios.map((r) => r.textContent)).toEqual(["ライト", "ダーク", "端末の設定"]);
  for (const r of radios) expect(r.className.split(/\s+/)).toContain("flex-auto");
  expect(radios.map((r) => r.className.split(/\s+/).includes("shrink-0"))).toEqual([true, true, false]);
  await act(async () => (radios[1] as HTMLButtonElement).click());
  expect(radios.map((r) => r.getAttribute("aria-checked"))).toEqual(["false", "true", "false"]);
});
