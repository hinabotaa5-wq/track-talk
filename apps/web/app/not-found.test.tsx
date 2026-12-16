/** @vitest-environment jsdom */
import { renderToStaticMarkup } from "react-dom/server";
import { expect, it, vi } from "vitest";
import NotFound from "./not-found";

const localeState = vi.hoisted(() => ({ locale: "ja" as "ja" | "en" }));
vi.mock("@/components/locale-provider", () => ({ useLocale: () => localeState.locale }));

it("404は英語表示で英語、日本語表示で従来文言になる（#1834）", () => {
  localeState.locale = "en";
  const en = renderToStaticMarkup(<NotFound />);
  expect(en).toContain("Page not found");
  expect(en).toContain("Back to top");
  expect(en).toContain('href="/coaching"');
  localeState.locale = "ja";
  const ja = renderToStaticMarkup(<NotFound />);
  expect(ja).toContain("ページが見つかりません");
  expect(ja).toContain("トップへ戻る");
});
