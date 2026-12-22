/** @vitest-environment jsdom */
import { act, StrictMode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { installEnglish, setActiveLocale } from "@/lib/i18n";
import { en } from "@/lib/i18n-en";
import {
  installGuideOpenEvent,
  installGuideSessionCountedKey,
  installGuideStorageKey,
  installGuideVisitCountStorageKey,
} from "@/lib/install-guide";
import { InstallGuide, InstallInstructions } from "./install-guide";

vi.mock("next/navigation", () => ({ usePathname: () => "/coaching" }));

const iphoneSafari =
  "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1";
const iphoneChrome =
  "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) CriOS/130.0 Mobile/15E148 Safari/604.1";
const android =
  "Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0 Mobile Safari/537.36";
const androidInstagram =
  "Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0 Mobile Safari/537.36 Instagram 314.0.0.46.101 Android (34/14; 420dpi; 1080x2400; Google/google; Pixel 8; shiba; shiba; ja_JP; 548907732)";
const pc =
  "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0 Safari/537.36";

let container: HTMLDivElement;
let root: Root;

function setUserAgent(ua: string) {
  Object.defineProperty(window.navigator, "userAgent", { configurable: true, get: () => ua });
  Object.defineProperty(window.navigator, "maxTouchPoints", { configurable: true, get: () => 5 });
}

beforeEach(() => {
  localStorage.clear();
  sessionStorage.clear();
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  window.matchMedia = vi.fn().mockReturnValue({
    matches: false,
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
  }) as typeof window.matchMedia;
  container = document.createElement("div");
  document.body.appendChild(container);
  root = createRoot(container);
});

afterEach(async () => {
  await act(async () => root.unmount());
  container.remove();
  setActiveLocale("ja");
  vi.unstubAllGlobals();
});

async function render() {
  await act(async () => root.render(<InstallInstructions />));
}

function svgTexts(index: number) {
  const svg = container.querySelectorAll("svg")[index];
  return [...(svg?.querySelectorAll("text") ?? [])].map((node) => node.textContent ?? "");
}

it("ios-safari は訂正後の手順を表示し、旧手順1が残らない", async () => {
  setUserAgent(iphoneSafari);
  await render();
  const text = container.textContent ?? "";
  expect(text).toContain("「共有」を開く");
  expect(text).toContain("画面下のアドレスバー左にある「≡」をタップし、出てきたメニューの一番上の「共有」をタップします。画面下に共有マーク（四角から上に出る矢印）が見える場合は、そのマークでも開けます。");
  expect(text).toContain("「ホーム画面に追加」を選ぶ");
  expect(text).toContain("一覧の「ページを検索」の下にあります。右側の「＋」マークが目印です。");
  expect(text).toContain("右上の「追加」をタップ");
  expect(text).toContain("ホーム画面に TrackTalk のアイコンができます。");
  expect(text).not.toContain("画面下の共有ボタンをタップ");
  expect(text).not.toContain("四角から矢印が出ているマークです。");
  expect(text).not.toContain("メニューを下にスクロールすると見つかります。");
});

it("手順1・2のイラストが実際の Safari の並びを示す", async () => {
  setUserAgent(iphoneSafari);
  await render();
  const shareArt = svgTexts(0);
  expect(shareArt).toContain("≡");
  expect(shareArt).toContain("共有");
  expect(shareArt).toContain("ブックマークに追加");
  expect(container.querySelectorAll("svg")[0]?.getAttribute("aria-label")).toBe(
    "アドレスバー左の「≡」をタップし、メニューの一番上の「共有」をタップ",
  );

  const sheetArt = svgTexts(1);
  const order = ["ブックマークの追加先…", "お気に入りに追加", "ページを検索", "ホーム画面に追加", "マークアップ", "プリント"];
  // DOM 順ではなく、描画位置（y 座標）の並びで確認する。
  const ys = new Map(
    [...container.querySelectorAll("svg")[1]!.querySelectorAll("text")].map((node) => [node.textContent, Number(node.getAttribute("y"))]),
  );
  const positions = order.map((label) => ys.get(label) ?? Number.NaN);
  expect(positions.every((position) => Number.isFinite(position))).toBe(true);
  expect([...positions].sort((a, b) => a - b)).toEqual(positions);
  for (const label of order) expect(sheetArt).toContain(label);
  expect(sheetArt).not.toContain("コピー");
  expect(sheetArt).not.toContain("ブックマークを追加");
});

it("ios-other は先頭が「まず Safari で開く」で、後続が訂正後の手順と同一になる", async () => {
  setUserAgent(iphoneChrome);
  await render();
  const titles = [...container.querySelectorAll("li p.font-semibold")].map((node) => node.textContent);
  expect(titles).toEqual(["まず Safari で開く", "「共有」を開く", "「ホーム画面に追加」を選ぶ", "右上の「追加」をタップ"]);
});

it("英語表示では訂正後の手順が英語になり、未訳の日本語が残らない", async () => {
  installEnglish(en);
  setActiveLocale("en");
  setUserAgent(iphoneSafari);
  await render();
  const text = container.textContent ?? "";
  expect(text).toContain("Open \"Share\"");
  expect(text).toContain("Choose \"Add to Home Screen\"");
  expect(text).toContain("Tap \"Add\" in the top right");
  expect(svgTexts(0)).toContain("Share");
  expect(svgTexts(1)).toContain("Find on Page");
  expect(text).not.toMatch(/[ぁ-んァ-ヶ一-龠]/);
});

it("Android の手順文面・イラストは従来どおり", async () => {
  setUserAgent(android);
  await render();
  const text = container.textContent ?? "";
  expect(text).toContain("右上のメニュー(︙)をタップ");
  expect(text).toContain("Chrome の画面右上にあります。");
  expect(text).toContain("「ホーム画面に追加」を選ぶ");
  expect(text).toContain("「アプリをインストール」と表示される場合もあります。");
  expect(svgTexts(1)).toContain("ホーム画面に追加");
  const titles = [...container.querySelectorAll("li p.font-semibold")].map((node) => node.textContent);
  expect(titles).toEqual(["右上のメニュー(︙)をタップ", "「ホーム画面に追加」を選ぶ"]);
  expect(text).not.toContain("まずブラウザで開く");
});

it("android-other は先頭が「まずブラウザで開く（Chromeなど）」で、後続が Android の手順になる", async () => {
  setUserAgent(androidInstagram);
  await render();
  const titles = [...container.querySelectorAll("li p.font-semibold")].map((node) => node.textContent);
  expect(titles).toEqual(["まずブラウザで開く（Chromeなど）", "右上のメニュー(︙)をタップ", "「ホーム画面に追加」を選ぶ"]);
  const text = container.textContent ?? "";
  expect(text).toContain("いまのブラウザでは追加できません。メニューからブラウザで開き直すか、このページの URL をコピーして、Chrome などのブラウザで開き直してください。次の手順は Chrome で開いた場合です。");
  expect(container.querySelectorAll("svg")[0]?.getAttribute("aria-label")).toBe("Chrome などのブラウザでこのページを開く");
  expect(text).not.toContain("Safari");
});

it("英語表示では android-other の先頭手順が英語になり、未訳の日本語が残らない", async () => {
  installEnglish(en);
  setActiveLocale("en");
  setUserAgent(androidInstagram);
  await render();
  const text = container.textContent ?? "";
  expect(text).toContain("First, open it in a browser (such as Chrome)");
  expect(text).toContain("You can't add it from this browser. Use the menu to open it in a browser, or copy this page's URL and open it again in a browser such as Chrome. The steps below are for Chrome.");
  expect(container.querySelectorAll("svg")[0]?.getAttribute("aria-label")).toBe("Open this page in a browser such as Chrome");
  expect(text).not.toMatch(/[ぁ-んァ-ヶ一-龠]/);
});

it("PC では Chrome などの文言を出し、旧文を出さない", async () => {
  setUserAgent(pc);
  await render();
  const text = container.textContent ?? "";
  expect(text).toContain("スマホのブラウザ(iPhone は Safari、Android は Chrome など)でこのページを開くと、ホーム画面に追加できます。");
  expect(text).not.toContain("Android は Chrome)でこのページを開くと");
});

const bannerText = "ホーム画面に追加すると、アプリのようにすぐ開けます";

async function renderGuide() {
  setUserAgent(iphoneSafari);
  await act(async () => root.render(<InstallGuide />));
}

async function remountGuide() {
  await act(async () => root.unmount());
  root = createRoot(container);
  await renderGuide();
}

it("初回のタブではバナーを出さず、訪問回数を1にする", async () => {
  await renderGuide();
  expect(container.textContent).not.toContain(bannerText);
  expect(localStorage.getItem(installGuideVisitCountStorageKey)).toBe("1");
  expect(sessionStorage.getItem(installGuideSessionCountedKey)).toBe("1");
});

it("新しいタブセッションで2回目を数え、バナーを出す", async () => {
  await renderGuide();
  sessionStorage.clear();

  await remountGuide();
  expect(container.textContent).toContain(bannerText);
  expect(localStorage.getItem(installGuideVisitCountStorageKey)).toBe("2");
});

it("訪問回数が2ならバナーを出し、回数は増やさない", async () => {
  localStorage.setItem(installGuideVisitCountStorageKey, "2");

  await renderGuide();
  expect(container.textContent).toContain(bannerText);
  expect(localStorage.getItem(installGuideVisitCountStorageKey)).toBe("2");
});

it("StrictMode の効果の再実行と同じタブでの再マウントでは回数を増やさない", async () => {
  setUserAgent(iphoneSafari);
  await act(async () => root.render(<StrictMode><InstallGuide /></StrictMode>));
  expect(localStorage.getItem(installGuideVisitCountStorageKey)).toBe("1");
  expect(container.textContent).not.toContain(bannerText);

  await remountGuide();
  expect(localStorage.getItem(installGuideVisitCountStorageKey)).toBe("1");
  expect(container.textContent).not.toContain(bannerText);
});

it("訪問回数が2でも、7日以内に閉じたバナーは出さない", async () => {
  localStorage.setItem(installGuideVisitCountStorageKey, "2");
  localStorage.setItem(installGuideStorageKey, String(Date.now()));

  await renderGuide();
  expect(container.textContent).not.toContain(bannerText);
});

it("初回でも手動でダイアログを開ける", async () => {
  await renderGuide();
  await act(async () => window.dispatchEvent(new Event(installGuideOpenEvent)));

  expect(container.querySelector('[role="dialog"]')?.textContent).toContain("ホーム画面に追加して使う");
  expect(localStorage.getItem(installGuideVisitCountStorageKey)).toBe("1");
});

it.each(["getItem", "setItem"] as const)("localStorage.%s が失敗するとバナーを出さない", async (method) => {
  localStorage.setItem(installGuideVisitCountStorageKey, method === "getItem" ? "2" : "1");
  vi.stubGlobal("localStorage", {
    getItem: localStorage.getItem.bind(localStorage),
    setItem: localStorage.setItem.bind(localStorage),
    [method]: () => { throw new Error("localStorage unavailable"); },
  });

  await renderGuide();
  expect(container.textContent).not.toContain(bannerText);
  expect(sessionStorage.getItem(installGuideSessionCountedKey)).toBeNull();
});

it.each([
  ["getItem", "1", false],
  ["setItem", "1", false],
  ["getItem", "2", true],
  ["setItem", "2", true],
] as const)("sessionStorage.%s が失敗すると保存済みの回数 %s を使う", async (method, count, visible) => {
  localStorage.setItem(installGuideVisitCountStorageKey, count);
  vi.stubGlobal("sessionStorage", {
    getItem: sessionStorage.getItem.bind(sessionStorage),
    setItem: sessionStorage.setItem.bind(sessionStorage),
    [method]: () => { throw new Error("sessionStorage unavailable"); },
  });

  await renderGuide();
  expect(container.textContent?.includes(bannerText)).toBe(visible);
  expect(localStorage.getItem(installGuideVisitCountStorageKey)).toBe(count);
});

it("固定バーがあるとバナーをその上に積み、バーが消えると通常位置に戻る", async () => {
  localStorage.setItem(installGuideVisitCountStorageKey, "2");
  await renderGuide();
  const banner = () => container.querySelector<HTMLElement>(".install-guide-banner");
  expect(banner()).not.toBeNull();
  expect(banner()!.style.bottom).toBe("");

  const bar = document.createElement("div");
  bar.setAttribute("data-bottom-action-bar", "");
  bar.style.bottom = "56px";
  // jsdom にはレイアウトが無く offsetHeight は常に0のため、実測値を差し替える。
  Object.defineProperty(bar, "offsetHeight", { configurable: true, get: () => 68 });
  await act(async () => {
    document.body.appendChild(bar);
    // MutationObserver の通知（microtask）を流す。
    await Promise.resolve();
  });
  expect(banner()!.style.bottom).toBe("132px");

  await act(async () => {
    bar.remove();
    await Promise.resolve();
  });
  expect(banner()!.style.bottom).toBe("");
});

it("バナー表示中は本文側にバナー高さ分の余白を確保し、閉じると消える（#2278）", async () => {
  localStorage.setItem(installGuideVisitCountStorageKey, "2");
  await renderGuide();
  const spacer = () => container.querySelector<HTMLElement>(".install-guide-banner-spacer");
  const banner = container.querySelector<HTMLElement>(".install-guide-banner");
  expect(banner).not.toBeNull();
  expect(spacer()).not.toBeNull();

  // jsdom にはレイアウトが無く offsetHeight は常に0のため、実測値を差し替えて測り直す。
  Object.defineProperty(banner!, "offsetHeight", { configurable: true, get: () => 72 });
  await act(async () => window.dispatchEvent(new Event("resize")));
  // 下部ナビあり画面（/coaching）ではバナー高さ＋隙間0.5rem。
  expect(spacer()!.style.height).toBe("calc(72px + 0.5rem)");

  const closeButton = banner!.querySelector<HTMLButtonElement>('button[aria-label="閉じる"]');
  await act(async () => closeButton!.click());
  expect(container.querySelector(".install-guide-banner")).toBeNull();
  expect(spacer()).toBeNull();
});

it("固定バーに積む画面では余白を足さず、バーが消えると余白が戻る（#2278）", async () => {
  localStorage.setItem(installGuideVisitCountStorageKey, "2");
  await renderGuide();
  const spacer = () => container.querySelector(".install-guide-banner-spacer");
  expect(spacer()).not.toBeNull();

  const bar = document.createElement("div");
  bar.setAttribute("data-bottom-action-bar", "");
  bar.style.bottom = "56px";
  Object.defineProperty(bar, "offsetHeight", { configurable: true, get: () => 68 });
  await act(async () => {
    document.body.appendChild(bar);
    await Promise.resolve();
  });
  expect(spacer()).toBeNull();

  await act(async () => {
    bar.remove();
    await Promise.resolve();
  });
  expect(spacer()).not.toBeNull();
});

it("初回訪問ではバナーも余白も出さない（#2278）", async () => {
  await renderGuide();
  expect(container.querySelector(".install-guide-banner")).toBeNull();
  expect(container.querySelector(".install-guide-banner-spacer")).toBeNull();
});
