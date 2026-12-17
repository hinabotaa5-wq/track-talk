import type { ReactNode } from "react";
import { redirect } from "next/navigation";
import { communityEnabled } from "@/lib/features";

// ログイン必須の範囲は proxy が付けた CSP の nonce を描画時に使うため、静的描画にしない（#1423 項目7）。
export const dynamic = "force-dynamic";

// 無料コミュニティは未提供のため、作成系ページは直リンクでも入れない（本体 #1962）。
export default function Layout({ children }: { children: ReactNode }) {
  if (!communityEnabled) redirect("/coaching");
  return <>{children}</>;
}
