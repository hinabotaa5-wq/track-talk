import type { ReactNode } from "react";
import { redirect } from "next/navigation";
import { communityEnabled } from "@/lib/features";

// 練習相手募集の一覧は無料コミュニティの一部で未提供のため、直リンクでも入れない（本体 #1962）。
export default function Layout({ children }: { children: ReactNode }) {
  if (!communityEnabled) redirect("/coaching");
  return <>{children}</>;
}
