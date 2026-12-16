/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { JapaneseLegalGate } from "./japanese-legal-gate";

vi.mock("next/navigation", () => ({ usePathname: () => "/terms" }));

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
  window.history.replaceState(null, "", "/");
});

function setBrowserLanguage(language: string) {
  Object.defineProperty(window.navigator, "language", { value: language, configurable: true });
  Object.defineProperty(window.navigator, "languages", { value: [language], configurable: true });
}

async function renderGate() {
  await act(async () =>
    root.render(
      <JapaneseLegalGate>
        <p>日本語の規約本文</p>
      </JapaneseLegalGate>,
    ),
  );
  return container.innerHTML;
}

it("英語ブラウザでは日本語本文を出さず米国向け文書と日本語文書の明示リンクを出す（fail-closed）", async () => {
  setBrowserLanguage("en-US");
  const html = await renderGate();
  expect(html).not.toContain("日本語の規約本文");
  expect(html).toContain('href="/legal/us-terms"');
  expect(html).toContain('href="/terms?document=ja"');
});

it("?document=ja は英語ブラウザでも日本語本文を出す（日本居住者の明示選択）", async () => {
  setBrowserLanguage("en-US");
  window.history.replaceState(null, "", "/terms?document=ja");
  const html = await renderGate();
  expect(html).toContain("日本語の規約本文");
});

it("日本語ブラウザでは本文をそのまま出す", async () => {
  setBrowserLanguage("ja-JP");
  const html = await renderGate();
  expect(html).toContain("日本語の規約本文");
});
