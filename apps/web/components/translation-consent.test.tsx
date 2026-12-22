/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const h = vi.hoisted(() => ({
  apiFetch: vi.fn(),
  token: "tok" as string | null,
  locale: "ja" as "ja" | "en",
}));

vi.mock("@/components/auth-provider", () => ({
  useAuth: () => ({ token: h.token }),
}));
vi.mock("@/lib/api", () => ({
  apiFetch: h.apiFetch,
}));
vi.mock("@/lib/i18n", async (orig) => {
  const actual = await orig<typeof import("@/lib/i18n")>();
  return { ...actual, currentLocale: () => h.locale };
});

import { TranslationConsent, TranslationConsentPromptBox } from "./translation-consent";
import {
  isTranslationConsentFieldError,
  translationConsentBody,
  translationConsentNeeded,
  translationConsentVersion,
} from "@/lib/translation-consent";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let container: HTMLDivElement;
let root: Root;

beforeEach(() => {
  h.apiFetch.mockReset();
  h.token = "tok";
  h.locale = "ja";
  container = document.createElement("div");
  document.body.appendChild(container);
  root = createRoot(container);
});

afterEach(async () => {
  await act(async () => root.unmount());
  container.remove();
});

async function render(node: React.ReactNode) {
  await act(async () => root.render(node));
  await act(async () => {});
}

describe("translationConsentNeeded（本体 #2023）", () => {
  it("コーチの言語がいまの表示言語と同じなら出さない", () => {
    h.locale = "ja";
    expect(translationConsentNeeded("ja")).toBe(false);
    h.locale = "en";
    expect(translationConsentNeeded("en")).toBe(false);
  });
  it("言語が異なれば出す", () => {
    h.locale = "ja";
    expect(translationConsentNeeded("en")).toBe(true);
    h.locale = "en";
    expect(translationConsentNeeded("ja")).toBe(true);
  });
  it("コーチの言語が読めない・欠けているときは安全側で出す（W4）", () => {
    expect(translationConsentNeeded(undefined)).toBe(true);
    expect(translationConsentNeeded("")).toBe(true);
    expect(translationConsentNeeded(null)).toBe(true);
    expect(translationConsentNeeded("fr")).toBe(true);
  });
  it("サーバーの欄エラーで強制されたら、同じ言語でも出す", () => {
    expect(translationConsentNeeded("ja", true)).toBe(true);
  });
});

describe("translationConsentBody・isTranslationConsentFieldError", () => {
  it("枠を出すときだけ同意と版を送る", () => {
    expect(translationConsentBody(false, true)).toEqual({});
    expect(translationConsentBody(true, false)).toEqual({ translation_consent: false, translation_consent_version: translationConsentVersion });
    expect(translationConsentBody(true, true)).toEqual({ translation_consent: true, translation_consent_version: translationConsentVersion });
  });
  it("欄エラー translation_consent を見分ける", () => {
    expect(isTranslationConsentFieldError({ fields: { translation_consent: "x" } })).toBe(true);
    expect(isTranslationConsentFieldError({ fields: { other: "x" } })).toBe(false);
    expect(isTranslationConsentFieldError(new Error("x"))).toBe(false);
    expect(isTranslationConsentFieldError(null)).toBe(false);
  });
});

describe("TranslationConsent（申込みの黄色枠）", () => {
  it("show が false なら何も出さない", async () => {
    await render(<TranslationConsent show={false} coachName="Elliot" kind="standard" checked={false} onChange={() => {}} />);
    expect(container.querySelector('[data-testid="translation-consent"]')).toBeNull();
  });

  it("黄色枠に見出し・説明（送り先 OpenAI・米国）・チェックを出し、API を呼ばない", async () => {
    await render(<TranslationConsent show coachName="Elliot" kind="standard" checked={false} onChange={() => {}} />);
    const box = container.querySelector('[data-testid="translation-consent"]');
    expect(box).not.toBeNull();
    expect(box?.className).toContain("border-amber-400/40");
    expect(box?.textContent).toContain("やり取りの翻訳について");
    expect(box?.textContent).toContain("Elliotさんとは使う言語が異なるため、この申込みのやり取り（質問文・回答文など）を翻訳して表示します。");
    expect(box?.textContent).toContain("OpenAI、米国");
    expect(box?.textContent).not.toContain("Anthropic");
    expect(box?.textContent).toContain("上記を確認し、この申込みのやり取りを翻訳することに同意します");
    expect(box?.textContent).not.toContain("撤回");
    const input = box?.querySelector("input[type=checkbox]") as HTMLInputElement;
    expect(input.checked).toBe(false);
    expect(h.apiFetch).not.toHaveBeenCalled();
  });

  it("継続プランでは「メッセージ・メニューなど」", async () => {
    await render(<TranslationConsent show coachName="Elliot" kind="contract" checked={false} onChange={() => {}} />);
    expect(container.textContent).toContain("（メッセージ・メニューなど）");
  });

  it("チェックで onChange を呼ぶ（親が状態を持つ）", async () => {
    const onChange = vi.fn();
    await render(<TranslationConsent show coachName="Elliot" kind="premium" checked={false} onChange={onChange} />);
    const input = container.querySelector('[data-testid="translation-consent"] input') as HTMLInputElement;
    await act(async () => input.click());
    expect(onChange).toHaveBeenCalledWith(true);
  });
});

describe("TranslationConsentPromptBox（進行中の申込み）", () => {
  it("prompt が無ければ出さない", async () => {
    await render(<TranslationConsentPromptBox prompt={null} coachName="Elliot" kind="standard" />);
    expect(container.querySelector('[data-testid="translation-consent-prompt"]')).toBeNull();
  });

  it("チェックするまで同意ボタンは押せず、押すと申込みの範囲で記録して onAgreed を呼ぶ", async () => {
    h.apiFetch.mockResolvedValue({});
    const onAgreed = vi.fn();
    await render(<TranslationConsentPromptBox prompt={{ ref_type: "review", ref_id: "r1" }} coachName="Elliot" kind="standard" onAgreed={onAgreed} />);
    const box = container.querySelector('[data-testid="translation-consent-prompt"]');
    expect(box?.textContent).toContain("同意しない場合は、翻訳せず原文のまま表示します。");
    const button = box?.querySelector("button") as HTMLButtonElement;
    expect(button.disabled).toBe(true);
    await act(async () => (box?.querySelector("input") as HTMLInputElement).click());
    expect(button.disabled).toBe(false);
    await act(async () => button.click());
    await act(async () => {});
    expect(h.apiFetch).toHaveBeenCalledWith("/v1/coaching/translation-consent", expect.objectContaining({
      method: "POST",
      body: JSON.stringify({ ref_type: "review", ref_id: "r1", translation_consent: true, translation_consent_version: translationConsentVersion }),
    }));
    expect(onAgreed).toHaveBeenCalled();
    expect(container.querySelector('[data-testid="translation-consent-prompt"]')).toBeNull();
  });

  it("記録に失敗したら枠を残してエラーを出す", async () => {
    h.apiFetch.mockRejectedValue(new Error("x"));
    const onAgreed = vi.fn();
    await render(<TranslationConsentPromptBox prompt={{ ref_type: "contract", ref_id: "c1" }} coachName="Elliot" kind="contract" onAgreed={onAgreed} />);
    const box = container.querySelector('[data-testid="translation-consent-prompt"]');
    await act(async () => (box?.querySelector("input") as HTMLInputElement).click());
    await act(async () => (box?.querySelector("button") as HTMLButtonElement).click());
    await act(async () => {});
    expect(onAgreed).not.toHaveBeenCalled();
    expect(container.textContent).toContain("同意を記録できませんでした");
  });
});

describe("撤回機能の撤去（W6・W8）", () => {
  it("設定画面に翻訳同意の節が無く、撤回に触れる翻訳同意の文面が i18n に残っていない", async () => {
    const fs = await import("node:fs");
    const path = await import("node:path");
    const privacy = fs.readFileSync(path.resolve(__dirname, "../app/me/privacy/page.tsx"), "utf8");
    expect(privacy).not.toContain("翻訳への同意");
    expect(privacy).not.toContain("translation-consent");
    const { en } = await import("@/lib/i18n-en");
    const leftovers = Object.keys(en).filter((key) => key.includes("翻訳") && key.includes("撤回"));
    expect(leftovers).toEqual([]);
    expect(en["やり取りの翻訳について"]).toBe("About translation of your exchanges");
    expect(en["上記を確認し、この申込みのやり取りを翻訳することに同意します"]).toBe("I have read the above and agree to translation of the exchanges in this application");
  });
});
