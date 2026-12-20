/** @vitest-environment jsdom */
import { renderToStaticMarkup } from "react-dom/server";
import { expect, it, vi } from "vitest";
import NotFound from "./not-found";

const localeState = vi.hoisted(() => ({ locale: "ja" as "ja" | "en", pathname: "/coach/requests/abc" as string | null }));
vi.mock("@/components/locale-provider", () => ({ useLocale: () => localeState.locale }));
vi.mock("next/navigation", () => ({ usePathname: () => localeState.pathname }));

it("404は英語表示で英語、日本語表示で従来文言になる（#1834）", () => {
  localeState.locale = "en";
  localeState.pathname = "/coach/requests/abc";
  const en = renderToStaticMarkup(<NotFound />);
  expect(en).toContain("Page not found");
  expect(en).toContain("Back to top");
  expect(en).toContain('href="/coaching"');
  localeState.locale = "ja";
  const ja = renderToStaticMarkup(<NotFound />);
  expect(ja).toContain("ページが見つかりません");
  expect(ja).toContain("トップへ戻る");
});

it("/en 配下の404は日本語表示でも英語で出す（#2096）", () => {
  localeState.locale = "ja";
  localeState.pathname = "/en/coach/requests/abc";
  const html = renderToStaticMarkup(<NotFound />);
  expect(html).toContain("Page not found");
  expect(html).toContain("Back to top");
  expect(html).not.toContain("ページが見つかりません");
});
