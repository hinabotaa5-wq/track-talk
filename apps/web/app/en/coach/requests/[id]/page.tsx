import { redirect } from "next/navigation";

// 権限のある画面への入口も（isPrivilegedPath と揃える） proxy が付けた CSP の nonce を描画時に使うため、静的描画にしない（#2405、方式は #1466・#1423 項目7）。
export const dynamic = "force-dynamic";

// 英語の入口として開かれたコーチ依頼詳細（本体 #2096）。表示言語はブラウザ言語の
// 自動判定で決まるため、実体は /coach/requests/[id] の1つだけにし、ここからは転送する。
// 英語ブラウザでは転送先が英語表示になる。
export default async function EnglishCoachRequestPage({ params }: { params: Promise<{ id: string }> }): Promise<never> {
  const { id } = await params;
  redirect(`/coach/requests/${encodeURIComponent(id)}`);
}
