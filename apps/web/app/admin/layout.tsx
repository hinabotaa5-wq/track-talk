import type { Metadata } from "next";
import type { ReactNode } from "react";

export const metadata: Metadata = {
  title: "アプリ管理",
  robots: { index: false, follow: false },
};

// ログイン必須の範囲は proxy が付けた CSP の nonce を描画時に使うため、静的描画にしない（#1466、方式は #1423 項目7）。
export const dynamic = "force-dynamic";

export default function Layout({ children }: { children: ReactNode }) {
  return children;
}
