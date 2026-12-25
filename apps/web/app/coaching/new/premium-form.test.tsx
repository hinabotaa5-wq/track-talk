/** @vitest-environment jsdom */
import { rememberPurchaseSource } from "@/lib/purchase-source";
import { act, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { installEnglish, setActiveLocale } from "@/lib/i18n";
import { en } from "@/lib/i18n-en";

// プレミアムの申込（本体 #1053、#2285 で動画単位）。動画1〜5本を送り、動画ごとに記入欄がある。
// この時のタイム・風速は全動画に出る（コンディション欄は無い）。
const apiFetch = vi.fn();
const upload = vi.hoisted(() => vi.fn());
// 変換待ち（本体 #2030 で送信と分けた）。既定はすぐ ready。
const ready = vi.hoisted(() => vi.fn());
const duration = vi.hoisted(() => vi.fn());
const router = { replace: vi.fn(), push: vi.fn() };
vi.mock("next/navigation", () => ({ useRouter: () => router }));
// 削除確認は常に「外す」を選んだことにする（本体 #2285）。
vi.mock("@/components/confirm-dialog", () => ({ useConfirm: () => async () => true }));
vi.mock("next/link", () => ({ default: ({ href, children, ...props }: { href: string; children: ReactNode }) => <a href={href} {...props}>{children}</a> }));
vi.mock("@/lib/api", async (original) => ({ ...await original<typeof import("@/lib/api")>(), apiFetch: (...args: unknown[]) => apiFetch(...args) }));
const auth = vi.hoisted(() => ({ session: { user: { id: "u1" } } as { user: { id: string } } | null, token: "tok" as string | null, profile: { purchase_notice_required: false } as Record<string, unknown> }));
vi.mock("@/components/auth-provider", () => ({
  useAuth: () => ({ session: auth.session, token: auth.token, loading: false, profile: auth.profile }),
}));
vi.mock("@/lib/review", async (original) => ({ ...await original<typeof import("@/lib/review")>(), videoDuration: (...args: unknown[]) => duration(...args) }));
vi.mock("@/lib/cloudinary-upload", async (original) => ({
  ...await original<typeof import("@/lib/cloudinary-upload")>(),
  // プレミアムは送信だけの関数と変換待ちを分けて使う（本体 #2030）。upload の引数位置（signal は 5 番目）は従来どおりにそろえる。
  sendVideoToCloudinary: (file: unknown, signed: unknown, onProgress: unknown, signal: unknown) => upload(file, signed, null, onProgress, signal),
  waitForVideoReady: (...args: unknown[]) => ready(...args),
}));
const { PremiumRequestForm } = await import("./premium-form");

let root: Root;
let container: HTMLDivElement;
let uploads = 0;
// true にすると署名に eager が付き、送信後に変換待ち（ready）を呼ぶ。
let eagerSign = false;
const created: Record<string, unknown>[] = [];
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  container = document.createElement("div");
  document.body.appendChild(container);
  root = createRoot(container);
  uploads = 0;
  upload.mockReset();
  upload.mockImplementation(async (_file: File, signed: { public_id: string }) => ({ public_id: signed.public_id }));
  ready.mockReset();
  ready.mockResolvedValue(undefined);
  eagerSign = false;
  duration.mockReset();
  duration.mockResolvedValue(10);
  created.length = 0;
  router.push.mockReset();
  router.replace.mockReset();
  auth.session = { user: { id: "u1" } }; auth.token = "tok"; auth.profile = { purchase_notice_required: false };
  window.history.replaceState(null, "", "/coaching/new?plan=premium&coach=c1&pay=card");
  apiFetch.mockReset();
  apiFetch.mockImplementation(async (path: string, options?: { method?: string; body?: string }) => {
    if (path.startsWith("/v1/coaching/nominees")) {
      return { coaches: [{ id: "c1", name: "テストコーチ", photo_url: "", events: ["100m"], years: 1, best_record: "", achievements: "", locale: "ja", premium_price_yen: 8000 }] };
    }
    if (path.startsWith("/v1/coaching/estimate")) return { payments: true, due_at: "2026-11-29T12:00:00+09:00" };
    if (path === "/v1/me/coaching/coupons") return { coupons: { count: 0 } };
    if (path.startsWith("/v1/uploads/coaching-video")) return { public_id: `coaching/v${++uploads}`, ...(eagerSign ? { eager: "e", eager_async: "true" } : {}) };
    if (path === "/v1/coaching/requests" && options?.method === "POST") {
      created.push(JSON.parse(options.body ?? "{}"));
      return { id: "r1" };
    }
    throw new Error(`unexpected ${path}`);
  });
});
afterEach(async () => {
  await act(async () => root.unmount());
  container.remove();
  setActiveLocale("ja");
});

async function flush() {
  for (let i = 0; i < 10; i++) await act(async () => { await Promise.resolve(); });
}

function deferred<T>() {
  let resolve!: (value: T | PromiseLike<T>) => void;
  let reject!: (error: unknown) => void;
  const promise = new Promise<T>((res, rej) => { resolve = res; reject = rej; });
  return { promise, resolve, reject };
}

const signCalls = () => apiFetch.mock.calls.filter(([path]) => String(path).startsWith("/v1/uploads/coaching-video")).length;
const requestCalls = () => apiFetch.mock.calls.filter(([path, options]) => path === "/v1/coaching/requests" && options?.method === "POST").length;
const uploadCallsFor = (name: string) => upload.mock.calls.filter(([file]) => (file as File).name === name).length;

async function render() {
  await act(async () => root.render(<PremiumRequestForm />));
  await flush();
}

const button = (text: string) => {
  const found = [...container.querySelectorAll("button")].find((b) => b.textContent === text);
  if (!found) throw new Error(`button not found: ${text}`);
  return found as HTMLButtonElement;
};
const groups = () => [...container.querySelectorAll('[data-testid="premium-unit"]')] as HTMLElement[];

// 動画の組を用意する（本体 #2285）。最初の空の組はそのまま使い、2組目からは追加ボタンで増やす。
// label は旧テストの名残で、テーマ選択は無い。必須の記入欄を note で埋める（null なら埋めない）。
const defaultNote = "接地を見てほしい";
async function addGroup(_label: string, note: string | null = defaultNote) {
  const existing = groups();
  const reusable = existing.length === 1 && !existing[0].dataset.testUsed && !existing[0].querySelector('[data-testid="premium-video"]')
    && !(existing[0].querySelector('textarea[name="note"]') as HTMLTextAreaElement).value;
  if (!reusable) await act(async () => button("＋動画を追加する").click());
  const all = groups();
  all[all.length - 1].dataset.testUsed = "1";
  if (note !== null) await type(all[all.length - 1].querySelector('textarea[name="note"]') as HTMLTextAreaElement, note);
}

// 動画を追加する。組に既に動画がある場合は新しい組を作り、記入欄も埋める。
// 必須欄「動画の中でどの選手か」（本体 #1175）が空のまま（1本目など）なら、fill で埋める（null なら埋めない）。
async function addVideo(group: HTMLElement, name: string, fill: string | null = "3レーン") {
  let target = group;
  if (!target.querySelector('input[type="file"]')) {
    await addGroup("動画");
    target = groups()[groups().length - 1];
  }
  const input = target.querySelector('input[type="file"]') as HTMLInputElement;
  Object.defineProperty(input, "files", { configurable: true, value: [new File(["x"], name, { type: "video/mp4" })] });
  await act(async () => { input.dispatchEvent(new Event("change", { bubbles: true })); });
  await flush();
  const subjects = target.querySelectorAll<HTMLInputElement>('input[name="subject_description"]');
  const last = subjects[subjects.length - 1];
  if (fill !== null && last && !last.value) await type(last, fill);
}

async function type(el: HTMLInputElement | HTMLTextAreaElement, value: string) {
  const proto = el instanceof HTMLTextAreaElement ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
  await act(async () => {
    Object.getOwnPropertyDescriptor(proto, "value")!.set!.call(el, value);
    el.dispatchEvent(new Event("input", { bubbles: true }));
  });
}

it("指定したコーチが見つからない場合はコーチ紹介ページへのリンクを出す", async () => {
  window.history.replaceState(null, "", "/coaching/new?plan=premium&coach=unknown&pay=card");
  await render();
  expect(container.querySelector('a[href="/coaching"]')?.textContent).toBe("コーチ紹介ページを見る");
  expect(container.textContent).not.toContain("プレミアムのコーチ一覧");
});

it("未ログインならフォームを描画せず、プラン・コーチ・支払い方法を保持してログインへ誘導する", async () => {
  auth.session = null;
  auth.token = null;
  await render();
  expect(router.replace).toHaveBeenCalledWith("/login?next=%2Fcoaching%2Fnew%3Fplan%3Dpremium%26coach%3Dc1%26pay%3Dcard");
  expect(container.querySelector("form")).toBeNull();
  expect(apiFetch).not.toHaveBeenCalled();
});

it("テーマのチップは無く、動画の組を増やせる。記入欄は全ての組に出て、タイム等は全動画に出る（本体 #2285）", async () => {
  await render();
  for (const label of ["＋レース", "＋スタート", "＋後半", "＋トレーニング"]) {
    expect([...container.querySelectorAll("button")].map((b) => b.textContent)).not.toContain(label);
  }
  expect(container.querySelector('[data-testid="premium-add-unit"]')?.textContent).toBe("＋動画を追加する");
  await addGroup("レース");
  await addGroup("トレーニング");
  await addGroup("トレーニング");
  expect(groups().map((g) => g.querySelector("p")?.textContent)).toEqual(["動画1", "動画2", "動画3"]);
  expect(container.querySelector('input[name="title"]')).toBeNull();
  for (const g of groups()) expect(g.querySelector('textarea[name="note"]')).not.toBeNull();
  await addVideo(groups()[0], "race.mp4");
  await addVideo(groups()[1], "drill.mp4");
  expect(signCalls()).toBe(2);
  expect(upload).toHaveBeenCalledTimes(2);
  expect([...groups()[0].querySelectorAll('[data-testid="premium-video-upload-status"]')].map((el) => el.textContent)).toEqual(["アップロード完了"]);
  expect(groups()[0].querySelector('input[name="race_time"]')).not.toBeNull();
  expect(groups()[0].querySelector('input[name="wind_speed"]')).not.toBeNull();
  // 本体 #1201 T5：レースの動画の入力は「この時のタイム／風速」だけで、コンディションの欄は無い。
  expect(groups()[0].querySelector('[name="body_condition"]')).toBeNull();
  expect(groups()[0].textContent).not.toContain("コンディション");
  expect(groups()[1].querySelector('input[name="race_time"]')).not.toBeNull();
  expect(groups()[1].querySelector('input[name="wind_speed"]')).not.toBeNull();
});

// 本体 #2285：動画ごとの記入欄。500文字カウンターと超過警告をその場で出し、黙って切らない。
it("#2285: 記入欄のラベルは「この動画について見てほしいこと」で、カウンターと500文字超過警告が出る", async () => {
  await render();
  await addGroup("トレーニング");
  const area = groups()[0].querySelector('textarea[name="note"]') as HTMLTextAreaElement;
  expect(area.closest("label")?.querySelector("span")?.textContent).toBe("この動画について見てほしいこと");
  expect(area.placeholder).toBe("例：加速局面で前傾を保つことを意識している。接地の仕方を見てほしい");
  expect(area.maxLength).toBe(-1);
  expect(area.closest("label")?.textContent).toContain(`${[...defaultNote].length}/500文字`);
  await type(area, "あ".repeat(501));
  expect(area.value).toHaveLength(501);
  expect(area.closest("label")?.textContent).toContain("501/500文字");
  expect(area.closest("label")?.textContent).toContain("500文字以内で入力してください（1文字オーバー）");
  await type(area, "あ".repeat(500));
  expect(area.closest("label")?.textContent).toContain("500/500文字");
  expect(area.closest("label")?.textContent).not.toContain("文字オーバー");
});

it("#2285: 記入欄は必須（必須の表示は出さない）。未記入・空白だけの動画があると確認へ進めず、エラー一覧とその欄に指摘が出て、直すと消える", async () => {
  await render();
  await addGroup("トレーニング", null);
  await addGroup("スタート", "   ");
  await addVideo(groups()[0], "a.mp4");
  await addVideo(groups()[1], "b.mp4");
  const label = groups()[0].querySelector('textarea[name="note"]')!.closest("label")!;
  expect(label.textContent).not.toContain("必須");
  expect(label.textContent).not.toContain("任意");
  await submitForm();
  expect(confirmShown()).toBe(false);
  const alerts = groups().map((g) => g.querySelector('textarea[name="note"]')!.closest("label")!.querySelector('[role="alert"]')?.textContent);
  expect(alerts).toEqual(["動画1：この動画について見てほしいことを入力してください", "動画2：この動画について見てほしいことを入力してください"]);
  const problems = container.querySelector('[data-testid="premium-problems"]');
  expect(problems?.textContent).toContain("入力を確認してください");
  expect([...problems!.querySelectorAll("button")].map((b) => b.textContent)).toEqual(alerts);
  expect(groups()[0].querySelector('textarea[name="note"]')!.getAttribute("aria-invalid")).toBe("true");
  // 書いた欄から指摘が消え、全ての動画に記入すると確認へ進める。
  await type(groups()[0].querySelector('textarea[name="note"]') as HTMLTextAreaElement, "スタートを見てほしい");
  expect(groups()[0].querySelector('[role="alert"]')).toBeNull();
  await type(groups()[1].querySelector('textarea[name="note"]') as HTMLTextAreaElement, "腕振りを意識している");
  await submitForm();
  expect(confirmShown()).toBe(true);
});

// 本体 #1178 T2：プレミアムも差し戻しがあり得る（API にプランの制限なし）ので、動画・グループの入力欄の下に同じ案内文を常時出す。
// 本体 #1201 T5：選手情報（任意）のラベルは「自己ベスト」（「PB（自己ベスト）」表記はやめた）。
// スタンダードと揃えて単位「（秒）」を付ける（数字キーボード対応）。
it("#1201 T5: 選手情報のラベルは「自己ベスト」と「目標タイム」", async () => {
  await render();
  const info = [...container.querySelectorAll("fieldset")].find((f) => f.querySelector("legend")?.textContent === "選手情報")!;
  expect(info.querySelector('input[name="pb"]')!.closest("label")?.querySelector("span")?.textContent).toBe("自己ベスト");
  expect(info.textContent).toContain("目標タイム");
  expect(container.textContent).not.toContain("PB（自己ベスト）");
});

// タイム欄は通常のキーボード（中・長距離の「1:58.30」の「:」を打てるように。差分監査 U-1）。type="number" にはせず、値は自由文のまま送る。
it("タイム欄（自己ベスト・目標タイム・この時のタイム）は「:」を打てる通常のキーボードで、例は短距離と中・長距離の両方", async () => {
  await render();
  await addVideo(groups()[0], "race.mp4");
  const pb = container.querySelector('input[name="pb"]') as HTMLInputElement;
  const goal = container.querySelector('input[name="goal_time"]') as HTMLInputElement;
  const race = groups()[0].querySelector('input[name="race_time"]') as HTMLInputElement;
  const wind = groups()[0].querySelector('input[name="wind_speed"]') as HTMLInputElement;
  for (const input of [pb, goal, race]) {
    expect(input.getAttribute("inputmode")).toBeNull();
    expect(input.type).toBe("text");
  }
  expect(wind.getAttribute("inputmode")).toBe("text");
  expect(wind.placeholder).toBe("例：-1.2、向かい風で強い");
  expect(pb.closest("label")?.querySelector("span")?.textContent).toBe("自己ベスト");
  expect(goal.closest("label")?.querySelector("span")?.textContent).toBe("目標タイム");
  expect(race.closest("label")?.querySelector("span")?.textContent).toBe("この時のタイム（任意）");
  expect([pb.placeholder, goal.placeholder, race.placeholder]).toEqual(["例：11.20、1:58.30", "例：10.90、1:55.00", "例：11.02、2:01.45"]);
});

it("英語表示でもタイム欄の単位とプレースホルダが英語で出て、日本語が残らない", async () => {
  installEnglish(en);
  setActiveLocale("en");
  await render();
  await addVideo(groups()[0], "race.mp4");
  const pb = container.querySelector('input[name="pb"]') as HTMLInputElement;
  const goal = container.querySelector('input[name="goal_time"]') as HTMLInputElement;
  const race = groups()[0].querySelector('input[name="race_time"]') as HTMLInputElement;
  const labels = [pb, goal, race].map((input) => input.closest("label")?.querySelector("span")?.textContent ?? "");
  expect(labels.slice(0, 2)).toEqual(["Personal best", "Target time"]);
  expect([pb.placeholder, goal.placeholder, race.placeholder]).toEqual(["e.g. 11.20, 1:58.30", "e.g. 10.90, 1:55.00", "e.g. 11.02, 2:01.45"]);
  for (const text of [...labels, pb.placeholder, goal.placeholder, race.placeholder]) expect(text).not.toMatch(/[\u3040-\u30ff\u4e00-\u9fff（）]/);
  for (const input of [pb, goal, race]) expect(input.getAttribute("inputmode")).toBeNull();
});

it("自己ベスト・目標タイムは入力した文字列のまま送る（数字以外を含んでも変えない）", async () => {
  await render();
  await addGroup("レース");
  await addVideo(groups()[0], "race.mp4");
  await type(container.querySelector('input[name="pb"]') as HTMLInputElement, "11秒20（2025年）");
  await type(container.querySelector('input[name="goal_time"]') as HTMLInputElement, "10.90");
  await act(async () => button("申込み内容を確認する").click());
  await act(async () => button("確定してお支払いへ").click());
  await flush();
  expect(created).toHaveLength(1);
  expect(created[0].pb).toBe("11秒20（2025年）");
  expect(created[0].goal_time).toBe("10.90");
});

it("T2: 内容確認の案内文を動画の組の下、お支払いの上に常時出す", async () => {
  await render();
  const notice = container.querySelector('[data-testid="review-info-request-notice"]');
  expect(notice?.textContent).toBe("動画や相談内容だけでは分からない点がある場合、コーチから内容確認の質問が届くことがあります。届いたら24時間以内に答えると、その内容で添削が進みます。期限を過ぎると依頼は終了します。");
  expect(notice?.getAttribute("role")).toBeNull();
  expect(container.querySelector('[data-testid="premium-add-unit"]')!.compareDocumentPosition(notice!) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  await addGroup("レース");
  expect(groups()[0].compareDocumentPosition(notice!) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  expect(container.querySelector('button[type="submit"]')!.compareDocumentPosition(notice!) & Node.DOCUMENT_POSITION_PRECEDING).toBeTruthy();
});

it("本体 #1200: 期限切れ時の返金案内は割引クーポンの返還として常時出し、チケットの返還は書かない", async () => {
  await render();
  const texts = Array.from(container.querySelectorAll("p")).map((p) => p.textContent);
  expect(texts).toContain("期限までに回答が届かなかった場合は、お支払いを取り消すか全額を返金します。割引クーポンは返還します。");
  expect(texts).toContain("依頼がコーチに届いた時刻から48時間以内に、回答が届きます。");
  expect(container.textContent).not.toContain("（再提出時は再提出から48時間以内）");
  const hours = Array.from(container.querySelectorAll("p")).find((p) => p.textContent === "依頼がコーチに届いた時刻から48時間以内に、回答が届きます。");
  const refund = Array.from(container.querySelectorAll("p")).find((p) => p.textContent?.startsWith("期限までに回答が届かなかった場合は"));
  expect(hours?.className).toBe(refund?.className);
  expect(texts.some((text) => text?.includes("チケット") && text.includes("返還"))).toBe(false);
});

it("動画のない組があると確認へ進めず、外せば送れる。送る形は動画ごとの記入と任意入力（本体 #2285）", async () => {
  await render();
  await addGroup("レース");
  await addGroup("トレーニング");
  await addGroup("後半");
  await addVideo(groups()[0], "race.mp4");
  await addVideo(groups()[1], "drill1.mp4");
  await addVideo(groups()[1], "drill2.mp4");
  expect(signCalls()).toBe(3);
  expect(upload).toHaveBeenCalledTimes(3);
  await type(groups()[0].querySelector('input[name="race_time"]') as HTMLInputElement, "11秒02");
  await type(groups()[0].querySelector('textarea[name="note"]') as HTMLTextAreaElement, "後半の失速を減らしたい");
  await type(groups()[1].querySelector('textarea[name="note"]') as HTMLTextAreaElement, "接地を体の真下に");
  await act(async () => button("申込み内容を確認する").click());
  expect(container.textContent).toContain("動画3：動画を追加してください");
  expect(container.querySelector('[data-testid="premium-problems"]')?.textContent).toContain("動画3：動画を追加してください");
  await act(async () => (groups()[2].querySelector("button") as HTMLButtonElement).click());
  await act(async () => button("申込み内容を確認する").click());
  expect(container.textContent).toContain("動画1の説明");
  expect(container.textContent).toContain("後半の失速を減らしたい");
  expect(container.textContent).toContain("動画2の説明");
  expect(container.textContent).toContain("接地を体の真下に");
  expect(container.textContent).toContain("動画3の説明");
  await act(async () => button("確定してお支払いへ").click());
  await flush();
  expect(created).toHaveLength(1);
  expect(signCalls()).toBe(3);
  expect(upload).toHaveBeenCalledTimes(3);
  expect(created[0].plan).toBe("premium");
  expect(created[0].groups).toBeUndefined();
  expect(created[0].videos).toEqual([
    { video_public_id: "coaching/v1", subject_description: "3レーン", note: "後半の失速を減らしたい", race_time: "11秒02", wind_speed: null },
    { video_public_id: "coaching/v2", subject_description: "3レーン", note: "接地を体の真下に", race_time: null, wind_speed: null },
    { video_public_id: "coaching/v3", subject_description: "3レーン", note: defaultNote, race_time: null, wind_speed: null },
  ]);
});

it("動画の組は最大5組で、5組作ると追加の入口が消える（本体 #2285）", async () => {
  await render();
  await addGroup("トレーニング");
  for (let i = 1; i <= 5; i++) await addVideo(groups()[0], `drill${i}.mp4`);
  await flush();
  expect(groups()).toHaveLength(5);
  expect(container.querySelectorAll('[data-testid="premium-video"]')).toHaveLength(5);
  expect(container.textContent).toContain("動画（5/5本・1本60秒まで）");
  expect(container.querySelector('input[type="file"]')).toBeNull();
  expect(container.querySelector('[data-testid="premium-add-unit"]')).toBeNull();
  expect(signCalls()).toBe(5);
  expect(upload).toHaveBeenCalledTimes(5);
  expect(uploadCallsFor("drill6.mp4")).toBe(0);
});

it("動画でないファイルを選ぶと「動画ファイルを選んでください」が出て取り込まれず、動画は従来どおり取り込まれる（本体 #1109 T3）", async () => {
  await render();
  await addGroup("レース");
  const group = groups()[0];
  const input = group.querySelector('input[type="file"]') as HTMLInputElement;
  Object.defineProperty(input, "files", { configurable: true, value: [new File(["x"], "memo.png", { type: "image/png" })] });
  await act(async () => { input.dispatchEvent(new Event("change", { bubbles: true })); });
  await flush();
  expect(container.textContent).toContain("動画ファイルを選んでください");
  expect(group.querySelector('input[name="race_time"]')).toBeNull();
  expect(signCalls()).toBe(0);
  expect(upload).not.toHaveBeenCalled();
  await addVideo(group, "race.mp4");
  expect(container.textContent).not.toContain("動画ファイルを選んでください");
  expect(group.querySelector('input[name="race_time"]')).not.toBeNull();
});
it("利用者を切り替えると、前の利用者のクーポン残数は新しい取得が終わるまで出さない（本体 #1108 T1）", async () => {
  let resolveCoupons!: (value: unknown) => void;
  apiFetch.mockImplementation(async (path: string, options?: { token?: string }) => {
    if (path.startsWith("/v1/coaching/nominees")) {
      return { coaches: [{ id: "c1", name: "テストコーチ", photo_url: "", events: ["100m"], years: 1, best_record: "", achievements: "", locale: "ja", premium_price_yen: 8000 }] };
    }
    if (path.startsWith("/v1/coaching/estimate")) return { payments: true, due_at: "2026-11-29T12:00:00+09:00" };
    if (path === "/v1/me/coaching/coupons") {
      if (options?.token === "tok") return { coupons: { available: 2, amount_yen: 1000, next_expires_at: null } };
      return new Promise((res) => { resolveCoupons = res; });
    }
    throw new Error(`unexpected ${path}`);
  });
  await render();
  expect(container.textContent).toContain("クーポンを使う（残り 2 枚）");
  auth.token = "tok-b"; auth.session = { user: { id: "u2" } };
  await act(async () => root.render(<PremiumRequestForm />));
  await flush();
  expect(container.textContent).not.toContain("残り 2 枚");
  await act(async () => { resolveCoupons({ coupons: { available: 1, amount_yen: 1000, next_expires_at: null } }); });
  await flush();
  expect(container.textContent).toContain("クーポンを使う（残り 1 枚）");
});

it("英語表示ではプレミアムのクーポン額もドル換算で出す（本体 #1292）", async () => {
  const { en } = await import("@/lib/i18n-en");
  const { installEnglish, setActiveLocale } = await import("@/lib/i18n");
  installEnglish(en);
  setActiveLocale("en");
  try {
    apiFetch.mockImplementation(async (path: string) => {
      if (path.startsWith("/v1/coaching/nominees")) {
        return { coaches: [{ id: "c1", name: "テストコーチ", photo_url: "", events: ["100m"], years: 1, best_record: "", achievements: "", locale: "ja", premium_price_yen: 8000 }] };
      }
      if (path.startsWith("/v1/coaching/estimate")) return { payments: true, due_at: "2026-11-29T12:00:00+09:00" };
      if (path === "/v1/me/coaching/coupons") return { coupons: { available: 2, amount_yen: 1000, next_expires_at: null } };
      throw new Error(`unexpected ${path}`);
    });
    await render();
    expect(container.textContent).toContain("Use a coupon (2 remaining)");
    expect(container.textContent).not.toContain("$6.25 coupon");
  } finally {
    setActiveLocale("ja");
  }
});

// 本体 #1453 T8：プレミアムでも ¥3,000 未満の申込みではクーポンを選べず、理由を出す。¥3,000 以上なら −¥2,000 の内訳になる。
it.each([
  [2999, true, ""],
  [3000, false, "価格 3,000円（税込） − クーポン 1,000円 ＝ お支払い 2,000円（税込）"],
  [8000, false, "価格 8,000円（税込） − クーポン 1,000円 ＝ お支払い 7,000円（税込）"],
] as const)("プレミアム価格 %d 円ではクーポンの選択肢が disabled=%s（#1453 T8）", async (price, disabled, breakdown) => {
  apiFetch.mockImplementation(async (path: string) => {
    if (path.startsWith("/v1/coaching/nominees")) {
      return { coaches: [{ id: "c1", name: "テストコーチ", photo_url: "", events: ["100m"], years: 1, best_record: "", achievements: "", locale: "ja", premium_price_yen: price }] };
    }
    if (path.startsWith("/v1/coaching/estimate")) return { payments: true, due_at: "2026-11-29T12:00:00+09:00" };
    if (path === "/v1/me/coaching/coupons") return { coupons: { available: 1, amount_yen: 1000, next_expires_at: null } };
    throw new Error(`unexpected ${path}`);
  });
  await render();
  const chipButton = button("クーポンを使う（残り 1 枚）") as HTMLButtonElement;
  expect(chipButton.disabled).toBe(disabled);
  await act(async () => chipButton.click());
  if (disabled) {
    expect(chipButton.getAttribute("aria-pressed")).toBe("false");
    expect(container.textContent).toContain("クーポンは3,000円以上の申込みで使えます");
    expect(container.querySelector('[aria-label="クーポンの内訳"]')).toBeNull();
  } else {
    expect(chipButton.getAttribute("aria-pressed")).toBe("true");
    expect(container.textContent).not.toContain("クーポンは3,000円以上の申込みで使えます");
    expect(container.querySelector('[aria-label="クーポンの内訳"]')?.textContent).toContain(breakdown);
  }
});

it("PT2: 100MB超・60.5秒超の動画は署名取得もアップロードも始めない（60.5秒までは通る）", async () => {
  await render();
  await addGroup("レース");
  const group = groups()[0];
  const input = group.querySelector('input[type="file"]') as HTMLInputElement;
  const tooBig = new File(["x"], "too-big.mp4", { type: "video/mp4" });
  Object.defineProperty(tooBig, "size", { value: 100 * 1024 * 1024 + 1 });
  Object.defineProperty(input, "files", { configurable: true, value: [tooBig] });
  await act(async () => { input.dispatchEvent(new Event("change", { bubbles: true })); });
  await flush();
  expect(container.textContent).toContain("100MB以内の動画にしてください");
  duration.mockResolvedValueOnce(60.5);
  await addVideo(group, "just-in-time.mp4");
  expect(group.querySelectorAll('[data-testid="premium-video"]')).toHaveLength(1);
  duration.mockResolvedValueOnce(60.6);
  await addVideo(group, "too-long.mp4");
  expect(container.textContent).toContain("動画は60秒以内にしてください");
  expect(group.querySelectorAll('[data-testid="premium-video"]')).toHaveLength(1);
  // 署名取得・アップロードは60.5秒の1本分だけ。60.6秒の動画では始まらない。
  expect(signCalls()).toBe(1);
  expect(upload).toHaveBeenCalledTimes(1);
});

it("PT11: 複数の動画があっても確認へ進める（本体 #2285）", async () => {
  await render();
  await addGroup("レース");
  await addGroup("レース");
  await addVideo(groups()[0], "race1.mp4");
  await addVideo(groups()[1], "race2.mp4");
  await type(groups()[0].querySelector('textarea[name="note"]') as HTMLTextAreaElement, "全体");
  await type(groups()[1].querySelector('textarea[name="note"]') as HTMLTextAreaElement, "全体2");
  await act(async () => button("申込み内容を確認する").click());
  expect(container.textContent).not.toContain("同じテーマ名のグループがあります");
});

it("PT4: アップロード・変換待ちの途中で確定すると完了を待ち、二重にアップロードしない", async () => {
  const pending = deferred<{ public_id: string }>();
  let progress!: (value: { loaded: number; total: number; percent: number }) => void;
  upload.mockImplementationOnce((_file: File, _signed: unknown, _token: unknown, onProgress: typeof progress) => {
    progress = onProgress;
    return pending.promise;
  });
  await render();
  await addGroup("トレーニング");
  await addVideo(groups()[0], "run.mp4");
  expect(signCalls()).toBe(1);
  expect(upload).toHaveBeenCalledTimes(1);
  await act(async () => progress({ loaded: 5, total: 10, percent: 50 }));
  expect(groups()[0].querySelector('[role="progressbar"]')?.getAttribute("aria-valuenow")).toBe("50");
  expect(groups()[0].textContent).toContain("動画を読み込んでいます");
  expect(groups()[0].textContent).not.toContain("動画を送っています");
  await act(async () => progress({ loaded: 10, total: 10, percent: 100 }));
  expect(groups()[0].textContent).toContain("取り込み中");
  await act(async () => button("申込み内容を確認する").click());
  await act(async () => button("確定してお支払いへ").click());
  await flush();
  expect(requestCalls()).toBe(0);
  expect(container.querySelector('[role="status"]')?.textContent).toBe("動画を読み込んでいます（0/1本完了）");
  expect(container.textContent).not.toContain("動画を送っています");
  await act(async () => pending.resolve({ public_id: "coaching/v1" }));
  await flush();
  expect(requestCalls()).toBe(1);
  expect(upload).toHaveBeenCalledTimes(1);
  expect(created[0].videos).toEqual([{ video_public_id: "coaching/v1", subject_description: "3レーン", note: defaultNote, race_time: null, wind_speed: null }]);
});

it("アップロード途中で確定すると、確定後の進捗カードも「動画を読み込んでいます」になる", async () => {
  const pending = deferred<{ public_id: string }>();
  let progress!: (value: { loaded: number; total: number; percent: number }) => void;
  upload.mockImplementationOnce((_file: File, _signed: unknown, _token: unknown, onProgress: typeof progress) => {
    progress = onProgress;
    return pending.promise;
  });
  await render();
  await addGroup("トレーニング");
  await addVideo(groups()[0], "run.mp4");
  await act(async () => progress({ loaded: 5, total: 10, percent: 50 }));
  await act(async () => button("申込み内容を確認する").click());
  await act(async () => button("確定してお支払いへ").click());
  await flush();
  expect(requestCalls()).toBe(0);
  expect(container.querySelector('[role="progressbar"]')?.getAttribute("aria-label")).toBe("動画を読み込んでいます");
  expect(container.textContent).toContain("動画を読み込んでいます");
  expect(container.textContent).not.toContain("動画を送っています");
  await act(async () => pending.resolve({ public_id: "coaching/v1" }));
  await flush();
  expect(requestCalls()).toBe(1);
});

it("PT5: 2本目だけ失敗した場合はその動画だけを再試行し、1本目は上げ直さない", async () => {
  upload
    .mockImplementationOnce(async (_file: File, signed: { public_id: string }) => ({ public_id: signed.public_id }))
    .mockImplementationOnce(async () => { throw new Error("failed"); })
    .mockImplementationOnce(async (_file: File, signed: { public_id: string }) => ({ public_id: signed.public_id }));
  await render();
  await addGroup("トレーニング");
  await addVideo(groups()[0], "first.mp4");
  await addVideo(groups()[0], "second.mp4");
  await flush();
  expect([...container.querySelectorAll('[data-testid="premium-video-upload-status"]')].map((el) => el.textContent)).toEqual([
    "アップロード完了",
    // 失敗理由もその場に出る（本体 #2280）。
    "アップロードに失敗しました再試行failed",
  ]);
  await act(async () => button("申込み内容を確認する").click());
  await act(async () => button("確定してお支払いへ").click());
  await flush();
  expect(uploadCallsFor("first.mp4")).toBe(1);
  expect(uploadCallsFor("second.mp4")).toBe(2);
  expect(created[0].videos).toEqual([
    { video_public_id: "coaching/v1", subject_description: "3レーン", note: defaultNote, race_time: null, wind_speed: null },
    { video_public_id: "coaching/v3", subject_description: "3レーン", note: defaultNote, race_time: null, wind_speed: null },
  ]);
});

it("PT6: POST が失敗した後の再送信では完了済み動画をアップロードし直さない", async () => {
  await render();
  await addGroup("トレーニング");
  await addVideo(groups()[0], "run.mp4");
  expect(upload).toHaveBeenCalledTimes(1);
  const baseApi = apiFetch.getMockImplementation()!;
  let failPost = true;
  apiFetch.mockImplementation(async (path: string, options?: { method?: string; body?: string }) => {
    if (path === "/v1/coaching/requests" && options?.method === "POST" && failPost) {
      failPost = false;
      throw new Error("post failed");
    }
    return baseApi(path, options);
  });
  await act(async () => button("申込み内容を確認する").click());
  await act(async () => button("確定してお支払いへ").click());
  await flush();
  expect(container.textContent).toContain("post failed");
  expect(requestCalls()).toBe(1);
  await act(async () => button("申込み内容を確認する").click());
  await act(async () => button("確定してお支払いへ").click());
  await flush();
  expect(requestCalls()).toBe(2);
  expect(signCalls()).toBe(1);
  expect(upload).toHaveBeenCalledTimes(1);
  expect(created).toHaveLength(1);
});

it.each([
  ["invalid", "この紹介コードは使えません。コードを外して定価で購入する場合は、もう一度確定してください。"],
  ["counted", "この紹介コードの紹介者には、あなたの購入がすでに数えられているため、割引は使えません。コードを外して定価で購入する場合は、もう一度確定してください。"],
] as const)("紹介コードチェックが %s のときはロックを解放し、空欄で再確定できる（本体 #1120 T3・T4）", async (result, warning) => {
  const baseApi = apiFetch.getMockImplementation()!;
  apiFetch.mockImplementation(async (path: string, options?: { method?: string; body?: string }) => {
    if (path === "/v1/coaching/referrals/check") return { valid: false, already_counted: result === "counted" };
    return baseApi(path, options);
  });
  await render();
  await addGroup("トレーニング");
  await addVideo(groups()[0], "run.mp4");
  await type(container.querySelector<HTMLInputElement>('[name="referral_code"]')!, "BAD-ID");
  await act(async () => button("申込み内容を確認する").click());
  const confirm = container.querySelector('section[aria-labelledby="purchase-confirm-heading"]')!;
  expect(confirm.querySelector('[name="referral_code"]')).toBeNull();
  await act(async () => button("確定してお支払いへ").click());
  await flush();
  expect(requestCalls()).toBe(0);
  expect(confirm.textContent).not.toContain("紹介コード割引（20%OFF）");
  expect(confirm.textContent).toContain(warning);
  expect(confirm.querySelector('[role="status"][aria-busy="true"]')).toBeNull();

  expect([...confirm.querySelectorAll("button")].map((button) => button.disabled)).toEqual([false, false]);

  await act(async () => button("確定してお支払いへ").click());
  await flush();
  expect(requestCalls()).toBe(1);
  expect(created).toHaveLength(1);
  expect(router.push).toHaveBeenCalledWith("/coaching/requests/r1");
});

it("有効な紹介コードで checkout_url があればロックを保持して決済へ遷移する（本体 #1120 T5）", async () => {
  const assign = vi.fn();
  const baseApi = apiFetch.getMockImplementation()!;
  apiFetch.mockImplementation(async (path: string, options?: { method?: string; body?: string }) => {
    if (path === "/v1/coaching/referrals/check") return { valid: true };
    if (path === "/v1/coaching/requests" && options?.method === "POST") return { id: "r1", checkout_url: "https://checkout.stripe.com/test" };
    return baseApi(path, options);
  });
  try {
    await render();
    await addGroup("トレーニング");
    await addVideo(groups()[0], "run.mp4");
    await type(container.querySelector<HTMLInputElement>('[name="referral_code"]')!, "GOOD-ID");
  await act(async () => button("申込み内容を確認する").click());
    const confirm = container.querySelector('section[aria-labelledby="purchase-confirm-heading"]')!;
  expect(confirm.querySelector('[name="referral_code"]')).toBeNull();
    vi.stubGlobal("location", { ...window.location, assign });
    rememberPurchaseSource(new URLSearchParams("tt_src=dm"));
    await act(async () => button("確定してお支払いへ").click());
    await flush();
    const post = apiFetch.mock.calls.find(([path, options]) => path === "/v1/coaching/requests" && options?.method === "POST")!;
    expect(JSON.parse(post[1].body).referral_code).toBe("GOOD-ID");
    expect(post[1].headers).toEqual({ "X-TrackTalk-Source": "dm" });
    sessionStorage.removeItem("tracktalk.purchase-source");
    expect(assign).toHaveBeenCalledWith("https://checkout.stripe.com/test");
    expect(confirm.querySelector('[role="status"][aria-busy="true"]')).not.toBeNull();
    expect(button("確定してお支払いへ").disabled).toBe(true);
    expect(router.push).not.toHaveBeenCalled();
  } finally {
    vi.unstubAllGlobals();
  }
});

it("紹介コードチェックの通信失敗は catch でロックを解放し、フォームに戻す（本体 #1120 T5）", async () => {
  const baseApi = apiFetch.getMockImplementation()!;
  apiFetch.mockImplementation(async (path: string, options?: { method?: string; body?: string }) => {
    if (path === "/v1/coaching/referrals/check") throw new Error("紹介コードの確認に失敗しました");
    return baseApi(path, options);
  });
  await render();
  await addGroup("トレーニング");
  await addVideo(groups()[0], "run.mp4");
  await type(container.querySelector<HTMLInputElement>('[name="referral_code"]')!, "GOOD-ID");
  await act(async () => button("申込み内容を確認する").click());
  const confirm = container.querySelector('section[aria-labelledby="purchase-confirm-heading"]')!;
  expect(confirm.querySelector('[name="referral_code"]')).toBeNull();
  await act(async () => button("確定してお支払いへ").click());
  await flush();
  expect(requestCalls()).toBe(0);
  expect(container.querySelector('section[aria-labelledby="purchase-confirm-heading"]')).toBeNull();
  expect(container.textContent).toContain("紹介コードの確認に失敗しました");
  expect(button("申込み内容を確認する").disabled).toBe(false);
});

it.each(["動画", "組"])("PT7: 実行中の%sを外すと abort し、残りの動画だけで送る", async (target) => {
  const pending = deferred<{ public_id: string }>();
  upload.mockImplementationOnce(() => pending.promise);
  await render();
  await addGroup("トレーニング");
  await addVideo(groups()[0], "removed.mp4");
  const signal = upload.mock.calls[0][4] as AbortSignal;
  expect(signal.aborted).toBe(false);
  const remove = target === "動画"
    ? groups()[0].querySelector('[data-testid="premium-video"] button') as HTMLButtonElement
    : button("この動画を外す");
  await act(async () => remove.click());
  expect(signal.aborted).toBe(true);
  await act(async () => pending.reject(new DOMException("Aborted", "AbortError")));
  await flush();
  if (target === "組") await addGroup("トレーニング");
  await addVideo(groups()[0], "kept.mp4");
  await act(async () => button("申込み内容を確認する").click());
  await act(async () => button("確定してお支払いへ").click());
  await flush();
  expect(created[0].videos).toEqual([{ video_public_id: "coaching/v2", subject_description: "3レーン", note: defaultNote, race_time: null, wind_speed: null }]);
  expect(uploadCallsFor("removed.mp4")).toBe(1);
});

it("PT8: 完了済みの動画を外すと POST に含めず、残りの順序で組み立てる", async () => {
  await render();
  await addGroup("トレーニング");
  await addVideo(groups()[0], "removed.mp4");
  await addVideo(groups()[0], "kept.mp4");
  const remove = [...groups()[0].querySelectorAll("button")].find((b) => b.textContent === "この動画を外す") as HTMLButtonElement;
  await act(async () => remove.click());
  await act(async () => button("申込み内容を確認する").click());
  await act(async () => button("確定してお支払いへ").click());
  await flush();
  expect(signCalls()).toBe(2);
  expect(upload).toHaveBeenCalledTimes(2);
  expect(created[0].videos).toEqual([{ video_public_id: "coaching/v2", subject_description: "3レーン", note: defaultNote, race_time: null, wind_speed: null }]);
});

// 本体 #2030：送信と変換待ちを分ける。同時送信は最大2本、変換待ちは送信枠を使わない。
// PT9（前の動画の処理が終わるまで次を始めない）は旧仕様だったので、T1・T2 に書き換えた。
const statuses = () => [...container.querySelectorAll('[data-testid="premium-video-upload-status"]')].map((el) => el.textContent);
const signalFor = (name: string) => upload.mock.calls.find(([file]) => (file as File).name === name)![4] as AbortSignal;

// 名前ごとに送信（upload）を手で終わらせられるようにする。
function manualSends() {
  const sends = new Map<string, ReturnType<typeof deferred<{ public_id: string }>> & { publicId: string }>();
  upload.mockImplementation((file: File, signed: { public_id: string }) => {
    const d = deferred<{ public_id: string }>();
    sends.set(file.name, { ...d, publicId: signed.public_id });
    return d.promise;
  });
  const finish = async (name: string) => {
    const send = sends.get(name)!;
    await act(async () => send.resolve({ public_id: send.publicId }));
    await flush();
  };
  return { sends, finish };
}

// public_id ごとに変換待ち（ready）を手で終わらせられるようにする。
function manualReadies() {
  const waits = new Map<string, ReturnType<typeof deferred<void>> & { signal: AbortSignal }>();
  ready.mockImplementation((publicId: string, _token: unknown, signal: AbortSignal) => {
    const d = deferred<void>();
    waits.set(publicId, { ...d, signal });
    return d.promise;
  });
  const finish = async (publicId: string) => {
    await act(async () => waits.get(publicId)!.resolve());
    await flush();
  };
  return { waits, finish };
}

it("T1: 同時送信は2本まで。3本目はアップロード待ちで、1本目の送信が終われば変換待ちを待たずに始まる（旧 PT9 の置き換え）", async () => {
  eagerSign = true;
  const sends = manualSends();
  manualReadies();
  await render();
  await addGroup("トレーニング");
  await addVideo(groups()[0], "a.mp4");
  await addVideo(groups()[0], "b.mp4");
  await addVideo(groups()[0], "c.mp4");
  expect(signCalls()).toBe(2);
  expect(upload).toHaveBeenCalledTimes(2);
  expect(uploadCallsFor("c.mp4")).toBe(0);
  expect(statuses()[2]).toContain("アップロード待ち");
  await sends.finish("a.mp4");
  expect(ready).toHaveBeenCalledWith("coaching/v1", "tok", expect.any(AbortSignal));
  expect(statuses()[0]).toContain("取り込み中");
  expect(signCalls()).toBe(3);
  expect(uploadCallsFor("c.mp4")).toBe(1);
});

it("T2: 変換待ちの間に次の送信が進み、変換待ちは並行。完了順が逆でも POST は画面の並び順", async () => {
  eagerSign = true;
  const sends = manualSends();
  const readies = manualReadies();
  await render();
  await addGroup("トレーニング");
  await addVideo(groups()[0], "a.mp4");
  await addVideo(groups()[0], "b.mp4");
  await addVideo(groups()[0], "c.mp4");
  await sends.finish("a.mp4");
  await sends.finish("b.mp4");
  await sends.finish("c.mp4");
  // 3本とも変換待ちが同時に進んでいる。
  expect(ready).toHaveBeenCalledTimes(3);
  expect(statuses().every((text) => text?.includes("取り込み中"))).toBe(true);
  await readies.finish("coaching/v3");
  await readies.finish("coaching/v2");
  expect(statuses()).toEqual([expect.stringContaining("取り込み中"), "アップロード完了", "アップロード完了"]);
  await act(async () => button("申込み内容を確認する").click());
  await act(async () => button("確定してお支払いへ").click());
  await flush();
  expect(requestCalls()).toBe(0);
  expect(container.querySelector('[role="status"]')?.textContent).toBe("動画を読み込んでいます（2/3本完了）");
  await readies.finish("coaching/v1");
  expect(requestCalls()).toBe(1);
  expect(upload).toHaveBeenCalledTimes(3);
  expect((created[0].videos as { video_public_id: string }[]).map((v) => v.video_public_id)).toEqual([
    "coaching/v1", "coaching/v2", "coaching/v3",
  ]);
});

it("T3: 送信中・アップロード待ち・変換待ちのどれを外しても他は止まらず、外した動画は POST に含めない", async () => {
  eagerSign = true;
  const sends = manualSends();
  const readies = manualReadies();
  await render();
  await addGroup("トレーニング");
  await addVideo(groups()[0], "a.mp4");
  await addVideo(groups()[0], "b.mp4");
  await addVideo(groups()[0], "c.mp4");
  await addVideo(groups()[0], "d.mp4");
  const removeByName = async (name: string) => {
    const rows = [...container.querySelectorAll('[data-testid="premium-video"]')] as HTMLElement[];
    const row = rows.find((el) => el.textContent?.includes(name))!;
    const unit = row.closest('[data-testid="premium-unit"]') as HTMLElement;
    const remove = [...unit.querySelectorAll("button")].find((b) => b.textContent === "この動画を外す") as HTMLButtonElement;
    await act(async () => remove.click());
    await flush();
  };
  // 送信中の a を外す → 枠が空いて c が始まる。b は止まらない。
  await removeByName("a.mp4");
  expect(signalFor("a.mp4").aborted).toBe(true);
  expect(signalFor("b.mp4").aborted).toBe(false);
  expect(uploadCallsFor("c.mp4")).toBe(1);
  expect(uploadCallsFor("d.mp4")).toBe(0);
  // アップロード待ちの d を外す → 後から送信は始まらない。
  await removeByName("d.mp4");
  await sends.finish("b.mp4");
  await flush();
  expect(uploadCallsFor("d.mp4")).toBe(0);
  // 変換待ちの b を外す → c は止まらない。
  expect(readies.waits.has("coaching/v2")).toBe(true);
  await removeByName("b.mp4");
  expect(readies.waits.get("coaching/v2")!.signal.aborted).toBe(true);
  expect(signalFor("c.mp4").aborted).toBe(false);
  await sends.finish("c.mp4");
  await readies.finish("coaching/v3");
  await act(async () => button("申込み内容を確認する").click());
  await act(async () => button("確定してお支払いへ").click());
  await flush();
  expect(created[0].videos).toEqual([{ video_public_id: "coaching/v3", subject_description: "3レーン", note: defaultNote, race_time: null, wind_speed: null }]);
  expect(signCalls()).toBe(3);
});

it("T4: 送信失敗・変換待ちの失敗（タイムアウト）があっても他は完了し、POST は送らない。失敗した分だけ再試行して送れる", async () => {
  eagerSign = true;
  upload
    .mockImplementationOnce(async () => { throw new Error("send failed"); })
    .mockImplementation(async (_file: File, signed: { public_id: string }) => ({ public_id: signed.public_id }));
  const readies = manualReadies();
  await render();
  await addGroup("トレーニング");
  await addVideo(groups()[0], "a.mp4");
  await addVideo(groups()[0], "b.mp4");
  await addVideo(groups()[0], "c.mp4");
  await flush();
  // a は送信失敗、b は変換待ちがタイムアウト、c は完了する。
  await act(async () => readies.waits.get("coaching/v2")!.reject(new Error("動画の準備に時間がかかっています。しばらくしてからもう一度試してください")));
  await readies.finish("coaching/v3");
  expect(statuses()).toEqual([
    // 失敗理由もその場に出る（本体 #2280）。
    "アップロードに失敗しました再試行send failed",
    "アップロードに失敗しました再試行動画の準備に時間がかかっています。しばらくしてからもう一度試してください",
    "アップロード完了",
  ]);
  // 失敗したまま確定 → 失敗分は再試行されるが、その再試行も失敗すれば POST は送らない。
  upload.mockImplementationOnce(async () => { throw new Error("send failed again"); });
  await act(async () => button("申込み内容を確認する").click());
  await act(async () => button("確定してお支払いへ").click());
  await flush();
  await readies.finish("coaching/v5");
  expect(requestCalls()).toBe(0);
  expect(container.textContent).toContain("send failed again");
  expect(uploadCallsFor("c.mp4")).toBe(1);
  // 失敗した a だけを再試行して成功 → 完了済みの b・c は上げ直さずに送れる。
  await act(async () => button("再試行").click());
  await flush();
  await readies.finish("coaching/v6");
  expect(statuses()).toEqual(["アップロード完了", "アップロード完了", "アップロード完了"]);
  await act(async () => button("申込み内容を確認する").click());
  await act(async () => button("確定してお支払いへ").click());
  await flush();
  expect(requestCalls()).toBe(1);
  expect(uploadCallsFor("a.mp4")).toBe(3);
  expect(uploadCallsFor("b.mp4")).toBe(2);
  expect(uploadCallsFor("c.mp4")).toBe(1);
  expect((created[0].videos as { video_public_id: string }[]).map((v) => v.video_public_id)).toEqual([
    "coaching/v6", "coaching/v5", "coaching/v3",
  ]);
});

it("T5: 確定画面の進捗カードは送信中のうち並びが先の1本を出し、その送信が終わっても消えずに次の1本へ切り替わる", async () => {
  eagerSign = true;
  const sends = manualSends();
  const readies = manualReadies();
  await render();
  await addGroup("トレーニング");
  await addVideo(groups()[0], "first.mp4");
  await addVideo(groups()[0], "second.mp4");
  await act(async () => button("申込み内容を確認する").click());
  await act(async () => button("確定してお支払いへ").click());
  await flush();
  // 確認画面には全動画のファイル名が出る（穴調査 13-9、本体 #2059）ので、進捗カードの中だけを見る。
  const card = () => container.querySelector('[role="progressbar"]')?.closest(".rounded-2xl")?.textContent ?? "";
  expect(card()).toContain("first.mp4");
  expect(card()).not.toContain("second.mp4");
  await sends.finish("first.mp4");
  expect(container.querySelector('[role="progressbar"]')?.getAttribute("aria-label")).toBe("動画を読み込んでいます");
  expect(card()).toContain("second.mp4");
  expect(card()).not.toContain("first.mp4");
  await sends.finish("second.mp4");
  // 送信中が無く変換待ちだけ → カードは出さず、完了数で待ちを示す。
  expect(card()).toBe("");
  expect(container.querySelector('[role="status"]')?.textContent).toBe("動画を読み込んでいます（0/2本完了）");
  await readies.finish("coaching/v1");
  expect(container.querySelector('[role="status"]')?.textContent).toBe("動画を読み込んでいます（1/2本完了）");
  await readies.finish("coaching/v2");
  expect(requestCalls()).toBe(1);
});

it("T6: コンポーネントの破棄で送信中・変換待ちのすべてを abort し、破棄後に POST しない（PT12 の拡張）", async () => {
  eagerSign = true;
  const sends = manualSends();
  const readies = manualReadies();
  await render();
  await addGroup("トレーニング");
  await addVideo(groups()[0], "a.mp4");
  await addVideo(groups()[0], "b.mp4");
  await addVideo(groups()[0], "c.mp4");
  await sends.finish("a.mp4");
  const waiting = readies.waits.get("coaching/v1")!.signal;
  expect(waiting.aborted).toBe(false);
  await act(async () => root.render(null));
  expect(waiting.aborted).toBe(true);
  expect(signalFor("b.mp4").aborted).toBe(true);
  expect(signalFor("c.mp4").aborted).toBe(true);
  await act(async () => readies.waits.get("coaching/v1")!.resolve());
  await flush();
  expect(requestCalls()).toBe(0);
  expect(signCalls()).toBe(3);
});

it("T7: 即 ready の1本は待ちなく確定でき、複数グループの5本でも同時送信は2本・POST は並び順", async () => {
  await render();
  await addGroup("トレーニング");
  await addVideo(groups()[0], "only.mp4");
  expect(statuses()).toEqual(["アップロード完了"]);
  await act(async () => button("申込み内容を確認する").click());
  await act(async () => button("確定してお支払いへ").click());
  await flush();
  expect(requestCalls()).toBe(1);
  expect(ready).not.toHaveBeenCalled();
});

it("T7: 5本の動画でも T1・T2 が成り立つ（本体 #2285）", async () => {
  eagerSign = true;
  const sends = manualSends();
  const readies = manualReadies();
  await render();
  await addGroup("レース");
  await addGroup("トレーニング");
  for (const name of ["r1.mp4", "r2.mp4"]) await addVideo(groups()[0], name);
  for (const name of ["p1.mp4", "p2.mp4", "p3.mp4"]) await addVideo(groups()[1], name);
  expect(upload).toHaveBeenCalledTimes(2);
  for (const name of ["r1.mp4", "r2.mp4", "p1.mp4", "p2.mp4", "p3.mp4"]) {
    expect(upload.mock.calls.length - ready.mock.calls.length).toBeLessThanOrEqual(2);
    await sends.finish(name);
  }
  expect(ready).toHaveBeenCalledTimes(5);
  for (const id of ["coaching/v5", "coaching/v4", "coaching/v3", "coaching/v2", "coaching/v1"]) await readies.finish(id);
  for (const input of container.querySelectorAll<HTMLInputElement>('input[name="race_time"]')) await type(input, "11.00");
  await act(async () => button("申込み内容を確認する").click());
  await act(async () => button("確定してお支払いへ").click());
  await flush();
  expect(requestCalls()).toBe(1);
  const sent = created[0].videos as { video_public_id: string }[];
  expect(sent.map((v) => v.video_public_id)).toEqual(["coaching/v1", "coaching/v3", "coaching/v2", "coaching/v4", "coaching/v5"]);
});

// 現行の額面（¥2,000）と下限（¥3,000）では支払い0円の申込みは起きないが、0円の経路は残している（#1453）。
// 額面が価格以上のクーポン（API の amount_yen）で、その経路を確かめる。
it("PT10: クーポン経由でも完了済み動画を再利用し、checkout_url なしで通常遷移する", async () => {
  apiFetch.mockImplementation(async (path: string, options?: { method?: string; body?: string }) => {
    if (path.startsWith("/v1/coaching/nominees")) {
      return { coaches: [{ id: "c1", name: "テストコーチ", photo_url: "", events: ["100m"], years: 1, best_record: "", achievements: "", locale: "ja", premium_price_yen: 3000 }] };
    }
    if (path.startsWith("/v1/coaching/estimate")) return { payments: true, due_at: "2026-11-29T12:00:00+09:00" };
    if (path === "/v1/me/coaching/coupons") return { coupons: { available: 1, amount_yen: 3000, next_expires_at: null } };
    if (path.startsWith("/v1/uploads/coaching-video")) return { public_id: `coaching/v${++uploads}` };
    if (path === "/v1/coaching/requests" && options?.method === "POST") {
      created.push(JSON.parse(options.body ?? "{}"));
      return { id: "r1" };
    }
    throw new Error(`unexpected ${path}`);
  });
  await render();
  await addGroup("トレーニング");
  await addVideo(groups()[0], "run.mp4");
  await act(async () => button("クーポンを使う（残り 1 枚）").click());
  await act(async () => button("申込み内容を確認する").click());
  await act(async () => button("確定してクーポンで送る").click());
  await flush();
  expect(signCalls()).toBe(1);
  expect(upload).toHaveBeenCalledTimes(1);
  expect(created[0].method).toBe("card");
  expect(created[0].use_coupon).toBe(true);
  expect(router.push).toHaveBeenCalledWith("/coaching/requests/r1");
});

it("PT12: コンポーネントの破棄で実行中のアップロードを abort する", async () => {
  const pending = deferred<{ public_id: string }>();
  upload.mockImplementationOnce(() => pending.promise);
  await render();
  await addGroup("トレーニング");
  await addVideo(groups()[0], "run.mp4");
  const signal = upload.mock.calls[0][4] as AbortSignal;
  expect(signal.aborted).toBe(false);
  await act(async () => root.render(null));
  expect(signal.aborted).toBe(true);
  await act(async () => pending.reject(new DOMException("Aborted", "AbortError")));
});

// 本体 #1175 T8・T11・T12：動画ごとの必須欄「動画の中でどの選手か」と、2本目以降の引き継ぎ。
const subjectInputs = () => [...container.querySelectorAll<HTMLInputElement>('input[name="subject_description"]')];
const submitForm = async () => {
  await act(async () => (container.querySelector('[data-testid="premium-form"]') as HTMLFormElement).requestSubmit());
  await flush();
};
const confirmShown = () => container.textContent?.includes("確定してお支払いへ") ?? false;

it("T8: 動画追加直後は未入力で確定に進めず、動画ごとに指摘が出る。全本入力すると確認画面に動画ごとの行が出て、送信の各動画に含まれる", async () => {
  await render();
  await addGroup("トレーニング");
  await addGroup("レース");
  await addVideo(groups()[0], "drill.mp4", null);
  // 練習グループ（レース情報なし）でも、動画の直下に必須欄が出る。
  const [first] = subjectInputs();
  expect(first.value).toBe("");
  expect(first.getAttribute("aria-required")).toBe("true");
  expect(first.dataset.charLimit).toBe("100");
  // 例文の説明は出さず、記入欄のプレースホルダーだけに例を残す。
  expect(container.textContent).not.toContain("例：レース「3レーン、青いユニフォーム」／練習「画面の手前、黒いスパイク」");
  expect(first.getAttribute("placeholder")).toBe("例：3レーン、青いユニフォーム");
  expect(first.hasAttribute("aria-describedby")).toBe(false);
  await addVideo(groups()[1], "race.mp4", null);
  // 動画の直下・レース情報より上。
  const raceSubject = groups()[1].querySelector('input[name="subject_description"]')!;
  expect(raceSubject.compareDocumentPosition(groups()[1].querySelector('input[name="race_time"]')!) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  await submitForm();
  expect(confirmShown()).toBe(false);
  expect(subjectInputs().map((i) => i.getAttribute("aria-invalid"))).toEqual(["true", "true"]);
  expect([...container.querySelectorAll('[role="alert"]')].filter((el) => el.textContent === "動画の中でどの選手かを記入してください")).toHaveLength(2);
  await type(subjectInputs()[0], "画面の手前、黒いスパイク");
  await submitForm();
  expect(confirmShown()).toBe(false);
  expect(subjectInputs().map((i) => i.getAttribute("aria-invalid"))).toEqual([null, "true"]);
  await type(subjectInputs()[1], "3レーン、青いユニフォーム");
  await submitForm();
  expect(confirmShown()).toBe(true);
  const dts = [...container.querySelectorAll("dt")];
  const row = (label: string) => dts.find((d) => d.textContent === label)?.nextElementSibling?.textContent;
  expect(row("動画1")).toMatch(/^画面の手前、黒いスパイク（ファイル：.+）$/);
  expect(row("動画2")).toMatch(/^3レーン、青いユニフォーム（ファイル：.+）$/);
  await act(async () => button("確定してお支払いへ").click());
  await flush();
  const sent = created[0].videos as { subject_description: string }[];
  expect(sent.map((v) => v.subject_description)).toEqual(["画面の手前、黒いスパイク", "3レーン、青いユニフォーム"]);
});

it("T11: 2本目以降は直前の入力済みの値が初期値になり（組を跨ぐ）、書き換えた値が送られ、前の動画を直しても連動しない", async () => {
  await render();
  await addGroup("レース");
  await addGroup("トレーニング");
  await addVideo(groups()[0], "a.mp4", null);
  await type(subjectInputs()[0], "3レーン、青いユニフォーム");
  await addVideo(groups()[0], "b.mp4", null);
  expect(subjectInputs()[1].value).toBe("3レーン、青いユニフォーム");
  // 組を跨いでも引き継ぐ。
  await addVideo(groups()[1], "c.mp4", null);
  expect(subjectInputs()[2].value).toBe("3レーン、青いユニフォーム");
  await type(subjectInputs()[2], "画面の手前");
  // 1本目を後から直しても、追加済みの動画の値は変わらない。
  await type(subjectInputs()[0], "4レーン");
  expect(subjectInputs().map((i) => i.value)).toEqual(["4レーン", "3レーン、青いユニフォーム", "画面の手前"]);
  await submitForm();
  await act(async () => button("確定してお支払いへ").click());
  await flush();
  const sent = created[0].videos as { subject_description: string }[];
  expect(sent.map((v) => v.subject_description)).toEqual(["4レーン", "3レーン、青いユニフォーム", "画面の手前"]);
});

it("T11: 入力済みの動画が無ければ、追加した動画の欄は空のまま", async () => {
  await render();
  await addGroup("トレーニング");
  await addVideo(groups()[0], "a.mp4", null);
  await addVideo(groups()[0], "b.mp4", null);
  expect(subjectInputs().map((i) => i.value)).toEqual(["", ""]);
});

it.each(["！！！", " 、。・ "])("T12: 記号だけ（%j）では確定に進めない。チップ「私だけが映っています」で文が入れば進める", async (value) => {
  await render();
  await addGroup("後半");
  await addVideo(groups()[0], "a.mp4", null);
  await type(subjectInputs()[0], value);
  await submitForm();
  expect(confirmShown()).toBe(false);
  expect(subjectInputs()[0].getAttribute("aria-invalid")).toBe("true");
  await act(async () => button("私だけが映っています").click());
  expect(subjectInputs()[0].value).toBe("私だけが映っています");
  await submitForm();
  expect(confirmShown()).toBe(true);
});

it("T7: 連絡先らしき文字列では確定に進めず、その動画の欄に連絡先の指摘が出る", async () => {
  await render();
  await addGroup("トレーニング");
  await addVideo(groups()[0], "a.mp4", null);
  await type(subjectInputs()[0], "instagram.com/abc で連絡ください");
  await submitForm();
  expect(confirmShown()).toBe(false);
  expect(subjectInputs()[0].getAttribute("aria-invalid")).toBe("true");
  expect(groups()[0].textContent).toContain("外部の連絡先（URL・メール・SNS IDなど）は送れません。");
});

// 本体 #1574 T4：最終確認に対象条件を常時出し、カードの文は現金払いのときだけ出す。
it("日本語表示の最終確認では対象・カード文言が出ない（プレミアム、クーポン一部利用＋現金払い）", async () => {
  apiFetch.mockImplementation(async (path: string, options?: { method?: string; body?: string }) => {
    if (path.startsWith("/v1/coaching/nominees")) {
      return { coaches: [{ id: "c1", name: "テストコーチ", photo_url: "", events: ["100m"], years: 1, best_record: "", achievements: "", locale: "ja", premium_price_yen: 8000 }] };
    }
    if (path.startsWith("/v1/coaching/estimate")) return { payments: true, due_at: "2026-11-29T12:00:00+09:00" };
    if (path === "/v1/me/coaching/coupons") return { coupons: { available: 1, amount_yen: 1000, next_expires_at: null } };
    if (path.startsWith("/v1/uploads/coaching-video")) return { public_id: `coaching/v${++uploads}` };
    if (path === "/v1/coaching/requests" && options?.method === "POST") return { id: "r1" };
    throw new Error(`unexpected ${path}`);
  });
  await render();
  await addGroup("トレーニング");
  await addVideo(groups()[0], "run.mp4");
  await act(async () => button("クーポンを使う（残り 1 枚）").click());
  await act(async () => button("申込み内容を確認する").click());
  expect(container.querySelector('[data-testid="eligibility-card-notice"]')).toBeNull();
});

it("日本語表示の最終確認では対象・カード文言が出ない（プレミアム、クーポン全額）", async () => {
  apiFetch.mockImplementation(async (path: string, options?: { method?: string; body?: string }) => {
    if (path.startsWith("/v1/coaching/nominees")) {
      return { coaches: [{ id: "c1", name: "テストコーチ", photo_url: "", events: ["100m"], years: 1, best_record: "", achievements: "", locale: "ja", premium_price_yen: 3000 }] };
    }
    if (path.startsWith("/v1/coaching/estimate")) return { payments: true, due_at: "2026-11-29T12:00:00+09:00" };
    if (path === "/v1/me/coaching/coupons") return { coupons: { available: 1, amount_yen: 3000, next_expires_at: null } };
    if (path.startsWith("/v1/uploads/coaching-video")) return { public_id: `coaching/v${++uploads}` };
    if (path === "/v1/coaching/requests" && options?.method === "POST") return { id: "r1" };
    throw new Error(`unexpected ${path}`);
  });
  await render();
  await addGroup("トレーニング");
  await addVideo(groups()[0], "run.mp4");
  await act(async () => button("クーポンを使う（残り 1 枚）").click());
  await act(async () => button("申込み内容を確認する").click());
  expect(container.querySelector('[data-testid="eligibility-card-notice"]')).toBeNull();
});


it.each([true, false])("米国プレミアムで紹介コードとクーポンを併用しない (coupon=%s)", async (coupon) => {
  window.history.replaceState(null, "", "/coaching/new?plan=premium&coach=c1&pay=coupon");
  const baseApi = apiFetch.getMockImplementation()!;
  const assign = vi.fn();
  apiFetch.mockImplementation(async (path: string, options?: { method?: string; body?: string }) => {
    if (path === "/v1/me/residence") return { country: "US", state: "WV" };
    if (path.startsWith("/v1/coaching/nominees")) {
      const { coaches } = await baseApi(path, options);
      return { coaches: coaches.map((coach: object) => ({
        ...coach, prices: { premium: { US: { available: true, currency: "USD", amount_minor: 20000 } } },
      })) };
    }
    if (path === "/v1/coaching/us-tax-quote") {
      expect(JSON.parse(options!.body!).use_coupon).toBe(true);
      return { currency: "USD", state: "WV", purchasable: true, price_cents: 20000, coupon_cents: 650,
        tax_cents: 0, total_cents: 19350, rate_bps: 0, coupon_id: "usd-coupon" };
    }
    if (path === "/v1/coaching/requests" && options?.method === "POST") {
      created.push(JSON.parse(options.body!));
      return { id: "order", checkout_url: "https://checkout.stripe.com/test" };
    }
    return baseApi(path, options);
  });
  try {
    await render();
    await addGroup("トレーニング");
    await addVideo(groups()[0], "run.mp4");
    if (coupon) await act(async () => button("米ドルクーポンを使う").click());
    expect(!!container.querySelector('[name="referral_code"]')).toBe(!coupon);
    await act(async () => button("申込み内容を確認する").click());
    const confirm = container.querySelector('section[aria-labelledby="purchase-confirm-heading"]')!;
    expect(confirm.querySelector('[name="referral_code"]')).toBeNull();
    if (!coupon) return;
    expect(button("確定してお支払いへ").disabled).toBe(true);
    for (const [name, value] of Object.entries({ name: "Test User", line1: "100 Main St", city: "Charleston", zip: "25301" })) {
      await type(confirm.querySelector<HTMLInputElement>('input[name="billing_' + name + '"]')!, value);
    }
    await act(async () => {
      for (const box of confirm.querySelectorAll<HTMLInputElement>('input[type="checkbox"]')) box.click();
      await new Promise((resolve) => setTimeout(resolve, 320));
    });
    expect(confirm.textContent).toContain("$193.50");
    vi.stubGlobal("location", { ...window.location, assign });
    await act(async () => button("確定してお支払いへ").click());
    await flush();
    expect(created).toHaveLength(1);
    expect(created[0]).toMatchObject({
      plan: "premium", use_coupon: true,
      usd_checkout: {
        attempt_id: expect.any(String), billing_address: { state: "WV", zip: "25301" },
        price_cents: 20000, coupon_cents: 650, tax_cents: 0, total_cents: 19350, coupon_id: "usd-coupon",
      },
    });
    expect(assign).toHaveBeenCalledWith("https://checkout.stripe.com/test");
  } finally {
    vi.unstubAllGlobals();
  }
});

it("本体 #1882: 上限文の後に医療情報注意を出し、選手情報は動画の次・お支払いの前に置く", async () => {
  await render();
  const text = container.textContent ?? "";
  const cap = "動画ごとに、見てほしいことを書いてください。コーチは動画ごとに回答します。";
  const medical = "怪我や病歴など医療情報は書かないでください。フォームの相談に絞ってください。";
  expect(text).toContain(cap);
  expect(text.indexOf(medical)).toBeGreaterThan(text.indexOf(cap));
  expect(text).not.toContain("動画をテーマごとのグループに分けて送ります。");
  expect(text).not.toContain("（トレーニングの動画だけでも大丈夫です）");
  expect(text).not.toContain("1回分の申込みです。自動更新はありません。");
  expect(text).not.toContain("プレミアムはチケットでは申し込めません。");
  const video = container.querySelector('section[aria-label="動画"]')!;
  const athlete = [...container.querySelectorAll("fieldset")].find((f) => f.querySelector("legend")?.textContent === "選手情報")!;
  const payment = [...container.querySelectorAll("fieldset")].find((f) => f.querySelector("legend")?.textContent === "お支払い方法")!;
  expect(video.compareDocumentPosition(athlete) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  expect(athlete.compareDocumentPosition(payment) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
});

it("本体 #2285: 動画の組は5つまでで、5つ目を作ると追加の入口が消える", async () => {
  await render();
  for (const label of ["レース", "スタート", "後半", "トレーニング", "レース"]) await addGroup(label);
  expect(groups()).toHaveLength(5);
  expect(container.querySelector('[data-testid="premium-add-unit"]')).toBeNull();
});

it("本体 #2274: 種目は1つだけ選べ、選び直すと置き換わる（チケットの選択肢はない）", async () => {
  apiFetch.mockImplementation(async (path: string, options?: { method?: string; body?: string }) => {
    if (path.startsWith("/v1/coaching/nominees")) {
      return { coaches: [{ id: "c1", name: "テストコーチ", photo_url: "", events: ["100m", "200m", "400m"], years: 1, best_record: "", achievements: "", locale: "ja", premium_price_yen: 8000 }] };
    }
    if (path.startsWith("/v1/coaching/estimate")) return { payments: true, due_at: "2026-11-29T12:00:00+09:00" };
    if (path === "/v1/me/coaching/coupons") {
      return { coupons: { available: 0, amount_yen: 1000, next_expires_at: null } };
    }
    if (path.startsWith("/v1/uploads/coaching-video")) return { public_id: `coaching/v${++uploads}` };
    if (path === "/v1/coaching/requests" && options?.method === "POST") {
      created.push(JSON.parse(options.body ?? "{}"));
      return { id: "r1" };
    }
    throw new Error(`unexpected ${path}`);
  });
  await render();
  const eventButton = (label: string) => [...container.querySelectorAll("fieldset")][0].querySelectorAll("button")[
    ["100m", "200m", "400m"].indexOf(label)
  ] as HTMLButtonElement;
  expect(eventButton("100m").getAttribute("aria-pressed")).toBe("true");
  await act(async () => eventButton("200m").click());
  await flush();
  expect(eventButton("100m").getAttribute("aria-pressed")).toBe("false");
  expect(eventButton("200m").getAttribute("aria-pressed")).toBe("true");
  await act(async () => eventButton("100m").click());
  await flush();
  expect(eventButton("100m").getAttribute("aria-pressed")).toBe("true");
  expect(eventButton("200m").getAttribute("aria-pressed")).toBe("false");

  await addGroup("トレーニング");
  await addVideo(groups()[0], "run.mp4");
  expect(container.textContent).not.toContain("チケット");
  expect(container.querySelector('[aria-label="クーポンの内訳"]')).toBeNull();
  await act(async () => button("申込み内容を確認する").click());
  expect(container.textContent).not.toContain("100m、200m");
  expect(container.textContent).not.toContain("チケット");
  await act(async () => button("確定してお支払いへ").click());
  await flush();
  expect(created).toHaveLength(1);
  expect(created[0]).toMatchObject({
    plan: "premium", event: "100m", events: ["100m"],
    method: "card", use_coupon: false,
  });
  expect(created[0].use_tickets).toBeUndefined();
  expect(created[0].ticket_kind).toBeUndefined();
});

it.each([
  ["us_purchase_disabled", true],
  ["age_assessment_required", false],
])("#1991: プレミアムの申込みも、米国でスイッチが閉じている間だけ告知に差し替える (%s)", async (reason, closed) => {
  window.history.replaceState(null, "", "/coaching/new?plan=premium&coach=c1");
  const baseApi = apiFetch.getMockImplementation()!;
  apiFetch.mockImplementation(async (path: string, options?: { method?: string; body?: string }) => {
    if (path === "/v1/me/residence") return { country: "US", state: "KY", purchase_reason: reason };
    return baseApi(path, options);
  });
  await render();
  const notice = container.querySelector('[data-testid="us-ordering-not-open"]');
  const submit = container.querySelector('form button[type="submit"]');
  if (closed) {
    expect(notice).not.toBeNull();
    expect(submit).toBeNull();
  } else {
    expect(notice).toBeNull();
    expect(submit).not.toBeNull();
  }
});

it.each([
  ["us_exposure_window", undefined, "米国居住の方のお申し込みは、まだ受付を開始していません。"],
  ["us_exposure_limit", undefined, "米国居住の方のお申し込みは、受付件数の上限に達したため一時停止しています。"],
  ["us_sale_gate", undefined, "米国居住の方のお申し込みは、現在受け付けていません。"],
  ["residence_recently_changed", "2026-12-22T03:00:00Z", "お住まいの地域を変更した直後のため、2026/12/22 12:00以降にお申し込みいただけます。"],
])("#2155: プレミアムの申込みも、最終段で止まる理由 %s は入力前から閉じた表示にする", async (reason, at, text) => {
  window.history.replaceState(null, "", "/coaching/new?plan=premium&coach=c1");
  const baseApi = apiFetch.getMockImplementation()!;
  apiFetch.mockImplementation(async (path: string, options?: { method?: string; body?: string }) => {
    if (path === "/v1/me/residence") return { country: "US", state: "KY", purchase_reason: reason, purchase_available_at: at };
    return baseApi(path, options);
  });
  await render();
  const notices = [...container.querySelectorAll('[data-testid="us-ordering-closed"]')];
  expect(notices.map((n) => n.textContent)).toEqual([text, text]);
  expect(container.querySelector('[data-testid="premium-form"]')?.firstElementChild?.getAttribute("data-testid")).toBe("us-ordering-closed");
  expect(container.querySelector('form button[type="submit"]')).toBeNull();
});

it("#2155: プレミアムの英語表示でも理由ごとの案内を出す", async () => {
  const { en } = await import("@/lib/i18n-en");
  const { installEnglish, setActiveLocale } = await import("@/lib/i18n");
  installEnglish(en);
  setActiveLocale("en");
  try {
    window.history.replaceState(null, "", "/coaching/new?plan=premium&coach=c1");
    const baseApi = apiFetch.getMockImplementation()!;
    apiFetch.mockImplementation(async (path: string, options?: { method?: string; body?: string }) => {
      if (path === "/v1/me/residence") return { country: "US", state: "KY", purchase_reason: "us_exposure_limit" };
      return baseApi(path, options);
    });
    await render();
    const notices = [...container.querySelectorAll('[data-testid="us-ordering-closed"]')];
    expect(notices.map((n) => n.textContent)).toEqual([
      "Ordering for US residents is temporarily paused because the order limit has been reached.",
      "Ordering for US residents is temporarily paused because the order limit has been reached.",
    ]);
  } finally {
    setActiveLocale("ja");
  }
});

it("#2285: テーマの枠は無く、動画の組を増やして1組に1本ずつ入れられる", async () => {
  await render();
  for (const label of ["＋レース", "＋スタート", "＋後半", "＋トレーニング", "＋その他", "＋練習", "＋レース全体"]) {
    expect([...container.querySelectorAll("button")].map((b) => b.textContent)).not.toContain(label);
  }
  await addGroup("トレーニング");
  await addGroup("トレーニング");
  expect(groups()).toHaveLength(2);
  await addVideo(groups()[0], "a.mp4");
  await addVideo(groups()[0], "b.mp4");
  expect(groups()).toHaveLength(3);
  expect(container.querySelectorAll('[data-testid="premium-video-upload-status"]')).toHaveLength(2);
});

// ---- 本体 #2089: 動画表示・制限エラー・確認画面 ----
function stubObjectUrls2089() {
  Object.defineProperty(URL, "createObjectURL", { configurable: true, value: vi.fn(() => "blob:preview") });
  Object.defineProperty(URL, "revokeObjectURL", { configurable: true, value: vi.fn() });
}

it("#2089: 選んだ動画を小さく再生できる表示にし、確認画面でも同じで、戻っても入力が保持される", async () => {
  stubObjectUrls2089();
  await render();
  await addGroup("レース", "前半の加速を見てほしい");
  await addVideo(groups()[0], "race.mp4");
  const formVideo = groups()[0].querySelector("video")!;
  expect(formVideo).not.toBeNull();
  expect(formVideo.controls).toBe(true);
  expect(formVideo.getAttribute("src")).toBe("blob:preview#t=0.1");
  await act(async () => button("申込み内容を確認する").click());
  await flush();
  const confirm = container.querySelector('section[aria-labelledby="purchase-confirm-heading"]')!;
  expect(confirm).not.toBeNull();
  expect(confirm.querySelector("video")!.controls).toBe(true);
  // 動画ごとの説明文が確認画面に出る。
  expect(confirm.textContent).toContain("動画1の説明");
  expect(confirm.textContent).toContain("前半の加速を見てほしい");
  await act(async () => button("戻って直す").click());
  expect(groups()[0].querySelector("video")).not.toBeNull();
  expect(groups()[0].querySelector<HTMLTextAreaElement>('textarea[name="note"]')!.value).toBe("前半の加速を見てほしい");
  expect(groups()[0].querySelector<HTMLInputElement>('input[name="subject_description"]')!.value).toBe("3レーン");
});

it("#2089: 同じ動画を複数の組に入れると警告が出る（止めはしない）", async () => {
  stubObjectUrls2089();
  await render();
  await addGroup("レース");
  await addGroup("スタート");
  const file = new File(["x"], "same.mp4", { type: "video/mp4", lastModified: 100 });
  for (const group of groups()) {
    const input = group.querySelector('input[type="file"]') as HTMLInputElement;
    Object.defineProperty(input, "files", { configurable: true, value: [file] });
    await act(async () => { input.dispatchEvent(new Event("change", { bubbles: true })); });
    await flush();
    const subject = group.querySelector<HTMLInputElement>('input[name="subject_description"]')!;
    if (!subject.value) await type(subject, "3レーン");
  }
  expect(container.textContent).toContain("同じ動画が複数入っています");
  // 警告のみで、確認へは進める。確認画面でも警告が出る。
  await act(async () => button("申込み内容を確認する").click());
  await flush();
  const confirm = container.querySelector('section[aria-labelledby="purchase-confirm-heading"]');
  expect(confirm).not.toBeNull();
  expect(confirm!.textContent).toContain("同じ動画が複数入っています");
});

it("#2285: 空の組が複数あるとき最初の空の組が特定されスクロールする", async () => {
  await render();
  await addGroup("レース");
  await addGroup("スタート");
  await addGroup("後半");
  await addVideo(groups()[0], "race.mp4");
  const scrolled: (string | null)[] = [];
  for (const group of groups()) {
    const key = group.getAttribute("data-unit-key");
    group.scrollIntoView = vi.fn(() => { scrolled.push(key); });
    const input = group.querySelector('input[type="file"]') as HTMLInputElement | null;
    if (input) input.scrollIntoView = vi.fn(() => { scrolled.push(key); });
  }
  await act(async () => button("申込み内容を確認する").click());
  await flush();
  // 動画2と3が空。特定できる文言がそれぞれの組に出て、最初（動画2）へ移動する。
  expect(groups()[1].textContent).toContain("動画2：動画を追加してください");
  expect(groups()[2].textContent).toContain("動画3：動画を追加してください");
  expect(scrolled).toEqual([groups()[1].getAttribute("data-unit-key")]);
  expect(container.querySelector('section[aria-labelledby="purchase-confirm-heading"]')).toBeNull();
});

it("#2089: 61秒はその組に長さ制限、60秒以内・100MB超は容量制限を出す", async () => {
  await render();
  await addGroup("レース");
  const group = groups()[0];
  duration.mockResolvedValueOnce(61);
  await addVideo(group, "long.mp4", null);
  // 理由は入力欄直下の alert に出る（案内文の100MBと区別する。本体 #2280）。
  const longAlert = group.querySelector('[role="alert"]')?.textContent ?? "";
  expect(longAlert).toContain("long.mp4");
  expect(longAlert).toContain("60秒以内にしてください");
  expect(longAlert).not.toContain("100MB");
  expect(group.querySelectorAll('[data-testid="premium-video"]')).toHaveLength(0);
  const input = group.querySelector('input[type="file"]') as HTMLInputElement;
  const big = new File(["x"], "big.mp4", { type: "video/mp4" });
  Object.defineProperty(big, "size", { value: 100 * 1024 * 1024 + 1 });
  duration.mockResolvedValueOnce(30);
  Object.defineProperty(input, "files", { configurable: true, value: [big] });
  await act(async () => { input.dispatchEvent(new Event("change", { bubbles: true })); });
  await flush();
  const bigAlert = group.querySelector('[role="alert"]')?.textContent ?? "";
  expect(bigAlert).toContain("big.mp4");
  expect(bigAlert).toContain("100MB以内の動画にしてください");
  expect(bigAlert).not.toContain("60秒以内にしてください");
  expect(signCalls()).toBe(0);
});

it("#2089: 記入漏れが複数あるときは上から順に最初の箇所へスクロールする", async () => {
  await render();
  await addGroup("レース", null);
  await addGroup("スタート", null);
  await addVideo(groups()[1], "start.mp4", null);
  const scrolled: string[] = [];
  for (const el of container.querySelectorAll("input, textarea")) {
    (el as HTMLElement).scrollIntoView = vi.fn(() => { scrolled.push((el as HTMLInputElement).type === "file" ? "file" : (el as HTMLInputElement).name); });
  }
  for (const group of groups()) {
    group.scrollIntoView = vi.fn(() => { scrolled.push(`group:${group.getAttribute("data-unit-key")}`); });
  }
  await act(async () => button("申込み内容を確認する").click());
  await flush();
  // 動画1が空（動画なし・記入なし）で一番上。そこへ移動する。
  expect(scrolled[0]).toBe("file");
  expect(groups()[0].textContent).toContain("動画1：動画を追加してください");
  expect(container.querySelector('[data-testid="premium-problems"]')?.textContent).toContain("動画1：この動画について見てほしいことを入力してください");
  expect(container.querySelector('section[aria-labelledby="purchase-confirm-heading"]')).toBeNull();
});

// 本体 #2090：未成年×海外コーチは保護者許可チェックを出さず、理由を表示して止める。
it("未成年×海外コーチのプレミアムは理由を表示し、保護者許可チェックを出さない", async () => {
  auth.profile = { purchase_notice_required: true, under_13_not_allowed: false };
  const baseApi = apiFetch.getMockImplementation()!;
  apiFetch.mockImplementation(async (path: string, options?: { method?: string; body?: string }) => {
    if (path.startsWith("/v1/coaching/nominees")) {
      return { coaches: [{ id: "c1", name: "海外コーチ", photo_url: "", events: ["100m"], years: 1, best_record: "", achievements: "", locale: "en", country_code: "GB", premium_price_yen: 500 }] };
    }
    return baseApi(path, options);
  });
  await render();
  expect(container.textContent).toContain("海外のコーチへのお申し込みは、18歳以上であることが確認できる方のみです");
  expect(container.textContent).not.toContain("保護者に許可をもらいました");
  expect(container.querySelector("form")).toBeNull();
});

// 本体 #2090：13歳未満は国内コーチでも理由を表示して止める。
it("13歳未満のプレミアムは13歳未満の理由を表示する", async () => {
  auth.profile = { purchase_notice_required: true, under_13_not_allowed: true };
  await render();
  expect(container.textContent).toContain("13歳未満の方は登録・申込みできません。");
  expect(container.textContent).not.toContain("保護者に許可をもらいました");
  expect(container.querySelector("form")).toBeNull();
});

// 本体 #2090：自己申込み・プレミアム未設定は「受け付けていません」ではなく正しい理由を出す。
it.each([
  ["self", "ご自身のコーチアカウントには申し込めません"],
  ["premium_not_offered", "このコーチはプレミアムプランを設定していません"],
  ["not_accepting", "このコーチは現在、プレミアムを受け付けていません"],
])("指定コーチ不可理由 %s を表示する", async (reason, message) => {
  const baseApi = apiFetch.getMockImplementation()!;
  apiFetch.mockImplementation(async (path: string, options?: { method?: string; body?: string }) => {
    if (path.startsWith("/v1/coaching/nominees")) return { coaches: [], coach_unavailable_reason: reason };
    return baseApi(path, options);
  });
  await render();
  expect(container.textContent).toContain(message);
  expect(container.querySelector('a[href="/coaching"]')).not.toBeNull();
});

// 2本目以降の「この時のタイム」「風速」は、入力済みの最後の値を初期値にし、引き継いだことを欄の近くに出す。
// 直した値が送られ、直した値が次へ引き継がれ、消せば空欄（null）で送れる。外した組の値は引き継がない。
it("タイム・風速は2本目以降に引き継ぎ、直した値・空欄がそのまま送られる", async () => {
  await render();
  await addVideo(groups()[0], "r1.mp4");
  await type(groups()[0].querySelector('textarea[name="note"]') as HTMLTextAreaElement, defaultNote);
  const field = (g: HTMLElement, name: string) => g.querySelector(`input[name="${name}"]`) as HTMLInputElement;
  expect(field(groups()[0], "race_time").value).toBe("");
  expect(groups()[0].querySelector('[data-testid="premium-inherited-race_time"]')).toBeNull();
  await type(field(groups()[0], "race_time"), "11秒02");
  await type(field(groups()[0], "wind_speed"), "+1.0");
  await addVideo(groups()[0], "r2.mp4");
  const second = groups()[1];
  expect(field(second, "race_time").value).toBe("11秒02");
  expect(field(second, "wind_speed").value).toBe("+1.0");
  expect(second.querySelector('[data-testid="premium-inherited-race_time"]')?.textContent).toBe("前の動画の値を入れています。この動画と違う場合は直すか、消して空欄にしてください。");
  expect(second.querySelector('[data-testid="premium-inherited-wind_speed"]')).not.toBeNull();
  // 直すと引き継ぎの表示が消え、直した値が次へ引き継がれる。風速は消して空欄にする。
  await type(field(second, "race_time"), "11秒10");
  await type(field(second, "wind_speed"), "");
  expect(second.querySelector('[data-testid="premium-inherited-race_time"]')).toBeNull();
  expect(second.querySelector('[data-testid="premium-inherited-wind_speed"]')).toBeNull();
  // 1本目を直しても、引き継ぎ済みの2本目は連動しない。
  await type(field(groups()[0], "race_time"), "11秒00");
  expect(field(groups()[1], "race_time").value).toBe("11秒10");
  await addVideo(groups()[0], "r3.mp4");
  expect(field(groups()[2], "race_time").value).toBe("11秒10");
  // 風速は最後の入力済み（1本目の +1.0）を引き継ぐ。
  expect(field(groups()[2], "wind_speed").value).toBe("+1.0");
  // 3本目の組を外して、改めて追加した4本目は、外した組の値を引き継がない（残っている組の最後の値）。
  await type(field(groups()[2], "race_time"), "12秒00");
  await act(async () => (groups()[2].querySelector("button") as HTMLButtonElement).click());
  await flush();
  expect(groups()).toHaveLength(2);
  await addVideo(groups()[0], "r4.mp4");
  expect(field(groups()[2], "race_time").value).toBe("11秒10");
  await type(field(groups()[2], "race_time"), "");
  await type(field(groups()[2], "wind_speed"), "");
  await act(async () => button("申込み内容を確認する").click());
  // 確認画面にも動画ごとのタイム・風速を出す（入力があるものだけ）。
  expect(container.textContent).toContain("動画1のタイム");
  expect(container.textContent).toContain("11秒00");
  expect(container.textContent).toContain("動画2のタイム");
  expect(container.textContent).toContain("11秒10");
  expect(container.textContent).toContain("動画1の風速");
  expect(container.textContent).not.toContain("動画2の風速");
  expect(container.textContent).not.toContain("動画3のタイム");
  await act(async () => button("確定してお支払いへ").click());
  await flush();
  expect(created).toHaveLength(1);
  expect((created[0].videos as Record<string, unknown>[]).map((v) => [v.race_time, v.wind_speed])).toEqual([
    ["11秒00", "+1.0"],
    ["11秒10", null],
    [null, null],
  ]);
});

// 送信ボタンが無効な間は、その理由（未チェックの同意）をボタンの近くに出し、チェックすると消える。
it("同意が未チェックの間は送信できない理由を出し、チェックすると消えて送信できる", async () => {
  const baseApi = apiFetch.getMockImplementation()!;
  apiFetch.mockImplementation(async (path: string, options?: { method?: string; body?: string }) => {
    if (path.startsWith("/v1/coaching/nominees")) {
      return { coaches: [{ id: "c1", name: "海外コーチ", photo_url: "", events: ["100m"], years: 1, best_record: "", achievements: "", locale: "en", country_code: "GB", premium_price_yen: 8000 }] };
    }
    return baseApi(path, options);
  });
  await render();
  const submit = () => container.querySelector<HTMLButtonElement>('button[type="submit"]')!;
  const reasons = () => container.querySelector('[data-testid="submit-disabled-reasons"]');
  expect(submit().disabled).toBe(true);
  expect(reasons()?.querySelector('[data-testid="submit-reason-foreign-consent"]')?.textContent).toBe("海外のコーチへデータを渡すことへの同意が必要です。説明を確認して、チェックを入れてください。");
  expect(reasons()?.querySelector('[data-testid="submit-reason-translation"]')?.textContent).toBe("翻訳への同意にチェックを入れてください。");
  expect(reasons()?.querySelector('[data-testid="submit-reason-minor-declaration"]')).toBeNull();
  // 理由はボタンの直後にある。
  expect(submit().compareDocumentPosition(reasons()!) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  await act(async () => container.querySelector<HTMLInputElement>('[data-testid="foreign-coach-consent"] input[type="checkbox"]')!.click());
  expect(reasons()?.querySelector('[data-testid="submit-reason-foreign-consent"]')).toBeNull();
  expect(submit().disabled).toBe(true);
  await act(async () => container.querySelector<HTMLInputElement>('[data-testid="translation-consent"] input[type="checkbox"]')!.click());
  expect(reasons()).toBeNull();
  expect(submit().disabled).toBe(false);
});

it("料金の確認中は同意が原因であるかのような理由を出さない", async () => {
  const baseApi = apiFetch.getMockImplementation()!;
  apiFetch.mockImplementation(async (path: string, options?: { method?: string; body?: string }) => {
    if (path.startsWith("/v1/coaching/estimate")) return new Promise(() => {});
    return baseApi(path, options);
  });
  await render();
  expect(container.querySelector<HTMLButtonElement>('button[type="submit"]')!.disabled).toBe(true);
  const reasons = container.querySelector('[data-testid="submit-disabled-reasons"]')!;
  expect(reasons.textContent).toBe("料金と受付状況を確認しています。表示されない場合はページを開き直してください。");
});
