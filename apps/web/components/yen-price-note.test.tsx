/** @vitest-environment jsdom */
import { renderToStaticMarkup } from "react-dom/server";
import { expect, it, vi } from "vitest";
import { YenPriceNote } from "./yen-price-note";

const localeState = vi.hoisted(() => ({ locale: "ja" as "ja" | "en" }));
vi.mock("@/components/locale-provider", () => ({ useLocale: () => localeState.locale }));

it("英語表示では円は日本居住者向け・税込、ドルは米国居住者向け・税別と明示し、「換算しない」とは書かない（#1835、英語表示のドル表示）", () => {
  localeState.locale = "en";
  const html = renderToStaticMarkup(<YenPriceNote />);
  expect(html).toContain("Prices in yen (¥) are for customers residing in Japan and include tax.");
  expect(html).toContain("Prices in U.S. dollars ($) are for customers residing in the U.S. and do not include sales tax");
  expect(html).toContain("country of residence on your account");
  expect(html).not.toContain("not converted");
});

it("日本語表示では注記を出さない（#1835）", () => {
  localeState.locale = "ja";
  expect(renderToStaticMarkup(<YenPriceNote />)).toBe("");
});
