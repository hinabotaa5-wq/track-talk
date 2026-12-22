import type { ReactNode } from "react";
import { redirect } from "next/navigation";
import { communityEnabled } from "@/lib/features";

// ログイン必須の範囲は proxy が付けた CSP の nonce を描画時に使うため、静的描画にしない（#1423 項目7）。
export const dynamic = "force-dynamic";

// 保存した投稿はコミュニティの機能。閉鎖中は API（GET /v1/me/saves）が 404 を返し、
// 直リンクで開くと「投稿の取得に失敗しました」になっていたので、作成系ページと同じくトップへ送る（点検 2026-12-22 L2）。
export default function Layout({ children }: { children: ReactNode }) {
  if (!communityEnabled) redirect("/coaching");
  return <>{children}</>;
}
