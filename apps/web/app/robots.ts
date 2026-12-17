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
      disallow: ["/me", "/memo", "/admin", "/upload", "/auth", "/posts/new", "/posts/*/edit", "/injury/*/new"],
    },
    sitemap: `${siteUrl}/sitemap.xml`,
    host: siteUrl,
  };
}
