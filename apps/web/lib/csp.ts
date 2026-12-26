import { createHash } from "node:crypto";
import { umamiBeforeSendScript } from "./analytics";
import { headCleanupScript } from "./head-cleanup";
import { localeStartupScript } from "./i18n";
import { lastTabStartupScript } from "./last-tab";
import { pendingLinkStartupScript } from "./pending-link-startup";
import { registerFlowStartupScript } from "./register-flow-startup";
import { themeStartupScript } from "./theme";

function origin(raw: string | undefined) {
  if (!raw) return [];
  try {
    return [new URL(raw).origin];
  } catch {
    return [];
  }
}

// ルートレイアウトが全ページに出すインラインスクリプト（lib にある固定文字列）。
// nonce を使う範囲では 'unsafe-inline' を外すので、この7本は hash で許可する。
// 文字列そのものから計算するので、スクリプトが変われば hash も自動で変わる。
const inlineScripts = [
  headCleanupScript,
  themeStartupScript,
  pendingLinkStartupScript,
  localeStartupScript,
  registerFlowStartupScript,
  umamiBeforeSendScript,
  lastTabStartupScript,
];

export function inlineScriptHashes(): string[] {
  return inlineScripts.map(
    (script) => `'sha256-${createHash("sha256").update(script).digest("base64")}'`,
  );
}

// ログイン必須エリア（proxy.ts の matcher の範囲）では proxy が nonce 付きの CSP を返すので、
// next.config の一律 CSP はその範囲に掛けない。matcher と範囲を揃えること（next.config.test.ts で担保）。
export const publicCspSource =
  "/((?!upload(?:/|$)|me(?:/|$)|posts/(?:new|video|url|youtube|instagram|practice|recruit)(?:/|$)|posts/[^/]+/edit(?:/|$)" +
  "|admin(?:/|$)|coach$|coach/(?:apply|commerce|consultations|contracts|feedback|history|offers|payouts|plans|price|profile|requests|reviewing|support-consults|withdraw)(?:/|$)" +
  "|coaching/(?:personal|requests|support-consults|new|checkout)(?:/|$)|player(?:/|$)|consent(?:/|$)|terms$|privacy$|legal/(?:commerce|platform)$" +
  // #2405：資格情報・トークン・決済・個人データを扱う画面と、権限のある画面への入口（/en/coach/requests）。
  "|login(?:/|$)|register(?:/|$)|reset-password(?:/|$)|guardian(?:/|$)|memo(?:/|$)|en/coach/requests(?:/|$)).*)";

// nonce を渡すとログイン必須エリア向け（script-src から 'unsafe-inline' を外し、
// Next が描くスクリプトは nonce、レイアウトの固定スクリプトは hash で許可する）。
// 渡さないと公開ページ向け（現行どおり）。style-src は style 属性（style={{…}}）を
// nonce で許可できないため、両方とも 'unsafe-inline' のまま（対象は script のみ）。
// analytics: false は権限のある画面（/admin・/coach、#2189）向けで、計測（Umami）の読み込み先・送信先を許可しない。
export function contentSecurityPolicy(nonce?: string, { analytics = true }: { analytics?: boolean } = {}) {
  const umami = analytics ? ["https://cloud.umami.is"] : [];
  const api = process.env.NEXT_PUBLIC_API_BASE_URL ?? "http://localhost:8080";
  const connect = [
    "'self'",
    ...origin(api),
    ...origin(process.env.NEXT_PUBLIC_IDENTITY_API_URL),
    ...origin(process.env.NEXT_PUBLIC_IDENTITY_AUTH_URL),
    ...origin(process.env.NEXT_PUBLIC_SUPABASE_URL),
    "https://*.supabase.co",
    "wss://*.supabase.co",
    "https://api.cloudinary.com",
    "https://res.cloudinary.com",
    ...(analytics ? ["https://cloud.umami.is", "https://gateway.umami.is"] : []),
    ...origin(process.env.NEXT_PUBLIC_POSTHOG_HOST),
    // 登録・ログインの自動操作対策(Cloudflare Turnstile)
    "https://challenges.cloudflare.com",
    // 漏洩済みパスワードの照合(HIBP range API、先頭5文字だけを送る。本体 #429・#436)
    "https://api.pwnedpasswords.com",
  ];
  // 公開ページに 'unsafe-inline' を残す理由（防御監査 INF-FULL-25）: 公開ページは端で
  // キャッシュする静的描画で、リクエストごとの nonce を付けられない。ログイン必須エリアは
  // proxy が nonce を付けるので、そちらだけ外した（#1423 項目7、C案）。公開ページのうち資格情報・
  // トークン・決済・個人データを扱う画面（/login・/register・/reset-password・/guardian・/memo・
  // /coaching/new・/coaching/checkout）も nonce の範囲に入れた（#2405）ので、'unsafe-inline' が残るのは
  // 静的・端キャッシュの公開ページ（と、matcher で列挙できない 404・エラー文書）だけ。
  // 外部スクリプトの読み込み先は Umami と Turnstile の2ドメインに限定している（権限のある画面は Turnstile だけ）。
  const script = nonce
    ? ["'self'", `'nonce-${nonce}'`, ...inlineScriptHashes(), ...umami, "https://challenges.cloudflare.com"]
    : ["'self'", "'unsafe-inline'", ...umami, "https://challenges.cloudflare.com"];
  if (process.env.NODE_ENV !== "production") script.push("'unsafe-eval'");
  const directives = [
    "default-src 'self'",
    "base-uri 'self'",
    "object-src 'none'",
    "frame-ancestors 'none'",
    "form-action 'self'",
    `script-src ${script.join(" ")}`,
    "style-src 'self' 'unsafe-inline'",
    "img-src 'self' data: blob: https://res.cloudinary.com https://i.ytimg.com https://img.youtube.com https://upload.wikimedia.org https://thumb.wikimedia.org https://www.instagram.com https://*.cdninstagram.com https://*.fbcdn.net",
    "media-src 'self' blob: https://res.cloudinary.com",
    "font-src 'self'",
    "frame-src https://www.youtube-nocookie.com https://www.instagram.com https://challenges.cloudflare.com",
    `connect-src ${connect.join(" ")}`,
  ];
  return directives.join("; ");
}
