/** @vitest-environment jsdom */
import { act, createElement, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { metadata } from "./page";

const apiFetch = vi.fn();
const flags = vi.hoisted(() => ({ coaching: false, list: false, supportList: true }));
const auth = vi.hoisted(() => ({
  token: null as string | null,
  profile: null as { id: string } | null,
  session: null as { user: { id: string } } | null,
  loading: false,
}));
// 特集の並びは API の DB が正本（本体 #1193）。取得モックで返す並びをテストごとに変える。
const featuredMock = vi.hoisted(() => ({ ids: [] as string[], error: false }));
const navigation = { tab: null as string | null };
vi.mock("@/lib/features", async (original) => ({
  ...await original<typeof import("@/lib/features")>(),
  get coachingEnabled() { return flags.coaching; },
  get coachingCoachListEnabled() { return flags.list; },
  get supportPlanListEnabled() { return flags.supportList; },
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
vi.mock("@/components/auth-provider", () => ({ useAuth: () => auth }));

let root: Root;
let container: HTMLDivElement;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  container = document.createElement("div"); document.body.appendChild(container); root = createRoot(container);
  // 特集スライドの初期表示は1時間ごとに交代する（本体 #1169）。並び順に触れるテストが時間帯で揺れないよう、
  // ずらし量 0 の時間バケット（2026-12-04 15:00 JST）に時刻を固定する。
  vi.spyOn(Date, "now").mockReturnValue(Date.parse("2026-12-04T06:00:00.000Z"));
  flags.coaching = false; flags.list = false; flags.supportList = true;
  auth.token = null; auth.profile = null; auth.session = null; auth.loading = false;
  featuredMock.ids = []; featuredMock.error = false;
  navigation.tab = null;
  apiFetch.mockReset();
  apiFetch.mockImplementation(async (path: string) => {
    if (path === "/v1/coaching/featured-coaches") {
      if (featuredMock.error) throw new Error("featured fetch failed");
      return { coach_ids: featuredMock.ids };
    }
    if (path === "/v1/coaches") return { coaches: [] };
    if (path === "/v1/coaches/support-plan") return { coaches: [] };
    if (path === "/v1/me/coaching/action-counts") return { player_count: 0, coach_count: 0 };
    if (path === "/v1/coaches/c-featured") return { id: "c-featured", nickname: "特集", photo_url: "", events: ["100m"], best_record: "", achievements: "", hitokoto: "", sns_urls: [], on_duty: true, plans: [] };
    if (path === "/v1/coaches/c-second") return { id: "c-second", nickname: "二人目", photo_url: "", events: ["100m"], best_record: "", achievements: "", hitokoto: "", sns_urls: [], on_duty: true, plans: [] };
    throw new Error(`unexpected ${path}`);
  });
});
afterEach(async () => { await act(async () => root.unmount()); container.remove(); vi.unstubAllEnvs(); vi.mocked(Date.now).mockRestore(); });
// 特集の並びはモジュール単位で取り置く（lib/featured-coaches.ts）ので、テストごとに読み込み直してから描く。
const mount = async () => {
  vi.resetModules();
  const Page = (await import("./page")).default;
  await act(async () => root.render(<Page />));
};
const render = async () => {
  await mount();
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

it("メタ説明は特集側の文言に統一し、旧ハブ前提（準備中・コーチ募集）は書かない（本体 #1193）", () => {
  expect(metadata.description).not.toContain("準備中");
  expect(metadata.description).not.toContain("募集");
  expect(metadata.description).toBe("トラックトーク（TrackTalk）のオンラインコーチング。走りの動画を1本送ると、コーチが良い点・直す点・おすすめのドリル・コーチなら明日から何をするかを48時間以内に返します。");
});

it("メタ説明は回答の固定4項目（良い点・直す点・おすすめのドリル・コーチなら明日から何をするか）を全て含む（本体 #1095）", () => {
  for (const item of ["良い点", "直す点", "おすすめのドリル", "コーチなら明日から何をするか"]) expect(metadata.description).toContain(item);
});

const coachListElements = '[role="tablist"], [role="tab"], [role="tabpanel"], li[id^="coach-"]';

function expectPreparingWithoutCoachList() {
  expect(container.querySelector("h1")?.textContent).toBe("ただいま準備中です");
  expect(container.textContent).toContain("コーチの登録は招待制です。");
  expect(container.querySelector('a[href="/coach"]')?.textContent).toBe("招待コードを入力する");
  expect(container.querySelector(coachListElements)).toBeNull();
  expect(container.querySelector("#featured-about")).toBeNull();
  for (const word of hubWords) expect(container.textContent).not.toContain(word);
  expect(apiFetch.mock.calls.some(([path]) => path === "/v1/coaches" || path === "/v1/coaches/support-plan")).toBe(false);
}

it("特集コーチが0人なら準備中を表示し、コーチ一覧を取得しない", async () => {
  flags.coaching = true;
  flags.list = true;
  await render();
  expectPreparingWithoutCoachList();
  expect(apiFetch.mock.calls.map(([path]) => path)).toEqual(["/v1/coaching/featured-coaches"]);
});

it("?tab=support で直接開いても、特集コーチが0人なら準備中を表示する", async () => {
  flags.coaching = true;
  flags.list = true;
  navigation.tab = "support";
  await render();
  expectPreparingWithoutCoachList();
  expect(apiFetch.mock.calls.map(([path]) => path)).toEqual(["/v1/coaching/featured-coaches"]);
});

it.each([[false, true], [true, false], [false, false]])("一覧フラグとコーチングのどちらかが閉じていて特集が0人なら準備中だけを出す（coaching=%s, list=%s）", async (coaching, list) => {
  flags.coaching = coaching;
  flags.list = list;
  await render();
  expectPreparingWithoutCoachList();
  expect(apiFetch.mock.calls.map(([path]) => path)).toEqual(coaching ? ["/v1/coaching/featured-coaches"] : []);
});

it("開始の告知がある間も、閉じているときだけ告知と準備中を出す", async () => {
  vi.stubEnv("NEXT_PUBLIC_VIDEO_REVIEW_NOTICE", "11/14(土)に開始します！");
  await render();
  expect(container.textContent).toContain("11/14(土)に開始します！");
  expect(container.textContent).toContain("ただいま準備中です");
});

it.each([true, false])("特集コーチがいれば一覧フラグにかかわらず特集ページを出す（list=%s）", async (list) => {
  flags.coaching = true;
  flags.list = list;
  featuredMock.ids = ["c-featured"];
  await render();
  // 特集ページ（本体 #991）：ヒーローの h1 は無く、プロフィールの見出し（h2）は国旗＋名前だけ（本体 #1238）。
  expect(container.querySelector("h1")).toBeNull();
  expect(container.querySelector("#featured-about")?.textContent).toBe("特集");
  expect(container.querySelector(coachListElements)).toBeNull();
  expect(apiFetch.mock.calls.map(([path]) => path)).toEqual(["/v1/coaching/featured-coaches", "/v1/coaches/c-featured"]);
});

it("選手がログイン中に /coaching を開いてもコーチ専用エンドポイントを呼ばない", async () => {
  flags.coaching = true;
  auth.token = "player-token";
  auth.profile = { id: "player-1" };
  auth.session = { user: { id: "player-1" } };
  featuredMock.ids = ["c-featured"];

  await render();

  expect(apiFetch.mock.calls.map(([path]) => path)).toEqual([
    "/v1/coaching/featured-coaches",
    "/v1/coaches/c-featured",
    "/v1/me/coaching/action-counts",
  ]);
  for (const path of ["/v1/coach/requests", "/v1/coach/me/earnings", "/v1/coach/me/prices"]) {
    expect(apiFetch).not.toHaveBeenCalledWith(path, expect.anything());
  }
});

it("特集の取得中は読み込み表示だけを出す", async () => {
  flags.coaching = true;
  flags.list = true;
  apiFetch.mockReturnValue(new Promise(() => {}));
  await mount();
  await vi.waitFor(() => expect(apiFetch).toHaveBeenCalledWith("/v1/coaching/featured-coaches"));
  expect(container.querySelector('[role="status"][aria-busy="true"]')?.textContent).toBe("読み込み中...");
  expect(container.querySelector("h1, #featured-about")).toBeNull();
  expect(container.querySelector(coachListElements)).toBeNull();
  expect(apiFetch).toHaveBeenCalledTimes(1);
});

it("特集コーチが複数なら、並び順に取得してプロフィールを横スライドにする（本体 #1063）", async () => {
  flags.coaching = true;
  flags.list = true;
  featuredMock.ids = ["c-featured", "c-second"];
  await render();
  expect(apiFetch.mock.calls.map(([path]) => path)).toEqual(["/v1/coaching/featured-coaches", "/v1/coaches/c-featured", "/v1/coaches/c-second"]);
  expect(container.querySelectorAll('[data-testid="featured-slide"]')).toHaveLength(2);
  expect(container.querySelector("#featured-about")?.textContent).toBe("特集");
  expect(container.querySelector(coachListElements)).toBeNull();
});

it("特集の取得に失敗したら準備中ではなく失敗と再試行を出し、再試行で特集が出る（本体 #1433）", async () => {
  flags.coaching = true;
  flags.list = true;
  featuredMock.error = true;
  await render();
  expect(container.querySelector("h1")?.textContent).not.toBe("ただいま準備中です");
  expect(container.querySelector('[role="alert"]')?.textContent).toBe("読み込みに失敗しました");
  const retry = [...container.querySelectorAll("button")].find((button) => button.textContent === "もう一度読み込む");
  expect(retry).toBeTruthy();
  expect(container.querySelector(coachListElements)).toBeNull();
  expect(apiFetch.mock.calls.map(([path]) => path)).toEqual(["/v1/coaching/featured-coaches"]);

  featuredMock.error = false;
  featuredMock.ids = ["c-featured"];
  await act(async () => { retry?.click(); });
  await vi.waitFor(() => expect(container.querySelector("#featured-about")?.textContent).toBe("特集"));
  expect(apiFetch.mock.calls.map(([path]) => path)).toEqual(["/v1/coaching/featured-coaches", "/v1/coaching/featured-coaches", "/v1/coaches/c-featured"]);
});
