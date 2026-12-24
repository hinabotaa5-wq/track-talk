import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { NextRequest } from "next/server";
import type { CookieMethodsServer } from "@supabase/ssr";
import fs from "node:fs";
import path from "node:path";
import { config, proxy, serverLoginGate } from "./proxy";

const { getClaims, sessionOptions } = vi.hoisted(() => ({
  getClaims: vi.fn(),
  // setAll に渡す Cookie 属性。Supabase の既定どおり secure は含めない。
  sessionOptions: { current: {} as Record<string, unknown> },
}));

vi.mock("@supabase/ssr", () => ({
  createServerClient: (_url: string, _key: string, options: { cookies: CookieMethodsServer }) => ({
    auth: {
      getClaims: async () => {
        await options.cookies.setAll?.([
          { name: "session", value: "refreshed", options: sessionOptions.current },
        ], { "Cache-Control": "no-store" });
        return getClaims();
      },
    },
  }),
}));

describe("proxy session cookies", () => {
  beforeEach(() => {
    sessionOptions.current = { path: "/", secure: true, sameSite: "none" };
    vi.stubEnv("NEXT_PUBLIC_SUPABASE_URL", "https://auth.example");
    vi.stubEnv("NEXT_PUBLIC_SUPABASE_ANON_KEY", "test-key");
  });

  afterEach(() => vi.unstubAllEnvs());

  it.each([true, false])("sets SameSite=Lax after refresh when authenticated=%s", async (authenticated) => {
    getClaims.mockResolvedValue({ data: { claims: authenticated ? { sub: "user" } : null } });
    const request = new NextRequest("https://tracktalk.example/me");
    const response = await proxy(request);

    expect(request.cookies.get("session")?.value).toBe("refreshed");
    expect(response.cookies.get("session")).toMatchObject({
      value: "refreshed", path: "/", secure: true, sameSite: "lax",
    });
    expect(response.headers.get("set-cookie")).toContain("SameSite=lax");
    expect(response.headers.get("cache-control")).toBe("no-store");
    if (authenticated) {
      expect(response.headers.get("location")).toBeNull();
    } else {
      expect(response.headers.get("location")).toBe("https://tracktalk.example/login?next=%2Fme");
    }
  });

  describe.each([true, false])("Secure 属性（authenticated=%s）", (authenticated) => {
    beforeEach(() => {
      sessionOptions.current = { path: "/", maxAge: 34560000 };
      getClaims.mockResolvedValue({ data: { claims: authenticated ? { sub: "user" } : null } });
    });

    it("https のリクエストでは secure: true を付け、他の属性を保つ", async () => {
      const response = await proxy(new NextRequest("https://tracktalk.example/me"));
      expect(response.cookies.get("session")).toMatchObject({
        value: "refreshed", path: "/", maxAge: 34560000, sameSite: "lax", secure: true,
      });
      expect(response.headers.get("set-cookie")).toMatch(/;\s*Secure/i);
    });

    it("http のリクエストでは secure を付けない", async () => {
      const response = await proxy(new NextRequest("http://localhost:3000/me"));
      expect(response.cookies.get("session")).toMatchObject({
        value: "refreshed", path: "/", maxAge: 34560000, sameSite: "lax",
      });
      expect(response.cookies.get("session")?.secure).toBeFalsy();
      expect(response.headers.get("set-cookie")).not.toMatch(/;\s*Secure/i);
    });

    it("HttpOnly を付けない", async () => {
      for (const origin of ["https://tracktalk.example", "http://localhost:3000"]) {
        const response = await proxy(new NextRequest(`${origin}/me`));
        expect(response.cookies.get("session")?.httpOnly).toBeFalsy();
        expect(response.headers.get("set-cookie")).not.toMatch(/httponly/i);
      }
    });
  });

  describe("CSP（#1423 項目7）", () => {
    function scriptSrc(policy: string): string {
      const directive = policy
        .split(";")
        .map((part) => part.trim())
        .find((part) => part.startsWith("script-src "));
      if (!directive) throw new Error("script-src がありません");
      return directive;
    }

    it.each([
      "/me",
      "/admin",
      "/admin/coaching/payments",
      "/coach",
      "/coach/requests/123e4567-e89b-12d3-a456-426614174000",
      "/coaching/requests/123e4567-e89b-12d3-a456-426614174000",
      "/player",
      "/consent",
    ])("ログイン済みの応答（%s）には nonce 付き CSP を付け、script-src に 'unsafe-inline' を入れない", async (path) => {
      getClaims.mockResolvedValue({ data: { claims: { sub: "user" } } });
      const response = await proxy(new NextRequest(`https://tracktalk.example${path}`));
      const csp = response.headers.get("content-security-policy");
      expect(csp).toBeTruthy();
      const script = scriptSrc(csp!);
      expect(script).toMatch(/'nonce-[^']+'/);
      expect(script).not.toContain("'unsafe-inline'");
      // レイアウトの固定インラインスクリプト6本ぶんの hash が入る。
      expect(script.match(/'sha256-[^']+'/g)).toHaveLength(6);
    });

    it.each(["/admin", "/admin/ops", "/coach", "/coach/requests/x", "/coach/profile"])(
      "管理画面・コーチ画面（%s）の CSP は計測（Umami）の読み込み先・送信先を許可しない（#2189）",
      async (path) => {
        getClaims.mockResolvedValue({ data: { claims: { sub: "user" } } });
        const csp = (await proxy(new NextRequest(`https://tracktalk.example${path}`))).headers.get("content-security-policy")!;
        expect(csp).not.toContain("umami");
        expect(scriptSrc(csp)).toContain("https://challenges.cloudflare.com");
      },
    );

    it.each(["/me", "/coaching/requests/x", "/player", "/consent"])(
      "一般のログイン必須画面（%s）の CSP は従来どおり Umami を許可する（#2189）",
      async (path) => {
        getClaims.mockResolvedValue({ data: { claims: { sub: "user" } } });
        const csp = (await proxy(new NextRequest(`https://tracktalk.example${path}`))).headers.get("content-security-policy")!;
        expect(scriptSrc(csp)).toContain("https://cloud.umami.is");
        expect(csp).toContain("https://gateway.umami.is");
      },
    );

    it("#1466 で足した範囲は未ログインでもログインへ送らず、nonce 付き CSP を返す（案内は画面側のまま）", async () => {
      getClaims.mockResolvedValue({ data: { claims: null } });
      for (const path of ["/admin", "/coach", "/coach/apply", "/coaching/personal/plans/example", "/coaching/requests/x", "/player", "/consent"]) {
        const response = await proxy(new NextRequest(`https://tracktalk.example${path}`));
        expect(response.headers.get("location")).toBeNull();
        expect(scriptSrc(response.headers.get("content-security-policy")!)).toMatch(/'nonce-[^']+'/);
      }
    });

    it("サーバー側のログイン誘導は #1447 までの範囲だけ", () => {
      for (const path of ["/me", "/me/", "/me/coaching", "/me/profile", "/me/install/child", "/me/installx", "/me/install-foo", "/upload", "/posts/new", "/posts/recruit/x", "/posts/abc/edit"]) {
        expect(serverLoginGate(path), path).toBe(true);
      }
      for (const path of ["/admin", "/coach", "/coach/apply", "/coaching/personal/x", "/player", "/consent", "/posts/abc", "/memo", "/me/install", "/me/install/"]) {
        expect(serverLoginGate(path), path).toBe(false);
      }
    });

    it("未ログインでも /me/install はログインへ送らず、nonce 付き CSP を返す（クエリ付きも）", async () => {
      getClaims.mockResolvedValue({ data: { claims: null } });
      for (const path of ["/me/install", "/me/install?from=dm"]) {
        const response = await proxy(new NextRequest(`https://tracktalk.example${path}`));
        expect(response.headers.get("location"), path).toBeNull();
        const script = scriptSrc(response.headers.get("content-security-policy")!);
        expect(script).toMatch(/'nonce-[^']+'/);
        expect(script).not.toContain("'unsafe-inline'");
      }
    });

    it("未ログインの /me/profile は従来どおりログインへ送る", async () => {
      getClaims.mockResolvedValue({ data: { claims: null } });
      const response = await proxy(new NextRequest("https://tracktalk.example/me/profile"));
      expect(response.headers.get("location")).toBe("https://tracktalk.example/login?next=%2Fme%2Fprofile");
    });

    it("ログイン済みの /me/install はリダイレクトされず、nonce 付き CSP を返す", async () => {
      getClaims.mockResolvedValue({ data: { claims: { sub: "user" } } });
      const response = await proxy(new NextRequest("https://tracktalk.example/me/install"));
      expect(response.headers.get("location")).toBeNull();
      expect(scriptSrc(response.headers.get("content-security-policy")!)).toMatch(/'nonce-[^']+'/);
    });

    it("Supabase の設定が無くても未ログインの /me/install はログインへ送らない", async () => {
      vi.stubEnv("NEXT_PUBLIC_SUPABASE_URL", "");
      vi.stubEnv("NEXT_PUBLIC_SUPABASE_ANON_KEY", "");
      const response = await proxy(new NextRequest("https://tracktalk.example/me/install"));
      expect(response.headers.get("location")).toBeNull();
    });

    // #2405：公開ページのうち資格情報・トークン・決済・個人データを扱う画面と、権限のある画面への入口。
    const sensitivePaths = [
      "/login",
      "/register",
      "/register/sent",
      "/reset-password",
      "/reset-password/update",
      "/guardian/abcDEF123-token_value",
      "/guardian/abcDEF123-token_value/reviews/123e4567-e89b-12d3-a456-426614174000",
      "/guardian/paid",
      "/memo",
      "/coaching/new",
      "/coaching/checkout/123e4567-e89b-12d3-a456-426614174000",
      "/en/coach/requests/123e4567-e89b-12d3-a456-426614174000",
    ];

    it.each(sensitivePaths)(
      "#2405 の範囲（%s）は未ログインでもログインへ送らず、nonce と hash 6本の CSP を返し 'unsafe-inline' を入れない",
      async (path) => {
        getClaims.mockResolvedValue({ data: { claims: null } });
        const response = await proxy(new NextRequest(`https://tracktalk.example${path}`));
        expect(response.headers.get("location")).toBeNull();
        const script = scriptSrc(response.headers.get("content-security-policy")!);
        expect(script).toMatch(/'nonce-[^']+'/);
        expect(script).not.toContain("'unsafe-inline'");
        expect(script.match(/'sha256-[^']+'/g)).toHaveLength(6);
      },
    );

    it.each(["/login", "/guardian/paid", "/coaching/new", "/en/coach/requests/x"])(
      "#2405 の範囲（%s）はログイン済みでも同じ CSP を返し、転送しない",
      async (path) => {
        getClaims.mockResolvedValue({ data: { claims: { sub: "user" } } });
        const response = await proxy(new NextRequest(`https://tracktalk.example${path}`));
        expect(response.headers.get("location")).toBeNull();
        const script = scriptSrc(response.headers.get("content-security-policy")!);
        expect(script).toMatch(/'nonce-[^']+'/);
        expect(script).not.toContain("'unsafe-inline'");
        expect(script.match(/'sha256-[^']+'/g)).toHaveLength(6);
      },
    );

    it("/en/coach/requests は権限あり判定と揃い、Umami を許可しない（#2189・#2405）", async () => {
      getClaims.mockResolvedValue({ data: { claims: null } });
      const csp = (await proxy(new NextRequest("https://tracktalk.example/en/coach/requests/x"))).headers.get("content-security-policy")!;
      expect(csp).not.toContain("umami");
    });

    it.each(["/login", "/register", "/reset-password/update", "/guardian/token", "/guardian/paid", "/memo", "/coaching/new", "/coaching/checkout/x"])(
      "#2405 の一般画面（%s）は計測の線引きを変えず、従来どおり Umami を許可する",
      async (path) => {
        getClaims.mockResolvedValue({ data: { claims: null } });
        const csp = (await proxy(new NextRequest(`https://tracktalk.example${path}`))).headers.get("content-security-policy")!;
        expect(scriptSrc(csp)).toContain("https://cloud.umami.is");
      },
    );

    it("#2405 の範囲はサーバー側のログイン誘導の対象にしない（/login は無限転送になる）", () => {
      for (const path of sensitivePaths) {
        expect(serverLoginGate(path), path).toBe(false);
      }
    });

    it("nonce はリクエストごとに変わる", async () => {
      getClaims.mockResolvedValue({ data: { claims: { sub: "user" } } });
      const nonces = new Set<string>();
      for (let i = 0; i < 3; i++) {
        const response = await proxy(new NextRequest("https://tracktalk.example/me"));
        const matched = response.headers.get("content-security-policy")?.match(/'nonce-([^']+)'/);
        expect(matched).toBeTruthy();
        nonces.add(matched![1]);
      }
      expect(nonces.size).toBe(3);
    });
  });
});

describe("proxy japanese legal guidance", () => {
  function scriptSrc(policy: string): string {
    const directive = policy
      .split(";")
      .map((part) => part.trim())
      .find((part) => part.startsWith("script-src "));
    if (!directive) throw new Error("script-src がありません");
    return directive;
  }

  it("英語の希望言語で日本語文書に来たら案内ページへ rewrite する", async () => {
    const response = await proxy(
      new NextRequest("https://tracktalk.example/terms", { headers: { "accept-language": "en-US" } }),
    );
    expect(response.headers.get("x-middleware-rewrite")).toBe(
      "https://tracktalk.example/legal/japanese-documents?from=%2Fterms",
    );
  });

  it("rewrite でも描画側へ nonce を渡し、応答 CSP と一致させる（#2129）", async () => {
    const response = await proxy(
      new NextRequest("https://tracktalk.example/terms", { headers: { "accept-language": "en-US" } }),
    );
    expect(response.headers.get("x-middleware-rewrite")).toBe(
      "https://tracktalk.example/legal/japanese-documents?from=%2Fterms",
    );
    const csp = response.headers.get("content-security-policy");
    expect(csp).toBeTruthy();
    const script = scriptSrc(csp!);
    const matched = script.match(/'nonce-([^']+)'/);
    expect(matched).toBeTruthy();
    expect(script).not.toContain("'unsafe-inline'");
    // 描画側へ渡るリクエストヘッダーに同じ nonce と CSP が入ること。
    // ここが欠けると Next のインラインスクリプトが CSP でブロックされ、
    // ローディング表示のまま本文に差し替わらない。
    expect(response.headers.get("x-middleware-request-x-nonce")).toBe(matched![1]);
    const requestCsp = response.headers.get("x-middleware-request-content-security-policy");
    expect(requestCsp).toBeTruthy();
    expect(scriptSrc(requestCsp!)).toContain(`'nonce-${matched![1]}'`);
  });

  it("?document=ja と日本語の希望言語はそのまま通す", async () => {
    getClaims.mockResolvedValue({ data: { claims: null } });
    for (const request of [
      new NextRequest("https://tracktalk.example/terms?document=ja", {
        headers: { "accept-language": "en-US" },
      }),
      new NextRequest("https://tracktalk.example/privacy", {
        headers: { "accept-language": "ja-JP" },
      }),
    ]) {
      const response = await proxy(request);
      expect(response.headers.get("x-middleware-rewrite")).toBeNull();
      expect(response.headers.get("location")).toBeNull();
    }
  });
});

// 本体 #2422：未公開の /legal/platform は描画に入る前に 404 の経路へ回す（ページ側の notFound() だけでは 200 になる）。
describe("proxy /legal/platform（#2422）", () => {
  it("公開前は、どのページにも当たらない経路へ rewrite し、404 画面が動くよう nonce なしの CSP を付ける", async () => {
    for (const path of ["/legal/platform", "/legal/platform/"]) {
      const response = await proxy(new NextRequest(`https://tracktalk.example${path}`, { headers: { "accept-language": "ja-JP" } }));
      expect(response.headers.get("x-middleware-rewrite")).toBe("https://tracktalk.example/legal/platform-unavailable");
      expect(response.headers.get("content-security-policy")).not.toMatch(/'nonce-/);
      expect(response.headers.get("content-security-policy")).toMatch(/script-src [^;]*'unsafe-inline'/);
    }
  });

  it("英語の希望言語でも案内ページではなく 404 の経路へ回す", async () => {
    const response = await proxy(new NextRequest("https://tracktalk.example/legal/platform", { headers: { "accept-language": "en-US" } }));
    expect(response.headers.get("x-middleware-rewrite")).toBe("https://tracktalk.example/legal/platform-unavailable");
  });

  it("他の日本語文書（/legal/commerce）は巻き込まない", async () => {
    getClaims.mockResolvedValue({ data: { claims: null } });
    const response = await proxy(new NextRequest("https://tracktalk.example/legal/commerce", { headers: { "accept-language": "ja-JP" } }));
    expect(response.headers.get("x-middleware-rewrite")).toBeNull();
  });
});

// 存在しない URL の 404 画面は Next がスクリプトに nonce を付けないので、nonce 付き CSP を返すと画面のスクリプトがすべて止まっていた。
describe("proxy 存在しない URL の CSP", () => {
  beforeEach(() => {
    vi.stubEnv("NEXT_PUBLIC_SUPABASE_URL", "https://auth.example");
    vi.stubEnv("NEXT_PUBLIC_SUPABASE_ANON_KEY", "test-key");
    getClaims.mockResolvedValue({ data: { claims: { sub: "admin" } } });
  });
  afterEach(() => vi.unstubAllEnvs());

  it("/admin/存在しない には nonce なしの CSP、/admin/ops・動的な経路には従来どおり nonce 付きの CSP を返す", async () => {
    const missing = await proxy(new NextRequest("https://tracktalk.example/admin/zzz"));
    expect(missing.headers.get("content-security-policy")).not.toMatch(/'nonce-/);
    expect(missing.headers.get("content-security-policy")).toMatch(/script-src [^;]*'unsafe-inline'/);
    // 権限のある画面の計測の扱い（#2189）は存在しない URL でも変えない。
    expect(missing.headers.get("content-security-policy")).not.toContain("cloud.umami.is");
    for (const path of ["/admin/ops", "/admin/coaching/abc", "/coach/requests/r-1"]) {
      const response = await proxy(new NextRequest(`https://tracktalk.example${path}`));
      expect(response.headers.get("content-security-policy")).toMatch(/'nonce-[^']+'/);
      expect(response.headers.get("content-security-policy")?.match(/script-src [^;]*/)?.[0]).not.toContain("'unsafe-inline'");
    }
  });
});

// nonce 付き CSP の範囲（config.matcher）のページが notFound() を呼ぶと、Next が描く「ページが見つかりません」画面の
// スクリプトには nonce が付かず、画面のスクリプトがすべて CSP で止まる（本体 #2438 の対象外だった残り）。
// いまはこの範囲で notFound() を呼ぶページは無いので、足されたときにここで気づけるようにする。
// 見つからない状態は、画面側の表示（「見つかりません」の文言）か、proxy で存在しない経路へ rewrite して出す。
describe("nonce 付き CSP の範囲のページは notFound() を呼ばない", () => {
  // proxy が描画の前に rewrite して公開ページと同じ CSP を返すので、ページの notFound() には届かない（本体 #2422）。
  const handledByProxy = new Set(["/legal/platform"]);

  // Next の matcher の書き方（:path* と :name）を正規表現にする。config.matcher で使っている形だけ扱う。
  function matcherRegExp(pattern: string): RegExp {
    const body = pattern
      .split("/")
      .slice(1)
      .map((part) => (part === ":path*" ? "(?:/.*)?" : part.startsWith(":") ? "/[^/]+" : `/${part.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}`))
      .join("");
    return new RegExp(`^${body}/?$`);
  }

  function pageFiles(dir: string, segments: string[] = []): { route: string; files: string[] }[] {
    const out: { route: string; files: string[] }[] = [];
    const here = fs.readdirSync(dir, { withFileTypes: true });
    const own = here.filter((e) => e.isFile() && /^(page|layout|template)\.(tsx|ts|jsx|js)$/.test(e.name)).map((e) => path.join(dir, e.name));
    if (own.some((f) => /\/page\.[jt]sx?$/.test(f))) out.push({ route: "/" + segments.join("/"), files: own });
    for (const entry of here) {
      if (!entry.isDirectory() || entry.name.startsWith("_") || entry.name.startsWith("@")) continue;
      const next = /^\(.*\)$/.test(entry.name) ? segments : [...segments, entry.name];
      for (const child of pageFiles(path.join(dir, entry.name), next)) out.push({ route: child.route, files: [...own.filter((f) => !/\/page\.[jt]sx?$/.test(f)), ...child.files] });
    }
    return out;
  }

  it("config.matcher に当たるページ（とその layout・template）に notFound( が無い", () => {
    const matchers = (config.matcher as string[]).map(matcherRegExp);
    const offenders: string[] = [];
    for (const { route, files } of pageFiles(path.resolve(__dirname, "app"))) {
      if (handledByProxy.has(route)) continue;
      // 動的な区切りは仮の値で埋めて matcher に当てる。
      const sample = route.replace(/\[\[?\.\.\.[^\]]+\]\]?/g, "x/y").replace(/\[[^\]]+\]/g, "x");
      if (!matchers.some((m) => m.test(sample))) continue;
      for (const file of files) {
        if (/\bnotFound\s*\(/.test(fs.readFileSync(file, "utf8"))) offenders.push(`${route}: ${path.relative(__dirname, file)}`);
      }
    }
    expect(offenders).toEqual([]);
  });

  it("matcher の変換は範囲の内外を正しく分ける", () => {
    expect(matcherRegExp("/admin/:path*").test("/admin")).toBe(true);
    expect(matcherRegExp("/admin/:path*").test("/admin/coaching/x")).toBe(true);
    expect(matcherRegExp("/admin/:path*").test("/administrator")).toBe(false);
    expect(matcherRegExp("/posts/:id/edit").test("/posts/x/edit")).toBe(true);
    expect(matcherRegExp("/posts/:id/edit").test("/posts/x/y/edit")).toBe(false);
    expect(matcherRegExp("/coach").test("/coach/about")).toBe(false);
  });
});
