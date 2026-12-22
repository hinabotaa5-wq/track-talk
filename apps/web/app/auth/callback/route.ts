import { callbackExchangeError, callbackParamsError } from "@/lib/auth-callback";
import { nextCookiePath, safeNextPath } from "@/lib/safe-next";
import { createServerClient } from "@supabase/ssr";
import { NextResponse, type NextRequest } from "next/server";

function finish(response: NextResponse) {
  response.cookies.set("tracktalk-next", "", { path: "/", maxAge: 0, sameSite: "lax" });
  return response;
}

function redirectWithinSite(destination: URL) {
  // Netlify 内部のホスト名を Location に出さず、ブラウザが開いているサイト内で移動する。
  // 正規化でパスが // 始まりになった場合も、外部ホストとして解釈されないよう拒む。
  const location = destination.pathname.startsWith("//")
    ? "/"
    : `${destination.pathname}${destination.search}${destination.hash}`;
  return new NextResponse(null, { status: 307, headers: { Location: location } });
}

export async function GET(request: NextRequest) {
  const origin = request.nextUrl.origin;
  const login = new URL("/login", origin);
  const url = process.env.SUPABASE_INTERNAL_URL ?? process.env.NEXT_PUBLIC_SUPABASE_URL;
  const key = process.env.NEXT_PUBLIC_SUPABASE_ANON_KEY;

  if (!url || !key) {
    login.searchParams.set("error", "config");
    return finish(redirectWithinSite(login));
  }

  // 戻り先は URL の next を優先する。メールアドレス変更の確認リンクは別ブラウザで開かれることがあり、
  // クッキー（tracktalk-next）が無い・消費済みでも /me/email に戻れるようにするため。
  // どちらも同じサイト内のパスだけ許可し、リダイレクト先の origin は固定する。
  const nextParam = request.nextUrl.searchParams.get("next");
  const dest = new URL(nextParam !== null ? safeNextPath(nextParam) : nextCookiePath(request.cookies.get("tracktalk-next")?.value), origin);
  // 正規化で別ホストとして解釈されたらトップへ戻す（例: /a/..//evil.example）。
  if (dest.origin !== origin || dest.pathname.startsWith("//")) {
    dest.pathname = "/";
    dest.search = "";
    dest.hash = "";
  }
  const isEmailChange = dest.pathname === "/me/email";
  const failure = () => {
    if (isEmailChange) {
      // 変更が確定したとは言えない失敗。次の一手（再申込み）が分かる表示へ送る。
      login.searchParams.set("error", "email-change-failed");
      login.searchParams.set("next", "/me/email");
    }
    return finish(redirectWithinSite(login));
  };

  const failed = callbackParamsError(request.nextUrl.searchParams);
  const code = request.nextUrl.searchParams.get("code");
  if (failed || !code) {
    login.searchParams.set("error", failed ?? "google");
    return failure();
  }
  let success = redirectWithinSite(dest);
  // https のときだけ Secure を付ける。http（ローカル開発など）で付けるとセッションを保存できない。
  const secure = request.nextUrl.protocol === "https:";
  const supabase = createServerClient(url, key, {
    ...(process.env.SUPABASE_COOKIE_NAME
      ? { cookieOptions: { name: process.env.SUPABASE_COOKIE_NAME } }
      : {}),
    cookies: {
      getAll() {
        return request.cookies.getAll();
      },
      setAll(cookiesToSet, headers) {
        cookiesToSet.forEach(({ name, value, options }) => {
          success.cookies.set(name, value, { ...options, sameSite: "lax", ...(secure ? { secure: true } : {}) });
        });
        Object.entries(headers).forEach(([name, value]) => {
          success.headers.set(name, value);
        });
      },
    },
  });

  const { data, error } = await supabase.auth.exchangeCodeForSession(code);
  if (error) {
    login.searchParams.set("error", callbackExchangeError);
    return failure();
  }
  if (isEmailChange) {
    // 確定したかどうかを戻り先の画面で知らせる。セッション Cookie は setAll で success に付いているため、
    // Location だけを差し替えて Cookie を保つ。
    dest.searchParams.set("email-change", data?.user?.new_email ? "pending" : "confirmed");
    const location = `${dest.pathname}${dest.search}${dest.hash}`;
    const rebuilt = new NextResponse(null, { status: 307, headers: { Location: location } });
    for (const cookie of success.cookies.getAll()) rebuilt.cookies.set(cookie);
    success = rebuilt;
  }
  // メールアドレスの変更が確定したら、この端末以外のログインを終了する（本体 #2068）。
  // 変更待ち（new_email が残っている）の間は終了しない。失敗しても変更は完了しているので移動は続ける。
  if (isEmailChange && data?.user && !data.user.new_email) {
    try {
      const { error: revokeError } = await supabase.auth.signOut({ scope: "others" });
      if (revokeError) console.warn("failed to revoke other sessions after email change");
    } catch {
      console.warn("failed to revoke other sessions after email change");
    }
  }
  return finish(success);
}
