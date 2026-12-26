/** @vitest-environment jsdom */
import { act, createElement, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { metadata } from "./page";

vi.mock("./public-preview", () => ({ publicPreview: async () => null }));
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
    if (path === "/v1/me/residence") return { country: "JP" };
    if (path === "/v1/coaches") return { coaches: [] };
    if (path === "/v1/coaches/support-plan") return { coaches: [] };
    if (path === "/v1/me/coaching/action-counts") return { player_count: 0, coach_count: 0 };
    if (path === "/v1/coaches/c-featured") return { id: "c-featured", name: "特集", photo_url: "", events: ["100m"], best_record: "", achievements: "", hitokoto: "", sns_urls: [], on_duty: true, plans: [] };
    if (path === "/v1/coaches/c-second") return { id: "c-second", name: "二人目", photo_url: "", events: ["100m"], best_record: "", achievements: "", hitokoto: "", sns_urls: [], on_duty: true, plans: [] };
    throw new Error(`unexpected ${path}`);
  });
});
afterEach(async () => { await act(async () => root.unmount()); container.remove(); vi.unstubAllEnvs(); vi.mocked(Date.now).mockRestore(); });
// 特集の並びはモジュール単位で取り置く（lib/featured-coaches.ts）ので、テストごとに読み込み直してから描く。
const mount = async (english = false) => {
  vi.resetModules();
  const Page = english ? (await import("../en/coaching/page")).default : (await import("./page")).default;
  await act(async () => root.render(await Page()));
};
const render = async (english = false) => {
  await mount(english);
  // 遅延読み込み中の DOM が変化しない時間ではなく、見出しまたは取得エラーを待つ。
  await vi.waitFor(async () => {
    await act(async () => { await Promise.resolve(); });
    expect(container.querySelector('h1, [role="alert"]')).not.toBeNull();
  }, { interval: 10, timeout: 2000 });
};
const hubWords = ["利用中の方", "コーチを選んで動画を送る", "登録しているコーチを見る", "コーチングは準備中です", "コーチ募集・応募状況の確認", "準備中・公開までお待ちください"];

it("メタ説明は特集側の文言に統一し、旧ハブ前提（準備中・コーチ募集）は書かない（本体 #1193）", () => {
  expect(metadata.description).not.toContain("準備中");
  expect(metadata.description).not.toContain("募集");
  expect(metadata.description).toBe("トラックトーク（TrackTalk）の陸上フォーム診断。走りの動画を1本送ると、コーチが動画添削で良い点・直す点・おすすめのドリル・コーチなら明日から何をするかを48時間以内に返します。");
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
  // 見出し文が唯一の h1。プロフィールの名前は h2 のまま（本体 #1710）。
  expect(container.querySelectorAll("h1")).toHaveLength(1);
  expect(container.querySelector("h1")?.textContent).toBe("フォームや練習内容を診断してもらおう！");
  expect(container.querySelector("#featured-about")?.tagName).toBe("H2");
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

  expect(apiFetch.mock.calls.map(([path]) => path).sort()).toEqual([
    "/v1/coaches/c-featured",
    "/v1/coaching/featured-coaches",
    "/v1/me/coaching/action-counts",
    "/v1/me/residence",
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
  // FAQ は children として本体へ渡され、読み込み表示と並んで描かれる。画面の先頭に出ないよう、
  // 読み込み表示が出ている間は globals.css の規則で隠す印が付いていること。
  expect(container.querySelector(".page-loading-screen")).not.toBeNull();
  expect(container.querySelector("[data-coaching-faq]")).not.toBeNull();
});

it("本体の読み込み中は FAQ を隠す規則が globals.css にある", async () => {
  const { readFileSync } = await import("node:fs");
  const { join } = await import("node:path");
  const css = readFileSync(join(process.cwd(), "app/globals.css"), "utf8");
  expect(css).toMatch(/body:has\(\.page-loading-screen\) \[data-coaching-faq\]\s*\{\s*visibility: hidden;/);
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

it("/coaching のタイトル・canonical・OGP はフォーム診断の文案に揃える（#1710 T2）", () => {
  expect(metadata.title).toBe("動画で陸上フォーム診断");
  expect(metadata.alternates).toEqual({ canonical: "/coaching", languages: { ja: "/coaching", en: "/en/coaching", "x-default": "/coaching" } });
  expect(metadata.twitter).toEqual({ card: "summary", images: ["/icons/tracktalk-512.png"], title: "動画で陸上フォーム診断｜TrackTalk", description: metadata.description });
  expect(metadata.openGraph).toEqual({
    images: ["/icons/tracktalk-512.png"],
    locale: "ja_JP",
    alternateLocale: ["en_US"],
    url: "/coaching",
    title: "動画で陸上フォーム診断｜TrackTalk",
    description: metadata.description,
  });
});

it.each([[true, false], [false, false], [true, true], [false, true]])("FAQ と Service・FAQPage は coachingEnabled=%s に追随する（#1710 T4/T6, en=%s）", async (enabled, english) => {
  flags.coaching = enabled;
  await render(english);
  const faq = container.querySelector('section[aria-labelledby="coaching-faq"]');
  const scripts = container.querySelectorAll('script[type="application/ld+json"]');
  if (!enabled) {
    expect(faq).toBeNull();
    expect(scripts).toHaveLength(0);
    return;
  }
  expect(faq?.querySelectorAll("h3")).toHaveLength(9);
  expect(faq?.querySelectorAll("p")).toHaveLength(9);
  expect(scripts).toHaveLength(1);
  const graph = JSON.parse(scripts[0].textContent ?? "{}")["@graph"];
  expect(graph.map((node: { "@type": string; inLanguage: string }) => [node["@type"], node.inLanguage])).toEqual([["Service", "ja"], ["Service", "en"], ["FAQPage", "ja"], ["FAQPage", "en"]]);
  expect(graph[0]).not.toHaveProperty("areaServed");
  expect(graph[1]).not.toHaveProperty("areaServed");
  expect(graph[1].url).toMatch(/\/en\/coaching$/);
  expect(graph[0]).not.toHaveProperty("price");
  expect(graph[0]).not.toHaveProperty("offers");
  expect(graph[2].mainEntity.map((item: { name: string; acceptedAnswer: { text: string } }) => [item.name, item.acceptedAnswer.text])).toEqual(
    [...faq!.querySelectorAll("details")].map((item) => [item.querySelector("summary h3")?.textContent, item.querySelector("p")?.textContent]),
  );
});

it("#1825：特集2人では各スライドに FAQ が入り、横スクローラは1つだけ", async () => {
  flags.coaching = true;
  featuredMock.ids = ["c-featured", "c-second"];
  await render();
  const slides = [...container.querySelectorAll('[data-testid="featured-slide"]')];
  expect(slides).toHaveLength(2);
  expect(container.querySelectorAll(".snap-x")).toHaveLength(1);
  expect(slides.map((slide) => slide.querySelector("[data-coaching-faq] h2")?.id)).toEqual(["coaching-faq", "coaching-faq-2"]);
});

it("#1825：特集0人・取得失敗でも FAQ が表示される", async () => {
  flags.coaching = true;
  await render();
  expect(container.querySelector("h1")?.textContent).toBe("ただいま準備中です");
  expect(container.querySelector("[data-coaching-faq]")).not.toBeNull();
  await act(async () => root.unmount());
  root = createRoot(container);
  featuredMock.error = true;
  await render();
  expect(container.querySelector('[role="alert"]')?.textContent).toBe("読み込みに失敗しました");
  expect(container.querySelector("[data-coaching-faq]")).not.toBeNull();
});

it("#1825：初期 HTML 相当のサーバー描画に FAQ 質問文が含まれる", async () => {
  const { renderToStaticMarkup } = await import("react-dom/server");
  const FeaturedBody = (await import("./featured-body")).default;
  const { CoachingFaq } = await import("./coaching-faq");
  const html = renderToStaticMarkup(<FeaturedBody><CoachingFaq /></FeaturedBody>);
  expect(html).toContain("page-loading-screen");
  expect(html).toContain("data-coaching-faq");
  expect(html).toContain("TrackTalkはどんなサービスですか？");
  expect(html).toContain("医療関係の診断はできますか？");
});

it.each([false, true])("remembers the source on the coaching landing page (English %s)", async english => {
  flags.coaching = true;
  const previous = window.location.href;
  try {
    history.replaceState(null, "", (english ? "/en" : "") + "/coaching?tt_src=share&utm_source=other");
    await render(english);
    const { purchaseSourceHeaders } = await import("@/lib/purchase-source");
    expect(purchaseSourceHeaders()).toEqual({ "X-TrackTalk-Source": "share" });
  } finally {
    history.replaceState(null, "", previous);
    sessionStorage.removeItem("tracktalk.purchase-source");
  }
});

it("本番点検 2026-12-24 #8：特集の取得に失敗しても、サーバーで描いたコーチ一覧（preview）は消さずに失敗と再試行を上に出す", async () => {
  flags.coaching = true;
  featuredMock.error = true;
  vi.resetModules();
  const FeaturedBody = (await import("./featured-body")).default;
  await act(async () => {
    root.render(<FeaturedBody preview={<section data-coaching-preview="">テスト一覧</section>}><p data-testid="faq-only">FAQ</p></FeaturedBody>);
  });
  await vi.waitFor(() => expect(container.querySelector('[role="alert"]')?.textContent).toBe("読み込みに失敗しました"));
  expect(container.querySelector("[data-coaching-preview]")?.textContent).toBe("テスト一覧");
  expect([...container.querySelectorAll("button")].some((button) => button.textContent === "もう一度読み込む")).toBe(true);
  // preview があるときは preview（FAQ 込み）を出し、FAQ を二重に出さない。
  expect(container.querySelector('[data-testid="faq-only"]')).toBeNull();
});

it("サーバーの詳細があれば認証待ちでも一覧を取り直さずスライドを表示する", async () => {
  flags.coaching = true;
  auth.loading = true;
  const Body = (await import("./featured-body")).default;
  const detail = await apiFetch("/v1/coaches/c-featured");
  apiFetch.mockClear();
  await act(async () => root.render(<Body initialCoaches={[detail]} preview={<span>fallback</span>} />));
  expect(container.querySelector(".featured-live [data-testid=featured-profile-header]")).not.toBeNull();
  expect(container.querySelector(".featured-static")?.textContent).toBe("fallback");
  expect(apiFetch.mock.calls.some(([path]) => path.includes("featured-coaches") || path.startsWith("/v1/coaches/"))).toBe(false);
});
