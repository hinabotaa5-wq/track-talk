import type { NextConfig } from "next";

function origin(raw: string | undefined) {
  if (!raw) return [];
  try {
    return [new URL(raw).origin];
  } catch {
    return [];
  }
}

export function contentSecurityPolicy() {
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
    "https://cloud.umami.is",
    "https://gateway.umami.is",
    ...origin(process.env.NEXT_PUBLIC_POSTHOG_HOST),
    // 登録・ログインの自動操作対策(Cloudflare Turnstile)
    "https://challenges.cloudflare.com",
    // 漏洩済みパスワードの照合(HIBP range API、先頭5文字だけを送る。本体 #429・#436)
    "https://api.pwnedpasswords.com",
  ];
  // script-src に 'unsafe-inline' を残す理由（防御監査 INF-FULL-25）: Next.js がハイドレーション用に
  // 出すインラインスクリプトを、現行構成では nonce 化できておらず、外すと本番の画面が動かなくなる。
  // 外部スクリプトの読み込み先は Umami と Turnstile の2ドメインに限定している。
  // nonce／hash 化が揃ったら外すこと（別 Issue で扱う）。
  const script = ["'self'", "'unsafe-inline'", "https://cloud.umami.is", "https://challenges.cloudflare.com"];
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

const nextConfig: NextConfig = {
  // 応答に「x-powered-by: Next.js」を付けない（使っている技術を不要に知らせない）。
  poweredByHeader: false,
  async rewrites() {
    const apiBase = process.env.NEXT_PUBLIC_API_BASE_URL ?? "http://localhost:8080";
    if (process.env.NODE_ENV === "production") return [];
    return [
      {
        source: "/api/:path*",
        destination: `${apiBase}/:path*`,
      },
    ];
  },
  async headers() {
    return [
      {
        source: "/:path*",
        headers: [
          { key: "Referrer-Policy", value: "no-referrer" },
          { key: "X-Frame-Options", value: "DENY" },
          { key: "X-Content-Type-Options", value: "nosniff" },
          { key: "Content-Security-Policy", value: contentSecurityPolicy() },
          // カメラ・マイク・位置情報などは使わないので、埋め込みや混入したスクリプトからも使えないようにする。
          // 動画はファイルを選んで送るだけで、カメラの API は使わない。
          {
            key: "Permissions-Policy",
            value: "camera=(), microphone=(), geolocation=(), payment=(), usb=(), serial=(), bluetooth=(), hid=()",
          },
        ],
      },
      // 大会の日程と県ページも、ログインに関係なく同じ中身なので端で短くキャッシュする(ホームと同じ理由)。
      {
        source: "/competitions",
        headers: [
          {
            key: "Netlify-CDN-Cache-Control",
            value: "public, durable, max-age=300, stale-while-revalidate=3600",
          },
          { key: "Netlify-Vary", value: "query=view|month|prefecture" },
        ],
      },
      // コーチタブ(/coaching)はアプリアイコンの起動先(manifest の start_url)。中身はビルド時の環境変数だけで決まり、
      // 利用者やクエリで変わらない(コーチ情報・価格は画面側が開いたあとに API から読む)ので、端で短くキャッシュする(本体 #1165)。
      // Netlify-Vary は足さない: Next のランタイムが既定で付ける形(query は _rsc などの内部用だけ、cookie はプレビュー用の2つだけ)
      // のままにし、ログイン中の人の Cookie やタブ指定(?tab=)でキャッシュが分かれないようにする。
      {
        source: "/coaching",
        headers: [
          {
            key: "Netlify-CDN-Cache-Control",
            value: "public, durable, max-age=60, stale-while-revalidate=300",
          },
        ],
      },
      // 投稿の詳細も、サーバーはログインなしで読める中身だけを描く(いいね状態などは画面側が開いたあとに読み直す)。
      // 毎回描くとオハイオの関数から東京の API へ2本往復してから画面が開くので、端で短くキャッシュする。
      // 消された・非表示にされた投稿を長く出し続けないよう、ホームより短くする。作成画面(/posts/new など)は ID の形で外す。
      {
        source: "/posts/:id([0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12})",
        headers: [
          {
            key: "Netlify-CDN-Cache-Control",
            value: "public, durable, max-age=60, stale-while-revalidate=300",
          },
          { key: "Netlify-Vary", value: "query=from|room" },
        ],
      },
      {
        source: "/competitions/major-hosts",
        headers: [{ key: "Netlify-CDN-Cache-Control", value: "public, durable, max-age=300, stale-while-revalidate=3600" }],
      },
      {
        source: "/prefectures/:code",
        headers: [{ key: "Netlify-CDN-Cache-Control", value: "public, durable, max-age=300, stale-while-revalidate=3600" }],
      },
    ];
  },
  async redirects() {
    return [
      { source: "/about", destination: "/guidelines", permanent: false },
      { source: "/posts", destination: "/coaching", permanent: false },
      // コーチの空き日カレンダーは廃止（2026-11-13）。古いリンク・ブックマークはコーチ画面のトップへ。
      { source: "/coach/availability", destination: "/coach", permanent: false },
      // コーチ一覧は /coaching に統一（2026-11-17）。/coaches ちょうどだけ。詳細 /coaches/[id] は巻き込まない。
      { source: "/coaches", destination: "/coaching", permanent: false },
      // フィードは当面閉じる（#1008）。/ はクエリ付きも含めてコーチへ。フィードのコードは残し、復帰時はこの行を外す。
      { source: "/", destination: "/coaching", permanent: false },
    ];
  },
  turbopack: {
    root: __dirname,
    rules: {
      "*.css": {
        loaders: ["@tailwindcss/turbopack"],
        as: "*.css",
      },
    },
  },
  images: {
    remotePatterns: [
      { protocol: "https", hostname: "res.cloudinary.com" },
      { protocol: "https", hostname: "i.ytimg.com" },
      { protocol: "https", hostname: "img.youtube.com" },
      { protocol: "https", hostname: "upload.wikimedia.org" },
      { protocol: "https", hostname: "thumb.wikimedia.org" },
    ],
  },
};

export default nextConfig;
