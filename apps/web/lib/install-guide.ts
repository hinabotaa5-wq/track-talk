export type InstallPlatform = "ios-safari" | "ios-other" | "android" | "android-other" | "other";

export const installGuideDismissMs = 7 * 24 * 60 * 60 * 1000;
export const installGuideStorageKey = "tracktalk:install-guide-dismissed-at";
export const installGuideVisitCountStorageKey = "tracktalk:install-guide-visit-count";
export const installGuideSessionCountedKey = "tracktalk:install-guide-session-counted";
export const installGuideOpenEvent = "tracktalk:install-guide-open";

// iPadOS は UA が Macintosh になるため、タッチ点数で見分ける。
function isIos(ua: string, maxTouchPoints: number) {
  return /iPhone|iPad|iPod/.test(ua) || (/Macintosh/.test(ua) && maxTouchPoints > 1);
}

export function detectInstallPlatform(ua: string, maxTouchPoints = 0): InstallPlatform {
  if (isIos(ua, maxTouchPoints)) {
    // Safari 以外(Chrome / Firefox / Edge / アプリ内ブラウザ)では「ホーム画面に追加」の手順が違う。
    const other = /CriOS|FxiOS|EdgiOS|OPiOS|GSA\/|Line\/|Instagram|FBAN|FBAV|Twitter/.test(ua);
    return other ? "ios-other" : "ios-safari";
  }
  if (/Android/.test(ua)) {
    // アプリ内ブラウザ／WebView ではホーム画面に追加できないため、先に実ブラウザで開き直す手順を出す。
    // Chrome Custom Tab のように通常の Chrome と同じ UA で開く表示は、この判定では見分けられない。
    const other = /; wv\)|Instagram|FBAN|FBAV|FB_IAB|Line\/|Twitter|GSA\/|musical_ly|BytedanceWebview/.test(ua);
    return other ? "android-other" : "android";
  }
  return "other";
}

export function isDismissed(dismissedAt: number | null, now: number) {
  if (dismissedAt === null || !Number.isFinite(dismissedAt)) return false;
  return now - dismissedAt < installGuideDismissMs;
}

export function parseInstallGuideVisitCount(raw: string | null): number {
  const count = Number(raw);
  if (!Number.isInteger(count) || count < 1) return 0;
  return Math.min(count, 2);
}

export function nextInstallGuideVisitCount(previous: number): number {
  return Math.min(previous + 1, 2);
}

export function isInstallGuideSecondVisitOrLater(count: number): boolean {
  return count >= 2;
}

// 画面下部に固定された主操作バー（申し込みボタン等）の実測値。
export type BottomActionBarMeasure = {
  // computed style の bottom（px、safe-area 込みで解決済み）。
  bottomPx: number;
  heightPx: number;
  visible: boolean;
};

// バナーとバーの隙間。下部ナビとの既存の隙間（4rem - 3.5rem = 0.5rem）と統一する。
export const installBannerStackGapPx = 8;

// バナーをバーの上に積むときの bottom（px）。対象バーが無ければ null（通常位置）。
// バーの高さは受付状態・言語・折り返しで変わるため、固定値ではなく実測から決める（本体 #1614）。
export function installBannerStackedBottomPx(bars: readonly BottomActionBarMeasure[]): number | null {
  let stacked: number | null = null;
  for (const bar of bars) {
    if (!bar.visible || !Number.isFinite(bar.bottomPx) || !(bar.heightPx > 0)) continue;
    const candidate = bar.bottomPx + bar.heightPx + installBannerStackGapPx;
    if (stacked === null || candidate > stacked) stacked = candidate;
  }
  return stacked;
}
