/** @vitest-environment jsdom */
import { act, createElement, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { installEnglish, setActiveLocale } from "@/lib/i18n";
import { en } from "@/lib/i18n-en";

// コーチタブの特集ページ（本体 #985、#991 で並びを変更）。特集コーチ1人の詳細だけを取り、一覧・種目チップは出さない。
// 並び（本体 #1054）：紹介バナー → 見出し文＋選手・コーチのボタン → コーチのプロフィール → 得られるもの → 固定 CTA。
// プロフィールはコーチ詳細のヘッダー形式（本体 #1238）：左に写真、右列に国旗＋名前（h2）・種目チップ・本人確認ピル、下段に記録・成績・SNS・ひとこと。
// 上部の切り替えは #1054 で無くした。よくある質問は children で受け取りパネルに入れる（#1825）。
const apiFetch = vi.fn();
const auth = { token: null as string | null, loading: false, profile: null as { id: string } | null, session: null as { user: { id: string } } | null };
// 本人確認表示のフラグ（本体 #1199）は環境変数の生の値で持ち、本物の flagEnabled で読む（未設定＝undefined）。
const flags = { supportList: false, identityEnv: undefined as string | undefined };
const nav = { search: "" };
vi.mock("@/lib/api", async (original) => ({ ...await original<typeof import("@/lib/api")>(), apiFetch: (...args: unknown[]) => apiFetch(...args) }));
vi.mock("@/components/auth-provider", () => ({ useAuth: () => ({ token: auth.token, loading: auth.loading, profile: auth.profile, session: auth.session }) }));
vi.mock("@/lib/features", async (original) => {
  const real = await original<typeof import("@/lib/features")>();
  return { ...real, get supportPlanListEnabled() { return flags.supportList; }, get identityVerifiedDisplayEnabled() { return real.flagEnabled(flags.identityEnv); } };
});
vi.mock("next/navigation", () => ({ useSearchParams: () => new URLSearchParams(nav.search), usePathname: () => "/coaching" }));
// onNavigate は DOM に渡さず、href ごとに捕捉してテストから呼べるようにする（本体 #1041 の T2）。
const navigateHandlers = new Map<string, () => void>();
vi.mock("next/link", () => ({
  default: ({ children, href, onNavigate, ...props }: { children: ReactNode; href: string; onNavigate?: () => void }) => {
    if (onNavigate) navigateHandlers.set(href, onNavigate);
    return createElement("a", { href, ...props }, children);
  },
}));
const { FeaturedCoachView, rotateFeaturedCoaches, rotateFeaturedCoachesToSelf, slideGutterClass, slideScrollerGutterClass, slideViewportHeight } = await import("./featured-coach-view");
const { pinchViewAt } = await import("@/components/zoomable-image");
const { ScreenLoader } = await import("@/components/screen-loader");
const { clearLinkPending } = await import("@/lib/pending-link");

const coach = {
  id: "2f6d0a8e-1111-4c2b-9a7e-3c332627b25f", name: "テスト太郎", name_en: null, photo_url: "https://img.example/c.jpg", tier: "coach",
  events: ["100m", "200m", "400m"], best_record: "100m 10.76／400m 47.54", achievements: "福岡のスプリントコーチ\n全国大会 優勝",
  years: 5, sns_urls: ["https://www.instagram.com/example_account/"], hitokoto: "一緒に速くなりましょう。", on_duty: true, country_code: "JP", review_price_yen: 1000,
  plans: [], service_types: [], rating_count: 0, rating_average: 0,
};

// 特集スライドの初期表示は1時間ごとに交代する（本体 #1169）。表示順に触れるテストが時間帯で揺れないよう、
// 既定ではずらし量 0 の時間バケット（2026-12-04 15:00 JST）に時刻を固定する。時刻は UTC の絶対時刻で書く。
const at = (iso: string) => Date.parse(iso);
const offset0 = at("2026-12-04T06:00:00.000Z"); // 15:00 JST（バケット 498990）
const offset1 = at("2026-12-04T07:00:00.000Z"); // 16:00 JST（バケット 498991）
const offset2 = at("2026-12-04T08:00:00.000Z"); // 17:00 JST（バケット 498992）
const offset3 = at("2026-12-04T09:00:00.000Z"); // 18:00 JST（バケット 498993。3人なら 0 に戻る）
let now = offset0;

let root: Root;
let container: HTMLDivElement;
beforeEach(() => {
  now = offset0;
  vi.spyOn(Date, "now").mockImplementation(() => now);
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  container = document.createElement("div"); document.body.appendChild(container); root = createRoot(container);
  auth.token = null; auth.loading = false; auth.profile = null; auth.session = null; flags.supportList = false; flags.identityEnv = undefined; nav.search = "";
  window.history.replaceState(null, "", "/coaching");
  apiFetch.mockReset(); navigateHandlers.clear(); clearLinkPending();
  apiFetch.mockImplementation(async (path: string) => {
    if (path === "/v1/coaches/2f6d0a8e-1111-4c2b-9a7e-3c332627b25f") return { ...coach };
    throw new Error(`unexpected ${path}`);
  });
});
afterEach(async () => { await act(async () => root.unmount()); container.remove(); setActiveLocale("ja"); vi.mocked(Date.now).mockRestore(); });
const render = async () => {
  await act(async () => root.render(<FeaturedCoachView coachIDs={["2f6d0a8e-1111-4c2b-9a7e-3c332627b25f"]} />));
  await act(async () => { await Promise.resolve(); });
};
const link = (text: string) => Array.from(container.querySelectorAll("a")).find((a) => a.textContent?.includes(text));

const about = () => container.querySelector('section[aria-labelledby="featured-about"]');
const lead = () => container.querySelector('[data-testid="featured-lead"]');
const leadLines = () => Array.from(lead()?.children ?? []).map((el) => el.textContent);
// 流れ（本体 #1247）：コーチごとに共通のステップ節が1組あり、プラン別の節・プラン名の小見出しは無い。
const unifiedStepsJa = ["動画と質問を送る", "コーチに届く", "48時間以内に回答"];
const unifiedStepsEn = ["Send your video and question", "It reaches your coach", "Reply within 48 hours"];
const steps = () => container.querySelector('[data-testid="featured-steps"]');
const expectUnifiedSteps = (texts: readonly string[] = unifiedStepsJa, scope: Element = container) => {
  const lists = scope.querySelectorAll('[data-testid="featured-steps"]');
  expect(lists).toHaveLength(1);
  expect(scope.querySelector('[data-testid="featured-premium-steps"]')).toBeNull();
  const items = Array.from(lists[0].querySelectorAll(":scope > li"));
  expect(items).toHaveLength(3);
  expect(items.map((li) => li.querySelector("span")?.textContent)).toEqual(["1", "2", "3"]);
  expect(items.map((li) => li.textContent)).toEqual(texts.map((text, i) => `${i + 1}${text}`));
  const section = lists[0].closest("section");
  expect(section?.querySelector("h2, h3, h4")).toBeNull();
  for (const plan of ["スタンダード", "プレミアム", "Standard", "Premium"]) expect(section?.textContent).not.toContain(plan);
};
const cta = () => container.querySelector('[data-testid="featured-cta"]');
const faqSection = () => container.querySelector('section[aria-labelledby="featured-faq"]');
const before = (a: Element | null | undefined, b: Element | null | undefined) => Boolean(a && b && a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING);
// プロフィールのヘッダー行（写真＋右列）と右列（本体 #1238）。
const header = () => about()?.querySelector('[data-testid="featured-profile-header"]');
const side = () => about()?.querySelector('[data-testid="featured-profile-side"]');
const chipTexts = (label: string) => Array.from(about()?.querySelectorAll(`ul[aria-label="${label}"] li`) ?? []).map((li) => li.textContent);
// 記録（または「現役コーチ」）のブロック（本体 #1404 補足1：ピルの列をやめ、Trophy＋太字の1ブロックにした）。
const recordBlock = (scope: Element | null | undefined = about()) => scope?.querySelector('[data-testid="coach-record"]');
const recordText = (scope: Element | null | undefined = about()) => recordBlock(scope)?.textContent ?? null;

it.each([
  { country: "JP", price: "1,000円", alternatePrice: "$8.50" },
  { country: "US", price: "$8.50（税別）", alternatePrice: "1,000円" },
])("申告居住国 $country の価格と適用日を表示する", async ({ country, price, alternatePrice }) => {
  auth.token = "test-residence-token";
  apiFetch.mockImplementation(async (path: string) => {
    if (path === "/v1/me/residence") return { country };
    return {
      ...coach,
      prices: {
        standard: {
          JP: { currency: "JPY", amount_minor: 1000, available: true },
          US: { currency: "USD", amount_minor: 850, available: true, rate_month: "2026-12", rate_effective_at: "2026-12-01T00:00:00Z" },
        },
      },
    };
  });
  await render();
  expect(cta()?.textContent).toContain(price);
  expect(cta()?.textContent).not.toContain(alternatePrice);
  if (country === "US") {
    expect(cta()?.textContent).toContain("2026-12の月次レート");
    expect(cta()?.textContent).toContain("成立済みの注文の価格は変わりません。");
    auth.token = null;
    await render();
    expect(cta()?.textContent).toContain("1,000円");
    expect(cta()?.textContent).not.toContain("$8.50");
  } else {
    expect(cta()?.textContent).not.toContain("成立済みの注文の価格は変わりません。");
  }
});

// [米国表示] 英語表示のドル表示：価格の表示通貨は申告居住国、未ログインの英語表示は API の米国見積もり（ドル・税別）。
// 申込みの国・リンク先・請求は変えない（表示だけ）。
describe("英語表示のコーチ価格の通貨", () => {
  // 申請通貨 USD のコーチ（Cameron 相当：Standard $100／Premium $300。円は月次レートで換算した ¥16,000／¥48,000）。
  const usdCoach = {
    ...coach,
    prices: {
      standard: { JP: { currency: "JPY", amount_minor: 16000, available: true }, US: { currency: "USD", amount_minor: 10000, available: true } },
      premium: { JP: { currency: "JPY", amount_minor: 48000, available: true }, US: { currency: "USD", amount_minor: 30000, available: true } },
    },
  };
  // 申請通貨 JPY のコーチ（松尾相当：¥1,500／¥4,500）。ドルは API の米国見積もり（月次レート・刻みの丸め済み）をそのまま出す。
  const jpyCoach = {
    ...coach,
    prices: {
      standard: { JP: { currency: "JPY", amount_minor: 1500, available: true }, US: { currency: "USD", amount_minor: 1000, available: true, rate_month: "2026-12", rate_effective_at: "2026-12-01T00:00:00Z" } },
      premium: { JP: { currency: "JPY", amount_minor: 4500, available: true }, US: { currency: "USD", amount_minor: 2900, available: true, rate_month: "2026-12", rate_effective_at: "2026-12-01T00:00:00Z" } },
    },
  };
  const ctaTexts = () => Array.from(cta()?.querySelectorAll("a") ?? []).map((a) => a.textContent);
  const ctaHrefs = () => Array.from(cta()?.querySelectorAll("a") ?? []).map((a) => a.getAttribute("href"));
  const english = () => { installEnglish(en); setActiveLocale("en"); };
  const serve = (coachBody: object, residence?: { country: string } | Promise<never>) => {
    apiFetch.mockImplementation(async (path: string) => {
      if (path === "/v1/me/residence") return residence;
      if (path === "/v1/coaches/2f6d0a8e-1111-4c2b-9a7e-3c332627b25f") return { ...coachBody };
      throw new Error(`unexpected ${path}`);
    });
  };

  it("未ログイン＋英語表示では、申請通貨 USD のコーチを申請額そのままのドル（Standard $100／Premium $300、税別）で出し、円は出さない", async () => {
    english();
    serve(usdCoach);
    await render();
    expect(ctaTexts()).toEqual(["Standard $100.00 + tax", "Premium $300.00 + tax"]);
    expect(cta()?.textContent).not.toContain("¥");
    // 価格の注記ボックスは出さない（運営者指示 2026-12-22。税別は価格ラベルの「+ tax」で伝わる）。
    expect(container.textContent).not.toContain("Prices shown in yen");
    expect(container.textContent).not.toContain("Prices in U.S. dollars");
    // 申込みのリンク先は変えない（表示だけの変更）。
    expect(ctaHrefs()[0]).toBe(`/coaching/new?coach=${coach.id}&pay=card`);
  });

  it("未ログイン＋英語表示の申請通貨 JPY のコーチは、米国居住者の画面・米国の申込みと同じ API の米国見積もりのドル額を出す", async () => {
    english();
    serve(jpyCoach);
    await render();
    const guest = ctaTexts();
    expect(guest).toEqual(["Standard $10.00 + tax", "Premium $29.00 + tax"]);
    expect(cta()?.textContent).toContain("2026-12 monthly exchange rates");
    await act(async () => root.unmount());
    root = createRoot(container);
    auth.token = "us-token";
    serve(jpyCoach, { country: "US" });
    await render();
    expect(ctaTexts()).toEqual(guest);
  });

  it("米国居住申告アカウントは英語表示でドル（税別）", async () => {
    english();
    auth.token = "us-token";
    serve(usdCoach, { country: "US" });
    await render();
    expect(ctaTexts()).toEqual(["Standard $100.00 + tax", "Premium $300.00 + tax"]);
  });

  it("日本居住申告アカウントは英語表示でも従来どおり円（税込）", async () => {
    english();
    auth.token = "jp-token";
    serve(usdCoach, { country: "JP" });
    await render();
    expect(ctaTexts()[0]).toContain("¥16,000");
    expect(ctaTexts()[1]).toContain("¥48,000");
    expect(cta()?.textContent).not.toContain("$");
  });

  it("ログイン中で居住国の取得が済むまでは、英語表示でもドルに切り替えず円のまま", async () => {
    english();
    auth.token = "pending-token";
    serve(usdCoach, new Promise<never>(() => {}));
    await render();
    expect(ctaTexts()[0]).toContain("¥16,000");
    expect(cta()?.textContent).not.toContain("$");
  });

  it("未ログインでも日本語表示は従来どおり円（税込）", async () => {
    serve(usdCoach);
    await render();
    expect(ctaTexts()).toEqual(["スタンダード 16,000円（税込）", "プレミアム 48,000円（税込）"]);
  });

  it("未ログイン＋英語表示でも、米国見積もりが無いコーチ（旧 API）は従来の表示に倒す", async () => {
    english();
    serve({ ...coach, review_price_yen: 1600 });
    await render();
    expect(ctaTexts()[0]).not.toContain("+ tax");
  });
});

it("見出し文 → コーチのプロフィール（顔写真・種目チップ・記録チップ）→ 固定 CTA（¥1,000（税込）、特集コーチ指名で依頼へ）の順に出し、受付中で価格のあるコーチがいるので紹介バナーを見出し文の上に出す（本体 #1601、3,000円条件は 2026-12-19 運営者決定で廃止）", async () => {
  await render();
  expect(apiFetch.mock.calls.map(([path]) => path)).toEqual(["/v1/coaches/2f6d0a8e-1111-4c2b-9a7e-3c332627b25f"]);
  // ヒーロー（コーチの紹介）と旧キャッチコピーは出さず、見出し文を h1 にする（#1710）。
  expect(container.querySelector('section[aria-label="コーチの紹介"]')).toBeNull();
  expect(container.querySelectorAll("h1")).toHaveLength(1);
  expect(container.querySelector("h1")).toBe(lead());
  expect(lead()?.textContent).toBe("フォームや練習内容を診断してもらおう！");
  expect(container.textContent).not.toContain("スタートとフォームの悩みを、動画1本で。");
  // T2'：顔写真（丸型の CoachAvatar 112px）と種目・記録のチップはプロフィール節の中（種目は種目ごとに1チップ、記録は下段の別列。本体 #1238）。
  const photo = about()?.querySelector("img");
  expect(photo?.getAttribute("src")).toBe(coach.photo_url);
  expect(photo?.getAttribute("alt")).toBe("テスト太郎の顔写真");
  expect(photo?.className).toContain("rounded-full");
  expect(photo?.getAttribute("style")).toContain("width: 112px");
  expect(container.querySelector(".aspect-\\[4\\/5\\]")).toBeNull();
  expect(container.querySelectorAll("img")).toHaveLength(1);
  expect(recordText()).toBe("100m 10.76／400m 47.54");
  expect(chipTexts("担当種目")).toEqual(["100m", "200m", "400m"]);
  expect(about()?.querySelector("h2")?.textContent).toBe("🇯🇵 テスト太郎");
  expect(about()?.textContent).toContain("一緒に速くなりましょう。");
  expect(about()?.textContent).toContain("福岡のスプリントコーチ");
  expect(about()?.querySelector('a[href="https://www.instagram.com/example_account/"]')).not.toBeNull();
  expectUnifiedSteps();
  expect(steps()?.closest("section")?.getAttribute("aria-label")).toBe("添削の流れ");
  // プラン別の旧ステップ文言は出さない（本体 #1247）。
  for (const text of [
    "動画を1本送るだけ", "コーチが動画を見て回答",
    "テーマごとに動画を送るだけ（最大5本まで）", "コーチがまとめて見て診断", "24時間以内に回答とまとめを返却",
  ]) {
    expect(container.textContent).not.toContain(text);
  }
  for (const text of unifiedStepsJa) expect(container.textContent).toContain(text);
  // 特集ページの48時間説明段落は置かない（#1868、運営者決定2026-12-15）。開示はFAQ・申込画面・購入確認・規約・特商法側に残る。
  expect(container.textContent).not.toContain("決済確認後48時間以内に返却します");
  expect(container.textContent).not.toContain("48時間の起算は");
  expect(container.textContent).not.toContain("医療上の診断ではありません");
  expect(container.textContent).not.toContain("どんな添削が返ってくるか");
  expect(container.querySelector('article[aria-label="回答の見本"]')).toBeNull();
  expect(container.querySelector('[aria-labelledby="featured-sample"], #featured-sample')).toBeNull();
  expect(container.textContent).not.toContain("回答の見本");
  // T1（本体 #1054）：切り替えは出さず、その位置に見出し文を出す。並び：見出し文 → プロフィール → 固定 CTA。
  // 本体 #1601：受付中で標準¥1,000のコーチがいれば、25%OFFクーポン（最低利用額なし）を使えるのでバナーを出す（3,000円条件は 2026-12-19 に廃止）。
  const banner = container.querySelector('a[href="/referral"]');
  expect(banner).not.toBeNull();
  expect(before(banner, lead())).toBe(true);
  expect(container.querySelector('[role="group"][aria-label="コーチの一覧を切り替える"]')).toBeNull();
  expect(lead()?.textContent).toBe("フォームや練習内容を診断してもらおう！");
  expect(before(lead(), about())).toBe(true);
  expect(before(about(), cta())).toBe(true);
  // 本体 #1247：プロフィール → 流れ → 固定 CTA（得られるものとの前後は featured-coach-offer.test.tsx T2 が正本）。
  expect(before(about(), steps())).toBe(true);
  expect(before(steps(), cta())).toBe(true);
  expect(container.textContent).not.toContain("プレミアムは準備中です");
  // T3（本体 #1054）：よくある質問は見出しも質問も出さない。
  expect(faqSection()).toBeNull();
  expect(container.querySelector("details")).toBeNull();
  for (const text of ["よくある質問", "返却までどのくらいかかりますか？", "どんな動画を送ればいいですか？", "受付が止まっているときはどうなりますか？"]) {
    expect(container.textContent).not.toContain(text);
  }
  expect(container.querySelector('a[href="/player"][aria-label="選手"]')).not.toBeNull();
  expect(container.querySelector('a[href="/coach"][aria-label="コーチ"]')).not.toBeNull();
  // 継続プランの文言を出さない。
  expect(container.textContent).not.toContain("継続プランは準備中です");
  expect(link("継続プランを見る")).toBeUndefined();
  // 価格のないコーチ（premium_price_yen なし）はスタンダードの1ボタンだけ。
  expect(cta()?.querySelectorAll("a")).toHaveLength(1);
  const requestLink = link("スタンダード ¥1,000（税込）");
  expect(requestLink?.getAttribute("href")).toBe("/coaching/new?coach=2f6d0a8e-1111-4c2b-9a7e-3c332627b25f&pay=card");
  expect(requestLink?.className).toContain("bg-[#EF442D]");
  expect(requestLink?.className).not.toContain("bg-blue-600");
  // チケット制度は廃止済み（本体 #1909）。購入の入口は出さない。
  expect(link("チケットを買う")).toBeUndefined();
  expect(container.querySelector('a[href^="/me/coaching/tickets"]')).toBeNull();
  // 一覧の部品（種目チップの絞り込み）は出さない。
  expect(container.querySelector('[role="radiogroup"]')).toBeNull();
});

// 本体 #1274：見出し文は枠なし（app-card・p-4 なし）で、左に詰めず行の左・間・右を均等に空ける（justify-evenly、12/05 運営者指示）。改行は2行に固定する。
// アイコン2つは見出しの外・行の中で 56px（size-14・アイコン size-7）。紹介バナーとの間は行の -mt-2 で 24px → 16px に詰める。
it("見出し文は枠なしで「フォームや練習内容を／診断してもらおう！」の2行に固定し、56px の円ボタンを右に置き、上を詰める", async () => {
  await render();
  const el = lead();
  // A2：枠なし。app-card・p-4・border を付けない。幅は内容にフィットさせるので flex-1 は付けない。
  const classes = (el?.className ?? "").split(/\s+/);
  // 本体 #1415：文字は 20px（text-xl）。16px（text-base）・18px（text-lg）・任意値・行間の個別指定は使わない。
  expect(classes).toEqual(expect.arrayContaining(["min-w-0", "text-xl", "font-bold"]));
  // 12/22 iPhone 幅点検：360px で「を」だけ3行目に落ちないよう、日本語は字間だけ詰める（文字は 20px のまま）。
  expect(classes).toContain("tracking-tight");
  for (const c of ["text-base", "text-lg", "text-2xl"]) expect(classes).not.toContain(c);
  expect(classes.filter((c) => /^text-\[|^leading-/.test(c))).toEqual([]);
  expect(classes).not.toContain("flex-1");
  expect(classes).not.toContain("app-card");
  expect(classes).not.toContain("p-4");
  expect(classes).not.toContain("border");
  // E1 (i)(ii)：固定幅・最小幅の指定は無い（min-w-0 だけ）。狭幅では見出しが縮んで内側で折り返す。
  expect(classes.filter((c) => /^(w-|min-w-(?!0$)|basis-|shrink-0$)/.test(c))).toEqual([]);
  expect(el?.getAttribute("style")).toBeNull();
  // A3：行は flex・items-center・justify-evenly・gap-2・-mt-2 で、justify-between は付けない。
  const row = el?.parentElement;
  const rowClasses = row?.className.split(/\s+/) ?? [];
  expect(rowClasses).toEqual(expect.arrayContaining(["flex", "items-center", "justify-evenly", "gap-2", "-mt-2"]));
  expect(rowClasses).not.toContain("justify-between");
  // D1：コンテナは space-y-6 のまま（下の間隔 24px を保つ）。上の間隔だけ行の -mt-2 で 16px にする。
  expect(row?.parentElement?.className.split(/\s+/)).toContain("space-y-6");
  // 選手・コーチの2リンクは見出しの子孫ではなく、行の中の兄弟側にある。
  const player = container.querySelector('a[href="/player"][aria-label="選手"]');
  const coachLink = container.querySelector('a[href="/coach"][aria-label="コーチ"]');
  for (const a of [player, coachLink]) {
    expect(a).not.toBeNull();
    expect(el?.contains(a ?? null)).toBe(false);
    expect(row?.contains(a ?? null)).toBe(true);
    // C1・E1 (iii)：特集ページの円は 56px（size-14）、アイコンは 28px（size-7）。コーチ一覧の 44px（size-11）とは別。
    const circle = (a?.className ?? "").split(/\s+/);
    expect(circle).toContain("size-14");
    expect(circle).not.toContain("size-12");
    expect(circle).not.toContain("size-11");
    const icon = a?.querySelector("svg")?.getAttribute("class")?.split(/\s+/) ?? [];
    expect(icon).toContain("size-7");
    expect(icon).not.toContain("size-6");
    expect(icon).not.toContain("size-5");
  }
  // B1：子要素は block の2行で、上から「フォームや練習内容を」「診断してもらおう！」。
  expect(leadLines()).toEqual(["フォームや練習内容を", "診断してもらおう！"]);
  for (const line of Array.from(el?.children ?? [])) expect(line.className.split(/\s+/)).toContain("block");
  // B2：2行を連結した全文は現行と同一。
  expect(el?.textContent).toBe("フォームや練習内容を診断してもらおう！");
  // 本体 #1415 T4：見出しの大きさ変更にステップ番号（1・2・3）を巻き込まない。番号は text-base のまま。
  const stepNumbers = Array.from(steps()?.querySelectorAll(":scope > li > span:first-child") ?? []);
  expect(stepNumbers.map((n) => n.textContent)).toEqual(["1", "2", "3"]);
  // 12/22 iPhone 幅点検：日本語は文節ごとの inline-block で、語の途中では折れない。
  const phrases = Array.from(steps()?.querySelectorAll(":scope > li > span.inline-block") ?? []).map((n) => n.textContent);
  expect(phrases).toEqual(["動画と質問を", "送る", "コーチに", "届く", "48時間以内に", "回答"]);
  for (const n of stepNumbers) expect(n.className.split(/\s+/)).toContain("text-base");
});

it("ルートに -mt-2 を足し、紹介バナーから下全部を 8px 上げる（要素同士の間隔は不変）（本体 #1506 T1）", async () => {
  await render();
  const row = lead()?.parentElement;
  const root = row?.parentElement;
  const rootClasses = root?.className.split(/\s+/) ?? [];
  expect(rootClasses).toEqual(expect.arrayContaining(["mx-auto", "-mt-2", "max-w-md", "space-y-6"]));
  // 直下の FAQ が固定 CTA 分の余白を持つので、ここに pb-32 を付けると空白が残る（運営者指示 2026-12-13）。
  expect(rootClasses).not.toContain("pb-32");
  // 本体 #1601：受付中で価格のあるコーチがいるので紹介バナーが先頭に出て、見出し行はその後（3,000円条件は 2026-12-19 に廃止）。
  const banner = root?.querySelector('a[href="/referral"]') ?? null;
  expect(banner).not.toBeNull();
  expect(root?.firstElementChild?.contains(banner)).toBe(true);
  expect(before(banner, row ?? null)).toBe(true);
  // 見出し行は現行形（-mt-2 でバナー→見出し 16px）のまま。
  expect(row?.className).toBe("flex items-center justify-evenly gap-2 -mt-2");
});

it("写真が未登録でも、プロフィールの左に頭文字の丸アバターを出す", async () => {
  apiFetch.mockImplementation(async () => ({ ...coach, photo_url: "" }));
  await render();
  expect(container.querySelector("img")).toBeNull();
  const initial = about()?.querySelector("span.rounded-full");
  expect(initial?.textContent).toBe("テ");
  expect(initial?.getAttribute("style")).toContain("width: 112px");
  expect(chipTexts("担当種目")).toEqual(["100m", "200m", "400m"]);
  // 頭文字の丸もヘッダー行の左列（名前の右列より前）に置く（本体 #1238）。
  expect(initial?.parentElement).toBe(header());
  expect(before(initial, about()?.querySelector("h2"))).toBe(true);
});

// T1（本体 #1054）：?tab=premium・?tab=support で開いても内容は切り替わらず、同じ特集ページを出す。
for (const search of ["tab=premium", "tab=support"]) {
  it(`?${search} で開いても切り替えずに同じ特集ページを出す`, async () => {
    nav.search = search;
    await render();
    expect(container.querySelector('[role="group"]')).toBeNull();
    expect(lead()?.textContent).toBe("フォームや練習内容を診断してもらおう！");
    expect(container.textContent).not.toContain("プレミアムは準備中です");
    expect(container.textContent).not.toContain("継続プラン");
    expect(about()).not.toBeNull();
    expectUnifiedSteps();
    expect(cta()).not.toBeNull();
    expect(link("スタンダード ¥1,000（税込）")).not.toBeUndefined();
    expect(apiFetch.mock.calls.map(([path]) => path)).toEqual(["/v1/coaches/2f6d0a8e-1111-4c2b-9a7e-3c332627b25f"]);
  });
}

const premiumHref = "/coaching/new?plan=premium&coach=2f6d0a8e-1111-4c2b-9a7e-3c332627b25f&pay=card";

// T4（本体 #1054）
it("プレミアム価格のあるコーチは、固定 CTA に左スタンダード・右プレミアムの2ボタンを横並びで出す（API の有効価格・遷移先）", async () => {
  apiFetch.mockImplementation(async () => ({ ...coach, review_price_yen: 1200, premium_price_yen: 6000 }));
  await render();
  const buttons = [...(cta()?.querySelectorAll("a") ?? [])];
  expect(buttons.map((a) => a.textContent)).toEqual(["スタンダード ¥1,200（税込）", "プレミアム ¥6,000（税込）"]);
  expect(buttons.map((a) => a.getAttribute("href"))).toEqual(["/coaching/new?coach=2f6d0a8e-1111-4c2b-9a7e-3c332627b25f&pay=card", premiumHref]);
  expect(buttons[0].parentElement).toBe(buttons[1].parentElement);
  expect(buttons[0].parentElement?.className).toContain("flex gap-2");
  for (const a of buttons) {
    expect(a.className).toContain("flex-1");
    expect(a.hasAttribute("data-pending-link")).toBe(true);
    expect(a.hasAttribute("data-screen-loader")).toBe(true);
  }
  expect(container.textContent).not.toContain("¥1,000");
});

it("プレミアム価格が null のコーチは、プレミアムボタンを出さずスタンダードだけを全幅で出す", async () => {
  apiFetch.mockImplementation(async () => ({ ...coach, premium_price_yen: null }));
  await render();
  const buttons = [...(cta()?.querySelectorAll("a") ?? [])];
  expect(buttons.map((a) => a.textContent)).toEqual(["スタンダード ¥1,000（税込）"]);
  expect(buttons[0].className).toContain("flex-1");
  expect(cta()?.textContent).not.toContain("プレミアム");
  expect(container.querySelector(`a[href="${premiumHref}"]`)).toBeNull();
});

it("プレミアムボタンをタップしても画面を開いている幕を出す", async () => {
  apiFetch.mockImplementation(async () => ({ ...coach, premium_price_yen: 6000 }));
  await act(async () => root.render(<><FeaturedCoachView coachIDs={["2f6d0a8e-1111-4c2b-9a7e-3c332627b25f"]} /><ScreenLoader /></>));
  await act(async () => { await Promise.resolve(); });
  const onNavigate = navigateHandlers.get(premiumHref);
  expect(onNavigate).toBeTypeOf("function");
  await act(async () => onNavigate?.());
  expect(container.querySelector(".screen-loader")?.className).not.toContain("hidden");
  expect(container.querySelector('[role="status"]')?.textContent).toBe("画面を開いています");
});

// T5（本体 #1054）
it("受付停止中は、スタンダード・プレミアムの両ボタンとも無効表示にする", async () => {
  apiFetch.mockImplementation(async () => ({ ...coach, on_duty: false, premium_price_yen: 6000 }));
  await render();
  expect(container.textContent).toContain("現在は受付を停止しています");
  expect(cta()?.querySelector("a")).toBeNull();
  const disabled = [...(cta()?.querySelectorAll('[aria-disabled="true"]') ?? [])];
  expect(disabled.map((el) => [el.tagName, el.textContent])).toEqual([["SPAN", "スタンダード ¥1,000（税込）"], ["SPAN", "プレミアム ¥6,000（税込）"]]);
  expect(cta()?.querySelector("[data-pending-link], [data-screen-loader]")).toBeNull();
});

// 本体 #1088：プレミアムの購入ボタンだけ黒×ゴールドの高級仕様。スタンダードは不変。
const standardCtaClassName = "flex min-h-11 flex-1 items-center justify-center rounded-md bg-[#EF442D] px-3 py-2 text-sm font-semibold text-pure-white transition active:scale-[0.98]";
// ボタン直下は1つの要素で、名称と価格を縦に並べる（価格は一段下）。その中に名称と価格の2要素。
const premiumParts = (a: Element | undefined) => {
  expect(a?.children).toHaveLength(1);
  expect(a?.firstElementChild?.tagName).toBe("SPAN");
  return [...(a?.firstElementChild?.children ?? [])].map((el) => [el.textContent, el.className]);
};

it("プレミアムボタンだけ黒グラデーション・金の枠・影にし、スタンダードは現行のままにする（本体 #1088 T1・T2・T4）", async () => {
  apiFetch.mockImplementation(async () => ({ ...coach, review_price_yen: 1200, premium_price_yen: 6000 }));
  await render();
  const [standard, premium] = [...(cta()?.querySelectorAll("a") ?? [])];
  expect(standard.className).toBe(standardCtaClassName);
  // 価格は名称の一段下に出し、金額の途中で折り返さない。
  expect(standard.children).toHaveLength(1);
  expect(standard.firstElementChild?.className).toBe("flex flex-col items-center leading-tight");
  expect(standard.innerHTML).toContain("whitespace-nowrap [word-break:keep-all]");
  expect(premium.className).not.toContain("bg-[#EF442D]");
  for (const cls of ["bg-[linear-gradient(135deg,#0D0D0D,#2B2B2B)]", "border", "border-[#C9A227]", "shadow-[inset_0_1px_0_rgba(255,215,120,0.45),0_2px_8px_rgba(0,0,0,0.35)]",
    "min-h-11", "flex-1", "rounded-md", "px-3", "text-sm", "font-semibold", "active:scale-[0.98]"]) {
    expect(premium.className.split(" ")).toContain(cls);
  }
  expect(premium.className).not.toMatch(/animate-/);
  expect([standard.getAttribute("href"), premium.getAttribute("href")]).toEqual([ctaHref, premiumHref]);
  for (const a of [standard, premium]) {
    expect(a.hasAttribute("data-pending-link")).toBe(true);
    expect(a.hasAttribute("data-screen-loader")).toBe(true);
  }
});

it("プレミアムボタンは名称を金、価格を白の別要素で描き、全体の文字は従来どおり（本体 #1088 T3）", async () => {
  apiFetch.mockImplementation(async () => ({ ...coach, review_price_yen: 1200, premium_price_yen: 6000 }));
  await render();
  const premium = cta()?.querySelectorAll("a")[1];
  expect(premium?.textContent).toBe("プレミアム ¥6,000（税込）");
  expect(premium?.firstElementChild?.className).toBe("flex flex-col items-center leading-tight");
  expect(premiumParts(premium)).toEqual([["プレミアム", "whitespace-nowrap tracking-[0.06em] text-[#E8C766]"], ["¥6,000（税込）", "whitespace-nowrap [word-break:keep-all] text-pure-white"]]);
});

// 本体 #2198：英語表示の見出しは画面幅に合わせて 15px → 16px（375px 以上）→ 18px（400px 以上）→ 20px（440px 以上）にし、2行に収める。
// 文言・2行の block 構成・行のクラス・円ボタンは日本語と同じまま変えない。
it("英語表示の見出しは文言を変えずに 15px／375px 以上 16px／400px 以上 18px／440px 以上 20px にする（本体 #2198）", async () => {
  installEnglish(en);
  setActiveLocale("en");
  await render();
  const el = lead();
  const classes = (el?.className ?? "").split(/\s+/);
  expect(classes).toEqual(expect.arrayContaining(["min-w-0", "font-bold", "text-[15px]", "min-[375px]:text-base", "min-[400px]:text-lg", "min-[440px]:text-xl"]));
  expect(classes).not.toContain("text-xl");
  expect(classes).not.toContain("flex-1");
  expect(leadLines()).toEqual(["Get your form and training", "diagnosed!"]);
  const row = el?.parentElement;
  expect(row?.className.split(/\s+/)).toEqual(expect.arrayContaining(["flex", "items-center", "justify-evenly", "gap-2", "-mt-2"]));
  for (const href of ["/player", "/coach"]) {
    const a = row?.querySelector(`a[href="${href}"]`);
    expect(a?.className.split(/\s+/)).toContain("size-14");
  }
});

it("英語表示でもプレミアムボタンは名称 Premium を金、価格を白で描く（本体 #1088 T3）", async () => {
  installEnglish(en);
  setActiveLocale("en");
  apiFetch.mockImplementation(async () => ({ ...coach, premium_price_yen: 6000 }));
  await render();
  const premium = cta()?.querySelectorAll("a")[1];
  const parts = premiumParts(premium);
  expect(parts).toHaveLength(2);
  expect(parts[0]).toEqual(["Premium", "whitespace-nowrap tracking-[0.06em] text-[#E8C766]"]);
  expect(parts[1][1]).toBe("whitespace-nowrap [word-break:keep-all] text-pure-white");
  expect(premium?.textContent).toBe(`Premium ${parts[1][0]}`);
});

it("プレミアム価格がないコーチはスタンダード1つだけを全幅で、現行の見た目のまま出す（本体 #1088 T5）", async () => {
  apiFetch.mockImplementation(async () => ({ ...coach, premium_price_yen: null }));
  await render();
  const buttons = [...(cta()?.querySelectorAll("a") ?? [])];
  expect(buttons).toHaveLength(1);
  expect(buttons[0].className).toBe(standardCtaClassName);
  expect(cta()?.innerHTML).not.toContain("#C9A227");
});

it("受付停止中のプレミアムは黒系背景と薄い金の枠で区別し、文字は灰色のまま色分けしない（本体 #1088 T6）", async () => {
  apiFetch.mockImplementation(async () => ({ ...coach, on_duty: false, premium_price_yen: 6000 }));
  await render();
  const [standard, premium] = [...(cta()?.querySelectorAll('[aria-disabled="true"]') ?? [])];
  expect([standard.tagName, premium.tagName]).toEqual(["SPAN", "SPAN"]);
  expect(standard.className).toBe("flex min-h-11 flex-1 cursor-not-allowed items-center justify-center rounded-md bg-white/10 px-3 py-2 text-sm font-semibold text-slate-400");
  expect(premium.textContent).toBe("プレミアム ¥6,000（税込）");
  // 停止中も価格は名称の一段下に折り返さず出す。色分けはしない。
  expect(premium.children).toHaveLength(1);
  expect(premium.firstElementChild?.className).toBe("flex flex-col items-center leading-tight");
  expect(premium.innerHTML).toContain("whitespace-nowrap [word-break:keep-all]");
  for (const cls of ["bg-[linear-gradient(135deg,#0D0D0D,#2B2B2B)]", "border", "border-[#C9A227]/40", "text-slate-400", "cursor-not-allowed"]) {
    expect(premium.className.split(" ")).toContain(cls);
  }
  expect(premium.className).not.toContain("bg-white/10");
});

it("受付停止中は、CTA を停止表示にし、依頼へ進めない", async () => {
  apiFetch.mockImplementation(async () => ({ ...coach, on_duty: false }));
  await render();
  expect(container.textContent).toContain("現在は受付を停止しています");
  expect(link("スタンダード")).toBeUndefined();
  expect(container.querySelector('[aria-disabled="true"]')?.textContent).toBe("スタンダード ¥1,000（税込）");
  // T3（本体 #1041）：停止中の span はリンクにせず、移動中表示の属性も付けない。
  const disabled = cta()?.querySelector('[aria-disabled="true"]');
  expect(disabled?.tagName).toBe("SPAN");
  expect(cta()?.querySelector("a")).toBeNull();
  expect(disabled?.hasAttribute("data-pending-link")).toBe(false);
  expect(disabled?.hasAttribute("data-screen-loader")).toBe(false);
  expect(cta()?.querySelector("[data-pending-link], [data-screen-loader]")).toBeNull();
});

const ctaHref = "/coaching/new?coach=2f6d0a8e-1111-4c2b-9a7e-3c332627b25f&pay=card";

it("固定 CTA の価格は特集コーチのいま有効な価格（API の応答）に追随する（本体 #1052 T10）", async () => {
  apiFetch.mockImplementation(async () => ({ ...coach, review_price_yen: 2500 }));
  await render();
  expect(cta()?.querySelector("a")?.textContent).toBe("スタンダード ¥2,500（税込）");
  expect(container.textContent).not.toContain("¥1,000");
});

it("受付中の固定 CTA は、href・色はそのままで、移動中表示の属性を持つ（本体 #1041 T1）", async () => {
  await render();
  const a = cta()?.querySelector("a");
  expect(a?.hasAttribute("data-pending-link")).toBe(true);
  expect(a?.hasAttribute("data-screen-loader")).toBe(true);
  expect(a?.getAttribute("href")).toBe(ctaHref);
  expect(a?.textContent).toBe("スタンダード ¥1,000（税込）");
  expect(a?.className).toBe("flex min-h-11 flex-1 items-center justify-center rounded-md bg-[#EF442D] px-3 py-2 text-sm font-semibold text-pure-white transition active:scale-[0.98]");
  expect(a?.hasAttribute("prefetch")).toBe(false);
});

it("受付中の固定 CTA をタップすると画面を開いている幕を出し、解除で消える（本体 #1041 T2）", async () => {
  await act(async () => root.render(<><FeaturedCoachView coachIDs={["2f6d0a8e-1111-4c2b-9a7e-3c332627b25f"]} /><ScreenLoader /></>));
  await act(async () => { await Promise.resolve(); });
  const loader = () => container.querySelector(".screen-loader");
  expect(loader()?.className).toContain("hidden");
  expect(container.querySelector('[role="status"]')).toBeNull();
  const onNavigate = navigateHandlers.get(ctaHref);
  expect(onNavigate).toBeTypeOf("function");
  await act(async () => onNavigate?.());
  expect(loader()?.className).toContain("flex");
  expect(loader()?.className).not.toContain("hidden");
  expect(container.querySelector('[role="status"]')?.textContent).toBe("画面を開いています");
  await act(async () => clearLinkPending());
  expect(loader()?.className).toContain("hidden");
  expect(container.querySelector('[role="status"]')).toBeNull();
});

it("「チケットを買う」の入口は出さない（本体 #1909）", async () => {
  auth.token = "tok";
  apiFetch.mockImplementation(async () => ({ ...coach }));
  await render();
  expect(link("チケットを買う")).toBeUndefined();
  expect(container.textContent).not.toContain("チケット");
});

it("特集コーチが非公開なら、ほかのコーチを出さずに非公開と表示する", async () => {
  const { ApiRequestError } = await import("@/lib/api");
  apiFetch.mockImplementation(async () => { throw new ApiRequestError(404, { error: { code: "coach_not_public", message: "x" } }); });
  await render();
  expect(container.textContent).toContain("このコーチは現在公開されていません。");
});

it("英語表示では固定文を英語で出す", async () => {
  installEnglish(en);
  setActiveLocale("en");
  apiFetch.mockImplementation(async () => ({ ...coach, premium_price_yen: 6000 }));
  await render();
  // 英語表示の価格は固定レート ¥160=$1 のドルだけ（本体 #1085 T2）。¥1,000 → $6.25、¥6,000 → $37.50。
  expect(link("Standard $6.25 (tax included)")?.getAttribute("href")).toBe("/coaching/new?coach=2f6d0a8e-1111-4c2b-9a7e-3c332627b25f&pay=card");
  expect(link("Premium $37.50 (tax included)")?.getAttribute("href")).toBe(premiumHref);
  expect(cta()?.textContent).not.toContain("¥");
  // 本体 #1239 D1：見出しは2行のブロックに分けたので、行ごとに断言する（ブロックの連結では単語間の空白が入らない）。
  expect(leadLines()).toEqual(["Get your form and training", "diagnosed!"]);
  expectUnifiedSteps(unifiedStepsEn);
  for (const text of [
    "Just send one video", "The coach reviews it and replies",
    "Just send videos grouped by theme (up to 5)", "The coach reviews them all and diagnoses", "Answers and a summary returned within 24 hours",
  ]) {
    expect(container.textContent).not.toContain(text);
  }
  expect(container.textContent).not.toContain("FAQ");
});

it("英語表示の受付停止中も、固定 CTA の2つの span はドルで出し、リンクにしない（本体 #1085 T2）", async () => {
  installEnglish(en);
  setActiveLocale("en");
  apiFetch.mockImplementation(async () => ({ ...coach, on_duty: false, premium_price_yen: 6000 }));
  await render();
  const disabled = [...(cta()?.querySelectorAll('[aria-disabled="true"]') ?? [])];
  expect(disabled.map((el) => [el.tagName, el.textContent])).toEqual([["SPAN", "Standard $6.25 (tax included)"], ["SPAN", "Premium $37.50 (tax included)"]]);
  expect(cta()?.querySelector("a")).toBeNull();
  expect(cta()?.textContent).not.toContain("¥");
});

// 特集コーチの横スライド。プロフィール・流れ・得られるものが一体で切り替わり、固定 CTA は表示中のコーチに連動する。
const second = {
  ...coach, id: "7c1e9b20-2222-4d3a-8b6f-5e4433221100", name: "テスト次郎", photo_url: "https://img.example/d.jpg",
  best_record: "200m 21.50", achievements: "大学の短距離コーチ", hitokoto: "一緒に走りましょう。", sns_urls: [], on_duty: false, review_price_yen: 1500,
};
const twoIDs = [coach.id, second.id];
const renderIDs = async (ids: string[]) => {
  await act(async () => root.render(<FeaturedCoachView coachIDs={ids} />));
  await act(async () => { await Promise.resolve(); });
};
const slides = () => [...container.querySelectorAll('[data-testid="featured-slide"]')];
const dots = () => [...container.querySelectorAll<HTMLButtonElement>('[data-testid="featured-dots"] button')];
const currentDot = () => dots().findIndex((dot) => dot.getAttribute("aria-current") === "true");
const visibleName = () => slides().find((slide) => slide.getAttribute("aria-hidden") !== "true")?.querySelector("h2")?.textContent;
const scroller = () => container.querySelector<HTMLDivElement>('[data-testid="featured-slides"] [role="region"]')!;
const swipeTo = async (index: number) => {
  const el = scroller();
  Object.defineProperty(el, "clientWidth", { configurable: true, value: 360 });
  el.scrollLeft = index * 360;
  await act(async () => { el.dispatchEvent(new Event("scroll")); });
};
const mockTwo = (secondResult: () => unknown) => apiFetch.mockImplementation(async (path: string) => {
  if (path === `/v1/coaches/${coach.id}`) return { ...coach };
  if (path === `/v1/coaches/${second.id}`) return secondResult();
  throw new Error(`unexpected ${path}`);
});

it("W1・W2・W6：特集2人では初期表示が1人目で、スワイプとドットでステップ節を含むスライドごと切り替わる", async () => {
  mockTwo(() => ({ ...second }));
  await renderIDs(twoIDs);
  expect(apiFetch.mock.calls.map(([path]) => path)).toEqual([`/v1/coaches/${coach.id}`, `/v1/coaches/${second.id}`]);
  expect(slides()).toHaveLength(2);
  expect(visibleName()).toBe("🇯🇵 テスト太郎");
  expect(dots()).toHaveLength(2);
  expect(dots().map((dot) => dot.getAttribute("aria-label"))).toEqual(["1人目のコーチを表示", "2人目のコーチを表示"]);
  expect(currentDot()).toBe(0);
  // 表示していないスライドは読み上げ・フォーカスから外す。
  expect(slides()[1].getAttribute("aria-hidden")).toBe("true");
  expect(slides()[1].hasAttribute("inert")).toBe(true);
  const expectSlideSections = () => {
    expect(container.querySelectorAll('[data-testid="featured-steps"]')).toHaveLength(2);
    for (const slide of slides()) {
      expectUnifiedSteps(unifiedStepsJa, slide);
      const [profile, flow, offer] = Array.from(slide.children);
      expect(profile?.querySelector('[data-testid="featured-profile-header"]')).toBeTruthy();
      expect(flow?.querySelector('[data-testid="featured-steps"]')).toBeTruthy();
      expect(offer?.getAttribute("data-testid")).toBe("featured-offer-items");
    }
  };
  expectSlideSections();
  expect(container.querySelectorAll('section[aria-labelledby="featured-faq"]')).toHaveLength(0);
  // ドットは写真（スライド）の上。
  expect(before(container.querySelector('[data-testid="featured-dots"]'), scroller())).toBe(true);
  expect(before(container.querySelector('[data-testid="featured-dots"]'), slides()[0].querySelector('span.rounded-full, img'))).toBe(true);
  // スワイプ（スクロールスナップ）で2人目へ。
  await swipeTo(1);
  expect(visibleName()).toBe("🇯🇵 テスト次郎");
  expect(currentDot()).toBe(1);
  expectSlideSections();
  // ドットのタップで1人目へ戻る。
  await act(async () => dots()[0].click());
  expect(visibleName()).toBe("🇯🇵 テスト太郎");
  expect(currentDot()).toBe(0);
  expectSlideSections();
  await act(async () => dots()[1].click());
  expect(currentDot()).toBe(1);
  // スライドで取り直さない。
  expect(apiFetch).toHaveBeenCalledTimes(2);
});

it("W3：固定 CTA の依頼リンク・価格と受付状態は表示中のコーチに従う", async () => {
  mockTwo(() => ({ ...second }));
  await renderIDs(twoIDs);
  expect(link("スタンダード ¥1,000（税込）")?.getAttribute("href")).toBe(`/coaching/new?coach=${coach.id}&pay=card`);
  expect(container.textContent).not.toContain("現在は受付を停止しています");
  await act(async () => dots()[1].click());
  // 2人目は受付停止中。価格は2人目のいま有効な価格（本体 #1052）。
  expect(link("スタンダード")).toBeUndefined();
  expect(cta()?.textContent).toContain("現在は受付を停止しています");
  expect(cta()?.querySelector('[aria-disabled="true"]')?.textContent).toBe("スタンダード ¥1,500（税込）");
  mockTwo(() => ({ ...second, on_duty: true }));
  await act(async () => root.unmount());
  root = createRoot(container);
  await renderIDs(twoIDs);
  await swipeTo(1);
  expect(link("スタンダード ¥1,500（税込）")?.getAttribute("href")).toBe(`/coaching/new?coach=${second.id}&pay=card`);
});

it("W4：特集1人ではスライドもドットも出さない（従来の表示と同じ）", async () => {
  await render();
  expect(container.querySelector('[data-testid="featured-slides"]')).toBeNull();
  expect(container.querySelector('[data-testid="featured-dots"]')).toBeNull();
  expect(container.querySelector('[role="region"]')).toBeNull();
  expect(about()?.querySelector("h2")?.textContent).toBe("🇯🇵 テスト太郎");
});

const arrow = (label: string) => container.querySelector<HTMLButtonElement>(`[data-testid="featured-slides"] button[aria-label="${label}"]`);
const prevArrow = () => arrow("前のコーチを表示");
const nextArrow = () => arrow("次のコーチを表示");

it("本体 #1389 T1：特集2人では前へ／次へボタンを出し、1人目では前へだけ押せない", async () => {
  mockTwo(() => ({ ...second }));
  await renderIDs(twoIDs);
  expect(prevArrow()).not.toBeNull();
  expect(nextArrow()).not.toBeNull();
  expect(prevArrow()?.type).toBe("button");
  expect(nextArrow()?.type).toBe("button");
  expect(prevArrow()?.disabled).toBe(true);
  expect(nextArrow()?.disabled).toBe(false);
  // ドット列の左に前へ、右に次へ（ドット列の外側）。
  const dotsRow = container.querySelector('[data-testid="featured-dots"]');
  expect(dotsRow?.contains(prevArrow())).toBe(false);
  expect(before(prevArrow(), dotsRow)).toBe(true);
  expect(before(dotsRow, nextArrow())).toBe(true);
  expect(dots()).toHaveLength(2);
});

it("本体 #1389 T2・T3：次へで2人目に切り替わり（ドット・CTA も連動）、前へで1人目に戻る", async () => {
  mockTwo(() => ({ ...second }));
  await renderIDs(twoIDs);
  expect(link("スタンダード ¥1,000（税込）")?.getAttribute("href")).toBe(`/coaching/new?coach=${coach.id}&pay=card`);
  await act(async () => nextArrow()!.click());
  expect(visibleName()).toBe("🇯🇵 テスト次郎");
  expect(currentDot()).toBe(1);
  expect(prevArrow()?.disabled).toBe(false);
  expect(nextArrow()?.disabled).toBe(true);
  // 2人目は受付停止中・¥1,500。固定 CTA は2人目に従う。
  expect(link("スタンダード")).toBeUndefined();
  expect(cta()?.querySelector('[aria-disabled="true"]')?.textContent).toBe("スタンダード ¥1,500（税込）");
  await act(async () => prevArrow()!.click());
  expect(visibleName()).toBe("🇯🇵 テスト太郎");
  expect(currentDot()).toBe(0);
  expect(prevArrow()?.disabled).toBe(true);
  expect(nextArrow()?.disabled).toBe(false);
  expect(link("スタンダード ¥1,000（税込）")?.getAttribute("href")).toBe(`/coaching/new?coach=${coach.id}&pay=card`);
  expect(apiFetch).toHaveBeenCalledTimes(2);
});

it("本体 #1389 T4：特集1人では前へ／次へボタンを出さない", async () => {
  await render();
  expect(container.querySelector('button[aria-label="前のコーチを表示"]')).toBeNull();
  expect(container.querySelector('button[aria-label="次のコーチを表示"]')).toBeNull();
});

it("本体 #1389 T5：前へ／次へボタンはスマホ幅で出さず PC 幅（md）だけに出す", async () => {
  mockTwo(() => ({ ...second }));
  await renderIDs(twoIDs);
  for (const button of [prevArrow(), nextArrow()]) {
    const classes = button?.className.split(/\s+/) ?? [];
    expect(classes).toContain("hidden");
    expect(classes).toContain("md:inline-flex");
    expect(button?.querySelector("svg")?.getAttribute("aria-hidden")).toBe("true");
  }
});

it("本体 #1389：英語表示では前へ／次へボタンのラベルを英語で出す", async () => {
  installEnglish(en);
  setActiveLocale("en");
  mockTwo(() => ({ ...second }));
  await renderIDs(twoIDs);
  expect(arrow("Show previous coach")).not.toBeNull();
  expect(arrow("Show next coach")).not.toBeNull();
});

it("W5：2人目が非公開（404）ならスライドから外し、1人だけの表示にする（エラーにしない）", async () => {
  const { ApiRequestError } = await import("@/lib/api");
  mockTwo(() => { throw new ApiRequestError(404, { error: { code: "coach_not_public", message: "x" } }); });
  await renderIDs(twoIDs);
  expect(container.querySelector('[role="alert"]')).toBeNull();
  expect(container.querySelector('[data-testid="featured-slides"]')).toBeNull();
  expect(container.querySelector('[data-testid="featured-dots"]')).toBeNull();
  expect(about()?.querySelector("h2")?.textContent).toBe("🇯🇵 テスト太郎");
  expect(link("スタンダード ¥1,000（税込）")?.getAttribute("href")).toBe(`/coaching/new?coach=${coach.id}&pay=card`);
});

it("1人目が非公開なら、取得できた2人目を先頭にする。通信エラーは従来のエラー表示", async () => {
  const { ApiRequestError } = await import("@/lib/api");
  apiFetch.mockImplementation(async (path: string) => {
    if (path === `/v1/coaches/${coach.id}`) throw new ApiRequestError(404, { error: { code: "coach_not_public", message: "x" } });
    return { ...second };
  });
  await renderIDs(twoIDs);
  expect(about()?.querySelector("h2")?.textContent).toBe("🇯🇵 テスト次郎");
  await act(async () => root.unmount());
  root = createRoot(container);
  mockTwo(() => { throw new Error("network"); });
  await renderIDs(twoIDs);
  expect(container.querySelector('[role="alert"]')?.textContent).toBe("読み込みに失敗しました");
});

it("W6：2人目を見たあとに開き直しても先頭から出し、表示位置を保存しない", async () => {
  const setItem = vi.spyOn(Storage.prototype, "setItem");
  mockTwo(() => ({ ...second }));
  await renderIDs(twoIDs);
  await act(async () => dots()[1].click());
  expect(currentDot()).toBe(1);
  await act(async () => root.unmount());
  root = createRoot(container);
  await renderIDs(twoIDs);
  expect(currentDot()).toBe(0);
  expect(visibleName()).toBe("🇯🇵 テスト太郎");
  expect(setItem).not.toHaveBeenCalled();
  setItem.mockRestore();
});

it("W8：スライドの文言は英語辞書にあり、英語表示で英語になる", async () => {
  installEnglish(en);
  setActiveLocale("en");
  mockTwo(() => ({ ...second }));
  await renderIDs(twoIDs);
  expect(scroller().getAttribute("aria-label")).toBe(en["コーチのプロフィール"]);
  expect(dots().map((dot) => dot.getAttribute("aria-label"))).toEqual(["Show coach 1", "Show coach 2"]);
});

// 本人確認の担い手（本体 #1155）。#1199 でチップと同じピル枠に変え、表示フラグがオンになるまで全員分出さない。
const identityPill = () => container.querySelector('[data-testid="coach-identity-verified"]');
const pillClasses = (el: Element | null | undefined) => (el?.getAttribute("class") ?? "").split(/\s+/);

it.each([
  ["未設定", undefined],
  ["\"0\"", "0"],
] as const)("フラグ%s：stripe・wise のどちらのコーチにも確認文言を出さない（DOM に文字列も無い）", async (_, env) => {
  for (const verifier of ["stripe", "wise"] as const) {
    flags.identityEnv = env;
    apiFetch.mockImplementation(async () => ({ ...coach, identity_verifier: verifier }));
    await render();
    expect(identityPill()).toBeNull();
    expect(container.innerHTML).not.toContain("本人確認");
    expect(container.innerHTML).not.toContain("Stripe による");
    expect(container.innerHTML).not.toContain("Wise による");
    await act(async () => root.unmount());
    root = createRoot(container);
  }
});

it.each([
  ["stripe", "Stripe による本人確認が完了しています"],
  ["wise", "Wise による本人確認が完了しています"],
] as const)("フラグ \"1\"：identity_verifier=%s のとき、右列の種目チップ列の直下に確認文言をピル枠で出す", async (verifier, text) => {
  flags.identityEnv = "1";
  apiFetch.mockImplementation(async () => ({ ...coach, identity_verifier: verifier }));
  await render();
  const pill = identityPill();
  expect(pill?.textContent).toBe(text);
  const chips = container.querySelector('ul[aria-label="担当種目"]');
  expect(chips?.nextElementSibling).toBe(pill);
  expect(pill?.parentElement).toBe(side());
  // 既存チップと同じピルの流儀（角丸・枠線・左右余白・文字の太さと大きさ）で、色だけ緑系。
  const chip = chips?.querySelector("li");
  for (const cls of ["rounded-full", "border", "px-2.5", "py-0.5", "text-xs", "font-semibold"]) {
    expect(pillClasses(chip)).toContain(cls);
    expect(pillClasses(pill)).toContain(cls);
  }
  expect(pillClasses(pill)).toEqual(expect.arrayContaining(["border-emerald-400/40", "bg-emerald-500/10", "text-emerald-300", "text-center", "max-w-full", "break-words"]));
  expect(container.textContent).not.toContain("本人確認済み：");
  expect(container.textContent).not.toContain("Instagram による");
});

it.each([["null", null], ["undefined", undefined]] as const)("フラグ \"1\" でも identity_verifier が %s のときは何も出さない", async (_, verifier) => {
  flags.identityEnv = "1";
  apiFetch.mockImplementation(async () => ({ ...coach, identity_verifier: verifier }));
  await render();
  expect(identityPill()).toBeNull();
  expect(container.textContent).not.toContain("本人確認");
});

it("英語表示：フラグ \"1\" では確認文言を既存の英訳で出し、未設定では出さない", async () => {
  installEnglish(en);
  setActiveLocale("en");
  flags.identityEnv = "1";
  apiFetch.mockImplementation(async () => ({ ...coach, identity_verifier: "wise" }));
  await render();
  expect(identityPill()?.textContent).toBe("Identity verification completed by Wise");
  await act(async () => root.unmount());
  root = createRoot(container);
  flags.identityEnv = undefined;
  await render();
  expect(identityPill()).toBeNull();
  expect(container.innerHTML).not.toContain("Identity verification");
});

// 国旗（本体 #1170 補足 S2）。名前行の h2（#1238 で国旗＋名前だけ）の先頭にだけ、一覧・詳細と同じ形の span で出す。
const aboutFlags = () => [...(about()?.querySelectorAll('[data-testid="coach-flag"]') ?? [])];
it("F1：特集コーチ（JP）の h2 の先頭に国旗を1つだけ出す（aria-hidden、中身は国旗＋半角スペース）", async () => {
  await render();
  expect(about()?.querySelector("h2")?.textContent).toBe("🇯🇵 テスト太郎");
  expect(aboutFlags()).toHaveLength(1);
  const flag = aboutFlags()[0];
  expect(flag.getAttribute("aria-hidden")).toBe("true");
  expect(flag.textContent).toBe("🇯🇵 ");
  expect(flag.parentElement?.tagName).toBe("H2");
  expect(flag.parentElement?.firstChild).toBe(flag);
  // h2 以外（チップ・本人確認行・固定 CTA）には付けない。
  expect(container.querySelectorAll('[data-testid="coach-flag"]')).toHaveLength(1);
  expect(cta()?.textContent).not.toContain("🇯🇵");
});

it("F2：JP 以外（US）の特集コーチはその国の国旗を出す", async () => {
  apiFetch.mockImplementation(async () => ({ ...coach, country_code: "US" }));
  await render();
  expect(about()?.querySelector("h2")?.textContent).toBe("🇺🇸 テスト太郎");
});

it("F3：国コードが空の特集コーチは国旗を出さず、h2 は名前だけ", async () => {
  apiFetch.mockImplementation(async () => ({ ...coach, country_code: "" }));
  await render();
  expect(container.querySelector('[role="alert"]')).toBeNull();
  expect(aboutFlags()).toHaveLength(0);
  expect(about()?.querySelector("h2")?.textContent).toBe("テスト太郎");
});

it("F4：名前が無い特集コーチでも国旗は h2 の先頭に出す（🇯🇵 名前なし）", async () => {
  apiFetch.mockImplementation(async () => ({ ...coach, name: null }));
  await render();
  expect(about()?.querySelector("h2")?.textContent).toBe("🇯🇵 名前なし");
});

it("F5：国の異なる2コーチのスライドでは、各スライドの h2 にそのコーチの国旗を出し、表示中の見出しも切り替わる", async () => {
  mockTwo(() => ({ ...second, country_code: "US" }));
  await renderIDs(twoIDs);
  expect(slides().map((slide) => slide.querySelector("h2")?.textContent)).toEqual(["🇯🇵 テスト太郎", "🇺🇸 テスト次郎"]);
  expect(slides().map((slide) => slide.querySelectorAll('[data-testid="coach-flag"]').length)).toEqual([1, 1]);
  expect(visibleName()).toBe("🇯🇵 テスト太郎");
  await swipeTo(1);
  expect(visibleName()).toBe("🇺🇸 テスト次郎");
  await act(async () => dots()[0].click());
  expect(visibleName()).toBe("🇯🇵 テスト太郎");
});

// 初期表示の1時間交代（本体 #1169）。並び替えは純関数 rotateFeaturedCoaches で、時刻（エポックミリ秒）を引数で受ける。
const third = {
  ...coach, id: "9a8b7c6d-3333-4e5f-a0b1-c2d3e4f50617", name: "テスト三郎", photo_url: "https://img.example/e.jpg",
  best_record: "400m 48.00", achievements: "高校の短距離コーチ", hitokoto: "楽しく走りましょう。", sns_urls: [], on_duty: true, review_price_yen: 2000,
};
const threeIDs = [coach.id, second.id, third.id];
const mockThree = (secondResult: () => unknown = () => ({ ...second })) => apiFetch.mockImplementation(async (path: string) => {
  if (path === `/v1/coaches/${coach.id}`) return { ...coach };
  if (path === `/v1/coaches/${second.id}`) return secondResult();
  if (path === `/v1/coaches/${third.id}`) return { ...third };
  throw new Error(`unexpected ${path}`);
});
const slideNames = () => slides().map((slide) => slide.querySelector("h2")?.textContent);
const remount = async () => { await act(async () => root.unmount()); root = createRoot(container); };

it("#1169 W1：2人なら offset 0 の時間帯は元の1人目、offset 1 の時間帯は元の2人目が初期表示で、固定 CTA も従う", async () => {
  mockTwo(() => ({ ...second, on_duty: true }));
  await renderIDs(twoIDs);
  expect(visibleName()).toBe("🇯🇵 テスト太郎");
  expect(currentDot()).toBe(0);
  expect(link("スタンダード ¥1,000（税込）")?.getAttribute("href")).toBe(`/coaching/new?coach=${coach.id}&pay=card`);
  await remount();
  now = offset1;
  await renderIDs(twoIDs);
  expect(slideNames()).toEqual(["🇯🇵 テスト次郎", "🇯🇵 テスト太郎"]);
  expect(visibleName()).toBe("🇯🇵 テスト次郎");
  expect(currentDot()).toBe(0);
  expect(link("スタンダード ¥1,500（税込）")?.getAttribute("href")).toBe(`/coaching/new?coach=${second.id}&pay=card`);
  expect(container.querySelector("#featured-about")?.textContent).toBe("🇯🇵 テスト次郎");
});

it("#1169 W2：3人の並びは offset 0／1／2 で [A,B,C]／[B,C,A]／[C,A,B]、3時間後に [A,B,C] へ戻る（純関数）", () => {
  const abc = ["A", "B", "C"];
  expect(rotateFeaturedCoaches(abc, offset0)).toEqual(["A", "B", "C"]);
  expect(rotateFeaturedCoaches(abc, offset1)).toEqual(["B", "C", "A"]);
  expect(rotateFeaturedCoaches(abc, offset2)).toEqual(["C", "A", "B"]);
  expect(rotateFeaturedCoaches(abc, offset3)).toEqual(["A", "B", "C"]);
  // 元の並びは変えない。
  expect(abc).toEqual(["A", "B", "C"]);
  // 2人は交互、1人・0人は時刻に依らずそのまま。
  expect(rotateFeaturedCoaches(["A", "B"], offset1)).toEqual(["B", "A"]);
  expect(rotateFeaturedCoaches(["A", "B"], offset2)).toEqual(["A", "B"]);
  expect(rotateFeaturedCoaches(["A"], offset1)).toEqual(["A"]);
  expect(rotateFeaturedCoaches([], offset1)).toEqual([]);
});

it.each([
  [offset0, ["テスト太郎", "テスト次郎", "テスト三郎"]],
  [offset1, ["テスト次郎", "テスト三郎", "テスト太郎"]],
  [offset2, ["テスト三郎", "テスト太郎", "テスト次郎"]],
  [offset3, ["テスト太郎", "テスト次郎", "テスト三郎"]],
])("#1169 W2：3人の表示順は時刻 %i で %j になる", async (time, names) => {
  now = time;
  mockThree();
  await renderIDs(threeIDs);
  expect(slideNames()).toEqual(names.map((name) => `🇯🇵 ${name}`));
  expect(visibleName()).toBe(`🇯🇵 ${names[0]}`);
  expect(dots()).toHaveLength(3);
  expect(currentDot()).toBe(0);
});

it("#1169 W3：15:59:59.999 JST と 16:00:00.000 JST の境界で切り替わる（純関数）", () => {
  expect(rotateFeaturedCoaches(["A", "B"], at("2026-12-04T06:59:59.999Z"))).toEqual(["A", "B"]);
  expect(rotateFeaturedCoaches(["A", "B"], at("2026-12-04T07:00:00.000Z"))).toEqual(["B", "A"]);
  expect(rotateFeaturedCoaches(["A", "B", "C"], at("2026-12-04T06:59:59.999Z"))).toEqual(["A", "B", "C"]);
  expect(rotateFeaturedCoaches(["A", "B", "C"], at("2026-12-04T07:00:00.000Z"))).toEqual(["B", "C", "A"]);
});

it("#1169 W4：表示したあとに時刻が次の時間帯へ進んでも、再描画・ドット操作・スワイプで並びは変わらない", async () => {
  mockThree();
  await renderIDs(threeIDs);
  const initial = slideNames();
  expect(initial[0]).toBe("🇯🇵 テスト太郎");
  now = offset1;
  await renderIDs(threeIDs);
  expect(slideNames()).toEqual(initial);
  await act(async () => dots()[2].click());
  expect(slideNames()).toEqual(initial);
  expect(visibleName()).toBe("🇯🇵 テスト三郎");
  await swipeTo(1);
  expect(slideNames()).toEqual(initial);
  expect(visibleName()).toBe("🇯🇵 テスト次郎");
  expect(apiFetch).toHaveBeenCalledTimes(3);
});

it("#1169 W5：404 で外したあとの表示可能な並びで回す（[A,B,C] で B が非公開なら [A,C] を2人で回し、offset 1 は C が初期表示）", async () => {
  const { ApiRequestError } = await import("@/lib/api");
  now = offset1;
  mockThree(() => { throw new ApiRequestError(404, { error: { code: "coach_not_public", message: "x" } }); });
  await renderIDs(threeIDs);
  expect(slideNames()).toEqual(["🇯🇵 テスト三郎", "🇯🇵 テスト太郎"]);
  expect(visibleName()).toBe("🇯🇵 テスト三郎");
  expect(dots()).toHaveLength(2);
  expect(link("スタンダード ¥2,000（税込）")?.getAttribute("href")).toBe(`/coaching/new?coach=${third.id}&pay=card`);
});

it.each([offset0, offset1, offset2])("#1169 W6：1人ならどの時間帯（%i）でも従来表示で、スライド・ドットを出さない", async (time) => {
  now = time;
  await render();
  expect(container.querySelector('[data-testid="featured-slides"]')).toBeNull();
  expect(container.querySelector('[data-testid="featured-dots"]')).toBeNull();
  expect(about()?.querySelector("h2")?.textContent).toBe("🇯🇵 テスト太郎");
  expect(link("スタンダード ¥1,000（税込）")?.getAttribute("href")).toBe(`/coaching/new?coach=${coach.id}&pay=card`);
});

it("#1169 W7：ドットは回した並びの順・件数で出て、2つ目のタップで回した並びの2人目に切り替わり CTA も従う", async () => {
  now = offset1;
  mockThree();
  await renderIDs(threeIDs);
  expect(dots()).toHaveLength(3);
  expect(currentDot()).toBe(0);
  expect(visibleName()).toBe("🇯🇵 テスト次郎");
  // 回した並び [B,C,A] の2人目は C。
  await act(async () => dots()[1].click());
  expect(currentDot()).toBe(1);
  expect(visibleName()).toBe("🇯🇵 テスト三郎");
  expect(link("スタンダード ¥2,000（税込）")?.getAttribute("href")).toBe(`/coaching/new?coach=${third.id}&pay=card`);
});

// 本体 #1191：記録ピルの表示モード（active_coach のとき記録の代わりに「現役コーチ」タグを出す）。
it("#1191 F1：active_coach のコーチは記録の位置に「現役コーチ」だけを出し、記録のタイムは出さない（#1404 で Trophy＋太字のブロックに）", async () => {
  apiFetch.mockImplementation(async (path: string) => {
    if (path === "/v1/coaches/2f6d0a8e-1111-4c2b-9a7e-3c332627b25f") return { ...coach, best_record_display: "active_coach" };
    throw new Error(`unexpected ${path}`);
  });
  await render();
  expect(recordText()).toBe("現役コーチ");
  expect(about()?.textContent).not.toContain("10.76");
  expect(about()?.textContent).not.toContain("47.54");
});

it("#1191 F2：active_coach で記録が空でもタグチップを出す", async () => {
  apiFetch.mockImplementation(async (path: string) => {
    if (path === "/v1/coaches/2f6d0a8e-1111-4c2b-9a7e-3c332627b25f") return { ...coach, best_record: "", best_record_display: "active_coach" };
    throw new Error(`unexpected ${path}`);
  });
  await render();
  expect(recordText()).toBe("現役コーチ");
});

it("#1191 F3：best_record モード（モード未定義を含む）では従来どおり記録を出し、タグは出さない", async () => {
  await render();
  expect(recordText()).toBe("100m 10.76／400m 47.54");
  expect(about()?.textContent).not.toContain("現役コーチ");
});

it("#1191 F4：英語表示ではタグが Active coach になる", async () => {
  installEnglish(en);
  setActiveLocale("en");
  apiFetch.mockImplementation(async (path: string) => {
    if (path === "/v1/coaches/2f6d0a8e-1111-4c2b-9a7e-3c332627b25f") return { ...coach, best_record_display: "active_coach" };
    throw new Error(`unexpected ${path}`);
  });
  await render();
  expect(recordText()).toBe("Active coach");
  expect(container.textContent).not.toContain("現役コーチ");
});

// 本体 #1183：ログイン中のコーチ本人が特集にいるときは、自分のスライドを初期表示にする（1時間交代より本人を優先）。
// 本人 ID は profile.id → session.user.id の順で取る。並びは取得完了と認証確定の両方が揃ってから1回だけ決める。
it("#1183 W1：本人を先頭へ循環回転させる（純関数）。本人なし・並びにいない・0人・1人では不変で、入力は変更しない", () => {
  const abc = [{ id: "A" }, { id: "B" }, { id: "C" }];
  expect(rotateFeaturedCoachesToSelf(abc, "B").map((c) => c.id)).toEqual(["B", "C", "A"]);
  expect(rotateFeaturedCoachesToSelf(abc, "C").map((c) => c.id)).toEqual(["C", "A", "B"]);
  expect(rotateFeaturedCoachesToSelf(abc, "A").map((c) => c.id)).toEqual(["A", "B", "C"]);
  expect(rotateFeaturedCoachesToSelf(abc, null).map((c) => c.id)).toEqual(["A", "B", "C"]);
  expect(rotateFeaturedCoachesToSelf(abc, "Z").map((c) => c.id)).toEqual(["A", "B", "C"]);
  expect(rotateFeaturedCoachesToSelf([], "A")).toEqual([]);
  expect(rotateFeaturedCoachesToSelf([{ id: "A" }], "A").map((c) => c.id)).toEqual(["A"]);
  // 入力の配列は変更しない。
  expect(abc.map((c) => c.id)).toEqual(["A", "B", "C"]);
});

it("#1183 W2：offset 1（交代だけなら2人目が先頭）でも、本人が1人目なら初期表示・見出し・CTA・ドットは本人になる", async () => {
  now = offset1;
  auth.profile = { id: coach.id };
  mockTwo(() => ({ ...second }));
  await renderIDs(twoIDs);
  expect(slideNames()).toEqual(["🇯🇵 テスト太郎", "🇯🇵 テスト次郎"]);
  expect(visibleName()).toBe("🇯🇵 テスト太郎");
  expect(container.querySelector("#featured-about")?.textContent).toBe("🇯🇵 テスト太郎");
  expect(currentDot()).toBe(0);
  expect(link("スタンダード ¥1,000（税込）")?.getAttribute("href")).toBe(`/coaching/new?coach=${coach.id}&pay=card`);
});

it("#1183 W3：offset 0（交代だけなら1人目が先頭）でも、本人が2人目なら初期表示は本人になる（本人 ID は session からも取る）", async () => {
  auth.session = { user: { id: second.id } };
  mockTwo(() => ({ ...second }));
  await renderIDs(twoIDs);
  expect(slideNames()).toEqual(["🇯🇵 テスト次郎", "🇯🇵 テスト太郎"]);
  expect(visibleName()).toBe("🇯🇵 テスト次郎");
  expect(container.querySelector("#featured-about")?.textContent).toBe("🇯🇵 テスト次郎");
  expect(currentDot()).toBe(0);
  // 2人目は受付停止中なので、固定 CTA も本人の停止表示（価格 ¥1,500 の span）になる。
  expect(cta()?.textContent).toContain("現在は受付を停止しています");
  expect(cta()?.querySelector('[aria-disabled="true"]')?.textContent).toBe("スタンダード ¥1,500（税込）");
});

it("#1183 W4：未ログイン・特集にいないログイン・本人が404で除外された場合は、交代だけの初期表示に戻る", async () => {
  now = offset1; // 交代だけなら [2人目, 1人目] で2人目が先頭。
  // (a) 未ログイン。
  mockTwo(() => ({ ...second }));
  await renderIDs(twoIDs);
  expect(visibleName()).toBe("🇯🇵 テスト次郎");
  await remount();
  // (b) ログイン中だが特集にいない ID（選手アカウント）。
  auth.profile = { id: "00000000-0000-4000-8000-000000000000" };
  await renderIDs(twoIDs);
  expect(visibleName()).toBe("🇯🇵 テスト次郎");
  await remount();
  // (c) 本人（2人目）が特集にいるが404で除外され、残り2人を交代で回す（offset 1 なら三郎が先頭）。
  auth.profile = { id: second.id };
  const { ApiRequestError } = await import("@/lib/api");
  mockThree(() => { throw new ApiRequestError(404, { error: { code: "coach_not_public", message: "x" } }); });
  await renderIDs(threeIDs);
  expect(slideNames()).toEqual(["🇯🇵 テスト三郎", "🇯🇵 テスト太郎"]);
  expect(visibleName()).toBe("🇯🇵 テスト三郎");
});

it("#1183 W5：認証が確定するまでは特集ページ全体（バナー・見出し文・スライド・CTA）を出さず、確定後に本人が初期表示になる", async () => {
  now = offset1; // 交代だけなら2人目が先頭。本人は1人目。
  auth.loading = true;
  mockTwo(() => ({ ...second }));
  await renderIDs(twoIDs);
  // 取得だけ先に完了しても、読み込み表示のまま（途中で交代先頭のコーチが描かれていないこと）。
  expect(container.querySelector('[role="status"]')).not.toBeNull();
  expect(container.querySelector('[data-testid="featured-lead"]')).toBeNull();
  expect(container.querySelector('a[href="/referral"]')).toBeNull();
  expect(container.querySelector('[data-testid="featured-slides"]')).toBeNull();
  expect(container.querySelector('[data-testid="featured-cta"]')).toBeNull();
  expect(container.textContent).not.toContain("テスト次郎");
  // 認証が確定して再描画すると、本人が初期表示になる。
  auth.loading = false;
  auth.profile = { id: coach.id };
  await renderIDs(twoIDs);
  expect(container.querySelector('[data-testid="featured-slides"]')).not.toBeNull();
  expect(visibleName()).toBe("🇯🇵 テスト太郎");
  expect(link("スタンダード ¥1,000（税込）")?.getAttribute("href")).toBe(`/coaching/new?coach=${coach.id}&pay=card`);
});

it("#1183 W6：確定した後は、認証状態が変わっても・時刻が次の時間帯へ進んでも並びは変わらない", async () => {
  // offset 0 で本人（2人目）優先の並び [次郎, 太郎] で確定させる。
  auth.profile = { id: second.id };
  mockTwo(() => ({ ...second }));
  await renderIDs(twoIDs);
  expect(slideNames()).toEqual(["🇯🇵 テスト次郎", "🇯🇵 テスト太郎"]);
  // 別人へ切替＋未ログイン化＋次の時間帯、のどれでも並びはそのまま。
  auth.profile = { id: coach.id };
  now = offset1;
  await renderIDs(twoIDs);
  expect(slideNames()).toEqual(["🇯🇵 テスト次郎", "🇯🇵 テスト太郎"]);
  auth.profile = null;
  await act(async () => dots()[1].click());
  expect(slideNames()).toEqual(["🇯🇵 テスト次郎", "🇯🇵 テスト太郎"]);
  expect(visibleName()).toBe("🇯🇵 テスト太郎");
});

it("#1183 W7：本人優先で確定した並びでも、ドット操作で本人の次のコーチ（循環順）に切り替わり CTA も従う", async () => {
  auth.profile = { id: second.id };
  mockTwo(() => ({ ...second, on_duty: true }));
  await renderIDs(twoIDs);
  expect(visibleName()).toBe("🇯🇵 テスト次郎");
  await act(async () => dots()[1].click());
  expect(currentDot()).toBe(1);
  expect(visibleName()).toBe("🇯🇵 テスト太郎");
  expect(link("スタンダード ¥1,000（税込）")?.getAttribute("href")).toBe(`/coaching/new?coach=${coach.id}&pay=card`);
});

it("#1183 W8：表示可能1人で本人がそのコーチでも従来表示と同一。0人では認証状態によらず「公開されていません」表示", async () => {
  auth.profile = { id: coach.id };
  await render();
  expect(container.querySelector('[data-testid="featured-slides"]')).toBeNull();
  expect(container.querySelector('[data-testid="featured-dots"]')).toBeNull();
  expect(about()?.querySelector("h2")?.textContent).toBe("🇯🇵 テスト太郎");
  expect(link("スタンダード ¥1,000（税込）")?.getAttribute("href")).toBe(`/coaching/new?coach=${coach.id}&pay=card`);
  await remount();
  // 本人が特集にいるが404（未公開）で0人になる場合も、認証の確定を待たず従来表示にする。
  auth.loading = true;
  const { ApiRequestError } = await import("@/lib/api");
  apiFetch.mockImplementation(async () => { throw new ApiRequestError(404, { error: { code: "coach_not_public", message: "x" } }); });
  await render();
  expect(container.textContent).toContain("このコーチは現在公開されていません。");
});

// 本体 #1238：スライド内のプロフィールをコーチ詳細のヘッダー形式（写真左＋右列）にする。
// 枠組み（スライド・ドット・固定 CTA・得られるもの）と並び順ロジックは変えず、プロフィールの中の配置だけを変える。
it("#1238 A1・I1：写真（112px・丸型）が左列、右列に h2（国旗＋名前）→ 種目チップ → 本人確認ピル。右列は min-w-0・break-words", async () => {
  flags.identityEnv = "1";
  apiFetch.mockImplementation(async () => ({ ...coach, identity_verifier: "stripe" }));
  await render();
  const row = header();
  expect(row?.parentElement).toBe(about());
  expect(row?.className.split(" ")).toEqual(expect.arrayContaining(["flex", "items-start", "gap-4"]));
  const photo = row?.firstElementChild;
  expect(photo?.tagName).toBe("IMG");
  expect(photo?.className).toContain("rounded-full");
  expect(photo?.getAttribute("style")).toContain("width: 112px");
  expect(photo?.nextElementSibling).toBe(side());
  expect(side()?.className.split(" ")).toEqual(expect.arrayContaining(["min-w-0", "flex-1", "space-y-1.5", "break-words"]));
  const children = [...(side()?.children ?? [])];
  expect(children.map((el) => el.tagName)).toEqual(["H2", "UL", "P"]);
  expect(children[0].id).toBe("featured-about");
  expect(children[0].className.split(" ")).toEqual(expect.arrayContaining(["text-2xl", "font-bold"]));
  expect(children[1].getAttribute("aria-label")).toBe("担当種目");
  expect(children[2]).toBe(identityPill());
});

it("#1710 T3：見出し文は唯一の h1、名前行は h2（id=featured-about）で section の aria-labelledby がそれを指す", async () => {
  await render();
  expect(container.querySelectorAll("h1")).toHaveLength(1);
  expect(container.querySelector("h1")).toBe(lead());
  expect(lead()?.textContent).toBe("フォームや練習内容を診断してもらおう！");
  const h2 = container.querySelector("#featured-about");
  expect(h2?.tagName).toBe("H2");
  expect(h2?.closest("section")?.getAttribute("aria-labelledby")).toBe("featured-about");
  expect(h2?.textContent).not.toContain("コーチについて");
});

it("#1238 A3：見出し文 → プロフィール → 得られるもの → 固定 CTA の並びは変わらない（紹介バナーは見出し文より上）", async () => {
  await render();
  expect(before(container.querySelector('a[href="/referral"]'), lead())).toBe(true);
  const offer = container.querySelector('[data-testid="featured-offer-items"]');
  expect(before(lead(), about())).toBe(true);
  expect(before(about(), offer)).toBe(true);
  expect(before(offer, cta())).toBe(true);
  expect(about()?.contains(offer)).toBe(false);
});

it("#1238 D1・D3・D4：記録はヘッダー行の外（下段）、種目は右列に種目ごとに1チップ。結合チップは出ず、記録・種目が無ければ列ごと出さない", async () => {
  await render();
  const records = recordBlock();
  expect(records).not.toBeNull();
  expect(header()?.contains(records ?? null)).toBe(false);
  expect(records?.parentElement).toBe(about());
  expect(side()?.querySelector('ul[aria-label="担当種目"]')).not.toBeNull();
  expect(chipTexts("担当種目")).toEqual(["100m", "200m", "400m"]);
  for (const li of about()?.querySelectorAll('ul[aria-label="担当種目"] li') ?? []) {
    expect(li.className.split(" ")).toEqual(expect.arrayContaining(["rounded-full", "border", "border-blue-400/40", "bg-blue-500/15", "px-2.5", "py-0.5", "text-xs", "font-semibold", "text-blue-200"]));
  }
  expect(container.textContent).not.toContain("対応種目");
  expect(about()?.querySelector('ul[aria-label="記録と対応種目"]')).toBeNull();
  await act(async () => root.unmount());
  root = createRoot(container);
  apiFetch.mockImplementation(async () => ({ ...coach, best_record: "", events: [] }));
  await render();
  expect(recordBlock()).toBeNull();
  expect(about()?.querySelector('ul[aria-label="担当種目"]')).toBeNull();
  expect(about()?.querySelectorAll("ul")).toHaveLength(1); // 成績リストだけ
});

it("#1238 E1・E2・F1：下段は 記録チップ → 成績リスト → SNS ピル → ひとこと の順。成績は改行分割・空行除去、ひとことは pre-wrap", async () => {
  apiFetch.mockImplementation(async () => ({ ...coach, achievements: "福岡のスプリントコーチ\n\n全国大会 優勝\n", hitokoto: "一緒に\n速くなりましょう。" }));
  await render();
  const records = recordBlock();
  const achievements = about()?.querySelector('ul[aria-label="成績や指導経験"]');
  const sns = about()?.querySelector('a[href="https://www.instagram.com/example_account/"]');
  const hitokoto = [...(about()?.querySelectorAll("p") ?? [])].find((p) => p.textContent === "一緒に\n速くなりましょう。");
  expect([...(achievements?.querySelectorAll("li") ?? [])].map((li) => li.textContent)).toEqual(["福岡のスプリントコーチ", "全国大会 優勝"]);
  expect(hitokoto?.className.split(" ")).toEqual(expect.arrayContaining(["whitespace-pre-wrap", "break-words"]));
  expect(header()?.contains(hitokoto ?? null)).toBe(false);
  expect(before(header(), records)).toBe(true);
  expect(before(records, achievements)).toBe(true);
  // SNS ピルは成績リストの直下（現行位置）。形は現行の CoachSnsEntry のまま：可視テキストはプラットフォーム名で @ハンドルは出さない。
  expect(achievements?.nextElementSibling?.contains(sns ?? null)).toBe(true);
  expect(before(sns, hitokoto)).toBe(true);
  expect(about()?.lastElementChild).toBe(hitokoto);
  expect(sns?.textContent).toContain("Instagram");
  expect(sns?.textContent).not.toContain("example_account");
});

it("#1238 E3・F2：担当サービスは service_types があっても出さず、sns_urls が無ければピル列自体を出さない", async () => {
  apiFetch.mockImplementation(async () => ({ ...coach, service_types: ["video_review", "support_plan"], sns_urls: [] }));
  await render();
  expect(container.textContent).not.toContain("担当サービス");
  expect(about()?.querySelector("a")).toBeNull();
  expect(about()?.querySelector("dl")).toBeNull();
  const achievements = about()?.querySelector('ul[aria-label="成績や指導経験"]');
  expect(achievements?.nextElementSibling?.tagName).toBe("P"); // 成績の次はひとこと
});

it("#1238 B5・G1：2人のスライドでも各スライドが同じヘッダー形式で、非表示スライドは aria-hidden・inert のまま", async () => {
  mockTwo(() => ({ ...second, country_code: "US", events: ["800m"] }));
  await renderIDs(twoIDs);
  const [first, next] = slides();
  for (const slide of [first, next]) {
    expect(slide.querySelector('[data-testid="featured-profile-header"] [data-testid="featured-profile-side"] h2')).not.toBeNull();
  }
  expect(next.querySelector("h2")?.textContent).toBe("🇺🇸 テスト次郎");
  expect([...next.querySelectorAll('ul[aria-label="担当種目"] li')].map((li) => li.textContent)).toEqual(["800m"]);
  expect(next.getAttribute("aria-hidden")).toBe("true");
  expect(next.hasAttribute("inert")).toBe(true);
  await act(async () => { dots()[1].click(); });
  expect(visibleName()).toBe("🇺🇸 テスト次郎");
  expect(first.getAttribute("aria-hidden")).toBe("true");
});

it("#1238 H1：英語表示では名前行は国旗＋英語名そのまま、種目チップ・記録・下段の文言は英訳で、日本語や About Coach は出ない", async () => {
  installEnglish(en);
  setActiveLocale("en");
  apiFetch.mockImplementation(async () => ({
    ...coach, name_en: "Taro Test", events: ["100m", "110mh"], best_record_en: "100m 10.76", achievements_en: "Sprint coach in Fukuoka", hitokoto_en: "Let's get faster.",
  }));
  await render();
  expect(about()?.querySelector("h2")?.textContent).toBe("🇯🇵 Taro Test");
  expect(chipTexts(en["担当種目"])).toEqual(["100m", en["110mハードル"]]);
  expect(recordText()).toBe("100m 10.76");
  expect(about()?.querySelector(`ul[aria-label="${en["成績や指導経験"]}"]`)).not.toBeNull();
  expect(about()?.textContent).toContain("Let's get faster.");
  expect(about()?.textContent).not.toMatch(/About/);
  expect(about()?.textContent).not.toMatch(/[ぁ-んァ-ン一-龥]/);
});

it("#1238 I2：プロフィール節で固定幅を持つのは写真（112px）だけで、横並びのチップ列は折り返す", async () => {
  await render();
  const fixed = [...(about()?.querySelectorAll("[style]") ?? [])].filter((el) => /width/.test(el.getAttribute("style") ?? ""));
  expect(fixed).toHaveLength(1);
  expect(fixed[0].tagName).toBe("IMG");
  expect(Array.from(about()!.querySelectorAll(".whitespace-nowrap"))).toEqual([recordBlock()?.querySelector("span")]);
  expect(about()?.innerHTML).not.toMatch(/\bw-\[|\bmin-w-\[|\boverflow-x-/);
  for (const ul of about()?.querySelectorAll('ul[aria-label="担当種目"]') ?? []) {
    expect(ul.className.split(" ")).toContain("flex-wrap");
  }
});

// 本体 #1248：プロフィール下段（記録・成績・SNS・ひとこと）を中央寄せの塊にする（SNS 行だけは #1413 で左詰め）。ヘッダー・得られるもの・CTA は変えない。
const cls = (el: Element | null | undefined) => (el?.getAttribute("class") ?? "").split(/\s+/).filter(Boolean);
const lowerParts = (scope: Element | null | undefined, labels = { achievements: "成績や指導経験" }) => {
  const records = recordBlock(scope);
  const achievements = scope?.querySelector(`ul[aria-label="${labels.achievements}"]`);
  const snsLink = scope?.querySelector('a[href^="https://www.instagram.com/"]');
  const sns = snsLink ? [...(scope?.children ?? [])].find((el) => el.contains(snsLink)) : null;
  const hitokoto = scope?.lastElementChild?.tagName === "P" ? scope.lastElementChild : null;
  return { records, achievements, sns, hitokoto };
};
const expectLowerCentered = (scope: Element | null | undefined, opts: { sns?: boolean; labels?: { achievements: string } } = {}) => {
  const { records, achievements, sns, hitokoto } = lowerParts(scope, opts.labels);
  // 記録は中央寄せの1ブロック（本体 #1404 補足1）。
  expect(cls(records)).toEqual(expect.arrayContaining(["mx-auto", "w-fit", "max-w-full", "flex", "items-center", "justify-center", "text-center"]));
  expect(cls(achievements)).toEqual(expect.arrayContaining(["mx-auto", "w-fit", "max-w-full", "space-y-1.5"]));
  expect(cls(hitokoto)).toEqual(expect.arrayContaining(["whitespace-pre-wrap", "break-words", "text-center", "text-slate-100"]));
  // SNS 行は本体 #1413 で左詰め（justify-start）に変えた。記録・成績・ひとことの寄せは変えない。
  if (opts.sns !== false) {
    expect(cls(sns)).toEqual(expect.arrayContaining(["flex", "flex-wrap", "justify-start", "gap-1.5"]));
    expect(cls(sns)).not.toContain("justify-center");
  }
};

it("#1248 A1・B1・C1・D1：下段4要素に中央寄せのクラスが付き、既存クラスも残る。成績の ul・li には text-center を付けない", async () => {
  await render();
  expectLowerCentered(about());
  const { achievements } = lowerParts(about());
  expect(cls(achievements)).not.toContain("text-center");
  for (const li of achievements?.querySelectorAll("li") ?? []) {
    expect(li.className).toBe("border-l-2 border-blue-400/60 pl-2 break-words text-slate-100");
  }
});

it("#1248 A2・B2・D2（#1404 で記録は Trophy＋太字の1ブロック）：記録・成績・ひとことが無ければ要素自体が出ない", async () => {
  await render();
  expect(recordText()).toBe("100m 10.76／400m 47.54");
  await remount();
  apiFetch.mockImplementation(async () => ({ ...coach, best_record: "", achievements: "\n \n", hitokoto: "" }));
  await render();
  expect(recordBlock()).toBeNull();
  expect(about()?.querySelector('ul[aria-label="成績や指導経験"]')).toBeNull();
  expect(about()?.querySelector(".text-center.whitespace-pre-wrap")).toBeNull();
});

it("#1248 E1・E2：並びは 記録 → 成績 → SNS → ひとこと のままで、4要素の親はプロフィールの section（ラッパーなし）", async () => {
  await render();
  const { records, achievements, sns, hitokoto } = lowerParts(about());
  for (const el of [records, achievements, sns, hitokoto]) expect(el?.parentElement).toBe(about());
  expect([...(about()?.children ?? [])]).toEqual([header(), records, achievements, sns, hitokoto]);
});

it("#1248 F1・F2：ヘッダー（写真・右列・種目チップ・本人確認ピル）と得られるもの節には中央寄せを足さない", async () => {
  flags.identityEnv = "1";
  apiFetch.mockImplementation(async () => ({ ...coach, identity_verifier: "stripe" }));
  await render();
  expect(cls(header())).toEqual(["flex", "items-start", "gap-4"]);
  expect(cls(side())).toEqual(["min-w-0", "flex-1", "space-y-1.5", "break-words"]);
  expect(side()?.querySelector('[data-testid="coach-record"]')).toBeNull();
  expect(cls(side()?.querySelector('ul[aria-label="担当種目"]'))).toEqual(["flex", "flex-wrap", "gap-1.5"]);
  expect(cls(identityPill())).toEqual(["max-w-full", "break-words", "text-center", "rounded-full", "border", "border-emerald-400/40", "bg-emerald-500/10", "px-2.5", "py-0.5", "text-xs", "font-semibold", "text-emerald-300"]);
  const offer = container.querySelector('[data-testid="featured-offer-items"]');
  expect(offer).not.toBeNull();
  for (const ul of offer?.querySelectorAll("ul") ?? []) expect(cls(ul)).toEqual(["flex", "flex-wrap", "gap-2"]);
  for (const h of offer?.querySelectorAll("h2, h3") ?? []) expect(cls(h)).not.toContain("text-center");
  expect(cls(offer)).not.toContain("text-center");
  flags.identityEnv = undefined;
});

it("#1248 G1：2人のスライドでも各スライドの下段に同じ中央寄せのクラスが付く", async () => {
  mockTwo(() => ({ ...second, sns_urls: ["https://www.instagram.com/second_account/"] }));
  await renderIDs(twoIDs);
  const all = slides();
  expect(all).toHaveLength(2);
  for (const slide of all) expectLowerCentered(slide.querySelector("section"));
});

it("#1248 G2：英語表示でも英語ラベル・英語の内容のまま4要素に同じクラスが付く", async () => {
  installEnglish(en);
  setActiveLocale("en");
  apiFetch.mockImplementation(async () => ({
    ...coach, name_en: "Taro Test", best_record_en: "100m 10.76", achievements_en: "Sprint coach in Fukuoka", hitokoto_en: "Let's get faster.",
  }));
  await render();
  expectLowerCentered(about(), { labels: { achievements: en["成績や指導経験"] } });
  expect(about()?.lastElementChild?.textContent).toBe("Let's get faster.");
});

it("#1248 H1：狭幅でも横スクロールを生まない構造（チップ列は flex-wrap、成績は max-w-full＋li の break-words、ひとことは break-words）", async () => {
  apiFetch.mockImplementation(async () => ({ ...coach, achievements: "とても長い成績の行".repeat(20), hitokoto: "長いひとこと".repeat(30) }));
  await render();
  const { records, achievements, sns, hitokoto } = lowerParts(about());
  expect(cls(records)).toContain("max-w-full");
  expect(cls(records?.querySelector("span"))).toContain("break-words");
  expect(cls(sns)).toContain("flex-wrap");
  expect(cls(achievements)).toContain("max-w-full");
  for (const li of achievements?.querySelectorAll("li") ?? []) expect(cls(li)).toContain("break-words");
  expect(cls(hitokoto)).toContain("break-words");
  expect(Array.from(about()!.querySelectorAll(".whitespace-nowrap"))).toEqual([recordBlock()?.querySelector("span")]);
  expect(about()?.innerHTML).not.toMatch(/\boverflow-x-|\bmin-w-\[/);
});

const dotShape = (index: number) => {
  const classes = dots()[index].querySelector("span")!.classList;
  return ["h-2", "w-7", "size-2"].filter((token) => classes.contains(token));
};

it("#1277 A1：特集2人では表示中のドットだけが横長になる", async () => {
  mockTwo(() => ({ ...second }));
  await renderIDs(twoIDs);

  expect(currentDot()).toBe(0);
  expect(dotShape(0)).toEqual(["h-2", "w-7"]);
  expect(dotShape(1)).toEqual(["size-2"]);
});

it("#1277 A2：特集3人でも表示中のドットだけが横長になる", async () => {
  mockThree();
  await renderIDs(threeIDs);

  expect(currentDot()).toBe(0);
  expect(dots().map((_, index) => dotShape(index))).toEqual([["h-2", "w-7"], ["size-2"], ["size-2"]]);
});

it.each([
  ["タップ", async () => { await act(async () => dots()[1].click()); }],
  ["スワイプ", async () => { await swipeTo(1); }],
] as const)("#1277 B1・B2：%sで横長のドットが2人目に移る", async (_, switchToSecond) => {
  mockTwo(() => ({ ...second }));
  await renderIDs(twoIDs);

  expect(currentDot()).toBe(0);
  await switchToSecond();

  expect(currentDot()).toBe(1);
  expect(dotShape(0)).toEqual(["size-2"]);
  expect(dotShape(1)).toEqual(["h-2", "w-7"]);
});

it.each([0, 1])("#1277 C1・C3：表示位置が %i のときもドットの左右に同じ余白を取る", async (activeIndex) => {
  mockTwo(() => ({ ...second }));
  await renderIDs(twoIDs);
  if (activeIndex === 1) await act(async () => dots()[1].click());

  expect(currentDot()).toBe(activeIndex);
  expect(dots()).toHaveLength(2);
  for (const [index, button] of dots().entries()) {
    const classes = button.classList;
    const sizeTokens = ["h-6", "size-6", "w-6", "w-11"].filter((token) => classes.contains(token));
    expect(sizeTokens).toEqual(["h-6", index === activeIndex ? "w-11" : "w-6"]);
  }
});

it("#1277 D1：両方のボタンとドットが200msで遷移し、視差低減設定に従う", async () => {
  mockTwo(() => ({ ...second }));
  await renderIDs(twoIDs);

  expect(dots()).toHaveLength(2);
  for (const button of dots()) {
    for (const element of [button, button.querySelector("span")!]) {
      const classes = element.classList;
      const tokens = ["transition-all", "duration-200", "motion-reduce:transition-none", "transition-colors"];
      expect(tokens.filter((token) => classes.contains(token))).toEqual(tokens.slice(0, 3));
    }
  }
});

it("#1277 F1・F2：ドットの色・丸みと列の配置を維持する", async () => {
  mockTwo(() => ({ ...second }));
  await renderIDs(twoIDs);

  expect(container.querySelector('[data-testid="featured-dots"]')?.className).toBe("flex justify-center gap-2");
  const active = dots()[0].querySelector("span")!;
  const inactive = dots()[1].querySelector("span")!;
  expect(active.className).toContain("bg-[#1f9fff]");
  expect(inactive.className).toContain("bg-slate-400/50");
  expect(active.classList.contains("rounded-full")).toBe(true);
  expect(inactive.classList.contains("rounded-full")).toBe(true);
});

// 本体 #1386 / #1888: コーチ名の下にカタカナの読み（運営が設定した DB の値）。
it("T5：ja で読みのあるコーチは h2 の直下に coach-kana を出し、読みの無いコーチでは出さない（本体 #1386）", async () => {
  apiFetch.mockImplementation(async () => ({ ...coach, name: "Glenn Smith", name_kana: "グレン・スミス", country_code: "US" }));
  await render();
  const kana = about()?.querySelector('[data-testid="coach-kana"]');
  expect(kana?.textContent).toBe("グレン・スミス");
  expect(kana?.tagName).toBe("P");
  expect(kana?.previousElementSibling?.tagName).toBe("H2");
  expect(about()?.querySelector("h2")?.textContent).toBe("🇺🇸 Glenn Smith");

  await act(async () => root.unmount());
  root = createRoot(container);
  apiFetch.mockImplementation(async () => ({ ...coach }));
  await render();
  expect(about()?.querySelector("h2")?.textContent).toBe("🇯🇵 テスト太郎");
  expect(container.querySelector('[data-testid="coach-kana"]')).toBeNull();
});

// 本体 #1507 第1部：Elliot Jones の読みが特集に出る（#1888 以降は DB の値）。
it("#1507 T5：ja の特集表示で Elliot Jones の coach-kana は「エリオット・ジョーンズ」", async () => {
  apiFetch.mockImplementation(async () => ({ ...coach, name: "Elliot Jones", name_kana: "エリオット・ジョーンズ", country_code: "GB" }));
  await render();
  const kana = about()?.querySelector('[data-testid="coach-kana"]');
  expect(kana?.textContent).toBe("エリオット・ジョーンズ");
  expect(kana?.tagName).toBe("P");
  expect(about()?.querySelector("h2")?.textContent).toBe("🇬🇧 Elliot Jones");
});

it("T6：en の特集表示では読みのあるコーチでも coach-kana を出さない（本体 #1386）", async () => {  installEnglish(en);
  setActiveLocale("en");
  apiFetch.mockImplementation(async () => ({ ...coach, name: "Cravon Gillespie", name_kana: "クレイボン・ギレスピー", country_code: "US" }));
  await render();
  expect(about()?.querySelector("h2")?.textContent).toBe("🇺🇸 Cravon Gillespie");
  expect(container.querySelector('[data-testid="coach-kana"]')).toBeNull();
});

// 本体 #1588：長い名前（13文字以上）は文字を小さくして1行に収める。短い名前は従来どおり。
it("#1588 T1：16文字の名前（Cravon Gillespie）は h2 が text-xl で text-2xl ではない", async () => {
  apiFetch.mockImplementation(async () => ({ ...coach, name: "Cravon Gillespie", name_kana: "クレイボン・ギレスピー", country_code: "US" }));
  await render();
  const classes = (about()?.querySelector("h2")?.getAttribute("class") ?? "").split(/\s+/);
  expect(classes).toContain("text-xl");
  expect(classes).not.toContain("text-2xl");
});

it("#1588 T2：12文字の名前（Elliot Jones）は従来どおり h2 が text-2xl", async () => {
  apiFetch.mockImplementation(async () => ({ ...coach, name: "Elliot Jones", name_kana: "エリオット・ジョーンズ", country_code: "GB" }));
  await render();
  const classes = (about()?.querySelector("h2")?.getAttribute("class") ?? "").split(/\s+/);
  expect(classes).toContain("text-2xl");
  expect(classes).not.toContain("text-xl");
});

// 本体 #1589：種目が多いとき（4個以上）はチップの文字を小さくする。少ないときは従来どおり。
it("#1589 T1：13種目のコーチは種目チップが text-[11px] で text-xs ではない", async () => {
  apiFetch.mockImplementation(async () => ({ ...coach, name: "Glenn Smith", name_kana: "グレン・スミス", country_code: "US", events: ["100m", "200m", "400m", "800m", "1500m", "5000m", "10000m", "110mh", "100mh", "400mh", "3000msc", "hj", "pv"] }));
  await render();
  const chip = about()?.querySelector('ul[aria-label="担当種目"] li');
  const classes = (chip?.getAttribute("class") ?? "").split(/\s+/);
  expect(classes).toContain("text-[11px]");
  expect(classes).not.toContain("text-xs");
});

it("#1589 T2：3種目のコーチは種目チップが従来どおり text-xs", async () => {
  await render();
  const chip = about()?.querySelector('ul[aria-label="担当種目"] li');
  const classes = (chip?.getAttribute("class") ?? "").split(/\s+/);
  expect(classes).toContain("text-xs");
  expect(classes).not.toContain("text-[11px]");
});

// 本体 #1404 第1部：読みの水平中心を国旗を除いた名前の中心に合わせる。jsdom では実測できないので、配置を担う構造とクラスを主張する（実測は PR の T5）。
const classesOf = (el: Element | null | undefined) => (el?.getAttribute("class") ?? "").split(/\s+/).filter(Boolean);

it("#1404 T1：読みのあるコーチ（国旗あり）は h2 を国旗の列＋名前の列に分け、読みを名前の列の中央に置く。h2 のテキストは国旗＋名前のまま", async () => {
  apiFetch.mockImplementation(async () => ({ ...coach, name: "Glenn Smith", name_kana: "グレン・スミス", country_code: "US" }));
  await render();
  const kana = about()?.querySelector('[data-testid="coach-kana"]');
  const wrapper = kana?.parentElement;
  const h2 = about()?.querySelector("h2");
  expect(wrapper?.getAttribute("data-testid")).toBe("coach-name-kana");
  expect(wrapper?.parentElement).toBe(side());
  expect(classesOf(wrapper)).toEqual(expect.arrayContaining(["grid", "w-fit", "max-w-full", "grid-cols-[auto_minmax(0,1fr)]", "gap-y-1.5"]));
  expect(classesOf(wrapper)).not.toContain("mx-auto");
  expect(h2?.parentElement).toBe(wrapper);
  expect(h2?.getAttribute("id")).toBe("featured-about");
  expect(h2?.textContent).toBe("🇺🇸 Glenn Smith");
  expect(h2?.contains(kana ?? null)).toBe(false);
  expect(classesOf(h2)).toEqual(["text-2xl", "font-bold", "col-span-2", "grid", "grid-cols-subgrid", "items-baseline"]);
  expect(classesOf(h2?.querySelector('[data-testid="coach-flag"]'))).toEqual(["col-start-1", "whitespace-pre"]);
  const nameText = h2?.querySelector('[data-testid="coach-name-text"]');
  expect(nameText?.textContent).toBe("Glenn Smith");
  expect(classesOf(nameText)).toEqual(expect.arrayContaining(["col-start-2", "justify-self-center"]));
  expect(kana?.textContent).toBe("グレン・スミス");
  expect(classesOf(kana)).toEqual(["col-start-2", "flex", "justify-center", "whitespace-nowrap", "text-xs", "text-slate-300", "[contain:inline-size]"]);
});

it("#1404 T2：読みの無いコーチ・英語表示では h2 は従来と同じ形（ラッパー・列分けなし）で、読みは出ない", async () => {
  await render();
  const h2 = about()?.querySelector("h2");
  expect(h2?.parentElement).toBe(side());
  expect(h2?.getAttribute("class")).toBe("text-2xl font-bold");
  expect(h2?.innerHTML).toBe('<span aria-hidden="true" data-testid="coach-flag">🇯🇵 </span>テスト太郎');
  expect(container.querySelector('[data-testid="coach-name-kana"]')).toBeNull();
  await act(async () => root.unmount());
  root = createRoot(container);
  installEnglish(en);
  setActiveLocale("en");
  apiFetch.mockImplementation(async () => ({ ...coach, name: "Glenn Smith", name_kana: "グレン・スミス", country_code: "US" }));
  await render();
  expect(about()?.querySelector("h2")?.getAttribute("class")).toBe("text-2xl font-bold");
  expect(about()?.querySelector("h2")?.parentElement).toBe(side());
  expect(container.querySelector('[data-testid="coach-kana"]')).toBeNull();
  expect(container.querySelector('[data-testid="coach-name-kana"]')).toBeNull();
});

it("#1404 T3：国旗の無いコーチでも読みは名前の列の中央に置き、読みの幅も列に数える（写真側へはみ出さない）", async () => {
  apiFetch.mockImplementation(async () => ({ ...coach, name: "松尾祐輝", name_kana: "マツオ ユウキ", country_code: null }));
  await render();
  const kana = about()?.querySelector('[data-testid="coach-kana"]');
  const h2 = about()?.querySelector("h2");
  expect(kana?.textContent).toBe("マツオ ユウキ");
  expect(h2?.textContent).toBe("松尾祐輝");
  expect(h2?.querySelector('[data-testid="coach-flag"]')).toBeNull();
  expect(classesOf(h2?.querySelector('[data-testid="coach-name-text"]'))).toEqual(expect.arrayContaining(["col-start-2", "justify-self-center"]));
  expect(classesOf(kana)).toEqual(["col-start-2", "flex", "justify-center", "whitespace-nowrap", "text-xs", "text-slate-300"]);
});

// 本体 #1404 補足1（第2部）：特集の記録はピルをやめ、Trophy＋太字・枠なし・中央寄せの1ブロックにする。
it("#1404 T6：記録は coach-record の1ブロックに全文を分けずに出し、Trophy を添え、ピルは出さない。ブロックは中央寄せ", async () => {
  await render();
  const blocks = about()?.querySelectorAll('[data-testid="coach-record"]') ?? [];
  expect(blocks).toHaveLength(1);
  const block = blocks[0];
  expect(block.textContent).toBe("100m 10.76／400m 47.54");
  expect(block.querySelector("svg")?.getAttribute("class")).toContain("lucide-trophy");
  expect(block.querySelector("svg")?.getAttribute("aria-hidden")).toBe("true");
  expect(classesOf(block.querySelector("svg"))).toEqual(expect.arrayContaining(["size-5", "shrink-0", "text-amber-400"]));
  expect(classesOf(block)).toEqual(expect.arrayContaining(["mx-auto", "w-fit", "max-w-full", "flex", "items-center", "justify-center", "gap-2", "text-center", "text-lg", "font-bold", "text-white"]));
  expect(classesOf(block)).not.toEqual(expect.arrayContaining(["rounded-full"]));
  expect(classesOf(block.querySelector("span"))).toContain("break-words");
  expect(about()?.querySelector(".border-amber-400\\/40")).toBeNull();
  expect(about()?.querySelector('ul[aria-label="記録"]')).toBeNull();
  expect(block.previousElementSibling).toBe(header());
});

it("#1404 T7：active_coach は記録が空でも「現役コーチ」だけを出し、best_record モードで記録が空・空白・無いときはブロックごと出さない", async () => {
  for (const best_record of ["", "100m 10.76"]) {
    await act(async () => root.unmount());
    root = createRoot(container);
    apiFetch.mockImplementation(async () => ({ ...coach, best_record, best_record_display: "active_coach" }));
    await render();
    expect(about()?.querySelector('[data-testid="coach-record"]')?.textContent).toBe("現役コーチ");
    expect(about()?.textContent).not.toContain("10.76");
  }
  for (const best_record of ["", "   ", null]) {
    await act(async () => root.unmount());
    root = createRoot(container);
    apiFetch.mockImplementation(async () => ({ ...coach, best_record, best_record_display: "best_record" }));
    await render();
    expect(about()?.querySelector('[data-testid="coach-record"]')).toBeNull();
    expect([...(about()?.children ?? [])][1]?.getAttribute("aria-label")).toBe("成績や指導経験");
  }
});

it("#1404 T8：英語表示では英語の記録全文を同じ形で出す", async () => {
  installEnglish(en);
  setActiveLocale("en");
  apiFetch.mockImplementation(async () => ({ ...coach, best_record_en: "100m 10.76 / 400m 47.54" }));
  await render();
  const block = about()?.querySelector('[data-testid="coach-record"]');
  expect(block?.textContent).toBe("100m 10.76 / 400m 47.54");
  expect(block?.querySelector("svg")?.getAttribute("class")).toContain("lucide-trophy");
});

// 本体 #1406：スライド領域の高さを、最も高いスライドではなく見えているスライドの実測の高さに合わせる。
// jsdom にはレイアウトも ResizeObserver も無いので、各スライドの高さ（offsetHeight）・幅（clientWidth）・ResizeObserver・scrollTo をモックする。
describe("本体 #1406：特集スライドの高さを表示中のコーチに合わせる", () => {
  // プロフィール・流れ・得られるものを含む高さを、コーチの名前（最初の h2）ごとに与える。
  // テスト太郎 400px、テスト次郎 300px（最も短い）、テスト三郎 520px（最も高い）。
  const slideHeightsByName = new Map<string, number>();
  let observers: { callback: ResizeObserverCallback; targets: Element[] }[];
  const observedSlides = () => observers.flatMap(({ targets }) => targets).filter((target) => target.matches('[data-testid="featured-slide"]'));
  const fireResize = async (targets?: Element[]) => {
    await act(async () => {
      for (const observer of observers) {
        const hit = targets ? observer.targets.filter((target) => targets.includes(target)) : observer.targets;
        if (hit.length) observer.callback(hit.map((target) => ({ target }) as ResizeObserverEntry), {} as ResizeObserver);
      }
    });
  };
  const viewportHeight = () => scroller().style.height;
  let setWidth: (width: number) => void;
  let restoreSpies: (() => void)[] = [];
  beforeEach(() => {
    slideHeightsByName.clear();
    slideHeightsByName.set("🇯🇵 テスト太郎", 400).set("🇯🇵 テスト次郎", 300).set("🇯🇵 テスト三郎", 520);
    observers = [];
    vi.stubGlobal("ResizeObserver", class {
      private readonly entry: { callback: ResizeObserverCallback; targets: Element[] };
      constructor(callback: ResizeObserverCallback) { this.entry = { callback, targets: [] }; observers.push(this.entry); }
      observe(target: Element) { this.entry.targets.push(target); }
      unobserve() {}
      disconnect() { this.entry.targets = []; }
    });
    const offsetHeight = vi.spyOn(HTMLElement.prototype, "offsetHeight", "get").mockImplementation(function (this: HTMLElement) {
      if (this.getAttribute("data-testid") !== "featured-slide") return 0;
      return slideHeightsByName.get(this.querySelector("h2")?.textContent ?? "") ?? 0;
    });
    const clientWidth = vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockReturnValue(360);
    setWidth = (width) => clientWidth.mockReturnValue(width);
    restoreSpies = [() => offsetHeight.mockRestore(), () => clientWidth.mockRestore()];
    // ドット・矢印の切替は scrollTo でスクロールする。ここでは即時に位置を変えて scroll イベントを出す（スナップ確定後と同じ状態）。
    Object.defineProperty(HTMLElement.prototype, "scrollTo", {
      configurable: true, writable: true,
      value: function (this: HTMLElement, options: ScrollToOptions) {
        this.scrollLeft = options.left ?? 0;
        this.dispatchEvent(new Event("scroll"));
      },
    });
  });
  afterEach(() => {
    vi.unstubAllGlobals();
    restoreSpies.forEach((restore) => restore());
    delete (HTMLElement.prototype as Partial<HTMLElement>).scrollTo;
  });

  // 表示幅は画面幅から左右16pxずつを除いた値。文字幅は18pxでの実測相当。
  it.each([
    ["100m 10.76", 288, 100, 18, "normal"],
    ["100m 10.08 / 200m 20.21 / 60m 6.67", 361, 322, 18, "normal"],
    ["100m 9.99 / 200m 20.30 / 走幅跳 8.39m", 361, 350, 17, "normal"],
    ["100m 9.99 / 200m 20.30 / 走幅跳 8.39m", 328, 350, 15.3, "normal"],
    ["100m 9.99 / 200m 20.30 / Long Jump 8.39m / 60m 6.60", 288, 486, 11, "compact"],
    ["W".repeat(100), 288, 1600, 11, "wrap"],
  ] as const)("#2324 %s（表示幅 %i）で全文・Trophy を保ち広げると元に戻る", async (record, available, width, size, mode) => {
    const english = record.includes("Long Jump");
    if (english) {
      installEnglish(en);
      setActiveLocale("en");
    }
    apiFetch.mockResolvedValue({ ...coach, best_record: english ? "日本語" : record, best_record_en: record });
    setWidth(available);
    const rect = vi.spyOn(HTMLSpanElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLSpanElement) {
      const font = parseFloat(this.style.fontSize) || 18;
      return new DOMRect(0, 0, width * font / 18 + (parseFloat(this.style.letterSpacing) || 0) * font * record.length, 28);
    });
    restoreSpies.push(() => rect.mockRestore());
    await render();
    const line = recordBlock() as HTMLElement;
    const span = line.querySelector("span")!;
    expect(line.textContent).toBe(record);
    expect(line.querySelector("svg.lucide-trophy")?.getAttribute("aria-hidden")).toBe("true");
    expect(line.dataset.fitFontSize).toBe(String(size));
    expect(line.style.fontSize).toBe(size === 18 ? "" : `${size / 16}rem`);
    expect(span.classList.contains("whitespace-nowrap")).toBe(mode !== "wrap");
    expect(Boolean(span.style.letterSpacing)).toBe(mode === "compact");
    setWidth(1800);
    await fireResize([about()!]);
    expect(line.style.fontSize).toBe("");
    expect(span.style.letterSpacing).toBe("");
    expect(span.classList.contains("whitespace-nowrap")).toBe(true);
    setWidth(available);
    await fireResize([about()!]);
    expect(line.dataset.fitFontSize).toBe(String(size));
    expect(line.dataset.fitWrap).toBe(String(mode === "wrap"));
  });


  it("#2324 文字拡大時の実幅を使い、フォント読込後に再計測する", async () => {
    const fonts = new EventTarget();
    const saved = Object.getOwnPropertyDescriptor(document, "fonts");
    const html = document.documentElement;
    const previousSize = html.style.fontSize;
    Object.defineProperty(document, "fonts", { configurable: true, value: fonts });
    html.style.fontSize = "20px";
    setWidth(360);
    const rect = vi.spyOn(HTMLSpanElement.prototype, "getBoundingClientRect").mockReturnValue(new DOMRect(0, 0, 350, 28));
    restoreSpies.push(() => {
      rect.mockRestore();
      html.style.fontSize = previousSize;
      if (saved) Object.defineProperty(document, "fonts", saved);
      else Reflect.deleteProperty(document, "fonts");
    });
    await render();
    const line = recordBlock() as HTMLElement;
    expect(line.dataset.fitFontSize).toBe("16.5");
    rect.mockReturnValue(new DOMRect(0, 0, 300, 28));
    await act(async () => { fonts.dispatchEvent(new Event("loadingdone")); });
    expect(line.dataset.fitFontSize).toBe("18");
  });

  it("T1・T6：初期表示では領域の高さが最も高いスライドではなく表示中（先頭）のスライドの高さになり、縦ははみ出さない", async () => {
    mockThree();
    await renderIDs(threeIDs);
    expect(slideNames()).toEqual(["🇯🇵 テスト太郎", "🇯🇵 テスト次郎", "🇯🇵 テスト三郎"]);
    expect(viewportHeight()).toBe("400px");
    // T6：非表示の高いスライドが下にはみ出したり、領域内に縦スクロールバーが出たりしないよう縦を切り取る。各スライドは自分の高さのまま（上揃え）。
    const classes = scroller().className.split(/\s+/);
    expect(classes).toContain("overflow-y-hidden");
    expect(classes).toContain("overflow-x-auto");
    expect(classes).toContain("items-start");
    // スライド側には高さを指定しない（内容を切り取らない）。
    for (const slide of slides()) expect((slide as HTMLElement).style.height).toBe("");
    // 各スライド全体を ResizeObserver で見ている。
    const targets = observedSlides();
    expect(targets).toEqual(slides());
    for (const target of targets) {
      expect(target.querySelectorAll('[data-testid="featured-steps"]')).toHaveLength(1);
      expect(target.querySelectorAll('[data-testid="featured-offer-items"]')).toHaveLength(1);
    }
  });

  it("本体 #1488：隣のスライドの縁が覗かないよう、各スライドの左右に透明の余白を置き、領域を同じだけ外へ広げる（内容の位置と幅は変わらない）", async () => {
    mockThree();
    await renderIDs(threeIDs);
    const scrollerClasses = scroller().className.split(/\s+/);
    // 領域は左右に 16px 広げる。スライドは領域の幅のまま（w-full）で、内側に同じ 16px の余白を持つ（本体 #2551）。
    expect(scrollerClasses).toContain("-mx-4");
    for (const slide of slides()) {
      const classes = slide.className.split(/\s+/);
      expect(classes).toContain("w-full");
      expect(classes).toContain("shrink-0");
      expect(classes).toContain("px-4");
      // 狭い幅で内容がスライドを超えても隣の側に描かれないよう、横だけ切り取る。縦は切り取らない（高さは #1406 の仕組みに任せる）。
      expect(classes).toContain("overflow-x-clip");
      expect(classes).not.toContain("overflow-hidden");
      expect(classes).not.toContain("overflow-y-hidden");
    }
    // 余白は左右対称で、領域の外への広げ幅と一致する（内容の位置が変わらないことの裏付け）。
    expect(slideGutterClass.split(/\s+/)).toContain("px-4");
    expect(slideScrollerGutterClass).toBe("-mx-4");
    // 位置と高さの算出は従来どおり（領域の幅で割る）。2枚目へ動かすと 2枚目の高さになる。
    await act(async () => {
      scroller().scrollLeft = 360;
      scroller().dispatchEvent(new Event("scroll"));
    });
    expect(viewportHeight()).toBe("300px");
    expect(slides().map((slide) => slide.getAttribute("aria-hidden"))).toEqual(["true", "false", "true"]);
  });

  it("本体 #2551：スワイプが途中位置で止まったら、静まった後に最も近いスナップ位置へ補正する（指で押さえている間は補正しない）", async () => {
    mockThree();
    await renderIDs(threeIDs);
    const el = scroller();
    const wait = async () => { await act(async () => { await new Promise((resolve) => setTimeout(resolve, 250)); }); };
    // 指で押さえたまま途中位置（1枚目の途中）で止まっても補正しない。
    await act(async () => {
      el.dispatchEvent(new Event("touchstart", { bubbles: true }));
      el.scrollLeft = 100;
      el.dispatchEvent(new Event("scroll"));
    });
    await wait();
    expect(el.scrollLeft).toBe(100);
    // 指を離して静まったら、最も近いスナップ位置（先頭）へ補正する。
    await act(async () => { el.dispatchEvent(new Event("touchend", { bubbles: true })); });
    await wait();
    expect(el.scrollLeft).toBe(0);
    // 半分を過ぎた位置で止まったら、次のスライドの位置へ補正する。
    await act(async () => {
      el.scrollLeft = 300;
      el.dispatchEvent(new Event("scroll"));
    });
    await wait();
    expect(el.scrollLeft).toBe(360);
    expect(visibleName()).toBe("🇯🇵 テスト次郎");
  });

  it("T2：ドットで切り替えると、領域の高さが切替先のスライドの高さになる", async () => {
    mockThree();
    await renderIDs(threeIDs);
    await act(async () => dots()[1].click());
    expect(visibleName()).toBe("🇯🇵 テスト次郎");
    expect(viewportHeight()).toBe("300px");
    await act(async () => dots()[0].click());
    expect(viewportHeight()).toBe("400px");
  });

  it("T3：横スクロールで表示中のコーチが切り替わると、高さも追随する", async () => {
    mockThree();
    await renderIDs(threeIDs);
    await swipeTo(1);
    expect(visibleName()).toBe("🇯🇵 テスト次郎");
    expect(viewportHeight()).toBe("300px");
    await swipeTo(0);
    expect(visibleName()).toBe("🇯🇵 テスト太郎");
    expect(viewportHeight()).toBe("400px");
  });

  it("T4：表示中スライドの内容の高さが変わる（ResizeObserver が発火する）と、領域の高さも新しい高さになる", async () => {
    mockThree();
    await renderIDs(threeIDs);
    expect(viewportHeight()).toBe("400px");
    // 画面幅の変更で折り返しが増えた想定。
    slideHeightsByName.set("🇯🇵 テスト太郎", 460);
    await fireResize([slides()[0]]);
    expect(viewportHeight()).toBe("460px");
    // 非表示スライドの高さが変わっても、表示中の高さのまま。
    slideHeightsByName.set("🇯🇵 テスト次郎", 900);
    await fireResize([slides()[1]]);
    expect(viewportHeight()).toBe("460px");
    // 切り替えた先では、新しく測った高さを使う。
    await swipeTo(1);
    expect(viewportHeight()).toBe("900px");
  });

  it("T5：最も高いコーチを表示すると、その高さがそのまま領域の高さになる（切り取らない）", async () => {
    mockThree();
    await renderIDs(threeIDs);
    await swipeTo(2);
    expect(visibleName()).toBe("🇯🇵 テスト三郎");
    expect(viewportHeight()).toBe("520px");
    expect(viewportHeight()).toBe(`${Math.max(...slideHeightsByName.values())}px`);
  });

  it("T11：前へ／次への矢印で切り替えたときも、高さが切替先のスライドに合う", async () => {
    mockThree();
    await renderIDs(threeIDs);
    await act(async () => nextArrow()!.click());
    expect(visibleName()).toBe("🇯🇵 テスト次郎");
    expect(viewportHeight()).toBe("300px");
    await act(async () => nextArrow()!.click());
    expect(visibleName()).toBe("🇯🇵 テスト三郎");
    expect(viewportHeight()).toBe("520px");
    await act(async () => prevArrow()!.click());
    expect(viewportHeight()).toBe("300px");
  });

  it("T12：スクロール途中（2枚の中間）では2枚のうち高い方の高さにして入りかけのスライドを切り取らず、確定後は表示中の高さになる", async () => {
    mockThree();
    await renderIDs(threeIDs);
    const el = scroller();
    // テスト太郎（400）→ テスト次郎（300）の途中：高い方の 400。
    el.scrollLeft = 0.5 * 360;
    await act(async () => { el.dispatchEvent(new Event("scroll")); });
    expect(viewportHeight()).toBe("400px");
    // テスト次郎（300）→ テスト三郎（520）の途中：入りかけの三郎の 520。
    el.scrollLeft = 1.3 * 360;
    await act(async () => { el.dispatchEvent(new Event("scroll")); });
    expect(viewportHeight()).toBe("520px");
    // 確定（スナップ）後は表示中の高さ。
    await swipeTo(1);
    expect(viewportHeight()).toBe("300px");
    // 1px 以内の端数はスナップ済みとみなす。
    el.scrollLeft = 360 + 0.5;
    await act(async () => { el.dispatchEvent(new Event("scroll")); });
    expect(viewportHeight()).toBe("300px");
    // バウンスで範囲外になっても、先頭〜最後にクランプする（補足2 の2）。
    el.scrollLeft = -40;
    await act(async () => { el.dispatchEvent(new Event("scroll")); });
    expect(viewportHeight()).toBe("400px");
    el.scrollLeft = 3 * 360 + 40;
    await act(async () => { el.dispatchEvent(new Event("scroll")); });
    expect(viewportHeight()).toBe("520px");
  });

  it("T7：特集1人ではスライドが無く、高さの制御も付かない", async () => {
    await render();
    expect(container.querySelector('[data-testid="featured-slides"]')).toBeNull();
    expect(container.querySelector('[role="region"]')).toBeNull();
    expect(observers.flatMap(({ targets }) => targets)).toEqual([about()]);
    // プロフィール節とその親には高さを指定しない（写真の 112px 指定は従来からのもので対象外）。
    expect((about() as HTMLElement).style.height).toBe("");
    expect((about()?.parentElement as HTMLElement).style.height).toBe("");
  });
});

it("本体 #1406：ResizeObserver が無い環境では高さを指定せず（従来どおり）、スクロールしても落ちない", async () => {
  mockTwo(() => ({ ...second }));
  await renderIDs(twoIDs);
  expect(typeof (globalThis as { ResizeObserver?: unknown }).ResizeObserver).toBe("undefined");
  expect(scroller().style.height).toBe("");
  await swipeTo(1);
  expect(visibleName()).toBe("🇯🇵 テスト次郎");
  expect(scroller().style.height).toBe("");
});

it("本体 #1406：slideViewportHeight は位置をクランプし、スナップ位置ではそのスライド・途中では高い方・未計測では null を返す", () => {
  const h = [400, 300, 520];
  expect(slideViewportHeight(h, 3, 0, 360)).toBe(400);
  expect(slideViewportHeight(h, 3, 360, 360)).toBe(300);
  expect(slideViewportHeight(h, 3, 720, 360)).toBe(520);
  expect(slideViewportHeight(h, 3, 180, 360)).toBe(400);
  expect(slideViewportHeight(h, 3, 540, 360)).toBe(520);
  expect(slideViewportHeight(h, 3, 360.8, 360)).toBe(300);
  expect(slideViewportHeight(h, 3, -100, 360)).toBe(400);
  expect(slideViewportHeight(h, 3, 5000, 360)).toBe(520);
  expect(slideViewportHeight(h, 3, 0, 0)).toBeNull();
  expect(slideViewportHeight([400, undefined, 520], 3, 360, 360)).toBeNull();
  expect(slideViewportHeight([400, undefined, 520], 3, 0, 360)).toBe(400);
  expect(slideViewportHeight([], 0, 0, 360)).toBeNull();
});

// 本体 #1405：矢印・ドット起点のスムーズスクロール中に、スクロール途中の位置で表示中のコーチが前のコーチへ巻き戻らない
// （固定 CTA などが 新→旧→新 と往復してチカチカしていた）。jsdom には smooth スクロールのアニメーションが無いので、
// scrollTo をモックして目標を捕まえ、途中の scrollLeft で scroll イベントを dispatch して途中経過を再現する。
const programmaticScroll = () => {
  const el = scroller();
  Object.defineProperty(el, "clientWidth", { configurable: true, value: 360 });
  const scrollTo = vi.fn();
  el.scrollTo = scrollTo as unknown as typeof el.scrollTo;
  // 途中（または目標）の位置まで動いたことにして scroll を1回発火する。
  const scrollAt = async (left: number) => {
    el.scrollLeft = left;
    await act(async () => { el.dispatchEvent(new Event("scroll")); });
  };
  return { el, scrollTo, scrollAt };
};
// 表示中のコーチに連動する要素をまとめて読む（固定 CTA・ドット・表示中スライド・得られるもののプレミアム節）。
const shown = () => ({
  name: visibleName(),
  dot: currentDot(),
  cta: cta()?.textContent,
  ctaButtons: cta()?.querySelectorAll('a, [aria-disabled="true"]').length,
  premiumOffer: container.querySelector('[data-testid="featured-slide"][aria-hidden="false"] [data-testid="featured-offer-items-premium"]') !== null,
});

it("#1405 T1：次へのあとスクロール途中の scroll が来ても1人目に戻らず、目標位置で2人目に確定し CTA は2人目に従う", async () => {
  mockTwo(() => ({ ...second }));
  await renderIDs(twoIDs);
  const { scrollTo, scrollAt } = programmaticScroll();
  const first = shown();
  expect(first.name).toBe("🇯🇵 テスト太郎");

  await act(async () => nextArrow()!.click());
  expect(scrollTo).toHaveBeenCalledWith({ left: 360, behavior: "smooth" });
  const target = shown();
  expect(target.name).toBe("🇯🇵 テスト次郎");
  // アニメーション序盤（半分より手前＝位置だけなら1人目）の scroll を何度受けても、2人目のまま。
  for (const left of [10, 60, 120, 179, 200, 300]) {
    await scrollAt(left);
    expect(shown()).toEqual(target);
    expect(slides()[0].getAttribute("aria-hidden")).toBe("true");
    expect(slides()[1].getAttribute("aria-hidden")).toBe("false");
  }
  await scrollAt(360);
  expect(shown()).toEqual(target);
  // 2人目は受付停止中・¥1,500。
  expect(link("スタンダード")).toBeUndefined();
  expect(cta()?.textContent).toContain("現在は受付を停止しています");
  expect(cta()?.querySelector('[aria-disabled="true"]')?.textContent).toBe("スタンダード ¥1,500（税込）");
});

it("#1405 T2：2人目で前へのあとスクロール途中の scroll が来ても2人目に戻らず、目標位置で1人目に確定する", async () => {
  mockTwo(() => ({ ...second }));
  await renderIDs(twoIDs);
  const { scrollTo, scrollAt } = programmaticScroll();
  await swipeTo(1);
  expect(visibleName()).toBe("🇯🇵 テスト次郎");

  await act(async () => prevArrow()!.click());
  expect(scrollTo).toHaveBeenLastCalledWith({ left: 0, behavior: "smooth" });
  const target = shown();
  expect(target.name).toBe("🇯🇵 テスト太郎");
  for (const left of [350, 300, 240, 181, 150]) {
    await scrollAt(left);
    expect(shown()).toEqual(target);
  }
  await scrollAt(0);
  expect(shown()).toEqual(target);
  expect(link("スタンダード ¥1,000（税込）")?.getAttribute("href")).toBe(`/coaching/new?coach=${coach.id}&pay=card`);
  expect(cta()?.textContent).not.toContain("現在は受付を停止しています");
});

it("#1405 T3：ドットのタップでも途中で巻き戻らず、目標のコーチで確定する（往復しても毎回1回だけ切り替わる）", async () => {
  mockTwo(() => ({ ...second }));
  await renderIDs(twoIDs);
  const { scrollAt } = programmaticScroll();
  const seen: (string | null | undefined)[] = [cta()?.textContent];
  const record = () => { if (seen[seen.length - 1] !== cta()?.textContent) seen.push(cta()?.textContent); };

  await act(async () => dots()[1].click());
  record();
  for (const left of [20, 90, 170, 260, 360]) { await scrollAt(left); record(); }
  expect(currentDot()).toBe(1);
  await act(async () => dots()[0].click());
  record();
  for (const left of [340, 270, 190, 100, 0]) { await scrollAt(left); record(); }
  expect(currentDot()).toBe(0);
  // CTA は 1人目 → 2人目 → 1人目 とちょうど2回だけ変わり、途中の一瞬の巻き戻りが無い。
  expect(seen).toHaveLength(3);
  expect(seen[0]).toBe(seen[2]);
  expect(seen[1]).toContain("スタンダード ¥1,500（税込）");
});

it("#1405 T4：矢印・ドットを経ないスワイプは従来どおり、位置が半分を過ぎた時点で表示中のコーチが切り替わる", async () => {
  mockTwo(() => ({ ...second }));
  await renderIDs(twoIDs);
  const { scrollTo, scrollAt } = programmaticScroll();
  await scrollAt(100);
  expect(visibleName()).toBe("🇯🇵 テスト太郎");
  await scrollAt(181);
  expect(visibleName()).toBe("🇯🇵 テスト次郎");
  expect(currentDot()).toBe(1);
  expect(cta()?.querySelector('[aria-disabled="true"]')?.textContent).toBe("スタンダード ¥1,500（税込）");
  await scrollAt(179);
  expect(visibleName()).toBe("🇯🇵 テスト太郎");
  expect(scrollTo).not.toHaveBeenCalled();
});

it("#1405 T5：プレミアムのある1人目から無い2人目へ切り替えても、CTA のボタン数とプレミアムの得られるもの節が途中で反転しない", async () => {
  apiFetch.mockImplementation(async (path: string) => {
    if (path === `/v1/coaches/${coach.id}`) return { ...coach, premium_price_yen: 6000 };
    if (path === `/v1/coaches/${second.id}`) return { ...second, on_duty: true, premium_price_yen: null };
    throw new Error(`unexpected ${path}`);
  });
  await renderIDs(twoIDs);
  const { scrollAt } = programmaticScroll();
  expect(shown()).toMatchObject({ ctaButtons: 2, premiumOffer: true });

  await act(async () => nextArrow()!.click());
  expect(shown()).toMatchObject({ ctaButtons: 1, premiumOffer: false });
  for (const left of [15, 80, 150, 250]) {
    await scrollAt(left);
    expect(shown()).toMatchObject({ ctaButtons: 1, premiumOffer: false, dot: 1 });
  }
  await scrollAt(360);
  expect(shown()).toMatchObject({ ctaButtons: 1, premiumOffer: false, dot: 1 });

  await act(async () => prevArrow()!.click());
  for (const left of [345, 280, 200, 120]) {
    await scrollAt(left);
    expect(shown()).toMatchObject({ ctaButtons: 2, premiumOffer: true, dot: 0 });
  }
  await scrollAt(0);
  expect(shown()).toMatchObject({ ctaButtons: 2, premiumOffer: true, dot: 0 });
});

it("#1405 T6：次へを素早く2回押して3人目へ行くとき、途中の scroll を挟んでも1人目・2人目に戻らず3人目で確定する", async () => {
  mockThree();
  await renderIDs(threeIDs);
  const { scrollTo, scrollAt } = programmaticScroll();

  await act(async () => nextArrow()!.click());
  await scrollAt(40);
  expect(visibleName()).toBe("🇯🇵 テスト次郎");
  await act(async () => nextArrow()!.click());
  expect(scrollTo).toHaveBeenLastCalledWith({ left: 720, behavior: "smooth" });
  expect(visibleName()).toBe("🇯🇵 テスト三郎");
  for (const left of [90, 170, 250, 400, 530, 700]) {
    await scrollAt(left);
    expect(visibleName()).toBe("🇯🇵 テスト三郎");
    expect(currentDot()).toBe(2);
  }
  await scrollAt(720);
  expect(visibleName()).toBe("🇯🇵 テスト三郎");
  expect(currentDot()).toBe(2);
  expect(link("スタンダード ¥2,000（税込）")?.getAttribute("href")).toBe(`/coaching/new?coach=${third.id}&pay=card`);
});

it("#1405 中断1：矢印のスクロール中にスワイプ（タッチ）で上書きされたら、実際の位置のコーチに従う", async () => {
  mockTwo(() => ({ ...second }));
  await renderIDs(twoIDs);
  const { el, scrollAt } = programmaticScroll();

  await act(async () => nextArrow()!.click());
  await scrollAt(120);
  expect(visibleName()).toBe("🇯🇵 テスト次郎");
  // 途中でタッチして1人目へ戻した。以後は位置に従う。
  await act(async () => { el.dispatchEvent(new Event("touchstart", { bubbles: true })); });
  await scrollAt(60);
  expect(visibleName()).toBe("🇯🇵 テスト太郎");
  await scrollAt(0);
  expect(visibleName()).toBe("🇯🇵 テスト太郎");
  expect(currentDot()).toBe(0);
  expect(link("スタンダード ¥1,000（税込）")?.getAttribute("href")).toBe(`/coaching/new?coach=${coach.id}&pay=card`);
});

it("#1405 中断2：目標に着かずにスクロールが止まったら、止まった位置のコーチに合わせ、表示が目標のまま固まらない", async () => {
  mockTwo(() => ({ ...second }));
  await renderIDs(twoIDs);
  const { scrollAt } = programmaticScroll();

  await act(async () => nextArrow()!.click());
  await scrollAt(100);
  await scrollAt(30);
  await scrollAt(0);
  expect(visibleName()).toBe("🇯🇵 テスト次郎");
  // scroll が途切れて静まったら、止まった位置（1人目）に合わせる。
  await act(async () => { await new Promise((resolve) => setTimeout(resolve, 200)); });
  expect(visibleName()).toBe("🇯🇵 テスト太郎");
  expect(currentDot()).toBe(0);
  // そのあとのスワイプは従来どおり位置に従う。
  await scrollAt(300);
  expect(visibleName()).toBe("🇯🇵 テスト次郎");
});

it("#1405 中断3：スクロールが一度も起きないまま静まったときは、押したコーチのまま変えない", async () => {
  mockTwo(() => ({ ...second }));
  await renderIDs(twoIDs);
  programmaticScroll();

  await act(async () => dots()[1].click());
  await act(async () => { await new Promise((resolve) => setTimeout(resolve, 200)); });
  expect(visibleName()).toBe("🇯🇵 テスト次郎");
  expect(currentDot()).toBe(1);
});

// 本体 #2419：描き直しなどで主スレッドが塞がり、スムーズスクロールは進んでいるのに scroll の通知が 150ms 以上届かないことがある。
// そのとき目標を外すと、後から届いた途中位置の scroll で間のコーチ（ここでは1人目）を一瞬表示していた（本番で 黒木→Cravon→Elliot→黒木）。
it("#2419：scroll の通知が遅れても、位置が動いている間は目標を外さず、途中のコーチを挟まずに目標で確定する", async () => {
  mockTwo(() => ({ ...second }));
  await renderIDs(twoIDs);
  const { el, scrollAt } = programmaticScroll();
  const seen: (string | null | undefined)[] = [cta()?.textContent];
  const record = () => { if (seen[seen.length - 1] !== cta()?.textContent) seen.push(cta()?.textContent); };

  await act(async () => dots()[1].click());
  record();
  expect(visibleName()).toBe("🇯🇵 テスト次郎");
  // ブラウザ側ではスクロールが進んでいる（scrollLeft は動いた）が、scroll の通知はまだ来ないまま 150ms を超える。
  el.scrollLeft = 60;
  await act(async () => { await new Promise((resolve) => setTimeout(resolve, 200)); });
  record();
  // 遅れて届いた途中位置（半分より手前＝位置だけなら1人目）の scroll でも、2人目のまま。
  await scrollAt(120);
  record();
  expect(visibleName()).toBe("🇯🇵 テスト次郎");
  await scrollAt(360);
  record();
  expect(visibleName()).toBe("🇯🇵 テスト次郎");
  expect(currentDot()).toBe(1);
  // CTA は 1人目 → 2人目 の1回だけ変わる。
  expect(seen).toHaveLength(2);
  expect(seen[1]).toContain("スタンダード ¥1,500（税込）");
});

// 本体 #1413（補足1・3・4・5）：SNS 行の左詰め、先頭の証拠リンク（公式記録）、SNS 直下の写真列と拡大表示。
const proofURL = "https://worldathletics.org/athletes/japan/example-14728195";
const proofImage = "https://res.cloudinary.com/demo/image/upload/c_limit,w_1600,q_auto,f_auto/track-talk/proof";
const photoURL = (n: number) => `https://res.cloudinary.com/demo/image/upload/c_limit,w_1600,q_auto,f_auto/track-talk/p${n}`;
const withGallery = (extra: Record<string, unknown>) => apiFetch.mockImplementation(async () => ({ ...coach, ...extra }));
const snsRow = () => about()?.querySelector('[data-testid="coach-sns-row"]');
const strip = () => about()?.querySelector('[data-testid="coach-photo-strip"]');
const stripImages = () => [...(strip()?.querySelectorAll("img") ?? [])];
const lightbox = () => document.body.querySelector('[data-testid="coach-photo-lightbox"]');
const lightboxCounter = () => document.body.querySelector('[data-testid="coach-photo-lightbox-counter"]')?.textContent;
const frames = async () => {
  await act(async () => { await new Promise((resolve) => requestAnimationFrame(() => resolve(null))); });
};
// jsdom 31.1 以降、requestAnimationFrame のスケジューラが setTimeout 方式になり、
// 偽タイマーの間に要求されたフレームが useRealTimers で捨てられて二度と走らなくなる。
// 閉じる遷移（250ms）は偽タイマーで進めず、実タイマーで待つ。
const waitLightboxClose = async () => {
  await act(async () => { await new Promise((resolve) => setTimeout(resolve, 260)); });
};

it("#1413 T8・T9：SNS 行は左詰めで、証拠リンクのあるコーチだけ先頭に「公式記録」ピルを出し、href は proof_url（別タブ・noopener）", async () => {
  withGallery({ proof_url: proofURL });
  await render();
  const row = snsRow();
  expect(cls(row)).toEqual(expect.arrayContaining(["flex", "flex-wrap", "justify-start", "gap-1.5"]));
  expect(cls(row)).not.toContain("justify-center");
  const pill = row?.firstElementChild as HTMLAnchorElement | null;
  expect(pill?.getAttribute("data-testid")).toBe("coach-proof-link");
  expect(pill?.getAttribute("href")).toBe(proofURL);
  expect(pill?.textContent).toContain("公式記録");
  expect(pill?.textContent).not.toContain("worldathletics");
  expect(pill?.getAttribute("target")).toBe("_blank");
  expect(pill?.getAttribute("rel")).toBe("noopener noreferrer");
  // 記録・成績・ひとことの寄せは変えない。
  expectLowerCentered(about());
});

it("#1413 T9：proof_url の無いコーチには証拠リンクを出さない", async () => {
  await render();
  expect(about()?.querySelector('[data-testid="coach-proof-link"]')).toBeNull();
  expect(snsRow()?.querySelectorAll("a")).toHaveLength(1);
});

it("#1413 T16：sns_urls が空で proof_url だけのコーチでも SNS 行を出し、証拠リンクのピルだけが並ぶ", async () => {
  withGallery({ sns_urls: [], proof_url: proofURL });
  await render();
  const links = [...(snsRow()?.querySelectorAll("a") ?? [])];
  expect(links).toHaveLength(1);
  expect(links[0].getAttribute("href")).toBe(proofURL);
});

it("#1576 T2：写真列は SNS 行の直下・ひとことより上で、API が proof_image_url を返しても証拠画像は出ず選択写真のみ最大4枚。「公式記録」ピルは出る", async () => {
  withGallery({ proof_url: proofURL, proof_image_url: proofImage, profile_photo_urls: [photoURL(1), photoURL(2), photoURL(3), photoURL(4), photoURL(5)] });
  await render();
  expect(snsRow()?.nextElementSibling).toBe(strip());
  expect(before(strip(), about()?.lastElementChild)).toBe(true);
  expect(about()?.lastElementChild?.textContent).toBe("一緒に速くなりましょう。");
  expect(stripImages().map((img) => img.getAttribute("src"))).toEqual([photoURL(1), photoURL(2), photoURL(3), photoURL(4)]);
  expect(stripImages()[0].getAttribute("alt")).toBe("テスト太郎の写真1");
  expect(about()?.querySelector('[data-testid="coach-proof-link"]')?.getAttribute("href")).toBe(proofURL);
});

it("#1598 T1・T2・T3：写真列は横スクロールせず、各写真が等幅で横幅いっぱいに広がる（高さ80px固定・切り抜き）", async () => {
  // 写真は最大4枚しか選択できない前提。1〜4枚のどれでも同じ規則で全幅を等分する。
  for (const count of [4, 1, 2, 3]) {
    withGallery({ profile_photo_urls: Array.from({ length: count }, (_, i) => photoURL(i + 1)) });
    await render();
    expect(cls(strip())).toEqual(expect.arrayContaining(["flex", "flex-nowrap", "gap-2"]));
    for (const banned of ["flex-wrap", "overflow-x-auto", "overscroll-x-contain", "[scrollbar-width:none]"]) {
      expect(cls(strip())).not.toContain(banned);
    }
    expect(stripImages()).toHaveLength(count);
    for (const img of stripImages()) {
      expect(cls(img)).toEqual(expect.arrayContaining(["h-20", "w-full", "object-cover"]));
      for (const banned of ["w-auto", "max-w-none", "object-contain"]) expect(cls(img)).not.toContain(banned);
    }
    for (const li of strip()?.children ?? []) {
      expect(cls(li)).toEqual(expect.arrayContaining(["min-w-0", "flex-1"]));
      expect(cls(li)).not.toContain("shrink-0");
      expect(cls(li.querySelector("button"))).toContain("w-full");
    }
    await act(async () => root.unmount());
    root = createRoot(container);
  }
});

it("#1576 T2：写真が無ければ写真列を出さない。証拠画像だけでも出さず、写真だけなら写真だけを出す", async () => {
  await render();
  expect(strip()).toBeNull();
  await act(async () => root.unmount());
  root = createRoot(container);
  withGallery({ proof_image_url: proofImage, profile_photo_urls: [] });
  await render();
  expect(strip()).toBeNull();
  await act(async () => root.unmount());
  root = createRoot(container);
  withGallery({ profile_photo_urls: [photoURL(1)] });
  await render();
  expect(stripImages().map((img) => img.getAttribute("src"))).toEqual([photoURL(1)]);
});

it("#1413 T11（補足3・4・5）：タップで拡大表示が滑らかに開き、上部に ○/総数、前後へスライドで移れて、Esc・閉じる・背景タップで滑らかに閉じる", async () => {
  withGallery({ profile_photo_urls: [photoURL(1), photoURL(2), photoURL(3)] });
  await render();
  await act(async () => (strip()?.querySelectorAll("button")[0] as HTMLButtonElement).click());
  // 開くときは透明→不透明の opacity トランジションで出す（瞬時に切り替えない。実ブラウザでの見え方は PR の動画・画像で確認）。
  const dialog = lightbox();
  expect(dialog?.getAttribute("role")).toBe("dialog");
  expect(cls(dialog)).toEqual(expect.arrayContaining(["fixed", "inset-0", "bg-black/90", "transition-opacity"]));
  await frames();
  expect(lightbox()?.getAttribute("data-state")).toBe("open");
  expect(cls(lightbox())).toContain("opacity-100");
  expect(lightboxCounter()).toBe("1/3");
  // 画像は contain で、上下に余白を残した領域の中に収める（補足5）。
  const cells = [...(lightbox()?.querySelector('[data-testid="coach-photo-lightbox-track"]')?.children ?? [])];
  expect(cells).toHaveLength(3);
  expect(cls(cells[0].querySelector("img"))).toEqual(expect.arrayContaining(["max-h-full", "max-w-full", "object-contain"]));
  expect(cells[0].className).toMatch(/py-\[max\(15dvh/);
  // 前後の移動はトラックの transform のトランジション（瞬時に切り替えない）。
  const track = () => lightbox()?.querySelector<HTMLElement>('[data-testid="coach-photo-lightbox-track"]');
  expect(cls(track())).toContain("transition-transform");
  const next = () => [...(lightbox()?.querySelectorAll("button") ?? [])].find((b) => b.getAttribute("aria-label") === "次の画像") as HTMLButtonElement;
  const prev = () => [...(lightbox()?.querySelectorAll("button") ?? [])].find((b) => b.getAttribute("aria-label") === "前の画像") as HTMLButtonElement;
  expect(prev().disabled).toBe(true);
  await act(async () => next().click());
  expect(track()?.style.transform).toBe("translateX(calc(-100% + 0px)) translateY(0px)");
  expect(lightboxCounter()).toBe("2/3");
  await act(async () => window.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowRight" })));
  expect(lightboxCounter()).toBe("3/3");
  expect(next().disabled).toBe(true);
  await act(async () => prev().click());
  expect(lightboxCounter()).toBe("2/3");
  // 横スワイプは指に追従し（追従中はトランジションなし）、離すと隣へ移る。
  await act(async () => {
    lightbox()?.dispatchEvent(new TouchEvent("touchstart", { bubbles: true, touches: [{ clientX: 300, clientY: 300 } as Touch] }));
    lightbox()?.dispatchEvent(new TouchEvent("touchmove", { bubbles: true, touches: [{ clientX: 220, clientY: 302 } as Touch] }));
  });
  expect(track()?.style.transform).toBe("translateX(calc(-100% - 80px)) translateY(0px)");
  expect(cls(track())).not.toContain("transition-transform");
  await act(async () => lightbox()?.dispatchEvent(new TouchEvent("touchend", { bubbles: true, touches: [] })));
  expect(lightboxCounter()).toBe("3/3");
  // Esc で閉じる：まず閉じた形へトランジションし、遷移の後で消える。
  await act(async () => window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape" })));
  expect(lightbox()?.getAttribute("data-state")).toBe("closed");
  expect(cls(lightbox())).toContain("opacity-0");
  await waitLightboxClose();
  expect(lightbox()).toBeNull();
  // 閉じるボタン・背景タップでも閉じる。
  for (const how of ["button", "backdrop"] as const) {
    await act(async () => (strip()?.querySelectorAll("button")[1] as HTMLButtonElement).click());
    await frames();
    expect(lightboxCounter()).toBe("2/3");
    if (how === "button") {
      const close = [...(lightbox()?.querySelectorAll("button") ?? [])].find((b) => b.getAttribute("aria-label") === "閉じる") as HTMLButtonElement;
      await act(async () => close.click());
    } else {
      const cell = lightbox()?.querySelector('[data-testid="coach-photo-lightbox-track"]')?.children[1] as HTMLElement;
      await act(async () => cell.click());
    }
    await waitLightboxClose();
    expect(lightbox()).toBeNull();
  }
});

it("#1413 T11：写真が1枚だけなら前後ボタンを出さず、カウンタは 1/1", async () => {
  withGallery({ profile_photo_urls: [photoURL(1)] });
  await render();
  await act(async () => (strip()?.querySelector("button") as HTMLButtonElement).click());
  expect(lightboxCounter()).toBe("1/1");
  expect([...(lightbox()?.querySelectorAll("button") ?? [])].map((b) => b.getAttribute("aria-label"))).toEqual(["閉じる"]);
});

it("#1513 V1・V2・V3：カウンタは text-2xl で大きく、前後ボタンは hidden md:flex でPC表示だけになり、クリック移動は従来どおり", async () => {
  withGallery({ profile_photo_urls: [photoURL(1), photoURL(2), photoURL(3)] });
  await render();
  await act(async () => (strip()?.querySelector("button") as HTMLButtonElement).click());
  await frames();
  const counter = document.body.querySelector('[data-testid="coach-photo-lightbox-counter"]');
  expect(lightboxCounter()).toBe("1/3");
  expect(cls(counter)).toEqual(expect.arrayContaining(["text-2xl", "font-semibold", "tabular-nums"]));
  expect(cls(counter)).not.toContain("text-base");
  const btn = (label: string) => lightbox()?.querySelector<HTMLButtonElement>(`button[aria-label="${label}"]`) ?? null;
  const prev = btn("前の画像");
  const next = btn("次の画像");
  expect(prev).not.toBeNull();
  expect(next).not.toBeNull();
  for (const b of [prev!, next!]) {
    expect(cls(b)).toEqual(expect.arrayContaining(["hidden", "md:flex", "size-11", "rounded-full", "bg-black/50", "disabled:opacity-30"]));
    expect(cls(b)).not.toContain("flex");
  }
  expect(prev!.disabled).toBe(true);
  expect(next!.disabled).toBe(false);
  await act(async () => next!.click());
  expect(lightboxCounter()).toBe("2/3");
  await act(async () => next!.click());
  expect(lightboxCounter()).toBe("3/3");
  expect(next!.disabled).toBe(true);
  await act(async () => prev!.click());
  expect(lightboxCounter()).toBe("2/3");
});

it("#1513 V4：写真が1枚だけなら前後ボタンは無く、カウンタは 1/1 で text-2xl", async () => {
  withGallery({ profile_photo_urls: [photoURL(1)] });
  await render();
  await act(async () => (strip()?.querySelector("button") as HTMLButtonElement).click());
  expect(lightboxCounter()).toBe("1/1");
  const labels = [...(lightbox()?.querySelectorAll("button") ?? [])].map((b) => b.getAttribute("aria-label"));
  expect(labels).toEqual(["閉じる"]);
  const counter = document.body.querySelector('[data-testid="coach-photo-lightbox-counter"]');
  expect(cls(counter)).toContain("text-2xl");
  expect(cls(counter)).not.toContain("text-base");
});

it("本体 #1491 T1：pinchViewAt は中点の下の点を留める x/y を返し、中心でつまむと x/y を変えない", () => {
  expect(pinchViewAt({ scale: 1, x: 0, y: 0 }, { x: 0, y: 0 }, 3)).toEqual({ scale: 3, x: 0, y: 0 });
  expect(pinchViewAt({ scale: 1, x: 0, y: 0 }, { x: 40, y: -20 }, 2)).toEqual({ scale: 2, x: -40, y: 20 });
  // 拡大中（2倍・x=−40）から同じ点でさらに4倍へ：点 p = (40 − (−40)) / 2 = 40、x = 40 − 4×40 = −120。
  expect(pinchViewAt({ scale: 2, x: -40, y: 20 }, { x: 40, y: -20 }, 4)).toEqual({ scale: 4, x: -120, y: 60 });
  // 縮小（ピンチイン）でも同じ点が留まる。
  expect(pinchViewAt({ scale: 4, x: -120, y: 60 }, { x: 40, y: -20 }, 2)).toEqual({ scale: 2, x: -40, y: 20 });
  // 留まることの確認：画面上の位置 = x + scale·p が focal に一致する。
  const start = { scale: 1.5, x: 12, y: -7 };
  const focal = { x: -33, y: 51 };
  const p = { x: (focal.x - start.x) / start.scale, y: (focal.y - start.y) / start.scale };
  const next = pinchViewAt(start, focal, 3.2);
  expect(next.x + next.scale * p.x).toBeCloseTo(focal.x, 10);
  expect(next.y + next.scale * p.y).toBeCloseTo(focal.y, 10);
});

const zoomTrack = () => lightbox()!.querySelector<HTMLElement>('[data-testid="coach-photo-lightbox-track"]')!;
const zoomImage = () => zoomTrack().querySelector<HTMLImageElement>('[aria-hidden="false"] img')!;
const lightboxButton = (label: string) => lightbox()!.querySelector<HTMLButtonElement>(`button[aria-label="${label}"]`);

function expectZoom(scale: number, x = 0, y = 0) {
  const expected = document.createElement("img").style;
  expected.transform = `translate(${x}px, ${y}px) scale(${scale})`;
  expect(zoomImage().style.transform).toBe(expected.transform);
}

function touchLightbox(type: string, ...points: [number, number][]) {
  const event = new TouchEvent(type, {
    bubbles: true,
    cancelable: true,
    touches: points.map(([clientX, clientY]) => ({ clientX, clientY }) as Touch),
  });
  lightbox()!.dispatchEvent(event);
  return event;
}

async function openZoomGallery(extra: Record<string, unknown> = { profile_photo_urls: [photoURL(1), photoURL(2)] }) {
  withGallery({ ...extra });
  await render();
  await act(async () => strip()!.querySelector("button")!.click());
  await frames();
  // jsdom は画像のレイアウトを計算しないので、パンのクランプに使う寸法を与える。
  Object.defineProperties(zoomImage(), { clientWidth: { value: 300 }, clientHeight: { value: 200 } });
  // つまんだ位置の計算（本体 #1491）に使う描画中の矩形。各画像は 300×200 で、レイアウト上の中心は (150, 100)。
  // ブラウザと同じく transform（translate と中心原点の scale）を反映した矩形を返す。
  for (const img of zoomTrack().querySelectorAll<HTMLImageElement>("img")) mockZoomRect(img);
}

function mockZoomRect(img: HTMLImageElement, center = { x: 150, y: 100 }, size = { width: 300, height: 200 }) {
  img.getBoundingClientRect = () => {
    const m = /translate\((-?[\d.]+)px(?:, (-?[\d.]+)px)?\) scale\(([\d.]+)\)/.exec(img.style.transform);
    const x = m ? Number(m[1]) : 0;
    const y = m?.[2] ? Number(m[2]) : 0;
    const scale = m ? Number(m[3]) : 1;
    const width = size.width * scale;
    const height = size.height * scale;
    const left = center.x + x - width / 2;
    const top = center.y + y - height / 2;
    return { left, top, width, height, right: left + width, bottom: top + height, x: left, y: top, toJSON: () => ({}) } as DOMRect;
  };
}

async function pinchOut() {
  await act(async () => {
    touchLightbox("touchstart", [100, 100], [200, 100]);
    touchLightbox("touchmove", [50, 100], [250, 100]);
    touchLightbox("touchend");
  });
}

it("#1459 Z1：ピンチはスライドの追従を取り消し、表示中の画像だけを最大4倍まで拡大する", async () => {
  await openZoomGallery();
  await act(async () => {
    touchLightbox("touchstart", [200, 100]);
    touchLightbox("touchmove", [120, 100]);
  });
  expect(zoomTrack().style.transform).toBe("translateX(calc(0% - 80px)) translateY(0px)");
  await act(async () => { touchLightbox("touchstart", [120, 100], [220, 100]); });
  expect(zoomTrack().style.transform).toBe("translateX(calc(0% + 0px)) translateY(0px)");
  await act(async () => {
    expect(touchLightbox("touchmove", [70, 100], [270, 100]).defaultPrevented).toBe(true);
  });
  // つまんだ中点 (170, 100) は画像の中心 (150, 100) から右に 20px。その点が中点の下に留まるよう左へ寄せる（本体 #1491）。
  expectZoom(2, -20);
  await act(async () => {
    touchLightbox("touchmove", [0, 100], [600, 100]);
    touchLightbox("touchend");
  });
  expectZoom(4, -60);
  expect(zoomTrack().querySelector<HTMLImageElement>('[aria-hidden="true"] img')!.style.transform).toBe("");
  expect(lightboxCounter()).toBe("1/2");
});

it("本体 #1491 P1：つまんだ位置を中心に拡大し、その点が指の中点の下に留まる", async () => {
  await openZoomGallery();
  // 画像の左上寄り (90, 60)（中心から -60, -40）を中点にして2倍へ。
  await act(async () => {
    touchLightbox("touchstart", [70, 60], [110, 60]);
    touchLightbox("touchmove", [50, 60], [130, 60]);
  });
  expectZoom(2, 60, 40);
  // 中点の下の点（画像の中心から -60, -40）は、画面上で 150 + 60 + 2×(-60) = 90、100 + 40 + 2×(-40) = 60 のまま。
  const rect = zoomImage().getBoundingClientRect();
  expect(rect.left + rect.width / 2 + 2 * -60).toBe(90);
  expect(rect.top + rect.height / 2 + 2 * -40).toBe(60);
  // 続けて3倍へ。同じ点がまだ中点の下にある。
  await act(async () => { touchLightbox("touchmove", [30, 60], [150, 60]); });
  expectZoom(3, 120, 80);
  await act(async () => { touchLightbox("touchend"); });
  // 拡大した状態から別の位置でつまみ直しても、そこを中心に拡大する（開始時の x/y を引き継ぐ）。
  // 中点 (210, 120) の下の点は、画像の中心から ((210 − 150) − 120) / 3 = −20、((120 − 100) − 80) / 3 = −20。
  // 4倍で x = 60 − 4×(−20) = 140、y = 20 − 4×(−20) = 100。
  await act(async () => {
    touchLightbox("touchstart", [180, 120], [240, 120]);
    touchLightbox("touchmove", [170, 120], [250, 120]);
    touchLightbox("touchend");
  });
  expectZoom(4, 140, 100);
});

it("本体 #1491 P2：端をつまんで拡大しても、倍率は4倍まで・移動は画像の端が抜けない範囲までに収まる", async () => {
  await openZoomGallery();
  // 右下の角 (300, 200) を中心に大きく広げる。計算上は 10倍・x/y は −1350／−900 になるが、4倍・±450／±300 に収まる。
  await act(async () => {
    touchLightbox("touchstart", [290, 200], [310, 200]);
    touchLightbox("touchmove", [200, 200], [400, 200]);
  });
  expectZoom(4, -450, -300);
  // 1倍まで戻すと位置も中央に戻る（従来どおり）。
  await act(async () => {
    touchLightbox("touchmove", [295, 200], [305, 200]);
    touchLightbox("touchend");
  });
  expectZoom(1);
});

it("本体 #1491：画像の中心でつまんだときは、従来どおり位置は動かず倍率だけが変わる", async () => {
  await openZoomGallery();
  await pinchOut();
  expectZoom(2);
});

it("#1459 Z2：ピンチから1本指に移っても画像は飛ばず、拡大中のドラッグはパンだけを行う", async () => {
  await openZoomGallery();
  await act(async () => {
    touchLightbox("touchstart", [100, 100], [200, 100]);
    touchLightbox("touchmove", [50, 100], [250, 100]);
    touchLightbox("touchend", [250, 100]);
    touchLightbox("touchmove", [250, 100]);
  });
  expectZoom(2);
  await act(async () => {
    touchLightbox("touchmove", [170, 115]);
    touchLightbox("touchend");
  });
  expectZoom(2, -80, 15);
  await act(async () => {
    touchLightbox("touchstart", [300, 200]);
    touchLightbox("touchmove", [50, 310]);
    touchLightbox("touchend");
  });
  expectZoom(2, -150, 100);
  expect(lightboxCounter()).toBe("1/2");
});

it("#1459 Z3：ピンチインで1倍に戻ると、次の横スワイプで写真を切り替えられる", async () => {
  await openZoomGallery();
  await pinchOut();
  await act(async () => {
    touchLightbox("touchstart", [100, 100], [200, 100]);
    touchLightbox("touchmove", [125, 100], [165, 100]);
    touchLightbox("touchend", [165, 100]);
    touchLightbox("touchmove", [65, 100]);
    touchLightbox("touchend");
  });
  expectZoom(1);
  expect(lightboxCounter()).toBe("1/2");
  await act(async () => {
    touchLightbox("touchstart", [200, 100]);
    touchLightbox("touchmove", [120, 100]);
  });
  await act(async () => { touchLightbox("touchend"); });
  expect(lightboxCounter()).toBe("2/2");
});

it("#1459 Z4：次ボタンで写真を切り替えると拡大率とパンがリセットされる", async () => {
  await openZoomGallery();
  await pinchOut();
  await act(async () => {
    touchLightbox("touchstart", [200, 150]);
    touchLightbox("touchmove", [150, 140]);
    touchLightbox("touchend");
  });
  expectZoom(2, -50, -10);
  await act(async () => lightboxButton("次の画像")!.click());
  expect(zoomImage().getAttribute("src")).toBe(photoURL(2));
  expectZoom(1);
  await pinchOut();
  expectZoom(2);
  await act(async () => window.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowLeft" })));
  expect(zoomImage().getAttribute("src")).toBe(photoURL(1));
  expectZoom(1);
});

it.each(["閉じる", "Escape"])("#1459 Z5：拡大中は背景で閉じず %s で閉じられ、開き直すと1倍になる", async (how) => {
  await openZoomGallery();
  await pinchOut();
  const backdrop = zoomImage().parentElement!;
  await act(async () => backdrop.click());
  expect(lightbox()!.getAttribute("data-state")).toBe("open");
  await act(async () => backdrop.click());
  expect(lightbox()!.getAttribute("data-state")).toBe("open");
  await act(async () => {
    if (how === "Escape") window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape" }));
    else lightboxButton(how)!.click();
  });
  expect(lightbox()!.getAttribute("data-state")).toBe("closed");
  await waitLightboxClose();
  expect(lightbox()).toBeNull();
  const thumb = strip()!.querySelector("button")!;
  expect(document.activeElement).toBe(thumb);
  await act(async () => thumb.click());
  expectZoom(1);
});

it("#1459 Z7：写真1枚だけでもピンチとパンを使える", async () => {
  await openZoomGallery({ profile_photo_urls: [photoURL(1)] });
  expect(lightboxCounter()).toBe("1/1");
  expect(lightboxButton("前の画像")).toBeNull();
  expect(lightboxButton("次の画像")).toBeNull();
  expect(zoomImage().getAttribute("src")).toBe(photoURL(1));
  await pinchOut();
  expectZoom(2);
  await act(async () => {
    touchLightbox("touchstart", [200, 100]);
    touchLightbox("touchmove", [120, 130]);
    touchLightbox("touchend");
  });
  expectZoom(2, -80, 30);
  expect(lightboxCounter()).toBe("1/1");
});

it("#1413：2人のスライドで写真列のあるコーチ・無いコーチが混ざっても、各スライドに自分の写真列だけが出る（#1406 の高さ揃えと干渉しない）", async () => {
  mockTwo(() => ({ ...second }));
  apiFetch.mockImplementation(async (path: string) => {
    if (path === `/v1/coaches/${coach.id}`) return { ...coach, proof_url: proofURL, proof_image_url: proofImage, profile_photo_urls: [photoURL(1)] };
    if (path === `/v1/coaches/${second.id}`) return { ...second };
    throw new Error(`unexpected ${path}`);
  });
  await renderIDs(twoIDs);
  expect(slides()).toHaveLength(2);
  // 証拠画像は出さず、選択写真1枚だけ（本体 #1576）。
  expect(slides()[0].querySelectorAll('[data-testid="coach-photo-strip"] img')).toHaveLength(1);
  expect(slides()[1].querySelector('[data-testid="coach-photo-strip"]')).toBeNull();
  expect(slides()[1].querySelector('[data-testid="coach-sns-row"]')).toBeNull();
  // 写真列はスライドの中（section の中）にあり、スクロールする領域の外に置かない。
  expect(scroller()?.contains(slides()[0].querySelector('[data-testid="coach-photo-strip"]') ?? null)).toBe(true);
});

it("#1413：英語表示では「公式記録」と alt・ボタン名を英語で出す", async () => {
  installEnglish(en);
  setActiveLocale("en");
  withGallery({ proof_url: proofURL, proof_image_url: proofImage, profile_photo_urls: [photoURL(1)] });
  await render();
  expect(about()?.querySelector('[data-testid="coach-proof-link"]')?.textContent).toContain("Official record");
  expect(stripImages()).toHaveLength(1);
  expect(stripImages()[0].getAttribute("alt")).toContain("Photo 1 of");
});

// 本体 #1502：1倍のときは下スワイプで閉じる。縦の追従量はトラックの translateY に出る。
const trackPull = () => /translateY\((-?[\d.]+)px\)/.exec(zoomTrack().style.transform)?.[1];

async function swipe(...moves: [number, number][]) {
  await act(async () => {
    touchLightbox("touchstart", [150, 100]);
    for (const p of moves) touchLightbox("touchmove", p);
  });
}

async function release() {
  await act(async () => { touchLightbox("touchend"); });
}

describe("本体 #1502 下スワイプで閉じる", () => {
  it("D1：下へ120px引くと写真が追従し、離すと閉じて表示していた写真のサムネイルへフォーカスが戻る", async () => {
    await openZoomGallery({ profile_photo_urls: [photoURL(1), photoURL(2), photoURL(3)] });
    await act(async () => lightboxButton("次の画像")!.click());
    expect(lightboxCounter()).toBe("2/3");
    await swipe([150, 160], [150, 220]);
    expect(zoomTrack().style.transform).toBe("translateX(calc(-100% + 0px)) translateY(120px)");
    expect(cls(zoomTrack())).not.toContain("transition-transform");
    await release();
    expect(lightbox()!.getAttribute("data-state")).toBe("closed");
    expect(lightboxCounter()).toBe("2/3");
    await waitLightboxClose();
    expect(lightbox()).toBeNull();
    expect(document.activeElement).toBe(strip()!.querySelectorAll("button")[1]);
  });

  it("D2：80px未満（40px）で離すと閉じずに元の位置へ戻る", async () => {
    await openZoomGallery();
    await swipe([150, 140]);
    expect(trackPull()).toBe("40");
    await release();
    expect(trackPull()).toBe("0");
    expect(cls(zoomTrack())).toContain("transition-transform");
    expect(lightbox()!.getAttribute("data-state")).toBe("open");
    expect(lightboxCounter()).toBe("1/2");
  });

  it("D3：120px引いてから40pxの位置まで戻して離すと閉じない（最終位置で判定）", async () => {
    await openZoomGallery();
    await swipe([150, 220], [150, 140]);
    expect(trackPull()).toBe("40");
    await release();
    expect(lightbox()!.getAttribute("data-state")).toBe("open");
    expect(trackPull()).toBe("0");
  });

  it("D4：上スワイプは追従せず閉じない。上向きで確定したタッチは下へ動かしても閉じる操作にならない", async () => {
    await openZoomGallery();
    await swipe([150, 40], [150, -20]);
    expect(trackPull()).toBe("0");
    await release();
    expect(lightbox()!.getAttribute("data-state")).toBe("open");
    expect(lightboxCounter()).toBe("1/2");
    await swipe([150, 90], [150, 220]);
    expect(trackPull()).toBe("0");
    await release();
    expect(lightbox()!.getAttribute("data-state")).toBe("open");
    expect(lightboxCounter()).toBe("1/2");
  });

  it("D5：横が支配的な斜めは写真を切り替え、縦が支配的な斜めは閉じる", async () => {
    await openZoomGallery();
    await swipe([70, 130]);
    expect(trackPull()).toBe("0");
    await release();
    expect(lightboxCounter()).toBe("2/2");
    expect(lightbox()!.getAttribute("data-state")).toBe("open");
    await swipe([170, 220]);
    expect(trackPull()).toBe("120");
    await release();
    expect(lightbox()!.getAttribute("data-state")).toBe("closed");
    expect(lightboxCounter()).toBe("2/2");
    await waitLightboxClose();
    expect(lightbox()).toBeNull();
  });

  it("D6：2倍に拡大中の下ドラッグはパンだけで閉じない", async () => {
    await openZoomGallery();
    await pinchOut();
    expectZoom(2);
    await swipe([150, 220]);
    await release();
    expectZoom(2, 0, 100);
    expect(trackPull()).toBe("0");
    expect(lightbox()!.getAttribute("data-state")).toBe("open");
    expect(lightboxCounter()).toBe("1/2");
  });

  it("D7：写真が1枚だけでも下スワイプで閉じられる", async () => {
    await openZoomGallery({ profile_photo_urls: [photoURL(1)] });
    expect(lightboxCounter()).toBe("1/1");
    expect(lightboxButton("次の画像")).toBeNull();
    await swipe([150, 220]);
    await release();
    expect(lightbox()!.getAttribute("data-state")).toBe("closed");
    await waitLightboxClose();
    expect(lightbox()).toBeNull();
  });

  it("D8：下へ120px引いた後の touchcancel では閉じず、元の位置へ戻る", async () => {
    await openZoomGallery();
    await swipe([150, 220]);
    expect(trackPull()).toBe("120");
    await act(async () => { touchLightbox("touchcancel"); });
    expect(trackPull()).toBe("0");
    expect(lightbox()!.getAttribute("data-state")).toBe("open");
    await release();
    expect(lightbox()!.getAttribute("data-state")).toBe("open");
  });

  it("D9：下スワイプ中に2本目の指が触れると追従を取り消し、離しても閉じない", async () => {
    await openZoomGallery();
    await swipe([150, 220]);
    await act(async () => { touchLightbox("touchstart", [150, 220], [250, 220]); });
    expect(trackPull()).toBe("0");
    await act(async () => { touchLightbox("touchmove", [150, 260]); });
    expect(trackPull()).toBe("0");
    await release();
    expect(lightbox()!.getAttribute("data-state")).toBe("open");
    expect(lightboxCounter()).toBe("1/2");
  });

  it("D10：スナップバック直後の背景クリック1回は無視し、次の背景クリックで閉じる", async () => {
    await openZoomGallery();
    await swipe([150, 140]);
    await release();
    const backdrop = zoomImage().parentElement!;
    await act(async () => backdrop.click());
    expect(lightbox()!.getAttribute("data-state")).toBe("open");
    await act(async () => backdrop.click());
    expect(lightbox()!.getAttribute("data-state")).toBe("closed");
    await waitLightboxClose();
    expect(lightbox()).toBeNull();
  });
});

// 本体 #1601 T-A4〜T-A6：特集ページの紹介バナーは、受付中かつ標準／プレミアムのどちらかの価格があるコーチがいるときだけ出す。
// 3,000円以上の条件は旧固定額クーポンの名残で、2026-12-19 の運営者決定で外した（穴調査 11-7・13-7）。
const referralBanner = () => container.querySelector('a[href="/referral"]');
it("#1601 T-A4・#1612：受付中で標準3,000円ちょうどのコーチがいれば、タイトルだけの紹介バナーを出す", async () => {
  apiFetch.mockImplementation(async () => ({ ...coach, review_price_yen: 3000 }));
  await render();
  expect(referralBanner()?.textContent).toContain("友達もあなたも20%OFF！");
  expect(referralBanner()?.textContent).not.toContain("友達の初回購入は20%OFF・あなたには友達1人ごとに20%OFFクーポン1枚・有効化から6か月有効・本人だけ使える・1回の申込みに1枚まで・紹介コードとの併用はできない");
  expect(before(referralBanner(), lead())).toBe(true);
});

it("受付中で標準1,000円だけのコーチでも紹介バナーを出す（3,000円条件の廃止、2026-12-19 運営者決定）", async () => {
  apiFetch.mockImplementation(async () => ({ ...coach, review_price_yen: 1000, premium_price_yen: null }));
  await render();
  expect(referralBanner()).not.toBeNull();
});

it("#1601 T-A4：受付中でプレミアムだけ3,000円以上でも紹介バナーを出す", async () => {
  apiFetch.mockImplementation(async () => ({ ...coach, review_price_yen: 1000, premium_price_yen: 3000 }));
  await render();
  expect(referralBanner()).not.toBeNull();
});

it("#1601 T-A5：3,000円以上でも受付停止中だけなら紹介バナーを出さない", async () => {
  apiFetch.mockImplementation(async () => ({ ...coach, on_duty: false, review_price_yen: 8000, premium_price_yen: 8000 }));
  await render();
  expect(referralBanner()).toBeNull();
});

it("#1601 T-A5：価格未設定・null のコーチだけでは紹介バナーを出さない", async () => {
  apiFetch.mockImplementation(async () => ({ ...coach, review_price_yen: undefined, premium_price_yen: null }));
  await render();
  expect(referralBanner()).toBeNull();
});

it("#1601 T-A6：取得エラー・0人のとき紹介バナーを出さない", async () => {
  apiFetch.mockImplementation(async () => { throw new Error("network"); });
  await render();
  expect(referralBanner()).toBeNull();
  await act(async () => root.unmount());
  root = createRoot(container);
  const { ApiRequestError } = await import("@/lib/api");
  apiFetch.mockImplementation(async () => { throw new ApiRequestError(404, { error: { code: "coach_not_public", message: "x" } }); });
  await render();
  expect(referralBanner()).toBeNull();
});

it("#1601 T-A6：複数コーチのうち表示中でない1人だけが該当しても紹介バナーを出す", async () => {
  mockTwo(() => ({ ...second, on_duty: true, review_price_yen: 3000 }));
  await renderIDs(twoIDs);
  expect(visibleName()).toBe("🇯🇵 テスト太郎");
  expect(referralBanner()).not.toBeNull();
});

// 一体型スライド（#1825）：FAQ は children で受け取り、コーチ1人分のパネルに入れる。
const { CoachingFaq } = await import("./coaching-faq");
const renderWithFaq = async (ids: string[]) => {
  await act(async () => root.render(<FeaturedCoachView coachIDs={ids}><CoachingFaq /></FeaturedCoachView>));
  await act(async () => { await Promise.resolve(); });
};

it("#1825：2人では横スクローラが1つだけで、各スライドに FAQ が1組ずつ入り見出し id が一意になる", async () => {
  mockTwo(() => ({ ...second }));
  await renderWithFaq(twoIDs);
  expect(container.querySelectorAll(".snap-x")).toHaveLength(1);
  expect(slides()).toHaveLength(2);
  const faqs = slides().map((slide) => slide.querySelector("[data-coaching-faq]"));
  expect(faqs.every(Boolean)).toBe(true);
  expect(faqs.map((faq) => faq?.querySelector("h2")?.id)).toEqual(["coaching-faq", "coaching-faq-2"]);
  expect(faqs.map((faq) => faq?.getAttribute("aria-labelledby"))).toEqual(["coaching-faq", "coaching-faq-2"]);
  for (const faq of faqs) expect(faq?.querySelectorAll("details")).toHaveLength(9);
  // 非表示スライドの FAQ も inert の対象。
  expect(slides()[1].hasAttribute("inert")).toBe(true);
  expect(slides()[1].getAttribute("aria-hidden")).toBe("true");
});

it("#1825：details を1枚で開閉すると他スライドの同じ質問も揃う", async () => {
  mockTwo(() => ({ ...second }));
  await renderWithFaq(twoIDs);
  const detailsOf = (slide: number) => [...slides()[slide].querySelectorAll<HTMLDetailsElement>("[data-coaching-faq] details")];
  await act(async () => {
    detailsOf(0)[1].open = true;
    detailsOf(0)[1].dispatchEvent(new Event("toggle"));
  });
  expect(detailsOf(1)[1].open).toBe(true);
  expect(detailsOf(1)[0].open).toBe(false);
  await act(async () => {
    detailsOf(1)[1].open = false;
    detailsOf(1)[1].dispatchEvent(new Event("toggle"));
  });
  expect(detailsOf(0)[1].open).toBe(false);
});

it("#1825：1人ではスライドなしで FAQ がパネルの下に単独表示される", async () => {
  await renderWithFaq([coach.id]);
  expect(slides()).toHaveLength(0);
  expect(container.querySelectorAll(".snap-x")).toHaveLength(0);
  const faq = container.querySelector("[data-coaching-faq]");
  expect(faq?.querySelector("h2")?.id).toBe("coaching-faq");
  expect(faq?.getAttribute("aria-labelledby")).toBe("coaching-faq");
  expect(before(container.querySelector('[data-testid="featured-offer-items"]'), faq)).toBe(true);
});

it("#1825：取得失敗・0人でも FAQ が表示される", async () => {
  apiFetch.mockImplementation(async () => { throw new Error("network"); });
  await renderWithFaq([coach.id]);
  expect(container.querySelector('[role="alert"]')?.textContent).toBe("読み込みに失敗しました");
  expect(container.querySelector("[data-coaching-faq]")).not.toBeNull();
  await act(async () => root.unmount());
  root = createRoot(container);
  const { ApiRequestError } = await import("@/lib/api");
  apiFetch.mockImplementation(async () => { throw new ApiRequestError(404, { error: { code: "coach_not_public", message: "x" } }); });
  await renderWithFaq([coach.id]);
  expect(container.textContent).toContain("このコーチは現在公開されていません。");
  expect(container.querySelector("[data-coaching-faq]")).not.toBeNull();
});

it("#1825：読み込み中は FAQ が描かれるが読み込み表示と並び、globals.css で隠れる形になる", async () => {
  apiFetch.mockReturnValue(new Promise(() => {}));
  await renderWithFaq([coach.id]);
  expect(container.querySelector(".page-loading-screen")).not.toBeNull();
  expect(container.querySelector("[data-coaching-faq]")).not.toBeNull();
  expect(slides()).toHaveLength(0);
});

// 本体 #2282：申込みフォームから戻ったとき（?coach=指定）はそのコーチから始める。
it("?coach=指定ではそのコーチのスライドから始まり、不明なidでは先頭から始まる", async () => {
  mockTwo(() => ({ ...second }));
  window.history.replaceState(null, "", `/coaching?coach=${second.id}`);
  await renderIDs(twoIDs);
  expect(visibleName()).toBe("🇯🇵 テスト次郎");
  expect(currentDot()).toBe(1);

  await act(async () => root.unmount());
  root = createRoot(container);
  window.history.replaceState(null, "", "/coaching?coach=unknown-id");
  await renderIDs(twoIDs);
  expect(visibleName()).toBe("🇯🇵 テスト太郎");
  expect(currentDot()).toBe(0);
});
