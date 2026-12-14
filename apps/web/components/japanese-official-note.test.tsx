/** @vitest-environment jsdom */
import { renderToStaticMarkup } from "react-dom/server";
import { expect, it, vi } from "vitest";
import NotFound from "@/app/not-found";
import { EnglishLegalSummary } from "./japanese-official-note";

const localeState = vi.hoisted(() => ({ locale: "ja" as "ja" | "en" }));
vi.mock("@/components/locale-provider", () => ({ useLocale: () => localeState.locale }));

it("英語表示では規約の英語要約と米国向け文書へのリンクが出る（#1834）", () => {
  localeState.locale = "en";
  const html = renderToStaticMarkup(<EnglishLegalSummary document="terms" />);
  expect(html).toContain("the Japanese text below is authoritative");
  expect(html).toContain('href="/legal/us-terms"');
  expect(html).toContain('href="/legal/us-privacy"');
});

it("日本語表示では英語要約を出さない（#1834）", () => {
  localeState.locale = "ja";
  expect(renderToStaticMarkup(<EnglishLegalSummary document="privacy" />)).toBe("");
});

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
