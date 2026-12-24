import type { Metadata } from "next";
import type { ReactNode } from "react";

// 資格情報・トークン・決済・個人データを扱う画面は proxy が付けた CSP の nonce を描画時に使うため、静的描画にしない（#2405、方式は #1466・#1423 項目7）。
export const dynamic = "force-dynamic";

export const metadata: Metadata = {
  title: "パスワードの再設定",
  robots: { index: false },
};

export default function Layout({ children }: { children: ReactNode }) {
  return children;
}
