import { renderToStaticMarkup } from "react-dom/server";
import { expect, it, afterEach } from "vitest";
import { setActiveLocale, installEnglish } from "@/lib/i18n";
import { en } from "@/lib/i18n-en";
import { rememberImport } from "@/lib/import-freshness";
import { ImportFreshness } from "./import-freshness";

afterEach(() => setActiveLocale("ja"));

it("shows the Tokyo date and only warns for stale data", () => {
  const rows: unknown[] = [];
  const render = () => renderToStaticMarkup(<ImportFreshness rows={rows} />);
  expect(render()).toBe("");
  rememberImport(rows, { data_updated_at: "2026-12-17T16:00:00Z", data_stale: false });
  expect(render()).toContain("2026年12月18日");
  expect(render()).not.toContain("公式サイト");
  rememberImport(rows, { data_updated_at: null, data_stale: true });
  expect(render()).toContain("公式サイト");
  installEnglish(en);
  setActiveLocale("en");
  expect(render()).toContain("official event website");
});
