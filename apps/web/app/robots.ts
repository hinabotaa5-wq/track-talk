import type { MetadataRoute } from "next";
import { siteUrl } from "@/lib/site";

// Next.js の静的キャッシュがあると Netlify が CDN の有効期間を上書きするため、CDN 側だけでキャッシュする。
export const dynamic = "force-dynamic";

// ログインが必要なページや個人のページは検索結果に出さない(大会の日程と県ページはログインなしで読めるので載せる)。
export default function robots(): MetadataRoute.Robots {
  return {
    rules: {
      userAgent: "*",
      allow: "/",
      // 本人だけの画面（コーチ・保護者・同意・選手・依頼・相談・パーソナル指導）も載せない（穴調査 6-13、本体 #2059）。
      // 前方一致なので、公開の /coaches・/coaching を巻き込まないよう末尾にスラッシュを付ける。
      disallow: [
        "/me", "/memo", "/admin", "/upload", "/auth", "/posts/new", "/posts/*/edit", "/injury/*/new",
        "/coach/", "/guardian/", "/consent", "/player", "/coaching/requests/", "/coaching/support-consults/", "/coaching/personal/", "/coaching/checkout",
      ],
    },
    sitemap: `${siteUrl}/sitemap.xml`,
    host: siteUrl,
  };
}
