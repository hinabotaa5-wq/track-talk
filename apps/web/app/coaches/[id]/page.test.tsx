/** @vitest-environment jsdom */
import { readFileSync } from "node:fs";
import path from "node:path";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { installEnglish, setActiveLocale } from "@/lib/i18n";
import { en } from "@/lib/i18n-en";
import { rememberCoachDetailPreview } from "@/lib/coach-detail-preview";
import type { PublicCoach } from "@/lib/types";
import CoachDetailPage from "./page";

const coachID = "12345678-1234-1234-1234-123456789abc";

const mocks = vi.hoisted(() => ({
  api: vi.fn(),
  auth: { session: null, token: null as string | null, loading: false },
  search: "",
}));
vi.mock("@/lib/api", async (original) => ({ ...await original<typeof import("@/lib/api")>(), apiFetch: (...args: unknown[]) => mocks.api(...args) }));
vi.mock("@/components/auth-provider", () => ({ useAuth: () => mocks.auth }));
vi.mock("next/navigation", () => ({ useParams: () => ({ id: coachID }), useSearchParams: () => new URLSearchParams(mocks.search) }));
vi.mock("next/link", () => ({ default: ({ href, className, children }: { href: string; className?: string; children: React.ReactNode }) => <a href={href} className={className}>{children}</a> }));

const coach: PublicCoach = {
  id: coachID, nickname: "テストコーチ", photo_url: "", tier: "coach", events: ["100m", "200m"],
  best_record: "10秒00", achievements: "全国大会優勝\n県記録保持者", years: 10,
  sns_urls: ["https://www.instagram.com/testcoach/?utm_source=qr", "note-test"],
  hitokoto: "よろしくお願いします", rating_count: 0, rating_average: 0,
  service_types: ["video_review"], plans: [], support_consult: null, on_duty: true, country_code: "JP",
};

let container: HTMLDivElement;
let root: Root;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  container = document.createElement("div"); document.body.appendChild(container); root = createRoot(container);
  mocks.api.mockReset();
  mocks.auth.session = null;
  mocks.auth.token = null;
  mocks.search = "";
  rememberCoachDetailPreview(coach, 0);
  mocks.api.mockImplementation(async (path: string) => {
    if (path === `/v1/coaches/${coachID}`) return coach;
    throw new Error(`unexpected ${path}`);
  });
});
afterEach(async () => { await act(async () => root.unmount()); container.remove(); setActiveLocale("ja"); });

type EntryKey = "card" | "coupon" | "normal" | "reward";
const entry = (key: EntryKey) => container.querySelector(`section[aria-labelledby="coach-video-review"] [data-entry="${key}"]`);
const entryLink = (key: EntryKey) => entry(key)?.querySelector("a[href]")?.getAttribute("href") ?? null;
const entryDisabled = (key: EntryKey) => entry(key)?.querySelector('span[aria-disabled="true"]') != null;
const entryAnchorClass = (key: EntryKey) => entry(key)?.querySelector("a[href]")?.getAttribute("class") ?? "";
const entryKeys = () => [...container.querySelectorAll('section[aria-labelledby="coach-video-review"] [data-entry]')].map((el) => el.getAttribute("data-entry"));
const reviewHref = (pay: string) => `/coaching/new?coach=${coachID}&pay=${pay}`;
function withTickets(summary: Record<string, unknown>, accepting = true) {
  mocks.auth.token = "token";
  mocks.api.mockImplementation(async (path: string) => {
    if (path === `/v1/coaches/${coachID}`) return coach;
    if (path === "/v1/me/coaching/tickets") return { can_purchase: false, sales_open: false, products: [], ...summary };
    if (path.startsWith("/v1/coaching/nominees")) {
      return { coaches: accepting ? [{ id: coachID, nickname: "テストコーチ", photo_url: "", events: ["100m"], years: 10, best_record: "", achievements: "" }] : [] };
    }
    throw new Error(`unexpected ${path}`);
  });
}
const byKind = (normal: number, reward: number) => ({ balance_by_kind: {
  normal: { available: normal, next_expires_at: normal ? "2027-05-01T00:00:00Z" : null },
  reward: { available: reward, next_expires_at: reward ? "2027-04-01T00:00:00Z" : null },
} });
const coupons = (available: number) => ({ coupons: { available, next_expires_at: available ? "2027-05-14T09:00:00Z" : null, amount_yen: 500 } });

async function render() {
  await act(async () => root.render(<CoachDetailPage />));
  await act(async () => {});
}

// チケットの販売は終了した（本体 #1031）。入口は単発・¥500クーポンの2つで、発行済みのチケットが残っている人にだけチケットの入口を足す。
// チケットの購入画面への導線（チケット節・購入ボタン）は置かない。
it("未ログインでは単発と¥500クーポンの2つの入口を有効なまま出し、受付状態を取りに行かない", async () => {
  await render();
  expect(container.querySelector("h2#coach-video-review")?.textContent).toBe("フォーム添削や競技に関する悩み");
  expect(entryKeys()).toEqual(["card", "coupon"]);
  expect(entry("card")?.textContent).toBe("単発1,000円");
  expect(entryLink("card")).toBe(reviewHref("card"));
  // 枚数が分からないときは枚数を出さず、申込画面へ進める。
  expect(entry("coupon")?.textContent).toBe("¥500クーポン");
  expect(entryLink("coupon")).toBe(reviewHref("coupon"));
  expect(container.querySelector("ul.grid-cols-2")).not.toBeNull();
  expect(container.textContent).not.toContain("残り");
  expect(container.textContent).toContain("選択して下さい");
  expect(container.textContent).not.toContain("現在は受付していません");
  expect(mocks.api.mock.calls).toEqual([[`/v1/coaches/${coachID}`]]);
  expect(container.querySelector('section[aria-labelledby="coach-tickets"]')).toBeNull();
  expect(container.querySelector('a[href^="/me/coaching/tickets"]')).toBeNull();
  expect(container.textContent).not.toContain("購入する");
});

// 受付停止バッジ：1か所だけ、見出しより前、枠付き・角丸・赤文字・中央寄せ（本体 #835）。
function expectNotAcceptingBadge(text: string) {
  const badges = Array.from(container.querySelectorAll("p")).filter((el) => el.textContent === text);
  expect(badges).toHaveLength(1);
  const badge = badges[0];
  const section = container.querySelector('section[aria-labelledby="coach-video-review"]');
  const heading = container.querySelector("h2#coach-video-review");
  expect(section?.contains(badge)).toBe(true);
  expect(badge.compareDocumentPosition(heading as Node) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  expect(container.textContent?.split(text).length).toBe(2);
  for (const cls of ["border", "border-red-400/70", "rounded-full", "text-red-400", "text-sm", "font-semibold", "mx-auto", "w-fit", "text-center"]) {
    expect(badge.classList.contains(cls)).toBe(true);
  }
}

// 本体 #1085 補足2 T9：英語表示のクーポンの入口は額面をドルで出し、残数（保持数）・リンク先は変えない。
it("英語表示のクーポンの入口は $3.13 coupon と残り枚数を出し、¥ を含まない（#1085 T9）", async () => {
  installEnglish(en);
  setActiveLocale("en");
  try {
    withTickets({ balance: { available: 0, reserved: 0 }, ...byKind(0, 0), ...coupons(2) });
    await render();
    expect(entry("card")?.textContent).toBe("One-time$6.25");
    expect(entry("coupon")?.textContent).toBe("$3.13 coupon2 left");
    expect(entry("coupon")?.textContent).not.toContain("¥");
    expect(entryLink("coupon")).toBe(reviewHref("coupon"));
  } finally { setActiveLocale("ja"); }
});

it("ログイン済みで受付中なら、クーポンの残り枚数を出して申込画面へ進める", async () => {
  withTickets({ balance: { available: 0, reserved: 0 }, ...byKind(0, 0), ...coupons(1) });
  await render();
  expect(entryKeys()).toEqual(["card", "coupon"]);
  expect(entry("coupon")?.textContent).toBe("¥500クーポン残り 1 枚");
  expect(entryLink("card")).toBe(reviewHref("card"));
  expect(entryLink("coupon")).toBe(reviewHref("coupon"));
  expect(container.textContent).not.toContain("現在は受付していません");
});

it("クーポン0枚は紹介の手順ページへ。受付停止中でもこの入口だけは押せる", async () => {
  withTickets({ balance: { available: 0, reserved: 0 }, ...byKind(0, 0), ...coupons(0) }, false);
  await render();
  expect(entry("coupon")?.textContent).toBe("¥500クーポン残り 0 枚");
  expect(entryLink("coupon")).toBe("/referral");
  expect(entryAnchorClass("coupon")).toContain("bg-blue-600");
  expect(entryLink("card")).toBeNull();
  expect(entryDisabled("card")).toBe(true);
  expectNotAcceptingBadge("現在は受付していません");
});

it("受付停止中でクーポンが1枚以上なら、クーポンの入口も押せない", async () => {
  withTickets({ balance: { available: 0, reserved: 0 }, ...byKind(0, 0), ...coupons(2) }, false);
  await render();
  for (const key of ["card", "coupon"] as const) {
    expect(entryLink(key)).toBeNull();
    expect(entryDisabled(key)).toBe(true);
  }
  expect(container.querySelector('a[href^="/coaching/new"]')).toBeNull();
});

it("発行済みのチケットが残っている人には、チケットの入口を足して3列にする（無料チケットを先に使う）", async () => {
  withTickets({ balance: { available: 3, reserved: 0 }, ...byKind(2, 1), ...coupons(0) });
  await render();
  expect(entryKeys()).toEqual(["card", "coupon", "reward"]);
  expect(entry("reward")?.textContent).toBe("チケット残り 3 枚");
  expect(entryLink("reward")).toBe(reviewHref("reward"));
  expect(container.querySelector("ul.grid-cols-3")).not.toBeNull();
});

it("通常チケットだけが残っていれば、通常チケットで申込画面へ進む", async () => {
  withTickets({ balance: { available: 2, reserved: 0 }, ...byKind(2, 0), ...coupons(0) });
  await render();
  expect(entryKeys()).toEqual(["card", "coupon", "normal"]);
  expect(entryLink("normal")).toBe(reviewHref("normal"));
});

it("チケット0枚ならチケットの入口を出さず、購入画面へも案内しない", async () => {
  withTickets({ balance: { available: 0, reserved: 0 }, ...byKind(0, 0), ...coupons(0) });
  await render();
  expect(entryKeys()).toEqual(["card", "coupon"]);
  expect(container.querySelector('a[href^="/me/coaching/tickets"]')).toBeNull();
});

it("受付状態とチケット要約の取得に失敗しても単発とクーポンの入口を表示する", async () => {
  mocks.auth.token = "token";
  mocks.api.mockImplementation(async (path: string) => {
    if (path === `/v1/coaches/${coachID}`) return coach;
    throw new Error("network down");
  });
  await render();
  expect(entryLink("card")).toBe(reviewHref("card"));
  expect(entryLink("coupon")).toBe(reviewHref("coupon"));
  expect(container.textContent).not.toContain("残り");
});

it("プロフィールは種目チップ・目立つ記録・箇条書きの実績・SNSアイコンで出す", async () => {
  await render();
  const chips = [...container.querySelectorAll("li")].filter((li) => ["100m", "200m"].includes(li.textContent ?? ""));
  expect(chips).toHaveLength(2);
  expect(container.textContent).toContain("全国大会優勝");
  expect(container.textContent).toContain("県記録保持者");
  const items = [...container.querySelectorAll("li")].filter((li) => ["全国大会優勝", "県記録保持者"].includes(li.textContent ?? ""));
  expect(items).toHaveLength(2);
  const sns = container.querySelector('a[href="https://www.instagram.com/testcoach/?utm_source=qr"]');
  expect(sns?.getAttribute("target")).toBe("_blank");
  expect(sns?.getAttribute("aria-label")).toBe("Instagram @testcoach");
  expect(sns?.getAttribute("title")).toBe("Instagram @testcoach");
  // D1（#1167）：ピル型リンクで、可視テキストはプラットフォーム名（@ハンドルは aria-label／title だけ）。
  expect(sns?.textContent).toBe("Instagram");
  expect(sns?.className).toContain("min-h-11");
  expect(sns?.querySelector("svg")).not.toBeNull();
  expect(container.textContent).not.toContain("utm_source");
  expect(container.textContent).toContain("note-test");
});

it("評価データがあっても平均評価（★）と「評価はまだありません」は出ない", async () => {
  mocks.api.mockImplementation(async (path: string) => {
    if (path === `/v1/coaches/${coachID}`) return { ...coach, rating_count: 5, rating_average: 4.2 };
    throw new Error(`unexpected ${path}`);
  });
  await render();
  expect(container.textContent).not.toContain("★");
  expect(container.textContent).not.toContain("評価はまだありません");
  expect(container.textContent).toContain("テストコーチ");
});

it("英語では依頼ボタンと注記を英語で出す", async () => {
  installEnglish(en);
  setActiveLocale("en");
  mocks.auth.token = "token";
  mocks.api.mockImplementation(async (path: string) => {
    if (path === `/v1/coaches/${coachID}`) return coach;
    if (path.startsWith("/v1/coaching/nominees")) return { coaches: [] };
    throw new Error(`unexpected ${path}`);
  });
  await render();
  expect(entry("card")?.textContent).toBe("One-time$6.25");
  // 補足2 T9（運営者決定 11/27）：クーポンの入口も、英語表示では額面（¥500）をドルに換算して出す。
  expect(entry("coupon")?.textContent).toBe("$3.13 coupon");
  expect(container.textContent).toContain("Not accepting requests right now");
  expectNotAcceptingBadge("Not accepting requests right now");
  expect(container.textContent).toContain("Please select");
  expect(container.querySelector("h2#coach-video-review")?.textContent).toBe("Form feedback or concerns about competing");
  expect(container.textContent).not.toContain("Buy");
});

// 本体 #694 → #1007：継続プランは休眠。tab=support を含め、どのクエリでもフォーム添削（スタンダード）の文脈で、
// 継続プランの節（CoachServicePlans）は描画しない（B3）。
const sectionIDs = () => [...container.querySelectorAll("section[aria-labelledby]")].map((s) => s.getAttribute("aria-labelledby"));
const supportCoach: PublicCoach = {
  ...coach,
  // 従来の継続プラン（service_type 未設定の公開プラン）。継続プラン節の中に一覧で出る。
  plans: [{ id: "plan-s", title: "従来の1ヶ月指導", kind: "period", description: "説明", duration_days: 30,
    price_yen: 8000, capacity: 3, published: true,
    video_reviews: 4, menu_updates: null, reply_formats: [], start_on_first_video: false }],
};

it.each([
  ["指定なし", ""],
  ["tab=video", "tab=video"],
  ["不正値", "tab=unknown"],
  ["tab=support", "tab=support"],
])("フォーム添削文脈（%s）では継続プランの節を描画せず、フォーム添削の節だけを出す", async (_label, search) => {
  mocks.search = search;
  mocks.api.mockImplementation(async (path: string) => {
    if (path === `/v1/coaches/${coachID}`) return supportCoach;
    throw new Error(`unexpected ${path}`);
  });
  await render();
  expect(sectionIDs()).toEqual(["coach-offer-items", "coach-video-review"]);
  expect(container.querySelector("#coach-plans")).toBeNull();
  expect(container.textContent).not.toContain("継続プラン");
  expect(container.textContent).not.toContain("従来の1ヶ月指導");
  expect(container.textContent).not.toContain("このコーチは受付していません");
  expect(entryKeys()).toEqual(["card", "coupon"]);
  expect(container.querySelector("h1")?.textContent).toBe("🇯🇵 テストコーチ");
});

// 本体 #869：買う前に分かる情報（回答までの目安）を動画添削節へ前倒し。
// 本体 #909：支払い方法の違いの説明文は削除した。paymentNote は「表示されないこと」の検証用に残す。
const paymentNote = "単発は1回ごとにカード払いです。通常チケットは6枚セットから、無料チケットは紹介でもらった分から、申込み1件に1枚使います。";
const replyNote = "申し込みが確定してから24時間以内に回答が来ます。";

it("動画添削文脈では支払い方法の説明文を表示せず、24時間の文だけを表示する", async () => {
  withTickets({ balance: { available: 3, reserved: 0 }, ...byKind(2, 1) });
  await render();
  const section = container.querySelector('section[aria-labelledby="coach-video-review"]');
  expect(container.textContent).not.toContain(paymentNote);
  expect(section?.textContent).toContain(replyNote);
  // 入口グリッドの直後・節の最後の要素が24時間の文の段落である。
  const grid = section?.querySelector('ul[aria-label="お支払い方法を選んで依頼する"]');
  expect(grid).not.toBeNull();
  expect(section?.lastElementChild?.tagName).toBe("P");
  expect(section?.lastElementChild?.textContent).toBe(replyNote);
  expect(grid?.nextElementSibling).toBe(section?.lastElementChild);
});

it("tab=support で開いても動画添削の節に24時間の文を出し、継続プランの節は出さない（本体 #1007）", async () => {
  mocks.search = "tab=support";
  withTickets({ balance: { available: 3, reserved: 0 }, ...byKind(2, 1) });
  await render();
  expect(sectionIDs()).toEqual(["coach-offer-items", "coach-video-review"]);
  expect(container.querySelector("#coach-plans")).toBeNull();
  expect(container.querySelector('section[aria-labelledby="coach-video-review"]')?.textContent).toContain(replyNote);
  expect(container.textContent).not.toContain(paymentNote);
});

it("受付停止中でも説明文は表示せず、24時間の文は表示し、単発・チケットの入口は無効のままにする", async () => {
  withTickets({ balance: { available: 3, reserved: 0 }, ...byKind(2, 1), ...coupons(1) }, false);
  await render();
  expect(container.textContent).not.toContain(paymentNote);
  expect(container.textContent).toContain(replyNote);
  expectNotAcceptingBadge("現在は受付していません");
  for (const key of ["card", "coupon", "reward"] as const) {
    expect(entryLink(key)).toBeNull();
    expect(entryDisabled(key)).toBe(true);
  }
});

it("未ログイン（枚数未取得）でも説明文は表示せず、24時間の文は表示する", async () => {
  await render();
  expect(mocks.api.mock.calls).toEqual([[`/v1/coaches/${coachID}`]]);
  expect(container.textContent).not.toContain(paymentNote);
  expect(container.textContent).toContain(replyNote);
  expect(entryLink("card")).toBe(reviewHref("card"));
});

it("削除した支払い方法の説明文とその英訳が、製品コードと辞書に残っていない（本体 #909）", () => {
  expect(Object.hasOwn(en, paymentNote)).toBe(false);
  expect(Object.values(en)).not.toContain("Card pays per request. Each request uses one ticket: normal tickets from a pack of 6, free tickets from referrals.");
  const page = readFileSync(path.resolve(process.cwd(), "app/coaches/[id]/page.tsx"), "utf8");
  expect(page).not.toContain(paymentNote);
  expect(page).toContain(replyNote);
});

// 国旗（本体 #1170）。見出し h1 のコーチ名の前にだけ、一覧（スタンダード）と同じ形の span で出す。
const h1 = () => container.querySelector("h1");
const flags = () => [...container.querySelectorAll('[data-testid="coach-flag"]')];
const pending = () => new Promise<never>(() => {});
it("T1：JP のコーチは h1 の名前の前に国旗を1つだけ出す（aria-hidden、中身は国旗＋半角スペース）", async () => {
  await render();
  expect(h1()?.textContent).toBe("🇯🇵 テストコーチ");
  expect(flags()).toHaveLength(1);
  expect(flags()[0].getAttribute("aria-hidden")).toBe("true");
  expect(flags()[0].textContent).toBe("🇯🇵 ");
  expect(h1()?.firstChild).toBe(flags()[0]);
});

it("T2：JP 以外（US）のコーチはその国の国旗を出す", async () => {
  mocks.api.mockImplementation(async () => ({ ...coach, country_code: "US" }));
  await render();
  expect(h1()?.textContent).toBe("🇺🇸 テストコーチ");
});

it.each([["空文字", ""], ["欠落（undefined）", undefined]] as const)("T3：国コードが %s なら国旗を出さず名前だけを出す", async (_label, code) => {
  const withoutCode = { ...coach, country_code: undefined } as unknown as PublicCoach;
  rememberCoachDetailPreview(withoutCode, Date.now());
  mocks.api.mockImplementation(async () => (code === undefined ? withoutCode : { ...coach, country_code: code }));
  await render();
  expect(container.querySelector('[role="alert"]')).toBeNull();
  expect(flags()).toHaveLength(0);
  expect(h1()?.textContent).toBe("テストコーチ");
});

it("T4：一覧のプレビューに国コードがあれば、詳細の取得を待たずに国旗を出す", async () => {
  rememberCoachDetailPreview({ ...coach, country_code: "KE" }, Date.now());
  mocks.api.mockImplementation(pending);
  await render();
  expect(h1()?.textContent).toBe("🇰🇪 テストコーチ");
  expect(flags()).toHaveLength(1);
});

it("T4：国コードの無いプレビュー（サポートプラン一覧の手組み形）でも壊れず、詳細の取得後にそのコーチの国旗を出す", async () => {
  rememberCoachDetailPreview({ id: coachID, nickname: "テストコーチ", photo_url: "", events: ["100m"], best_record: "", achievements: "", plans: [] }, Date.now());
  let resolve!: (value: PublicCoach) => void;
  mocks.api.mockImplementation(() => new Promise<PublicCoach>((r) => { resolve = r; }));
  await render();
  expect(h1()?.textContent).toBe("テストコーチ");
  expect(flags()).toHaveLength(0);
  await act(async () => { resolve({ ...coach, country_code: "US" }); });
  expect(h1()?.textContent).toBe("🇺🇸 テストコーチ");
});

it("T5：名前が無いコーチは「国旗＋名前なし」の形で出す", async () => {
  mocks.api.mockImplementation(async () => ({ ...coach, nickname: null }));
  await render();
  expect(h1()?.textContent).toBe("🇯🇵 名前なし");
  expect(flags()).toHaveLength(1);
});

it("T6：英語表示で英語名を出す場合も、国旗は同じ形で名前の前に出す", async () => {
  installEnglish(en);
  setActiveLocale("en");
  mocks.api.mockImplementation(async (path: string) => {
    if (path === `/v1/coaches/${coachID}`) return { ...coach, nickname_en: "Test Coach" };
    throw new Error(`unexpected ${path}`);
  });
  await render();
  expect(h1()?.textContent).toBe("🇯🇵 Test Coach");
  expect(flags()[0].textContent).toBe("🇯🇵 ");
});

// 本体 #1191：コーチ詳細の記録の表示モード。
const recordDD = () => {
  const dt = [...container.querySelectorAll("dt")].find((el) => el.textContent === "記録");
  return dt?.parentElement?.querySelector("dd") ?? null;
};

it("#1191 D1：active_coach のコーチは記録の位置に「現役コーチ」を出し、記録は出さない", async () => {
  mocks.api.mockImplementation(async (path: string) => {
    if (path === `/v1/coaches/${coachID}`) return { ...coach, best_record_display: "active_coach" };
    throw new Error(`unexpected ${path}`);
  });
  await render();
  expect(recordDD()?.textContent).toContain("現役コーチ");
  expect(container.textContent).not.toContain("10秒00");
});

it("#1191 D2：active_coach で記録が空でも記録の節にタグを出す", async () => {
  mocks.api.mockImplementation(async (path: string) => {
    if (path === `/v1/coaches/${coachID}`) return { ...coach, best_record: "", best_record_display: "active_coach" };
    throw new Error(`unexpected ${path}`);
  });
  await render();
  expect(recordDD()?.textContent).toContain("現役コーチ");
});

it("#1191 D2b：best_record モードで記録が空なら記録の節自体を出さない（従来挙動）", async () => {
  mocks.api.mockImplementation(async (path: string) => {
    if (path === `/v1/coaches/${coachID}`) return { ...coach, best_record: "" };
    throw new Error(`unexpected ${path}`);
  });
  await render();
  expect(recordDD()).toBeNull();
});

it("#1191 D3：プレビューにモードがあれば、詳細の取得を待たずにタグを出す（補足テスト追加14）", async () => {
  rememberCoachDetailPreview({ ...coach, best_record_display: "active_coach" }, Date.now());
  mocks.api.mockImplementation(pending);
  await render();
  expect(recordDD()?.textContent).toContain("現役コーチ");
  expect(container.textContent).not.toContain("10秒00");
});

it("#1191 D4：モードの無いプレビューでは記録で描画し、取得後にタグへ切り替わる（補足テスト追加14・15）", async () => {
  rememberCoachDetailPreview({ id: coachID, nickname: "テストコーチ", photo_url: "", events: ["100m"], best_record: "10秒00", achievements: "", plans: [] }, Date.now());
  let resolve!: (value: PublicCoach) => void;
  mocks.api.mockImplementation(() => new Promise<PublicCoach>((r) => { resolve = r; }));
  await render();
  expect(recordDD()?.textContent).toContain("10秒00");
  await act(async () => { resolve({ ...coach, best_record_display: "active_coach" }); });
  expect(recordDD()?.textContent).toContain("現役コーチ");
  expect(container.textContent).not.toContain("10秒00");
});

// 本体 #1234：追加項目・見本動画を持つコーチでも、詳細の「得られるもの」は固定4項目だけにし、見本動画の節は出さない。
it("追加項目と見本動画を持つコーチでも、得られるものは固定4項目だけ・見本動画の節なし（本体 #1234）", async () => {
  const withOffers: PublicCoach = { ...coach, offer_items: ["スタート局面の詳しい分析"], demo_videos: [{ url: "https://example.com/demo.mp4" }] };
  rememberCoachDetailPreview(withOffers, 0);
  mocks.api.mockImplementation(async (path: string) => {
    if (path === `/v1/coaches/${coachID}`) return withOffers;
    throw new Error(`unexpected ${path}`);
  });
  await render();
  const items = container.querySelector('[data-testid="coach-offer-items"]');
  expect(items?.textContent).toContain("良い点");
  expect(items?.textContent).toContain("コーチなら明日から何をするか");
  expect(items?.textContent).not.toContain("スタート局面の詳しい分析");
  expect(container.querySelector('[data-testid="coach-demo-videos"]')).toBeNull();
  expect(container.textContent).not.toContain("見本動画");
});

// 本体 #1404：読みの水平中心を国旗を除いた名前の中心に合わせる（jsdom では構造とクラスで主張し、実測は PR の T5）。
const classList = (el: Element | null | undefined) => (el?.getAttribute("class") ?? "").split(/\s+/).filter(Boolean);
async function renderCoach(over: Partial<PublicCoach>) {
  const next = { ...coach, ...over };
  rememberCoachDetailPreview(next, 0);
  mocks.api.mockImplementation(async (path: string) => {
    if (path === `/v1/coaches/${coachID}`) return next;
    throw new Error(`unexpected ${path}`);
  });
  await render();
}

it("#1404 T1：読みのあるコーチ（国旗あり）は h1 を国旗の列＋名前の列に分け、読みを名前の列の中央に置く。h1 のテキストは国旗＋名前のまま", async () => {
  await renderCoach({ nickname: "Glenn Smith", country_code: "US" });
  const kana = container.querySelector('[data-testid="coach-kana"]');
  const h1 = container.querySelector("h1");
  const wrapper = kana?.parentElement;
  expect(wrapper?.getAttribute("data-testid")).toBe("coach-name-kana");
  expect(classList(wrapper)).toEqual(expect.arrayContaining(["grid", "w-fit", "max-w-full", "grid-cols-[auto_minmax(0,1fr)]", "gap-y-1.5"]));
  expect(classList(wrapper)).not.toContain("mx-auto");
  expect(h1?.parentElement).toBe(wrapper);
  expect(h1?.textContent).toBe("🇺🇸 Glenn Smith");
  expect(h1?.contains(kana ?? null)).toBe(false);
  expect(classList(h1)).toEqual(["text-2xl", "font-bold", "text-white", "col-span-2", "grid", "grid-cols-subgrid", "items-baseline"]);
  expect(classList(h1?.querySelector('[data-testid="coach-flag"]'))).toEqual(["col-start-1", "whitespace-pre"]);
  expect(h1?.querySelector('[data-testid="coach-name-text"]')?.textContent).toBe("Glenn Smith");
  expect(classList(h1?.querySelector('[data-testid="coach-name-text"]'))).toEqual(expect.arrayContaining(["col-start-2", "justify-self-center"]));
  expect(kana?.textContent).toBe("グレン・スミス");
  expect(classList(kana)).toEqual(["col-start-2", "flex", "justify-center", "whitespace-nowrap", "text-xs", "text-slate-300", "[contain:inline-size]"]);
});

it("#1404 T2：読みの無いコーチ・英語表示では h1 は従来と同じ形で、ラッパーも読みも出ない", async () => {
  await render();
  const h1 = container.querySelector("h1");
  expect(h1?.getAttribute("class")).toBe("text-2xl font-bold text-white");
  expect(h1?.innerHTML).toBe('<span aria-hidden="true" data-testid="coach-flag">🇯🇵 </span>テストコーチ');
  expect(classList(h1?.parentElement)).toEqual(["min-w-0", "flex-1", "space-y-1.5", "break-words"]);
  expect(container.querySelector('[data-testid="coach-name-kana"]')).toBeNull();
  await act(async () => root.unmount());
  root = createRoot(container);
  installEnglish(en);
  setActiveLocale("en");
  await renderCoach({ nickname: "Glenn Smith", country_code: "US" });
  expect(container.querySelector("h1")?.getAttribute("class")).toBe("text-2xl font-bold text-white");
  expect(container.querySelector('[data-testid="coach-kana"]')).toBeNull();
  expect(container.querySelector('[data-testid="coach-name-kana"]')).toBeNull();
});

it("#1404 T3：国旗の無いコーチでも読みは名前の列の中央に置き、読みの幅も列に数える", async () => {
  await renderCoach({ nickname: "松尾祐輝", country_code: undefined });
  const kana = container.querySelector('[data-testid="coach-kana"]');
  expect(container.querySelector("h1")?.textContent).toBe("松尾祐輝");
  expect(container.querySelector('[data-testid="coach-flag"]')).toBeNull();
  expect(kana?.textContent).toBe("マツオ ユウキ");
  expect(classList(kana)).toEqual(["col-start-2", "flex", "justify-center", "whitespace-nowrap", "text-xs", "text-slate-300"]);
});
