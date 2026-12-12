"use client";
import { L } from "@/lib/i18n";

import { LoadingStopwatch } from "./loading-stopwatch";
import { useIsAnyLinkPending } from "@/lib/pending-link";

// タブやマイページを開くあいだ、真ん中でストップウォッチの針が回り、青の輪がたまっていく(文字は出さない)。
// すぐ開ける移動では出ないよう、CSS で少し待ってからふわっと出す(globals.css の .screen-loader)。
// 幕が出る時点では前の画面の中身も隠すため、前の画面が透けて見えることはない(globals.css 参照)。
// React が動く前のタップは、起動スクリプトの data-boot-pending を CSS で見て出す。
export function ScreenLoader() {
  const pending = useIsAnyLinkPending();
  return (
    <div className={`screen-loader ${pending ? "flex" : "hidden"}`} aria-hidden={!pending}>
      <LoadingStopwatch />
      {pending ? <span role="status" className="sr-only">{L("画面を開いています")}</span> : null}
    </div>
  );
}
