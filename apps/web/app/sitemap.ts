import type { MetadataRoute } from "next";
import { apiFetch } from "@/lib/api";
import { injuryBodyParts } from "@/lib/injury";
import { isPrefecturePageCode, prefecturePageHref } from "@/lib/prefecture-page";
import { PREFECTURES } from "@/lib/prefectures";
import { siteUrl } from "@/lib/site";
import type { Meta, Post } from "@/lib/types";
import { communityEnabled, injuryEnabled } from "@/lib/features";

// 1時間ごとに作り直す。API が落ちていても固定ページだけは返す。
export const revalidate = 3600;

// 公開ページの文面を見直したらこの日付を更新する。
const staticPagesLastModified = "2026-12-17";

// ケガ部のグループページはログインなしで読める集計ページなので載せる(会話は参加者だけ)。
const staticPages = [
  "/",
  ...(injuryEnabled ? ["/injury", ...injuryBodyParts.map((part) => `/injury/${part.value}`), "/injury/data"] : []),
  "/competitions",
  "/competitions/major-hosts",
  // 県ページはクラブチームの募集の入口なので、コミュニティ提供中だけ載せる（本体 #1962）。
  ...(communityEnabled
    ? PREFECTURES.filter((item) => isPrefecturePageCode(item.code)).map((item) => prefecturePageHref(item.code))
    : []),
  "/coaching",
  "/en",
  "/en/coaching",
  "/guidelines",
  "/terms",
  "/privacy",
  "/legal/commerce",
  // 米国向け英語文書（正式版）も検索流入の入口にする。
  "/legal/us-terms",
  "/legal/us-privacy",
  "/legal/consumer-health-data-privacy",
  "/legal/coach-addendum",
];

async function recentPosts(): Promise<Post[]> {
  // 無料コミュニティの閉鎖中は投稿を検索エンジンに載せない。API の一覧も閉鎖中は 404（本体 #2207）。
  if (!communityEnabled) return [];
  // ログインなしで読める投稿だけを載せる(ケガの投稿はグループ参加者しか読めないので一覧に出てこない)。
  const pages = await Promise.all(
    [1, 2, 3, 4].map((page) =>
      apiFetch<{ posts: Post[]; meta: Meta }>(`/v1/posts?sort=new&page=${page}&per_page=50`, {
        signal: AbortSignal.timeout(5000),
      })
        .then((data) => data.posts ?? [])
        .catch(() => []),
    ),
  );
  return pages.flat().filter((post) => post.kind !== "injury");
}

export default async function sitemap(): Promise<MetadataRoute.Sitemap> {
  const posts = await recentPosts();
  return [
    ...staticPages.map((path) => ({ url: `${siteUrl}${path === "/" ? "" : path}`, lastModified: staticPagesLastModified })),
    ...posts.map((post) => ({
      url: `${siteUrl}/posts/${post.id}`,
      lastModified: post.updated_at,
    })),
  ];
}
