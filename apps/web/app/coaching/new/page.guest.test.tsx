/** @vitest-environment jsdom */
// 本体 #1182：未ログインでもスタンダードの申込フォームを入力でき、ログインは送信の直前にだけ求める。
// テスト名の番号は Issue のテスト項目の番号。
import { act, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { installEnglish, setActiveLocale } from "@/lib/i18n";
import { en } from "@/lib/i18n-en";
import { clearPersonalStorage } from "@/lib/sign-out";
import { reviewRequestDraftKey } from "@/lib/review-request-draft";
import NewReviewRequestPage from "./page";

const mocks = vi.hoisted(() => ({
  api: vi.fn(),
  upload: vi.fn(),
  duration: { seconds: 1 },
  me: { demo: false, review_open: true, birth_month: "1995-01", is_minor: false, guardian: null, push_devices: 0 } as Record<string, unknown>,
  router: { replace: vi.fn(), push: vi.fn() },
  auth: { session: null as Record<string, unknown> | null, token: null as string | null, loading: false, profile: null as Record<string, unknown> | null },
}));
vi.mock("next/link", () => ({ default: ({ href, children, ...rest }: { href: string; children: ReactNode }) => <a href={href} {...rest}>{children}</a> }));
vi.mock("next/navigation", () => ({ useRouter: () => mocks.router }));
vi.mock("@/lib/cloudinary-upload", () => ({ eagerVideoQuery: "", uploadVideoToCloudinary: (...args: unknown[]) => mocks.upload(...args) }));
vi.mock("@/lib/review", async (original) => ({ ...await original<typeof import("@/lib/review")>(), videoDuration: async () => mocks.duration.seconds, tooLong: (s: number) => s > 60 }));
vi.mock("@/components/auth-provider", () => ({ useAuth: () => mocks.auth }));
vi.mock("@/lib/api", async (original) => ({ ...await original<typeof import("@/lib/api")>(), apiFetch: (...args: unknown[]) => mocks.api(...args) }));

const coach = (id: string, events = ["100m"], price = 3000) => ({ id, nickname: `コーチ${id}`, photo_url: "", events, years: 3, best_record: "", achievements: "", price_yen: price, offer_items: [] });

type Options = { payments?: boolean; nominees?: (event: string) => ReturnType<typeof coach>[]; tickets?: number; coupons?: number };
function mockApi({ payments = true, nominees = () => [coach("c1")], tickets = 0, coupons = 0 }: Options = {}) {
  mocks.api.mockImplementation(async (path: string) => {
    if (path === "/v1/me/coaching") return mocks.me;
    if (path.startsWith("/v1/coaching/nominees")) {
      const event = new URL(path, "http://x").searchParams.get("event") ?? "";
      return { coaches: nominees(event), price_yen: 1000 };
    }
    if (path === "/v1/me/coaching/tickets") {
      return { balance: { available: tickets, reserved: 0 }, can_purchase: false, coupons: coupons ? { available: coupons, amount_yen: 500 } : undefined };
    }
    if (path.startsWith("/v1/coaching/estimate")) return { price_yen: 1000, payments, due_at: "2026-11-06T00:00:00Z", coaches_on_duty: true };
    if (path === "/v1/uploads/coaching-video") return { public_id: "vid1" };
    if (path === "/v1/coaching/requests") return { id: "r1" };
    throw new Error(`unexpected ${path}`);
  });
}

let container: HTMLDivElement;
let root: Root;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  container = document.createElement("div"); document.body.appendChild(container); root = createRoot(container);
  window.localStorage.clear();
  mocks.api.mockReset();
  mocks.upload.mockReset();
  mocks.upload.mockImplementation(async (_file: File, signed: { public_id: string }) => ({ public_id: signed.public_id }));
  mocks.duration.seconds = 1;
  mocks.router.replace.mockReset();
  mocks.router.push.mockReset();
  mocks.auth.session = null;
  mocks.auth.token = null;
  mocks.auth.loading = false;
  mocks.auth.profile = null;
  mocks.me = { demo: false, review_open: true, birth_month: "1995-01", is_minor: false, guardian: null, push_devices: 0 };
  window.history.replaceState(null, "", "/coaching/new?coach=c1");
  mockApi();
});
afterEach(async () => { await act(async () => root.unmount()); container.remove(); setActiveLocale("ja"); vi.useRealTimers(); });

async function render() {
  await act(async () => root.render(<NewReviewRequestPage />));
  await act(async () => {});
  await act(async () => {});
}
async function remount() {
  await act(async () => root.unmount());
  root = createRoot(container);
  await render();
}
function logIn() {
  mocks.auth.session = {};
  mocks.auth.token = "token";
}

const calls = (pred: (path: string) => boolean) => mocks.api.mock.calls.filter(([path]) => pred(String(path)));
const tokenOf = (call: unknown[]) => (call[1] as { token?: string | null } | undefined)?.token ?? null;
const submitButton = () => container.querySelector<HTMLButtonElement>('button[type="submit"]')!;
const loginLink = () => container.querySelector<HTMLAnchorElement>('[data-testid="review-guest-login"]');
const loginNotice = () => container.querySelector('[data-testid="review-guest-login-notice"]');
const videoNotice = () => container.querySelector('[data-testid="review-draft-video-notice"]');
const paymentFieldset = () => [...container.querySelectorAll("fieldset")].find((f) => f.querySelector("legend")?.textContent?.startsWith("お支払い"));
const storedDraft = () => JSON.parse(window.localStorage.getItem(reviewRequestDraftKey) ?? "null");

async function typeInto(el: HTMLTextAreaElement | HTMLInputElement, value: string) {
  const proto = el instanceof HTMLTextAreaElement ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
  await act(async () => {
    Object.getOwnPropertyDescriptor(proto, "value")!.set!.call(el, value);
    el.dispatchEvent(new Event("input", { bubbles: true }));
  });
}
async function pickFile(file: File) {
  const input = container.querySelector<HTMLInputElement>('input[type="file"]')!;
  Object.defineProperty(input, "files", { value: [file], configurable: true });
  await act(async () => { input.dispatchEvent(new Event("change", { bubbles: true })); });
  await act(async () => {});
}
function seedDraft(draft: Record<string, unknown>) {
  window.localStorage.setItem(reviewRequestDraftKey, JSON.stringify({
    saved_at: Date.now() - 60_000, event: "200m", coach_id: "c1", question: "下書きの相談", athlete_info: { pb: "11秒20" }, method: "card", video_name: null, ...draft,
  }));
}

it("1・2・3：未ログインでフォームが出てログインへ飛ばず、nominees と estimate だけをトークンなしで読む", async () => {
  await render();
  expect(mocks.router.replace).not.toHaveBeenCalled();
  expect(container.querySelector("form")).not.toBeNull();
  const nominees = calls((p) => p.startsWith("/v1/coaching/nominees"));
  const estimate = calls((p) => p.startsWith("/v1/coaching/estimate"));
  expect(nominees.length).toBeGreaterThan(0);
  expect(estimate.length).toBeGreaterThan(0);
  expect([...nominees, ...estimate].every((c) => tokenOf(c) === null)).toBe(true);
  expect(calls((p) => !p.startsWith("/v1/coaching/nominees") && !p.startsWith("/v1/coaching/estimate"))).toHaveLength(0);
});

it("4：未ログインでファイルを選んでも署名を取らずアップロードしない。形式・長さの検証は従来どおり", async () => {
  await render();
  await pickFile(new File(["x"], "memo.txt", { type: "text/plain" }));
  expect(container.textContent).toContain("動画ファイルを選んでください");
  mocks.duration.seconds = 90;
  await pickFile(new File(["x"], "long.mp4", { type: "video/mp4" }));
  expect(container.textContent).toContain("動画は60秒以内にしてください");
  mocks.duration.seconds = 1;
  await pickFile(new File(["x"], "run.mp4", { type: "video/mp4" }));
  expect(container.textContent).not.toContain("動画は60秒以内にしてください");
  expect(calls((p) => p.startsWith("/v1/uploads/"))).toHaveLength(0);
  expect(mocks.upload).not.toHaveBeenCalled();
  expect(container.textContent).not.toContain("アップロード");
});

it("5・28：説明文 → ログイン／新規登録 → 送信ボタン（disabled）の順で、戻り先に coach・pay を残す", async () => {
  window.history.replaceState(null, "", "/coaching/new?coach=c1&pay=normal");
  await render();
  const notice = loginNotice()!;
  const link = loginLink()!;
  const submit = submitButton();
  expect(notice.getAttribute("role")).toBe("status");
  expect(notice.textContent).toBe("送信にはログインが必要です。入力した内容はこの端末に保存され、ログイン後に続きから入力できます。動画だけ、ログイン後に選び直してください。");
  expect(link.textContent).toBe("ログイン／新規登録");
  expect(link.getAttribute("href")).toBe("/login?next=%2Fcoaching%2Fnew%3Fcoach%3Dc1%26pay%3Dnormal");
  expect(notice.compareDocumentPosition(link) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  expect(link.compareDocumentPosition(submit) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  expect(link.nextElementSibling).toBe(submit);
  expect(submit.disabled).toBe(true);
  expect(submit.textContent).toBe("申込み内容を確認する");
  // Enter での送信も確認画面に入らない。
  await act(async () => { submit.form!.requestSubmit(); });
  expect(container.querySelector('section[aria-labelledby="purchase-confirm-heading"]')).toBeNull();
});

it("6：未ログインの支払いはカードだけで、金額は選んだコーチの price_yen", async () => {
  window.history.replaceState(null, "", "/coaching/new?coach=c1&pay=coupon");
  await render();
  const choices = [...(paymentFieldset()?.querySelectorAll("button") ?? [])].map((b) => b.textContent);
  expect(choices).toEqual(["3,000円／回"]);
  expect(container.textContent).not.toContain("チケット（残り");
  expect(container.textContent).not.toContain("クーポン（残り");
});

it("7・22：入力のたびに下書きへ保存し（宣言は保存しない）、再マウントで最新の入力が戻る", async () => {
  await render();
  await typeInto(container.querySelector("textarea[name=question]")!, "後半に失速します");
  expect(storedDraft().question).toBe("後半に失速します");
  await typeInto(container.querySelector<HTMLInputElement>('input[name="subject_description"]')!, "3レーン、青いユニフォーム");
  await typeInto(container.querySelector<HTMLInputElement>("input[name=pb]")!, "11秒20");
  await pickFile(new File(["x"], "run.mp4", { type: "video/mp4" }));
  const box = container.querySelector<HTMLInputElement>('input[type="checkbox"]')!;
  await act(async () => { box.click(); });
  expect(box.checked).toBe(true);
  const draft = storedDraft();
  expect(draft).toMatchObject({ event: "100m", coach_id: "c1", question: "後半に失速します", subject_description: "3レーン、青いユニフォーム", athlete_info: { pb: "11秒20" }, method: "card", video_name: "run.mp4" });
  expect(JSON.stringify(draft)).not.toMatch(/declar|shown|checked/i);
  await typeInto(container.querySelector("textarea[name=question]")!, "後半に失速します。ラップは12.1");
  await remount();
  expect(container.querySelector<HTMLTextAreaElement>("textarea[name=question]")!.value).toBe("後半に失速します。ラップは12.1");
  expect(container.querySelector<HTMLInputElement>('input[name="subject_description"]')!.value).toBe("3レーン、青いユニフォーム");
  expect(container.querySelector<HTMLInputElement>("input[name=pb]")!.value).toBe("11秒20");
  expect(container.querySelector<HTMLInputElement>('input[type="checkbox"]')!.checked).toBe(false);
});

it("開いただけ（入力なし）では下書きを作らない", async () => {
  await render();
  expect(window.localStorage.getItem(reviewRequestDraftKey)).toBeNull();
  expect(videoNotice()).toBeNull();
});

it("8・27：下書きを復元し、動画の再選択（ファイル名入り）を案内する。宣言は未チェックで始まる", async () => {
  window.history.replaceState(null, "", "/coaching/new");
  mockApi({ nominees: () => [coach("c1", ["100m", "200m"])] });
  seedDraft({ video_name: "run.mp4", subject_description: "3レーン、青いユニフォーム", athlete_info: { pb: "11秒20", body_condition: "脚が張っていた" } });
  await render();
  expect(container.querySelector('button[aria-pressed="true"]')?.textContent).toBe("200m");
  expect(container.querySelector<HTMLTextAreaElement>("textarea[name=question]")!.value).toBe("下書きの相談");
  expect(container.querySelector<HTMLInputElement>("input[name=pb]")!.value).toBe("11秒20");
  // 本体 #1201 T4：変更前の下書きに入っていたコンディションは欄ごと無くなり、復元されない（他の項目は戻る）。
  expect(container.querySelector("[name=body_condition]")).toBeNull();
  expect(container.textContent).not.toContain("脚が張っていた");
  expect(container.querySelector<HTMLInputElement>('input[name="subject_description"]')!.value).toBe("3レーン、青いユニフォーム");
  expect(container.textContent).not.toContain("このコーチは現在、スタンダードを受け付けていません");
  expect(videoNotice()?.textContent).toBe("動画（run.mp4）は保存されません。もう一度選んでください。");
  expect(container.querySelector<HTMLInputElement>('input[type="checkbox"]')!.checked).toBe(false);
  // 選び直したら案内は消える。
  await pickFile(new File(["x"], "run2.mp4", { type: "video/mp4" }));
  expect(videoNotice()).toBeNull();
});

it("27：ファイル名の無い下書きは名前なしの案内になる", async () => {
  seedDraft({ video_name: null, event: "100m" });
  await render();
  expect(videoNotice()?.textContent).toBe("動画は保存されません。もう一度選んでください。");
});

it("8：24時間を過ぎた下書き・壊れた下書き・型の合わない下書きは無視する。長すぎる値は上限で丸める", async () => {
  seedDraft({ saved_at: Date.now() - 24 * 60 * 60 * 1000 - 1000 });
  await render();
  expect(container.querySelector<HTMLTextAreaElement>("textarea[name=question]")!.value).toBe("");
  expect(videoNotice()).toBeNull();

  window.localStorage.setItem(reviewRequestDraftKey, "{broken");
  await remount();
  expect(container.querySelector<HTMLTextAreaElement>("textarea[name=question]")!.value).toBe("");

  seedDraft({ event: "800m" });
  await remount();
  expect(container.querySelector<HTMLTextAreaElement>("textarea[name=question]")!.value).toBe("");

  seedDraft({ event: "100m", question: "あ".repeat(1200), athlete_info: { pb: 42, wind_speed: "x".repeat(80) } });
  await remount();
  expect(container.querySelector<HTMLTextAreaElement>("textarea[name=question]")!.value).toHaveLength(1000);
  expect(container.querySelector<HTMLInputElement>("input[name=pb]")!.value).toBe("");
  expect(container.querySelector<HTMLInputElement>("input[name=wind_speed]")!.value).toHaveLength(50);
});

it("8・23：同意・プロフィール設定を経た再訪（ログイン済みの別マウント）でも復元し、ログイン後は書き込まない", async () => {
  seedDraft({ event: "100m", video_name: "run.mp4" });
  const before = window.localStorage.getItem(reviewRequestDraftKey);
  logIn();
  await render();
  expect(loginLink()).toBeNull();
  expect(container.querySelector<HTMLTextAreaElement>("textarea[name=question]")!.value).toBe("下書きの相談");
  expect(videoNotice()?.textContent).toBe("動画（run.mp4）は保存されません。もう一度選んでください。");
  await typeInto(container.querySelector("textarea[name=question]")!, "ログイン後に書き足した");
  expect(window.localStorage.getItem(reviewRequestDraftKey)).toBe(before);
});

it("21：下書きと違う ?coach= で開くとコーチは URL が正、テキストは下書き。?coach= が無ければ下書きのコーチ", async () => {
  mockApi({ nominees: () => [coach("A", ["100m"], 2000), coach("B", ["100m"], 4000)] });
  seedDraft({ event: "100m", coach_id: "A" });
  window.history.replaceState(null, "", "/coaching/new?coach=B");
  await render();
  expect(container.querySelector<HTMLTextAreaElement>("textarea[name=question]")!.value).toBe("下書きの相談");
  expect(paymentFieldset()?.querySelector("button")?.textContent).toBe("4,000円／回");

  // 開いている間の下書きは最新の状態（コーチ B）に追随する。
  expect(storedDraft().coach_id).toBe("B");

  seedDraft({ event: "100m", coach_id: "A" });
  window.history.replaceState(null, "", "/coaching/new");
  await remount();
  expect(container.querySelector<HTMLTextAreaElement>("textarea[name=question]")!.value).toBe("下書きの相談");
  expect(paymentFieldset()?.querySelector("button")?.textContent).toBe("2,000円／回");
});

it("16：認証の判定中はログインボタンを出さず、判定後に未ログインなら出す", async () => {
  mocks.auth.loading = true;
  await render();
  expect(loginLink()).toBeNull();
  expect(loginNotice()).toBeNull();
  mocks.auth.loading = false;
  await render();
  expect(loginLink()).not.toBeNull();
});

it("17・10：復元した支払い方法はチケットの初期値で上書きせず、申込みに成功したら下書きを消す", async () => {
  window.history.replaceState(null, "", "/coaching/new?coach=c1&pay=normal");
  mockApi({ tickets: 2 });
  seedDraft({ event: "100m", method: "card", subject_description: "3レーン、青いユニフォーム" });
  logIn();
  mocks.auth.profile = { purchase_notice_required: false };
  await render();
  const pressed = [...(paymentFieldset()?.querySelectorAll('button[aria-pressed="true"]') ?? [])].map((b) => b.textContent);
  expect(pressed).toEqual(["3,000円／回"]);
  expect(container.textContent).toContain("チケット（残り 2 枚）");
  await pickFile(new File(["x"], "run.mp4", { type: "video/mp4" }));
  expect(calls((p) => p === "/v1/uploads/coaching-video")).toHaveLength(1);
  await act(async () => { submitButton().form!.requestSubmit(); });
  const confirm = container.querySelector('section[aria-labelledby="purchase-confirm-heading"]')!;
  const go = [...confirm.querySelectorAll("button")].find((b) => b.textContent === "確定してお支払いへ")!;
  await act(async () => { go.click(); });
  await act(async () => {});
  const posted = calls((p) => p === "/v1/coaching/requests")[0];
  expect(JSON.parse(String((posted[1] as { body: string }).body))).toMatchObject({ method: "card", use_tickets: false, question: "下書きの相談", subject_description: "3レーン、青いユニフォーム", pb: "11秒20" });
  expect(mocks.router.push).toHaveBeenCalledWith("/coaching/requests/r1");
  expect(window.localStorage.getItem(reviewRequestDraftKey)).toBeNull();
});

it("10：ログアウト時の個人情報キーの消去に下書きが含まれる", () => {
  seedDraft({});
  window.localStorage.setItem("tracktalk-theme", "dark");
  clearPersonalStorage(window.localStorage);
  expect(window.localStorage.getItem(reviewRequestDraftKey)).toBeNull();
  expect(window.localStorage.getItem("tracktalk-theme")).toBe("dark");
});

it("15：デモ環境（payments なし）でも未ログインなら招待コードでなく通常フォーム＋ログインボタン。ログイン済みは従来のデモ導線", async () => {
  mockApi({ payments: false });
  await render();
  expect(container.querySelector("form")).not.toBeNull();
  expect(container.textContent).not.toContain("招待コード");
  expect(loginLink()).not.toBeNull();
  expect(calls((p) => p.startsWith("/v1/coaching/nominees")).length).toBeGreaterThan(0);

  mocks.me = { demo: false, review_open: false, birth_month: "1995-01", is_minor: false, guardian: null, push_devices: 0 };
  logIn();
  await remount();
  expect(container.textContent).toContain("スタンダードは準備中です。いまはデモ版として、運営から招待コードを受け取った人だけが使えます。");
  expect(loginLink()).toBeNull();
});

it("25：ゲストで種目を切り替えると、nominees と estimate をトークンなしで読み直し、候補と金額が切り替わる", async () => {
  window.history.replaceState(null, "", "/coaching/new");
  mockApi({ nominees: (event) => (event === "200m" ? [coach("c2", ["200m"], 5000)] : [coach("c1")]) });
  seedDraft({ event: "100m", coach_id: "c2" });
  await render();
  expect(container.textContent).toContain("このコーチは現在、スタンダードを受け付けていません");
  const before = mocks.api.mock.calls.length;
  const tab = [...container.querySelectorAll("button")].find((b) => b.textContent === "200m")!;
  await act(async () => { tab.click(); });
  await act(async () => {});
  const after = mocks.api.mock.calls.slice(before);
  expect(after.some(([p]) => String(p) === "/v1/coaching/nominees?event=200m")).toBe(true);
  expect(after.some(([p]) => String(p).startsWith("/v1/coaching/estimate") && String(p).includes("event=200m"))).toBe(true);
  expect(after.every((c) => tokenOf(c) === null)).toBe(true);
  expect(container.textContent).not.toContain("このコーチは現在、スタンダードを受け付けていません");
  expect(paymentFieldset()?.querySelector("button")?.textContent).toBe("5,000円／回");
});

it("26：英語表示ではゲストの新しい文言が英語で出る", async () => {
  installEnglish(en);
  setActiveLocale("en");
  seedDraft({ event: "100m", video_name: "run.mp4" });
  await render();
  expect(loginNotice()?.textContent).toBe("You need to log in to send. What you enter is saved on this device, so you can continue after logging in. Only the video needs to be chosen again after you log in.");
  expect(loginLink()?.textContent).toBe("Log in / Sign up");
  expect(videoNotice()?.textContent).toBe("The video (run.mp4) is not saved. Please choose it again.");
});

it("18：?plan=premium は未ログインなら従来どおりログインへ飛ぶ（スコープ外の回帰）", async () => {
  window.history.replaceState(null, "", "/coaching/new?plan=premium&coach=c1");
  await render();
  expect(mocks.router.replace).toHaveBeenCalledWith("/login?next=%2Fcoaching%2Fnew%3Fplan%3Dpremium%26coach%3Dc1");
});
