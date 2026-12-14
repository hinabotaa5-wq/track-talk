/** @vitest-environment jsdom */
import { renderToStaticMarkup } from "react-dom/server";
import { expect, it, vi } from "vitest";
import { YenPriceNote } from "./yen-price-note";

const localeState = vi.hoisted(() => ({ locale: "ja" as "ja" | "en" }));
vi.mock("@/components/locale-provider", () => ({ useLocale: () => localeState.locale }));

it("英語表示では円価格が日本居住者向け・税込・換算なしと明示される（#1835）", () => {
  localeState.locale = "en";
  const html = renderToStaticMarkup(<YenPriceNote />);
  expect(html).toContain("for customers residing in Japan");
  expect(html).toContain("include tax");
  expect(html).toContain("not converted");
  expect(html).not.toContain("$");
});

it("日本語表示では注記を出さない（#1835）", () => {
  localeState.locale = "ja";
  expect(renderToStaticMarkup(<YenPriceNote />)).toBe("");
});
