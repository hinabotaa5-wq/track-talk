import { createServerClient } from "@supabase/ssr";
import { NextResponse, type NextRequest } from "next/server";
import { isPrivilegedPath } from "./lib/analytics";
import { isKnownAppRoute } from "./lib/app-routes";
import { contentSecurityPolicy } from "./lib/csp";
import { platformMeasuresEnabled } from "./lib/features";
import { shouldShowJapaneseLegalGuidance } from "./lib/server-legal-locale";

// ログインが必要なページは、画面を返す前にサーバー側で弾く。
// 表示してから client 側で /login に飛ばす方式では、中身の枠が一瞬見えてしまう。
// この範囲のページの CSP はここで返す（リクエストごとの nonce 付きで、script-src の
// 'unsafe-inline' を外す。#1423 項目7）。公開ページの CSP は next.config 側が返す。
// 未公開の間の /legal/platform の行き先（本体 #2422）。どのページにも当たらない経路なので、Next が 404 の状態で「ページが見つかりません」を返す。
export const unavailablePlatformMeasuresPath = "/legal/platform-unavailable";

export async function proxy(request: NextRequest) {
  // 取引デジタルプラットフォーム消費者保護法の措置ページは、公開するまで 404 にする（本体 #2422）。
  // ページ側の notFound() だけでは、ルートの loading.tsx で応答を先に流し始めるため状態が 200 のままになり、
  // タブ名にも本来の題名が出ていた。描画に入る前に、どのページにも当たらない経路へ rewrite する。
  if (!platformMeasuresEnabled && request.nextUrl.pathname.replace(/\/+$/, "") === "/legal/platform") {
    // 行き先は 404 画面。Next は 404 画面のスクリプトに nonce を付けないので、公開ページと同じ CSP を返す（存在しない経路と同じ扱い）。
    const csp = contentSecurityPolicy();
    const headers = new Headers(request.headers);
    headers.set("Content-Security-Policy", csp);
    const rewrite = NextResponse.rewrite(new URL(unavailablePlatformMeasuresPath, request.nextUrl.origin), { request: { headers } });
    rewrite.headers.set("Content-Security-Policy", csp);
    return rewrite;
  }
  // 日本語文書ページへ英語の希望言語で来たら、日本語本文を含まない案内
  // ページへ rewrite する（SSR 初期 HTML・no-JS でも日本語規約を出さない）。
  // ?document=ja は日本居住者が日本語文書を読む明示の選択なので通す。
  if (
    shouldShowJapaneseLegalGuidance(
      request.nextUrl.pathname,
      request.nextUrl.searchParams.get("document"),
      request.headers.get("accept-language"),
    )
  ) {
    const guidance = new URL("/legal/japanese-documents", request.nextUrl.origin);
    guidance.searchParams.set("from", request.nextUrl.pathname);
    // 通常経路と同じく、nonce はリクエストヘッダー側にも入れる。応答にだけ
    // CSP を付けると Next が描くスクリプトに nonce が付かず、CSP で
    // ブロックされてローディング表示のまま本文に差し替わらない（#2129）。
    const nonce = Buffer.from(crypto.randomUUID()).toString("base64");
    const csp = contentSecurityPolicy(nonce);
    const headers = new Headers(request.headers);
    headers.set("x-nonce", nonce);
    headers.set("Content-Security-Policy", csp);
    const rewrite = NextResponse.rewrite(guidance, { request: { headers } });
    rewrite.headers.set("Content-Security-Policy", csp);
    return rewrite;
  }
  const url = process.env.SUPABASE_INTERNAL_URL ?? process.env.NEXT_PUBLIC_SUPABASE_URL;
  const key = process.env.NEXT_PUBLIC_SUPABASE_ANON_KEY;

  // https のときだけ Secure を付ける。http（ローカル開発など）で付けるとセッションを保存できない。
  const secure = request.nextUrl.protocol === "https:";
  // どのページにも当たらない URL（/admin/存在しない など）は Next が 404 画面を描くが、404 画面のスクリプトには
  // nonce が付かない（Next の挙動）。nonce 付き CSP を返すと 404 画面のスクリプトがすべて止まるので、
  // その URL だけ公開ページと同じ CSP（nonce なし）を返す。
  const nonce = isKnownAppRoute(request.nextUrl.pathname) ? Buffer.from(crypto.randomUUID()).toString("base64") : undefined;
  // 管理画面・コーチ画面は計測（Umami）の読み込み先・送信先も許可しない（#2189）。
  const csp = contentSecurityPolicy(nonce, { analytics: !isPrivilegedPath(request.nextUrl.pathname) });
  // Next はリクエスト側の CSP ヘッダーから nonce を読み、描くスクリプトに付ける。
  // Cookie の更新を取りこぼさないよう、レスポンスを作るたびに現在のヘッダーから組み直す。
  const next = () => {
    const headers = new Headers(request.headers);
    if (nonce) headers.set("x-nonce", nonce);
    headers.set("Content-Security-Policy", csp);
    return NextResponse.next({ request: { headers } });
  };
  let response = next();
  let claims: unknown = null;

  if (url && key) {
    const supabase = createServerClient(url, key, {
      ...(process.env.SUPABASE_COOKIE_NAME
        ? { cookieOptions: { name: process.env.SUPABASE_COOKIE_NAME } }
        : {}),
      cookies: {
        getAll() {
          return request.cookies.getAll();
        },
        setAll(cookiesToSet, headers) {
          // リクエスト側は名前と値だけを更新する。ブラウザ向けの属性はレスポンス側で設定する。
          cookiesToSet.forEach(({ name, value }) => request.cookies.set({ name, value }));
          response = next();
          cookiesToSet.forEach(({ name, value, options }) =>
            response.cookies.set(name, value, { ...options, sameSite: "lax", ...(secure ? { secure: true } : {}) }),
          );
          Object.entries(headers).forEach(([name, value]) => response.headers.set(name, value));
        },
      },
    });
    // Cookie の中身を信用せず、署名を検証する。期限切れならここで更新される。
    const { data } = await supabase.auth.getClaims();
    claims = data?.claims ?? null;
  }

  // #1466・#2405 で足した範囲は nonce 付き CSP を返すだけで、未ログインでも通す（ログインへの誘導や
  // コーチング準備中の案内は従来どおり画面側が行う）。サーバー側でログインへ送るのは #1447 までの範囲だけ。
  if (claims || !serverLoginGate(request.nextUrl.pathname)) {
    response.headers.set("Content-Security-Policy", csp);
    return response;
  }

  const login = new URL("/login", request.nextUrl.origin);
  if (!url || !key) login.searchParams.set("error", "config");
  else login.searchParams.set("next", `${request.nextUrl.pathname}${request.nextUrl.search}`);
  const redirect = NextResponse.redirect(login);
  response.cookies.getAll().forEach((cookie) => redirect.cookies.set({ ...cookie, sameSite: "lax" }));
  redirect.headers.set("Cache-Control", "no-store");
  return redirect;
}

// サーバー側でログインへ送る範囲（#1447 までの matcher と同じ）。
const serverLoginGatePattern =
  /^\/(?:upload|me|posts\/(?:new|video|url|youtube|instagram|practice|recruit))(?:\/|$)|^\/posts\/[^/]+\/edit\/?$/;

export function serverLoginGate(pathname: string): boolean {
  // /me/install は未登録の人へ DM で送るホーム画面追加の説明ページで、個人情報を使わないため
  // 完全一致だけ例外にする。配下パスや前方一致の紛れ（/me/install/child・/me/installx）は対象のまま。
  if (pathname === "/me/install" || pathname === "/me/install/") return false;
  return serverLoginGatePattern.test(pathname);
}

export const config = {
  matcher: [
    "/upload/:path*",
    "/me/:path*",
    "/posts/new/:path*",
    "/posts/video/:path*",
    "/posts/url/:path*",
    "/posts/youtube/:path*",
    "/posts/instagram/:path*",
    "/posts/practice/:path*",
    "/posts/recruit/:path*",
    "/posts/:id/edit",
    // 以下は #1466 で追加（/admin・/coach ほか、ログインしないと使えない残りの画面）。nonce 付き CSP のみで、
    // 未ログイン時の扱いは画面側のまま（serverLoginGate の対象外）。
    // /coach/about・/coach/payout-guide は未ログインでも読める説明ページなので含めない。
    "/admin/:path*",
    "/coach",
    "/coach/apply/:path*",
    "/coach/commerce/:path*",
    "/coach/consultations/:path*",
    "/coach/contracts/:path*",
    "/coach/feedback/:path*",
    "/coach/history/:path*",
    "/coach/offers/:path*",
    "/coach/payouts/:path*",
    "/coach/plans/:path*",
    "/coach/price/:path*",
    "/coach/profile/:path*",
    "/coach/requests/:path*",
    "/coach/reviewing/:path*",
    "/coach/support-consults/:path*",
    "/coach/withdraw/:path*",
    "/coaching/personal/:path*",
    "/coaching/requests/:path*",
    "/coaching/support-consults/:path*",
    "/player/:path*",
    "/consent/:path*",
    // 以下は #2405 で追加（公開ページのうち、資格情報・トークン・決済・個人データを扱う画面と、権限のある画面への入口）。
    // nonce 付き CSP のみで、未ログイン時の扱いは画面側のまま（serverLoginGate の対象外。/login を入れると無限転送になる）。
    "/login/:path*",
    "/register/:path*",
    "/reset-password/:path*",
    "/guardian/:path*",
    "/memo/:path*",
    "/coaching/new/:path*",
    "/coaching/checkout/:path*",
    "/en/coach/requests/:path*",
    // 日本語文書ページ（英語の希望言語では案内ページへ rewrite する）。
    "/terms",
    "/privacy",
    "/legal/commerce",
    "/legal/platform",
  ],
};
