/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ApiRequestError } from "@/lib/api";
import { documentConsentVersions, usDocumentConsentVersions } from "@/lib/document-consent";
import { currentLocale, installEnglish, setActiveLocale } from "@/lib/i18n";
import { en } from "@/lib/i18n-en";
import ResidencePage from "./page";

const mock = vi.hoisted(() => ({ fetch: vi.fn(), replace: vi.fn(), signedIn: true }));
vi.mock("@/lib/api", async (original) => ({
  ...await original<typeof import("@/lib/api")>(), apiFetch: mock.fetch,
}));
vi.mock("@/components/auth-provider", () => ({
  useAuth: () => ({
    session: mock.signedIn ? { user: { id: "synthetic-id" } } : null,
    token: mock.signedIn ? "synthetic-token" : null,
    sessionLoading: false,
  }),
}));
vi.mock("@/components/locale-provider", () => ({ useLocale: () => currentLocale() }));
vi.mock("next/navigation", () => ({ useRouter: () => ({ replace: mock.replace }) }));

const residencePath = "/v1/me/residence";
const consentPath = "/v1/me/consents/residence";
const jp = { country: "JP", state: "", reassessment_pending: false };
const ca = { country: "US", state: "CA", reassessment_pending: false };
const pendingJP = { ...jp, reassessment_pending: true };

let root: Root;
let container: HTMLDivElement;
let residence: typeof jp;
beforeEach(() => {
  (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  vi.resetAllMocks();
  vi.stubGlobal("navigator", { language: "ja-JP", languages: ["ja-JP"] });
  mock.signedIn = true;
  residence = jp;
  mock.fetch.mockImplementation(async (path: string) => path === residencePath ? residence : undefined);
  container = document.createElement("div");
  document.body.append(container);
  root = createRoot(container);
});
afterEach(async () => {
  await act(async () => root.unmount());
  container.remove();
  setActiveLocale("ja");
  vi.unstubAllGlobals();
});

const render = () => act(async () => root.render(<ResidencePage />));
const pick = (index: number, value: string) => act(async () => {
  const select = container.querySelectorAll("select")[index];
  select.value = value;
  select.dispatchEvent(new Event("change", { bubbles: true }));
});
const birthDate = () => container.querySelector<HTMLInputElement>('input[name="date_of_birth"]');
const fillDate = () => act(async () => {
  const input = birthDate()!;
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, "2000-01-01");
  input.dispatchEvent(new Event("input", { bubbles: true }));
  input.dispatchEvent(new Event("change", { bubbles: true }));
});
const checks = () => [...container.querySelectorAll<HTMLInputElement>('input[type="checkbox"]')];
const checkAll = () => act(async () => checks().forEach((box) => box.click()));
const save = () => container.querySelector<HTMLButtonElement>('button[type="submit"]')!;
const submit = (count = 1) => act(async () => {
  for (let n = 0; n < count; n++) {
    container.querySelector("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
  }
});
const posts = () => mock.fetch.mock.calls.filter(([path]) => path.startsWith(consentPath));
const bodies = () => posts().map(([path, init]) => [path, JSON.parse(init.body)]);
const prepareUS = async () => {
  await pick(0, "US");
  await pick(1, "CA");
  await fillDate();
  await checkAll();
  expect(save().disabled).toBe(false);
};

it.each([
  [jp, "日本", false],
  [ca, "米国 · California", false],
  [{ country: "", state: "", reassessment_pending: false }, "未申告", false],
  [pendingJP, "日本", true],
])("現在の申告と再判定の状態を取得して表示する", async (value, displayed, pending) => {
  residence = value;
  await render();
  expect(container.querySelector("dd")?.textContent).toBe(displayed);
  expect(container.textContent?.includes("居住地の再確認が完了するまで")).toBe(pending);
  expect(posts()).toHaveLength(0);
});

it("未ログインの場合はログインへ移動する", async () => {
  mock.signedIn = false;
  await render();
  expect(mock.replace).toHaveBeenCalledWith("/login?next=/me/residence");
  expect(mock.fetch).not.toHaveBeenCalled();
});

it("申告の取得失敗時は現在地を表示せずに再試行できる", async () => {
  mock.fetch.mockRejectedValueOnce(new Error("network"));
  await render();
  expect(container.querySelector("dd")).toBeNull();
  expect(container.querySelector('[role="alert"]')?.textContent).toBe("居住地を読み込めませんでした");
  await act(async () => container.querySelector("button")!.click());
  expect(container.querySelector("dd")?.textContent).toBe("日本");
});

it("JP→US は州・生年月日・3件の同意を揃え、順番に送信する", async () => {
  await render();
  await pick(0, "US");
  expect(save().disabled).toBe(true);
  expect(birthDate()).toBeNull();
  await pick(1, "CA");
  expect(checks()).toHaveLength(3);
  await fillDate();
  await act(async () => checks().slice(0, 2).forEach((box) => box.click()));
  expect(save().disabled).toBe(true);
  await act(async () => checks()[2].click());
  expect(save().disabled).toBe(false);
  expect(posts()).toHaveLength(0);

  mock.fetch.mockImplementation(async (path: string) => {
    if (path === consentPath) residence = ca;
    return path === residencePath ? residence : undefined;
  });
  await submit();
  expect(bodies()).toEqual([
    [consentPath + "/start", { country: "US", state: "CA" }],
    [consentPath, {
      country: "US", state: "CA", language: "ja", date_of_birth: "2000-01-01",
      versions: { terms: documentConsentVersions.terms, privacy: documentConsentVersions.privacy },
      us_versions: usDocumentConsentVersions,
    }],
  ]);
  expect(container.querySelector("dd")?.textContent).toBe("米国 · California");
  expect(container.querySelector('[role="status"]')?.textContent).toBe("居住地の変更手続きが完了しました。");
  expect(birthDate()?.value).toBe("");
  expect(checks().every((box) => !box.checked)).toBe(true);
});

it.each([
  [{ country: "", state: "", reassessment_pending: false }, "初回申告"],
  [{ country: "US", state: "NY", reassessment_pending: false }, "米国内の州変更"],
])("%s の米国申告を送信して現在地に反映する（%s）", async (initial) => {
  residence = initial;
  mock.fetch.mockImplementation(async (path: string) => {
    if (path === consentPath) residence = ca;
    return path === residencePath ? residence : undefined;
  });
  await render();
  await prepareUS();
  await submit();
  expect(bodies()[0]).toEqual([consentPath + "/start", { country: "US", state: "CA" }]);
  expect(bodies()[1][1]).toMatchObject({ state: "CA", date_of_birth: "2000-01-01" });
  expect(container.querySelector("dd")?.textContent).toBe("米国 · California");
});

it("US→JP は日付とUS同意を送らない", async () => {
  residence = ca;
  await render();
  await pick(0, "JP");
  expect(birthDate()).toBeNull();
  expect(checks()).toHaveLength(1);
  await checkAll();
  await submit();
  expect(bodies()).toEqual([
    [consentPath + "/start", { country: "JP", state: "" }],
    [consentPath, {
      country: "JP", state: "", language: "ja",
      versions: { terms: documentConsentVersions.terms, privacy: documentConsentVersions.privacy },
    }],
  ]);
});

it.each(["other", "PR"])("対象外の %s では途中手続きも送信しない", async (target) => {
  await render();
  await pick(0, target === "PR" ? "US" : target);
  if (target === "PR") await pick(1, target);
  expect(container.querySelector('[role="alert"]')?.textContent).toBe("この居住地からは登録できません");
  expect(save().disabled).toBe(true);
  await submit();
  expect(posts()).toHaveLength(0);
});

it("同じ申告の再送は、再判定待ち中だけ開始を繰り返さずに完了できる", async () => {
  await render();
  await checkAll();
  expect(save().disabled).toBe(true);
  await submit();
  expect(posts()).toHaveLength(0);
  await act(async () => root.unmount());
  root = createRoot(container);
  residence = pendingJP;
  await render();
  await checkAll();
  expect(save().disabled).toBe(false);
  await submit();
  expect(bodies().map(([path]) => path)).toEqual([consentPath]);
});

it.each([
  [new ApiRequestError(409, { error: { code: "consent_version_changed", message: "更新されています" } }), "画面を読み直して"],
  [new ApiRequestError(422, { error: { code: "age_below_threshold", message: "ご利用いただけません" } }), "年齢要件を満たしていません"],
  [new ApiRequestError(422, { error: { code: "residence_not_supported", message: "ご利用いただけません" } }), "ご利用いただけません"],
  [new ApiRequestError(422, { error: { code: "validation_error", message: "入力内容を確認してください", fields: { date_of_birth: "生年月日を入力してください" } } }), "生年月日を入力してください"],
  [new Error("network"), "居住地を変更できませんでした"],
])("失敗時は申告の表示を維持し日付を消す (%s)", async (responseError, expected) => {
  mock.fetch.mockImplementation(async (path: string) => {
    if (path.endsWith("/start")) residence = pendingJP;
    if (path === consentPath) throw responseError;
    return path === residencePath ? residence : undefined;
  });
  await render();
  await prepareUS();
  await submit();
  expect(container.querySelector('[role="alert"]')?.textContent).toContain(expected);
  expect(container.querySelector("dd")?.textContent).toBe("日本");
  expect(container.querySelector('[role="status"]')?.textContent).toContain("現在の申告を選んで");
  expect(birthDate()?.value).toBe("");
});

it("送信中の再送を抑止してフィールドを無効にする", async () => {
  let finish!: () => void;
  mock.fetch.mockImplementation(async (path: string) => {
    if (path.endsWith("/start")) await new Promise<void>((resolve) => { finish = resolve; });
    return path === residencePath ? residence : undefined;
  });
  await render();
  await prepareUS();
  await submit(2);
  expect(posts()).toHaveLength(1);
  expect(container.querySelector("fieldset")?.disabled).toBe(true);
  await act(async () => finish());
  expect(posts()).toHaveLength(2);
});

it("ブラウザー言語を送って英語のラベル・ボタン・エラーを表示する", async () => {
  vi.stubGlobal("navigator", { language: "en-US", languages: ["en-US"] });
  installEnglish(en);
  setActiveLocale("en");
  mock.fetch.mockImplementation(async (path: string) => {
    if (path === consentPath) throw new ApiRequestError(409, { error: { code: "consent_version_changed", message: "更新" } });
    return path === residencePath ? residence : undefined;
  });
  await render();
  expect(container.textContent).toContain("Country of residence");
  expect(save().textContent).toBe("Save residence declaration");
  await prepareUS();
  await submit();
  expect(bodies()[1][1]).toHaveProperty("language", "en");
  expect(container.querySelector('[role="alert"]')?.textContent).toContain("Reload this page");
});
