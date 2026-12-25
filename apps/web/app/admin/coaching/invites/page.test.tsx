/** @vitest-environment jsdom */
import { act, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { CoachInvite } from "@/lib/types";
import Page from "./page";
const apiFetch = vi.fn();
vi.mock("@/components/auth-provider", () => ({ useAuth: () => ({ token: "tok" }) }));
vi.mock("next/link", () => ({ default: ({ href, children, ...props }: { href: string; children: ReactNode }) => <a href={href} {...props}>{children}</a> }));
vi.mock("@/lib/api", async (original) => ({ ...await original<typeof import("@/lib/api")>(), apiFetch: (...args: unknown[]) => apiFetch(...args) }));
vi.mock("@/lib/cloudinary-upload", () => ({ uploadToCloudinary: async (_kind: string, _file: unknown, signed: { public_id: string }) => ({ public_id: signed.public_id }) }));
vi.mock("@/lib/shrink-image", () => ({ shrinkImage: async (file: File) => file }));
const existing: CoachInvite = { code: "EXISTCD1", label: "", name: "既存コーチ", country_code: "JP", created_at: "2026-12-01T00:00:00Z", used_by: null, used_at: null };
const issued: CoachInvite = { code: "NEWCD123", label: "", name: "新規コーチ", country_code: "JP", created_at: "2026-12-04T00:00:00Z", used_by: null, used_at: null };
let root: Root;
let container: HTMLDivElement;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  apiFetch.mockReset();
  vi.stubGlobal("confirm", () => true);
  apiFetch.mockImplementation((path: string, options?: { method?: string }) => {
    if (path === "/v1/admin/coaching/invite-codes" && options?.method === "POST") return Promise.resolve({ invite: issued });
    if (path === "/v1/admin/coaching/invite-codes") return Promise.resolve({ invites: [existing] });
    if (path.startsWith("/v1/admin/coaching/invite-codes/") && options?.method === "DELETE") return Promise.resolve({ code: "EXISTCD1", deleted: true });
    if (path === "/v1/uploads/image") return Promise.resolve({ cloud_name: "demo", api_key: "key", timestamp: 1, public_id: "track-talk/new-photo", signature: "sig", upload_preset: "", allowed_formats: "jpg", resource_type: "image" });
    return Promise.resolve({});
  });
  container = document.createElement("div"); document.body.appendChild(container); root = createRoot(container);
});
afterEach(async () => { await act(async () => root.unmount()); container.remove(); vi.unstubAllGlobals(); });
async function render() {
  await act(async () => root.render(<Page />));
  await act(async () => { await Promise.resolve(); });
}
const setter = (proto: HTMLInputElement | HTMLTextAreaElement) => Object.getOwnPropertyDescriptor(proto.constructor.prototype, "value")!.set!;
async function type(input: HTMLInputElement | HTMLTextAreaElement, value: string) {
  await act(async () => { setter(input).call(input, value); input.dispatchEvent(new Event("input", { bubbles: true })); });
}
async function fillRequired(withPhoto: boolean) {
  const form = container.querySelector("form")!;
  const inputs = [...form.querySelectorAll("input")];
  const areas = [...form.querySelectorAll("textarea")];
  await type(form.querySelector<HTMLInputElement>('[data-testid="invite-intended-email"]')!, "coach@example.com");
  await type(inputs[3], "新規コーチ");
  const eventButton = [...form.querySelectorAll("button")].find((b) => b.textContent === "100m")!;
  await act(async () => eventButton.click());
  await type(inputs[4], "100m 10秒00");
  await type(areas[0], "全国大会の実績");
  await type(areas[1], "https://example.com/coach");
  await act(async () => form.querySelector<HTMLInputElement>('[data-testid="invite-age-18-confirmed"]')!.click());
  if (withPhoto) {
    const fileInput = form.querySelector<HTMLInputElement>('input[type="file"]')!;
    const file = new File(["x"], "photo.jpg", { type: "image/jpeg" });
    Object.defineProperty(fileInput, "files", { value: [file], configurable: true });
    await act(async () => fileInput.dispatchEvent(new Event("change", { bubbles: true })));
  }
}
const submit = () => act(async () => container.querySelector("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true })));

it("フォームから発行でき、一覧に未使用として出る", async () => {
  await render();
  expect(container.textContent).toContain("EXISTCD1");
  expect(container.textContent).toContain("未使用");
  await fillRequired(true);
  await submit();
  await act(async () => { await Promise.resolve(); });
  const post = apiFetch.mock.calls.find(([path, options]) => path === "/v1/admin/coaching/invite-codes" && options?.method === "POST");
  expect(post).toBeTruthy();
  expect(JSON.parse(post![1].body)).toMatchObject({ name: "新規コーチ", photo_public_id: "track-talk/new-photo", events: ["100m"] });
  expect(container.textContent).toContain("発行した招待コード");
  expect(container.textContent).toContain("NEWCD123");
});

it("写真未選択でも送信でき、顔写真のエラーを表示する", async () => {
  await render();
  await fillRequired(false);
  const issueButton = [...container.querySelectorAll("button")].find((button) => button.textContent === "招待コードを発行する")!;
  expect(issueButton.disabled).toBe(false);
  await act(async () => issueButton.click());
  expect(container.textContent).toContain("顔写真を選んでください");
  expect(apiFetch.mock.calls.some(([path, options]) => path === "/v1/admin/coaching/invite-codes" && options?.method === "POST")).toBe(false);
});

it("未使用の削除ができる", async () => {
  await render();
  expect(container.textContent).toContain("EXISTCD1");
  const remove = [...container.querySelectorAll("button")].find((b) => b.textContent === "削除")!;
  await act(async () => remove.click());
  await act(async () => { await Promise.resolve(); });
  expect(apiFetch.mock.calls.some(([path, options]) => path === "/v1/admin/coaching/invite-codes/EXISTCD1" && options?.method === "DELETE")).toBe(true);
  expect(container.textContent).not.toContain("EXISTCD1");
});

// 本体 #1191：招待コード発行の記録の表示モード。
it("記録の表示で「『現役コーチ』と表示」を選ぶと best_record_display を送る（本体 #1191）", async () => {
  await render();
  await fillRequired(true);
  const radios = [...container.querySelectorAll<HTMLInputElement>('input[type="radio"][name="invite-best-record-display"]')];
  expect(radios).toHaveLength(2);
  expect(radios[0].checked).toBe(true);
  await act(async () => radios[1].click());
  await submit();
  await act(async () => { await Promise.resolve(); });
  const post = apiFetch.mock.calls.find(([path, options]) => path === "/v1/admin/coaching/invite-codes" && options?.method === "POST");
  expect(post).toBeTruthy();
  expect(JSON.parse(post![1].body)).toMatchObject({ best_record_display: "active_coach" });
});

it("一覧では active_coach の招待に「現役コーチ」と表示の印が出る（本体 #1191）", async () => {
  apiFetch.mockImplementation((path: string) => {
    if (path === "/v1/admin/coaching/invite-codes") return Promise.resolve({ invites: [{ ...existing, best_record_display: "active_coach" }] });
    return Promise.resolve({});
  });
  await render();
  expect(container.textContent).toContain("記録の表示：『現役コーチ』と表示");
});

// ---- 本体 #1251：希望価格の外貨入力（テスト項目12〜15、補足の JPY 小数）----
function priceInputs() {
  const form = container.querySelector("form")!;
  const label = (text: string) => [...form.querySelectorAll("label")].find((l) => l.textContent?.startsWith(text))!;
  return {
    country: label("国コード").querySelector("input")!,
    currency: label("希望価格の通貨").querySelector("select")!,
    standard: label("希望価格スタンダード（任意）").querySelector("input")!,
    premium: label("希望価格プレミアム（任意）").querySelector("input")!,
    standardLabel: label("希望価格スタンダード（任意）"),
    premiumLabel: label("希望価格プレミアム（任意）"),
  };
}
async function choose(select: HTMLSelectElement, value: string) {
  const set = Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, "value")!.set!;
  await act(async () => { set.call(select, value); select.dispatchEvent(new Event("change", { bubbles: true })); });
}
function postedBody() {
  const post = apiFetch.mock.calls.find(([path, options]) => path === "/v1/admin/coaching/invite-codes" && options?.method === "POST");
  return post ? JSON.parse(post[1].body) : null;
}
async function submitAndSettle() {
  await submit();
  await act(async () => { await Promise.resolve(); });
}

it("通貨セレクタは1つで、未操作なら国コードに追随し、手で変えた後は追随しない（項目12）", async () => {
  await render();
  expect(container.querySelectorAll("form select")).toHaveLength(1);
  expect(priceInputs().currency.value).toBe("JPY");
  await type(priceInputs().country, "us");
  expect(priceInputs().currency.value).toBe("USD");
  await type(priceInputs().country, "GB");
  expect(priceInputs().currency.value).toBe("GBP");
  // 手で変えたら以後は追随しない。
  await choose(priceInputs().currency, "USD");
  await type(priceInputs().country, "CA");
  expect(priceInputs().currency.value).toBe("USD");
});

it("国コードを変える前に通貨を手で変えた場合は追随しない（項目12）", async () => {
  await render();
  await choose(priceInputs().currency, "GBP");
  await type(priceInputs().country, "US");
  expect(priceInputs().currency.value).toBe("GBP");
});

it("招待の希望価格もUSD基準額を保持し、空欄のプレミアムを作らない", async () => {
 await render(); await fillRequired(true);
 await type(priceInputs().country,"US");
 await type(priceInputs().standard,"20.01");
 await submitAndSettle();
 expect(postedBody()).toMatchObject({country_code:"US",base_prices:{standard:{currency:"USD",amount_minor:2001}},desired_standard_price_yen:null,desired_premium_price_yen:null});
 expect(postedBody().base_prices.premium).toBeUndefined();
 expect(priceInputs().currency.value).toBe("JPY");
 await type(priceInputs().country,"AU");
 expect(priceInputs().currency.value).toBe("JPY");
});

it("JPY（初期状態）では円額をそのまま送り、プレビューは出ない（項目14）", async () => {
  await render();
  await fillRequired(true);
  expect(priceInputs().standard.getAttribute("inputmode")).toBe("numeric");
  await type(priceInputs().standard, "3000");
  await type(priceInputs().premium, "20,000");
  expect(container.textContent).not.toContain("換算レート");
  await submitAndSettle();
  expect(postedBody()).toMatchObject({ country_code: "JP", base_prices:{standard:{currency:"JPY",amount_minor:3000},premium:{currency:"JPY",amount_minor:20000}} });
});

it("換算後 500円未満の欄があると送らずにその欄へエラーを出す（項目15）", async () => {
  await render();
  await fillRequired(true);
  await choose(priceInputs().currency, "USD");
  await type(priceInputs().standard, "20");
  await type(priceInputs().premium, "3.12");
  await submitAndSettle();
  expect(postedBody()).toBeNull();
  expect(priceInputs().premiumLabel.textContent).toContain("価格は5ドルまたは5ポンド以上で入力してください");
  expect(priceInputs().standardLabel.textContent).not.toContain("価格は500円以上");
});

it("読めない入力（abc）は null で送らず、その欄にエラーを出す（項目15）", async () => {
  await render();
  await fillRequired(true);
  await type(priceInputs().standard, "abc");
  await submitAndSettle();
  expect(postedBody()).toBeNull();
  expect(priceInputs().standardLabel.textContent).toContain("金額を整数で入力してください");
  await choose(priceInputs().currency, "GBP");
  await submitAndSettle();
  expect(postedBody()).toBeNull();
  expect(priceInputs().standardLabel.textContent).toContain("金額を正しく入力してください");
});

it("JPY で 3200.5 は送らずにその欄へエラーを出す（補足）", async () => {
  await render();
  await fillRequired(true);
  await type(priceInputs().standard, "3200.5");
  await submitAndSettle();
  expect(postedBody()).toBeNull();
  expect(priceInputs().standardLabel.textContent).toContain("金額を整数で入力してください");
});

// 本体 #1278 T6: 発行済みコードの行は glass カード、削除は danger の Button。
it("発行済みコードの行は glass カードで、削除は danger の Button", async () => {
  await render();
  const li = [...container.querySelectorAll("li")].find((el) => el.textContent?.includes("EXISTCD1"))!;
  expect(li.className).toContain("glass");
  const remove = [...li.querySelectorAll("button")].find((b) => b.textContent === "削除")!;
  expect(remove.className).toContain("bg-red-600");
  expect(remove.className).toContain("rounded-full");
  expect(remove.className).not.toContain("underline");
  expect(remove.getAttribute("type")).toBe("button");
});

// ---- 本体 #1465：渡す相手のメモと有効期限（テスト項目 T8）----
it("渡す相手を入力して発行すると intended_for を送る", async () => {
  await render();
  await fillRequired(true);
  const intended = container.querySelector<HTMLInputElement>('[data-testid="invite-intended-for"]')!;
  expect(intended.dataset.charLimit).toBe("200");
  await type(intended, "山田さん（Instagram DM）");
  await submit();
  await act(async () => { await Promise.resolve(); });
  const post = apiFetch.mock.calls.find(([path, options]) => path === "/v1/admin/coaching/invite-codes" && options?.method === "POST");
  expect(JSON.parse(post![1].body)).toMatchObject({ intended_for: "山田さん（Instagram DM）", name: "新規コーチ" });
});

it("一覧で渡す相手・メモ・期限が見られ、未使用で期限を過ぎたコードは期限切れと出る", async () => {
  const future = new Date(Date.now() + 30 * 24 * 3600 * 1000).toISOString();
  const past = new Date(Date.now() - 1000).toISOString();
  apiFetch.mockImplementation((path: string) => {
    if (path === "/v1/admin/coaching/invite-codes") return Promise.resolve({ invites: [
      { ...existing, code: "LIVECD01", label: "海外勧誘", intended_for: "Elliot 本人（メール）", expires_at: future },
      { ...existing, code: "OLDCD001", intended_for: "", expires_at: past },
      { ...existing, code: "USEDCD01", expires_at: past, used_by: "u", used_at: "2026-12-02T00:00:00Z" },
    ] });
    return Promise.resolve({});
  });
  await render();
  const rows = [...container.querySelectorAll("li")];
  expect(rows[0].textContent).toContain("メモ：海外勧誘");
  expect(rows[0].textContent).toContain("渡す相手：Elliot 本人（メール）");
  expect(rows[0].textContent).toContain("未使用");
  expect(rows[0].textContent).toContain("期限 ");
  expect(rows[1].textContent).toContain("渡す相手：記録なし");
  expect(rows[1].textContent).toContain("期限切れ");
  expect(rows[2].textContent).toContain("使用済み");
  expect(rows[2].textContent).not.toContain("期限切れ");
});

// ---- 穴調査 2-6：宛先メールは必須で、発行時に送る ----
it("宛先メールを入れずに発行しようとすると送らずにエラーを出し、入れれば intended_email を送る", async () => {
  await render();
  await fillRequired(true);
  const email = container.querySelector<HTMLInputElement>('[data-testid="invite-intended-email"]')!;
  expect(email.type).toBe("email");
  await type(email, "");
  await submit();
  await act(async () => { await Promise.resolve(); });
  const posted = () => apiFetch.mock.calls.filter(([path, options]) => path === "/v1/admin/coaching/invite-codes" && options?.method === "POST");
  expect(posted()).toHaveLength(0);
  expect(container.textContent).toContain("渡す相手のメールアドレスを入力してください");
  await type(email, "Elliot@example.com");
  await submit();
  await act(async () => { await Promise.resolve(); });
  expect(JSON.parse(posted()[0][1].body)).toMatchObject({ intended_email: "Elliot@example.com" });
});

// 本体 #2137：コーチ登録は国内外とも18歳以上。発行時の確認チェックがなければ送らない。
it("18歳以上確認を入れずに発行しようとすると送らずにエラーを出し、入れれば age_18_confirmed を送る", async () => {
  await render();
  await fillRequired(true);
  const check = container.querySelector<HTMLInputElement>('[data-testid="invite-age-18-confirmed"]')!;
  expect(check.checked).toBe(true);
  await act(async () => check.click());
  await submit();
  await act(async () => { await Promise.resolve(); });
  const posted = () => apiFetch.mock.calls.filter(([path, options]) => path === "/v1/admin/coaching/invite-codes" && options?.method === "POST");
  expect(posted()).toHaveLength(0);
  expect(container.textContent).toContain("渡す相手が18歳以上であることを確認してください");
  await act(async () => check.click());
  await submit();
  await act(async () => { await Promise.resolve(); });
  expect(JSON.parse(posted()[0][1].body)).toMatchObject({ age_18_confirmed: true });
});
