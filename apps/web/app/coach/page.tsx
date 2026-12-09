import { CoachDashboard } from "./coach-dashboard";

// /coach/about・/coach/payout-guide（公開）を静的のまま残すため、/coach 自体はレイアウトではなくページで指定する。
// ログイン必須の範囲は proxy が付けた CSP の nonce を描画時に使うため、静的描画にしない（#1466、方式は #1423 項目7）。
export const dynamic = "force-dynamic";

export default function CoachPage() {
  return <CoachDashboard />;
}
