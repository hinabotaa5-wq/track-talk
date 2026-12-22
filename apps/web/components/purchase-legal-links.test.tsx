import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import { PurchaseLegalLinks } from "./purchase-legal-links";

// 12/22 iPhone 幅点検：並べた規約リンクは1つずつ高さ 24px 以上（min-h-6）にする。
describe("PurchaseLegalLinks", () => {
  it("日本居住では3つのリンクを出し、どれも高さ 24px 以上で押せる", () => {
    const html = renderToStaticMarkup(<PurchaseLegalLinks residenceCountry="JP" />);
    const links = html.match(/<a [^>]*>/g) ?? [];
    expect(links).toHaveLength(3);
    for (const a of links) expect(a).toContain("min-h-6");
  });
});
