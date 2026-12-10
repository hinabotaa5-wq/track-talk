/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const h = vi.hoisted(() => ({
  apiFetch: vi.fn(),
  refreshProfile: vi.fn(async () => {}),
  profile: { coach_email_verification_required: true } as Record<string, unknown> | null,
  levels: { currentLevel: "aal1", nextLevel: "aal1" },
  pathname: "/coach",
}));

vi.mock("@/lib/api", async (original) => ({
  ...await original<typeof import("@/lib/api")>(),
  apiFetch: h.apiFetch,
}));
vi.mock("@/lib/supabase", () => ({
  createClient: () => ({ auth: {
    mfa: { getAuthenticatorAssuranceLevel: async () => ({ data: h.levels }) },
    signOut: async () => ({ error: null }),
    getSession: async () => ({ data: { session: null } }),
  } }),
}));
vi.mock("next/navigation", () => ({
  usePathname: () => h.pathname,
  useRouter: () => ({ refresh: () => {}, replace: () => {}, push: () => {} }),
}));
// session_id を入れたトークン（中身だけ読む）。
const tokenFor = (session: string) => `x.${btoa(JSON.stringify({ session_id: session }))}.y`;
let currentToken = tokenFor("s1");
vi.mock("@/components/auth-provider", () => ({
  useAuth: () => ({
    profile: h.profile,
    token: currentToken,
    session: { access_token: currentToken, user: { id: "u1" } },
    refreshProfile: h.refreshProfile,
    loading: false,
  }),
}));

import { ApiRequestError } from "@/lib/api";
import { AccountMfaGate } from "./account-mfa-gate";
import { CoachEmailCodeGate, resetCoachEmailCodeAutoSendForTest } from "./coach-email-code-gate";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let div: HTMLDivElement;
let root: Root;

function setValue(input: HTMLInputElement, value: string) {
  const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
  setter.call(input, value);
  input.dispatchEvent(new Event("input", { bubbles: true }));
}

async function render(node: React.ReactNode) {
  await act(async () => {
    root.render(node);
  });
}

const gate = () => <CoachEmailCodeGate><p data-testid="content">content</p></CoachEmailCodeGate>;
const issueCalls = () => h.apiFetch.mock.calls.filter(([path]) => path === "/v1/me/coach-email-code").length;
const verifyCalls = () => h.apiFetch.mock.calls.filter(([path]) => path === "/v1/me/coach-email-code/verify");

function buttonByText(text: string) {
  return [...div.querySelectorAll("button")].find((b) => b.textContent === text) as HTMLButtonElement;
}

beforeEach(() => {
  resetCoachEmailCodeAutoSendForTest();
  currentToken = tokenFor("s1");
  h.apiFetch.mockReset();
  h.apiFetch.mockResolvedValue({ expires_in_seconds: 600, resend_after_seconds: 60 });
  h.refreshProfile.mockClear();
  h.profile = { coach_email_verification_required: true };
  h.levels = { currentLevel: "aal1", nextLevel: "aal1" };
  h.pathname = "/coach";
  div = document.createElement("div");
  document.body.appendChild(div);
  root = createRoot(div);
});

afterEach(() => {
  act(() => root.unmount());
  div.remove();
});

describe("CoachEmailCodeGate", () => {
  it("T26：表示時にコードを1回だけ送る（付け直しても同じログインでは送らない）", async () => {
    await render(gate());
    expect(div.querySelector("[data-testid=coach-email-code-gate]")).not.toBeNull();
    expect(div.querySelector("[data-testid=content]")).toBeNull();
    await render(gate());
    act(() => root.unmount());
    root = createRoot(div);
    await render(gate());
    expect(issueCalls()).toBe(1);
  });

  it("T26：already_verified ならプロフィールを読み直して通常の画面へ", async () => {
    h.apiFetch.mockResolvedValueOnce({ status: "already_verified" });
    await render(gate());
    expect(h.refreshProfile).toHaveBeenCalled();
  });

  it("T27：6桁でない入力は送らず、正しい形なら照合し、成功で読み直す", async () => {
    await render(gate());
    const input = div.querySelector("input") as HTMLInputElement;
    const form = div.querySelector("form") as HTMLFormElement;
    await act(async () => setValue(input, "12345"));
    await act(async () => form.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true })));
    expect(verifyCalls()).toHaveLength(0);
    expect(div.textContent).toContain("メールに届いた6桁の数字を入れてください。");

    h.apiFetch.mockResolvedValueOnce(undefined);
    await act(async () => setValue(input, "１２３ ４５６"));
    await act(async () => form.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true })));
    expect(verifyCalls()).toHaveLength(1);
    expect(JSON.parse(verifyCalls()[0][1].body)).toEqual({ code: "123456" });
    expect(h.refreshProfile).toHaveBeenCalled();
  });

  it("T27：invalid_code は API の文を出し、入れ直せる", async () => {
    await render(gate());
    h.apiFetch.mockRejectedValueOnce(new ApiRequestError(422, { error: { code: "invalid_code", message: "コードが違うか、有効期限が切れています" } }));
    const input = div.querySelector("input") as HTMLInputElement;
    await act(async () => setValue(input, "000000"));
    await act(async () => (div.querySelector("form") as HTMLFormElement).dispatchEvent(new Event("submit", { bubbles: true, cancelable: true })));
    expect(div.textContent).toContain("コードが違うか、有効期限が切れています");
    expect(input.value).toBe("");
    expect(input.disabled).toBe(false);
  });

  it("T28：再送ボタンで送り、429 なら待つ案内を出す", async () => {
    await render(gate());
    h.apiFetch.mockRejectedValueOnce(new ApiRequestError(429, { error: { code: "code_resend_too_soon", message: "コードの再送は60秒待ってからにしてください" } }));
    await act(async () => buttonByText("コードを再送する").click());
    expect(issueCalls()).toBe(2);
    expect(div.textContent).toContain("コードの再送は60秒待ってからにしてください");
  });

  it("T30：確認が要らない人には出さず、送りもしない", async () => {
    h.profile = { coach_email_verification_required: false };
    await render(gate());
    expect(div.querySelector("[data-testid=content]")).not.toBeNull();
    h.profile = null;
    await render(gate());
    expect(div.querySelector("[data-testid=content]")).not.toBeNull();
    h.profile = { coach_email_verification_required: true };
    h.pathname = "/contact";
    await render(gate());
    expect(div.querySelector("[data-testid=content]")).not.toBeNull();
    expect(issueCalls()).toBe(0);
  });

  it("T29：認証アプリを設定したコーチは、先に認証アプリのコード、そのあとで確認コード", async () => {
    h.levels = { currentLevel: "aal1", nextLevel: "aal2" };
    // aal1 の間は API が /v1/me を mfa_required で断るので、プロフィールは無い。
    h.profile = null;
    const nested = () => <AccountMfaGate>{gate()}</AccountMfaGate>;
    await render(nested());
    await act(async () => {});
    expect(div.textContent).toContain("認証アプリに出ている6桁のコードを入れてください。");
    expect(div.querySelector("[data-testid=coach-email-code-gate]")).toBeNull();
    expect(issueCalls()).toBe(0);

    // 認証アプリの確認が済んだ（aal2）新しいトークン。
    h.levels = { currentLevel: "aal2", nextLevel: "aal2" };
    h.profile = { coach_email_verification_required: true };
    currentToken = tokenFor("s1") + "r";
    await render(nested());
    await act(async () => {});
    expect(div.querySelector("[data-testid=coach-email-code-gate]")).not.toBeNull();
    expect(issueCalls()).toBe(1);
  });
});
