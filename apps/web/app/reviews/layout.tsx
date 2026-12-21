import type { ReactNode } from "react";
import { redirect } from "next/navigation";
import { communityEnabled } from "@/lib/features";

// 商品レビューは無料コミュニティの一部で未提供のため、直リンクでも入れない。API のレビュー読み取りも閉鎖中は 404（本体 #2207）。
export default function Layout({ children }: { children: ReactNode }) {
  if (!communityEnabled) redirect("/coaching");
  return <>{children}</>;
}
