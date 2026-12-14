import { describe, expect, it } from "vitest";
import {
  detectInstallPlatform,
  installBannerStackedBottomPx,
  installGuideDismissMs,
  isDismissed,
  isInstallGuideSecondVisitOrLater,
  nextInstallGuideVisitCount,
  parseInstallGuideVisitCount,
} from "./install-guide";

const iphoneSafari =
  "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1";
const iphoneChrome =
  "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) CriOS/130.0 Mobile/15E148 Safari/604.1";
const iphoneLine =
  "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Mobile/15E148 Line/14.0.0";
const android =
  "Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0 Mobile Safari/537.36";
const mac =
  "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Safari/605.1.15";
const androidBase = "Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) ";
const androidRealBrowsers = [
  `${androidBase}Chrome/130.0 Mobile Safari/537.36`,
  "Mozilla/5.0 (Linux; Android 14; SM-S918B) AppleWebKit/537.36 (KHTML, like Gecko) SamsungBrowser/26.0 Chrome/122.0 Mobile Safari/537.36",
  "Mozilla/5.0 (Android 14; Mobile; rv:130.0) Gecko/130.0 Firefox/130.0",
  `${androidBase}Chrome/130.0 Mobile Safari/537.36 EdgA/130.0`,
  `${androidBase}Chrome/130.0 Mobile Safari/537.36 OPR/84.0`,
];
const androidInAppBrowsers = [
  `${androidBase}Chrome/130.0 Mobile Safari/537.36 Instagram 314.0.0.46.101 Android (34/14; 420dpi; 1080x2400; Google/google; Pixel 8; shiba; shiba; ja_JP; 548907732)`,
  `${androidBase}Chrome/130.0 Mobile Safari/537.36 GSA/15.0.0.29.arm64`,
  `${androidBase}Chrome/130.0 Mobile Safari/537.36 Line/14.0.0`,
  "Mozilla/5.0 (Linux; Android 14; Pixel 8 Build/AP1A; wv) AppleWebKit/537.36 (KHTML, like Gecko) Version/4.0 Chrome/130.0 Mobile Safari/537.36 [FB_IAB/FB4A;FBAV/490.0.0.0.109;]",
  "Mozilla/5.0 (Linux; Android 14; Pixel 8 Build/AP1A; wv) AppleWebKit/537.36 (KHTML, like Gecko) Version/4.0 Chrome/130.0 Mobile Safari/537.36 [FBAN/FB4A;FBAV/490.0.0.0.109;]",
  `${androidBase}Chrome/130.0 Mobile Safari/537.36 TwitterAndroid/10.0`,
  "Mozilla/5.0 (Linux; Android 14; Pixel 8 Build/AP1A; wv) AppleWebKit/537.36 (KHTML, like Gecko) Version/4.0 Chrome/130.0 Mobile Safari/537.36 musical_ly_2024402040 JsSdk/1.0 NetType/WIFI Channel/googleplay AppName/musical_ly",
  "Mozilla/5.0 (Linux; Android 14; Pixel 8 Build/AP1A; wv) AppleWebKit/537.36 (KHTML, like Gecko) Version/4.0 Chrome/130.0 Mobile Safari/537.36 BytedanceWebview/d8a21c6",
  "Mozilla/5.0 (Linux; Android 14; Pixel 8 Build/AP1A; wv) AppleWebKit/537.36 (KHTML, like Gecko) Version/4.0 Chrome/130.0 Mobile Safari/537.36",
];

describe("detectInstallPlatform", () => {
  it("iPhone の Safari を判定する", () => {
    expect(detectInstallPlatform(iphoneSafari)).toBe("ios-safari");
  });
  it("iPhone の Chrome やアプリ内ブラウザは Safari 以外として扱う", () => {
    expect(detectInstallPlatform(iphoneChrome)).toBe("ios-other");
    expect(detectInstallPlatform(iphoneLine)).toBe("ios-other");
  });
  it("iPadOS(Macintosh UA + タッチ)を iOS として扱う", () => {
    expect(detectInstallPlatform(mac, 5)).toBe("ios-safari");
  });
  it("Android を判定する", () => {
    expect(detectInstallPlatform(android)).toBe("android");
  });
  it("Android の実ブラウザは android のままにする", () => {
    for (const ua of androidRealBrowsers) expect(detectInstallPlatform(ua)).toBe("android");
  });
  it("Android のアプリ内ブラウザは android-other にする", () => {
    for (const ua of androidInAppBrowsers) expect(detectInstallPlatform(ua)).toBe("android-other");
  });
  it("PC は other", () => {
    expect(detectInstallPlatform(mac, 0)).toBe("other");
  });
});

describe("isDismissed", () => {
  const now = 1_000_000_000_000;
  it("未保存なら閉じていない扱い", () => {
    expect(isDismissed(null, now)).toBe(false);
    expect(isDismissed(Number.NaN, now)).toBe(false);
  });
  it("7日以内なら閉じている扱い", () => {
    expect(isDismissed(now - installGuideDismissMs + 1, now)).toBe(true);
  });
  it("7日を過ぎたら再表示する", () => {
    expect(isDismissed(now - installGuideDismissMs, now)).toBe(false);
  });
});

describe("parseInstallGuideVisitCount", () => {
  it.each([
    [null, 0],
    ["", 0],
    ["abc", 0],
    ["0", 0],
    ["-1", 0],
    ["1.5", 0],
    ["1", 1],
    ["2", 2],
    ["3", 2],
  ])("%s → %i", (raw, expected) => {
    expect(parseInstallGuideVisitCount(raw)).toBe(expected);
  });
});

describe("nextInstallGuideVisitCount", () => {
  it.each([[0, 1], [1, 2], [2, 2]])("%i → %i", (previous, expected) => {
    expect(nextInstallGuideVisitCount(previous)).toBe(expected);
  });
});

describe("isInstallGuideSecondVisitOrLater", () => {
  it.each([[0, false], [1, false], [2, true]])("%i → %s", (count, expected) => {
    expect(isInstallGuideSecondVisitOrLater(count)).toBe(expected);
  });
});

describe("installBannerStackedBottomPx", () => {
  it("バーが無ければ通常位置（null）", () => {
    expect(installBannerStackedBottomPx([])).toBeNull();
  });
  it("バー1件は bottom＋高さ＋8px に積む", () => {
    expect(installBannerStackedBottomPx([{ bottomPx: 56, heightPx: 68, visible: true }])).toBe(132);
  });
  it("バーが複数なら一番上にあるものに合わせる", () => {
    expect(installBannerStackedBottomPx([
      { bottomPx: 56, heightPx: 68, visible: true },
      { bottomPx: 56, heightPx: 92, visible: true },
      { bottomPx: 0, heightPx: 68, visible: true },
    ])).toBe(156);
  });
  it("bottom が数値でない・高さ0・非表示のバーは除く", () => {
    expect(installBannerStackedBottomPx([
      { bottomPx: Number.NaN, heightPx: 68, visible: true },
      { bottomPx: 56, heightPx: 0, visible: true },
      { bottomPx: 56, heightPx: 92, visible: false },
    ])).toBeNull();
    expect(installBannerStackedBottomPx([
      { bottomPx: Number.NaN, heightPx: 200, visible: true },
      { bottomPx: 56, heightPx: 68, visible: true },
    ])).toBe(132);
  });
});
