/** @vitest-environment jsdom */
import { readFileSync } from "node:fs";
import path from "node:path";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { installEnglish, setActiveLocale } from "@/lib/i18n";
import { en } from "@/lib/i18n-en";

// 本体 #739 のバナー部品の描画テスト。CoachesView 側の順序もここで固定する。
const apiFetch = vi.fn();
const auth = { token: "tok" as string | null };
const params = { tab: null as string | null };
vi.mock("next/navigation", () => ({
  useRouter: () => ({ replace: vi.fn() }),
  useSearchParams: () => ({ get: () => params.tab }),
  usePathname: () => "/coaches",
}));
vi.mock("@/lib/api", async (original) => ({ ...await original<typeof import("@/lib/api")>(), apiFetch: (...args: unknown[]) => apiFetch(...args) }));
vi.mock("@/components/auth-provider", () => ({ useAuth: () => ({ token: auth.token, loading: false }) }));
vi.mock("./coach-list", async () => {
  const { useEffect } = await import("react");
  // 取得済みの一覧として振る舞う（本体 #804：初回取得が終わったら settled を知らせる）。
  return { CoachList: ({ onSettled }: { onSettled?: () => void }) => { useEffect(() => { onSettled?.(); }, [onSettled]); return <div>coach-list</div>; } };
});
vi.mock("./support-plan-list", async () => {
  const { useEffect } = await import("react");
  return { SupportPlanList: ({ onSettled }: { onSettled?: () => void }) => { useEffect(() => { onSettled?.(); }, [onSettled]); return <div>support-plan-list</div>; } };
});
const { ReferralBanner } = await import("./referral-banner");
const { CoachesView } = await import("./page-view");

// 本体 #1031：紹介特典を ¥500 クーポン（#1453 で ¥2,000）に変え、バナー・説明ページ・紹介カードの見出しを揃える。
// 旧見出し（1回無料・1,000円無料・無料チケット）はどこにも残さない。
const HEADLINE_JA = "友達もあなたも20%OFF！";
const OLD_HEADLINES_JA = ["2人に紹介すると、1回(1000円)無料！", "友達2人に紹介すると、1回分(1,000円)無料！", "友達2人に紹介すると、1回無料！"];
const BODY_JA = "購入すると、紹介コードが発行されます。友達が初回購入でそのコードを使うと友達は20%OFF、あなたには友達1人ごとに20%OFFクーポン1枚がプレゼントされます。";
const HEADLINE_EN = "20% OFF for your friend and for you!";
const OLD_HEADLINES_EN = ["Refer 2 people, get 1 free (¥1,000)!", "Refer two friends and get one free review (¥1,000)!", "Refer two friends and get a free review!"];
const CONDITIONS_JA = [
  "友達の初回購入で友達も20%OFF",
  "あなたにも友達1人ごとに20%OFFクーポン1枚",
  "有効化から6か月",
  "本人のみ",
  "1回の申込に1枚まで",
  "クーポンとの併用不可",
];
const CONDITIONS_EN = "Your friend gets 20% OFF their first purchase · you get one 20% OFF coupon per friend · valid 6 months after activation · recipient only · one per request · cannot combine with a coupon";
const BODY_EN = "When you make a purchase, you get a referral code. When a friend uses it on their first purchase, they get 20% OFF and you get one 20% OFF coupon for each friend.";

let root: Root;
let container: HTMLDivElement;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  container = document.createElement("div"); document.body.appendChild(container); root = createRoot(container);
  apiFetch.mockReset(); auth.token = "tok"; params.tab = null;
  apiFetch.mockResolvedValue({ application: null });
});
afterEach(async () => { await act(async () => root.unmount()); container.remove(); setActiveLocale("ja"); });

it("タイトルだけを表示し、条件行と本文は表示しない（本体 #1612 T1）", async () => {
  setActiveLocale("ja");
  await act(async () => root.render(<ReferralBanner />));
  const text = container.textContent ?? "";
  expect(text).toBe(HEADLINE_JA);
  for (const item of CONDITIONS_JA) expect(text).not.toContain(item);
  for (const old of OLD_HEADLINES_JA) expect(text).not.toContain(old);
  expect(text).not.toContain(BODY_JA);
});

it("バナー全体が /referral へのリンクである", async () => {
  setActiveLocale("ja");
  await act(async () => root.render(<ReferralBanner />));
  const link = container.querySelector('a[href="/referral"]');
  expect(link).not.toBeNull();
  expect(link?.getAttribute("aria-label")).toBe(HEADLINE_JA);
  expect(container.querySelector('a[href="/me"]')).toBeNull();
});

it("バナーはタイトル1行でも高さ（min-h-14）と横パディング・間隔を維持する（本体 #1612）", async () => {
  setActiveLocale("ja");
  await act(async () => root.render(<ReferralBanner />));
  const link = container.querySelector('a[href="/referral"]');
  for (const name of ["min-h-14", "px-3", "gap-2", "bg-yellow-400/70", "text-[#26262b]", "rounded-xl"]) {
    expect(link?.classList.contains(name)).toBe(true);
  }
  for (const name of ["h-12", "px-4", "gap-3"]) {
    expect(link?.classList.contains(name)).toBe(false);
  }
  expect(link?.classList.contains("p-4")).toBe(false);
});

// 本体 #1065 で 16px／390px以上18px にしたが、#1453 で見出しが「2,000円分」に伸びて 393px 幅で省略された。
// 本体 #1461：枠（h-14）はそのままで見出しを2px下げ、既定14px・390px以上で16px にする（実測は PR 本文）。
// クラスは空白区切りのトークン単位で確認する（min-[390px]:text-base と単独の text-base を取り違えないため）。
const HEADLINE_INCLUDES = ["text-sm", "min-[390px]:text-base", "block", "truncate", "text-center", "font-semibold"];
const HEADLINE_EXCLUDES = ["text-base", "text-[18px]", "min-[390px]:text-[18px]", "text-xs", "text-lg", "text-xl", "min-[390px]:text-xl"];
for (const [locale, expected] of [["ja", HEADLINE_JA], ["en", HEADLINE_EN]] as const) {
  it(`見出しは既定14px・390px以上で16pxの1行表示にする（本体 #1461、${locale}）`, async () => {
    if (locale === "en") installEnglish(en);
    setActiveLocale(locale);
    await act(async () => root.render(<ReferralBanner />));
    const headline = container.querySelector('a[href="/referral"] > span > span');
    expect(headline?.textContent).toBe(expected);
    const tokens = (headline?.getAttribute("class") ?? "").split(/\s+/).filter(Boolean);
    for (const name of HEADLINE_INCLUDES) expect(tokens).toContain(name);
    for (const name of HEADLINE_EXCLUDES) expect(tokens).not.toContain(name);
  });
}

it("見出しは左右アイコンの間で中央寄せにし、既存クラスと文言は変えない（本体 #1043）", async () => {
  setActiveLocale("ja");
  await act(async () => root.render(<ReferralBanner />));
  const headline = container.querySelector('a[href="/referral"] > span > span');
  expect(headline?.textContent).toBe(HEADLINE_JA);
  expect(headline?.classList.contains("text-center")).toBe(true);
  for (const name of ["block", "truncate", "text-sm", "font-semibold", "min-[390px]:text-base"]) {
    expect(headline?.classList.contains(name)).toBe(true);
  }
  // 外側の span は従来どおり左右アイコンの間の全幅を占める。
  const outer = headline?.parentElement;
  for (const name of ["min-w-0", "flex-1"]) expect(outer?.classList.contains(name)).toBe(true);
});

it("バナーの構造は変えず、アイコンは Gift が左端・ChevronRight が右端のまま（本体 #1043）", async () => {
  setActiveLocale("ja");
  await act(async () => root.render(<ReferralBanner />));
  const link = container.querySelector('a[href="/referral"]');
  expect(link?.getAttribute("aria-label")).toBe(HEADLINE_JA);
  for (const name of ["flex", "items-center", "min-h-14", "px-3", "gap-2", "bg-yellow-400/70", "text-[#26262b]", "rounded-xl"]) {
    expect(link?.classList.contains(name)).toBe(true);
  }
  expect(link?.classList.contains("justify-center")).toBe(false);
  const children = [...(link?.children ?? [])];
  expect(children).toHaveLength(3);
  expect(children[0].tagName.toLowerCase()).toBe("svg");
  expect(children[0].getAttribute("class")).toContain("lucide-gift");
  expect(children[0].getAttribute("class")).toContain("size-6");
  expect(children[1].tagName.toLowerCase()).toBe("span");
  expect(children[2].tagName.toLowerCase()).toBe("svg");
  expect(children[2].getAttribute("class")).toContain("lucide-chevron-right");
  expect(children[2].getAttribute("class")).toContain("size-5");
});

it("黄色地に濃色文字で、見出しはセミボールド・閉じるボタンなし", async () => {
  setActiveLocale("ja");
  await act(async () => root.render(<ReferralBanner />));
  const link = container.querySelector('a[href="/referral"]');
  expect(link?.className).toContain("bg-yellow-400/70");
  expect(link?.className).toContain("text-[#26262b]");
  const headline = [...(container.querySelectorAll("span") ?? [])].find((el) => el.textContent === HEADLINE_JA && el.querySelector("span") === null);
  expect(headline?.className).toContain("font-semibold");
  expect(container.querySelector("button")).toBeNull();
  expect(link?.textContent).not.toContain("×");
});

it("CoachesView ではバナーがタブ行より前に描画される", async () => {
  setActiveLocale("ja");
  await act(async () => root.render(<CoachesView />));
  await act(async () => { await Promise.resolve(); });
  const html = container.innerHTML;
  const bannerAt = html.indexOf(HEADLINE_JA);
  const tabsAt = html.indexOf("coach-list");
  expect(bannerAt).toBeGreaterThanOrEqual(0);
  expect(tabsAt).toBeGreaterThanOrEqual(0);
  expect(bannerAt).toBeLessThan(tabsAt);
  // DOM 順序でもバナーのリンクがタブより前にある。
  const link = container.querySelector('a[href="/referral"]');
  const tabs = container.querySelector('[role="tabpanel"], [role="tablist"]');
  expect(link).not.toBeNull();
  expect(tabs).not.toBeNull();
  expect(link!.compareDocumentPosition(tabs!)).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
});

it("英語表示ではタイトルの英訳だけが出て、条件行と本文は出ない（本体 #1612 T2）", async () => {
  installEnglish(en);
  setActiveLocale("en");
  await act(async () => root.render(<ReferralBanner />));
  const text = container.textContent ?? "";
  expect(text).toBe(HEADLINE_EN);
  expect(text).not.toContain(CONDITIONS_EN);
  expect(text).not.toContain(BODY_EN);
  expect(text).not.toContain(HEADLINE_JA);
  expect(text).not.toContain(BODY_JA);
  for (const old of OLD_HEADLINES_EN) expect(text).not.toContain(old);
  expect(container.querySelector('a[href="/referral"]')?.getAttribute("aria-label")).toBe(HEADLINE_EN);
});

it("バナー・説明ページ・紹介カードは同じ ¥2,000 クーポンの見出しで、旧見出しと「無料チケット」は残さない（本体 #1031）", () => {
  for (const old of OLD_HEADLINES_JA) expect(Object.hasOwn(en, old)).toBe(false);
  for (const old of OLD_HEADLINES_EN) expect(Object.values(en)).not.toContain(old);
  expect(en[HEADLINE_JA]).toBe(HEADLINE_EN);
  expect(en[BODY_JA]).toBe(BODY_EN);
  for (const file of ["app/coaches/referral-banner.tsx", "app/referral/page-view.tsx", "components/coaching-referral.tsx"]) {
    const source = readFileSync(path.resolve(process.cwd(), file), "utf8");
    expect(source).toContain(HEADLINE_JA);
    for (const old of OLD_HEADLINES_JA) expect(source).not.toContain(old);
    expect(source).not.toMatch(/L\("[^"]*無料チケット/);
  }
});

it("特集ページ以外の上余白は変えない：layout の main は py-6、一覧 CoachesView のルートに -mt-2 は付けない（本体 #1506 T2）", () => {
  const layout = readFileSync(path.resolve(process.cwd(), "app/layout.tsx"), "utf8");
  const main = layout.match(/<main className="([^"]*)"/)?.[1] ?? "";
  expect(main.split(/\s+/)).toContain("py-6");
  const view = readFileSync(path.resolve(process.cwd(), "app/coaches/page-view.tsx"), "utf8");
  const root = view.match(/<div className="(mx-auto max-w-md space-y-6[^"]*)"/)?.[1] ?? "";
  expect(root).not.toBe("");
  expect(root.split(/\s+/)).not.toContain("-mt-2");
});
