/** @vitest-environment jsdom */
import { act, createElement, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { installEnglish, setActiveLocale } from "@/lib/i18n";
import { en } from "@/lib/i18n-en";

// 本体 #1086 補足 S5・W9：特集ページには見本動画の節を出さない（API がコーチ詳細に demo_videos を返していても）。
// 「このコーチの診断で得られるもの」（見出しは本体 #1247、旧「添削で」）は本体 #1204 で特集ページにも出すことにした（プロフィールの後にプラン別、タイトルだけ）。
// コーチの追加項目は特集ページには出さない（2026-12-05 運営者指示）。プレミアムのチップは黒×金で濃く見せる。
// プレミアムの部分は、プレミアムを設定している（premium_price_yen が number の）コーチだけに出す（本体 #1242）。固定 CTA のプレミアムボタンと同じ条件。
const apiFetch = vi.fn();
vi.mock("@/lib/api", async (original) => ({ ...await original<typeof import("@/lib/api")>(), apiFetch: (...args: unknown[]) => apiFetch(...args) }));
vi.mock("@/components/auth-provider", () => ({ useAuth: () => ({ token: null, loading: false }) }));
vi.mock("next/navigation", () => ({ useSearchParams: () => new URLSearchParams(""), usePathname: () => "/coaching" }));
vi.mock("next/link", () => ({
  default: ({ children, href, ...props }: { children: ReactNode; href: string; onNavigate?: () => void }) => {
    delete (props as { onNavigate?: unknown }).onNavigate;
    return createElement("a", { href, ...props }, children);
  },
}));
const { FeaturedCoachView } = await import("./featured-coach-view");

const id = "2f6d0a8e-1111-4c2b-9a7e-3c332627b25f";
const coach = {
  id, name: "テスト太郎", name_en: null, photo_url: "https://img.example/c.jpg", tier: "coach",
  events: ["100m"], best_record: "100m 10.76", achievements: "", years: 5, sns_urls: [], hitokoto: "", on_duty: true, country_code: "JP",
  review_price_yen: 1000, plans: [], service_types: [], rating_count: 0, rating_average: 0,
  offer_items: ["スタート局面の詳しい分析"], demo_videos: [{ url: "https://example.com/demo.mp4" }],
};

let root: Root;
let container: HTMLDivElement;
beforeEach(() => {
  // 2人の並びが時間帯で回らないよう、ずらし量 0 の時間バケット（2026-12-04 15:00 JST）に固定する（本体 #1169）。
  vi.spyOn(Date, "now").mockReturnValue(Date.parse("2026-12-04T06:00:00.000Z"));
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  container = document.createElement("div"); document.body.appendChild(container); root = createRoot(container);
  apiFetch.mockReset();
  apiFetch.mockImplementation(async (path: string) => {
    if (path === `/v1/coaches/${id}`) return { ...coach };
    throw new Error(`unexpected ${path}`);
  });
});
afterEach(async () => { await act(async () => root.unmount()); container.remove(); setActiveLocale("ja"); vi.restoreAllMocks(); });

const fixed = ["良い点", "改善点", "おすすめのドリル", "コーチなら明日から何をするか"];
const premiumTitles = [
  "動画5本まで見てもらえる",
  "レース・スタート・後半・トレーニングのコメント",
  "全体のまとめ",
];
const render = async (ids: string[] = [id]) => {
  await act(async () => root.render(<FeaturedCoachView coachIDs={ids} />));
  await act(async () => { await Promise.resolve(); });
};
const offer = (scope: Element = container) => scope.querySelector('[data-testid="featured-offer-items"]');
const planTitles = (plan: "standard" | "premium", scope: Element = container) =>
  Array.from(scope.querySelectorAll(`[data-testid="featured-offer-items-${plan}"] ul > li`)).map((li) => li.textContent);
const planHeading = (plan: "standard" | "premium", scope: Element = container) => scope.querySelector(`[data-testid="featured-offer-items-${plan}"] h3`)?.textContent;
// プレミアムの部分（容器・小見出し・3チップの文言）が節に一切無く、節の見出しとスタンダード固定4項目は出ている（本体 #1242 §5-2）。
const expectNoPremium = (texts: { heading: string; premiumHeading: string; titles: string[]; standard: string[] }, scope: Element = container) => {
  const section = offer(scope);
  expect(section).not.toBeNull();
  expect(scope.querySelector('[data-testid="featured-offer-items-premium"]')).toBeNull();
  expect(section?.querySelector("h2")?.textContent).toBe(texts.heading);
  expect(Array.from(section?.querySelectorAll("h3") ?? []).map((h) => h.textContent)).not.toContain(texts.premiumHeading);
  for (const title of texts.titles) expect(section?.textContent).not.toContain(title);
  expect(section?.querySelectorAll("ul")).toHaveLength(1);
  expect(section?.children).toHaveLength(2);
  expect(planTitles("standard", scope)).toEqual(texts.standard);
};
const jaTexts = { heading: "このコーチの診断で得られるもの", premiumHeading: "プレミアム", titles: premiumTitles, standard: fixed };
const ctaLinks = () => Array.from(container.querySelectorAll('[data-testid="featured-cta"] a')).map((a) => a.getAttribute("href"));
const before = (a: Element | null | undefined, b: Element | null | undefined) => Boolean(a && b && a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING);
const mockCoaches = (...list: Record<string, unknown>[]) => apiFetch.mockImplementation(async (path: string) => {
  const found = list.find((c) => path === `/v1/coaches/${c.id}`);
  if (found) return { ...found };
  throw new Error(`unexpected ${path}`);
});

it("W9（本体 #1204 で置き換え）：特集ページに「得られるもの」節が出て、スタンダードは固定4項目だけ（追加項目は出さない）。見本動画は出ない", async () => {
  await render();
  expect(container.textContent).toContain("テスト太郎");
  expect(offer()?.querySelector("h2")?.textContent).toBe("このコーチの診断で得られるもの");
  expect(container.textContent).not.toContain("このコーチの添削で得られるもの");
  expect(planTitles("standard")).toEqual(fixed);
  expect(container.textContent).not.toContain("スタート局面の詳しい分析");
  // コーチ詳細の部品（coach-offer-items）とは別 testid。
  expect(container.querySelector('[data-testid="coach-offer-items"]')).toBeNull();
  // 見本動画は引き続き出さない。
  expect(container.querySelector('video[src="https://example.com/demo.mp4"]')).toBeNull();
  expect(container.querySelector("video")).toBeNull();
  expect(container.querySelector('[data-testid="coach-demo-videos"]')).toBeNull();
  expect(container.textContent).not.toContain("見本動画");
});

it("#1204 T2（#1247 で更新）：プロフィール → 流れ → 得られるもの → 固定 CTA の順で、節は1組・section を見出しでラベル付けし、リストで出す", async () => {
  mockCoaches({ ...coach, premium_price_yen: 6000 });
  await render();
  const about = container.querySelector('section[aria-labelledby="featured-about"]');
  const steps = container.querySelector('[data-testid="featured-steps"]');
  expect(container.querySelectorAll('[data-testid="featured-steps"]')).toHaveLength(1);
  expect(container.querySelector('[data-testid="featured-premium-steps"]')).toBeNull();
  expect(before(about, steps)).toBe(true);
  expect(before(steps, offer())).toBe(true);
  expect(before(about, offer())).toBe(true);
  expect(before(offer(), container.querySelector('[data-testid="featured-cta"]'))).toBe(true);
  expect(container.querySelectorAll('[data-testid="featured-offer-items"]')).toHaveLength(1);
  expect(offer()?.tagName).toBe("SECTION");
  const headingID = offer()?.getAttribute("aria-labelledby");
  expect(headingID && offer()?.querySelector("h2")?.id).toBe(headingID);
  expect(planHeading("standard")).toBe("スタンダード");
  expect(planHeading("premium")).toBe("プレミアム");
  expect(offer()?.querySelectorAll("ul")).toHaveLength(2);
  // スタンダードのチップはコーチ詳細の CoachOfferItems と同じ流儀（角丸・枠線・折り返し可）。
  const chip = container.querySelector('[data-testid="featured-offer-items-standard"] li');
  expect(chip?.className).toBe("max-w-full break-words rounded-lg border border-white/30 bg-white/5 px-3 py-1.5 text-slate-100");
  // プレミアムのチップは固定 CTA のプレミアムボタンと同じ黒グラデーション・金の枠・金の文字・影で、スタンダードより濃く見せる。
  const premiumChips = container.querySelectorAll('[data-testid="featured-offer-items-premium"] li');
  expect(premiumChips).toHaveLength(3);
  for (const li of premiumChips) {
    expect(li.classList.contains("max-w-full")).toBe(true);
    expect(li.className).toContain("bg-[linear-gradient(135deg,#0D0D0D,#2B2B2B)]");
    expect(li.className).toContain("border-[#C9A227]");
    expect(li.className).toContain("text-[#E8C766]");
    expect(li.className).toContain("shadow-[");
    expect(li.className).toContain("break-words");
  }
  expect(offer()?.querySelector("ul")?.className).toContain("flex-wrap");
  // 説明文・価格は書かない。
  expect(offer()?.textContent).not.toContain("¥");
  expect(offer()?.querySelectorAll("p")).toHaveLength(0);
});

it("#1204 T3：スタンダードは固定4項目だけで、追加項目の有無（あり・空配列・未定義）に関係なく同じ", async () => {
  for (const items of [["B 項目", "A 項目", "C 項目"], [], undefined]) {
    const c: Record<string, unknown> = { ...coach, offer_items: items, premium_price_yen: 6000 };
    if (items === undefined) delete c.offer_items;
    mockCoaches(c);
    await render();
    expect(planTitles("standard")).toEqual(fixed);
    expect(planTitles("premium")).toEqual(premiumTitles);
    expect(container.textContent).not.toContain("項目");
    await act(async () => root.unmount());
    root = createRoot(container);
  }
});

it("#1224 T4：プレミアムは指定の3タイトルを順に出し、旧タイトル・固定4項目・追加項目は混ざらない", async () => {
  mockCoaches({ ...coach, premium_price_yen: 6000 });
  await render();
  expect(planTitles("premium")).toEqual(premiumTitles);
  const premium = container.querySelector('[data-testid="featured-offer-items-premium"]')?.textContent ?? "";
  for (const title of ["グループごとの回答", ...fixed, "スタート局面の詳しい分析"]) expect(premium).not.toContain(title);
});

const second = { ...coach, id: "7c1e9b20-2222-4d3a-8b6f-5e4433221100", name: "テスト次郎", offer_items: ["中間疾走のピッチ分析"] };

it("#1204 T5：得られるものは各スライドに1組ずつあり、切り替えても所属とスタンダードの固定4項目は変わらない", async () => {
  mockCoaches({ ...coach, premium_price_yen: 6000 }, { ...second, premium_price_yen: 6000 });
  await render([coach.id, second.id]);
  const slides = Array.from(container.querySelectorAll('[data-testid="featured-slide"]'));
  expect(slides).toHaveLength(2);
  expect(container.querySelectorAll('[data-testid="featured-offer-items"]')).toHaveLength(2);
  const scroller = container.querySelector('[data-testid="featured-slides"]');
  const sections = slides.map(offer);
  const headingIDs = slides.map((slide, i) => {
    const section = sections[i];
    expect(scroller?.contains(section)).toBe(true);
    expect(slide.querySelectorAll('[data-testid="featured-offer-items"]')).toHaveLength(1);
    expect(planTitles("standard", slide)).toEqual(fixed);
    expect(planTitles("premium", slide)).toEqual(premiumTitles);
    expect(section?.textContent).not.toContain("中間疾走のピッチ分析");
    expect(section?.textContent).not.toContain("スタート局面の詳しい分析");
    const heading = section?.querySelector("h2");
    expect(heading?.id).toBeTruthy();
    expect(section?.getAttribute("aria-labelledby")).toBe(heading?.id);
    return heading?.id;
  });
  expect(new Set(headingIDs).size).toBe(2);
  const dots = container.querySelectorAll<HTMLButtonElement>('[data-testid="featured-dots"] button');
  await act(async () => dots[1].click());
  expect(dots[1].getAttribute("aria-current")).toBe("true");
  slides.forEach((slide, i) => expect(offer(slide)).toBe(sections[i]));
  await act(async () => dots[0].click());
  expect(dots[0].getAttribute("aria-current")).toBe("true");
  slides.forEach((slide, i) => expect(offer(slide)).toBe(sections[i]));
});

it("2人ともプレミアム未設定なら、どちらのスライドにもプレミアム節は出ない", async () => {
  mockCoaches({ ...coach, premium_price_yen: null }, second);
  await render([coach.id, second.id]);
  const slides = container.querySelectorAll('[data-testid="featured-slide"]');
  expect(slides).toHaveLength(2);
  for (const slide of slides) expectNoPremium(jaTexts, slide);
});

it("#1242 T6：プレミアム価格が null のコーチではプレミアムの小見出しと3タイトルを出さず、固定 CTA はスタンダード1つだけ", async () => {
  mockCoaches({ ...coach, premium_price_yen: null });
  await render();
  expectNoPremium(jaTexts);
  expect(ctaLinks()).toHaveLength(1);
  expect(ctaLinks()[0]).toContain("/coaching/new?");
});

it("#1242 N1：premium_price_yen が無い（古い API・未設定）コーチでもプレミアムの部分を出さず、固定 CTA もスタンダード1つだけ", async () => {
  await render();
  expectNoPremium(jaTexts);
  expect(ctaLinks()).toHaveLength(1);
});

it("#1242 N1（英語）：未設定のコーチでは英語表示でもプレミアムの英訳文言を出さない", async () => {
  installEnglish(en);
  setActiveLocale("en");
  mockCoaches({ ...coach, premium_price_yen: null });
  await render();
  expectNoPremium({
    heading: "What you get from this coach's diagnosis",
    premiumHeading: "Premium",
    titles: ["Have up to 5 videos reviewed", "Comments on your race, start, second half, and training", "Overall summary"],
    standard: [en["良い点"], en["改善点"], en["おすすめのドリル"], en["コーチなら明日から何をするか"]],
  });
});

it("#1242 N2：プレミアム節は設定ありのコーチに属し続け、切り替えに合わせて表示中のスライドとCTAが変わる", async () => {
  mockCoaches({ ...coach, premium_price_yen: 6000 }, { ...second, premium_price_yen: null });
  await render([coach.id, second.id]);
  const slides = container.querySelectorAll('[data-testid="featured-slide"]');
  expect(slides).toHaveLength(2);
  const [withPremium, withoutPremium] = slides;
  const premium = withPremium.querySelector('[data-testid="featured-offer-items-premium"]');
  expect(premium).not.toBeNull();
  const dots = container.querySelectorAll<HTMLButtonElement>('[data-testid="featured-dots"] button');
  const expectCurrent = (current: number) => {
    expect(dots[current].getAttribute("aria-current")).toBe("true");
    slides.forEach((slide, i) => {
      expect(slide.getAttribute("aria-hidden")).toBe(String(i !== current));
      expect(slide.hasAttribute("inert")).toBe(i !== current);
    });
    expect(withPremium.querySelector('[data-testid="featured-offer-items-premium"]')).toBe(premium);
    expect(planHeading("premium", withPremium)).toBe("プレミアム");
    expect(planTitles("premium", withPremium)).toEqual(premiumTitles);
    expect(planTitles("standard", withPremium)).toEqual(fixed);
    expectNoPremium(jaTexts, withoutPremium);
    expect(ctaLinks()).toHaveLength(current === 0 ? 2 : 1);
  };
  expectCurrent(0);
  await act(async () => dots[1].click());
  expectCurrent(1);
  await act(async () => dots[0].click());
  expectCurrent(0);
});

it("#1242 N3：受付停止中で null のコーチは、CTA の無効表示がスタンダード1つだけで、プレミアムの部分も出さない", async () => {
  mockCoaches({ ...coach, on_duty: false, premium_price_yen: null });
  await render();
  expectNoPremium(jaTexts);
  expect(container.querySelector('[data-testid="featured-cta"] a')).toBeNull();
  expect(container.querySelectorAll('[data-testid="featured-cta"] [aria-disabled="true"]')).toHaveLength(1);
});

it("#1204 T7：受付停止中のコーチでも節を出し、CTA は従来どおり無効表示", async () => {
  mockCoaches({ ...coach, on_duty: false, premium_price_yen: 6000 });
  await render();
  expect(planTitles("standard")).toEqual(fixed);
  expect(planTitles("premium")).toEqual(premiumTitles);
  expect(container.querySelector('[data-testid="featured-cta"] a')).toBeNull();
  expect(container.querySelectorAll('[data-testid="featured-cta"] [aria-disabled="true"]')).toHaveLength(2);
});

it("#1204 T9：英語表示では見出し・小見出し・固定4項目・プレミアム3タイトルが英語で、追加項目は出ない", async () => {
  installEnglish(en);
  setActiveLocale("en");
  mockCoaches({ ...coach, premium_price_yen: 6000 });
  await render();
  expect(offer()?.querySelector("h2")?.textContent).toBe("What you get from this coach's diagnosis");
  expect(planHeading("standard")).toBe("Standard");
  expect(planHeading("premium")).toBe("Premium");
  expect(planTitles("standard")).toEqual([en["良い点"], en["改善点"], en["おすすめのドリル"], en["コーチなら明日から何をするか"]]);
  expect(container.textContent).not.toContain("スタート局面の詳しい分析");
  expect(planTitles("standard").every((t) => t && !/[ぁ-んァ-ン一-龥]/.test(t))).toBe(true);
  expect(planTitles("premium")).toEqual([
    "Have up to 5 videos reviewed",
    "Comments on your race, start, second half, and training",
    "Overall summary",
  ]);
});
