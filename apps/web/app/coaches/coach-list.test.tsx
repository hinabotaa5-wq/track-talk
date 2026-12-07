/** @vitest-environment jsdom */
import { act, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { installEnglish, setActiveLocale } from "@/lib/i18n";
import { en } from "@/lib/i18n-en";
import { ApiRequestError } from "@/lib/api";
import { rememberCoachDetailPreview } from "@/lib/coach-detail-preview";
import type { PublicCoach } from "@/lib/types";
import { CoachList } from "./coach-list";
import CoachDetailPage from "./[id]/page";

const apiFetch = vi.fn();
const routerBack = vi.fn();
const routerPush = vi.fn();
// 本人確認表示のフラグ（本体 #1199）は環境変数の生の値で持ち、本物の flagEnabled で読む（未設定＝undefined）。
const flags = { identityEnv: undefined as string | undefined };
vi.mock("@/lib/features", async (original) => {
  const real = await original<typeof import("@/lib/features")>();
  return { ...real, get identityVerifiedDisplayEnabled() { return real.flagEnabled(flags.identityEnv); } };
});
vi.mock("@/lib/api", async (original) => ({ ...await original<typeof import("@/lib/api")>(), apiFetch: (...args: unknown[]) => apiFetch(...args) }));
vi.mock("next/navigation", () => ({ useParams: () => ({ id: "coach-1" }), useSearchParams: () => new URLSearchParams(), useRouter: () => ({ back: routerBack, push: routerPush }) }));
vi.mock("next/link", () => ({ default: ({ href, children, onNavigate, ...props }: { href: string; children: ReactNode; onNavigate?: () => void }) => <a href={href} onClick={(event) => { event.preventDefault(); onNavigate?.(); }} {...props}>{children}</a> }));
vi.mock("@/components/coach-photo", () => ({ CoachAvatar: ({ name }: { name: string }) => <span>{name}の顔写真</span> }));
vi.mock("@/components/coaching-plans", () => ({ PublicPlanList: ({ plans }: { plans: { title: string }[] }) => <div>{plans.map((plan) => plan.title).join("、")}</div> }));

const coach: PublicCoach = {
  id: "coach-1", nickname: "テストコーチ", photo_url: "", tier: "coach", events: ["100m"],
  best_record: "10秒台", achievements: "全国大会出場", years: 10, sns_urls: ["https://www.instagram.com/testcoach/", "@tracktalk.office", "javascript:alert(1)"], hitokoto: "よろしくお願いします", rating_count: 0, rating_average: 0,
  on_duty: true, country_code: "JP",
  service_types: ["video_review"],
  plans: [{ id: "plan-1", title: "公開中の動画添削", kind: "single", description: "説明", duration_days: 7,
    price_yen: 2000, capacity: 3, published: true, service_type: "video_review",
    video_reviews: 1, menu_updates: null, reply_formats: [], start_on_first_video: false }],
};
let root: Root;
let container: HTMLDivElement;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  container = document.createElement("div"); document.body.appendChild(container); root = createRoot(container);
  apiFetch.mockReset();
  flags.identityEnv = undefined;
  rememberCoachDetailPreview(coach, 0);
  routerBack.mockReset();
  routerPush.mockReset();
});
afterEach(async () => { await act(async () => root.unmount()); container.remove(); setActiveLocale("ja"); });

it("一覧は2列で各コーチの詳細ページへリンクし、プランは一覧に出さない", async () => {
  apiFetch.mockResolvedValue({ coaches: [coach, { ...coach, id: "coach-2", nickname: "別のコーチ" }] });
  await act(async () => root.render(<CoachList />));
  expect(container.querySelector("ul")?.classList.contains("grid-cols-2")).toBe(true);
  expect([...container.querySelectorAll("a")].map((a) => a.getAttribute("href"))).toEqual(["/coaches/coach-1", "/coaches/coach-2"]);
  expect(container.textContent).not.toContain("公開中の動画添削");
  // 一覧カードにはひとことを出さない（本体 #932）。詳細では出す（下のテスト）。
  expect(container.textContent).not.toContain("よろしくお願いします");
});

it("詳細URLを直接開いても対象コーチのプロフィールと公開プランを取得する", async () => {
  apiFetch.mockResolvedValue(coach);
  await act(async () => root.render(<CoachDetailPage />));
  expect(apiFetch.mock.calls).toEqual([["/v1/coaches/coach-1"]]);
  expect(container.querySelector("h1")?.textContent).toBe("🇯🇵 テストコーチ");
  expect(container.textContent).toContain("全国大会出場");
  expect(container.textContent).toContain("成績や指導経験");
  expect(container.textContent).not.toContain("公開中の動画添削");
  const video = [...container.querySelectorAll("button")].find((button) => button.textContent?.includes("動画添削"));
  expect(video).toBeUndefined();
  expect(container.textContent).not.toContain("公開中の動画添削");
  const sns = [...container.querySelectorAll("a")].find((a) => a.getAttribute("href") === "https://www.instagram.com/testcoach/");
  expect(sns?.getAttribute("target")).toBe("_blank");
  expect(container.textContent).toContain("よろしくお願いします");
  expect(container.textContent).toContain("SNS・ホームページ");
  expect(container.textContent).not.toContain("SNS・ホームページ・ひとこと");
  expect([...container.querySelectorAll("span")].some((span) => span.textContent === "javascript:alert(1)")).toBe(true);
  expect([...container.querySelectorAll("a")].some((a) => a.textContent === "javascript:alert(1)")).toBe(false);
  const instagramHandle = container.querySelector('a[href="https://www.instagram.com/tracktalk.office/"]');
  expect(instagramHandle?.textContent).toBe("Instagram");
});

it("詳細内には戻るボタンを重複表示せず、ヘッダーに任せる", async () => {
  apiFetch.mockResolvedValue(coach);
  await act(async () => root.render(<CoachDetailPage />));
  expect([...container.querySelectorAll("button")].some((b) => b.textContent === "戻る")).toBe(false);
  expect(container.textContent).not.toContain("競技年数");
});

it("非公開または存在しないコーチの詳細には案内を出す", async () => {
  apiFetch.mockRejectedValue(new ApiRequestError(404, { error: { code: "coach_not_public", message: "非公開" } }));
  await act(async () => root.render(<CoachDetailPage />));
  expect(container.textContent).toContain("このコーチは現在公開されていません");
});

it("選手側のコーチ詳細に平均評価は出ない（#628 の表示は廃止）", async () => {
  apiFetch.mockResolvedValue({ ...coach, rating_count: 3, rating_average: 4.5 });
  await act(async () => root.render(<CoachDetailPage />));
  expect(container.textContent).not.toContain("★4.5");
  expect(container.textContent).not.toContain("★");
  expect(container.textContent).toContain("テストコーチ");
});

it("選手側のコーチ詳細は英語でも平均評価は出ない（#628 の表示は廃止）", async () => {
  installEnglish(en);
  setActiveLocale("en");
  apiFetch.mockResolvedValue({ ...coach, rating_count: 3, rating_average: 4.5 });
  await act(async () => root.render(<CoachDetailPage />));
  expect(container.textContent).not.toContain("★");
  expect(container.textContent).toContain("テストコーチ");
});

it("評価0件のときのコーチ詳細に「評価はまだありません」は出ない", async () => {
  apiFetch.mockResolvedValue(coach);
  await act(async () => root.render(<CoachDetailPage />));
  expect(container.textContent).not.toContain("評価はまだありません");
  expect(container.textContent).toContain("テストコーチ");
});

it("公開プランのないコーチのカードには『プラン未公開』も空の価格行も出さない（一覧からは外さない）", async () => {
  apiFetch.mockResolvedValue({ coaches: [coach] });
  await act(async () => root.render(<CoachList />));
  const card = container.querySelector('li[id="coach-coach-1"]')!;
  expect(card.querySelectorAll("p")).toHaveLength(3);
  expect(container.textContent).not.toContain("プラン未公開");
});

it("公開プランのないコーチのカードを英語でも『No published plans』と出さない", async () => {
  installEnglish(en);
  setActiveLocale("en");
  apiFetch.mockResolvedValue({ coaches: [coach] });
  await act(async () => root.render(<CoachList />));
  expect(container.textContent).not.toContain("No published plans");
  expect(container.textContent).not.toContain("プラン未公開");
});

it("公開中の継続プランがあるコーチのカードには価格を従来どおり出す", async () => {
  const supportPlan = { id: "plan-s", title: "1ヶ月プラン", kind: "single", description: "説明", duration_days: 30,
    price_yen: 5000, capacity: 3, published: true, service_type: "competition_support",
    video_reviews: 0, menu_updates: null, reply_formats: [], start_on_first_video: false };
  const varied = { ...coach, id: "coach-2", nickname: "幅ありコーチ", plans: [supportPlan, { ...supportPlan, id: "plan-s2", price_yen: 12000 }] };
  apiFetch.mockResolvedValue({ coaches: [{ ...coach, plans: [supportPlan] }, varied] });
  await act(async () => root.render(<CoachList />));
  const cards = [...container.querySelectorAll("li")];
  expect(cards[0].querySelectorAll("p")).toHaveLength(4);
  expect(cards[0].textContent).toContain("5,000円");
  expect(cards[0].textContent).not.toContain("プラン未公開");
  expect(cards[1].textContent).toContain("〜");
});

// 本体 #991 補足6 §2：一覧の種目チップと絞り込みは置かない。全コーチを API の順のまま出す。
it("一覧に種目チップを出さず、絞り込みなしで全コーチを API の順のまま出す", async () => {
  apiFetch.mockResolvedValue({ coaches: [
    { ...coach, id: "coach-2", nickname: "跳躍", events: ["long-jump"] },
    { ...coach, id: "coach-1", events: ["100m", "200m", "400m"] },
    { ...coach, id: "coach-3", nickname: "200", events: ["200m"] },
  ] });
  await act(async () => root.render(<CoachList />));
  expect(container.querySelector('[role="radiogroup"]')).toBeNull();
  expect(container.querySelector('[aria-label="種目で絞り込む"]')).toBeNull();
  expect(container.textContent).not.toContain("すべて");
  expect([...container.querySelectorAll("li a")].map((a) => a.getAttribute("href"))).toEqual(["/coaches/coach-2", "/coaches/coach-1", "/coaches/coach-3"]);
});

it("コーチが0人なら「まだいません」を出す", async () => {
  apiFetch.mockResolvedValue({ coaches: [] });
  await act(async () => root.render(<CoachList />));
  expect(container.textContent).toContain("まだいません");
  expect(container.querySelectorAll("li")).toHaveLength(0);
});

it("古い一覧データでは、詳細を取得する間に中央の読み込み表示を出す", async () => {
  apiFetch.mockReturnValue(new Promise(() => {}));
  rememberCoachDetailPreview(coach, Date.now() - 60_000);

  await act(async () => root.render(<CoachDetailPage />));
  expect(container.querySelector('[role="status"]')?.classList.contains("page-loading-screen")).toBe(true);
  expect(container.querySelector("h1")).toBeNull();
});

it("カードで選んだコーチをすぐに表示し、単体 API の応答に差し替える", async () => {
  apiFetch.mockResolvedValueOnce({ coaches: [coach] });
  let finish!: (value: PublicCoach) => void;
  apiFetch.mockReturnValueOnce(new Promise<PublicCoach>((resolve) => { finish = resolve; }));
  await act(async () => root.render(<CoachList />));
  await act(async () => container.querySelector("li a")!.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true })));

  await act(async () => root.render(<CoachDetailPage />));
  expect(container.querySelector("h1")?.textContent).toBe(`🇯🇵 ${coach.nickname}`);
  expect(container.querySelector(".page-loading-screen")).toBeNull();
  expect(apiFetch.mock.calls).toEqual([["/v1/coaches"], ["/v1/coaches/coach-1"]]);

  await act(async () => finish({ ...coach, nickname: "更新後のコーチ" }));
  expect(container.querySelector("h1")?.textContent).toBe("🇯🇵 更新後のコーチ");
});

it("一覧の公開ゲートで取得に失敗すると、プレビューを取り下げて読み込みエラーを出す", async () => {
  rememberCoachDetailPreview(coach, Date.now());
  apiFetch.mockRejectedValue(new ApiRequestError(404, { error: { code: "not_found", message: "見つかりませんでした" } }));
  await act(async () => root.render(<CoachDetailPage />));
  expect(container.querySelector('[role="alert"]')?.textContent).toBe("コーチの詳細を読み込めませんでした");
  expect(container.querySelector("h1")).toBeNull();
});

// 本体 #932 B1: 受付 ON は「受付中」、OFF は「受付停止中」。OFF のコーチも一覧に残り、並びは API の順のまま。
it("受付状態のバッジを出し、受付停止中のコーチも API の順のまま一覧に残す", async () => {
  apiFetch.mockResolvedValue({ coaches: [
    { ...coach, id: "coach-off", nickname: "停止中のコーチ", on_duty: false },
    { ...coach, id: "coach-on", nickname: "受付中のコーチ", on_duty: true },
  ] });
  await act(async () => root.render(<CoachList />));
  const cards = [...container.querySelectorAll("li")];
  expect(cards.map((li) => li.id)).toEqual(["coach-coach-off", "coach-coach-on"]);
  expect(cards[0].textContent).toContain("受付停止中");
  expect(cards[1].textContent).toContain("受付中");
  expect(cards[1].textContent).not.toContain("受付停止中");
  const badge = (li: Element, text: string) => [...li.querySelectorAll("p")].find((p) => p.textContent === text);
  expect(badge(cards[0], "受付停止中")?.className).toMatch(/text-red-\d+/);
  expect(badge(cards[0], "受付停止中")?.className).toContain("font-bold");
  expect(badge(cards[1], "受付中")?.className).toMatch(/text-blue-\d+/);
  expect(badge(cards[1], "受付中")?.className).toContain("font-bold");
  // バッジは表示だけで、リンク先は変えない。
  expect([...container.querySelectorAll("a")].map((a) => a.getAttribute("href"))).toEqual(["/coaches/coach-off", "/coaches/coach-on"]);
});

// 本体 #932 B2: ひとことが入っていても一覧には出さず、詳細では出す。
it("一覧カードにひとことを出さず、詳細では出す", async () => {
  apiFetch.mockResolvedValue({ coaches: [{ ...coach, hitokoto: "一覧には出ないひとこと" }] });
  await act(async () => root.render(<CoachList />));
  expect(container.textContent).not.toContain("一覧には出ないひとこと");
  await act(async () => root.unmount()); root = createRoot(container);
  apiFetch.mockResolvedValue({ ...coach, hitokoto: "一覧には出ないひとこと" });
  await act(async () => root.render(<CoachDetailPage />));
  expect(container.textContent).toContain("一覧には出ないひとこと");
});

// 本体 #932 B3: 名前の前に国旗。不正なコードでは国旗も余分な空白も出さない。
it("名前の前に国旗を出し、不正なコードでは名前だけを出す", async () => {
  apiFetch.mockResolvedValue({ coaches: [
    { ...coach, id: "jp", nickname: "日本のコーチ", country_code: "JP" },
    { ...coach, id: "us", nickname: "米国のコーチ", country_code: "US" },
    { ...coach, id: "empty", nickname: "空のコーチ", country_code: "" },
    { ...coach, id: "three", nickname: "三字のコーチ", country_code: "USA" },
  ] });
  await act(async () => root.render(<CoachList />));
  const names = [...container.querySelectorAll("li p.font-bold.text-white")].map((p) => p.textContent);
  expect(names).toEqual(["🇯🇵 日本のコーチ", "🇺🇸 米国のコーチ", "空のコーチ", "三字のコーチ"]);
});

// 本体 #932 B4: 英語表示ではバッジが既存の英訳になり、国旗はそのまま出る。
it("英語表示では Accepting／Paused を出し、国旗はそのまま", async () => {
  installEnglish(en);
  setActiveLocale("en");
  apiFetch.mockResolvedValue({ coaches: [
    { ...coach, id: "on", country_code: "US", on_duty: true },
    { ...coach, id: "off", country_code: "JP", on_duty: false },
  ] });
  await act(async () => root.render(<CoachList />));
  const cards = [...container.querySelectorAll("li")];
  expect(cards[0].textContent).toContain("Accepting");
  expect(cards[0].textContent).toContain("🇺🇸");
  expect(cards[1].textContent).toContain("Paused");
  expect(cards[1].textContent).toContain("🇯🇵");
  expect(container.textContent).not.toContain("受付中");
  expect(container.textContent).not.toContain("受付停止中");
});

// 本体 #1085 T3：英語表示では一覧の価格と詳細の単発をドルだけで出す（¥160=$1、セントで四捨五入）。
it("英語表示では一覧カードと詳細の単発の価格をドルで出し、¥ を残さない（#1085 T3）", async () => {
  installEnglish(en);
  setActiveLocale("en");
  apiFetch.mockResolvedValue({ coaches: [{ ...coach, review_price_yen: 2500 }, { ...coach, id: "coach-2", nickname: "共通価格のコーチ", review_price_yen: 1000 }] });
  await act(async () => root.render(<CoachList />));
  const cards = [...container.querySelectorAll("li")];
  expect(cards[0].textContent).toContain("$15.63");
  expect(cards[1].textContent).toContain("$6.25");
  expect(container.textContent).not.toMatch(/¥|円/);
  await act(async () => root.unmount());
  root = createRoot(container);
  apiFetch.mockReset();
  apiFetch.mockImplementation(async (path: string) => {
    if (path === "/v1/coaches/coach-1") return { ...coach, review_price_yen: 2500 };
    throw new Error(`unexpected ${path}`);
  });
  await act(async () => root.render(<CoachDetailPage />));
  expect(container.textContent).toContain("$15.63");
  expect(container.textContent).not.toContain("2,500");
});

// 本体 #1052 T10：一覧・詳細の価格はコーチのいま有効なスタンダード価格（API の review_price_yen）に追随する。
it("一覧カードと詳細の単発の価格は、コーチの有効価格を出す（#1052 T10）", async () => {
  apiFetch.mockResolvedValue({ coaches: [{ ...coach, review_price_yen: 2500 }, { ...coach, id: "coach-2", nickname: "共通価格のコーチ", review_price_yen: 1000 }] });
  await act(async () => root.render(<CoachList />));
  const cards = [...container.querySelectorAll("li")];
  expect(cards[0].textContent).toContain("2,500円");
  expect(cards[1].textContent).toContain("1,000円");
  await act(async () => root.unmount());
  root = createRoot(container);
  apiFetch.mockReset();
  apiFetch.mockImplementation(async (path: string) => {
    if (path === "/v1/coaches/coach-1") return { ...coach, review_price_yen: 2500 };
    throw new Error(`unexpected ${path}`);
  });
  await act(async () => root.render(<CoachDetailPage />));
  expect(container.textContent).toContain("2,500円");
  expect(container.textContent).not.toContain("1,000円");
});

// 本人確認済みの表示（本体 #1155）。#1199 で詳細は種目チップと同じピル枠、一覧カードは小さなピルに変え、
// 表示フラグ（NEXT_PUBLIC_IDENTITY_VERIFIED_DISPLAY_ENABLED）が "1" になるまで全員分出さない。未確認には何も出さない。
const pillClasses = (el: Element | null | undefined) => (el?.getAttribute("class") ?? "").split(/\s+/);
const listCoaches = [
  { ...coach, identity_verifier: "stripe" as const, review_price_yen: 1000 },
  { ...coach, id: "coach-2", nickname: "海外コーチ", identity_verifier: "wise" as const, review_price_yen: 1000 },
  { ...coach, id: "coach-3", nickname: "未確認コーチ", identity_verifier: null, review_price_yen: 1000 },
  { ...coach, id: "coach-4", nickname: "古いAPIコーチ", review_price_yen: 1000 },
];

it.each([["未設定", undefined], ["\"0\"", "0"]] as const)("フラグ%s：詳細は stripe・wise とも確認文言を出さない（DOM に文字列も無い）", async (_, env) => {
  flags.identityEnv = env;
  for (const verifier of ["stripe", "wise"] as const) {
    apiFetch.mockResolvedValue({ ...coach, identity_verifier: verifier });
    await act(async () => root.render(<CoachDetailPage />));
    expect(container.querySelector('[data-testid="coach-identity-verified"]')).toBeNull();
    expect(container.innerHTML).not.toContain("本人確認");
    await act(async () => root.unmount());
    root = createRoot(container);
  }
});

it.each([["未設定", undefined], ["\"0\"", "0"]] as const)("フラグ%s：一覧カードは誰にも「本人確認済み」を出さない", async (_, env) => {
  flags.identityEnv = env;
  apiFetch.mockResolvedValue({ coaches: listCoaches });
  await act(async () => root.render(<CoachList />));
  expect(container.querySelectorAll("ul > li")).toHaveLength(4);
  expect(container.querySelector('[data-testid="coach-identity-verified-badge"]')).toBeNull();
  expect(container.innerHTML).not.toContain("本人確認済み");
});

it.each([
  ["stripe", "Stripe による本人確認が完了しています"],
  ["wise", "Wise による本人確認が完了しています"],
] as const)("フラグ \"1\"：詳細は identity_verifier=%s のとき種目チップ列の下に確認文言をピル枠で出す", async (verifier, text) => {
  flags.identityEnv = "1";
  apiFetch.mockResolvedValue({ ...coach, identity_verifier: verifier });
  await act(async () => root.render(<CoachDetailPage />));
  const pill = container.querySelector('[data-testid="coach-identity-verified"]');
  expect(pill?.textContent).toBe(text);
  const chips = container.querySelector('ul[aria-label="担当種目"]');
  expect(chips?.nextElementSibling).toBe(pill);
  const chip = chips?.querySelector("li");
  for (const cls of ["rounded-full", "border", "px-2.5", "py-0.5", "text-xs", "font-semibold"]) {
    expect(pillClasses(chip)).toContain(cls);
    expect(pillClasses(pill)).toContain(cls);
  }
  expect(pillClasses(pill)).toEqual(expect.arrayContaining(["w-fit", "max-w-full", "break-words", "border-emerald-400/40", "bg-emerald-500/10", "text-emerald-300"]));
});

it.each([["null", null], ["undefined", undefined]] as const)("フラグ \"1\" でも詳細は identity_verifier が %s なら確認文言を出さない", async (_, verifier) => {
  flags.identityEnv = "1";
  apiFetch.mockResolvedValue({ ...coach, identity_verifier: verifier });
  await act(async () => root.render(<CoachDetailPage />));
  expect(container.querySelector('[data-testid="coach-identity-verified"]')).toBeNull();
  expect(container.textContent).not.toContain("本人確認");
});

it("フラグ \"1\"：一覧カードは確認済みのコーチにだけ、受付状態の下・価格の上に「本人確認済み」を小さなピルで出す", async () => {
  flags.identityEnv = "1";
  apiFetch.mockResolvedValue({ coaches: listCoaches });
  await act(async () => root.render(<CoachList />));
  const cards = [...container.querySelectorAll("ul > li")];
  const badges = cards.map((card) => card.querySelector('[data-testid="coach-identity-verified-badge"]')?.textContent ?? null);
  expect(badges).toEqual(["本人確認済み", "本人確認済み", null, null]);
  const badge = cards[0].querySelector('[data-testid="coach-identity-verified-badge"]');
  expect(badge?.previousElementSibling?.textContent).toBe("受付中");
  expect(badge?.nextElementSibling?.textContent).toContain("1,000");
  expect(pillClasses(badge)).toEqual(expect.arrayContaining(["mx-auto", "w-fit", "rounded-full", "border", "border-emerald-400/40", "bg-emerald-500/10", "text-emerald-300"]));
});

it("英語表示：フラグ \"1\" では一覧バッジと詳細の確認文言を既存の英訳で出す", async () => {
  installEnglish(en);
  setActiveLocale("en");
  flags.identityEnv = "1";
  apiFetch.mockResolvedValue({ coaches: [{ ...coach, identity_verifier: "stripe" }] });
  await act(async () => root.render(<CoachList />));
  expect(container.querySelector('[data-testid="coach-identity-verified-badge"]')?.textContent).toBe("Identity verified");
  await act(async () => root.unmount());
  root = createRoot(container);
  apiFetch.mockResolvedValue({ ...coach, identity_verifier: "stripe" });
  await act(async () => root.render(<CoachDetailPage />));
  expect(container.querySelector('[data-testid="coach-identity-verified"]')?.textContent).toBe("Identity verification completed by Stripe");
});

it("英語表示：フラグ未設定では一覧バッジも詳細の確認文言も出さない", async () => {
  installEnglish(en);
  setActiveLocale("en");
  apiFetch.mockResolvedValue({ coaches: [{ ...coach, identity_verifier: "stripe" }] });
  await act(async () => root.render(<CoachList />));
  expect(container.innerHTML).not.toContain("Identity verified");
  await act(async () => root.unmount());
  root = createRoot(container);
  apiFetch.mockResolvedValue({ ...coach, identity_verifier: "stripe" });
  await act(async () => root.render(<CoachDetailPage />));
  expect(container.innerHTML).not.toContain("Identity verification");
});

// 本体 #1404：一覧カードでも読みの中心を国旗を除いた名前の中心に合わせる（構造とクラスで主張し、実測は PR の T5）。
const classList1404 = (el: Element | null | undefined) => (el?.getAttribute("class") ?? "").split(/\s+/).filter(Boolean);

it("#1404 T1・T2：読みのあるカードは名前を国旗の列＋名前の列に分けて塊ごと中央に置き、読みを名前の列の中央に置く。読みの無いカードは従来どおり", async () => {
  apiFetch.mockResolvedValue({ coaches: [{ ...coach, id: "coach-g", nickname: "Glenn Smith", country_code: "US" }, coach] });
  await act(async () => root.render(<CoachList />));
  const [glenn, plain] = [...container.querySelectorAll("li")];
  const kana = glenn.querySelector('[data-testid="coach-kana"]');
  const wrapper = kana?.parentElement;
  expect(wrapper?.getAttribute("data-testid")).toBe("coach-name-kana");
  expect(classList1404(wrapper)).toEqual(expect.arrayContaining(["grid", "w-fit", "max-w-full", "grid-cols-[auto_minmax(0,1fr)]", "gap-y-1", "mx-auto"]));
  const name = wrapper?.firstElementChild;
  expect(name?.tagName).toBe("P");
  expect(name?.textContent).toBe("🇺🇸 Glenn Smith");
  expect(classList1404(name)).toEqual(["font-bold", "text-white", "col-span-2", "grid", "grid-cols-subgrid", "items-baseline"]);
  expect(classList1404(name?.querySelector('[data-testid="coach-flag"]'))).toEqual(["col-start-1", "whitespace-pre"]);
  expect(classList1404(name?.querySelector('[data-testid="coach-name-text"]'))).toEqual(expect.arrayContaining(["col-start-2", "justify-self-center"]));
  expect(kana?.textContent).toBe("グレン・スミス");
  expect(classList1404(kana)).toEqual(["col-start-2", "flex", "justify-center", "whitespace-nowrap", "text-xs", "text-slate-300", "[contain:inline-size]"]);
  // 読みの無いカード：名前の p は従来の形のまま、ラッパーなし。
  expect(plain.querySelector('[data-testid="coach-name-kana"]')).toBeNull();
  const plainName = plain.querySelector("a > div > p");
  expect(plainName?.getAttribute("class")).toBe("font-bold text-white");
  expect(plainName?.innerHTML).toBe('<span aria-hidden="true" data-testid="coach-flag">🇯🇵 </span>テストコーチ');
});
