/** @vitest-environment jsdom */
import { act, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import CoachApplyPage from "./page";
const apiFetch = vi.fn();
const session = {};
vi.mock("@/components/auth-provider", () => ({ useAuth: () => ({ session, profile: { nickname: "普段の名前" }, token: "test", loading: false }) }));
vi.mock("next/navigation", () => ({ useRouter: () => ({ replace: vi.fn() }) }));
vi.mock("next/link", () => ({ default: ({ href, children, replace, ...props }: { href: string; children: ReactNode; replace?: boolean }) => <a href={href} data-replace={replace} {...props}>{children}</a> }));
vi.mock("@/lib/api", async (original) => ({ ...await original<typeof import("@/lib/api")>(), apiFetch: (...args: unknown[]) => apiFetch(...args) }));
vi.mock("@/components/coach-photo", () => ({ CoachPhotoForm: () => null, uploadCoachPhoto: vi.fn() }));
const application = { name: "コーチの名前", tier: "coach", events: ["100m"], best_record: "10秒95", achievements: "全国大会", sns_urls: ["@tracktalk.office", "https://example-club.jp/"], hitokoto: "よろしくお願いします", status: "pending", applied_at: "2026-10-24T00:00:00Z", photo_url: "photo", years: 8 };
let root: Root;
let container: HTMLDivElement;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  apiFetch.mockReset();
  container = document.createElement("div"); document.body.appendChild(container); root = createRoot(container);
});
afterEach(async () => { await act(async () => root.unmount()); container.remove(); });
// 招待コードのフォームも同じ画面に出るので、応募フォームは名前の入力欄で見分ける。
const applyForm = () => [...container.querySelectorAll("form")].find((f) => f.querySelector('input[autocomplete="name"]'))!;
const submitApplyForm = () => act(async () => applyForm().dispatchEvent(new Event("submit", { bubbles: true, cancelable: true })));
it("名前を保存し、年数と公開説明文を外して専用の機能紹介へ案内する", async () => {
  apiFetch.mockResolvedValue({ application });
  await act(async () => root.render(<CoachApplyPage />));
  expect(container.querySelector<HTMLInputElement>('input[autocomplete="name"]')?.value).toBe("コーチの名前");
  expect(container.querySelector('input[autocomplete="name"]')?.hasAttribute("placeholder")).toBe(false);
  expect(container.textContent).not.toContain("（必須）");
  expect(container.querySelectorAll('input[required], textarea[required]')).toHaveLength(4);
  expect(container.querySelector('input[type="number"]')).toBeNull();
  expect(container.textContent).not.toContain("競技年数");
  expect(container.textContent).not.toContain("承認されると、ニックネーム");
  expect(container.textContent).toContain("成績や指導経験");
  expect(container.querySelector('a[href="/coach/about"]')?.getAttribute("data-replace")).toBe("true");
  await submitApplyForm();
  const submitted = apiFetch.mock.calls.find(([, options]) => options?.method === "POST");
  expect(JSON.parse(submitted![1].body)).toMatchObject({ name: "コーチの名前", sns_urls: ["@tracktalk.office", "https://example-club.jp/"], hitokoto: "よろしくお願いします" });
  expect(JSON.parse(submitted![1].body)).not.toHaveProperty("years");
  expect(container.textContent).toContain("選手へのひとことを入力できます（任意・100文字以内）");
  expect(container.textContent).not.toContain("SNS・ホームページ・ひとこと");
});

// 本体 #1007 B10：継続プランは休眠。応募フォームに「1ヶ月プランの報酬と精算」の節を出さない。
it("応募フォームに「1ヶ月プランの報酬と精算」の節を出さない", async () => {
  apiFetch.mockResolvedValue({ application });
  await act(async () => root.render(<CoachApplyPage />));
  expect(container.querySelector("form")).not.toBeNull();
  expect(container.querySelector("#support-plan-coach-terms")).toBeNull();
  expect(container.textContent).not.toContain("1ヶ月プランの報酬と精算");
  expect(container.textContent).not.toContain("1ヶ月プラン");
});

it.each([
  ["name", " ", "名前を入力してください"],
  ["events", [], "担当種目を1つ以上選んでください"],
  ["best_record", " ", "記録を入力してください"],
  ["achievements", " ", "成績や指導経験を入力してください"],
  ["photo_url", "", "顔写真を選んでください"],
])("%sが未入力なら応募を送らない", async (field, value, message) => {
  apiFetch.mockResolvedValue({ application: { ...application, [field as string]: value } });
  await act(async () => root.render(<CoachApplyPage />));
  await submitApplyForm();
  expect(container.textContent).toContain(message);
  expect(apiFetch.mock.calls.some(([, options]) => options?.method === "POST")).toBe(false);
});

it("承認済みの読み取り表示は「ひとこと」を行で分け、SNSの見出しを戻す", async () => {
  apiFetch.mockResolvedValue({ application: { ...application, status: "approved" } });
  await act(async () => root.render(<CoachApplyPage />));
  expect(container.querySelector("form")).toBeNull();
  expect(container.textContent).toContain("よろしくお願いします");
  expect(container.textContent).toContain("SNS・ホームページ");
  expect(container.textContent).not.toContain("SNS・ホームページ・ひとこと");
});

it("SNSやホームページが空なら応募を送らず、入力を案内する", async () => {
  apiFetch.mockResolvedValue({ application: { ...application, sns_urls: [] } });
  await act(async () => root.render(<CoachApplyPage />));
  expect(container.querySelector('textarea[required]')).not.toBeNull();
  await submitApplyForm();
  expect(container.textContent).toContain("SNS・ホームページを1件以上入力してください");
  expect(apiFetch.mock.calls.some(([, options]) => options?.method === "POST")).toBe(false);
});

// 本体 #1052 T7：応募フォームに希望価格（スタンダード／プレミアム）の欄があり、入力した額を送る。未入力なら null で送り、応募できる。
it("希望価格の欄があり、入力した額を送る。未入力でも応募でき、500円未満は送らない（#1052 T7）", async () => {
  apiFetch.mockResolvedValue({ application });
  await act(async () => root.render(<CoachApplyPage />));
  expect(container.textContent).toContain("希望価格（任意）");
  const priceFieldset = [...container.querySelectorAll("fieldset")].find((fs) => fs.querySelector("legend")?.textContent?.includes("希望価格"))!;
  const inputs = [...priceFieldset.querySelectorAll("input")] as HTMLInputElement[];
  expect(inputs).toHaveLength(2);
  const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
  const type = async (input: HTMLInputElement, value: string) => act(async () => { setter.call(input, value); input.dispatchEvent(new Event("input", { bubbles: true })); });
  const submit = () => submitApplyForm();

  // 未入力でも応募できる（null で送る）。
  await submit();
  let posted = apiFetch.mock.calls.filter(([, options]) => options?.method === "POST");
  expect(JSON.parse(posted.at(-1)![1].body)).toMatchObject({ desired_standard_price_yen: null, desired_premium_price_yen: null });

  // 500円未満は送らずに止める。
  apiFetch.mockClear();
  apiFetch.mockResolvedValue({ application });
  await type(inputs[0], "499");
  await submit();
  expect(container.textContent).toContain("希望価格は500円以上の整数で入力してください");
  expect(apiFetch.mock.calls.some(([, options]) => options?.method === "POST")).toBe(false);

  await type(inputs[0], "1,500");
  await type(inputs[1], "２００００");
  await submit();
  posted = apiFetch.mock.calls.filter(([, options]) => options?.method === "POST");
  expect(JSON.parse(posted.at(-1)![1].body)).toMatchObject({ desired_standard_price_yen: 1500, desired_premium_price_yen: 20000 });
});

// 本体 #1109 T2：希望価格の小数は、送信前に止まる。
it("希望価格に小数（1500.5）を入れると送らずに止める（本体 #1109 T2）", async () => {
  apiFetch.mockResolvedValue({ application });
  await act(async () => root.render(<CoachApplyPage />));
  const priceFieldset = [...container.querySelectorAll("fieldset")].find((fs) => fs.querySelector("legend")?.textContent?.includes("希望価格"))!;
  const inputs = [...priceFieldset.querySelectorAll("input")] as HTMLInputElement[];
  const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
  await act(async () => { setter.call(inputs[0], "1500.5"); inputs[0].dispatchEvent(new Event("input", { bubbles: true })); });
  await submitApplyForm();
  expect(container.textContent).toContain("希望価格は500円以上の整数で入力してください");
  expect(apiFetch.mock.calls.some(([, options]) => options?.method === "POST")).toBe(false);
});

// 本体 #1188：応募がない状態では招待コードの節が出て、承認済みでは出ない。
it("応募がない状態では招待コードの節が出る（本体 #1188）", async () => {
  apiFetch.mockResolvedValue({ application: null });
  await act(async () => root.render(<CoachApplyPage />));
  expect(container.textContent).toContain("招待コードでコーチ登録");
  expect(container.querySelector('input[aria-label="招待コード"]')).not.toBeNull();
});

it("承認済みでは招待コードの節が出ない（本体 #1188）", async () => {
  apiFetch.mockResolvedValue({ application: { ...application, status: "approved" } });
  await act(async () => root.render(<CoachApplyPage />));
  expect(container.textContent).not.toContain("招待コードでコーチ登録");
  expect(container.querySelector('input[aria-label="招待コード"]')).toBeNull();
});

// 本体 #1191：応募フォームの記録の表示モード。
it("記録の表示で「『現役コーチ』と表示」を選ぶと best_record_display を送る（本体 #1191）", async () => {
  apiFetch.mockResolvedValue({ application });
  await act(async () => root.render(<CoachApplyPage />));
  const radios = [...container.querySelectorAll<HTMLInputElement>('input[type="radio"][name="best-record-display"]')];
  expect(radios).toHaveLength(2);
  expect(radios[0].checked).toBe(true);
  await act(async () => radios[1].click());
  await submitApplyForm();
  const submitted = apiFetch.mock.calls.find(([, options]) => options?.method === "POST");
  expect(JSON.parse(submitted![1].body)).toMatchObject({ best_record_display: "active_coach" });
});

it("応募の表示モードが active_coach なら選択が復元される（本体 #1191）", async () => {
  apiFetch.mockResolvedValue({ application: { ...application, best_record_display: "active_coach" } });
  await act(async () => root.render(<CoachApplyPage />));
  const radios = [...container.querySelectorAll<HTMLInputElement>('input[type="radio"][name="best-record-display"]')];
  expect(radios).toHaveLength(2);
  expect(radios[1].checked).toBe(true);
});

it("承認済みの読み取り表示では active_coach のとき記録の代わりにタグが出る（本体 #1191）", async () => {
  apiFetch.mockResolvedValue({ application: { ...application, status: "approved", best_record_display: "active_coach" } });
  await act(async () => root.render(<CoachApplyPage />));
  expect(container.querySelector("form")).toBeNull();
  expect(container.textContent).toContain("現役コーチ");
  expect(container.textContent).not.toContain("10秒95");
});
