import { healthInfoNotice } from "@/lib/us-copy";

// 健康情報の抑止表示（US-06）。相談内容・選手情報・補足返信の自由記述欄に置く。
export function HealthInfoNotice() {
  return (
    <p data-testid="health-info-notice" className="block text-xs text-amber-200">
      {healthInfoNotice()}
    </p>
  );
}
