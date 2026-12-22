import { callbackExchangeError, callbackFlow, callbackParamsError, type CallbackError } from "@/lib/auth-callback";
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

  // 戻り先は URL の next を優先する。確認リンクは別ブラウザで開かれることがあり、
  // クッキー（tracktalk-next）が無い・期限切れ・消費済みでも戻り先を失わないようにするため。
  // クッキーは、next を載せていなかった古いリンクのための予備として残す。
  // どちらも同じサイト内のパスだけ許可し、リダイレクト先の origin は固定する。
  const nextParam = request.nextUrl.searchParams.get("next");
  const dest = new URL(nextParam !== null ? safeNextPath(nextParam) : nextCookiePath(request.cookies.get("tracktalk-next")?.value), origin);
  // 正規化で別ホストとして解釈されたらトップへ戻す（例: /a/..//evil.example）。
  if (dest.origin !== origin || dest.pathname.startsWith("//")) {
    dest.pathname = "/";
    dest.search = "";
    dest.hash = "";
  }
  const flow = callbackFlow(request.nextUrl.searchParams, dest.pathname);
  const isEmailChange = flow === "email-change";
  // 失敗しても戻り先は消さない。ログインし直したあと、行くはずだった画面へ戻れるようにする。
  const failure = (error: CallbackError) => {
    login.searchParams.set("error", error);
    const next = `${dest.pathname}${dest.search}${dest.hash}`;
    if (next !== "/") login.searchParams.set("next", next);
    return finish(redirectWithinSite(login));
  };

  if (!url || !key) {
    return failure("config");
  }

  const failed = callbackParamsError(request.nextUrl.searchParams, flow);
  const code = request.nextUrl.searchParams.get("code");
  if (failed || !code) {
    return failure(failed ?? callbackExchangeError(flow));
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

  let data: Awaited<ReturnType<typeof supabase.auth.exchangeCodeForSession>>["data"];
  try {
    const exchanged = await supabase.auth.exchangeCodeForSession(code);
    if (exchanged.error) {
      return failure(callbackExchangeError(flow));
    }
    data = exchanged.data;
  } catch {
    // 通信の例外でエラー画面に落とさず、導線に合った文面と戻り先を付けてログインへ戻す。
    return failure(callbackExchangeError(flow));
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
    let revoked = false;
    try {
      const { error: revokeError } = await supabase.auth.signOut({ scope: "others" });
      revoked = !revokeError;
      if (revokeError) console.warn("failed to revoke other sessions after email change");
    } catch {
      console.warn("failed to revoke other sessions after email change");
    }
    if (!revoked) {
      // 失敗を成功と同じ表示にしない（M-3）。戻り先で警告と再試行を出す。
      dest.searchParams.set("others_revoke", "failed");
      const failed = redirectWithinSite(dest);
      success.cookies.getAll().forEach((cookie) => failed.cookies.set(cookie));
      success.headers.forEach((value, name) => {
        if (name.toLowerCase() !== "location" && name.toLowerCase() !== "set-cookie") failed.headers.set(name, value);
      });
      return finish(failed);
    }
  }
  return finish(success);
}
