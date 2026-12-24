import { CoachingGate } from "@/components/coaching-gate";
import type { Metadata } from "next";

// 資格情報・トークン・決済・個人データを扱う画面は proxy が付けた CSP の nonce を描画時に使うため、静的描画にしない（#2405、方式は #1466・#1423 項目7）。
export const dynamic = "force-dynamic";

// 保護者の同意ページはリンクを知っている人だけが開く。検索に載せない。
export const metadata: Metadata = {
  title: "保護者の同意 | TrackTalk",
  robots: { index: false, follow: false },
};

export default function GuardianLayout({ children }: { children: React.ReactNode }) {
  return <CoachingGate>{children}</CoachingGate>;
}
