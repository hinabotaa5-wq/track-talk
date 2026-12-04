/** @vitest-environment jsdom */
import { act, createElement, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import CoachingPage, { metadata } from "./page";

// /coaching はカードメニューではなく、/coaches と同じ一覧画面を出す（本体 #641）。
// 旧ハブの文言（カード・利用中の方・準備中の説明）は一覧側に出さない。
const apiFetch = vi.fn();
const flags = vi.hoisted(() => ({ coaching: false, list: false, supportList: true, featured: [] as string[] }));
const navigation = { tab: null as string | null };
vi.mock("@/lib/features", async (original) => ({
  ...await original<typeof import("@/lib/features")>(),
  get coachingEnabled() { return flags.coaching; },
  get coachingCoachListEnabled() { return flags.list; },
  get supportPlanListEnabled() { return flags.supportList; },
  get featuredCoachIDs() { return flags.featured; },
}));
vi.mock("next/navigation", () => ({
  useRouter: () => ({ replace: vi.fn() }),
  useSearchParams: () => ({ get: (key: string) => (key === "tab" ? navigation.tab : null) }),
  usePathname: () => "/coaching",
}));
vi.mock("next/link", () => ({
  default: ({ children, href, ...props }: { children: ReactNode; href: string }) => createElement("a", { href, ...props }, children),
}));
// next/dynamic は Next の外では描かないので、React.lazy で同じく遅れて読み込む形に置き換える（本体 #1165）。
vi.mock("next/dynamic", async () => {
  const { createElement, lazy, Suspense } = await import("react");
  return {
    default: (loader: () => Promise<unknown>) => {
      const Lazy = lazy(async () => {
        const loaded = await loader();
        return { default: (typeof loaded === "function" ? loaded : (loaded as { default: unknown }).default) as React.ComponentType };
      });
      return function Dynamic(props: Record<string, unknown>) {
        return createElement(Suspense, { fallback: null }, createElement(Lazy, props));
      };
    },
  };
});
vi.mock("@/lib/api", async (original) => ({ ...await original<typeof import("@/lib/api")>(), apiFetch: (...args: unknown[]) => apiFetch(...args) }));
vi.mock("@/components/auth-provider", () => ({ useAuth: () => ({ token: null, loading: false }) }));

let root: Root;
let container: HTMLDivElement;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  container = document.createElement("div"); document.body.appendChild(container); root = createRoot(container);
  // 特集スライドの初期表示は1時間ごとに交代する（本体 #1169）。並び順に触れるテストが時間帯で揺れないよう、
  // ずらし量 0 の時間バケット（2026-12-04 15:00 JST）に時刻を固定する。
  vi.spyOn(Date, "now").mockReturnValue(Date.parse("2026-12-04T06:00:00.000Z"));
  flags.coaching = false; flags.list = false; flags.supportList = true; flags.featured = [];
  navigation.tab = null;
  apiFetch.mockReset();
  apiFetch.mockImplementation(async (path: string) => {
    if (path === "/v1/coaches") return { coaches: [] };
    if (path === "/v1/coaches/support-plan") return { coaches: [] };
    if (path === "/v1/coaches/c-featured") return { id: "c-featured", nickname: "特集", photo_url: "", events: ["100m"], best_record: "", achievements: "", hitokoto: "", sns_urls: [], on_duty: true, plans: [] };
    throw new Error(`unexpected ${path}`);
  });
});
afterEach(async () => { await act(async () => root.unmount()); container.remove(); vi.unstubAllEnvs(); vi.mocked(Date.now).mockRestore(); });
// 特集ページと一覧は、ビルド時の環境変数 NEXT_PUBLIC_COACHING_FEATURED_COACH_ID で使う側だけを読み込む（本体 #1165）。
// 特集モードの検証は、環境変数を入れてからページを読み込み直す。部品は遅れて読み込まれるので、届くまで待つ。
async function featuredPage(value = "c-featured") {
  vi.stubEnv("NEXT_PUBLIC_COACHING_FEATURED_COACH_ID", value);
  vi.resetModules();
  return (await import("./page")).default;
}
const render = async (Page: () => ReactNode = CoachingPage) => {
  await act(async () => root.render(<Page />));
  // 中身が描かれて落ち着く（3回続けて変わらない）まで待つ。上限は約2秒。
  let last = "";
  for (let i = 0, stable = 0; i < 200 && stable < 3; i++) {
    await act(async () => { await new Promise((resolve) => setTimeout(resolve, 10)); });
    const html = container.innerHTML;
    stable = html !== "" && html === last ? stable + 1 : 0;
    last = html;
  }
};
const hubWords = ["利用中の方", "コーチを選んで動画を送る", "登録しているコーチを見る", "コーチングは準備中です", "コーチ募集・応募状況の確認", "準備中・公開までお待ちください"];

it("メタ説明は旧ハブ前提（準備中・コーチ募集）をやめ、一覧の実態に合わせる", () => {
  expect(metadata.description).not.toContain("準備中");
  expect(metadata.description).not.toContain("募集");
  expect(metadata.description).toContain("コーチの一覧");
});

it("特集モードのメタ説明は回答の固定4項目（良い点・直す点・おすすめのドリル・コーチなら明日から何をするか）を全て含む（本体 #1095）", async () => {
  flags.featured = ["c-featured"];
  vi.resetModules();
  const featured = (await import("./page")).metadata;
  expect(featured.description).toBe("トラックトーク（TrackTalk）のオンラインコーチング。走りの動画を1本送ると、コーチが良い点・直す点・おすすめのドリル・コーチなら明日から何をするかを24時間以内に返します。");
  for (const item of ["良い点", "直す点", "おすすめのドリル", "コーチなら明日から何をするか"]) expect(featured.description).toContain(item);
});

it("コーチングと一覧の両方を開けると、カードメニューではなく一覧を出す", async () => {
  flags.coaching = true;
  flags.list = true;
  await render();
  // 実リスト（空なので空状態）が出て、旧ハブの文言は出ない。
  expect(container.textContent).toContain("まだいません");
  expect(container.querySelector('[role="tabpanel"]')).not.toBeNull();
  expect(container.querySelector("h1")).toBeNull();
  for (const word of hubWords) expect(container.textContent).not.toContain(word);
});

it("?tab=support で直接開くと継続プラン側を出す", async () => {
  flags.coaching = true;
  flags.list = true;
  navigation.tab = "support";
  await render();
  expect(container.querySelector('[role="tabpanel"]')).not.toBeNull();
  for (const word of hubWords) expect(container.textContent).not.toContain(word);
});

it.each([[false, true], [true, false], [false, false]])("一覧フラグとコーチングのどちらかが閉じている間は準備中だけを出し、一覧を取得しない（coaching=%s, list=%s）", async (coaching, list) => {
  flags.coaching = coaching;
  flags.list = list;
  await render();
  expect(container.textContent).toContain("ただいま準備中です");
  expect(container.querySelector('[role="tabpanel"]')).toBeNull();
  for (const word of hubWords) expect(container.textContent).not.toContain(word);
  expect(apiFetch.mock.calls.some(([path]) => path === "/v1/coaches")).toBe(false);
  expect(apiFetch.mock.calls.some(([path]) => path === "/v1/coaches/support-plan")).toBe(false);
});

it("開始の告知がある間も、閉じているときだけ告知と準備中を出す", async () => {
  vi.stubEnv("NEXT_PUBLIC_VIDEO_REVIEW_NOTICE", "11/14(土)に開始します！");
  await render();
  expect(container.textContent).toContain("11/14(土)に開始します！");
  expect(container.textContent).toContain("ただいま準備中です");
});

// 特集モード（本体 #985）：一覧の代わりに特集ページを出し、一覧 API は取らない。切ると一覧に戻る。
it("特集モードでは一覧の代わりに特集ページを出す", async () => {
  flags.coaching = true;
  flags.list = true;
  flags.featured = ["c-featured"];
  await render(await featuredPage());
  // 特集ページ（本体 #991）：ヒーローの h1 は無く、「コーチについて」の見出しに名前が出る。
  expect(container.querySelector("h1")).toBeNull();
  expect(container.querySelector("#featured-about")?.textContent).toBe("特集コーチについて");
  expect(container.querySelector('[role="tabpanel"]')).toBeNull();
  expect(apiFetch.mock.calls.map(([path]) => path)).toEqual(["/v1/coaches/c-featured"]);
});

it("特集モードを切ると従来の一覧に戻る", async () => {
  flags.coaching = true;
  flags.list = true;
  await render();
  expect(container.querySelector('[role="tabpanel"]')).not.toBeNull();
  expect(apiFetch.mock.calls.some(([path]) => path === "/v1/coaches")).toBe(true);
});

it("特集コーチが複数なら、並び順に取得してプロフィールを横スライドにする（本体 #1063）", async () => {
  flags.coaching = true;
  flags.list = true;
  flags.featured = ["c-featured", "c-second"];
  const base = apiFetch.getMockImplementation()!;
  apiFetch.mockImplementation(async (path: string) => (path === "/v1/coaches/c-second" ? { id: "c-second", nickname: "二人目", photo_url: "", events: ["100m"], best_record: "", achievements: "", hitokoto: "", sns_urls: [], on_duty: true, plans: [] } : base(path)));
  await render(await featuredPage("c-featured,c-second"));
  expect(apiFetch.mock.calls.map(([path]) => path)).toEqual(["/v1/coaches/c-featured", "/v1/coaches/c-second"]);
  expect(container.querySelectorAll('[data-testid="featured-slide"]')).toHaveLength(2);
  expect(container.querySelector("#featured-about")?.textContent).toBe("特集コーチについて");
  expect(container.querySelector('[role="tabpanel"]')).toBeNull();
});

it("特集の環境変数が区切りだけで特集コーチが1人もいないときは、従来どおり一覧を出す（本体 #1165）", async () => {
  flags.coaching = true;
  flags.list = true;
  flags.featured = [];
  await render(await featuredPage(","));
  expect(container.querySelector('[role="tabpanel"]')).not.toBeNull();
  expect(apiFetch.mock.calls.some(([path]) => path === "/v1/coaches")).toBe(true);
});
