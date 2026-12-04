"use client";

import { useEffect } from "react";
import { afterStartup } from "@/lib/after-startup";

// sw.js の登録 URL。lib/push.ts の ensurePushWorker と同じ版にそろえる（sw.js の中身を変えたら両方を上げる）。
export const serviceWorkerURL = "/sw.js?v=4";

// 起動が済んだあとの空き時間に service worker を登録する（本体 #1165）。
// 静的アセット（JS・CSS・フォント・アイコン）のキャッシュを、通知を使っていない人にも効かせるため。
// 登録だけで、通知の購読や許可の確認はしない。登録できなくても画面には何もしない。
// 開発サーバー（next dev）では /_next/static/ の URL が中身と結びつかないので登録しない
// （通知を試すときは従来どおり lib/push.ts の ensurePushWorker が登録する）。
export function ServiceWorkerRegister({ enabled = process.env.NODE_ENV === "production" }: { enabled?: boolean }) {
  useEffect(() => {
    if (!enabled || typeof navigator === "undefined" || !("serviceWorker" in navigator)) return;
    return afterStartup(() => {
      navigator.serviceWorker.register(serviceWorkerURL, { scope: "/" }).catch(() => undefined);
    });
  }, [enabled]);
  return null;
}
