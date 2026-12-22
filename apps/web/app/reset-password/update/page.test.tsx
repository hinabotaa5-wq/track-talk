/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { beforeEach, describe, expect, it, vi } from "vitest";

const h = vi.hoisted(() => ({
  updateUser: vi.fn(),
  updatePassword: vi.fn(),
  recentRecovery: vi.fn(),
  signOut: vi.fn(),
}));

vi.mock("@/lib/supabase", () => ({
  createClient: () => ({
    auth: {
      updateUser: h.updateUser,
      signOut: h.signOut,
      onAuthStateChange: () => ({ data: { subscription: { unsubscribe: () => {} } } }),
      getSession: async () => ({ data: { session: { access_token: "tok" } } }),
    },
  }),
}));
vi.mock("@/lib/password-recovery", () => ({
  isRecentRecoverySession: h.recentRecovery,
  recoveryWindowSeconds: 3600,
}));
vi.mock("@/lib/pwned-password", () => ({
  checkPwnedPassword: async () => "clean",
  pwnedPasswordMessage: "このパスワードは漏洩しています",
  pwnedCheckUnavailableMessage: "パスワードの安全性を確認できませんでした。しばらくしてからもう一度試してください。",
}));

vi.mock("@/lib/password-auth-api", async (original) => ({
  ...await original<typeof import("@/lib/password-auth-api")>(),
  updatePassword: h.updatePassword,
}));

vi.mock("next/navigation", () => ({ useRouter: () => ({ replace: vi.fn(), push: vi.fn() }) }));

import { LeaveGuardProvider } from "@/components/leave-guard";
import UpdatePasswordPage from "./page";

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
    root.render(<LeaveGuardProvider><UpdatePasswordPage /></LeaveGuardProvider>);
  });
  await act(async () => {});
  const inputs = div.querySelectorAll("input[type='password']");
  if (inputs.length) await act(async () => {
    setValue(inputs[0] as HTMLInputElement, "new-password-1");
    setValue(inputs[1] as HTMLInputElement, "new-password-1");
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

describe("パスワード再設定ページ（防御監査 AUT-FULL-09）", () => {
  beforeEach(() => {
    h.recentRecovery.mockReset().mockReturnValue(true);
    h.updatePassword.mockReset();
    h.updateUser.mockReset();
    h.signOut.mockReset();
    h.signOut.mockResolvedValue({ error: null });
  });

  it("再設定が成功したら他のセッションを失効させる", async () => {
    h.updatePassword.mockResolvedValue(undefined);
    const view = await renderAndFill();
    try {
      await view.submit();
      expect(h.updatePassword).toHaveBeenCalledWith("tok", "new-password-1");
      expect(h.updateUser).not.toHaveBeenCalled();
      expect(h.signOut).toHaveBeenCalledTimes(1);
      expect(h.signOut).toHaveBeenCalledWith({ scope: "others" });
      expect(view.div.textContent).toContain("パスワードを変更しました。");
    } finally {
      await view.unmount();
    }
  });

  it("再設定が失敗したら失効させない", async () => {
    h.updatePassword.mockRejectedValue(new Error("upstream error"));
    const view = await renderAndFill();
    try {
      await view.submit();
      expect(h.updatePassword).toHaveBeenCalledWith("tok", "new-password-1");
      expect(h.updateUser).not.toHaveBeenCalled();
      expect(h.signOut).not.toHaveBeenCalled();
    } finally {
      await view.unmount();
    }
  });
  it("入力中の画面にもログイン画面へ戻る出口がある（全体監査 #1418）", async () => {
    const view = await renderAndFill();
    try {
      const exit = [...view.div.querySelectorAll("button")].find((b) => b.textContent === "ログイン画面へ戻る");
      expect(exit).toBeDefined();
    } finally {
      await view.unmount();
    }
  });

  it("再設定用のセッションが無ければ期限切れを表示する", async () => {
    h.recentRecovery.mockReturnValue(false);
    const view = await renderAndFill();
    try {
      expect(view.div.querySelector("form")).toBeNull();
      expect(view.div.textContent).toContain("有効期限が切れた");
      expect(h.updatePassword).not.toHaveBeenCalled();
    } finally {
      await view.unmount();
    }
  });

});
