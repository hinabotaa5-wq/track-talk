/** @vitest-environment jsdom */
import { act, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { installEnglish, setActiveLocale } from "@/lib/i18n";
import { en } from "@/lib/i18n-en";
import NewReviewRequestPage from "./page";

const mocks = vi.hoisted(() => ({
  api: vi.fn(),
  upload: vi.fn(),
  me: { review_open: true, birth_month: "2011-01", is_minor: true, guardian: null, push_devices: 0 } as Record<string, unknown>,
  router: { replace: vi.fn(), push: vi.fn() },
  auth: { session: {} as Record<string, unknown> | null, token: "token" as string | null, loading: false, profile: null as Record<string, unknown> | null },
}));
vi.mock("next/link", () => ({ default: ({ href, children }: { href: string; children: ReactNode }) => <a href={href}>{children}</a> }));
vi.mock("next/navigation", () => ({ useRouter: () => mocks.router }));
vi.mock("@/lib/cloudinary-upload", () => ({ eagerVideoQuery: "", uploadVideoToCloudinary: (...args: unknown[]) => mocks.upload(...args) }));
vi.mock("@/lib/review", async (original) => ({ ...await original<typeof import("@/lib/review")>(), videoDuration: async () => 1, tooLong: () => false }));
vi.mock("@/components/auth-provider", () => ({ useAuth: () => mocks.auth }));
vi.mock("@/lib/api", async (original) => ({ ...await original<typeof import("@/lib/api")>(), apiFetch: (...args: unknown[]) => mocks.api(...args) }));

let container: HTMLDivElement;
let root: Root;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  container = document.createElement("div"); document.body.appendChild(container); root = createRoot(container);
  mocks.api.mockReset();
  // アップロードは、受け取った署名の public_id で上がったことにする。
  mocks.upload.mockReset();
  mocks.upload.mockImplementation(async (_file: File, signed: { public_id: string }) => ({ public_id: signed.public_id }));
  mocks.router.replace.mockReset();
  mocks.router.push.mockReset();
  mocks.auth.session = {};
  mocks.auth.token = "token";
  mocks.auth.loading = false;
  mocks.auth.profile = null;
  window.history.replaceState(null, "", "/coaching/new");
  mocks.api.mockImplementation(async (path: string) => {
    if (path === "/v1/me/coaching") return mocks.me;
    if (path.startsWith("/v1/coaching/nominees")) return { coaches: [] };
    if (path === "/v1/me/coaching/tickets") return { balance: { available: 0, reserved: 0 }, can_purchase: false };
    if (path.startsWith("/v1/coaching/estimate")) return { price_yen: 1500, payments: true, due_at: "2026-11-06T00:00:00Z" };
    throw new Error(`unexpected ${path}`);
  });
});
afterEach(async () => { await act(async () => root.unmount()); container.remove(); setActiveLocale("ja"); });

// 必須欄「動画の中でどの選手か」（本体 #1175）を埋める。相談内容を入れる既存のテストは、合わせてこの欄も埋める。
function fillSubject(value = "3レーン、青いユニフォーム") {
  const input = document.querySelector<HTMLInputElement>('input[name="subject_description"]');
  if (!input) return;
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, value);
  input.dispatchEvent(new Event("input", { bubbles: true }));
}

async function render() {
  await act(async () => root.render(<NewReviewRequestPage />));
  await act(async () => {});
}

const paymentFieldset = () => [...container.querySelectorAll("fieldset")].find((f) => f.querySelector("legend")?.textContent?.startsWith("お支払い"));
const paragraphExactly = (text: string) => [...container.querySelectorAll("p")].find((p) => p.textContent === text);
// a が b より DOM 上で後ろにある（b の中には無い）こと。
function expectAfter(a: Node | null | undefined, b: Node | null | undefined) {
  expect(a).toBeTruthy();
  expect(b).toBeTruthy();
  expect(b!.contains(a!)).toBe(false);
  expect(b!.compareDocumentPosition(a!) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
}

it("18歳未満は保護者の同意がなくても依頼の画面を開け、支払いの前に保護者の許可のチェックが出る", async () => {
  mocks.me = { review_open: true, birth_month: "2011-01", is_minor: true, guardian: null, push_devices: 0 };
  await render();
  expect(container.querySelector("form")).not.toBeNull();
  expect(container.textContent).not.toContain("保護者の方の同意が必要です");
  expect(container.textContent).toContain("未成年の方は、購入前に保護者の許可を取ってください。許可がない場合は購入できません。");
  expect(container.textContent).toContain("保護者に許可をもらいました");
  const box = container.querySelector<HTMLInputElement>('input[type="checkbox"]');
  expect(box?.checked).toBe(false);
  expect(box?.closest("label")?.textContent).toBe("保護者に許可をもらいました");
});

it("成人と確定できる人には購入前チェックを出さない。未成年の可能性がある人には出す（本体 #1045）", async () => {
  mocks.me = { review_open: true, birth_month: "1995-01", is_minor: false, guardian: null, push_devices: 0 };
  mocks.auth.profile = { purchase_notice_required: false };
  await render();
  expect(container.querySelector("form")).not.toBeNull();
  expect(container.querySelector('input[type="checkbox"]')).toBeNull();
  expect(container.textContent).not.toContain("保護者に許可をもらいました");
  expect(container.textContent).not.toContain("未成年の方は、保護者の同意のチェックが必要です。");
  await act(async () => root.unmount());
  root = createRoot(container);
  mocks.auth.profile = { purchase_notice_required: true };
  await render();
  expect(container.querySelector('input[type="checkbox"]')).not.toBeNull();
  expect(container.textContent).toContain("保護者に許可をもらいました");
});

it("支払い方法は単発だけを出し、PayPay の案内は出さない", async () => {
  mocks.me = { review_open: true, birth_month: "1995-01", is_minor: false, guardian: null, push_devices: 0 };
  await render();
  const payment = [...container.querySelectorAll("fieldset")].find((f) => f.querySelector("legend")?.textContent?.startsWith("お支払い"));
  const choices = [...(payment?.querySelectorAll("button") ?? [])].map((b) => b.textContent);
  expect(choices).toEqual(["1,500円／回（税込）"]);
  expect(payment?.querySelector("legend")?.textContent).toBe("お支払い方法");
  expect(container.textContent).not.toContain("販売者:");
  expect(container.querySelector('a[href="/terms"], a[href="/legal/commerce"]')).toBeNull();
  expect(container.textContent).not.toContain("料金は返答が返ってきた時点で確定し");
  expect(container.textContent).toContain("決済を確認した依頼がコーチの対応中一覧に表示された時刻から48時間以内に回答が来ます（再提出時は再提出から48時間以内）。");
  expect(container.textContent).not.toContain("依頼がコーチの対応中一覧に表示されてから24時間以内に返却します。");
  expect(container.textContent).not.toContain("2026/11/06");
  expect(container.textContent).toContain("0/1000文字");
  expect(container.querySelector("textarea")?.hasAttribute("placeholder")).toBe(false);
  expect(container.textContent).not.toContain("PayPay");
});

it("「コーチを選ぶ」の見出しと選択ラジオを出さない", async () => {
  mocks.me = { review_open: true, birth_month: "1995-01", is_minor: false, guardian: null, push_devices: 0 };
  await render();
  expect(container.textContent).not.toContain("コーチを選ぶ");
  expect(container.querySelector('input[name="review-coach"]')).toBeNull();
  expect(container.querySelectorAll('input[type="radio"]').length).toBe(0);
});

it("動画欄には補足文を出さず、ファイル入力に aria-describedby を付けない（本体 #841）", async () => {
  mocks.me = { review_open: true, birth_month: "1995-01", is_minor: false, guardian: null, push_devices: 0 };
  await render();
  // 申込の動画は必須で、上限は60秒（#1036）。ラベルに「任意」は付けない。
  expect(container.textContent).toContain("動画（60秒まで）");
  expect(container.textContent).not.toContain("動画（任意・");
  const input = container.querySelector<HTMLInputElement>('input[type="file"]');
  expect(input).not.toBeNull();
  expect(input?.hasAttribute("aria-describedby")).toBe(false);
  expect(container.querySelector("#review-video-help")).toBeNull();
  expect(container.textContent).not.toContain("フォームを見てほしい場合は動画を添えてください。悩みだけでも申し込めます。");
});

it("フォーム上部に価格ボックス（動画添削（動画1本））を出さない", async () => {
  mocks.me = { review_open: true, birth_month: "1995-01", is_minor: false, guardian: null, push_devices: 0 };
  await render();
  expect(container.textContent).not.toContain("動画添削（動画1本）");
});

it("支払いのない環境では、招待コードの入力を出さず受け付けていない旨だけを出し、販売者の表記とリンクも出さない（本体 #1546）", async () => {
  mocks.me = { review_open: false, birth_month: "1995-01", is_minor: false, guardian: null, push_devices: 0 };
  await render();
  expect(container.querySelector("h1")).toBeNull();
  expect(container.textContent).not.toContain("フォーム添削や競技に関する悩み");
  expect(container.textContent).not.toContain("コーチを選んで、動画を送ります");
  expect(container.querySelector('[data-testid="review-closed"]')?.textContent).toBe("この環境では支払いを受け付けていないため、申し込めません。");
  expect(container.querySelector('input[aria-label="招待コード"]')).toBeNull();
  expect(container.querySelector("form")).toBeNull();
  expect(container.textContent).not.toContain("デモに参加する");
  expect(container.textContent).not.toContain("デモ版");
  expect(container.textContent).not.toContain("販売者:");
  expect(container.querySelector('a[href="/terms"], a[href="/legal/commerce"]')).toBeNull();
});

async function renderWithTickets(canPurchase: boolean) {
  mocks.me = { review_open: true, birth_month: "1995-01", is_minor: false, guardian: null, push_devices: 0 };
  mocks.api.mockImplementation(async (path: string) => {
    if (path === "/v1/me/coaching") return mocks.me;
    if (path.startsWith("/v1/coaching/nominees")) return { coaches: [] };
    if (path === "/v1/me/coaching/tickets") return { balance: { available: 2, reserved: 0 }, next_expiry: { expires_at: "2027-05-01T00:00:00Z", available: 2 }, can_purchase: canPurchase };
    if (path.startsWith("/v1/coaching/estimate")) return { price_yen: 1500, payments: true, due_at: "2026-11-06T00:00:00Z" };
    throw new Error(`unexpected ${path}`);
  });
  await render();
}

it("チケットを持っている人には、申込画面に残りの枚数といちばん早い有効期限を出し、チケット払いを選べる（本体 #569）", async () => {
  await renderWithTickets(false);
  expect(container.textContent).toContain("チケットの残り 2枚");
  expect(container.textContent).toContain("いちばん早い有効期限");
  // チケットの販売は終了した（本体 #1031）。購入画面への入口は置かず、保有状況の画面へだけ案内する。
  expect(container.querySelector('a[href="/me/coaching/tickets"]')?.textContent).toContain("チケット・クーポン");
  expect(container.querySelector('a[href^="/me/coaching/tickets?return_to"]')).toBeNull();
  expect(container.textContent).toContain("チケット（残り 2 枚）");
  expect(container.textContent).not.toContain("チケット（6枚）");
  expect(container.textContent).not.toContain("5,000円");
});

it("チケット残高があるときは単発とチケットの二択で、切り替えで内訳と未成年チェックが出し分けられる", async () => {
  await renderWithTickets(true);
  const payment = [...container.querySelectorAll("fieldset")].find((f) => f.querySelector("legend")?.textContent?.startsWith("お支払い"));
  const single = [...(payment?.querySelectorAll("button") ?? [])].find((b) => b.textContent?.startsWith("1,500円"))!;
  const tickets = [...(payment?.querySelectorAll("button") ?? [])].find((b) => b.textContent?.startsWith("チケット（残り"))!;
  expect(single.textContent).toBe("1,500円／回（税込）");
  expect(tickets.getAttribute("aria-pressed")).toBe("true");
  expect(single.getAttribute("aria-pressed")).toBe("false");
  expect(container.textContent).not.toContain("カード・Apple Pay・Google Pay");
  expect(container.querySelector('input[type="checkbox"]')).toBeNull();
  await act(async () => { single.click(); });
  expect(single.getAttribute("aria-pressed")).toBe("true");
  expect(tickets.getAttribute("aria-pressed")).toBe("false");
  expect(container.textContent).toContain("カード・Apple Pay・Google Pay");
  expect(container.querySelector('input[type="checkbox"]')).not.toBeNull();
  await act(async () => { tickets.click(); });
  expect(tickets.getAttribute("aria-pressed")).toBe("true");
  expect(container.textContent).not.toContain("カード・Apple Pay・Google Pay");
  expect(container.querySelector('input[type="checkbox"]')).toBeNull();
});

it("チケットがなく購入不可のときはチケットの選択肢が出ず、単発のみになる", async () => {
  mocks.me = { review_open: true, birth_month: "1995-01", is_minor: false, guardian: null, push_devices: 0 };
  await render();
  const payment = [...container.querySelectorAll("fieldset")].find((f) => f.querySelector("legend")?.textContent?.startsWith("お支払い"));
  const choices = [...(payment?.querySelectorAll("button") ?? [])].map((b) => b.textContent);
  expect(choices).toEqual(["1,500円／回（税込）"]);
  expect(payment?.querySelector("a")).toBeNull();
  expect(container.textContent).not.toContain("チケット（6枚）");
});

it("チケットの残りがあっても購入・確認の入口（購入画面）は出さない（本体 #1031）", async () => {
  await renderWithTickets(true);
  expect(container.textContent).not.toContain("チケットを購入・確認する");
  expect(container.querySelector('a[href^="/me/coaching/tickets?return_to"]')).toBeNull();
});

it("申込フォームの状態でも先頭の見出し（h1）を出さない（本体 #1255）", async () => {
  mocks.me = { review_open: true, birth_month: "1995-01", is_minor: false, guardian: null, push_devices: 0 };
  await render();
  expect(container.querySelector("form")).not.toBeNull();
  expect(container.querySelector("h1")).toBeNull();
  expect(container.textContent).not.toContain("フォーム添削や競技に関する悩み");
});

it("支払いのある環境（review_open）では申込みの画面を出す（本体 #569、#1546）", async () => {
  mocks.me = { review_open: true, birth_month: "1995-01", is_minor: false, guardian: null, push_devices: 0 };
  await render();
  expect(container.querySelector("form")).not.toBeNull();
  expect(container.querySelector('input[aria-label="招待コード"]')).toBeNull();
  expect(container.querySelector('[data-testid="review-closed"]')).toBeNull();
});

it("チケットがなければ、販売終了後はお支払い方法にチケットの購入の入口を出さない（本体 #1031 S3）", async () => {
  mocks.me = { review_open: true, birth_month: "1995-01", is_minor: false, guardian: null, push_devices: 0 };
  mocks.api.mockImplementation(async (path: string) => {
    if (path === "/v1/me/coaching") return mocks.me;
    if (path.startsWith("/v1/coaching/nominees")) return { coaches: [] };
    if (path === "/v1/me/coaching/tickets") return { balance: { available: 0, reserved: 0 }, can_purchase: false, sales_open: false, products: [] };
    if (path.startsWith("/v1/coaching/estimate")) return { price_yen: 1000, payments: true, due_at: "2026-11-06T00:00:00Z" };
    throw new Error(`unexpected ${path}`);
  });
  await render();
  const payment = paymentFieldset();
  const choices = [...(payment?.querySelectorAll("button") ?? [])].map((b) => b.textContent);
  expect(choices).toEqual(["1,000円／回（税込）"]);
  expect(payment?.querySelector("a")).toBeNull();
  expect(container.textContent).not.toContain("チケット（6枚）");
  expect(container.textContent).not.toContain("通常価格");
  expect(container.querySelector("s, del")).toBeNull();
});

it("動画は選択時にアップロードを始め、確認画面では進捗を出さず、依頼は確定まで作らない", async () => {
  window.history.replaceState(null, "", "/coaching/new?coach=c1");
  mocks.me = { review_open: true, birth_month: "1995-01", is_minor: false, guardian: null, push_devices: 0 };
  mocks.api.mockImplementation(async (path: string) => {
    if (path === "/v1/me/coaching") return mocks.me;
    if (path.startsWith("/v1/coaching/nominees")) return { coaches: [{ id: "c1", name: "テストコーチ", photo_url: "", events: ["100m"], years: 3, best_record: "", achievements: "", offer_items: ["スタート局面の詳しい分析"] }] };
    if (path === "/v1/me/coaching/tickets") return { balance: { available: 0, reserved: 0 }, can_purchase: false };
    if (path.startsWith("/v1/coaching/estimate")) return { price_yen: 500, payments: true, due_at: "2026-11-06T00:00:00Z" };
    if (path === "/v1/uploads/coaching-video") return { public_id: "vid1" };
    throw new Error(`unexpected ${path}`);
  });
  await render();
  await act(async () => {});
  expect(container.querySelector('a[href="/coaching"]')).toBeNull();
  const textarea = container.querySelector("textarea")!;
  async function enterQuestion(value: string) {
    await act(async () => {
      const setter = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!;
      setter.call(textarea, value);
      textarea.dispatchEvent(new Event("input", { bubbles: true }));
      fillSubject();
    });
  }
  await enterQuestion("こちらも見てください ｈｔｔｐｓ：／／example.com");
  const input = container.querySelector<HTMLInputElement>('input[type="file"]')!;
  const file = new File(["x"], "run.mp4", { type: "video/mp4" });
  Object.defineProperty(input, "files", { value: [file] });
  await act(async () => { input.dispatchEvent(new Event("change", { bubbles: true })); });
  await act(async () => {});
  await act(async () => container.querySelector<HTMLInputElement>('input[type="checkbox"]')!.click());
  const submit = container.querySelector<HTMLButtonElement>('button[type="submit"]')!;
  expect(submit.textContent).toBe("申込み内容を確認する");
  const contactMessage = "外部の連絡先（URL・メール・SNS IDなど）は送れません。";
  expect(container.textContent).not.toContain(contactMessage);
  await act(async () => { submit.form!.requestSubmit(); });
  expect(container.querySelector("[role=alert]")?.textContent).toBe(contactMessage);
  expect(textarea.getAttribute("aria-invalid")).toBe("true");
  expect(document.activeElement).toBe(textarea);
  expect(container.querySelector('section[aria-labelledby="purchase-confirm-heading"]')).toBeNull();
  expect(mocks.api.mock.calls.filter(([path]) => path === "/v1/uploads/coaching-video")).toHaveLength(1);
  expect(mocks.upload).toHaveBeenCalledTimes(1);
  expect(mocks.api.mock.calls.some(([path]) => path === "/v1/coaching/requests")).toBe(false);

  await enterQuestion("  後半に失速します。\n200mのラップは12.1 12.3です  ");
  expect(container.textContent).not.toContain(contactMessage);
  await act(async () => { submit.form!.requestSubmit(); });
  const confirm = container.querySelector('section[aria-labelledby="purchase-confirm-heading"]');
  expect(confirm?.textContent).toContain("スタンダード（動画1本・担当 テストコーチ）");
  expect(confirm?.textContent).toContain("500円（税込）");
  const confirmDts = [...confirm!.querySelectorAll("dt")];
  const rowValue = (label: string) => confirmDts.find((d) => d.textContent === label)!.nextElementSibling as HTMLElement;
  expect(confirmDts.slice(0, 7).map((d) => d.textContent)).toEqual(["内容", "得られるもの", "種目", "相談内容", "動画の中でどの選手か", "動画", "回答期限"]);
  // 「得られるもの」はコーチ詳細と同じ並びで出す（本体 #1086 W4）。追加項目は当面出さないため、コーチが持っていても固定4項目だけ（本体 #1234）。
  expect(rowValue("得られるもの").textContent).toBe("良い点、改善点、おすすめのドリル、コーチなら明日から何をするか");
  expect(rowValue("種目").textContent).toBe("100m");
  expect(rowValue("相談内容").textContent).toBe("後半に失速します。\n200mのラップは12.1 12.3です");
  expect(rowValue("動画").textContent).toBe("run.mp4（1 B）");
  expect(rowValue("相談内容").className).toContain("whitespace-pre-wrap");
  expect(confirmDts.filter((d) => (d.nextElementSibling as HTMLElement).className.includes("whitespace-pre-wrap")).length).toBe(1);
  expect(confirm?.textContent).toContain("カード・Apple Pay・Google Pay");
  expect(confirm?.textContent).toContain("決済を確認した依頼がコーチの対応中一覧に表示された時刻から48時間以内に回答が来ます（再提出時は再提出から48時間以内）");
  expect(confirm?.textContent).toContain("回答期限");
  expect(confirm?.textContent).not.toContain("返却期限");
  expect(confirm?.textContent).not.toContain("2026/11/06");
  expect(confirm?.querySelector('a[href="/legal/commerce"]')?.textContent).toBe("特定商取引法に基づく表記");
  expect(confirm?.textContent).toContain("回答が返った時に確定します");
  expect(confirm?.textContent).not.toContain("返却時に確定します");
  expect(confirm?.textContent).not.toContain("確定のタイミング");
  expect(confirm?.textContent).toContain("キャンセル・返金");
  expect(confirm?.textContent).toContain("期限までに返らない場合やコーチが返却した場合は、代金はかかりません（確定済みの場合は返金します）");
  expect(confirm?.textContent).not.toContain("確保を取り消すので代金はかかりません");
  expect(confirm?.textContent).not.toContain("決済が確定していない場合は仮押さえを取り消し（請求は確定しません）、確定している場合は返金します");
  expect(confirm?.textContent).toContain("回答返却後の返金は利用規約に定める場合に限ります");
  expect(confirm?.textContent).not.toContain("着手前に依頼画面でキャンセルした場合、期限までに添削が返らない場合、またはコーチが例外返却した場合は");
  expect(confirm?.textContent).not.toContain("運営者・コーチ都合で受けられなかった場合の返金は、利用規約第6条のとおりです。");
  // 動画は選択時にアップロード済みだが、依頼は確定を押すまで作らない。
  expect(mocks.upload).toHaveBeenCalledTimes(1);
  expect(mocks.api.mock.calls.some(([path]) => path === "/v1/coaching/requests")).toBe(false);
  expect([...confirm!.querySelectorAll("button")].map((b) => b.textContent)).toEqual(["確定してお支払いへ", "戻って直す"]);
});

const reviewCoach = (id: string) => ({ id, name: `コーチ${id}`, photo_url: "", events: ["100m"], years: 3, best_record: "", achievements: "" });

function mockReviewOpen(nominees: ReturnType<typeof reviewCoach>[]) {
  mocks.me = { review_open: true, birth_month: "1995-01", is_minor: false, guardian: null, push_devices: 0 };
  mocks.api.mockImplementation(async (path: string) => {
    if (path === "/v1/me/coaching") return mocks.me;
    if (path.startsWith("/v1/coaching/nominees")) return { coaches: nominees };
    if (path === "/v1/me/coaching/tickets") return { balance: { available: 0, reserved: 0 }, can_purchase: false };
    if (path.startsWith("/v1/coaching/estimate")) return { price_yen: 500, payments: true, due_at: "2026-11-06T00:00:00Z" };
    if (path === "/v1/uploads/coaching-video") return { public_id: "vid1" };
    if (path === "/v1/coaching/requests") return { id: "r1" };
    throw new Error(`unexpected ${path}`);
  });
}

it("?coach= で受付中のコーチを初期選択する（本体 #643）", async () => {
  window.history.replaceState(null, "", "/coaching/new?coach=c1");
  mockReviewOpen([reviewCoach("c9"), reviewCoach("c1")]);
  await render();
  await act(async () => {});
  expect(container.textContent).not.toContain("このコーチは現在、スタンダードを受け付けていません");
  expect(container.querySelector('a[href="/coaching"]')).toBeNull();
  expect(container.textContent).toContain("期限までに回答が届かなかった場合は、お支払いを取り消すか全額を返金します。割引クーポンは返還します。");
  expect(container.textContent).not.toContain("受付中のコーチには決済の確認後に依頼が届きます。");
  const textarea = container.querySelector("textarea")!;
  await act(async () => {
    const setter = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!;
    setter.call(textarea, "後半に失速します。");
    textarea.dispatchEvent(new Event("input", { bubbles: true }));
    fillSubject();
  });
  const input = container.querySelector<HTMLInputElement>('input[type="file"]')!;
  Object.defineProperty(input, "files", { value: [new File(["x"], "run.mp4", { type: "video/mp4" })] });
  await act(async () => { input.dispatchEvent(new Event("change", { bubbles: true })); });
  await act(async () => { container.querySelector<HTMLInputElement>('input[type="checkbox"]')!.click(); });
  expect(container.querySelector<HTMLButtonElement>('button[type="submit"]')!.disabled).toBe(false);
});

it("?coach= のコーチが受付中でない場合は枠なしの明示を出して送信できない（本体 #643）", async () => {
  window.history.replaceState(null, "", "/coaching/new?coach=c1");
  mockReviewOpen([reviewCoach("c9")]);
  await render();
  await act(async () => {});
  const note = container.querySelector('[role="note"]');
  expect(note?.textContent).toBe("このコーチは現在、スタンダードを受け付けていません");
  expect(note?.className).not.toMatch(/border|bg-/);
  expect(container.querySelector('a[href="/coaching"]')).not.toBeNull();
  expect(container.querySelector("form")).not.toBeNull();
  const submit = container.querySelector<HTMLButtonElement>('button[type="submit"]')!;
  expect(submit.disabled).toBe(true);
  const textarea = container.querySelector("textarea")!;
  await act(async () => {
    const setter = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!;
    setter.call(textarea, "後半に失速します。");
    textarea.dispatchEvent(new Event("input", { bubbles: true }));
    fillSubject();
  });
  await act(async () => { submit.form!.requestSubmit(); });
  expect(container.textContent).toContain("コーチを選んでください。");
  expect(container.querySelector('section[aria-labelledby="purchase-confirm-heading"]')).toBeNull();
});

it("coach 指定なしの場合はコーチ一覧リンクを出し、送信時は既存のバリデーションで止まる（本体 #643）", async () => {
  mockReviewOpen([reviewCoach("c9")]);
  await render();
  await act(async () => {});
  expect(container.querySelector('[role="note"]')).toBeNull();
  expect(container.querySelector('a[href="/coaching"]')).not.toBeNull();
  const textarea = container.querySelector("textarea")!;
  await act(async () => {
    const setter = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!;
    setter.call(textarea, "後半に失速します。");
    textarea.dispatchEvent(new Event("input", { bubbles: true }));
    fillSubject();
  });
  const submit = container.querySelector<HTMLButtonElement>('button[type="submit"]')!;
  await act(async () => { submit.form!.requestSubmit(); });
  expect(container.textContent).toContain("コーチを選んでください。");
  expect(container.querySelector('section[aria-labelledby="purchase-confirm-heading"]')).toBeNull();
});

// 本体 #1178 T1：差し戻し（内容確認）の見通しを相談内容欄の直下・選手情報の上に常時出す。コーチの指定の有無で消えない。
it.each([["?coach=c1", "c1"], ["", "c9"]])("T1: 内容確認の案内文を相談内容欄の直下に常時出す（%s）", async (query, coachID) => {
  window.history.replaceState(null, "", `/coaching/new${query}`);
  mockReviewOpen([reviewCoach(coachID)]);
  await render();
  await act(async () => {});
  const notice = container.querySelector('[data-testid="review-info-request-notice"]');
  expect(notice?.textContent).toBe("動画や相談内容だけでは分からない点がある場合、コーチから内容確認の質問が届くことがあります。届いたら24時間以内に答えると、その内容で添削が進みます。期限を過ぎると依頼は終了します。");
  expect(notice?.getAttribute("role")).toBeNull();
  expect(notice?.className).not.toMatch(/red|amber/);
  const form = container.querySelector("form")!;
  const info = [...form.querySelectorAll("fieldset")].find((f) => f.querySelector("legend")?.textContent === "選手情報（任意）")!;
  expectAfter(notice, form.querySelector("#review-question"));
  expectAfter(info, notice);
  expect(notice!.closest("div")!.contains(form.querySelector("#review-question"))).toBe(true);
});

it("受付中コーチ引き継ぎ時は種目チップを押しても選択が残る", async () => {
  window.history.replaceState(null, "", "/coaching/new?coach=c1");
  mockReviewOpen([reviewCoach("c9"), reviewCoach("c1")]);
  await render();
  await act(async () => {});
  const eventChip = [...container.querySelectorAll("button")].find((b) => b.textContent === "100m")!;
  await act(async () => { eventChip.click(); });
  await act(async () => {});
  expect(eventChip.getAttribute("aria-pressed")).toBe("true");
  expect(container.querySelector('[role="note"]')).toBeNull();
  expect(container.querySelector('a[href="/coaching"]')).toBeNull();
});

// 本体 #1035：申込で受け付ける種目は 100m／200m／400m。
// nominees は申込種目を担当するコーチだけを返す（API の ListReviewNominees と同じ条件）。
const sprintCoach = (id: string, events: string[]) => ({ ...reviewCoach(id), events });
function mockReviewByEvent(coaches: ReturnType<typeof reviewCoach>[]) {
  mocks.me = { review_open: true, birth_month: "1995-01", is_minor: false, guardian: null, push_devices: 0 };
  mocks.api.mockImplementation(async (path: string) => {
    if (path === "/v1/me/coaching") return mocks.me;
    if (path.startsWith("/v1/coaching/nominees")) {
      const event = new URLSearchParams(path.split("?")[1]).get("event") ?? "";
      return { coaches: coaches.filter((c) => c.events.includes(event)) };
    }
    if (path === "/v1/me/coaching/tickets") return { balance: { available: 0, reserved: 0 }, can_purchase: false };
    if (path.startsWith("/v1/coaching/estimate")) return { price_yen: 1000, payments: true, due_at: "2026-11-06T00:00:00Z" };
    if (path === "/v1/uploads/coaching-video") return { public_id: "pre1" };
    if (path === "/v1/coaching/requests") return { id: "r1" };
    throw new Error(`unexpected ${path}`);
  });
}
const eventChips = () => [...(([...container.querySelectorAll("fieldset")].find((f) => f.querySelector("legend")?.textContent === "種目"))?.querySelectorAll("button") ?? [])];
const eventChip = (label: string) => eventChips().find((b) => b.textContent === label)!;
const apiPaths = () => mocks.api.mock.calls.map(([path]) => String(path));

it("W1: 種目チップは 100m／200m／400m の3つがこの順で出て、初期選択は100m（本体 #1035）", async () => {
  mockReviewByEvent([sprintCoach("c1", ["100m", "200m", "400m"])]);
  await render();
  await act(async () => {});
  expect(eventChips().map((b) => b.textContent)).toEqual(["100m", "200m", "400m"]);
  expect(eventChips().map((b) => b.getAttribute("aria-pressed"))).toEqual(["true", "false", "false"]);
  expect(apiPaths()).toContain("/v1/coaching/nominees?event=100m");
  expect(apiPaths().some((p) => p.startsWith("/v1/coaching/estimate") && p.includes("event=100m"))).toBe(true);
});

it("W2: 200m・400m のチップを押すと選択が移り、その種目で候補と返却目安を取り直す（本体 #1035）", async () => {
  mockReviewByEvent([sprintCoach("c1", ["100m", "200m", "400m"])]);
  await render();
  await act(async () => {});
  for (const label of ["200m", "400m"]) {
    mocks.api.mockClear();
    await act(async () => { eventChip(label).click(); });
    await act(async () => {});
    expect(eventChips().filter((b) => b.getAttribute("aria-pressed") === "true").map((b) => b.textContent)).toEqual([label]);
    expect(apiPaths()).toContain(`/v1/coaching/nominees?event=${label}`);
    expect(apiPaths().some((p) => p.startsWith("/v1/coaching/estimate") && p.includes(`event=${label}`))).toBe(true);
  }
});

it("W3: 200m を選んで最終確認へ進むと「種目」行が200mになり、送る依頼の event も 200m（本体 #1035）", async () => {
  window.history.replaceState(null, "", "/coaching/new?coach=c1");
  mockReviewByEvent([sprintCoach("c1", ["100m", "200m", "400m"])]);
  await render();
  await act(async () => {});
  expect(eventChip("100m").getAttribute("aria-pressed")).toBe("true");
  await act(async () => { eventChip("200m").click(); });
  await act(async () => {});
  expect(eventChip("200m").getAttribute("aria-pressed")).toBe("true");
  expect(container.querySelector('[role="note"]')).toBeNull();
  const textarea = container.querySelector("textarea")!;
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(textarea, "後半に失速します。");
    textarea.dispatchEvent(new Event("input", { bubbles: true }));
    fillSubject();
  });
  // 申込の動画は必須（#1036）なので、動画を1本選んでから確認画面へ進む。
  await pickVideo(new File(["x"], "run.mp4", { type: "video/mp4" }));
  await act(async () => container.querySelector<HTMLInputElement>('input[type="checkbox"]')!.click());
  await act(async () => container.querySelector("form")!.requestSubmit());
  await act(async () => {});
  const confirm = container.querySelector('section[aria-labelledby="purchase-confirm-heading"]')!;
  const dt = [...confirm.querySelectorAll("dt")].find((d) => d.textContent === "種目")!;
  expect(dt.nextElementSibling?.textContent).toBe("200m");
  await act(async () => { [...confirm.querySelectorAll("button")].find((b) => b.textContent === "確定してお支払いへ")!.click(); });
  await act(async () => {});
  const posted = mocks.api.mock.calls.find(([path]) => path === "/v1/coaching/requests") as unknown as [string, { body: string }];
  expect(JSON.parse(posted[1].body)).toMatchObject({ event: "200m", requested_coach_id: "c1", video_public_id: "pre1" });
});

it("W4: ?coach= のコーチの担当が200m・400mなら、そのコーチを初期選択し、初期の種目は200m（本体 #1035）", async () => {
  window.history.replaceState(null, "", "/coaching/new?coach=c2");
  mockReviewByEvent([sprintCoach("c1", ["100m"]), sprintCoach("c2", ["200m", "400m"])]);
  await render();
  await act(async () => {});
  for (const label of ["100m", "200m", "400m"]) expect(apiPaths()).toContain(`/v1/coaching/nominees?event=${label}`);
  expect(eventChips().filter((b) => b.getAttribute("aria-pressed") === "true").map((b) => b.textContent)).toEqual(["200m"]);
  expect(container.querySelector('[role="note"]')).toBeNull();
  expect(container.querySelector('a[href="/coaching"]')).toBeNull();
  // 担当外の100mに切り替えると、受け付けていない注意が出る（従来の種目切替時の整合）。
  await act(async () => { eventChip("100m").click(); });
  await act(async () => {});
  expect(container.querySelector('[role="note"]')?.textContent).toBe("このコーチは現在、スタンダードを受け付けていません");
});

it("48時間お知らせは新文言で枠なしに、お支払い方法の下に出て、旧文言は入力画面に出ない（本体 #841）", async () => {
  mockReviewOpen([reviewCoach("c9")]);
  await render();
  await act(async () => {});
  const notice = paragraphExactly("決済を確認した依頼がコーチの対応中一覧に表示された時刻から48時間以内に回答が来ます（再提出時は再提出から48時間以内）。");
  expect(notice).not.toBeUndefined();
  expect(notice?.className).not.toMatch(/border|bg-/);
  expectAfter(notice, paymentFieldset());
  expect(container.textContent).not.toContain("依頼がコーチの対応中一覧に表示されてから24時間以内に返却します。");
});

it("コーチ引き継ぎ時は返金注記が単独の文で枠なしに、48時間お知らせの下に出る（本体 #841）", async () => {
  window.history.replaceState(null, "", "/coaching/new?coach=c1");
  mockReviewOpen([reviewCoach("c9"), reviewCoach("c1")]);
  await render();
  await act(async () => {});
  const note = [...container.querySelectorAll("p")].find((p) => p.textContent?.includes("期限までに回答が届かなかった場合は"));
  expect(note?.textContent).toBe("期限までに回答が届かなかった場合は、お支払いを取り消すか全額を返金します。割引クーポンは返還します。");
  expect(note?.className).not.toMatch(/border|bg-/);
  expect(container.textContent).not.toContain("受付中のコーチには決済の確認後に依頼が届きます。");
  expectAfter(note, paymentFieldset());
  expectAfter(note, paragraphExactly("決済を確認した依頼がコーチの対応中一覧に表示された時刻から48時間以内に回答が来ます（再提出時は再提出から48時間以内）。"));
});

it("カード払いでは「カード・Apple Pay・Google Pay」→24時間→返金注記→未成年チェックの順に並ぶ（本体 #841）", async () => {
  window.history.replaceState(null, "", "/coaching/new?coach=c1");
  mocks.me = { review_open: true, birth_month: "1995-01", is_minor: false, guardian: null, push_devices: 0 };
  mocks.api.mockImplementation(async (path: string) => {
    if (path === "/v1/me/coaching") return mocks.me;
    if (path.startsWith("/v1/coaching/nominees")) return { coaches: [reviewCoach("c1")] };
    if (path === "/v1/me/coaching/tickets") return { balance: { available: 0, reserved: 0 }, can_purchase: true };
    if (path.startsWith("/v1/coaching/estimate")) return { price_yen: 500, payments: true, due_at: "2026-11-06T00:00:00Z" };
    throw new Error(`unexpected ${path}`);
  });
  await render();
  await act(async () => {});
  const card = paragraphExactly("カード・Apple Pay・Google Pay");
  const hours = paragraphExactly("決済を確認した依頼がコーチの対応中一覧に表示された時刻から48時間以内に回答が来ます（再提出時は再提出から48時間以内）。");
  const refund = paragraphExactly("期限までに回答が届かなかった場合は、お支払いを取り消すか全額を返金します。割引クーポンは返還します。");
  const declaration = container.querySelector<HTMLInputElement>('input[type="checkbox"]')?.closest("label");
  expect(paymentFieldset()?.contains(card!)).toBe(true);
  expectAfter(hours, card);
  expectAfter(refund, hours);
  expectAfter(declaration, refund);
});

it("チケット払いを選んでも48時間お知らせと返金注記はお支払い方法の下に出る（本体 #841）", async () => {
  window.history.replaceState(null, "", "/coaching/new?coach=c1");
  mocks.me = { review_open: true, birth_month: "1995-01", is_minor: false, guardian: null, push_devices: 0 };
  mocks.api.mockImplementation(async (path: string) => {
    if (path === "/v1/me/coaching") return mocks.me;
    if (path.startsWith("/v1/coaching/nominees")) return { coaches: [reviewCoach("c1")] };
    if (path === "/v1/me/coaching/tickets") return { balance: { available: 2, reserved: 0 }, next_expiry: { expires_at: "2027-05-01T00:00:00Z", available: 2 }, can_purchase: true };
    if (path.startsWith("/v1/coaching/estimate")) return { price_yen: 500, payments: true, due_at: "2026-11-06T00:00:00Z" };
    throw new Error(`unexpected ${path}`);
  });
  await render();
  await act(async () => {});
  const tickets = [...(paymentFieldset()?.querySelectorAll("button") ?? [])].find((b) => b.textContent?.startsWith("チケット（残り"))!;
  expect(tickets.getAttribute("aria-pressed")).toBe("true");
  expect(container.textContent).not.toContain("カード・Apple Pay・Google Pay");
  expectAfter(paragraphExactly("決済を確認した依頼がコーチの対応中一覧に表示された時刻から48時間以内に回答が来ます（再提出時は再提出から48時間以内）。"), paymentFieldset());
  expectAfter(paragraphExactly("期限までに回答が届かなかった場合は、お支払いを取り消すか全額を返金します。割引クーポンは返還します。"), paymentFieldset());
});

it("英語表示では残した2文が英訳で出て、削除した3文の英訳は出ない（本体 #841）", async () => {
  installEnglish(en);
  setActiveLocale("en");
  window.history.replaceState(null, "", "/coaching/new?coach=c1");
  mocks.me = { review_open: true, birth_month: "1995-01", is_minor: false, guardian: null, push_devices: 0 };
  mocks.api.mockImplementation(async (path: string) => {
    if (path === "/v1/me/coaching") return mocks.me;
    if (path.startsWith("/v1/coaching/nominees")) return { coaches: [reviewCoach("c1")] };
    if (path === "/v1/me/coaching/tickets") return { balance: { available: 0, reserved: 0 }, can_purchase: true };
    if (path.startsWith("/v1/coaching/estimate")) return { price_yen: 500, payments: true, due_at: "2026-11-06T00:00:00Z" };
    throw new Error(`unexpected ${path}`);
  });
  await render();
  await act(async () => {});
  const text = container.textContent ?? "";
  expect(paragraphExactly("You'll get a reply within 48 hours from when your paid request appears in the coach's queue (within 48 hours of resubmission if you resubmit).")).toBeTruthy();
  expect(paragraphExactly("If feedback doesn't arrive by the deadline, we'll void or fully refund your payment, or return your discount coupon.")).toBeTruthy();
  expect(text).not.toContain("Attach a video if you would like form feedback");
  expect(text).not.toContain("per review (");
  expect(text).not.toContain("Paid in advance as a set of");
  expect(text).not.toContain("An available coach receives the request");
});

it("チケット払いで確認画面へ進み、確定で use_tickets: true を送る", async () => {
  window.history.replaceState(null, "", "/coaching/new?coach=c1");
  mocks.me = { review_open: true, birth_month: "1995-01", is_minor: false, guardian: null, push_devices: 0 };
  mocks.api.mockImplementation(async (path: string) => {
    if (path === "/v1/me/coaching") return mocks.me;
    if (path.startsWith("/v1/coaching/nominees")) return { coaches: [{ id: "c1", name: "テストコーチ", photo_url: "", events: ["100m"], years: 3, best_record: "", achievements: "" }] };
    if (path === "/v1/me/coaching/tickets") return { balance: { available: 2, reserved: 0 }, next_expiry: { expires_at: "2027-05-01T00:00:00Z", available: 2 }, can_purchase: true };
    if (path.startsWith("/v1/coaching/estimate")) return { price_yen: 500, payments: true, due_at: "2026-11-06T00:00:00Z" };
    if (path.startsWith("/v1/uploads/coaching-video")) return { public_id: "vid1" };
    if (path === "/v1/coaching/requests") return { id: "r1" };
    throw new Error(`unexpected ${path}`);
  });
  await render();
  await act(async () => {});
  const tickets = [...container.querySelectorAll("button")].find((b) => b.textContent?.startsWith("チケット（残り"))!;
  expect(tickets.getAttribute("aria-pressed")).toBe("true");
  const textarea = container.querySelector("textarea")!;
  await act(async () => {
    const setter = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!;
    setter.call(textarea, "後半に失速します。");
    textarea.dispatchEvent(new Event("input", { bubbles: true }));
    fillSubject();
  });
  const input = container.querySelector<HTMLInputElement>('input[type="file"]')!;
  const file = new File(["x"], "run.mp4", { type: "video/mp4" });
  Object.defineProperty(input, "files", { value: [file] });
  await act(async () => { input.dispatchEvent(new Event("change", { bubbles: true })); });
  await act(async () => {});
  const submit = container.querySelector<HTMLButtonElement>('button[type="submit"]')!;
  expect(submit.disabled).toBe(false);
  await act(async () => { submit.form!.requestSubmit(); });
  const confirm = container.querySelector('section[aria-labelledby="purchase-confirm-heading"]');
  expect(confirm?.textContent).toContain("確定してチケット1枚で送る");
  const confirmButton = [...confirm!.querySelectorAll("button")].find((b) => b.textContent === "確定してチケット1枚で送る")!;
  await act(async () => { confirmButton.click(); });
  await act(async () => {});
  const posted = mocks.api.mock.calls.find(([path]) => path === "/v1/coaching/requests");
  expect(posted).not.toBeUndefined();
  const body = JSON.parse(String((posted as unknown as [string, { body: string }])[1].body));
  expect(body.use_tickets).toBe(true);
  expect(body.method).toBe("tickets");
  expect(body.requested_coach_id).toBe("c1");
  expect(mocks.api.mock.calls.filter(([path]) => path === "/v1/uploads/coaching-video")).toHaveLength(1);
  expect(mocks.upload).toHaveBeenCalledTimes(1);
  expect(mocks.router.push).toHaveBeenCalledWith("/coaching/requests/r1");
});

it("未ログインならフォームを描画せず、coach 指定を保持してログインへ誘導する", async () => {
  window.history.replaceState(null, "", "/coaching/new?coach=c1");
  mocks.auth.session = null;
  mocks.auth.token = null;
  await render();
  expect(mocks.router.replace).toHaveBeenCalledWith("/login?next=%2Fcoaching%2Fnew%3Fcoach%3Dc1");
  expect(container.querySelector("form")).toBeNull();
  expect(mocks.api).not.toHaveBeenCalled();
});

it("認証判定中は読み込み表示だけを出し、未ログインと分かってからログインへ誘導する", async () => {
  window.history.replaceState(null, "", "/coaching/new?coach=c1&pay=coupon");
  mocks.auth.session = null;
  mocks.auth.token = null;
  mocks.auth.loading = true;
  await render();
  expect(mocks.router.replace).not.toHaveBeenCalled();
  expect(container.querySelector("form")).toBeNull();
  expect(container.querySelector('[role="status"][aria-busy="true"]')?.textContent).toContain("読み込み中...");
  expect(mocks.api).not.toHaveBeenCalled();

  mocks.auth.loading = false;
  await render();
  expect(mocks.router.replace).toHaveBeenCalledWith("/login?next=%2Fcoaching%2Fnew%3Fcoach%3Dc1%26pay%3Dcoupon");
  expect(container.querySelector("form")).toBeNull();
  expect(mocks.api).not.toHaveBeenCalled();
});

it("ログイン済みで入力しても端末に下書きを保存しない", async () => {
  mocks.me = { review_open: true, birth_month: "1995-01", is_minor: false, guardian: null, push_devices: 0 };
  await render();
  const input = container.querySelector<HTMLInputElement>('input[name="subject_description"]')!;
  const description = "3レーン、青いユニフォーム";
  await act(async () => fillSubject(description));
  expect(input.value).toBe(description);
  const storageKeys = Array.from({ length: localStorage.length }, (_, i) => localStorage.key(i));
  expect(storageKeys.some((key) => key?.startsWith("review-request-draft:"))).toBe(false);
});

async function renderTicketConfirm(nextExpiry: { expires_at: string; available: number } | null) {
  window.history.replaceState(null, "", "/coaching/new?coach=c1");
  mocks.me = { review_open: true, birth_month: "1995-01", is_minor: false, guardian: null, push_devices: 0 };
  mocks.api.mockImplementation(async (path: string) => {
    if (path === "/v1/me/coaching") return mocks.me;
    if (path.startsWith("/v1/coaching/nominees")) return { coaches: [reviewCoach("c1")] };
    if (path === "/v1/me/coaching/tickets") return { balance: { available: 2, reserved: 0 }, next_expiry: nextExpiry, can_purchase: false };
    if (path.startsWith("/v1/coaching/estimate")) return { price_yen: 500, payments: true, due_at: "2026-11-06T00:00:00Z" };
    if (path === "/v1/uploads/coaching-video") return { public_id: "vid1" };
    throw new Error(`unexpected ${path}`);
  });
  await render();
  await act(async () => {});
  const textarea = container.querySelector("textarea")!;
  await act(async () => {
    const setter = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!;
    setter.call(textarea, "後半に失速します。200mのラップは12.1 12.3です");
    textarea.dispatchEvent(new Event("input", { bubbles: true }));
    fillSubject();
  });
  const input = container.querySelector<HTMLInputElement>('input[type="file"]')!;
  Object.defineProperty(input, "files", { value: [new File(["x"], "run.mp4", { type: "video/mp4" })] });
  await act(async () => { input.dispatchEvent(new Event("change", { bubbles: true })); });
  await act(async () => {});
  const submit = container.querySelector<HTMLButtonElement>('button[type="submit"]')!;
  expect(submit.textContent).toBe("申込み内容を確認する");
  await act(async () => { submit.form!.requestSubmit(); });
  const confirm = container.querySelector('section[aria-labelledby="purchase-confirm-heading"]');
  expect(confirm).not.toBeNull();
  return confirm!;
}

it("チケット版の確認は4項目で、有効期限はお支払い行の中に出る", async () => {
  const confirm = await renderTicketConfirm({ expires_at: "2027-05-01T00:00:00Z", available: 2 });
  expect([...confirm.querySelectorAll("dt")].map((d) => d.textContent)).toEqual([
    "内容",
    "得られるもの",
    "種目",
    "相談内容",
    "動画の中でどの選手か",
    "動画",
    "回答期限",
    "お支払い",
    "キャンセル・チケットの戻り",
  ]);
  expect(confirm.textContent).toContain("スタンダード（動画1本・担当 コーチc1）");
  expect(confirm.textContent).toContain("決済を確認した依頼がコーチの対応中一覧に表示された時刻から48時間以内に回答が来ます（再提出時は再提出から48時間以内）");
  expect(confirm.textContent).toContain("有効期限");
  expect(confirm.textContent).toContain("2027");
  expect(confirm.textContent).toContain("追加の支払いなし");
  expect(confirm.textContent).toContain("送信時に1枚を確保し、返却時に使います");
  expect(confirm.textContent).toContain("着手前はキャンセルでき、その場合は1枚戻ります");
  expect(confirm.textContent).toContain("着手後はキャンセルできません");
  expect(confirm.textContent).not.toContain("使うチケットの有効期限");
  expect(confirm.textContent).not.toContain("確定のタイミング");
  expect(confirm.textContent).not.toContain("戻る場合");
  expect(confirm.textContent).not.toContain("依頼がコーチの対応中一覧に表示されてから");
  expect(confirm.textContent).not.toContain("着手前に依頼画面でキャンセルした場合、期限までに添削が返らない場合、またはコーチが例外返却した場合は");
  expect([...confirm.querySelectorAll("button")].map((b) => b.textContent)).toEqual(["確定してチケット1枚で送る", "戻って直す"]);
});

it("チケット版の利用規約第6条は項目ではなく小さい文字の注記で出る", async () => {
  const confirm = await renderTicketConfirm({ expires_at: "2027-05-01T00:00:00Z", available: 2 });
  const note = [...confirm.querySelectorAll("p")].find((p) => p.textContent?.includes("利用規約第6条のとおりです"));
  expect(note?.textContent).toBe("運営者・コーチ都合で受けられなかった場合の返金は、利用規約第6条のとおりです。");
  expect(note?.className).toContain("text-xs");
  expect(note?.tagName).toBe("P");
});

it("チケット版の確認で戻って直すと送信せず入力に戻る", async () => {
  const confirm = await renderTicketConfirm({ expires_at: "2027-05-01T00:00:00Z", available: 2 });
  await act(async () => { [...confirm.querySelectorAll("button")].find((b) => b.textContent === "戻って直す")!.click(); });
  expect(container.querySelector('section[aria-labelledby="purchase-confirm-heading"]')).toBeNull();
  expect(container.querySelector("form")).not.toBeNull();
  expect(mocks.upload).toHaveBeenCalledTimes(1);
  expect(mocks.api.mock.calls.some(([path]) => path === "/v1/coaching/requests")).toBe(false);
});

it("有効期限のないチケットはお支払い行に期限なしと出る", async () => {
  const confirm = await renderTicketConfirm(null);
  expect(confirm.textContent).toContain("チケット1枚（有効期限 期限なし（以前に購入した分）・追加の支払いなし）");
});

// 本体 #687：コーチ詳細の入口（?pay=）と、チケットの内訳（通常／無料）の選択。
const normalExpiry = "2027-05-20T00:00:00Z";
const rewardExpiry = "2027-04-01T00:00:00Z";
function kindSummary(normal: number, reward: number) {
  return {
    balance: { available: normal + reward, reserved: 0 },
    next_expiry: normal + reward ? { expires_at: reward ? rewardExpiry : normalExpiry, available: 1 } : null,
    balance_by_kind: {
      normal: { available: normal, next_expires_at: normal ? normalExpiry : null },
      reward: { available: reward, next_expires_at: reward ? rewardExpiry : null },
    },
    can_purchase: true,
  };
}
async function renderKinds(search: string, normal: number, reward: number) {
  window.history.replaceState(null, "", `/coaching/new?coach=c1${search}`);
  mocks.me = { review_open: true, birth_month: "1995-01", is_minor: false, guardian: null, push_devices: 0 };
  mocks.api.mockImplementation(async (path: string) => {
    if (path === "/v1/me/coaching") return mocks.me;
    if (path.startsWith("/v1/coaching/nominees")) return { coaches: [reviewCoach("c1")] };
    if (path === "/v1/me/coaching/tickets") return kindSummary(normal, reward);
    if (path.startsWith("/v1/coaching/estimate")) return { price_yen: 500, payments: true, due_at: "2026-11-06T00:00:00Z" };
    if (path.startsWith("/v1/uploads/coaching-video")) return { public_id: "vid1" };
    if (path === "/v1/coaching/requests") return { id: "r1" };
    throw new Error(`unexpected ${path}`);
  });
  await render();
  await act(async () => {});
}
const button = (prefix: string) => [...container.querySelectorAll("button")].find((b) => b.textContent?.startsWith(prefix));
const pressed = (prefix: string) => button(prefix)?.getAttribute("aria-pressed");
async function fillAndConfirm() {
  const textarea = container.querySelector("textarea")!;
  await act(async () => {
    const setter = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!;
    setter.call(textarea, "後半に失速します。");
    textarea.dispatchEvent(new Event("input", { bubbles: true }));
    fillSubject();
  });
  const input = container.querySelector<HTMLInputElement>('input[type="file"]')!;
  Object.defineProperty(input, "files", { value: [new File(["x"], "run.mp4", { type: "video/mp4" })] });
  await act(async () => { input.dispatchEvent(new Event("change", { bubbles: true })); });
  await act(async () => {});
  await act(async () => { container.querySelector<HTMLButtonElement>('button[type="submit"]')!.form!.requestSubmit(); });
  return container.querySelector('section[aria-labelledby="purchase-confirm-heading"]')!;
}
async function postedBody(confirm: Element, label: string) {
  await act(async () => { [...confirm.querySelectorAll("button")].find((b) => b.textContent === label)!.click(); });
  await act(async () => {});
  const posted = mocks.api.mock.calls.find(([path]) => path === "/v1/coaching/requests");
  return JSON.parse(String((posted as unknown as [string, { body: string }])[1].body));
}

it("入口の指定がなければチケットを選び、内訳は両方あれば無料チケット。内訳は常に出る", async () => {
  await renderKinds("", 2, 1);
  expect(pressed("チケット（残り")).toBe("true");
  expect(button("通常チケット（残り 2 枚）")?.disabled).toBe(false);
  expect(pressed("通常チケット")).toBe("false");
  const free = button("無料チケット（残り 1 枚・いちばん早い有効期限 ")!;
  expect(free.getAttribute("aria-pressed")).toBe("true");
  expect(free.textContent).toContain("2027");
  expect(container.textContent).toContain("スタンダード1件はチケット1枚です。");
  // 単発に切り替えると内訳は出ない。
  await act(async () => { button("500円")!.click(); });
  expect(button("通常チケット")).toBeUndefined();
});

it("片方だけ持っていれば、その側を初期選択する", async () => {
  await renderKinds("", 2, 0);
  expect(pressed("チケット（残り")).toBe("true");
  expect(pressed("通常チケット")).toBe("true");
  const free = button("無料チケット")!;
  expect(free.textContent).toBe("無料チケット（残り 0 枚）");
  expect(free.disabled).toBe(true);
});

it("?pay=card は単発、?pay=normal は通常チケット、?pay=reward は無料チケットを初期選択する", async () => {
  await renderKinds("&pay=card", 2, 1);
  expect(pressed("500円")).toBe("true");
  expect(pressed("チケット（残り")).toBe("false");
  await act(async () => root.unmount());
  root = createRoot(container);
  await renderKinds("&pay=normal", 2, 1);
  expect(pressed("チケット（残り")).toBe("true");
  expect(pressed("通常チケット")).toBe("true");
  expect(pressed("無料チケット")).toBe("false");
  await act(async () => root.unmount());
  root = createRoot(container);
  await renderKinds("&pay=reward", 2, 1);
  expect(pressed("チケット（残り")).toBe("true");
  expect(pressed("無料チケット")).toBe("true");
});

it("指定の種別が使えなくなっていたら使える側に直し、どちらもなければ単発にする", async () => {
  await renderKinds("&pay=reward", 2, 0);
  expect(pressed("チケット（残り")).toBe("true");
  expect(pressed("通常チケット")).toBe("true");
  expect(button("無料チケット")?.disabled).toBe(true);
  await act(async () => root.unmount());
  root = createRoot(container);
  await renderKinds("&pay=normal", 0, 0);
  expect(pressed("500円")).toBe("true");
  expect(button("通常チケット")).toBeUndefined();
});

it("無料チケットの確認は無料チケット1枚と特典の期限を出し、ticket_kind: reward を送る", async () => {
  await renderKinds("&pay=reward", 2, 1);
  const confirm = await fillAndConfirm();
  expect([...confirm.querySelectorAll("dt")].map((d) => d.textContent)).toEqual([
    "内容", "得られるもの", "種目", "相談内容", "動画の中でどの選手か", "動画", "回答期限", "お支払い", "使うチケットの有効期限", "キャンセル・チケットの戻り",
  ]);
  expect(confirm.textContent).toContain("無料チケット1枚（このあとのお支払いはありません）");
  const dd = [...confirm.querySelectorAll("dt")].find((d) => d.textContent === "使うチケットの有効期限")!.nextElementSibling!;
  expect(dd.textContent).toContain("2027/04/01");
  const body = await postedBody(confirm, "確定して無料チケット1枚で送る");
  expect(body.method).toBe("tickets");
  expect(body.use_tickets).toBe(true);
  expect(body.ticket_kind).toBe("reward");
});

it("通常チケットの確認は通常ロットの最速期限を出し、ticket_kind: normal を送る", async () => {
  await renderKinds("&pay=normal", 2, 1);
  const confirm = await fillAndConfirm();
  expect([...confirm.querySelectorAll("dt")].map((d) => d.textContent)).toEqual([
    "内容", "得られるもの", "種目", "相談内容", "動画の中でどの選手か", "動画", "回答期限", "お支払い", "キャンセル・チケットの戻り",
  ]);
  // 全体の最速（無料チケットの 4/1）ではなく、通常ロットの中の最速（5/20）。
  expect(confirm.textContent).toContain("2027/05/20");
  expect(confirm.textContent).not.toContain("2027/04/01");
  const body = await postedBody(confirm, "確定してチケット1枚で送る");
  expect(body.ticket_kind).toBe("normal");
});


// 動画は必須（#1036）なので、動画を付けたうえで相談内容の必須を確かめる。
it.each([true])("相談内容を必須にして申込を送る（動画あり=%s）", async (hasVideo) => {
  window.history.replaceState(null, "", "/coaching/new?coach=c1");
  mockReviewOpen([reviewCoach("c1")]);
  const mockRead = mocks.api.getMockImplementation()!;
  mocks.api.mockImplementation(async (path: string, options?: unknown) => {
    if (path === "/v1/uploads/coaching-video") return { public_id: "vid1" };
    if (path === "/v1/coaching/requests") return { id: "r1" };
    return mockRead(path, options);
  });
  await render();
  expect(container.textContent).toContain("動画（60秒まで）");
  expect(container.textContent).not.toContain("動画（任意・");
  expect(container.textContent).not.toContain("悩みだけでも申し込めます。");

  if (hasVideo) {
    const input = container.querySelector<HTMLInputElement>('input[type="file"]')!;
    Object.defineProperty(input, "files", { value: [new File(["x"], "run.mp4", { type: "video/mp4" })] });
    await act(async () => input.dispatchEvent(new Event("change", { bubbles: true })));
  }
  await act(async () => container.querySelector<HTMLInputElement>('input[type="checkbox"]')!.click());
  const form = container.querySelector("form")!;
  const textarea = form.querySelector("textarea")!;
  expect(form.checkValidity()).toBe(false);
  await act(async () => form.requestSubmit());
  expect(container.querySelector('section[aria-labelledby="purchase-confirm-heading"]')).toBeNull();
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(textarea, "大会前の練習について相談したいです");
    textarea.dispatchEvent(new Event("input", { bubbles: true }));
    fillSubject();
  });
  await act(async () => form.requestSubmit());
  const confirm = container.querySelector('section[aria-labelledby="purchase-confirm-heading"]')!;
  expect(confirm.textContent).toContain(hasVideo ? "スタンダード（動画1本・担当 コーチc1）" : "スタンダード（悩みのみ・担当 コーチc1）");
  const videoDd = [...confirm.querySelectorAll("dt")].find((d) => d.textContent === "動画")!.nextElementSibling!;
  expect(videoDd.textContent).toBe(hasVideo ? "run.mp4（1 B）" : "なし");
  await act(async () => confirm.querySelector("button")!.click());
  const paths = mocks.api.mock.calls.map(([path]) => path);
  expect(paths.includes("/v1/uploads/coaching-video")).toBe(hasVideo);
  const request = mocks.api.mock.calls.find(([path]) => path === "/v1/coaching/requests")!;
  const body = JSON.parse(request[1].body);
  expect(body.question).toBe("大会前の練習について相談したいです");
  expect(body.video_public_id).toBe(hasVideo ? "vid1" : undefined);
  expect(mocks.router.push).toHaveBeenCalledWith("/coaching/requests/r1");
});

// 送信ボタンが押せない理由の表示（本体 #870）。ボタンの条件自体は変えない。
it("コーチ未選択では理由を表示し、コーチを選ぶと消える", async () => {
  mockReviewOpen([reviewCoach("c1")]);
  await render();
  await act(async () => {});
  const coachReason = paragraphExactly("コーチを選んでください。");
  expect(coachReason).toBeTruthy();
  // 理由の領域は注記トーン（text-xs）。
  expect(coachReason?.parentElement?.className).toContain("text-xs");
  expect(container.querySelector<HTMLButtonElement>('button[type="submit"]')!.disabled).toBe(true);
  // コーチを選ぶ（?coach= で開き直す）。
  await act(async () => root.unmount());
  root = createRoot(container);
  window.history.replaceState(null, "", "/coaching/new?coach=c1");
  mockReviewOpen([reviewCoach("c1")]);
  await render();
  await act(async () => {});
  expect(paragraphExactly("コーチを選んでください。")).toBeFalsy();
});

// 本体 #1033: ボタン下の未成年の理由文は出さない。チェックボックスと送信可否は従来どおり。
const minorReason = "未成年の方は、保護者の同意のチェックが必要です。";

it("未成年宣言が必要で未チェックでは未成年固有の理由文は出さず汎用の同意・宣言理由だけ出し、ボタンは無効のまま。チェックすると有効になる", async () => {
  window.history.replaceState(null, "", "/coaching/new?coach=c1");
  mockReviewOpen([reviewCoach("c1")]);
  await render();
  await act(async () => {});
  const box = container.querySelector<HTMLInputElement>('input[type="checkbox"]')!;
  expect(box).not.toBeNull();
  expect(box.closest("label")?.textContent).toBe("保護者に許可をもらいました");
  expect(box.checked).toBe(false);
  const submit = container.querySelector<HTMLButtonElement>('button[type="submit"]')!;
  expect(submit.disabled).toBe(true);
  expect(paragraphExactly("コーチを選んでください。")).toBeFalsy();
  expect(paragraphExactly(minorReason)).toBeFalsy();
  expect(container.textContent).not.toContain(minorReason);
  expect(submit.nextElementSibling?.getAttribute("role")).toBe("status");
  expect(paragraphExactly("上の同意・宣言にチェックを入れてください。")).toBeTruthy();
  await act(async () => { box.click(); });
  expect(container.querySelector<HTMLButtonElement>('button[type="submit"]')!.disabled).toBe(false);
  expect(container.textContent).not.toContain(minorReason);
});

it("コーチ未選択かつ宣言未チェックのとき、確認ボタンの直下にはコーチと同意・宣言の理由が出る", async () => {
  mockReviewOpen([reviewCoach("c1")]);
  await render();
  await act(async () => {});
  const coachReason = paragraphExactly("コーチを選んでください。");
  expect(coachReason).toBeTruthy();
  expect(container.querySelector('input[type="checkbox"]')).not.toBeNull();
  expect(paragraphExactly(minorReason)).toBeFalsy();
  expect(container.textContent).not.toContain(minorReason);
  const submit = container.querySelector<HTMLButtonElement>('button[type="submit"]')!;
  expect(submit.disabled).toBe(true);
  // 理由の領域は1つで、確認ボタンの直後にあり、中身はコーチと同意・宣言の理由。
  const region = submit.nextElementSibling;
  expect(region?.getAttribute("role")).toBe("status");
  expect(region?.contains(coachReason!)).toBe(true);
  expect(region?.contains(paragraphExactly("上の同意・宣言にチェックを入れてください。")!)).toBe(true);
  expect(region?.querySelectorAll("p").length).toBe(2);
});

it("条件が全てそろうと理由が表示されず、確認ボタンが有効になる", async () => {
  window.history.replaceState(null, "", "/coaching/new?coach=c1");
  mockReviewOpen([reviewCoach("c1")]);
  await render();
  await act(async () => {});
  await act(async () => { container.querySelector<HTMLInputElement>('input[type="checkbox"]')!.click(); });
  expect(container.querySelector<HTMLButtonElement>('button[type="submit"]')!.disabled).toBe(false);
  expect(paragraphExactly("コーチを選んでください。")).toBeFalsy();
  expect(paragraphExactly(minorReason)).toBeFalsy();
});

it("英語表示でも未成年の理由文は出ず、支払いのピルは既存訳で出る", async () => {
  installEnglish(en);
  setActiveLocale("en");
  window.history.replaceState(null, "", "/coaching/new?coach=c1");
  mockReviewOpen([reviewCoach("c1")]);
  await render();
  await act(async () => {});
  expect(container.querySelector<HTMLButtonElement>('button[type="submit"]')!.disabled).toBe(true);
  expect(container.textContent).not.toContain("Minors must check the parental consent box.");
  expect(container.textContent).not.toContain("Single ");
  expect(container.textContent).toMatch(/\/ review/);
});

// ---- 本体 #917 の置き換え（#1115）: 選択時アップロード、結果再利用、確定後の待ち表示 ----

const signPath = "/v1/uploads/coaching-video";
const signCalls = () => mocks.api.mock.calls.filter(([path]) => path === signPath).length;
const confirmSection = () => container.querySelector('section[aria-labelledby="purchase-confirm-heading"]');
const pendingStatus = () => confirmSection()?.querySelector('[role="status"]');

// 申込みの画面を開いて、相談内容（と動画）を入れ、最終確認を開く。
// sign は署名の取得の応答、request は /v1/coaching/requests の応答を返す。
// 申込の動画は必須（#1036）なので、既定で動画を1本選んでから確認画面を開く。
async function openReviewConfirm({ tickets = false, usd = false, video = new File(["x"], "run.mp4", { type: "video/mp4" }) as File | null, sign = async () => ({ public_id: "pre1" }) as unknown, request = async () => ({ id: "r1" }) as unknown }) {
  window.history.replaceState(null, "", "/coaching/new?coach=c1");
  mocks.me = { review_open: true, birth_month: "1995-01", is_minor: false, guardian: null, push_devices: 0 };
  mocks.api.mockImplementation(async (path: string) => {
    if (path === "/v1/me/coaching") return mocks.me;
    if (path === "/v1/me/residence" && usd) return { country: "US", state: "KY" };
    if (path === "/v1/coaching/us-tax-quote" && usd) return {
      currency: "USD", state: "KY", purchasable: true,
      price_cents: 5000, coupon_cents: 0, tax_cents: 300, total_cents: 5300, rate_bps: 600,
    };
    if (path.startsWith("/v1/coaching/nominees")) {
      const coach = reviewCoach("c1");
      return { coaches: [usd ? { ...coach, prices: { standard: { US: { available: true, currency: "USD", amount_minor: 5000 } } } } : coach] };
    }
    if (path === "/v1/me/coaching/tickets") return tickets
      ? { balance: { available: 2, reserved: 0 }, next_expiry: { expires_at: "2027-05-01T00:00:00Z", available: 2 }, can_purchase: true }
      : { balance: { available: 0, reserved: 0 }, can_purchase: false };
    if (path.startsWith("/v1/coaching/estimate")) return { price_yen: 1500, payments: true, due_at: "2026-11-06T00:00:00Z" };
    if (path === signPath) return sign();
    if (path === "/v1/coaching/requests") return request();
    throw new Error(`unexpected ${path}`);
  });
  await render();
  await act(async () => {});
  const textarea = container.querySelector("textarea")!;
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(textarea, "後半に失速します。");
    textarea.dispatchEvent(new Event("input", { bubbles: true }));
    fillSubject();
  });
  if (video) await pickVideo(video);
  if (!tickets && !usd) await act(async () => container.querySelector<HTMLInputElement>('input[type="checkbox"]')!.click());
  await act(async () => container.querySelector("form")!.requestSubmit());
  await act(async () => {});
  expect(confirmSection()).not.toBeNull();
}

async function pickVideo(video: File) {
  const input = container.querySelector<HTMLInputElement>('input[type="file"]')!;
  Object.defineProperty(input, "files", { value: [video], configurable: true });
  await act(async () => input.dispatchEvent(new Event("change", { bubbles: true })));
  await act(async () => {});
}

async function pressConfirm() {
  await act(async () => confirmSection()!.querySelector("button")!.click());
  await act(async () => {});
}

it("A4: カード払いの確定後は「お支払い画面へ移動しています」とストップウォッチを出し、紹介コードの確認中から出る", async () => {
  await openReviewConfirm({ request: () => new Promise(() => {}) });
  expect(pendingStatus()).toBeFalsy();
  await pressConfirm();
  expect(pendingStatus()?.textContent).toBe("お支払い画面へ移動しています");
  expect(pendingStatus()?.querySelector("svg.screen-loader-watch")).not.toBeNull();
  expect([...confirmSection()!.querySelectorAll("button")].map((b) => b.disabled)).toEqual([true, true]);
});

it("A4: チケットで送る確定後は既定の「処理しています」を出す", async () => {
  await openReviewConfirm({ tickets: true, request: () => new Promise(() => {}) });
  expect(confirmSection()!.querySelector("button")!.textContent).toBe("確定してチケット1枚で送る");
  await pressConfirm();
  expect(pendingStatus()?.textContent).toBe("処理しています");
  expect(pendingStatus()?.querySelector("svg.screen-loader-watch")).not.toBeNull();
});

it("A4: 送れなかったときは待ち表示が消えてエラー文が出る（二重送信の防止は従来どおり）", async () => {
  let fail: (err: Error) => void = () => {};
  await openReviewConfirm({ request: () => new Promise((_, reject) => { fail = reject; }) });
  await pressConfirm();
  expect(pendingStatus()?.textContent).toBe("お支払い画面へ移動しています");
  // 待っているあいだにもう一度押しても、申込みは1回しか送らない。
  await act(async () => confirmSection()!.querySelector("button")!.click());
  expect(mocks.api.mock.calls.filter(([path]) => path === "/v1/coaching/requests")).toHaveLength(1);
  await act(async () => fail(new Error("送信に失敗しました")));
  await act(async () => {});
  expect(container.querySelector('[role="status"] svg.screen-loader-watch')).toBeNull();
  expect(container.textContent).not.toContain("お支払い画面へ移動しています");
  expect(container.textContent).toContain("送信に失敗しました");
});

it.each([
  ["invalid", "この紹介コードは使えません。空欄のまま購入できます。"],
  ["counted", "この紹介コードの紹介者には、あなたの購入がすでに数えられています。空欄のまま購入できます。"],
] as const)("紹介コードチェックが %s のときはロックを解放し、空欄で再確定できる（本体 #1120 T1・T2）", async (result, warning) => {
  await openReviewConfirm({});
  const baseApi = mocks.api.getMockImplementation()!;
  mocks.api.mockImplementation(async (path: string, options?: unknown) => {
    if (path === "/v1/coaching/referrals/check") return { valid: false, already_counted: result === "counted" };
    return baseApi(path, options);
  });
  const referralInput = confirmSection()!.querySelector<HTMLInputElement>('input[type="text"]')!;
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(referralInput, "BAD-ID");
    referralInput.dispatchEvent(new Event("input", { bubbles: true }));
  });
  await pressConfirm();
  expect(mocks.api.mock.calls.filter(([path, options]) => path === "/v1/coaching/requests" && (options as { method?: string })?.method === "POST")).toHaveLength(0);
  expect(referralInput.value).toBe("");
  expect(confirmSection()?.textContent).toContain(warning);
  expect(confirmSection()?.querySelector('[role="status"][aria-busy="true"]')).toBeNull();
  expect(referralInput.disabled).toBe(false);
  expect([...confirmSection()!.querySelectorAll("button")].map((button) => button.disabled)).toEqual([false, false]);

  await pressConfirm();
  expect(mocks.api.mock.calls.filter(([path, options]) => path === "/v1/coaching/requests" && (options as { method?: string })?.method === "POST")).toHaveLength(1);
  expect(mocks.router.push).toHaveBeenCalledWith("/coaching/requests/r1");
});

it("有効な紹介コードはそのまま申込に含め、通常どおり遷移する（本体 #1120 T5）", async () => {
  await openReviewConfirm({});
  const baseApi = mocks.api.getMockImplementation()!;
  mocks.api.mockImplementation(async (path: string, options?: unknown) => {
    if (path === "/v1/coaching/referrals/check") return { valid: true };
    return baseApi(path, options);
  });
  const referralInput = confirmSection()!.querySelector<HTMLInputElement>('input[type="text"]')!;
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(referralInput, "GOOD-ID");
    referralInput.dispatchEvent(new Event("input", { bubbles: true }));
  });
  await pressConfirm();
  const post = mocks.api.mock.calls.find(([path, options]) => path === "/v1/coaching/requests" && (options as { method?: string })?.method === "POST")!;
  expect(JSON.parse(post[1].body).referral_code).toBe("GOOD-ID");
  expect(mocks.router.push).toHaveBeenCalledWith("/coaching/requests/r1");
});

it("紹介コードチェックの通信失敗は catch でロックを解放し、フォームに戻す（本体 #1120 T5）", async () => {
  await openReviewConfirm({});
  const baseApi = mocks.api.getMockImplementation()!;
  mocks.api.mockImplementation(async (path: string, options?: unknown) => {
    if (path === "/v1/coaching/referrals/check") throw new Error("紹介コードの確認に失敗しました");
    return baseApi(path, options);
  });
  const referralInput = confirmSection()!.querySelector<HTMLInputElement>('input[type="text"]')!;
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(referralInput, "GOOD-ID");
    referralInput.dispatchEvent(new Event("input", { bubbles: true }));
  });
  await pressConfirm();
  expect(mocks.api.mock.calls.filter(([path, options]) => path === "/v1/coaching/requests" && (options as { method?: string })?.method === "POST")).toHaveLength(0);
  expect(confirmSection()).toBeNull();
  expect(container.textContent).toContain("紹介コードの確認に失敗しました");
  expect(container.querySelector<HTMLButtonElement>('button[type="submit"]')!.disabled).toBe(false);
});

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason?: unknown) => void;
  const promise = new Promise<T>((res, rej) => { resolve = res; reject = rej; });
  return { promise, resolve, reject };
}

it("T1: 動画を選ぶと確定前に署名取得とアップロードを開始し、動画欄の直後に進捗を出す", async () => {
  window.history.replaceState(null, "", "/coaching/new?coach=c1");
  mockReviewOpen([reviewCoach("c1")]);
  await render();
  await act(async () => {});
  const pending = deferred<{ public_id: string }>();
  mocks.upload.mockReturnValueOnce(pending.promise);
  const video = new File(["x"], "run.mp4", { type: "video/mp4" });
  await pickVideo(video);
  expect(signCalls()).toBe(1);
  expect(mocks.upload).toHaveBeenCalledTimes(1);
  expect(mocks.upload.mock.calls[0][0]).toBe(video);
  expect(mocks.api.mock.calls.some(([path]) => path === "/v1/coaching/requests")).toBe(false);
  const progress = container.querySelector('[role="progressbar"]');
  expect(progress).not.toBeNull();
  expect(progress?.getAttribute("aria-label")).toBe("動画を読み込んでいます");
  expect(container.textContent).not.toContain("動画を送っています");
  expectAfter(progress, container.querySelector('input[type="file"]')?.closest("label"));
  expectAfter(container.querySelector("#review-question"), progress);
  await act(async () => pending.resolve({ public_id: "vid1" }));
});

it("T2: アップロード完了後に確定しても署名・アップロードを再実行せず、保持した payload で申し込む", async () => {
  const video = new File(["x"], "run.mp4", { type: "video/mp4" });
  await openReviewConfirm({ video });
  expect(signCalls()).toBe(1);
  expect(mocks.upload).toHaveBeenCalledTimes(1);
  expect(mocks.api.mock.calls.some(([path]) => path === "/v1/coaching/requests")).toBe(false);
  await pressConfirm();
  expect(signCalls()).toBe(1);
  expect(mocks.upload).toHaveBeenCalledTimes(1);
  expect(mocks.upload.mock.calls[0][0]).toBe(video);
  expect(mocks.upload.mock.calls[0][1]).toEqual({ public_id: "pre1" });
  const body = JSON.parse(mocks.api.mock.calls.find(([path]) => path === "/v1/coaching/requests")![1].body);
  expect(body.video_public_id).toBe("pre1");
  expect(mocks.router.push).toHaveBeenCalledWith("/coaching/requests/r1");
});

it("T3: アップロード進行中に確定すると完了を待ち、二重アップロードせずに申し込む", async () => {
  const pending = deferred<{ public_id: string }>();
  mocks.upload.mockReturnValueOnce(pending.promise);
  await openReviewConfirm({ video: new File(["x"], "run.mp4", { type: "video/mp4" }) });
  await pressConfirm();
  expect(mocks.upload).toHaveBeenCalledTimes(1);
  expect(mocks.api.mock.calls.some(([path]) => path === "/v1/coaching/requests")).toBe(false);
  await act(async () => pending.resolve({ public_id: "pre1" }));
  expect(mocks.upload).toHaveBeenCalledTimes(1);
  expect(mocks.api.mock.calls.filter(([path]) => path === "/v1/coaching/requests")).toHaveLength(1);
});

it("T4: 動画を選び直すと古いアップロードを abort し、新しい payload だけで申し込む", async () => {
  const first = deferred<{ public_id: string }>();
  let signCount = 0;
  let firstSignal: AbortSignal | undefined;
  mocks.upload.mockImplementationOnce((_file: File, _signed: unknown, _token: unknown, _onProgress: unknown, signal?: AbortSignal) => {
    firstSignal = signal;
    return first.promise;
  });
  await openReviewConfirm({
    video: new File(["x"], "first.mp4", { type: "video/mp4" }),
    sign: async () => ({ public_id: `sig${++signCount}` }),
  });
  await act(async () => [...confirmSection()!.querySelectorAll("button")].find((b) => b.textContent === "戻って直す")!.click());
  const second = new File(["y"], "second.mp4", { type: "video/mp4" });
  await pickVideo(second);
  expect(firstSignal?.aborted).toBe(true);
  expect(signCalls()).toBe(2);
  expect(mocks.upload).toHaveBeenCalledTimes(2);
  await act(async () => first.resolve({ public_id: "pre1" }));
  await act(async () => container.querySelector("form")!.requestSubmit());
  await act(async () => {});
  await pressConfirm();
  expect(mocks.upload).toHaveBeenCalledTimes(2);
  expect(mocks.upload.mock.calls[1][0]).toBe(second);
  expect(mocks.upload.mock.calls[1][1]).toEqual({ public_id: "sig2" });
  const body = JSON.parse(mocks.api.mock.calls.find(([path]) => path === "/v1/coaching/requests")![1].body);
  expect(body.video_public_id).toBe("sig2");
});

it("T5: バックグラウンドの失敗をフォーム側に知らせ、確定時には一度だけ再試行する", async () => {
  window.history.replaceState(null, "", "/coaching/new?coach=c1");
  mockReviewOpen([reviewCoach("c1")]);
  await render();
  await act(async () => {});
  mocks.upload.mockRejectedValueOnce(new Error("アップロードに失敗しました"));
  await pickVideo(new File(["x"], "run.mp4", { type: "video/mp4" }));
  expect(container.querySelector("form")).not.toBeNull();
  expect(container.textContent).toContain("アップロードに失敗しました");
  expect(mocks.api.mock.calls.some(([path]) => path === "/v1/coaching/requests")).toBe(false);
  const textarea = container.querySelector("textarea")!;
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(textarea, "後半に失速します。");
    textarea.dispatchEvent(new Event("input", { bubbles: true }));
    fillSubject();
  });
  await act(async () => container.querySelector<HTMLInputElement>('input[type="checkbox"]')!.click());
  await act(async () => container.querySelector("form")!.requestSubmit());
  await act(async () => {});
  await pressConfirm();
  expect(signCalls()).toBe(2);
  expect(mocks.upload).toHaveBeenCalledTimes(2);
  expect(mocks.api.mock.calls.filter(([path]) => path === "/v1/coaching/requests")).toHaveLength(1);
  expect(mocks.router.push).toHaveBeenCalledWith("/coaching/requests/r1");
});

it("同じ File を再選択しても進行中・完了済みのアップロードは重複しない", async () => {
  window.history.replaceState(null, "", "/coaching/new?coach=c1");
  mockReviewOpen([reviewCoach("c1")]);
  await render();
  const video = new File(["x"], "run.mp4", { type: "video/mp4" });
  await pickVideo(video);
  await pickVideo(video);
  expect(signCalls()).toBe(1);
  expect(mocks.upload).toHaveBeenCalledTimes(1);
});

it("動画の選択を解除すると進行中のアップロードを abort し、結果を破棄する", async () => {
  window.history.replaceState(null, "", "/coaching/new?coach=c1");
  mockReviewOpen([reviewCoach("c1")]);
  await render();
  let signal: AbortSignal | undefined;
  mocks.upload.mockImplementationOnce((_file: File, _signed: unknown, _token: unknown, _onProgress: unknown, value?: AbortSignal) => {
    signal = value;
    return new Promise(() => {});
  });
  await pickVideo(new File(["x"], "run.mp4", { type: "video/mp4" }));
  const input = container.querySelector<HTMLInputElement>('input[type="file"]')!;
  Object.defineProperty(input, "files", { value: [], configurable: true });
  await act(async () => input.dispatchEvent(new Event("change", { bubbles: true })));
  expect(signal?.aborted).toBe(true);
  expect(signCalls()).toBe(1);
  expect(mocks.upload).toHaveBeenCalledTimes(1);
  expect(container.querySelector('[role="progressbar"]')).toBeNull();
});

it("T10: 入力フォームは種目→動画→動画の中でどの選手か→相談内容→選手情報→支払い方法の順で、本数欄はない", async () => {
  mockReviewOpen([reviewCoach("c1")]);
  await render();
  const form = container.querySelector("form")!;
  const eventFieldset = [...form.querySelectorAll("fieldset")].find((f) => f.querySelector("legend")?.textContent === "種目")!;
  const video = form.querySelector('input[type="file"]')?.closest("label");
  const question = form.querySelector("#review-question");
  const athleteInfo = [...form.querySelectorAll("fieldset")].find((f) => f.querySelector("legend")?.textContent === "選手情報（任意）")!;
  // 「動画の中でどの選手か」（必須・本体 #1175）は動画の直後・相談内容の前で、「選手情報（任意）」の外に置く。
  const subject = form.querySelector('input[name="subject_description"]');
  expect(athleteInfo.contains(subject)).toBe(false);
  expectAfter(video, eventFieldset);
  expectAfter(subject, video);
  expectAfter(question, subject);
  expectAfter(athleteInfo, question);
  expectAfter(paymentFieldset(), athleteInfo);
  expect(form.textContent).not.toContain("本数");
});

it("T15: 離脱すると入力は消え、再訪後は通常どおり動画を選んで申込できる", async () => {
  window.history.replaceState(null, "", "/coaching/new?coach=c1");
  mockReviewOpen([reviewCoach("c1")]);
  await render();
  await pickVideo(new File(["x"], "first.mp4", { type: "video/mp4" }));
  await act(async () => root.unmount());
  root = createRoot(container);
  mocks.api.mockClear();
  mocks.upload.mockClear();
  mockReviewOpen([reviewCoach("c1")]);
  await render();
  await act(async () => {});
  expect(container.querySelector<HTMLTextAreaElement>("textarea")?.value).toBe("");
  expect(container.querySelector<HTMLInputElement>('input[type="file"]')?.files?.length).toBe(0);
  await pickVideo(new File(["y"], "second.mp4", { type: "video/mp4" }));
  const textarea = container.querySelector("textarea")!;
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(textarea, "後半に失速します。");
    textarea.dispatchEvent(new Event("input", { bubbles: true }));
    fillSubject();
  });
  await act(async () => container.querySelector<HTMLInputElement>('input[type="checkbox"]')!.click());
  await act(async () => container.querySelector("form")!.requestSubmit());
  await act(async () => {});
  await pressConfirm();
  expect(signCalls()).toBe(1);
  expect(mocks.upload).toHaveBeenCalledTimes(1);
  expect(mocks.api.mock.calls.filter(([path]) => path === "/v1/coaching/requests")).toHaveLength(1);
});

it("T16: 100MB 超は選択時点で弾き、署名・アップロードを開始しない", async () => {
  await renderCoupons("", 0);
  const large = new File(["x"], "large.mp4", { type: "video/mp4" });
  Object.defineProperty(large, "size", { value: 100 * 1024 * 1024 + 1 });
  await pickVideo(large);
  expect(container.textContent).toContain("100MB以内の動画にしてください");
  expect(signCalls()).toBe(0);
  expect(mocks.upload).not.toHaveBeenCalled();
  await pickVideo(new File(["x"], "run.mp4", { type: "video/mp4" }));
  expect(signCalls()).toBe(1);
  expect(mocks.upload).toHaveBeenCalledTimes(1);
});

it("T17: 画面を離れると進行中のアップロードを abort する", async () => {
  window.history.replaceState(null, "", "/coaching/new?coach=c1");
  mockReviewOpen([reviewCoach("c1")]);
  await render();
  let signal: AbortSignal | undefined;
  mocks.upload.mockImplementationOnce((_file: File, _signed: unknown, _token: unknown, _onProgress: unknown, value?: AbortSignal) => {
    signal = value;
    return new Promise(() => {});
  });
  await pickVideo(new File(["x"], "run.mp4", { type: "video/mp4" }));
  expect(signal).toBeDefined();
  await act(async () => root.unmount());
  expect(signal?.aborted).toBe(true);
  root = createRoot(container);
});

it("T18: アップロード完了だけでは申込を作れず、相談内容未入力なら確認へ進めない", async () => {
  window.history.replaceState(null, "", "/coaching/new?coach=c1");
  mockReviewOpen([reviewCoach("c1")]);
  await render();
  await pickVideo(new File(["x"], "run.mp4", { type: "video/mp4" }));
  expect(mocks.upload).toHaveBeenCalledTimes(1);
  expect(mocks.api.mock.calls.some(([path]) => path === "/v1/coaching/requests")).toBe(false);
  await act(async () => container.querySelector("form")!.requestSubmit());
  expect(confirmSection()).toBeNull();
  expect(mocks.api.mock.calls.some(([path]) => path === "/v1/coaching/requests")).toBe(false);
});

it("完了済みの動画は50分を過ぎても署名を取り直さず、資産参照を再利用する", async () => {
  const now = vi.spyOn(Date, "now");
  const start = Date.UTC(2026, 10, 18, 0, 0, 0);
  now.mockReturnValue(start);
  try {
    await openReviewConfirm({ video: new File(["x"], "run.mp4", { type: "video/mp4" }) });
    now.mockReturnValue(start + 50 * 60 * 1000);
    await pressConfirm();
    expect(signCalls()).toBe(1);
    expect(mocks.upload).toHaveBeenCalledTimes(1);
    expect(mocks.upload.mock.calls[0][1]).toEqual({ public_id: "pre1" });
  } finally {
    now.mockRestore();
  }
});

it("署名と違う public_id で上がったら申込を作らず、エラーを出す", async () => {
  mocks.upload.mockImplementation(async () => ({ public_id: "other" }));
  await openReviewConfirm({ video: new File(["x"], "run.mp4", { type: "video/mp4" }) });
  await pressConfirm();
  expect(mocks.api.mock.calls.some(([path]) => path === "/v1/coaching/requests")).toBe(false);
  expect(container.textContent).toContain("アップロードに失敗しました");
});

// W3（#1036）: 申込の動画は必須。動画を選ばないと確認画面へ進まず、署名も申込も送らない。カード・チケット・クーポンのどれでも同じ。
it.each([
  ["カード", "", 0, 0, "8,000円"],
  ["チケット", "", 0, 2, "チケット（残り"],
  ["クーポン", "&pay=coupon", 1, 0, "¥1,000クーポン"],
] as const)("W3: 動画未選択では確認画面へ進まず「動画を選んでください」を出す（%s）", async (_label, search, coupons, tickets, chip) => {
  await renderCoupons(search, coupons, tickets);
  expect(pressed(chip)).toBe("true");
  const declaration = container.querySelector<HTMLInputElement>('input[type="checkbox"]');
  if (declaration && !declaration.checked) await act(async () => declaration.click());
  const textarea = container.querySelector("textarea")!;
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(textarea, "後半に失速します。");
    textarea.dispatchEvent(new Event("input", { bubbles: true }));
    fillSubject();
  });
  await act(async () => container.querySelector("form")!.requestSubmit());
  await act(async () => {});
  expect(confirmSection()).toBeNull();
  expect(container.textContent).toContain("動画を選んでください");
  expect(mocks.api.mock.calls.some(([path]) => String(path).startsWith("/v1/uploads/coaching-video"))).toBe(false);
  expect(mocks.api.mock.calls.some(([path]) => path === "/v1/coaching/requests")).toBe(false);
  // 動画を選べば従来どおり確認画面へ進める。
  await pickVideo(new File(["x"], "run.mp4", { type: "video/mp4" }));
  await act(async () => container.querySelector("form")!.requestSubmit());
  await act(async () => {});
  expect(confirmSection()).not.toBeNull();
  expect(container.textContent).not.toContain("動画を選んでください");
});

it("#959: 動画送信・取り込み・保存からStripe遷移まで確認画面は待ちオーバーレイだけを出す", async () => {
  let progress!: (value: { loaded: number; total: number; percent: number }) => void;
  let finishUpload!: (value: { public_id: string }) => void;
  let finishRequest!: (value: { id: string; checkout_url: string }) => void;
  const assign = vi.fn();
  try {
    mocks.upload.mockImplementation((_file: File, _signed: unknown, _token: unknown, onProgress: typeof progress) => {
      progress = onProgress;
      return new Promise((resolve) => { finishUpload = resolve; });
    });
    await openReviewConfirm({
      video: new File(["1234567890"], "run.mp4", { type: "video/mp4" }),
      request: () => new Promise((resolve) => { finishRequest = resolve; }),
    });
    vi.stubGlobal("location", { ...window.location, assign });
    await pressConfirm();
    const expectOverlayOnly = () => {
      expect(pendingStatus()?.textContent).toBe("お支払い画面へ移動しています");
      expect(container.querySelector('[role="progressbar"]')).toBeNull();
      for (const text of ["動画を送っています", "動画を読み込んでいます", "取り込み中", "投稿を保存しています"]) expect(container.textContent).not.toContain(text);
      // ファイル名は既存の申込み内容の行だけ。進捗カードには出さない。
      expect([...container.querySelectorAll("p")].some((p) => p.textContent === "run.mp4")).toBe(false);
    };
    expectOverlayOnly();
    await act(async () => progress({ loaded: 5, total: 10, percent: 50 }));
    expectOverlayOnly();
    await act(async () => progress({ loaded: 10, total: 10, percent: 100 }));
    expectOverlayOnly();
    await act(async () => finishUpload({ public_id: "pre1" }));
    expectOverlayOnly();
    expect(signCalls()).toBe(1);
    expect(mocks.upload).toHaveBeenCalledTimes(1);
    const body = JSON.parse(mocks.api.mock.calls.find(([path]) => path === "/v1/coaching/requests")![1].body);
    expect(body.video_public_id).toBe("pre1");
    await act(async () => finishRequest({ id: "r1", checkout_url: "https://checkout.stripe.com/test" }));
    expect(assign).toHaveBeenCalledWith("https://checkout.stripe.com/test");
    expectOverlayOnly();
  } finally { vi.unstubAllGlobals(); }
});

// 本体 #1013 補足 B4: 申込フォームに任意の選手情報欄が出て、入力した項目だけが確認画面の行と送信内容に入る。
// 未入力の項目は確認行に出ず、送信内容では null。
// 本体 #1201 T1・T2・T3：並びは「自己ベスト／風速／目標タイム／意識していること」。「PB（自己ベスト）」表記と
// 「その時の体のコンディション」の欄は無く、送信内容に body_condition キーを含めない。
it.each([true, false])("B4: 選手情報の任意4欄を確認画面と送信内容に渡す（入力あり=%s）", async (filled) => {
  window.history.replaceState(null, "", "/coaching/new?coach=c1");
  mockReviewOpen([reviewCoach("c1")]);
  const mockRead = mocks.api.getMockImplementation()!;
  mocks.api.mockImplementation(async (path: string, options?: unknown) => {
    if (path.startsWith("/v1/uploads/coaching-video")) return { public_id: "vid1" };
    if (path === "/v1/coaching/requests") return { id: "r1" };
    return mockRead(path, options);
  });
  await render();
  const form = container.querySelector("form")!;
  const info = [...form.querySelectorAll("fieldset")].find((f) => f.querySelector("legend")?.textContent === "選手情報（任意）")!;
  // 本体 #1201：「意識していること」（補助文つき）は最後尾に移っても補助文が付いたまま。
  expect([...info.querySelectorAll("label > span")].map((s) => s.textContent)).toEqual(["自己ベスト", "風速", "目標タイム", "意識していること", "いま意識して取り組んでいること"]);
  expect(info.textContent).not.toContain("PB");
  expect(info.textContent).not.toContain("コンディション");
  expect(info.querySelector('[name="body_condition"]')).toBeNull();
  // 相談内容の下に置く。
  expectAfter(info, form.querySelector("#review-question"));
  const inputs = [...info.querySelectorAll<HTMLInputElement | HTMLTextAreaElement>("input, textarea")];
  expect(inputs.map((i) => i.name)).toEqual(["pb", "wind_speed", "goal_time", "focus_note"]);
  expect(inputs.map((i) => i.tagName)).toEqual(["INPUT", "INPUT", "INPUT", "TEXTAREA"]);
  expect(inputs.map((i) => i.required)).toEqual([false, false, false, false]);
  expect(inputs.map((i) => i.maxLength)).toEqual([100, 50, 100, 300]);
  expect(inputs[0].getAttribute("placeholder")).toBe("例：11秒20（2025年）");
  expect(inputs[3].getAttribute("placeholder")).toBe("例：接地で地面を押すこと");
  const setValue = async (el: HTMLInputElement | HTMLTextAreaElement, value: string) => {
    await act(async () => {
      const proto = el instanceof HTMLTextAreaElement ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
      Object.getOwnPropertyDescriptor(proto, "value")!.set!.call(el, value);
      el.dispatchEvent(new Event("input", { bubbles: true }));
    });
  };
  await setValue(form.querySelector("textarea")!, "大会前の練習について相談したいです");
  await setValue(form.querySelector<HTMLInputElement>('input[name="subject_description"]')!, "3レーン、青いユニフォーム");
  if (filled) {
    await setValue(inputs[0], "11秒20（2025年）");
    await setValue(inputs[1], "+1.2");
    await setValue(inputs[3], "接地で地面を押すこと");
  }
  // 申込の動画は必須（#1036）。
  await pickVideo(new File(["x"], "run.mp4", { type: "video/mp4" }));
  await act(async () => container.querySelector<HTMLInputElement>('input[type="checkbox"]')!.click());
  await act(async () => form.requestSubmit());
  const confirm = container.querySelector('section[aria-labelledby="purchase-confirm-heading"]')!;
  const labels = [...confirm.querySelectorAll("dt")].map((d) => d.textContent);
  const at = labels.indexOf("相談内容");
  if (filled) {
    expect(labels.slice(at, at + 5)).toEqual(["相談内容", "動画の中でどの選手か", "自己ベスト", "風速", "意識していること"]);
    const value = (label: string) => [...confirm.querySelectorAll("dt")].find((d) => d.textContent === label)!.nextElementSibling!.textContent;
    expect(value("意識していること")).toBe("接地で地面を押すこと");
    expect(value("自己ベスト")).toBe("11秒20（2025年）");
    expect(value("風速")).toBe("+1.2");
  }
  for (const label of filled ? ["目標タイム", "PB（自己ベスト）", "その時の体のコンディション"] : ["意識していること", "自己ベスト", "PB（自己ベスト）", "目標タイム", "風速", "その時の体のコンディション"]) {
    expect(labels).not.toContain(label);
  }
  await act(async () => confirm.querySelector("button")!.click());
  const request = mocks.api.mock.calls.find(([path]) => path === "/v1/coaching/requests")!;
  const body = JSON.parse(request[1].body);
  expect(body.question).toBe("大会前の練習について相談したいです");
  expect({ focus_note: body.focus_note, pb: body.pb, goal_time: body.goal_time, wind_speed: body.wind_speed }).toEqual(
    filled
      ? { focus_note: "接地で地面を押すこと", pb: "11秒20（2025年）", goal_time: null, wind_speed: "+1.2" }
      : { focus_note: null, pb: null, goal_time: null, wind_speed: null },
  );
  expect(body).not.toHaveProperty("body_condition");
  expect(body).not.toHaveProperty("goal_meet");
  expect(body).not.toHaveProperty("filming_context");
});

it("B4: 選手情報に連絡先らしき文字列があると確認画面に進まず、その欄に指摘が出る", async () => {
  window.history.replaceState(null, "", "/coaching/new?coach=c1");
  mockReviewOpen([reviewCoach("c1")]);
  await render();
  const form = container.querySelector("form")!;
  const textarea = form.querySelector("textarea")!;
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(textarea, "相談です");
    textarea.dispatchEvent(new Event("input", { bubbles: true }));
    fillSubject();
  });
  const goal = form.querySelector<HTMLInputElement>('input[name="goal_time"]')!;
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(goal, "090-1234-5678");
    goal.dispatchEvent(new Event("input", { bubbles: true }));
  });
  await act(async () => container.querySelector<HTMLInputElement>('input[type="checkbox"]')!.click());
  await act(async () => form.requestSubmit());
  expect(container.querySelector('section[aria-labelledby="purchase-confirm-heading"]')).toBeNull();
  expect(goal.closest("label")!.querySelector('[role="alert"]')?.textContent).toContain("外部の連絡先");
});

// ---- 本体 #1031：紹介特典のクーポン（#1453 で ¥2,000、申込金額 ¥3,000 以上だけ）----
async function renderCoupons(search: string, coupons: number, tickets = 0, price = 8000, amount = 1000) {
  window.history.replaceState(null, "", `/coaching/new?coach=c1${search}`);
  mocks.me = { review_open: true, birth_month: "1995-01", is_minor: false, guardian: null, push_devices: 0 };
  mocks.api.mockImplementation(async (path: string) => {
    if (path === "/v1/me/coaching") return mocks.me;
    if (path.startsWith("/v1/coaching/nominees")) return { coaches: [reviewCoach("c1")] };
    if (path === "/v1/me/coaching/tickets") return {
      ...kindSummary(tickets, 0), can_purchase: false, sales_open: false,
      coupons: { available: coupons, next_expires_at: coupons ? "2027-05-14T09:00:00Z" : null, amount_yen: amount },
    };
    if (path.startsWith("/v1/coaching/estimate")) return { price_yen: price, payments: true, due_at: "2026-11-06T00:00:00Z" };
    if (path.startsWith("/v1/uploads/coaching-video")) return { public_id: "vid1" };
    if (path === "/v1/coaching/requests") return { id: "r1" };
    throw new Error(`unexpected ${path}`);
  });
  await render();
  await act(async () => {});
}

it("クーポンを持っている人にはクーポンの選択肢を出し、選ぶと内訳（価格−クーポン＝お支払い）を出す", async () => {
  await renderCoupons("", 2);
  const chipButton = button("¥1,000クーポン（残り 2 枚）");
  expect(chipButton).toBeDefined();
  // 入口の指定がなければ、チケット→クーポン→単発の順に使えるものを選ぶ。
  expect(chipButton!.getAttribute("aria-pressed")).toBe("true");
  await act(async () => { button("8,000円")!.click(); });
  expect(container.querySelector('[aria-label="クーポンの内訳"]')).toBeNull();
  await act(async () => { chipButton!.click(); });
  expect(chipButton!.getAttribute("aria-pressed")).toBe("true");
  const breakdown = container.querySelector('[aria-label="クーポンの内訳"]');
  expect(breakdown?.textContent).toContain("価格 8,000円（税込） − クーポン 1,000円 ＝ お支払い 7,000円（税込）");
  expect(breakdown?.textContent).toContain("使うクーポンの有効期限：");
  expect(breakdown?.textContent).toContain("カード・Apple Pay・Google Pay");
});

// 本体 #1085 T4：英語表示では単価と内訳の金額をドルだけ（¥160=$1）で出す。各金額は独立に換算するので1セント差が出るのは仕様。
// ただしクーポンの額面は #1435 後半（運営者決定 2026-12-08）で換算の対象外になり、英語でも ¥2,000（#1453）で出す。
it("英語表示では単価・内訳をドルで出し、クーポン額面は円で出す（$50.00 − ¥2,000 ＝ $37.50、#1085 T4・#1435・#1453）", async () => {
  installEnglish(en);
  setActiveLocale("en");
  await renderCoupons("", 2);
  const unit = [...container.querySelectorAll("button")].find((b) => b.textContent === "$50.00 / review (tax included)");
  expect(unit).toBeDefined();
  // 補足2 T9 のドル換算は #1435 後半で置き換え：支払い方法のクーポン選択肢は、額面（¥2,000）を円のまま出す。残数は保持数のまま。
  const couponChip = [...container.querySelectorAll("button")].find((b) => b.textContent === "¥1,000 coupon (2 left)");
  expect(couponChip?.getAttribute("aria-pressed")).toBe("true");
  const breakdown = container.querySelector('[aria-label="Coupon breakdown"]');
  expect(breakdown?.textContent).toContain("Price $50.00 (tax included) − coupon ¥1,000 = you pay $43.75 (tax included)");
  expect(breakdown?.textContent).not.toContain("円");
  expect(container.textContent).not.toContain("8,000");
});

it("クーポンがなければクーポンの選択肢を出さない", async () => {
  await renderCoupons("", 0);
  expect(button("¥1,000クーポン")).toBeUndefined();
  expect(container.querySelector('[aria-label="クーポンの内訳"]')).toBeNull();
});

it("?pay=coupon はクーポンを初期選択し、確認画面に内訳を出して use_coupon で送る（紹介コードは入れない）", async () => {
  await renderCoupons("&pay=coupon", 1);
  expect(pressed("¥1,000クーポン")).toBe("true");
  // 差額をカードで払うので、購入ごとの確認のチェックが要る。
  await act(async () => { container.querySelector<HTMLInputElement>('input[type="checkbox"]')!.click(); });
  const confirm = await fillAndConfirm();
  const rows = confirm.textContent ?? "";
  expect(rows).toContain("価格8,000円（税込）");
  expect(rows).toContain("クーポン−1,000円（クーポン1枚）");
  expect(rows).toContain("お支払い額7,000円（税込）");
  expect(confirm.querySelector('input[aria-label="紹介コード"]')).toBeNull();
  const body = await postedBody(confirm, "確定してお支払いへ");
  expect(body.method).toBe("card");
  expect(body.use_coupon).toBe(true);
  expect(body.use_tickets).toBe(false);
  expect(body.referral_code).toBeUndefined();
});

// 現行の額面（¥2,000）と下限（¥3,000）では支払いが0円になる申込みは起きないが、0円の経路は残している（#1453）。
// 額面が価格以上のクーポン（API の amount_yen）で、その経路が従来どおり動くことを確かめる。
it("価格の全額をクーポンで割り引くときは、このあとのお支払いがないと示し、クーポンで送る", async () => {
  await renderCoupons("&pay=coupon", 1, 0, 3000, 3000);
  expect(container.querySelector('[aria-label="クーポンの内訳"]')?.textContent).toContain("お支払い 0円");
  expect(container.textContent).toContain("クーポンで全額を払うので、このあとのお支払いはありません。");
  const confirm = await fillAndConfirm();
  expect(confirm.textContent).toContain("キャンセル・クーポンの戻り");
  expect(confirm.textContent).not.toContain("お支払い方法");
  const body = await postedBody(confirm, "確定してクーポンで送る");
  expect(body.use_coupon).toBe(true);
});

it("チケットとクーポンの両方があるときは、どちらか一方だけを選べる（併用しない）", async () => {
  await renderCoupons("&pay=coupon", 1, 2);
  expect(pressed("¥1,000クーポン")).toBe("true");
  expect(pressed("チケット（残り")).toBe("false");
  await act(async () => { button("チケット（残り")!.click(); });
  expect(pressed("¥1,000クーポン")).toBe("false");
  expect(pressed("チケット（残り")).toBe("true");
  expect(container.querySelector('[aria-label="クーポンの内訳"]')).toBeNull();
});

// 本体 #1453 T8：クーポンは ¥3,000 以上の申込みだけで使える。¥3,000 未満のコーチでは選べず、理由を出す。
it("金額が ¥3,000 未満のコーチではクーポンを選べず、理由を出す（#1453 T8）", async () => {
  await renderCoupons("", 2, 0, 2999);
  const chipButton = button("¥1,000クーポン（残り 2 枚）");
  expect(chipButton?.disabled).toBe(true);
  expect(chipButton?.getAttribute("aria-pressed")).toBe("false");
  expect(pressed("2,999円")).toBe("true");
  expect(paymentFieldset()?.textContent).toContain("クーポンは3,000円以上の申込みで使えます");
  expect(container.querySelector('[aria-label="クーポンの内訳"]')).toBeNull();
});

it("金額がちょうど ¥3,000 ならクーポンを選べて、確認画面の内訳に −¥2,000 が載る（#1453 T8）", async () => {
  await renderCoupons("", 1, 0, 3000);
  const chipButton = button("¥1,000クーポン（残り 1 枚）");
  expect(chipButton?.disabled).toBe(false);
  expect(chipButton?.getAttribute("aria-pressed")).toBe("true");
  expect(paymentFieldset()?.textContent).not.toContain("クーポンは3,000円以上の申込みで使えます");
  expect(container.querySelector('[aria-label="クーポンの内訳"]')?.textContent).toContain("価格 3,000円（税込） − クーポン 1,000円 ＝ お支払い 2,000円（税込）");
  await act(async () => { container.querySelector<HTMLInputElement>('input[type="checkbox"]')!.click(); });
  const confirm = await fillAndConfirm();
  expect(confirm.textContent).toContain("クーポン−1,000円（クーポン1枚）");
  expect(confirm.textContent).toContain("お支払い額2,000円（税込）");
  const body = await postedBody(confirm, "確定してお支払いへ");
  expect(body.use_coupon).toBe(true);
});

it("?pay=coupon で開いても金額が ¥3,000 未満ならクーポンの選択を外し、カードで送る（#1453 T8）", async () => {
  await renderCoupons("&pay=coupon", 1, 0, 2999);
  expect(pressed("¥1,000クーポン")).toBe("false");
  expect(pressed("2,999円")).toBe("true");
  expect(container.querySelector('[aria-label="クーポンの内訳"]')).toBeNull();
  await act(async () => { container.querySelector<HTMLInputElement>('input[type="checkbox"]')!.click(); });
  const confirm = await fillAndConfirm();
  expect(confirm.textContent).not.toContain("クーポン1枚");
  const body = await postedBody(confirm, "確定してお支払いへ");
  expect(body.use_coupon).toBe(false);
});

// 本体 #1052 T10：申込画面の料金は、選んだコーチのいま有効な価格（指名候補の price_yen）に追随する。
it("選んだコーチの有効価格を料金に出す（#1052 T10）", async () => {
  window.history.replaceState(null, "", "/coaching/new?coach=c1");
  mocks.me = { review_open: true, birth_month: "1995-01", is_minor: false, guardian: null, push_devices: 0 };
  mocks.api.mockImplementation(async (path: string) => {
    if (path === "/v1/me/coaching") return mocks.me;
    if (path.startsWith("/v1/coaching/nominees")) return { coaches: [{ id: "c1", name: "テストコーチ", photo_url: "", events: ["100m"], years: 3, best_record: "", achievements: "", price_yen: 2500 }] };
    if (path === "/v1/me/coaching/tickets") return { balance: { available: 0, reserved: 0 }, can_purchase: false, sales_open: false, products: [] };
    if (path.startsWith("/v1/coaching/estimate")) return { price_yen: 1000, payments: true, due_at: "2026-11-06T00:00:00Z" };
    throw new Error(`unexpected ${path}`);
  });
  await render();
  const choices = [...(paymentFieldset()?.querySelectorAll("button") ?? [])].map((b) => b.textContent);
  expect(choices).toEqual(["2,500円／回（税込）"]);
});

// 本体 #1109 T3：動画でないファイルは、種別チェックで早期に知らせて先へ進ませない。
it("動画でないファイルを選ぶと「動画ファイルを選んでください」が出て、動画を選べば従来どおり進める（本体 #1109 T3）", async () => {
  await renderCoupons("", 0, 0);
  await pickVideo(new File(["x"], "memo.txt", { type: "text/plain" }));
  expect(container.textContent).toContain("動画ファイルを選んでください");
  const textarea = container.querySelector("textarea")!;
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(textarea, "後半に失速します。");
    textarea.dispatchEvent(new Event("input", { bubbles: true }));
    fillSubject();
  });
  await act(async () => container.querySelector("form")!.requestSubmit());
  await act(async () => {});
  expect(confirmSection()).toBeNull();
  await pickVideo(new File(["x"], "run.mp4", { type: "video/mp4" }));
  expect(container.textContent).not.toContain("動画ファイルを選んでください");
});

// 本体 #1175 T6・T7・T12：必須欄「動画の中でどの選手か」。
async function openSubjectForm() {
  window.history.replaceState(null, "", "/coaching/new?coach=c1");
  mockReviewOpen([reviewCoach("c1")]);
  const mockRead = mocks.api.getMockImplementation()!;
  mocks.api.mockImplementation(async (path: string, options?: unknown) => {
    if (path.startsWith("/v1/uploads/coaching-video")) return { public_id: "vid1" };
    if (path === "/v1/coaching/requests") return { id: "r1" };
    return mockRead(path, options);
  });
  await render();
  const form = container.querySelector("form")!;
  const textarea = form.querySelector("textarea")!;
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(textarea, "後半に失速します。");
    textarea.dispatchEvent(new Event("input", { bubbles: true }));
  });
  await pickVideo(new File(["x"], "run.mp4", { type: "video/mp4" }));
  await act(async () => container.querySelector<HTMLInputElement>('input[type="checkbox"]')!.click());
  return form;
}
const subjectInput = () => container.querySelector<HTMLInputElement>('input[name="subject_description"]')!;

it.each(["", "   ", "！！！", " ・、。!? "])("T6・T12: 動画の中でどの選手かが未入力・空白・記号だけ（%j）では確認画面へ進めず、欄に指摘が出る", async (value) => {
  const form = await openSubjectForm();
  expect(subjectInput().getAttribute("aria-required")).toBe("true");
  expect(subjectInput().maxLength).toBe(100);
  // 例文の説明は出さず、記入欄のプレースホルダーだけに例を残す。エラーが無い間は aria-describedby も付けない。
  expect(container.textContent).not.toContain("例：レース「3レーン、青いユニフォーム」／練習「画面の手前、黒いスパイク」");
  expect(subjectInput().getAttribute("placeholder")).toBe("例：3レーン、青いユニフォーム");
  expect(subjectInput().hasAttribute("aria-describedby")).toBe(false);
  await act(async () => fillSubject(value));
  await act(async () => form.requestSubmit());
  expect(confirmSection()).toBeNull();
  expect(subjectInput().getAttribute("aria-invalid")).toBe("true");
  expect(subjectInput().getAttribute("aria-describedby")).toBe("review-subject-description-error");
  expect(document.activeElement).toBe(subjectInput());
  expect(container.textContent).toContain("動画の中でどの選手かを記入してください");
  expect(mocks.api.mock.calls.some(([path]) => path === "/v1/coaching/requests")).toBe(false);
});

it("T6: 入力すると確認画面の相談内容の直後に常時行が出て、送信内容に subject_description が入る", async () => {
  const form = await openSubjectForm();
  await act(async () => fillSubject("  3レーン、青いユニフォーム  "));
  await act(async () => form.requestSubmit());
  const confirm = confirmSection()!;
  const dts = [...confirm.querySelectorAll("dt")];
  const labels = dts.map((d) => d.textContent);
  expect(labels[labels.indexOf("相談内容") + 1]).toBe("動画の中でどの選手か");
  expect(labels.indexOf("動画の中でどの選手か")).toBeLessThan(labels.indexOf("動画"));
  expect(dts.find((d) => d.textContent === "動画の中でどの選手か")!.nextElementSibling!.textContent).toBe("3レーン、青いユニフォーム");
  await act(async () => confirm.querySelector("button")!.click());
  const request = mocks.api.mock.calls.find(([path]) => path === "/v1/coaching/requests")!;
  expect(JSON.parse(request[1].body).subject_description).toBe("3レーン、青いユニフォーム");
});

it("T7: チップ「私だけが映っています」で文が入り、そのまま送れる。数字1字（「3」）でも通る", async () => {
  const form = await openSubjectForm();
  const chipButton = [...form.querySelectorAll("button")].find((b) => b.textContent === "私だけが映っています")!;
  await act(async () => chipButton.click());
  expect(subjectInput().value).toBe("私だけが映っています");
  expect(chipButton.getAttribute("class")).toContain("bg-blue-500/30");
  await act(async () => form.requestSubmit());
  expect(confirmSection()).not.toBeNull();
});

it("T12: 文字か数字が1字でもあれば確認へ進める", async () => {
  const form = await openSubjectForm();
  await act(async () => fillSubject("！3！"));
  await act(async () => form.requestSubmit());
  expect(confirmSection()).not.toBeNull();
});

it("T7: 連絡先らしき文字列では確認画面へ進めず、欄に連絡先の指摘が出る", async () => {
  const form = await openSubjectForm();
  await act(async () => fillSubject("LINE: abc_123 で連絡ください"));
  await act(async () => form.requestSubmit());
  expect(confirmSection()).toBeNull();
  expect(subjectInput().getAttribute("aria-invalid")).toBe("true");
  expect(document.getElementById("review-subject-description-error")?.textContent).toBe("外部の連絡先（URL・メール・SNS IDなど）は送れません。");
});

// 本体 #1574 T3・T5：最終確認に対象条件を常時出し、カードの文は現金払いのときだけ出す。
it("#1574 T3: クーポン一部利用＋現金払いの最終確認では対象とカードの2文とも出る", async () => {
  await renderCoupons("&pay=coupon", 1);
  await act(async () => { container.querySelector<HTMLInputElement>('input[type="checkbox"]')!.click(); });
  const confirm = await fillAndConfirm();
  const notice = confirm.querySelector('[data-testid="eligibility-card-notice"]');
  expect(notice?.textContent).toBe("申込みは、日本に居住する方を対象とします。 お支払いは日本で発行されたクレジットカードのみです。日本国外で発行されたカードでは受け付けず、代金の確保を取り消します。");
  expect(notice!.compareDocumentPosition(confirm.querySelector('a[href="/legal/commerce"]')!) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
});

it("#1574 T3: クーポン全額（現金なし）の最終確認では対象の1文だけ出る", async () => {
  await renderCoupons("&pay=coupon", 1, 0, 3000, 3000);
  const confirm = await fillAndConfirm();
  expect(confirm.querySelector('[data-testid="eligibility-card-notice"]')?.textContent).toBe("申込みは、日本に居住する方を対象とします。");
});

it("#1574 T3: チケットの最終確認では対象の1文だけ出る", async () => {
  const confirm = await renderTicketConfirm({ expires_at: "2027-05-01T00:00:00Z", available: 2 });
  expect(confirm.querySelector('[data-testid="eligibility-card-notice"]')?.textContent).toBe("申込みは、日本に居住する方を対象とします。");
});

it("#1574 T5: 英語表示では2文が空白で区切られて出て、APIエラー文の英訳も辞書にある", async () => {
  installEnglish(en);
  setActiveLocale("en");
  await renderCoupons("&pay=coupon", 1);
  await act(async () => { container.querySelector<HTMLInputElement>('input[type="checkbox"]')!.click(); });
  const confirm = await fillAndConfirm();
  expect(confirm.querySelector('[data-testid="eligibility-card-notice"]')?.textContent).toBe(
    "Applications are open to residents of Japan. Payment is by credit card issued in Japan only. Cards issued outside Japan are not accepted, and the authorization hold will be cancelled.",
  );
  expect(en["申込みは、日本に居住する方を対象とします。"]).toBe("Applications are open to residents of Japan.");
  expect(en["お支払いは日本で発行されたクレジットカードのみです。日本国外で発行されたカードでは受け付けず、代金の確保を取り消します。"]).toBe("Payment is by credit card issued in Japan only. Cards issued outside Japan are not accepted, and the authorization hold will be cancelled.");
  expect(en["海外で発行されたカードはご利用いただけません。日本で発行された別のカードでお申し込みください。"]).toBe("Cards issued outside Japan cannot be used. Please apply with a card issued in Japan.");
});


it("米国単発では確認済みドル金額と住所だけを決済入口へ渡す", async () => {
  const assign = vi.fn();
  try {
    await openReviewConfirm({ usd: true, request: async () => ({ id: "order", checkout_url: "https://checkout.stripe.com/test" }) });
    const confirm = confirmSection()!;
    const pay = [...confirm.querySelectorAll("button")].find((button) => button.textContent === "確定してお支払いへ")!;
    expect(pay.disabled).toBe(true);
    await act(async () => {
      for (const [name, value] of Object.entries({ name: "Test User", line1: "100 Main St", city: "Louisville", zip: "40202" })) {
        const input = confirm.querySelector<HTMLInputElement>('input[name="billing_' + name + '"]')!;
        Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, value);
        input.dispatchEvent(new Event("input", { bubbles: true }));
      }
      for (const box of confirm.querySelectorAll<HTMLInputElement>('input[type="checkbox"]')) box.click();
    });
    await act(async () => { await new Promise((resolve) => setTimeout(resolve, 320)); });
    expect(confirm.textContent).toContain("$53.00");
    expect(pay.disabled).toBe(false);
    vi.stubGlobal("location", { ...window.location, assign });
    const posted = await postedBody(confirm, "確定してお支払いへ");
    expect(posted).toMatchObject({
      method: "card", use_tickets: false, use_coupon: false,
      usd_checkout: {
        attempt_id: expect.any(String), billing_address: { name: "Test User", line1: "100 Main St", city: "Louisville", state: "KY", zip: "40202" },
        price_cents: 5000, coupon_cents: 0, tax_cents: 300, total_cents: 5300,
      },
    });
    expect(assign).toHaveBeenCalledWith("https://checkout.stripe.com/test");
  } finally {
    vi.unstubAllGlobals();
  }
});
