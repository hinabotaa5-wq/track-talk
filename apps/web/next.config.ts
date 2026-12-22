import type { NextConfig } from "next";

import { contentSecurityPolicy, publicCspSource } from "./lib/csp";

export { contentSecurityPolicy };

const nextConfig: NextConfig = {
  // 応答に「x-powered-by: Next.js」を付けない（使っている技術を不要に知らせない）。
  poweredByHeader: false,
  async rewrites() {
    const apiBase = process.env.NEXT_PUBLIC_API_BASE_URL ?? "http://localhost:8080";
    const ageAssessment = {
      source: "/v1/age-assessments",
      destination: `${apiBase}/v1/age-assessments`,
    };
    if (process.env.NODE_ENV === "production") return [ageAssessment];
    return [
      ageAssessment,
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
          // カメラ・マイク・位置情報などは使わないので、埋め込みや混入したスクリプトからも使えないようにする。
          // 動画はファイルを選んで送るだけで、カメラの API は使わない。
          {
            key: "Permissions-Policy",
            value: "camera=(), microphone=(), geolocation=(), payment=(), usb=(), serial=(), bluetooth=(), hid=()",
          },
        ],
      },
      // CSP はログイン必須エリアには掛けない（proxy が nonce 付きで返す。範囲は lib/csp.ts の publicCspSource）。
      {
        source: publicCspSource,
        headers: [{ key: "Content-Security-Policy", value: contentSecurityPolicy() }],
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
      // ファイル名にフィンガープリントがないため、差し替えが伝わる上限を設けてキャッシュする（#1519）。
      {
        source: "/icons/:path*",
        headers: [{ key: "Cache-Control", value: "public, max-age=604800, stale-while-revalidate=86400" }],
      },
      ...["/robots.txt", "/sitemap.xml"].map((source) => ({
        source,
        headers: [{ key: "Netlify-CDN-Cache-Control", value: "public, max-age=300, stale-while-revalidate=60" }],
      })),
      {
        source: "/manifest.webmanifest",
        headers: [{ key: "Cache-Control", value: "public, max-age=86400, stale-while-revalidate=604800" }],
      },
    ];
  },
  async redirects() {
    return [
      { source: "/about", destination: "/guidelines", permanent: false },
      { source: "/posts", destination: "/coaching", permanent: false },
      // コーチの空き日カレンダーは廃止（2026-11-13）。古いリンク・ブックマークはコーチ画面のトップへ。
      { source: "/coach/availability", destination: "/coach", permanent: false },
      // コーチ一覧は /coaching に統一（2026-11-17）。/coaches ちょうどだけ。
      { source: "/coaches", destination: "/coaching", permanent: false },
      // コーチ詳細 /coaches/〈コーチID〉 は #1412 で廃止。古いリンク・共有 URL がヘッダーなしの 404 になるので、
      // UUID 形のものだけ /coaching へ送る（12/22 iPhone 幅点検）。それ以外の /coaches/〜 は巻き込まない。
      { source: "/coaches/:id([0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12})", destination: "/coaching", permanent: false },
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
