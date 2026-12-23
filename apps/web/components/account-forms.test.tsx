/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { beforeEach, describe, expect, it, vi } from "vitest";

const h = vi.hoisted(() => ({
  updateUser: vi.fn(),
  updatePassword: vi.fn(),
  confirmCurrentPassword: vi.fn(),
  signOut: vi.fn(),
  refreshSession: vi.fn(),
  reauthenticate: vi.fn(),
  routerReplace: vi.fn(),
  session: null as null | { user: { email: string; new_email?: string; app_metadata: { provider?: string; providers?: string[] }; user_metadata: Record<string, unknown> } },
}));

vi.mock("@/lib/supabase", () => ({
  createClient: () => ({ auth: {
    updateUser: h.updateUser, signOut: h.signOut, refreshSession: h.refreshSession, reauthenticate: h.reauthenticate,
    getSession: async () => ({ data: { session: { access_token: "tok" } } }),
  } }),
}));
vi.mock("@/lib/confirm-password", () => ({
  confirmCurrentPassword: h.confirmCurrentPassword,
}));
vi.mock("@/lib/pwned-password", () => ({
  checkPwnedPassword: async () => "clean",
  pwnedPasswordMessage: "このパスワードは漏洩しています",
  pwnedCheckUnavailableMessage: "パスワードの安全性を確認できませんでした。しばらくしてからもう一度試してください。",
}));
vi.mock("@/components/auth-provider", () => ({
  useAuth: () => ({ session: h.session, loading: false }),
}));
vi.mock("next/navigation", () => ({ useRouter: () => ({ replace: h.routerReplace }) }));
vi.mock("./auth-captcha", () => ({
  useCaptcha: () => ({ required: false, token: "", ready: true, captchaToken: undefined, reset: () => {}, widget: null }),
}));

vi.mock("@/lib/password-auth-api", async (original) => ({
  ...await original<typeof import("@/lib/password-auth-api")>(),
  updatePassword: h.updatePassword,
}));

import { EmailSection, PasswordSection, SetPasswordSection } from "./account-forms";
import EmailPage from "../app/me/email/page";
import PasswordPage from "../app/me/password/page";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

function setValue(input: HTMLInputElement, value: string) {
  const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
  setter.call(input, value);
  input.dispatchEvent(new Event("input", { bubbles: true }));
}

async function renderAndFill() {
  const div = document.createElement("div");
  document.body.appendChild(div);
  let root: Root | undefined;
  await act(async () => {
    root = createRoot(div);
    root.render(<PasswordSection />);
  });
  const inputs = div.querySelectorAll("input[type='password']");
  await act(async () => {
    setValue(inputs[0] as HTMLInputElement, "current-password");
    setValue(inputs[1] as HTMLInputElement, "new-password-1");
    setValue(inputs[2] as HTMLInputElement, "new-password-1");
  });
  return {
    div,
    async submit() {
      const form = div.querySelector("form")!;
      await act(async () => {
        form.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
      });
      await act(async () => {});
    },
    async unmount() {
      await act(async () => {
        root!.unmount();
      });
      div.remove();
    },
  };
}

describe("PasswordSection のパスワード変更（防御監査 AUT-FULL-09）", () => {
  beforeEach(() => {
    h.updatePassword.mockReset();
    h.updateUser.mockReset();
    h.confirmCurrentPassword.mockReset();
    h.signOut.mockReset();
    h.signOut.mockResolvedValue({ error: null });
  });

  it("変更が成功したら他のセッションを失効させる", async () => {
    h.updatePassword.mockResolvedValue(undefined);
    const view = await renderAndFill();
    try {
      await view.submit();
      expect(h.updatePassword).toHaveBeenCalledTimes(1);
      expect(h.updatePassword).toHaveBeenCalledWith("tok", "new-password-1", "current-password");
      expect(h.updateUser).not.toHaveBeenCalled();
      expect(h.confirmCurrentPassword).not.toHaveBeenCalled();
      expect(h.signOut).toHaveBeenCalledTimes(1);
      expect(h.signOut).toHaveBeenCalledWith({ scope: "others" });
      expect(view.div.textContent).toContain("パスワードを変更しました。");
    } finally {
      await view.unmount();
    }
  });

  it("変更が失敗したら失効させず、エラー表示になる", async () => {
    h.updatePassword.mockRejectedValue(new Error("upstream error"));
    const view = await renderAndFill();
    try {
      await view.submit();
      expect(h.updatePassword).toHaveBeenCalledTimes(1);
      expect(h.updatePassword).toHaveBeenCalledWith("tok", "new-password-1", "current-password");
      expect(h.updateUser).not.toHaveBeenCalled();
      expect(h.confirmCurrentPassword).not.toHaveBeenCalled();
      expect(h.signOut).not.toHaveBeenCalled();
    } finally {
      await view.unmount();
    }
  });

  it("失効に失敗しても変更の成功表示は出るが、警告と再試行も出る（M-3）", async () => {
    h.updatePassword.mockResolvedValue(undefined);
    h.signOut.mockResolvedValueOnce({ error: { message: "network" } });
    h.signOut.mockResolvedValue({ error: null });
    const view = await renderAndFill();
    try {
      await view.submit();
      expect(h.signOut).toHaveBeenCalledTimes(1);
      expect(view.div.textContent).toContain("パスワードを変更しました。");
      expect(view.div.textContent).toContain("他の端末ではまだログアウトできていません");
      const retry = Array.from(view.div.querySelectorAll("button")).find((b) => b.textContent?.includes("他の端末をログアウトする"));
      expect(retry).toBeTruthy();
      await act(async () => { retry!.click(); });
      expect(h.signOut).toHaveBeenCalledTimes(2);
      expect(view.div.textContent).toContain("他の端末ではログアウトしました。");
    } finally {
      await view.unmount();
    }
  });
});

describe("EmailSection のメール変更（本体 #2068）", () => {
  beforeEach(() => {
    h.updateUser.mockReset();
    h.confirmCurrentPassword.mockReset();
    h.signOut.mockReset();
  });

  it("確認メールを送ったら、確定で他の端末がログアウトされることを案内する（その場では失効させない）", async () => {
    h.confirmCurrentPassword.mockResolvedValue("");
    h.updateUser.mockResolvedValue({ error: null });
    const div = document.createElement("div");
    document.body.appendChild(div);
    let root: Root | undefined;
    await act(async () => {
      root = createRoot(div);
      root.render(<EmailSection email="old@example.com" />);
    });
    try {
      await act(async () => {
        setValue(div.querySelector("input[type='email']") as HTMLInputElement, "new@example.com");
        setValue(div.querySelector("input[type='password']") as HTMLInputElement, "current-password");
      });
      await act(async () => {
        div.querySelector("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
      });
      await act(async () => {});
      expect(h.updateUser).toHaveBeenCalledTimes(1);
      // 戻り先はクッキーだけでなく emailRedirectTo 自体に含める（別ブラウザで開いても /me/email に戻る）。
      expect(h.updateUser).toHaveBeenCalledWith(
        { email: "new@example.com" },
        { emailRedirectTo: `${window.location.origin}/auth/callback?flow=email-change&next=${encodeURIComponent("/me/email")}` },
      );
      // 新しいメールアドレスの確認だけで確定する案内（旧アドレスの確認は案内しない）。
      expect(div.textContent).toContain("新しいメールアドレス宛てに確認メールを送りました。そのメール内のリンクを開くと、メールアドレスの変更が確定します。");
      expect(div.textContent).toContain("変更が確定すると、他の端末ではログアウトされます。");
      expect(h.signOut).not.toHaveBeenCalled();
    } finally {
      await act(async () => {
        root!.unmount();
      });
      div.remove();
    }
  });
});

describe("EmailSection の変更待ち表示（本体 #2226）", () => {
  it("new_email があるとき変更待ちを表示する", async () => {
    const div = document.createElement("div");
    document.body.appendChild(div);
    let root: Root | undefined;
    await act(async () => {
      root = createRoot(div);
      root.render(<EmailSection email="old@example.com" newEmail="new@example.com" />);
    });
    try {
      expect(div.textContent).toContain("いま: old@example.com");
      expect(div.textContent).toContain("変更待ち: new@example.com");
    } finally {
      await act(async () => { root!.unmount(); });
      div.remove();
    }
  });

  it("new_email が無いとき変更待ちを表示しない", async () => {
    const div = document.createElement("div");
    document.body.appendChild(div);
    let root: Root | undefined;
    await act(async () => {
      root = createRoot(div);
      root.render(<EmailSection email="old@example.com" />);
    });
    try {
      expect(div.textContent).not.toContain("変更待ち");
    } finally {
      await act(async () => { root!.unmount(); });
      div.remove();
    }
  });
});

describe("SetPasswordSection のパスワード設定（Googleログインからの移行）", () => {
  beforeEach(() => {
    h.routerReplace.mockReset();
    h.updateUser.mockReset();
    h.refreshSession.mockReset();
    h.refreshSession.mockResolvedValue({ data: { session: null }, error: null });
    h.reauthenticate.mockReset();
    h.reauthenticate.mockResolvedValue({ error: null });
    h.signOut.mockReset();
    h.signOut.mockResolvedValue({ error: null });
  });

  async function renderSet(returnToEmail = false) {
    const div = document.createElement("div");
    document.body.appendChild(div);
    let root: Root | undefined;
    await act(async () => { root = createRoot(div); root.render(<SetPasswordSection email="user@example.com" returnToEmail={returnToEmail} />); });
    await act(async () => {
      const inputs = div.querySelectorAll("input[type='password']");
      setValue(inputs[0] as HTMLInputElement, "new-password-1");
      setValue(inputs[1] as HTMLInputElement, "new-password-1");
    });
    return { div,
      async sendCodeAndFill() {
        const button = [...div.querySelectorAll("button")].find((b) => b.textContent?.includes("確認コードを送る"))!;
        await act(async () => { button.dispatchEvent(new Event("click", { bubbles: true })); });
        await act(async () => {});
        await act(async () => {
          setValue(div.querySelector("input[autocomplete='one-time-code']") as HTMLInputElement, "123456");
        });
      },
      async submit() {
        await act(async () => { div.querySelector("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true })); });
        await act(async () => {});
      }, async unmount() { await act(async () => { root!.unmount(); }); div.remove(); } };
  }

  it("本人確認（確認コード）なしでは設定できない", async () => {
    h.updateUser.mockResolvedValue({ error: null });
    const view = await renderSet();
    try {
      await view.submit();
      expect(h.updateUser).not.toHaveBeenCalled();
      expect(view.div.textContent).toContain("先に確認コードを送り、メール内のコードを入力してください。");
    } finally { await view.unmount(); }
  });

  it("確認コードで本人確認して設定が成功したら、nonce を渡し、他のセッションを失効させ、案内と導線を出す", async () => {
    h.updateUser.mockResolvedValue({ error: null });
    const view = await renderSet();
    try {
      expect(view.div.textContent).toContain("いまは Google でログインしています");
      expect(view.div.textContent).toContain("他の端末ではログアウトされます");
      await view.sendCodeAndFill();
      expect(h.reauthenticate).toHaveBeenCalledTimes(1);
      // コードを送っただけでは、メールアドレス変更へのリンクを出さない。
      expect(view.div.querySelector("a[href='/me/email']")).toBeNull();
      await view.submit();
      expect(h.updateUser).toHaveBeenCalledWith({ password: "new-password-1", nonce: "123456", data: { tt_password_set: true } });
      expect(h.signOut).toHaveBeenCalledTimes(1);
      expect(h.signOut).toHaveBeenCalledWith({ scope: "others" });
      expect(h.refreshSession).toHaveBeenCalledTimes(1);
      expect(view.div.textContent).toContain("パスワードを設定しました");
      expect(view.div.querySelector("a[href='/me/email']")).not.toBeNull();
      expect(h.routerReplace).not.toHaveBeenCalled();
    } finally { await view.unmount(); }
  });

  it("他のセッションの失効に失敗しても設定の成功表示は出る", async () => {
    h.updateUser.mockResolvedValue({ error: null });
    h.signOut.mockResolvedValue({ error: { message: "network" } });
    const view = await renderSet();
    try {
      await view.sendCodeAndFill();
      await view.submit();
      expect(h.signOut).toHaveBeenCalledTimes(1);
      expect(view.div.textContent).toContain("パスワードを設定しました");
    } finally { await view.unmount(); }
  });

  it("メール変更から来た人は、設定が成功したらメール変更画面へ戻す", async () => {
    h.updateUser.mockResolvedValue({ error: null });
    const view = await renderSet(true);
    try {
      await view.sendCodeAndFill();
      await view.submit();
      expect(h.routerReplace).toHaveBeenCalledTimes(1);
      expect(h.routerReplace).toHaveBeenCalledWith("/me/email?password-set=1");
    } finally { await view.unmount(); }
  });

  it("メール変更から来た人でも、設定が失敗したらメール変更画面へ戻さない", async () => {
    h.updateUser.mockResolvedValue({ error: { code: "weak_password", message: "weak" } });
    const view = await renderSet(true);
    try {
      await view.sendCodeAndFill();
      await view.submit();
      expect(h.routerReplace).not.toHaveBeenCalled();
    } finally { await view.unmount(); }
  });

  it("設定が失敗したら成功表示を出さず、失効もしない", async () => {
    h.updateUser.mockResolvedValue({ error: { code: "weak_password", message: "weak" } });
    const view = await renderSet();
    try {
      await view.sendCodeAndFill();
      await view.submit();
      expect(view.div.textContent).not.toContain("パスワードを設定しました");
      expect(h.signOut).not.toHaveBeenCalled();
      expect(h.refreshSession).not.toHaveBeenCalled();
    } finally { await view.unmount(); }
  });
});

describe("パスワード設定済み判定（#2267）", () => {
  beforeEach(() => {
    h.session = null;
    h.routerReplace.mockReset();
    window.history.replaceState(null, "", "/");
  });

  async function renderPage(page: React.ReactNode) {
    const div = document.createElement("div");
    document.body.appendChild(div);
    let root: Root | undefined;
    await act(async () => { root = createRoot(div); root.render(page); });
    return { div, async unmount() { await act(async () => { root!.unmount(); }); div.remove(); } };
  }

  it("印あり（providersはgoogleのみ）でメール変更フォームが出る", async () => {
    h.session = { user: { email: "user@example.com", app_metadata: { provider: "google", providers: ["google"] }, user_metadata: { tt_password_set: true } } };
    const view = await renderPage(<EmailPage />);
    try {
      expect(view.div.textContent).not.toContain("先にパスワードを設定してください");
      expect(view.div.querySelector("input[type='email']")).not.toBeNull();
    } finally { await view.unmount(); }
  });

  it("印なし・googleのみでは案内が出て、設定済み導線でフォームが開く", async () => {
    h.session = { user: { email: "user@example.com", app_metadata: { provider: "google", providers: ["google"] }, user_metadata: {} } };
    const view = await renderPage(<EmailPage />);
    try {
      expect(view.div.textContent).toContain("先にパスワードを設定してください");
      // 設定後はメール変更画面へ戻れるよう、戻り先を付けてパスワード画面へ送る。
      expect(view.div.querySelector("a[href='/me/password?next=/me/email']")).not.toBeNull();
      const button = [...view.div.querySelectorAll("button")].find((b) => b.textContent?.includes("パスワードを設定済みの方はこちら"))!;
      await act(async () => { button.dispatchEvent(new Event("click", { bubbles: true })); });
      expect(view.div.querySelector("input[type='email']")).not.toBeNull();
    } finally { await view.unmount(); }
  });

  it("パスワード設定直後（password-set=1）は印が無くてもメール変更フォームと成功案内が出る", async () => {
    window.history.replaceState(null, "", "/me/email?password-set=1");
    h.session = { user: { email: "user@example.com", app_metadata: { provider: "google", providers: ["google"] }, user_metadata: {} } };
    const view = await renderPage(<EmailPage />);
    try {
      expect(view.div.textContent).toContain("パスワードを設定しました");
      expect(view.div.querySelector("input[type='email']")).not.toBeNull();
      // 成功の印はURLに残さない。
      expect(window.location.search).not.toContain("password-set");
    } finally { await view.unmount(); }
  });

  it("印なし・googleのみのパスワード画面で設定済み導線から変更フォームに切り替わる", async () => {
    h.session = { user: { email: "user@example.com", app_metadata: { provider: "google", providers: ["google"] }, user_metadata: {} } };
    const view = await renderPage(<PasswordPage />);
    try {
      expect(view.div.textContent).toContain("確認コードを送る");
      const button = [...view.div.querySelectorAll("button")].find((b) => b.textContent?.includes("パスワードを設定済みの方はこちら"))!;
      await act(async () => { button.dispatchEvent(new Event("click", { bubbles: true })); });
      expect(view.div.textContent).toContain("いまのパスワード");
      expect(view.div.textContent).not.toContain("確認コードを送る");
    } finally { await view.unmount(); }
  });
});
