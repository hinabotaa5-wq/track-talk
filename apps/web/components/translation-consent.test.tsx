/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const h = vi.hoisted(() => ({
  apiFetch: vi.fn(),
  token: "tok" as string | null,
}));

vi.mock("@/components/auth-provider", () => ({
  useAuth: () => ({ token: h.token }),
}));
vi.mock("@/lib/api", () => ({
  apiFetch: h.apiFetch,
}));

import { TranslationConsentCheckbox } from "./translation-consent";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let container: HTMLDivElement;
let root: Root;

beforeEach(() => {
  h.apiFetch.mockReset();
  h.token = "tok";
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

describe("TranslationConsentCheckbox（2026-12-18 運営者決定の形）", () => {
  it("同じ言語のコーチではチェックを出さず、送信を止めない", async () => {
    h.apiFetch.mockResolvedValue({ consented: false, required: false });
    const ready = vi.fn();
    await render(<TranslationConsentCheckbox coachID="c1" onReadyChange={ready} />);
    expect(h.apiFetch).toHaveBeenCalledWith("/v1/me/translation-consent?coach_id=c1", expect.anything());
    expect(container.querySelector('[data-testid="translation-consent"]')).toBeNull();
    expect(ready).toHaveBeenLastCalledWith(true);
  });

  it("言語が異なるコーチでは必須のチェックを出し、同意するまで送信させない", async () => {
    h.apiFetch.mockResolvedValueOnce({ consented: false, required: true });
    const ready = vi.fn();
    await render(<TranslationConsentCheckbox coachID="c2" onReadyChange={ready} />);
    const label = container.querySelector('[data-testid="translation-consent"]');
    expect(label?.textContent).toContain("このコーチへのお申し込みには同意が必要です");
    expect(label?.textContent).not.toContain("同意しなくても");
    expect(ready).toHaveBeenLastCalledWith(false);

    h.apiFetch.mockResolvedValueOnce({ consented: true });
    const box = container.querySelector<HTMLInputElement>('input[type="checkbox"]')!;
    await act(async () => box.click());
    await act(async () => {});
    expect(h.apiFetch).toHaveBeenLastCalledWith("/v1/me/translation-consent", expect.objectContaining({ method: "POST" }));
    expect(ready).toHaveBeenLastCalledWith(true);
  });

  it("同意済みなら言語が異なるコーチでもすぐ送信できる", async () => {
    h.apiFetch.mockResolvedValue({ consented: true, required: true });
    const ready = vi.fn();
    await render(<TranslationConsentCheckbox coachID="c3" onReadyChange={ready} />);
    expect(container.querySelector<HTMLInputElement>('input[type="checkbox"]')?.checked).toBe(true);
    expect(ready).toHaveBeenLastCalledWith(true);
  });

  it("未ログインの間は判定せず、送信を止めない（送信時にサーバーが判定する）", async () => {
    h.token = null;
    const ready = vi.fn();
    await render(<TranslationConsentCheckbox coachID="c4" onReadyChange={ready} />);
    expect(h.apiFetch).not.toHaveBeenCalled();
    expect(container.querySelector('[data-testid="translation-consent"]')).toBeNull();
    expect(ready).toHaveBeenLastCalledWith(true);
  });

  it("設定画面（コーチ指定なし）では常に出し、撤回できる", async () => {
    h.apiFetch.mockResolvedValueOnce({ consented: true });
    await render(<TranslationConsentCheckbox />);
    expect(h.apiFetch).toHaveBeenCalledWith("/v1/me/translation-consent", expect.anything());
    const label = container.querySelector('[data-testid="translation-consent"]');
    expect(label?.textContent).toContain("撤回すると、その後は翻訳せず原文のみ表示します");
    h.apiFetch.mockResolvedValueOnce({ consented: false });
    await act(async () => container.querySelector<HTMLInputElement>('input[type="checkbox"]')!.click());
    await act(async () => {});
    expect(h.apiFetch).toHaveBeenLastCalledWith("/v1/me/translation-consent", expect.objectContaining({ body: JSON.stringify({ consented: false }) }));
    expect(container.querySelector<HTMLInputElement>('input[type="checkbox"]')?.checked).toBe(false);
  });
});
