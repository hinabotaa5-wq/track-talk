import { describe, expect, it } from "vitest";
import nextConfig, { contentSecurityPolicy } from "./next.config";

function connectSrc(policy: string): string {
  const directive = policy
    .split(";")
    .map((part) => part.trim())
    .find((part) => part.startsWith("connect-src "));
  if (!directive) throw new Error("connect-src がありません");
  return directive;
}

describe("contentSecurityPolicy", () => {
  it("connect-src に HIBP の range API 送信先を許可する（本体 #436）", () => {
    expect(connectSrc(contentSecurityPolicy())).toContain("https://api.pwnedpasswords.com");
  });

  it("既存の送信先を保つ", () => {
    const connect = connectSrc(contentSecurityPolicy());
    expect(connect).toContain("'self'");
    expect(connect).toContain("https://*.supabase.co");
    expect(connect).toContain("https://challenges.cloudflare.com");
  });
});

describe("redirects", () => {
  it("/coaches と /（フィードを当面閉じる #1008）は /coaching へ（ちょうどだけ・暫定）、/posts も /coaching へ直接", async () => {
    const redirects = await nextConfig.redirects!();
    expect(redirects).toEqual([
      { source: "/about", destination: "/guidelines", permanent: false },
      { source: "/posts", destination: "/coaching", permanent: false },
      { source: "/coach/availability", destination: "/coach", permanent: false },
      { source: "/coaches", destination: "/coaching", permanent: false },
      { source: "/", destination: "/coaching", permanent: false },
    ]);
  });

  it("詳細 /coaches/[id] と無料相談を巻き込むワイルドカードを使わない", async () => {
    const redirects = await nextConfig.redirects!();
    for (const { source } of redirects) expect(source).not.toMatch(/:|\*/);
  });
});

describe("headers", () => {
  it("/coaching の HTML を端で短くキャッシュし、Cookie やクエリで分けない（本体 #1165）", async () => {
    const entries = await nextConfig.headers!();
    const coaching = entries.filter((entry) => entry.source === "/coaching");
    expect(coaching).toHaveLength(1);
    expect(coaching[0].headers).toContainEqual({
      key: "Netlify-CDN-Cache-Control",
      value: "public, durable, max-age=60, stale-while-revalidate=300",
    });
    // ブラウザ向けの Cache-Control は変えない（CDN 側の指定だけ）。
    expect(coaching[0].headers.some((header) => header.key.toLowerCase() === "cache-control")).toBe(false);
    // Netlify-Vary を付けるなら cookie もクエリの項目も入れない（現状は付けず、ランタイムの既定に任せる）。
    for (const header of coaching[0].headers.filter((h) => h.key.toLowerCase() === "netlify-vary")) {
      expect(header.value).not.toMatch(/cookie/i);
      expect(header.value).not.toMatch(/query/i);
    }
  });

  it("既存のキャッシュ指定と全ページ共通の CSP は残す", async () => {
    const entries = await nextConfig.headers!();
    const all = entries.find((entry) => entry.source === "/:path*");
    expect(all?.headers.some((header) => header.key === "Content-Security-Policy")).toBe(true);
    for (const source of ["/competitions", "/competitions/major-hosts", "/prefectures/:code"]) {
      const entry = entries.find((e) => e.source === source);
      expect(entry?.headers.find((h) => h.key === "Netlify-CDN-Cache-Control")?.value).toBe("public, durable, max-age=300, stale-while-revalidate=3600");
    }
  });

  it("x-powered-by ヘッダーを出さない", () => {
    expect(nextConfig.poweredByHeader).toBe(false);
  });
});
