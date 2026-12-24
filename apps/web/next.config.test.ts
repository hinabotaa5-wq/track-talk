import { existsSync, readdirSync, readFileSync } from "node:fs";
import { dirname, join, relative, sep } from "node:path";
import { describe, expect, it } from "vitest";
import { publicCspSource } from "./lib/csp";
import nextConfig, { contentSecurityPolicy } from "./next.config";
import { config as proxyConfig } from "./proxy";
import manifest from "./app/manifest";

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

// コーチ詳細 /coaches/〈ID〉 は #1412 で廃止。古い URL は UUID 形だけ /coaching へ送る（12/22 iPhone 幅点検）。
const coachDetailSource = "/coaches/:id([0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12})";

describe("redirects", () => {
  it("/coaches と /（フィードを当面閉じる #1008）は /coaching へ（ちょうどだけ・暫定）、/posts も /coaching へ直接", async () => {
    const redirects = await nextConfig.redirects!();
    expect(redirects).toEqual([
      { source: "/about", destination: "/guidelines", permanent: false },
      { source: "/posts", destination: "/coaching", permanent: false },
      { source: "/coach/availability", destination: "/coach", permanent: false },
      { source: "/coaches", destination: "/coaching", permanent: false },
      { source: coachDetailSource, destination: "/coaching", permanent: false },
      { source: "/", destination: "/coaching", permanent: false },
    ]);
  });

  it("個別 URL を巻き込むワイルドカードを使わない（廃止したコーチ詳細の UUID 形だけは例外）", async () => {
    const redirects = await nextConfig.redirects!();
    for (const { source } of redirects) {
      if (source === coachDetailSource) continue;
      expect(source).not.toMatch(/:|\*/);
    }
    expect(coachDetailSource).not.toMatch(/\*/);
  });
});

describe("headers", () => {
  it("robots と sitemap だけに CDN の5分キャッシュと再検証の猶予60秒を設定する", async () => {
    const entries = await nextConfig.headers!();
    const value = "public, max-age=300, stale-while-revalidate=60";
    const matches = entries.filter((entry) => entry.headers.some((header) => header.value === value));
    expect(matches.map((entry) => entry.source).sort()).toEqual(["/robots.txt", "/sitemap.xml"]);
    for (const entry of matches) {
      expect(entry.headers).toContainEqual({ key: "Netlify-CDN-Cache-Control", value });
      expect(entry.headers.some((header) => header.key.toLowerCase() === "cache-control")).toBe(false);
    }
  });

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

  it("PWA のアイコンと manifest は指定期間ブラウザにキャッシュさせる（#1519）", async () => {
    const entries = await nextConfig.headers!();
    for (const [source, value] of [
      ["/icons/:path*", "public, max-age=604800, stale-while-revalidate=86400"],
      ["/manifest.webmanifest", "public, max-age=86400, stale-while-revalidate=604800"],
    ]) {
      const matched = entries.filter((entry) => entry.source === source);
      expect(matched).toHaveLength(1);
      expect(matched[0].headers).toContainEqual({
        key: "Cache-Control",
        value,
      });
    }
  });

  it("既存のキャッシュ指定と公開ページ向けの CSP は残す", async () => {
    const entries = await nextConfig.headers!();
    const all = entries.find((entry) => entry.source === "/:path*");
    // CSP はログイン必須エリアには掛けないので、全ページ共通の枠には入れない（下の範囲テストで担保）。
    expect(all?.headers.some((header) => header.key === "Content-Security-Policy")).toBe(false);
    const cspEntry = entries.find((entry) => entry.source === publicCspSource);
    expect(cspEntry?.headers).toContainEqual({ key: "Content-Security-Policy", value: contentSecurityPolicy() });
    for (const source of ["/competitions", "/competitions/major-hosts", "/prefectures/:code"]) {
      const entry = entries.find((e) => e.source === source);
      expect(entry?.headers.find((h) => h.key === "Netlify-CDN-Cache-Control")?.value).toBe("public, durable, max-age=300, stale-while-revalidate=3600");
    }
  });

  it("x-powered-by ヘッダーを出さない", () => {
    expect(nextConfig.poweredByHeader).toBe(false);
  });
});

describe("CSP の範囲（#1423 項目7）", () => {
  const cspPattern = new RegExp(`^${publicCspSource}$`);

  it("公開ページには一律 CSP が掛かる", () => {
    for (const path of [
      "/",
      "/coaching",
      "/competitions",
      "/guide",
      "/posts/123e4567-e89b-12d3-a456-426614174000",
      "/media",
      "/uploads",
      // #1466：/coach・/coaching の公開ページと、未ログインでも開ける画面は一律 CSP のまま。
      "/coach/about",
      "/coach/payout-guide",
      "/coaches",
      "/coaching-x",
      "/coachx",
      "/reviews/123e4567-e89b-12d3-a456-426614174000",
      "/injury",
      "/practice",
      "/referral",
      // #2405：nonce の範囲に入れた画面の前方一致の紛れと、対象外の公開ページは一律 CSP のまま。
      "/loginx",
      "/registerx",
      "/reset-passwordx",
      "/guardianx",
      "/memo-x",
      "/coaching/newx",
      "/coaching/checkoutx",
      "/en/coach/requestsx",
      "/en/coaching",
      "/contact",
      "/auth/callback",
    ]) {
      expect(cspPattern.test(path), path).toBe(true);
    }
  });

  it("proxy の matcher の範囲には一律 CSP が掛からない（proxy が nonce 付きで返す）", () => {
    const samples = proxyConfig.matcher.flatMap((pattern) => {
      const base = pattern
        .replace("/:path*", "")
        .replace(":id", "123e4567-e89b-12d3-a456-426614174000");
      return pattern.includes(":path*") ? [base, `${base}/child`] : [base];
    });
    expect(samples.length).toBeGreaterThan(0);
    // #2405 で足した範囲も matcher からのサンプルに入る。
    expect(samples).toEqual(expect.arrayContaining(["/login", "/guardian/child", "/coaching/new", "/coaching/checkout/child", "/en/coach/requests"]));
    for (const path of samples) expect(cspPattern.test(path), path).toBe(false);
  });
});

// proxy の範囲のページは nonce を描画時に使うので、静的描画のままだと Next のインラインスクリプトに
// nonce が付かず CSP で止まる。範囲内の全ページが force-dynamic（ページか上位レイアウト）であることを確かめる（#1466）。
describe("nonce 対象ページの動的描画（#1466）", () => {
  const appDir = join(__dirname, "app");
  const cspPattern = new RegExp(`^${publicCspSource}$`);
  const forceDynamic = /export const dynamic = "force-dynamic"/;

  function pages(dir: string): string[] {
    return readdirSync(dir, { withFileTypes: true }).flatMap((entry) => {
      const full = join(dir, entry.name);
      if (entry.isDirectory()) return pages(full);
      return entry.name === "page.tsx" ? [full] : [];
    });
  }

  function routeOf(page: string): string {
    const segments = relative(appDir, dirname(page))
      .split(sep)
      .filter((segment) => segment && !/^\(.*\)$/.test(segment))
      .map((segment) => (/^\[.*\]$/.test(segment) ? "123e4567-e89b-12d3-a456-426614174000" : segment));
    return `/${segments.join("/")}`;
  }

  function isDynamic(page: string): boolean {
    if (forceDynamic.test(readFileSync(page, "utf8"))) return true;
    for (let dir = dirname(page); dir.startsWith(appDir); dir = dirname(dir)) {
      const layout = join(dir, "layout.tsx");
      if (existsSync(layout) && forceDynamic.test(readFileSync(layout, "utf8"))) return true;
      if (dir === appDir) break;
    }
    return false;
  }

  const covered = pages(appDir).filter((page) => !cspPattern.test(routeOf(page)));

  it("/admin・/coach を含む範囲のページがある", () => {
    const routes = covered.map(routeOf);
    expect(routes).toContain("/admin");
    expect(routes).toContain("/coach");
    expect(routes).toContain("/coach/requests/123e4567-e89b-12d3-a456-426614174000");
    expect(routes).toContain("/me");
    expect(routes).not.toContain("/coach/about");
    expect(routes).not.toContain("/coach/payout-guide");
  });

  it("#2405 で足した画面が範囲に入る（publicCspSource の書き間違いで静かに外れないように）", () => {
    const routes = covered.map(routeOf);
    const id = "123e4567-e89b-12d3-a456-426614174000";
    for (const route of [
      "/login",
      "/register",
      "/register/sent",
      "/reset-password",
      "/reset-password/update",
      "/guardian/paid",
      `/guardian/${id}`,
      `/guardian/${id}/reviews/${id}`,
      `/guardian/${id}/personal/${id}`,
      "/memo",
      "/coaching/new",
      `/coaching/checkout/${id}`,
      `/en/coach/requests/${id}`,
    ]) {
      expect(routes, route).toContain(route);
    }
    // 対象外の公開ページは範囲に入らない。
    for (const route of ["/coaching", "/en/coaching", "/contact", "/referral", "/"]) {
      expect(routes, route).not.toContain(route);
    }
  });

  it("範囲内のページはすべて force-dynamic", () => {
    const missing = covered.filter((page) => !isDynamic(page)).map(routeOf);
    expect(missing).toEqual([]);
  });
});

describe("PWA アイコンの先読み（#1519）", () => {
  it("ルートレイアウトが manifest のアイコンをすべて prefetch する（#1813）", () => {
    const layout = readFileSync(join(__dirname, "app/layout.tsx"), "utf8");
    const srcs = [...new Set((manifest().icons ?? []).map((icon) => icon.src))];
    expect(srcs).toEqual(["/icons/tracktalk-192.png", "/icons/tracktalk-512.png"]);
    for (const src of srcs) {
      expect(layout).toContain(`<link rel="prefetch" as="image" href="${src}" />`);
    }
  });
});
