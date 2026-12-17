import { L } from "@/lib/i18n";
import type { Metadata } from "next";
import { notFound } from "next/navigation";
import { apiFetch } from "@/lib/api";
import { isPrefecturePageCode, type PrefecturePage } from "@/lib/prefecture-page";
import { PREFECTURES, prefectureName } from "@/lib/prefectures";
import { PrefectureView } from "./prefecture-view";
import { communityEnabled } from "@/lib/features";

// 47都道府県だけを受け付ける。中身は開くたびにサーバーで描き、検索エンジンが読めるようにする。
export const dynamicParams = false;

export function generateStaticParams() {
  return PREFECTURES.filter((item) => isPrefecturePageCode(item.code)).map((item) => ({ code: item.code }));
}

export async function generateMetadata({ params }: { params: Promise<{ code: string }> }): Promise<Metadata> {
  const { code } = await params;
  if (!isPrefecturePageCode(code)) return { title: L("都道府県") };
  const name = prefectureName(code);
  // コミュニティ未提供の間は募集の文面を検索面にも出さない（本体 #1962）。
  if (!communityEnabled) {
    return {
      title: name,
      description: L("投稿・コメント・募集・レビューなどのコミュニティ機能は現在提供していません。"),
      alternates: { canonical: `/prefectures/${code}` },
    };
  }
  return {
    title: L("{name}のクラブチームの募集", { name }),
    description: L("{name}のクラブチームの募集をまとめています。", { name }),
    alternates: { canonical: `/prefectures/${code}` },
  };
}

export default async function PrefectureRoute({ params }: { params: Promise<{ code: string }> }) {
  const { code } = await params;
  if (!isPrefecturePageCode(code)) notFound();
  const page = await apiFetch<PrefecturePage>(`/v1/prefectures/${code}`, { signal: AbortSignal.timeout(3000) }).catch(
    () => null,
  );
  return <PrefectureView code={code} initialPage={page} titleJa={L("{name}のクラブチームの募集", { name: prefectureName(code) })} />;
}
