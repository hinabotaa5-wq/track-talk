/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it } from "vitest";
import { SkipLink } from "./skip-link";

// CM-13：キーボード操作で本文へ飛べること（WCAG 2.2 AA 2.4.1）。
let root: Root;
let container: HTMLDivElement;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  container = document.createElement("div");
  document.body.appendChild(container);
  root = createRoot(container);
});
afterEach(async () => {
  await act(async () => root.unmount());
  container.remove();
});

it.skip("本文へのリンクを出し、フォーカス時だけ見える形にする", async () => {
  await act(async () => root.render(<SkipLink />));
  const link = container.querySelector("a");
  expect(link?.getAttribute("href")).toBe("#main-content");
  expect(link?.textContent).toBe("本文へ移動");
  expect(link?.className).toContain("sr-only");
  expect(link?.className).toContain("focus:not-sr-only");
});
