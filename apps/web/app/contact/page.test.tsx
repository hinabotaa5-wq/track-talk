import { describe, expect, it } from "vitest";
import { renderToString } from "react-dom/server";
import { ContactView } from "./page-view";
import { installEnglish, setActiveLocale } from "@/lib/i18n";
import { en } from "@/lib/i18n-en";

describe("contact page vulnerability reporting", () => {
  it("shows the vulnerability reporting section with no-reward notice", () => {
    const html = renderToString(<ContactView />);
    expect(html).toContain("脆弱性の報告");
    expect(html).toContain("脆弱性報告");
    expect(html).toContain("報奨金はお支払いしていません");
    expect(html).not.toContain("訴追");
    expect(html).not.toContain("免責");
  });
});

describe("contact page OSS license link (#2317)", () => {
  it("日本語・英語どちらの表示でも OSSライセンス表記へのリンクを出す", () => {
    expect(renderToString(<ContactView />)).toMatch(/<a [^>]*href="\/legal\/oss"[^>]*>OSSライセンス表記<\/a>/);
    installEnglish(en);
    setActiveLocale("en");
    try {
      const html = renderToString(<ContactView />);
      expect(html).toMatch(/<a [^>]*href="\/legal\/oss"[^>]*>Open source licenses<\/a>/);
      expect(html).not.toContain('href="/legal/commerce"');
    } finally {
      setActiveLocale("ja");
    }
  });
});
