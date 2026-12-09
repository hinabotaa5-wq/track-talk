import type { ReactNode } from "react";

// ログイン必須の範囲は proxy が付けた CSP の nonce を描画時に使うため、静的描画にしない（#1466、方式は #1423 項目7）。
export const dynamic = "force-dynamic";

export default function Layout({ children }: { children: ReactNode }) {
  return <>{children}</>;
}
