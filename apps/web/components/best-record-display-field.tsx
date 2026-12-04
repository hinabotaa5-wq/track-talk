"use client";
import { L } from "@/lib/i18n";
import type { BestRecordDisplay } from "@/lib/types";

// 記録ピルの表示モードの2択（本体 #1191）。応募フォーム・プロフィール編集・運営の招待コード発行で共用する。
// 文言は固定（「記録を表示」／「『現役コーチ』と表示」）。既定は「記録を表示」。
export function BestRecordDisplayField({ value, onChange, name }: { value: BestRecordDisplay; onChange: (value: BestRecordDisplay) => void; name: string }) {
  return (
    <fieldset className="space-y-2">
      <legend className="text-sm font-semibold">{L("記録の表示")}</legend>
      <div className="space-y-1">
        <label className="flex items-center gap-2 text-sm">
          <input type="radio" name={name} checked={value === "best_record"} onChange={() => onChange("best_record")} />
          {L("記録を表示")}
        </label>
        <label className="flex items-center gap-2 text-sm">
          <input type="radio" name={name} checked={value === "active_coach"} onChange={() => onChange("active_coach")} />
          {L("『現役コーチ』と表示")}
        </label>
      </div>
    </fieldset>
  );
}
